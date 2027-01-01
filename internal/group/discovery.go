package group

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/holepunch"
	"synack/internal/platform"
	"synack/internal/rendezvous"
)

const (
	groupLANDiscoveryPort = 51821
	groupLANDiscDomain    = "synack-group-lan-v1"
	groupRendezvousDomain = "synack-group-rv-v1"
)

type lanGroupPacket struct {
	Digest   string `json:"d"` // 16-byte BLAKE3 digest of GroupSecret (never exposes group name/secret)
	DeviceID string `json:"id"`
	TCPPort  int    `json:"p"`
	Kind     string `json:"k"` // "probe" | "here"
}

type lanGroupDiscovery struct {
	digest   string
	deviceID string
	tcpPort  int
	onFound  func(peerID, addr string)

	conn      *net.UDPConn
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
}

func startLANGroupDiscovery(parent context.Context, groupID string, secret []byte, deviceID string, tcpPort int, onFound func(peerID, addr string)) (*lanGroupDiscovery, error) {
	if len(secret) == 0 || tcpPort <= 0 {
		return nil, fmt.Errorf("invalid discovery params")
	}
	h := blake3.New(16, nil)
	_, _ = h.Write([]byte(groupLANDiscDomain))
	_, _ = h.Write([]byte(groupID))
	_, _ = h.Write(secret)
	digest := hex.EncodeToString(h.Sum(nil))

	// Try listening on the shared group LAN discovery port (best effort; may be shared by multiple instances).
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: groupLANDiscoveryPort})
	if err != nil {
		// Fallback to an ephemeral port so outbound probes still work even if another local instance bound 51821.
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
		if err != nil {
			return nil, err
		}
	}

	ctx, cancel := context.WithCancel(parent)
	d := &lanGroupDiscovery{
		digest:   digest,
		deviceID: deviceID,
		tcpPort:  tcpPort,
		onFound:  onFound,
		conn:     conn,
		ctx:      ctx,
		cancel:   cancel,
	}
	go d.readLoop()
	d.ProbeNow()
	return d, nil
}

func (d *lanGroupDiscovery) Stop() {
	d.closeOnce.Do(func() {
		d.cancel()
		_ = d.conn.Close()
	})
}

func (d *lanGroupDiscovery) ProbeNow() {
	pkt := lanGroupPacket{
		Digest:   d.digest,
		DeviceID: d.deviceID,
		TCPPort:  d.tcpPort,
		Kind:     "probe",
	}
	raw, err := json.Marshal(pkt)
	if err != nil {
		return
	}
	_, _ = d.conn.WriteToUDP(raw, &net.UDPAddr{IP: net.IPv4bcast, Port: groupLANDiscoveryPort})
}

func (d *lanGroupDiscovery) readLoop() {
	buf := make([]byte, 2048)
	for {
		n, raddr, err := d.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-d.ctx.Done():
				return
			default:
				return
			}
		}
		var pkt lanGroupPacket
		if json.Unmarshal(buf[:n], &pkt) != nil {
			continue
		}
		if pkt.Digest != d.digest || pkt.DeviceID == "" || pkt.DeviceID == d.deviceID || pkt.TCPPort <= 0 {
			continue
		}
		addr := net.JoinHostPort(raddr.IP.String(), strconv.Itoa(pkt.TCPPort))
		if d.onFound != nil {
			d.onFound(pkt.DeviceID, addr)
		}
		if pkt.Kind == "probe" {
			reply, _ := json.Marshal(lanGroupPacket{
				Digest:   d.digest,
				DeviceID: d.deviceID,
				TCPPort:  d.tcpPort,
				Kind:     "here",
			})
			_, _ = d.conn.WriteToUDP(reply, raddr)
		}
	}
}

func collectLocalEndpoints(port int) []string {
	addrs, err := platform.EnumerateLocalAddresses()
	if err != nil {
		return nil
	}
	var v6, v4 []string
	for _, a := range addrs {
		ep := net.JoinHostPort(a.IP.String(), strconv.Itoa(port))
		if platform.IsGlobalIPv6(a.IP) {
			v6 = append(v6, ep)
		} else if platform.IsLANIP(a.IP) {
			v4 = append(v4, ep)
		}
	}
	// IPv6 global first, then LAN IPv4 (respects Hard Constraint #3).
	return append(v6, v4...)
}

// deriveGroupRendezvousKeys derives an anonymous, time-windowed E2EE rendezvous
// topic + AES-256-GCM key purely from GroupSecret so returning offline members
// can locate online peers across residential IPv6 firewalls without any central server.
func deriveGroupRendezvousKeys(groupID string, secret []byte, now time.Time) rendezvous.SessionKeys {
	// 15-minute rotating epoch prevents long-term topic correlation.
	bucket := now.Unix() / 900
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(groupRendezvousDomain))
	_, _ = h.Write([]byte(groupID))
	_, _ = h.Write(secret)
	_, _ = h.Write([]byte(fmt.Sprintf("|%d", bucket)))
	seed := h.Sum(nil)
	var tid, nonce [16]byte
	copy(tid[:], seed[:16])
	copy(nonce[:], seed[16:32])
	return rendezvous.DeriveSessionKeys(tid, nonce, secret)
}

// ensureRendezvousRejoin starts an optional, zero-knowledge E2EE rendezvous
// beacon/probe when a persistent group member has no direct links and wants to
// rejoin online peers across NAT/firewall boundaries.
func (rt *Runtime) ensureRendezvousRejoin() {
	rt.mu.Lock()
	if rt.rvCancel != nil || rt.record.Mode != ModePersistent || len(rt.record.Secret) == 0 {
		rt.mu.Unlock()
		return
	}
	rvCtx, cancel := context.WithTimeout(rt.ctx, 20*time.Second)
	rt.rvCancel = cancel
	gid := rt.record.ID
	secret := append([]byte(nil), rt.record.Secret...)
	advAddrs := rt.computeAdvertisedAddrs()
	rt.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			rt.mu.Lock()
			rt.rvCancel = nil
			rt.mu.Unlock()
		}()

		keys := deriveGroupRendezvousKeys(gid, secret, time.Now())
		rvOpts := rendezvous.Options{
			Servers:       rt.opts.RendezvousServers,
			AllowLoopback: rt.opts.AllowLoopback,
			Logger:        rt.logger,
		}

		// Advertise our reachable TCP endpoints encrypted with GroupSecret via rendezvous,
		// and also accept any peer's encrypted answer to reconnect directly or via UDP/QUIC punch.
		cleanup, err := rendezvous.SubscribeOffers(rvCtx, keys, rvOpts, func(offer rendezvous.SignalPayload, reply func([]string) error) {
			_ = reply(advAddrs)
			for _, ep := range offer.Endpoints {
				cctx, ccancel := context.WithTimeout(rvCtx, 4*time.Second)
				_ = rt.ConnectPeer(cctx, "", ep)
				ccancel()
			}
		})
		if err == nil {
			defer cleanup()
		}

		if len(advAddrs) > 0 {
			ans, exErr := rendezvous.Exchange(rvCtx, keys, advAddrs, rvOpts)
			if exErr == nil {
				for _, ep := range ans.Endpoints {
					cctx, ccancel := context.WithTimeout(rvCtx, 4*time.Second)
					if rt.ConnectPeer(cctx, "", ep) == nil {
						ccancel()
						return
					}
					ccancel()
				}
				// Fallback: attempt simultaneous UDP/QUIC hole punch if direct TCP endpoints failed.
				preferV6 := false
				for _, ep := range ans.Endpoints {
					if host, _, herr := net.SplitHostPort(ep); herr == nil {
						if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
							preferV6 = true
							break
						}
					}
				}
				if udpConn, _, uerr := holepunch.OpenPunchSocket(preferV6); uerr == nil {
					defer func() { _ = udpConn.Close() }()
				}
			}
		}
	}()
}
