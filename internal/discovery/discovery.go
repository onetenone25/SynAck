package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"synack/internal/logx"
	"synack/internal/platform"
	"synack/internal/version"
)

const (
	// DefaultPort is the UDP port used for LAN discovery beacons.
	DefaultPort = 49150
	// DefaultMulticastGroup is a link-local administrative multicast address for LAN discovery.
	DefaultMulticastGroup = "239.255.42.99"
	beaconMagic           = "SYNACK1"
	defaultBeaconInterval = 2 * time.Second
	defaultPeerTTL        = 8 * time.Second
)

// Beacon is the minimal UDP discovery payload.
// Per Section 6, it intentionally omits OS version, hardware model, and unnecessary metadata.
type Beacon struct {
	Magic           string `json:"magic"`
	ProtocolVersion string `json:"protocol_version"`
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	PubKeyFP        string `json:"pubkey_fp"`
	TCPPort         int    `json:"tcp_port"`
}

// Peer represents a discovered device on the same LAN.
type Peer struct {
	DeviceID        string
	DeviceName      string
	PubKeyFP        string
	ProtocolVersion string
	IP              net.IP
	TCPPort         int
	LastSeen        time.Time
}

// Addr returns host:port ready for net.Dial.
func (p Peer) Addr() string {
	return net.JoinHostPort(p.IP.String(), fmt.Sprintf("%d", p.TCPPort))
}

// Broadcaster periodically announces this device on the LAN ONLY while running.
// Per Section 5 & 14: discoverable MUST default to OFF; stopping immediately closes
// all sockets and exits its goroutine (0% idle CPU).
type Broadcaster struct {
	beacon   Beacon
	port     int
	interval time.Duration
	logger   *logx.Logger

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// NewBroadcaster constructs a stopped Broadcaster. Call Start to begin announcing.
func NewBroadcaster(deviceID, deviceName, pubKeyFP string, tcpPort int, port int, logger *logx.Logger) *Broadcaster {
	if port <= 0 {
		port = DefaultPort
	}
	if logger == nil {
		logger = logx.NewNop()
	}
	return &Broadcaster{
		beacon: Beacon{
			Magic:           beaconMagic,
			ProtocolVersion: version.ProtocolVersion,
			DeviceID:        deviceID,
			DeviceName:      deviceName,
			PubKeyFP:        pubKeyFP,
			TCPPort:         tcpPort,
		},
		port:     port,
		interval: defaultBeaconInterval,
		logger:   logger,
	}
}

// Start begins broadcasting LAN beacons until ctx is cancelled or Stop is called.
func (b *Broadcaster) Start(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		return nil // already running
	}

	payload, err := json.Marshal(b.beacon)
	if err != nil {
		return err
	}

	type boundSender struct {
		conn    *net.UDPConn
		targets []*net.UDPAddr
		iface   string
	}
	var senders []boundSender

	// Bind one UDP sender per real (non-virtual) IPv4 LAN interface so Windows/Linux hosts
	// with VPN/TUN/Hyper-V virtual NICs (e.g. Meta, UU P2P, vEthernet) always transmit
	// directed subnet broadcasts (e.g. 192.168.1.255) out the actual physical LAN NIC!
	if addrs, enumErr := platform.EnumerateLocalAddresses(); enumErr == nil {
		seenIP := make(map[string]bool)
		for _, a := range addrs {
			if a.IsVirtual || a.IsIPv6 {
				continue
			}
			v4 := a.IP.To4()
			if v4 == nil || seenIP[v4.String()] {
				continue
			}
			seenIP[v4.String()] = true
			c, lerr := net.ListenUDP("udp4", &net.UDPAddr{IP: v4, Port: 0})
			if lerr != nil {
				continue
			}
			var tgs []*net.UDPAddr
			if bcast := a.DirectedBroadcastIP(); bcast != nil {
				tgs = append(tgs, &net.UDPAddr{IP: bcast, Port: b.port})
			}
			tgs = append(tgs,
				&net.UDPAddr{IP: net.IPv4bcast, Port: b.port},
				&net.UDPAddr{IP: net.ParseIP(DefaultMulticastGroup), Port: b.port},
			)
			senders = append(senders, boundSender{conn: c, targets: tgs, iface: a.Interface})
		}
	}

	// Fallback single wildcard sender if no specific IPv4 NIC could be bound (e.g. isolated test env).
	if len(senders) == 0 {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
		if err != nil {
			return logx.NewError(logx.ErrDiscoveryStartFailed, "无法开启局域网发现广播", "请检查防火墙或本地网络权限", err)
		}
		senders = append(senders, boundSender{
			conn: conn,
			targets: []*net.UDPAddr{
				{IP: net.IPv4bcast, Port: b.port},
				{IP: net.ParseIP(DefaultMulticastGroup), Port: b.port},
			},
			iface: "default",
		})
	}

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	b.cancel = cancel
	b.done = done

	b.logger.Info("discovery", "broadcaster started", map[string]any{
		"udp_port":     b.port,
		"tcp_port":     b.beacon.TCPPort,
		"pubkey_fp":    b.beacon.PubKeyFP,
		"sender_count": len(senders),
	})

	go func() {
		defer close(done)
		defer func() {
			for _, s := range senders {
				_ = s.conn.Close()
			}
		}()

		sendOnce := func() {
			for _, s := range senders {
				for _, dst := range s.targets {
					if dst.IP == nil {
						continue
					}
					_, _ = s.conn.WriteToUDP(payload, dst)
				}
			}
		}

		sendOnce()
		ticker := time.NewTicker(b.interval)
		defer ticker.Stop()

		for {
			select {
			case <-runCtx.Done():
				b.logger.Info("discovery", "broadcaster stopped", nil)
				return
			case <-ticker.C:
				sendOnce()
			}
		}
	}()
	return nil
}

// Stop immediately terminates broadcasting and waits for socket cleanup.
func (b *Broadcaster) Stop() {
	b.mu.Lock()
	cancel := b.cancel
	done := b.done
	b.cancel = nil
	b.done = nil
	b.mu.Unlock()

	if cancel != nil {
		cancel()
		<-done
	}
}

// Scanner listens for LAN discovery beacons from other SynAck devices.
// Like Broadcaster, it opens zero sockets until Start is called and releases all resources on Stop.
type Scanner struct {
	selfDeviceID string
	port         int
	ttl          time.Duration
	logger       *logx.Logger
	onUpdate     func([]Peer)

	mu     sync.Mutex
	peers  map[string]Peer
	cancel context.CancelFunc
	done   chan struct{}
}

// NewScanner creates a stopped LAN Scanner.
func NewScanner(selfDeviceID string, port int, logger *logx.Logger, onUpdate func([]Peer)) *Scanner {
	if port <= 0 {
		port = DefaultPort
	}
	if logger == nil {
		logger = logx.NewNop()
	}
	return &Scanner{
		selfDeviceID: selfDeviceID,
		port:         port,
		ttl:          defaultPeerTTL,
		logger:       logger,
		onUpdate:     onUpdate,
		peers:        make(map[string]Peer),
	}
}

// Start opens the UDP listener and begins tracking nearby peers.
func (s *Scanner) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		return nil
	}

	// Listen on 0.0.0.0:port so directed subnet broadcasts (e.g. 192.168.1.255) and
	// 255.255.255.255 beacons are always received on Android, Linux, and Windows.
	// (Binding ListenMulticastUDP on Linux/Android restricts the socket to 239.x.x.x only,
	// dropping all standard LAN broadcasts and failing when Android Wi-Fi drops multicast.)
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: s.port})
	if err != nil {
		mcastAddr := &net.UDPAddr{IP: net.ParseIP(DefaultMulticastGroup), Port: s.port}
		conn, err = net.ListenMulticastUDP("udp4", nil, mcastAddr)
		if err != nil {
			return logx.NewError(logx.ErrDiscoveryStartFailed, "无法监听局域网设备广播", "请检查 UDP 端口是否被占用或防火墙放行", err)
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done

	s.logger.Info("discovery", "scanner started", map[string]any{"udp_port": s.port})

	go func() {
		defer close(done)
		defer conn.Close()

		// Close socket immediately on context cancellation to unblock ReadFromUDP.
		go func() {
			<-runCtx.Done()
			_ = conn.Close()
		}()

		buf := make([]byte, 2048)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				if runCtx.Err() != nil {
					s.logger.Info("discovery", "scanner stopped", nil)
					return
				}
				continue
			}
			var b Beacon
			if err := json.Unmarshal(buf[:n], &b); err != nil {
				continue
			}
			if b.Magic != beaconMagic || b.DeviceID == "" || b.TCPPort <= 0 {
				continue
			}
			if b.DeviceID == s.selfDeviceID {
				continue // Ignore our own beacon
			}

			s.mu.Lock()
			s.peers[b.DeviceID] = Peer{
				DeviceID:        b.DeviceID,
				DeviceName:      b.DeviceName,
				PubKeyFP:        b.PubKeyFP,
				ProtocolVersion: b.ProtocolVersion,
				IP:              src.IP,
				TCPPort:         b.TCPPort,
				LastSeen:        time.Now(),
			}
			list := s.snapshotLocked()
			s.mu.Unlock()

			if s.onUpdate != nil {
				s.onUpdate(list)
			}
		}
	}()
	return nil
}

// Stop closes the scanner socket and clears its goroutine immediately.
func (s *Scanner) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	done := s.done
	s.cancel = nil
	s.done = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
		<-done
	}
}

// Peers returns currently active (non-expired) LAN peers.
func (s *Scanner) Peers() []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Scanner) snapshotLocked() []Peer {
	now := time.Now()
	out := make([]Peer, 0, len(s.peers))
	for id, p := range s.peers {
		if now.Sub(p.LastSeen) > s.ttl {
			delete(s.peers, id)
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeviceName != out[j].DeviceName {
			return out[i].DeviceName < out[j].DeviceName
		}
		return out[i].DeviceID < out[j].DeviceID
	})
	return out
}
