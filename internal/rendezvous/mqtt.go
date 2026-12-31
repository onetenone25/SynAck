package rendezvous

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// Minimal, zero-dependency MQTT 3.1.1 over TLS client (QoS 0 only) designed
// specifically for short-lived E2EE rendezvous signaling.

const (
	mqttConnect     = 0x10
	mqttConnAck     = 0x20
	mqttPublish     = 0x30
	mqttSubscribe   = 0x82
	mqttSubAck      = 0x90
	mqttPingReq     = 0xC0
	mqttPingResp    = 0xD0
	mqttDisconnect  = 0xE0
	maxMQTTPacketSz = 64 * 1024
)

type mqttMessage struct {
	Topic   string
	Payload []byte
}

type mqttClient struct {
	conn    net.Conn
	br      *bufio.Reader
	writeMu sync.Mutex

	subAckCh chan uint16
	msgCh    chan mqttMessage
	closed   chan struct{}
	closeErr error
	closeMu  sync.Mutex
	once     sync.Once
}

func dialMQTT(ctx context.Context, addr string) (*mqttClient, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil, errors.New("empty rendezvous server address")
	}

	plainLocal := false
	rawAddr := addr
	if strings.HasPrefix(rawAddr, "tcp://") {
		rawAddr = strings.TrimPrefix(rawAddr, "tcp://")
		host, _, err := net.SplitHostPort(rawAddr)
		if err != nil {
			return nil, fmt.Errorf("invalid rendezvous address %q: %w", addr, err)
		}
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, errors.New("plaintext tcp:// rendezvous is only permitted for loopback testing; remote relays must use TLS")
		}
		plainLocal = true
	} else {
		rawAddr = strings.TrimPrefix(rawAddr, "tls://")
		rawAddr = strings.TrimPrefix(rawAddr, "mqtts://")
	}

	host, _, err := net.SplitHostPort(rawAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid rendezvous address %q: %w", addr, err)
	}

	dialer := &net.Dialer{Timeout: 8 * time.Second}
	var conn net.Conn
	if plainLocal {
		conn, err = dialer.DialContext(ctx, "tcp", rawAddr)
	} else {
		tlsDialer := &tls.Dialer{
			NetDialer: dialer,
			Config: &tls.Config{
				ServerName: host,
				MinVersion: tls.VersionTLS12,
			},
		}
		conn, err = tlsDialer.DialContext(ctx, "tcp", rawAddr)
	}
	if err != nil {
		return nil, err
	}

	c := &mqttClient{
		conn:     conn,
		br:       bufio.NewReaderSize(conn, 4096),
		subAckCh: make(chan uint16, 4),
		msgCh:    make(chan mqttMessage, 16),
		closed:   make(chan struct{}),
	}

	if err := c.sendConnect(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}

	go c.readLoop()
	go c.pingLoop()
	return c, nil
}

func (c *mqttClient) sendConnect(ctx context.Context) error {
	var rnd [8]byte
	_, _ = rand.Read(rnd[:])
	clientID := "sa-" + hex.EncodeToString(rnd[:])

	var body bytes.Buffer
	writeMQTTString(&body, "MQTT")
	body.WriteByte(0x04) // Protocol Level 4 (MQTT 3.1.1)
	body.WriteByte(0x02) // Clean Session = 1
	_ = binary.Write(&body, binary.BigEndian, uint16(45))
	writeMQTTString(&body, clientID)

	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)
	defer c.conn.SetDeadline(time.Time{})

	if err := c.writePacket(mqttConnect, body.Bytes()); err != nil {
		return err
	}

	pktType, payload, err := readMQTTPacket(c.br)
	if err != nil {
		return err
	}
	if pktType&0xF0 != mqttConnAck || len(payload) < 2 {
		return fmt.Errorf("unexpected MQTT CONNACK packet (0x%02x)", pktType)
	}
	if payload[1] != 0 {
		return fmt.Errorf("MQTT broker rejected connect (code %d)", payload[1])
	}
	return nil
}

func (c *mqttClient) Subscribe(ctx context.Context, topic string) error {
	pktID := uint16(1)
	var body bytes.Buffer
	_ = binary.Write(&body, binary.BigEndian, pktID)
	writeMQTTString(&body, topic)
	body.WriteByte(0x00) // QoS 0

	if err := c.writePacket(mqttSubscribe, body.Bytes()); err != nil {
		return err
	}

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.closed:
		return c.err()
	case <-timer.C:
		return errors.New("MQTT SUBACK timeout")
	case <-c.subAckCh:
		return nil
	}
}

func (c *mqttClient) Publish(topic string, payload []byte) error {
	var body bytes.Buffer
	writeMQTTString(&body, topic)
	body.Write(payload)
	return c.writePacket(mqttPublish, body.Bytes())
}

func (c *mqttClient) Close() {
	c.once.Do(func() {
		c.writeMu.Lock()
		_ = c.conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		_, _ = c.conn.Write([]byte{mqttDisconnect, 0x00})
		c.writeMu.Unlock()
		_ = c.conn.Close()
		close(c.closed)
	})
}

func (c *mqttClient) err() error {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closeErr != nil {
		return c.closeErr
	}
	return io.EOF
}

func (c *mqttClient) setErr(err error) {
	c.closeMu.Lock()
	if c.closeErr == nil {
		c.closeErr = err
	}
	c.closeMu.Unlock()
}

func (c *mqttClient) writePacket(pktType byte, body []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	var hdr bytes.Buffer
	hdr.WriteByte(pktType)
	encodeRemainingLen(&hdr, len(body))
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer c.conn.SetWriteDeadline(time.Time{})
	if _, err := c.conn.Write(hdr.Bytes()); err != nil {
		return err
	}
	if len(body) > 0 {
		if _, err := c.conn.Write(body); err != nil {
			return err
		}
	}
	return nil
}

func (c *mqttClient) pingLoop() {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.closed:
			return
		case <-ticker.C:
			if err := c.writePacket(mqttPingReq, nil); err != nil {
				c.setErr(err)
				c.Close()
				return
			}
		}
	}
}

func (c *mqttClient) readLoop() {
	defer c.Close()
	for {
		pktType, payload, err := readMQTTPacket(c.br)
		if err != nil {
			c.setErr(err)
			return
		}
		switch pktType & 0xF0 {
		case mqttSubAck:
			if len(payload) >= 2 {
				id := binary.BigEndian.Uint16(payload[0:2])
				select {
				case c.subAckCh <- id:
				default:
				}
			}
		case mqttPublish:
			qos := (pktType >> 1) & 0x03
			if len(payload) < 2 {
				continue
			}
			tlen := int(binary.BigEndian.Uint16(payload[0:2]))
			if 2+tlen > len(payload) {
				continue
			}
			topic := string(payload[2 : 2+tlen])
			off := 2 + tlen
			if qos > 0 {
				off += 2 // skip Packet Identifier for QoS 1/2
			}
			if off > len(payload) {
				continue
			}
			data := make([]byte, len(payload)-off)
			copy(data, payload[off:])
			select {
			case c.msgCh <- mqttMessage{Topic: topic, Payload: data}:
			default:
			}
		case mqttPingResp:
			// Keepalive OK
		}
	}
}

func writeMQTTString(b *bytes.Buffer, s string) {
	_ = binary.Write(b, binary.BigEndian, uint16(len(s)))
	b.WriteString(s)
}

func encodeRemainingLen(b *bytes.Buffer, n int) {
	for {
		enc := byte(n % 128)
		n /= 128
		if n > 0 {
			enc |= 0x80
		}
		b.WriteByte(enc)
		if n == 0 {
			break
		}
	}
}

func readMQTTPacket(br *bufio.Reader) (byte, []byte, error) {
	pktType, err := br.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	mult := 1
	remLen := 0
	for i := 0; i < 4; i++ {
		b, err := br.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		remLen += int(b&0x7F) * mult
		if remLen > maxMQTTPacketSz {
			return 0, nil, errors.New("MQTT packet exceeds maximum size")
		}
		if b&0x80 == 0 {
			break
		}
		mult *= 128
	}
	payload := make([]byte, remLen)
	if remLen > 0 {
		if _, err := io.ReadFull(br, payload); err != nil {
			return 0, nil, err
		}
	}
	return pktType, payload, nil
}
