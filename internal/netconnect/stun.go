// Package netconnect implements SynAck's outbound connection strategy
// (Section 5 of 企划.md): a strictly ordered 4-tier dial ladder plus a
// dependency-free RFC 5389 STUN client used to classify NAT and learn the
// device's public IPv4/IPv6 endpoint.
//
// Hard constraints honoured here:
//   - Pure Go stdlib only (no external STUN/NAT packages).
//   - STUN packets are sent ONLY when QuerySTUN/ProbeNAT are explicitly invoked.
//   - No private keys, session keys, or file content are ever touched or logged.
package netconnect

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"
)

// RFC 5389 message constants.
const (
	stunMagicCookie    = 0x2112A442
	stunBindingRequest = 0x0001
	stunBindingSuccess = 0x0101
	stunBindingError   = 0x0111

	attrMappedAddress    = 0x0001
	attrXorMappedAddress = 0x0020

	stunHeaderSize = 20

	// defaultSTUNTimeout bounds a single Binding Request/Response round trip.
	defaultSTUNTimeout = 3 * time.Second
)

// magicCookieBytes is the big-endian byte form of stunMagicCookie (0x21 0x12 0xA4 0x42).
var magicCookieBytes = [4]byte{0x21, 0x12, 0xA4, 0x42}

// xorPortMask is the most significant 16 bits of the magic cookie (0x2112),
// used to decode XOR-MAPPED-ADDRESS ports.
const xorPortMask = uint16(0x2112)

// DefaultSTUNServers lists domestic (CN) servers first, then a public fallback.
// Section 5 of 企划.md: built-in multi-server list, configurable and bypassable.
var DefaultSTUNServers = []string{
	"stun.miwifi.com:3478",
	"stun.chat.bilibili.com:3478",
	"stun.qq.com:3478",
	"stun.l.google.com:19302",
}

// QuerySTUN sends one RFC 5389 Binding Request to serverAddr using the caller's
// UDP socket and returns the mapped public address parsed from the response.
// It prefers XOR-MAPPED-ADDRESS (0x0020) and falls back to MAPPED-ADDRESS
// (0x0001), and decodes both IPv4 and IPv6 families. The response's 12-byte
// transaction ID and magic cookie are verified before any address is accepted.
//
// The caller owns conn and must not use it concurrently during the call.
// serverAddr is a host:port string; the server is resolved as IPv4 (all default
// STUN servers are IPv4, matching the mobile-data symmetric-NAT use case).
func QuerySTUN(ctx context.Context, conn *net.UDPConn, serverAddr string) (*net.UDPAddr, error) {
	if conn == nil {
		return nil, errors.New("nil UDP 连接")
	}
	raddr, err := net.ResolveUDPAddr("udp4", serverAddr)
	if err != nil {
		return nil, fmt.Errorf("解析 STUN 服务器 %q 失败: %w", serverAddr, err)
	}

	var txID [12]byte
	if _, err := rand.Read(txID[:]); err != nil {
		return nil, fmt.Errorf("生成 transaction ID 失败: %w", err)
	}
	if _, err := conn.WriteToUDP(buildBindingRequest(txID), raddr); err != nil {
		return nil, fmt.Errorf("发送 STUN 请求到 %s 失败: %w", serverAddr, err)
	}

	deadline := time.Now().Add(defaultSTUNTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)
	defer conn.SetReadDeadline(time.Time{})

	buf := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("读取 STUN 响应失败: %w", err)
		}
		return parseBindingResponse(buf[:n], txID)
	}
}

// buildBindingRequest assembles a 20-byte Binding Request header (no attributes).
func buildBindingRequest(txID [12]byte) []byte {
	buf := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(buf[0:2], stunBindingRequest)
	// Message length stays 0: a Binding Request carries no mandatory attributes.
	binary.BigEndian.PutUint32(buf[4:8], stunMagicCookie)
	copy(buf[8:20], txID[:])
	return buf
}

// parseBindingResponse validates a Binding Success Response and extracts the
// mapped address. It enforces the magic cookie and transaction ID invariants.
func parseBindingResponse(pkt []byte, txID [12]byte) (*net.UDPAddr, error) {
	if len(pkt) < stunHeaderSize {
		return nil, errors.New("STUN 响应过短")
	}
	msgType := binary.BigEndian.Uint16(pkt[0:2])
	msgLen := binary.BigEndian.Uint16(pkt[2:4])
	if cookie := binary.BigEndian.Uint32(pkt[4:8]); cookie != stunMagicCookie {
		return nil, fmt.Errorf("STUN magic cookie 不匹配 (0x%08x)", cookie)
	}
	if !bytes.Equal(pkt[8:20], txID[:]) {
		return nil, errors.New("STUN transaction ID 不匹配")
	}
	if int(msgLen) > len(pkt)-stunHeaderSize {
		return nil, errors.New("STUN 消息长度越界")
	}
	body := pkt[stunHeaderSize : stunHeaderSize+int(msgLen)]

	switch msgType {
	case stunBindingSuccess:
		// fall through to attribute parsing
	case stunBindingError:
		return nil, fmt.Errorf("STUN 服务器返回错误响应 (0x%04x)", msgType)
	default:
		return nil, fmt.Errorf("非预期的 STUN 消息类型 (0x%04x)", msgType)
	}
	return parseMappedAddress(body)
}

// parseMappedAddress walks STUN attributes and returns the first address,
// preferring XOR-MAPPED-ADDRESS over MAPPED-ADDRESS.
func parseMappedAddress(body []byte) (*net.UDPAddr, error) {
	var mapped, xor *net.UDPAddr
	i := 0
	for i+4 <= len(body) {
		attrType := binary.BigEndian.Uint16(body[i : i+2])
		attrLen := int(binary.BigEndian.Uint16(body[i+2 : i+4]))
		valStart := i + 4
		valEnd := valStart + attrLen
		if valEnd > len(body) {
			return nil, errors.New("STUN 属性长度越界")
		}
		val := body[valStart:valEnd]
		switch attrType {
		case attrXorMappedAddress:
			if a, err := decodeAddress(val, true); err == nil {
				xor = a
			}
		case attrMappedAddress:
			if a, err := decodeAddress(val, false); err == nil {
				mapped = a
			}
		}
		// Attributes are padded to a 32-bit boundary.
		i = valStart + ((attrLen + 3) &^ 3)
	}
	if xor != nil {
		return xor, nil
	}
	if mapped != nil {
		return mapped, nil
	}
	return nil, errors.New("STUN 响应缺少 MAPPED-ADDRESS / XOR-MAPPED-ADDRESS")
}

// decodeAddress parses a MAPPED-ADDRESS or XOR-MAPPED-ADDRESS value (IPv4/IPv6).
func decodeAddress(val []byte, xor bool) (*net.UDPAddr, error) {
	if len(val) < 4 {
		return nil, errors.New("地址属性过短")
	}
	family := val[1]
	port := binary.BigEndian.Uint16(val[2:4])
	if xor {
		port ^= xorPortMask
	}
	switch family {
	case 0x01: // IPv4
		if len(val) < 8 {
			return nil, errors.New("IPv4 地址属性过短")
		}
		ip := make([]byte, 4)
		copy(ip, val[4:8])
		if xor {
			for i := 0; i < 4; i++ {
				ip[i] ^= magicCookieBytes[i]
			}
		}
		return &net.UDPAddr{IP: net.IPv4(ip[0], ip[1], ip[2], ip[3]), Port: int(port)}, nil
	case 0x02: // IPv6
		if len(val) < 20 {
			return nil, errors.New("IPv6 地址属性过短")
		}
		ip := make([]byte, net.IPv6len)
		copy(ip, val[4:20])
		if xor {
			// RFC 5389: address XORs with magic cookie + 96 zero bits.
			for i := 0; i < 4; i++ {
				ip[i] ^= magicCookieBytes[i]
			}
		}
		return &net.UDPAddr{IP: net.IP(ip), Port: int(port)}, nil
	default:
		return nil, fmt.Errorf("未知地址族 (0x%02x)", family)
	}
}

// NATClassification is the coarse NAT type inferred from STUN probes.
type NATClassification string

const (
	// NATUnavailable means no STUN server could be reached.
	NATUnavailable NATClassification = "NATUnavailable"
	// NATOpenOrCone means the mapped port is stable across servers
	// (open Internet or full/restricted/port-restricted cone NAT).
	NATOpenOrCone NATClassification = "NATOpenOrCone"
	// NATSymmetric means different STUN servers saw different mapped ports —
	// typical of mobile/cellular carrier-grade NAT, which cannot be hole-punched.
	NATSymmetric NATClassification = "NATSymmetric"
)

// NATProbeResult reports the outcome of a NAT classification probe.
type NATProbeResult struct {
	Classification NATClassification
	MappedIP       net.IP
	MappedPort     int
	// PublicAddr is the mapped "host:port" as observed from the first server.
	PublicAddr string
	// ProbedServers lists the servers that answered successfully (1 or 2).
	ProbedServers []string
	// Explanation is a user-facing Chinese description, especially for Symmetric NAT.
	Explanation string
}

// ProbeNAT sequentially queries servers from one local UDP socket until two
// succeed (or one succeeds) and classifies the NAT type:
//
//   - 0 successes  -> NATUnavailable
//   - 1 success    -> NATOpenOrCone (insufficient sample to rule out symmetric)
//   - 2 successes, same mapped port    -> NATOpenOrCone
//   - 2 successes, different mapped port -> NATSymmetric
//
// localPort is the local UDP port to bind (0 picks an ephemeral port). A
// non-nil error is returned only for a hard failure (socket bind or context
// cancellation); an unreachable STUN set is reported as NATUnavailable.
func ProbeNAT(ctx context.Context, servers []string, localPort int) (NATProbeResult, error) {
	result := NATProbeResult{Classification: NATUnavailable}
	if len(servers) == 0 {
		result.Explanation = "未配置任何 STUN 服务器，无法探测 NAT 类型。"
		return result, nil
	}

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: localPort})
	if err != nil {
		return result, fmt.Errorf("绑定本地 UDP 端口 %d 用于 STUN 探测失败: %w", localPort, err)
	}
	defer conn.Close()

	type success struct {
		server string
		addr   *net.UDPAddr
	}
	var successes []success

	for _, srv := range servers {
		if ctx.Err() != nil {
			break
		}
		addr, qerr := QuerySTUN(ctx, conn, srv)
		if qerr != nil {
			continue
		}
		successes = append(successes, success{server: srv, addr: addr})
		if len(successes) >= 2 {
			break
		}
	}

	if ctx.Err() != nil {
		result.Explanation = "STUN 探测被取消。"
		return result, ctx.Err()
	}

	switch len(successes) {
	case 0:
		result.Classification = NATUnavailable
		result.Explanation = "所有 STUN 服务器均不可达，无法确定公网出口地址与 NAT 类型。请检查网络连接，或改用手动地址。"
	case 1:
		s := successes[0]
		result.Classification = NATOpenOrCone
		result.MappedIP = s.addr.IP
		result.MappedPort = s.addr.Port
		result.PublicAddr = s.addr.String()
		result.ProbedServers = []string{s.server}
		result.Explanation = fmt.Sprintf("仅一个 STUN 服务器（%s）可用，映射端口 %d，暂判为开放/锥形 NAT；因样本不足，未能完全排除对称 NAT。", s.server, s.addr.Port)
	default:
		a, b := successes[0], successes[1]
		result.MappedIP = a.addr.IP
		result.MappedPort = a.addr.Port
		result.PublicAddr = a.addr.String()
		result.ProbedServers = []string{a.server, b.server}
		if a.addr.Port == b.addr.Port {
			result.Classification = NATOpenOrCone
			result.Explanation = fmt.Sprintf("多个 STUN 服务器返回一致映射端口 %d，判为开放/锥形 NAT，公网直连可行。", a.addr.Port)
		} else {
			result.Classification = NATSymmetric
			result.Explanation = fmt.Sprintf("检测到对称 NAT（移动数据/蜂窝网络常见）：不同 STUN 服务器返回不同映射端口（%s→%d，%s→%d），无法直接打洞穿透，请改用 IPv6 直连或手动端口映射。", a.server, a.addr.Port, b.server, b.addr.Port)
		}
	}
	return result, nil
}
