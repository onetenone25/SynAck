package group

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Overlay frame types multiplexed over each peer-to-peer group link.
const (
	FrameLinkAuth      byte = 0x01
	FrameLinkAuthAck   byte = 0x02
	FramePing          byte = 0x03
	FramePong          byte = 0x04
	FrameGossip        byte = 0x05
	FrameCircuitOpen   byte = 0x10
	FrameCircuitReady  byte = 0x11
	FrameCircuitData   byte = 0x12
	FrameCircuitClose  byte = 0x13
	FrameJoinRequest   byte = 0x20
	FrameJoinChallenge byte = 0x21
	FrameJoinApproved  byte = 0x22
	FrameJoinRejected  byte = 0x23
)

const (
	maxFramePayloadSize = 256 * 1024 // 256 KiB per frame (bounded memory)
	circuitChunkSize    = 32 * 1024  // 32 KiB per relay data frame
	circuitRecvQueueLen = 128        // ~4 MiB bounded in-flight buffer per circuit
)

// Frame is the wire envelope on a group overlay link:
// [1B Type][4B BigEndian Length][Payload].
type Frame struct {
	Type    byte
	Payload []byte
}

// WriteFrame writes a single length-prefixed frame to w.
func WriteFrame(w io.Writer, frameType byte, payload []byte) error {
	if len(payload) > maxFramePayloadSize {
		return fmt.Errorf("group frame too large: %d", len(payload))
	}
	var hdr [5]byte
	hdr[0] = frameType
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// WriteJSONFrame marshals v as JSON and writes it as a frame.
func WriteJSONFrame(w io.Writer, frameType byte, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFrame(w, frameType, raw)
}

// ReadFrame reads a single length-prefixed frame from r.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	n := binary.BigEndian.Uint32(hdr[1:5])
	if n > maxFramePayloadSize {
		return Frame{}, fmt.Errorf("group frame exceeds max size (%d)", n)
	}
	var payload []byte
	if n > 0 {
		payload = make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return Frame{}, err
		}
	}
	return Frame{Type: hdr[0], Payload: payload}, nil
}

// Wire payloads for control and circuit frames.

type linkAuthPayload struct {
	GroupID     string           `json:"group_id"`
	DeviceID    string           `json:"device_id"`
	DeviceName  string           `json:"device_name"`
	PublicKey   []byte           `json:"public_key"`
	ListenAddrs []string         `json:"listen_addrs,omitempty"`
	Caps        NodeCapabilities `json:"caps"`
	Signature   []byte           `json:"signature"` // Signs linkAuthSignDomain || GroupID || EKM
}

type pingPayload struct {
	SentAtMs int64 `json:"t"`
}

type gossipPayload struct {
	GroupID       string              `json:"group_id"`
	States        []*LinkState        `json:"states,omitempty"`
	Members       []*MemberRecord     `json:"members,omitempty"`
	PendingJoins  []PendingJoinNotice `json:"pending_joins,omitempty"`
	ResolvedJoins []string            `json:"resolved_joins,omitempty"` // RequestIDs dismissed everywhere
}

type circuitOpenPayload struct {
	CircuitID string   `json:"cid"`
	Purpose   string   `json:"purpose"` // "transfer" | "join_verify"
	RequestID string   `json:"req_id,omitempty"`
	Path      []string `json:"path"`
	HopIndex  int      `json:"hop"`
}

type circuitReadyPayload struct {
	CircuitID string `json:"cid"`
	OK        bool   `json:"ok"`
	Error     string `json:"err,omitempty"`
}

type circuitClosePayload struct {
	CircuitID string `json:"cid"`
	Reason    string `json:"reason,omitempty"`
}

type joinRequestPayload struct {
	GroupID    string `json:"group_id"`
	RequestID  string `json:"request_id"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	PublicKey  []byte `json:"public_key"`
}

type joinApprovedPayload struct {
	Group  *GroupRecord `json:"group"`
	Notice string       `json:"notice,omitempty"`
}

type joinRejectedPayload struct {
	Reason string `json:"reason"`
}

// CircuitData encoding: [1B cidLen][cidBytes][opaque payload bytes].
// Binary framing avoids JSON/Base64 overhead on high-throughput file relays.
func encodeCircuitData(circuitID string, data []byte) []byte {
	cidLen := len(circuitID)
	buf := make([]byte, 1+cidLen+len(data))
	buf[0] = byte(cidLen)
	copy(buf[1:1+cidLen], circuitID)
	copy(buf[1+cidLen:], data)
	return buf
}

func decodeCircuitData(raw []byte) (string, []byte, error) {
	if len(raw) < 2 {
		return "", nil, errors.New("short circuit data frame")
	}
	cidLen := int(raw[0])
	if cidLen == 0 || 1+cidLen > len(raw) {
		return "", nil, errors.New("corrupt circuit data header")
	}
	return string(raw[1 : 1+cidLen]), raw[1+cidLen:], nil
}

type overlayAddr struct {
	peerID string
}

func (a overlayAddr) Network() string { return "synack-group" }
func (a overlayAddr) String() string  { return "group://" + a.peerID }

// CircuitConn adapts a multi-hop overlay circuit to a standard net.Conn so
// nested end-to-end TLS 1.3 and SynAck's existing transfer engine work natively
// across 1-hop direct or N-hop relayed/reverse-ring paths.
type CircuitConn struct {
	id         string
	localAddr  net.Addr
	remoteAddr net.Addr
	writeFn    func([]byte) error
	closeFn    func()

	recvCh chan []byte
	buf    []byte

	mu          sync.Mutex
	closed      bool
	readDead    time.Time
	writeDead   time.Time
	deadNotify  chan struct{}
	closeOnce   sync.Once
	closedCh    chan struct{}
	remoteClose bool
}

func newCircuitConn(id, localPeer, remotePeer string, writeFn func([]byte) error, closeFn func()) *CircuitConn {
	return &CircuitConn{
		id:         id,
		localAddr:  overlayAddr{peerID: localPeer},
		remoteAddr: overlayAddr{peerID: remotePeer},
		writeFn:    writeFn,
		closeFn:    closeFn,
		recvCh:     make(chan []byte, circuitRecvQueueLen),
		deadNotify: make(chan struct{}),
		closedCh:   make(chan struct{}),
	}
}

// pushData delivers incoming opaque bytes from the overlay link into this circuit.
func (c *CircuitConn) pushData(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	select {
	case <-c.closedCh:
		return false
	case c.recvCh <- cp:
		return true
	}
}

// closeFromRemote marks the circuit closed by the remote side (EOF for readers).
func (c *CircuitConn) closeFromRemote() {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.remoteClose = true
		c.mu.Unlock()
		close(c.closedCh)
	})
}

func (c *CircuitConn) Read(p []byte) (int, error) {
	if len(c.buf) > 0 {
		n := copy(p, c.buf)
		c.buf = c.buf[n:]
		return n, nil
	}

	// Drain buffered data before reporting EOF on remote close.
	select {
	case chunk := <-c.recvCh:
		n := copy(p, chunk)
		if n < len(chunk) {
			c.buf = chunk[n:]
		}
		return n, nil
	default:
	}

	for {
		c.mu.Lock()
		dead := c.readDead
		notify := c.deadNotify
		closed := c.closed
		c.mu.Unlock()

		if closed {
			select {
			case chunk := <-c.recvCh:
				n := copy(p, chunk)
				if n < len(chunk) {
					c.buf = chunk[n:]
				}
				return n, nil
			default:
				return 0, io.EOF
			}
		}

		var timer *time.Timer
		var timeoutCh <-chan time.Time
		if !dead.IsZero() {
			wait := time.Until(dead)
			if wait <= 0 {
				return 0, &timeoutErr{}
			}
			timer = time.NewTimer(wait)
			timeoutCh = timer.C
		}

		select {
		case chunk := <-c.recvCh:
			if timer != nil {
				timer.Stop()
			}
			n := copy(p, chunk)
			if n < len(chunk) {
				c.buf = chunk[n:]
			}
			return n, nil
		case <-c.closedCh:
			if timer != nil {
				timer.Stop()
			}
			select {
			case chunk := <-c.recvCh:
				n := copy(p, chunk)
				if n < len(chunk) {
					c.buf = chunk[n:]
				}
				return n, nil
			default:
				return 0, io.EOF
			}
		case <-notify:
			if timer != nil {
				timer.Stop()
			}
		case <-timeoutCh:
			return 0, &timeoutErr{}
		}
	}
}

func (c *CircuitConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	dead := c.writeDead
	c.mu.Unlock()

	if !dead.IsZero() && !time.Now().Before(dead) {
		return 0, &timeoutErr{}
	}

	written := 0
	for written < len(p) {
		end := written + circuitChunkSize
		if end > len(p) {
			end = len(p)
		}
		if err := c.writeFn(p[written:end]); err != nil {
			return written, err
		}
		written = end
	}
	return written, nil
}

func (c *CircuitConn) Close() error {
	var callClose bool
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		close(c.closedCh)
		callClose = true
	})
	if callClose && c.closeFn != nil {
		c.closeFn()
	}
	return nil
}

func (c *CircuitConn) LocalAddr() net.Addr  { return c.localAddr }
func (c *CircuitConn) RemoteAddr() net.Addr { return c.remoteAddr }

func (c *CircuitConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDead = t
	c.writeDead = t
	close(c.deadNotify)
	c.deadNotify = make(chan struct{})
	c.mu.Unlock()
	return nil
}

func (c *CircuitConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDead = t
	close(c.deadNotify)
	c.deadNotify = make(chan struct{})
	c.mu.Unlock()
	return nil
}

func (c *CircuitConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.writeDead = t
	c.mu.Unlock()
	return nil
}

type timeoutErr struct{}

func (*timeoutErr) Error() string   { return "i/o timeout" }
func (*timeoutErr) Timeout() bool   { return true }
func (*timeoutErr) Temporary() bool { return true }
