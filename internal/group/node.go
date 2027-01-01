package group

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/store"
	"synack/internal/transfer"
)

const (
	defaultPingInterval      = 3 * time.Second
	defaultRebalanceInterval = 2 * time.Second
	defaultReconnectInterval = 4 * time.Second
	defaultLinkTimeout       = 10 * time.Second
	defaultCircuitOpenWait   = 10 * time.Second
	defaultJoinWait          = 3 * time.Minute
)

// TargetSendResult summarizes one recipient's outcome in a multi-target or broadcast group send.
type TargetSendResult struct {
	PeerID   string   `json:"peer_id"`
	PeerName string   `json:"peer_name"`
	Path     []string `json:"path,omitempty"`
	HopCount int      `json:"hop_count"`
	Success  bool     `json:"success"`
	Error    string   `json:"error,omitempty"`
}

// ReceiveEvent is emitted after a group file reception completes.
type ReceiveEvent struct {
	GroupID   string
	GroupName string
	PeerID    string
	PeerName  string
	Result    *transfer.ReceiveResult
}

// RuntimeOptions configures a running Group Runtime node.
type RuntimeOptions struct {
	Identity          *crypto.Identity
	DeviceName        string
	Capabilities      NodeCapabilities
	ListenAddr        string // e.g. ":0" or "127.0.0.1:0"
	AdvertisedAddrs   []string
	SaveDir           string
	ConflictPolicy    store.ConflictPolicy
	Store             *Store
	Logger            *logx.Logger
	PingInterval      time.Duration
	RebalanceInterval time.Duration
	ReconnectInterval time.Duration
	LinkStateTTL      time.Duration
	EnableRendezvous  bool
	RendezvousServers []string
	AllowLoopback     bool

	// Hooks for UI / Service integration
	OnChanged         func(GroupSnapshot)
	OnAcceptManifest  func(ctx context.Context, groupID, peerID, peerName string, m manifest.Manifest) (bool, error)
	OnProgress        func(groupID, peerID, peerName string, p transfer.Progress)
	OnReceiveComplete func(ev ReceiveEvent)

	// Optional test hooks for deterministic network fault / blind-relay assertions.
	DialFunc     func(ctx context.Context, targetPeerID, addr string) (net.Conn, error)
	RelaySniffer func(hopDeviceID, circuitID string, rawPayload []byte)
}

type peerLink struct {
	peerID     string
	peerName   string
	remote     string
	isOutbound bool
	ch         *crypto.Channel
	writeMu    sync.Mutex
	closeOnce  sync.Once
	closed     chan struct{}
	rttMs      atomic.Int64
	lastSeenMs atomic.Int64
}

func (l *peerLink) sendFrame(frameType byte, payload []byte) error {
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	_ = l.ch.SetWriteDeadline(time.Now().Add(defaultLinkTimeout))
	defer func() { _ = l.ch.SetWriteDeadline(time.Time{}) }()
	return WriteFrame(l.ch, frameType, payload)
}

func (l *peerLink) sendJSON(frameType byte, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return l.sendFrame(frameType, raw)
}

func (l *peerLink) close() {
	l.closeOnce.Do(func() {
		close(l.closed)
		_ = l.ch.Close()
	})
}

type relayForward struct {
	circuitID string
	prevPeer  string
	nextPeer  string
}

type hostedJoin struct {
	notice   PendingJoinNotice
	pubKey   ed25519.PublicKey
	ch       *crypto.Channel
	decideCh chan joinDecision
	doneCh   chan struct{}
}

type joinDecision struct {
	approved bool
	reason   string
	member   *MemberRecord
}

// Runtime runs one active SynAck group overlay on this device.
type Runtime struct {
	opts   RuntimeOptions
	selfID string
	logger *logx.Logger

	mu            sync.RWMutex
	record        *GroupRecord
	links         map[string]*peerLink
	states        map[string]*LinkState
	localSeq      uint64
	pendingJoins  map[string]PendingJoinNotice
	resolvedJoins map[string]int64 // requestID -> resolved unix sec
	hostedJoins   map[string]*hostedJoin

	circuitsMu    sync.Mutex
	circuits      map[string]*CircuitConn
	circuitWaiter map[string]chan circuitReadyPayload
	relays        map[string]*relayForward

	ln         net.Listener
	listenAddr string
	listenPort int
	lanDisc    *lanGroupDiscovery
	rvCancel   context.CancelFunc

	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
}

// StartRuntime binds the group's overlay listener and launches heartbeat,
// Hub+Ring topology rebalancing, gossip, and persistent auto-rejoin loops.
func StartRuntime(parent context.Context, rec *GroupRecord, opts RuntimeOptions) (*Runtime, error) {
	if rec == nil || opts.Identity == nil {
		return nil, errors.New("group record and identity are required")
	}
	if opts.Logger == nil {
		opts.Logger = logx.NewNop()
	}
	if opts.PingInterval <= 0 {
		opts.PingInterval = defaultPingInterval
	}
	if opts.RebalanceInterval <= 0 {
		opts.RebalanceInterval = defaultRebalanceInterval
	}
	if opts.ReconnectInterval <= 0 {
		opts.ReconnectInterval = defaultReconnectInterval
	}
	if opts.LinkStateTTL <= 0 {
		opts.LinkStateTTL = LinkStateTTL
	}
	if opts.DeviceName == "" {
		opts.DeviceName = "SynAck-" + opts.Identity.Fingerprint()
	}
	if opts.Capabilities.OnlineSince == 0 {
		opts.Capabilities.OnlineSince = time.Now().Unix()
	}
	listenSpec := opts.ListenAddr
	if listenSpec == "" {
		listenSpec = ":0"
	}
	ln, err := net.Listen("tcp", listenSpec)
	if err != nil {
		return nil, fmt.Errorf("group listen %s: %w", listenSpec, err)
	}
	tcpAddr, _ := ln.Addr().(*net.TCPAddr)
	port := 0
	if tcpAddr != nil {
		port = tcpAddr.Port
	}

	ctx, cancel := context.WithCancel(parent)
	selfID := opts.Identity.DeviceID()

	rt := &Runtime{
		opts:          opts,
		selfID:        selfID,
		logger:        opts.Logger,
		record:        rec.Clone(),
		links:         make(map[string]*peerLink),
		states:        make(map[string]*LinkState),
		pendingJoins:  make(map[string]PendingJoinNotice),
		resolvedJoins: make(map[string]int64),
		hostedJoins:   make(map[string]*hostedJoin),
		circuits:      make(map[string]*CircuitConn),
		circuitWaiter: make(map[string]chan circuitReadyPayload),
		relays:        make(map[string]*relayForward),
		ln:            ln,
		listenAddr:    ln.Addr().String(),
		listenPort:    port,
		ctx:           ctx,
		cancel:        cancel,
	}

	// Build advertised endpoints (explicit overrides + detected LAN/IPv6 + listener addr).
	advAddrs := rt.computeAdvertisedAddrs()
	if selfMember, ok := rt.record.Members[selfID]; ok {
		selfMember.Name = opts.DeviceName
		selfMember.LastAddrs = mergeUniqueStrings(selfMember.LastAddrs, advAddrs, 8)
	}
	rt.states[selfID] = &LinkState{
		DeviceID:    selfID,
		Seq:         1,
		Neighbors:   make(map[string]int64),
		Caps:        opts.Capabilities,
		ListenAddrs: advAddrs,
		UpdatedAt:   time.Now().UnixMilli(),
	}
	rt.localSeq = 1
	rt.persistLocked()

	rt.wg.Add(1)
	go rt.acceptLoop()
	rt.wg.Add(1)
	go rt.maintenanceLoop()

	if rec.Mode == ModePersistent && !opts.AllowLoopback {
		if disc, derr := startLANGroupDiscovery(ctx, rec.ID, rec.Secret, selfID, port, func(peerID, addr string) {
			rt.onDiscoveredMember(peerID, addr)
		}); derr == nil {
			rt.lanDisc = disc
		}
	}

	rt.emitSnapshot()
	return rt, nil
}

// ListenAddr returns the bound overlay TCP address (host:port).
func (rt *Runtime) ListenAddr() string {
	return rt.listenAddr
}

// ListenPort returns the bound overlay TCP port.
func (rt *Runtime) ListenPort() int {
	return rt.listenPort
}

// GroupID returns this runtime's group ID.
func (rt *Runtime) GroupID() string {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.record.ID
}

// Record returns a defensive copy of the current group record.
func (rt *Runtime) Record() *GroupRecord {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.record.Clone()
}

// Close shuts down the overlay listener, links, circuits, and background loops.
func (rt *Runtime) Close() error {
	rt.closeOnce.Do(func() {
		rt.cancel()
		_ = rt.ln.Close()
		if rt.lanDisc != nil {
			rt.lanDisc.Stop()
		}
		rt.mu.Lock()
		if rt.rvCancel != nil {
			rt.rvCancel()
			rt.rvCancel = nil
		}
		for _, l := range rt.links {
			l.close()
		}
		rt.links = make(map[string]*peerLink)
		for _, hj := range rt.hostedJoins {
			_ = hj.ch.Close()
		}
		rt.hostedJoins = make(map[string]*hostedJoin)
		rt.mu.Unlock()

		rt.circuitsMu.Lock()
		for _, c := range rt.circuits {
			c.closeFromRemote()
		}
		rt.circuits = make(map[string]*CircuitConn)
		rt.relays = make(map[string]*relayForward)
		rt.circuitsMu.Unlock()
	})
	rt.wg.Wait()
	return nil
}

// Leave voluntarily signs a leave record, gossips it to peers, shuts down, and
// removes the persistent group from local storage.
func (rt *Runtime) Leave() error {
	rt.mu.Lock()
	if m, ok := rt.record.Members[rt.selfID]; ok && !m.Removed {
		_ = SignSelfLeave(rt.record.ID, rt.opts.Identity, m, time.Now().Unix())
		rt.broadcastGossipLocked(&gossipPayload{
			GroupID: rt.record.ID,
			Members: []*MemberRecord{m.Clone()},
		}, "")
	}
	groupID := rt.record.ID
	rt.mu.Unlock()

	time.Sleep(120 * time.Millisecond)
	_ = rt.Close()
	if rt.opts.Store != nil {
		return rt.opts.Store.Delete(groupID)
	}
	return nil
}

// BuildInvite creates a signed invite code advertising this node (plus other
// known online members' endpoints as fallbacks) so a newcomer can join.
func (rt *Runtime) BuildInvite(ttl time.Duration) (string, *InviteCode, error) {
	rt.mu.RLock()
	rec := rt.record.Clone()
	var eps []string
	if ls := rt.states[rt.selfID]; ls != nil {
		eps = append(eps, ls.ListenAddrs...)
	}
	for id, ls := range rt.states {
		if id == rt.selfID || ls == nil {
			continue
		}
		eps = append(eps, ls.ListenAddrs...)
	}
	rt.mu.RUnlock()
	return BuildInviteCode(rec, rt.opts.Identity, rt.opts.DeviceName, eps, ttl)
}

// ConnectPeer dials a specific group member directly by address and authenticates
// an overlay link. Used for initial bootstrap, topology rebalancing, and rejoin.
func (rt *Runtime) ConnectPeer(ctx context.Context, targetPeerID, addr string) error {
	if targetPeerID == rt.selfID || addr == "" {
		return nil
	}
	rt.mu.RLock()
	if _, exists := rt.links[targetPeerID]; exists {
		rt.mu.RUnlock()
		return nil
	}
	rt.mu.RUnlock()

	rawConn, err := rt.dialRaw(ctx, targetPeerID, addr)
	if err != nil {
		return err
	}
	ch, err := crypto.WrapTLSClient(rawConn, defaultLinkTimeout)
	if err != nil {
		_ = rawConn.Close()
		return err
	}

	peerID, peerName, peerCaps, peerAddrs, err := rt.authLinkClient(ch)
	if err != nil {
		_ = ch.Close()
		return err
	}
	if targetPeerID != "" && peerID != targetPeerID {
		_ = ch.Close()
		return fmt.Errorf("connected to unexpected peer %s (want %s)", peerID, targetPeerID)
	}
	rt.attachLink(peerID, peerName, addr, true, ch, peerCaps, peerAddrs)
	return nil
}

// DropPeerLink forcibly severs the direct link to peerID (useful for diagnostics
// and automated link-cut / reverse-ring rerouting tests).
func (rt *Runtime) DropPeerLink(peerID string) bool {
	rt.mu.Lock()
	l, ok := rt.links[peerID]
	rt.mu.Unlock()
	if !ok {
		return false
	}
	l.close()
	return true
}

// ResolvePendingJoin approves or rejects a pending newcomer join request.
// Any single online group member can call this after verifying the 12-digit code;
// once approved, the signed MemberRecord is gossipped to the entire group and
// the host member immediately delivers the GroupRecord to the waiting applicant.
func (rt *Runtime) ResolvePendingJoin(requestID string, approve bool, reason string) error {
	rt.mu.Lock()
	notice, ok := rt.pendingJoins[requestID]
	hj := rt.hostedJoins[requestID]
	if !ok && hj == nil {
		rt.mu.Unlock()
		return errors.New("入群申请已失效或已被其他群成员处理")
	}

	if !approve {
		delete(rt.pendingJoins, requestID)
		rt.resolvedJoins[requestID] = time.Now().Unix()
		rt.broadcastGossipLocked(&gossipPayload{
			GroupID:       rt.record.ID,
			ResolvedJoins: []string{requestID},
		}, "")
		rt.mu.Unlock()
		if hj != nil {
			select {
			case hj.decideCh <- joinDecision{approved: false, reason: reason}:
			default:
			}
		}
		rt.emitSnapshot()
		return nil
	}

	var targetPub ed25519.PublicKey
	if hj != nil {
		targetPub = hj.pubKey
	} else {
		// Non-host approver: look up pubKey cached in pendingJoin? We store it in a helper map or decode from notice.
		// Wait: let's store applicant pubKey in notice via hex or auxiliary map.
		rt.mu.Unlock()
		return rt.approveRemoteHostedJoin(requestID, notice)
	}

	memberRec, err := SignMemberRecord(rt.record.ID, rt.opts.Identity, targetPub, notice.ApplicantName, time.Now().Unix())
	if err != nil {
		rt.mu.Unlock()
		return err
	}
	if _, err := rt.record.MergeMember(memberRec); err != nil {
		rt.mu.Unlock()
		return err
	}
	delete(rt.pendingJoins, requestID)
	rt.resolvedJoins[requestID] = time.Now().Unix()
	rt.persistLocked()
	rt.broadcastGossipLocked(&gossipPayload{
		GroupID:       rt.record.ID,
		Members:       []*MemberRecord{memberRec.Clone()},
		ResolvedJoins: []string{requestID},
	}, "")
	rt.mu.Unlock()

	select {
	case hj.decideCh <- joinDecision{approved: true, member: memberRec}:
	default:
	}
	rt.emitSnapshot()
	return nil
}

// approveRemoteHostedJoin allows ANY online group member (even one who did not
// originally accept the newcomer's socket) to approve the join request after
// checking the 12-digit verification code.
func (rt *Runtime) approveRemoteHostedJoin(requestID string, notice PendingJoinNotice) error {
	// Fetch applicant public key from our pendingJoinPubs cache if available.
	rt.mu.Lock()
	var targetPub ed25519.PublicKey
	if m, ok := rt.record.Members[notice.ApplicantID]; ok && len(m.PublicKey) == ed25519.PublicKeySize {
		targetPub = m.PublicKey
	}
	if len(targetPub) != ed25519.PublicKeySize {
		if rawHex := notice.ClaimedBy; strings.HasPrefix(rawHex, "pk:") {
			if dec, err := hex.DecodeString(strings.TrimPrefix(rawHex, "pk:")); err == nil && len(dec) == ed25519.PublicKeySize {
				targetPub = dec
			}
		}
	}
	if len(targetPub) != ed25519.PublicKeySize {
		rt.mu.Unlock()
		return errors.New("缺少申请设备公钥，请由接收申请的设备或刷新后审批")
	}
	memberRec, err := SignMemberRecord(rt.record.ID, rt.opts.Identity, targetPub, notice.ApplicantName, time.Now().Unix())
	if err != nil {
		rt.mu.Unlock()
		return err
	}
	if _, err := rt.record.MergeMember(memberRec); err != nil {
		rt.mu.Unlock()
		return err
	}
	delete(rt.pendingJoins, requestID)
	rt.resolvedJoins[requestID] = time.Now().Unix()
	rt.persistLocked()
	rt.broadcastGossipLocked(&gossipPayload{
		GroupID:       rt.record.ID,
		Members:       []*MemberRecord{memberRec.Clone()},
		ResolvedJoins: []string{requestID},
	}, "")
	rt.mu.Unlock()
	rt.emitSnapshot()
	return nil
}

// JoinWithInvite connects to an online member advertised in inviteText, displays
// the 12-digit verification code via onVerifyCode, waits for any single online
// group member to approve, and then starts and returns the joined group Runtime.
func JoinWithInvite(
	ctx context.Context,
	inviteText string,
	opts RuntimeOptions,
	onVerifyCode func(code string, groupName string, inviterName string),
) (*Runtime, error) {
	inv, err := ParseInviteCode(inviteText, time.Now())
	if err != nil {
		return nil, err
	}
	if opts.Identity == nil {
		return nil, errors.New("identity required")
	}
	if len(inv.Endpoints) == 0 {
		return nil, errors.New("群组邀请码不包含可用网络地址")
	}

	var (
		rawConn   net.Conn
		connected string
		lastErr   error
	)
	for _, ep := range inv.Endpoints {
		dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var c net.Conn
		var derr error
		if opts.DialFunc != nil {
			c, derr = opts.DialFunc(dctx, inv.InviterID, ep)
		} else {
			c, derr = (&net.Dialer{Timeout: 5 * time.Second}).DialContext(dctx, "tcp", ep)
		}
		cancel()
		if derr == nil {
			rawConn = c
			connected = ep
			break
		}
		lastErr = derr
	}
	if rawConn == nil {
		return nil, fmt.Errorf("无法连接到群组入口节点: %v", lastErr)
	}

	ch, err := crypto.WrapTLSClient(rawConn, defaultLinkTimeout)
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("群组入群 TLS 握手失败: %w", err)
	}
	defer func() { _ = ch.Close() }()

	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		return nil, err
	}

	reqIDBytes, _ := crypto.RandomBytes(8)
	reqID := hex.EncodeToString(reqIDBytes)
	devName := strings.TrimSpace(opts.DeviceName)
	if devName == "" {
		devName = "SynAck-" + opts.Identity.Fingerprint()
	}

	jreq := joinRequestPayload{
		GroupID:    inv.GroupID,
		RequestID:  reqID,
		DeviceID:   opts.Identity.DeviceID(),
		DeviceName: devName,
		PublicKey:  opts.Identity.PublicKey(),
	}
	if err := WriteJSONFrame(ch, FrameJoinRequest, jreq); err != nil {
		return nil, fmt.Errorf("发送入群申请失败: %w", err)
	}

	transcript := blake3.Sum256([]byte(joinClaimSignDomain + "|" + inv.GroupID + "|" + reqID + "|" + opts.Identity.DeviceID()))
	verifyCode := crypto.DeriveVerificationCode(ekm, transcript)
	if onVerifyCode != nil {
		onVerifyCode(verifyCode, inv.GroupName, inv.InviterName)
	}

	// Wait for any online group member to verify the 12-digit code and approve.
	waitCtx, cancelWait := context.WithTimeout(ctx, defaultJoinWait)
	defer cancelWait()

	type frameRes struct {
		f   Frame
		err error
	}
	resCh := make(chan frameRes, 1)
	go func() {
		f, rerr := ReadFrame(ch)
		resCh <- frameRes{f: f, err: rerr}
	}()

	var resp Frame
	select {
	case <-waitCtx.Done():
		_ = ch.Close()
		return nil, errors.New("等待群成员审批超时或已取消")
	case r := <-resCh:
		if r.err != nil {
			return nil, fmt.Errorf("等待审批期间连接中断: %w", r.err)
		}
		resp = r.f
	}

	switch resp.Type {
	case FrameJoinApproved:
		var approved joinApprovedPayload
		if err := json.Unmarshal(resp.Payload, &approved); err != nil || approved.Group == nil {
			return nil, errors.New("入群审批响应无效")
		}
		if approved.Group.ID != inv.GroupID {
			return nil, errors.New("返回的群组 ID 与邀请码不匹配")
		}
		if _, ok := approved.Group.ActiveMember(opts.Identity.DeviceID()); !ok {
			return nil, errors.New("群成员名册中未包含本设备有效签名")
		}
		rt, err := StartRuntime(context.Background(), approved.Group, opts)
		if err != nil {
			return nil, err
		}
		// Immediately attach to the host endpoint we just joined through.
		go func() {
			cctx, ccancel := context.WithTimeout(rt.ctx, 8*time.Second)
			defer ccancel()
			_ = rt.ConnectPeer(cctx, "", connected)
		}()
		return rt, nil
	case FrameJoinRejected:
		var rej joinRejectedPayload
		_ = json.Unmarshal(resp.Payload, &rej)
		if rej.Reason == "" {
			rej.Reason = "群成员拒绝了入群申请"
		}
		return nil, errors.New(rej.Reason)
	default:
		return nil, fmt.Errorf("收到未知入群响应帧 0x%02x", resp.Type)
	}
}

// SendPathsToPeers sends local files/directories to one or more selected online
// group members (or broadcast to all online members when broadcastAll is true).
// Each recipient gets an independent end-to-end encrypted transfer over either
// a direct link or an automatically routed Hub/reverse-ring blind relay circuit.
func (rt *Runtime) SendPathsToPeers(ctx context.Context, paths []string, targetIDs []string, broadcastAll bool) ([]TargetSendResult, error) {
	if len(paths) == 0 {
		return nil, errors.New("未选择要发送的文件或文件夹")
	}
	snap := rt.Snapshot()
	selected := make([]string, 0)
	if broadcastAll {
		for _, m := range snap.Members {
			if !m.IsSelf && m.Online {
				selected = append(selected, m.DeviceID)
			}
		}
	} else {
		seen := make(map[string]struct{})
		for _, id := range targetIDs {
			if id == "" || id == rt.selfID {
				continue
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				selected = append(selected, id)
			}
		}
	}
	if len(selected) == 0 {
		return nil, errors.New("没有可发送的在线目标设备")
	}

	results := make([]TargetSendResult, len(selected))
	var wg sync.WaitGroup
	for i, peerID := range selected {
		idx := i
		dstID := peerID
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[idx] = rt.sendPathsToOne(ctx, dstID, paths)
		}()
	}
	wg.Wait()
	return results, nil
}

func (rt *Runtime) sendPathsToOne(ctx context.Context, dstID string, paths []string) TargetSendResult {
	peerName := rt.memberName(dstID)
	res := TargetSendResult{
		PeerID:   dstID,
		PeerName: peerName,
	}

	circuit, path, err := rt.OpenCircuit(ctx, dstID, "transfer", "")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer func() { _ = circuit.Close() }()

	res.Path = path
	if len(path) > 0 {
		res.HopCount = len(path) - 1
	}

	// End-to-end nested TLS 1.3 + Ed25519 member authentication inside the circuit.
	// Intermediate relay hops only ever see opaque TLS 1.3 ciphertext.
	e2eCh, err := rt.upgradeE2EClient(circuit, dstID)
	if err != nil {
		res.Error = fmt.Sprintf("端到端加密认证失败: %v", err)
		return res
	}
	defer func() { _ = e2eCh.Close() }()

	_, err = transfer.SendPaths(ctx, e2eCh, paths, transfer.SendOptions{
		Concurrency: 1,
		Logger:      rt.logger,
		OnProgress: func(p transfer.Progress) {
			if rt.opts.OnProgress != nil {
				rt.opts.OnProgress(rt.GroupID(), dstID, peerName, p)
			}
		},
	})
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Success = true
	return res
}

// OpenCircuit opens a multi-hop blind-relayed (or 1-hop direct) CircuitConn to
// dstID along the current optimal Link-State shortest path.
func (rt *Runtime) OpenCircuit(ctx context.Context, dstID, purpose, reqID string) (*CircuitConn, []string, error) {
	rt.mu.RLock()
	statesCopy := rt.cloneFreshStatesLocked(time.Now())
	rt.mu.RUnlock()

	path, _, ok := ComputeShortestPath(statesCopy, rt.selfID, dstID)
	if !ok || len(path) < 2 {
		return nil, nil, fmt.Errorf("当前群拓扑中无法到达设备 %s（可能已离线或链路未就绪）", rt.memberName(dstID))
	}

	nextHop := path[1]
	rt.mu.RLock()
	link, ok := rt.links[nextHop]
	rt.mu.RUnlock()
	if !ok {
		return nil, nil, fmt.Errorf("下一跳邻居 %s 连接已断开", rt.memberName(nextHop))
	}

	cidBytes, err := crypto.RandomBytes(8)
	if err != nil {
		return nil, nil, err
	}
	cid := hex.EncodeToString(cidBytes)

	readyCh := make(chan circuitReadyPayload, 1)
	cc := newCircuitConn(
		cid,
		rt.selfID,
		dstID,
		func(data []byte) error {
			return link.sendFrame(FrameCircuitData, encodeCircuitData(cid, data))
		},
		func() {
			rt.circuitsMu.Lock()
			delete(rt.circuits, cid)
			rt.circuitsMu.Unlock()
			_ = link.sendJSON(FrameCircuitClose, circuitClosePayload{CircuitID: cid, Reason: "closed"})
		},
	)

	rt.circuitsMu.Lock()
	rt.circuits[cid] = cc
	rt.circuitWaiter[cid] = readyCh
	rt.circuitsMu.Unlock()

	if err := link.sendJSON(FrameCircuitOpen, circuitOpenPayload{
		CircuitID: cid,
		Purpose:   purpose,
		RequestID: reqID,
		Path:      path,
		HopIndex:  0,
	}); err != nil {
		rt.circuitsMu.Lock()
		delete(rt.circuits, cid)
		delete(rt.circuitWaiter, cid)
		rt.circuitsMu.Unlock()
		return nil, nil, err
	}

	waitCtx, cancel := context.WithTimeout(ctx, defaultCircuitOpenWait)
	defer cancel()
	select {
	case <-waitCtx.Done():
		rt.circuitsMu.Lock()
		delete(rt.circuits, cid)
		delete(rt.circuitWaiter, cid)
		rt.circuitsMu.Unlock()
		_ = cc.Close()
		return nil, nil, errors.New("建立群组路由隧道超时")
	case ready := <-readyCh:
		rt.circuitsMu.Lock()
		delete(rt.circuitWaiter, cid)
		rt.circuitsMu.Unlock()
		if !ready.OK {
			_ = cc.Close()
			if ready.Error == "" {
				ready.Error = "目标节点或中继节点拒绝建立隧道"
			}
			return nil, nil, errors.New(ready.Error)
		}
		return cc, path, nil
	}
}

// Snapshot computes a consistent UI-friendly snapshot of the group's topology,
// online peers, dynamic hubs, per-peer routing paths, and pending weak joins.
func (rt *Runtime) Snapshot() GroupSnapshot {
	rt.mu.RLock()
	defer rt.mu.RUnlock()

	now := time.Now()
	fresh := rt.cloneFreshStatesLocked(now)
	onlineCaps := make(map[string]NodeCapabilities, len(fresh))
	for id, ls := range fresh {
		if _, active := rt.record.ActiveMember(id); active {
			onlineCaps[id] = ls.Caps
		}
	}
	onlineCaps[rt.selfID] = rt.opts.Capabilities
	desired := ComputeDesiredTopology(rt.selfID, onlineCaps)
	hubSet := make(map[string]bool, len(desired.HubIDs))
	for _, h := range desired.HubIDs {
		hubSet[h] = true
	}

	members := make([]PeerStatusSnapshot, 0, len(rt.record.Members))
	onlineCount := 0
	for id, m := range rt.record.Members {
		if m.Removed {
			continue
		}
		isSelf := id == rt.selfID
		ls, isOnline := fresh[id]
		if isSelf {
			isOnline = true
		}
		if isOnline {
			onlineCount++
		}
		ps := PeerStatusSnapshot{
			DeviceID:       id,
			Name:           m.Name,
			Fingerprint:    crypto.FingerprintFromPublicKey(m.PublicKey),
			IsSelf:         isSelf,
			Online:         isOnline,
			IsHub:          hubSet[id],
			DirectNeighbor: rt.links[id] != nil,
			HopCount:       -1,
			RouteLabel:     "离线",
		}
		if ls != nil {
			ps.IsDesktop = ls.Caps.IsDesktop
			ps.AllowRelay = ls.Caps.AllowRelay
		}
		if isSelf {
			ps.IsDesktop = rt.opts.Capabilities.IsDesktop
			ps.AllowRelay = rt.opts.Capabilities.AllowRelay
			ps.HopCount = 0
			ps.RouteLabel = "本机"
		} else if isOnline {
			if path, rtt, ok := ComputeShortestPath(fresh, rt.selfID, id); ok {
				ps.RoutePath = path
				ps.HopCount = len(path) - 1
				ps.RTTMs = rtt
				if ps.HopCount == 1 {
					ps.RouteLabel = fmt.Sprintf("直连 (%dms)", rtt)
				} else {
					var viaNames []string
					for _, hop := range path[1 : len(path)-1] {
						viaNames = append(viaNames, rt.memberNameLocked(hop))
					}
					ps.RouteLabel = fmt.Sprintf("经 %s 中继 (%d跳)", strings.Join(viaNames, "→"), ps.HopCount)
				}
			} else {
				ps.RouteLabel = "正在收敛路由..."
			}
		}
		members = append(members, ps)
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].IsSelf != members[j].IsSelf {
			return members[i].IsSelf
		}
		if members[i].Online != members[j].Online {
			return members[i].Online
		}
		if members[i].IsHub != members[j].IsHub {
			return members[i].IsHub
		}
		return members[i].DeviceID < members[j].DeviceID
	})

	// Build deduplicated edge list for topology visualization.
	adj := buildActiveAdjacency(fresh)
	seenEdge := make(map[string]struct{})
	var edges []TopologyEdge
	for u, nbrs := range adj {
		for v, rtt := range nbrs {
			a, b := u, v
			if a > b {
				a, b = b, a
			}
			key := a + "|" + b
			if _, ok := seenEdge[key]; ok {
				continue
			}
			seenEdge[key] = struct{}{}
			kind := "ring"
			if desired.Mode == "direct_1v1" {
				kind = "direct_1v1"
			} else if hubSet[a] || hubSet[b] {
				kind = "hub"
			}
			edges = append(edges, TopologyEdge{From: a, To: b, RTTMs: rtt, Kind: kind})
		}
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	var joins []PendingJoinNotice
	nowSec := now.Unix()
	for id, pj := range rt.pendingJoins {
		if pj.ExpiresAt > 0 && nowSec > pj.ExpiresAt {
			continue
		}
		if _, resolved := rt.resolvedJoins[id]; resolved {
			continue
		}
		joins = append(joins, pj)
	}
	sort.Slice(joins, func(i, j int) bool { return joins[i].CreatedAt < joins[j].CreatedAt })

	return GroupSnapshot{
		ID:            rt.record.ID,
		Name:          rt.record.Name,
		Mode:          rt.record.Mode,
		Active:        true,
		ListenAddr:    rt.listenAddr,
		TopologyMode:  desired.Mode,
		OnlineCount:   onlineCount,
		TotalMembers:  len(members),
		HubIDs:        desired.HubIDs,
		Members:       members,
		Edges:         edges,
		PendingJoins:  joins,
		DirectLinkCnt: len(rt.links),
	}
}

// --- Internal networking, gossip, relay, and end-to-end TLS implementation ---

func (rt *Runtime) acceptLoop() {
	defer rt.wg.Done()
	for {
		rawConn, err := rt.ln.Accept()
		if err != nil {
			select {
			case <-rt.ctx.Done():
				return
			default:
				continue
			}
		}
		rt.wg.Add(1)
		go func(c net.Conn) {
			defer rt.wg.Done()
			rt.handleIncomingConn(c)
		}(rawConn)
	}
}

func (rt *Runtime) handleIncomingConn(rawConn net.Conn) {
	ch, err := crypto.WrapTLSServer(rawConn, defaultLinkTimeout)
	if err != nil {
		_ = rawConn.Close()
		return
	}
	_ = ch.SetReadDeadline(time.Now().Add(defaultLinkTimeout))
	first, err := ReadFrame(ch)
	_ = ch.SetReadDeadline(time.Time{})
	if err != nil {
		_ = ch.Close()
		return
	}

	switch first.Type {
	case FrameLinkAuth:
		peerID, peerName, peerCaps, peerAddrs, err := rt.authLinkServer(ch, first.Payload)
		if err != nil {
			_ = ch.Close()
			return
		}
		rt.attachLink(peerID, peerName, rawConn.RemoteAddr().String(), false, ch, peerCaps, peerAddrs)
	case FrameJoinRequest:
		rt.handleIncomingJoin(ch, first.Payload)
	default:
		_ = ch.Close()
	}
}

func (rt *Runtime) authLinkClient(ch *crypto.Channel) (string, string, NodeCapabilities, []string, error) {
	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		return "", "", NodeCapabilities{}, nil, err
	}
	rt.mu.RLock()
	gid := rt.record.ID
	adv := append([]string(nil), rt.states[rt.selfID].ListenAddrs...)
	rt.mu.RUnlock()

	req := linkAuthPayload{
		GroupID:     gid,
		DeviceID:    rt.selfID,
		DeviceName:  rt.opts.DeviceName,
		PublicKey:   rt.opts.Identity.PublicKey(),
		ListenAddrs: adv,
		Caps:        rt.opts.Capabilities,
		Signature:   rt.opts.Identity.Sign(linkAuthMsg(gid, ekm, "client")),
	}
	if err := WriteJSONFrame(ch, FrameLinkAuth, req); err != nil {
		return "", "", NodeCapabilities{}, nil, err
	}
	_ = ch.SetReadDeadline(time.Now().Add(defaultLinkTimeout))
	ackFrame, err := ReadFrame(ch)
	_ = ch.SetReadDeadline(time.Time{})
	if err != nil || ackFrame.Type != FrameLinkAuthAck {
		return "", "", NodeCapabilities{}, nil, errors.New("群成员链路认证失败")
	}
	var ack linkAuthPayload
	if err := json.Unmarshal(ackFrame.Payload, &ack); err != nil {
		return "", "", NodeCapabilities{}, nil, err
	}
	if ack.GroupID != gid {
		return "", "", NodeCapabilities{}, nil, errors.New("群组 ID 不匹配")
	}
	rt.mu.RLock()
	member, ok := rt.record.ActiveMember(ack.DeviceID)
	rt.mu.RUnlock()
	if !ok {
		return "", "", NodeCapabilities{}, nil, errors.New("对方不在群成员信任名册中")
	}
	if !crypto.Verify(member.PublicKey, linkAuthMsg(gid, ekm, "server"), ack.Signature) {
		return "", "", NodeCapabilities{}, nil, errors.New("对方群链路身份签名无效")
	}
	return ack.DeviceID, ack.DeviceName, ack.Caps, ack.ListenAddrs, nil
}

func (rt *Runtime) authLinkServer(ch *crypto.Channel, payload []byte) (string, string, NodeCapabilities, []string, error) {
	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		return "", "", NodeCapabilities{}, nil, err
	}
	var req linkAuthPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return "", "", NodeCapabilities{}, nil, err
	}
	rt.mu.RLock()
	gid := rt.record.ID
	member, ok := rt.record.ActiveMember(req.DeviceID)
	adv := append([]string(nil), rt.states[rt.selfID].ListenAddrs...)
	rt.mu.RUnlock()
	if req.GroupID != gid || !ok {
		return "", "", NodeCapabilities{}, nil, errors.New("未授权的群成员链路")
	}
	if !crypto.Verify(member.PublicKey, linkAuthMsg(gid, ekm, "client"), req.Signature) {
		return "", "", NodeCapabilities{}, nil, errors.New("群链路签名校验失败")
	}

	ack := linkAuthPayload{
		GroupID:     gid,
		DeviceID:    rt.selfID,
		DeviceName:  rt.opts.DeviceName,
		PublicKey:   rt.opts.Identity.PublicKey(),
		ListenAddrs: adv,
		Caps:        rt.opts.Capabilities,
		Signature:   rt.opts.Identity.Sign(linkAuthMsg(gid, ekm, "server")),
	}
	if err := WriteJSONFrame(ch, FrameLinkAuthAck, ack); err != nil {
		return "", "", NodeCapabilities{}, nil, err
	}
	return req.DeviceID, req.DeviceName, req.Caps, req.ListenAddrs, nil
}

func linkAuthMsg(groupID string, ekm []byte, role string) []byte {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(linkAuthSignDomain))
	_, _ = h.Write([]byte(groupID))
	_, _ = h.Write([]byte(role))
	_, _ = h.Write(ekm)
	return h.Sum(nil)
}

func (rt *Runtime) attachLink(peerID, peerName, remote string, isOutbound bool, ch *crypto.Channel, peerCaps NodeCapabilities, peerAddrs []string) {
	link := &peerLink{
		peerID:     peerID,
		peerName:   peerName,
		remote:     remote,
		isOutbound: isOutbound,
		ch:         ch,
		closed:     make(chan struct{}),
	}
	link.rttMs.Store(1)
	link.lastSeenMs.Store(time.Now().UnixMilli())

	rt.mu.Lock()
	if old, exists := rt.links[peerID]; exists {
		// Deterministic simultaneous-dial tie-break: lower DeviceID's outbound link wins.
		keepNew := (rt.selfID < peerID && isOutbound) || (rt.selfID > peerID && !isOutbound) || (old.isOutbound == isOutbound)
		if !keepNew {
			rt.mu.Unlock()
			_ = ch.Close()
			return
		}
		old.close()
	}
	rt.links[peerID] = link

	if m, ok := rt.record.Members[peerID]; ok {
		if peerName != "" {
			m.Name = peerName
		}
		if len(peerAddrs) > 0 {
			m.LastAddrs = mergeUniqueStrings(m.LastAddrs, peerAddrs, 8)
		}
	}
	if _, ok := rt.states[peerID]; !ok {
		rt.states[peerID] = &LinkState{
			DeviceID:    peerID,
			Seq:         0,
			Neighbors:   map[string]int64{rt.selfID: 1},
			Caps:        peerCaps,
			ListenAddrs: peerAddrs,
			UpdatedAt:   time.Now().UnixMilli(),
		}
	} else {
		rt.states[peerID].Caps = peerCaps
		rt.states[peerID].ListenAddrs = mergeUniqueStrings(rt.states[peerID].ListenAddrs, peerAddrs, 8)
		rt.states[peerID].UpdatedAt = time.Now().UnixMilli()
	}

	rt.refreshLocalLinkStateLocked()
	fullGossip := rt.buildFullGossipLocked()
	rt.persistLocked()
	rt.mu.Unlock()

	// Send full state + member directory immediately to sync the newly attached peer.
	_ = link.sendJSON(FrameGossip, fullGossip)
	// Broadcast our updated local LinkState to all other neighbors.
	rt.broadcastLocalState(peerID)
	rt.emitSnapshot()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		rt.readLinkLoop(link)
	}()
}

func (rt *Runtime) readLinkLoop(link *peerLink) {
	defer func() {
		link.close()
		rt.onLinkDisconnected(link)
	}()

	for {
		f, err := ReadFrame(link.ch)
		if err != nil {
			return
		}
		link.lastSeenMs.Store(time.Now().UnixMilli())
		switch f.Type {
		case FramePing:
			var p pingPayload
			if json.Unmarshal(f.Payload, &p) == nil {
				_ = link.sendJSON(FramePong, p)
			}
		case FramePong:
			var p pingPayload
			if json.Unmarshal(f.Payload, &p) == nil && p.SentAtMs > 0 {
				rtt := time.Now().UnixMilli() - p.SentAtMs
				if rtt < 1 {
					rtt = 1
				}
				rt.mu.Lock()
				if cur, ok := rt.links[link.peerID]; ok && cur == link {
					link.rttMs.Store(rtt)
					if ls := rt.states[rt.selfID]; ls != nil {
						ls.Neighbors[link.peerID] = rtt
					}
				}
				rt.mu.Unlock()
			}
		case FrameGossip:
			var g gossipPayload
			if json.Unmarshal(f.Payload, &g) == nil {
				rt.handleGossip(link.peerID, &g)
			}
		case FrameCircuitOpen:
			var op circuitOpenPayload
			if json.Unmarshal(f.Payload, &op) == nil {
				rt.handleCircuitOpen(link.peerID, &op)
			}
		case FrameCircuitReady:
			var rdy circuitReadyPayload
			if json.Unmarshal(f.Payload, &rdy) == nil {
				rt.handleCircuitReady(link.peerID, &rdy)
			}
		case FrameCircuitData:
			cid, data, err := decodeCircuitData(f.Payload)
			if err == nil {
				rt.handleCircuitData(link.peerID, cid, data)
			}
		case FrameCircuitClose:
			var cl circuitClosePayload
			if json.Unmarshal(f.Payload, &cl) == nil {
				rt.handleCircuitClose(link.peerID, &cl)
			}
		}
	}
}

func (rt *Runtime) onLinkDisconnected(link *peerLink) {
	rt.mu.Lock()
	cur, ok := rt.links[link.peerID]
	if !ok || cur != link {
		rt.mu.Unlock()
		return
	}
	delete(rt.links, link.peerID)
	rt.refreshLocalLinkStateLocked()
	localCopy := rt.states[rt.selfID].Clone()
	rt.mu.Unlock()

	// Tear down any relays or circuits transiting through the dead link.
	rt.cleanupCircuitsForPeer(link.peerID)

	// Immediately broadcast updated LinkState so all remaining nodes reroute around the cut!
	rt.mu.RLock()
	rt.broadcastGossipLocked(&gossipPayload{
		GroupID: rt.record.ID,
		States:  []*LinkState{localCopy},
	}, "")
	rt.mu.RUnlock()
	rt.emitSnapshot()
}

func (rt *Runtime) handleGossip(fromPeer string, g *gossipPayload) {
	if g == nil || g.GroupID != rt.GroupID() {
		return
	}
	var (
		fwdStates   []*LinkState
		fwdMembers  []*MemberRecord
		fwdJoins    []PendingJoinNotice
		fwdResolved []string
		changed     bool
		hostedDone  []joinDecision
		hostedMatch []*hostedJoin
	)

	nowMs := time.Now().UnixMilli()
	nowSec := time.Now().Unix()

	rt.mu.Lock()
	// 1. Merge signed member records (with topological multi-pass in case A endorsed B endorsed C).
	remaining := append([]*MemberRecord(nil), g.Members...)
	for pass := 0; pass < 4 && len(remaining) > 0; pass++ {
		var next []*MemberRecord
		progressed := false
		for _, m := range remaining {
			if m == nil {
				continue
			}
			added, err := rt.record.MergeMember(m)
			if err != nil {
				next = append(next, m)
				continue
			}
			if added {
				fwdMembers = append(fwdMembers, m.Clone())
				changed = true
				progressed = true
				// Check if any hostedJoin waiting on this host was approved by another group member!
				for reqID, hj := range rt.hostedJoins {
					if hj.notice.ApplicantID == m.DeviceID && !m.Removed {
						hostedMatch = append(hostedMatch, hj)
						hostedDone = append(hostedDone, joinDecision{approved: true, member: m.Clone()})
						delete(rt.pendingJoins, reqID)
						rt.resolvedJoins[reqID] = nowSec
					}
				}
			}
		}
		remaining = next
		if !progressed {
			break
		}
	}

	// 2. Merge LinkStates (accept strictly fresher Seq per origin peer).
	for _, ls := range g.States {
		if ls == nil || ls.DeviceID == "" || ls.DeviceID == rt.selfID {
			continue
		}
		if _, active := rt.record.ActiveMember(ls.DeviceID); !active {
			continue
		}
		cur, exists := rt.states[ls.DeviceID]
		if !exists || ls.Seq > cur.Seq {
			cp := ls.Clone()
			cp.UpdatedAt = nowMs
			rt.states[ls.DeviceID] = cp
			if m, ok := rt.record.Members[ls.DeviceID]; ok && len(ls.ListenAddrs) > 0 {
				m.LastAddrs = mergeUniqueStrings(m.LastAddrs, ls.ListenAddrs, 8)
			}
			fwdStates = append(fwdStates, cp.Clone())
			changed = true
		} else if ls.Seq == cur.Seq {
			// Refresh liveness timestamp for heartbeat gossips.
			cur.UpdatedAt = nowMs
		}
	}

	// 3. Merge resolved join dismissals.
	for _, reqID := range g.ResolvedJoins {
		if reqID == "" {
			continue
		}
		if _, seen := rt.resolvedJoins[reqID]; !seen {
			rt.resolvedJoins[reqID] = nowSec
			delete(rt.pendingJoins, reqID)
			fwdResolved = append(fwdResolved, reqID)
			changed = true
			if hj, ok := rt.hostedJoins[reqID]; ok {
				hostedMatch = append(hostedMatch, hj)
				hostedDone = append(hostedDone, joinDecision{approved: false, reason: "群成员已处理该申请"})
			}
		}
	}

	// 4. Merge pending weak join notices.
	for _, pj := range g.PendingJoins {
		if pj.RequestID == "" || pj.GroupID != rt.record.ID {
			continue
		}
		if _, resolved := rt.resolvedJoins[pj.RequestID]; resolved {
			continue
		}
		if pj.ExpiresAt > 0 && nowSec > pj.ExpiresAt {
			continue
		}
		if _, exists := rt.pendingJoins[pj.RequestID]; !exists {
			rt.pendingJoins[pj.RequestID] = pj
			fwdJoins = append(fwdJoins, pj)
			changed = true
		}
	}

	if changed {
		rt.persistLocked()
		if len(fwdStates) > 0 || len(fwdMembers) > 0 || len(fwdJoins) > 0 || len(fwdResolved) > 0 {
			rt.broadcastGossipLocked(&gossipPayload{
				GroupID:       rt.record.ID,
				States:        fwdStates,
				Members:       fwdMembers,
				PendingJoins:  fwdJoins,
				ResolvedJoins: fwdResolved,
			}, fromPeer)
		}
	}
	rt.mu.Unlock()

	for i, hj := range hostedMatch {
		select {
		case hj.decideCh <- hostedDone[i]:
		default:
		}
	}

	if changed {
		rt.emitSnapshot()
	}
}

func (rt *Runtime) handleIncomingJoin(ch *crypto.Channel, payload []byte) {
	defer func() { _ = ch.Close() }()

	var req joinRequestPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return
	}
	if req.GroupID != rt.GroupID() || len(req.PublicKey) != ed25519.PublicKeySize || crypto.DeviceIDFromPublicKey(req.PublicKey) != req.DeviceID {
		_ = WriteJSONFrame(ch, FrameJoinRejected, joinRejectedPayload{Reason: "入群申请格式无效"})
		return
	}
	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		return
	}

	transcript := blake3.Sum256([]byte(joinClaimSignDomain + "|" + req.GroupID + "|" + req.RequestID + "|" + req.DeviceID))
	verifyCode := crypto.DeriveVerificationCode(ekm, transcript)
	now := time.Now()
	notice := PendingJoinNotice{
		RequestID:            req.RequestID,
		GroupID:              req.GroupID,
		ApplicantID:          req.DeviceID,
		ApplicantName:        req.DeviceName,
		ApplicantFingerprint: crypto.FingerprintFromPublicKey(req.PublicKey),
		HostPeerID:           rt.selfID,
		VerificationCode:     verifyCode,
		ClaimedBy:            "pk:" + hex.EncodeToString(req.PublicKey),
		CreatedAt:            now.Unix(),
		ExpiresAt:            now.Add(defaultJoinWait).Unix(),
	}

	hj := &hostedJoin{
		notice:   notice,
		pubKey:   append(ed25519.PublicKey(nil), req.PublicKey...),
		ch:       ch,
		decideCh: make(chan joinDecision, 2),
		doneCh:   make(chan struct{}),
	}

	rt.mu.Lock()
	rt.hostedJoins[req.RequestID] = hj
	rt.pendingJoins[req.RequestID] = notice
	rt.broadcastGossipLocked(&gossipPayload{
		GroupID:      rt.record.ID,
		PendingJoins: []PendingJoinNotice{notice},
	}, "")
	rt.mu.Unlock()
	rt.emitSnapshot()

	defer func() {
		rt.mu.Lock()
		delete(rt.hostedJoins, req.RequestID)
		delete(rt.pendingJoins, req.RequestID)
		rt.mu.Unlock()
		close(hj.doneCh)
		rt.emitSnapshot()
	}()

	timer := time.NewTimer(defaultJoinWait)
	defer timer.Stop()

	select {
	case <-rt.ctx.Done():
		_ = WriteJSONFrame(ch, FrameJoinRejected, joinRejectedPayload{Reason: "入口节点已关闭"})
	case <-timer.C:
		_ = WriteJSONFrame(ch, FrameJoinRejected, joinRejectedPayload{Reason: "等待群成员审批超时"})
		rt.mu.Lock()
		rt.resolvedJoins[req.RequestID] = time.Now().Unix()
		rt.broadcastGossipLocked(&gossipPayload{
			GroupID:       rt.record.ID,
			ResolvedJoins: []string{req.RequestID},
		}, "")
		rt.mu.Unlock()
	case dec := <-hj.decideCh:
		if !dec.approved {
			reason := dec.reason
			if reason == "" {
				reason = "群成员拒绝了入群申请"
			}
			_ = WriteJSONFrame(ch, FrameJoinRejected, joinRejectedPayload{Reason: reason})
			return
		}
		rt.mu.RLock()
		fullRec := rt.record.Clone()
		rt.mu.RUnlock()
		_ = WriteJSONFrame(ch, FrameJoinApproved, joinApprovedPayload{Group: fullRec})
		// Keep socket open briefly so applicant reads the approval cleanly before close.
		time.Sleep(150 * time.Millisecond)
	}
}

// --- Multi-hop blind relay circuit handling ---

func (rt *Runtime) handleCircuitOpen(fromPeer string, op *circuitOpenPayload) {
	if op == nil || op.CircuitID == "" || len(op.Path) < 2 {
		return
	}
	nextIdx := op.HopIndex + 1
	if nextIdx >= len(op.Path) || op.Path[nextIdx] != rt.selfID {
		rt.sendCircuitReady(fromPeer, op.CircuitID, false, "路由路径与当前节点不匹配")
		return
	}

	// Destination reached! Create local endpoint CircuitConn and launch E2E receiver.
	if nextIdx == len(op.Path)-1 {
		originID := op.Path[0]
		rt.mu.RLock()
		prevLink, ok := rt.links[fromPeer]
		rt.mu.RUnlock()
		if !ok {
			return
		}

		cc := newCircuitConn(
			op.CircuitID,
			rt.selfID,
			originID,
			func(data []byte) error {
				return prevLink.sendFrame(FrameCircuitData, encodeCircuitData(op.CircuitID, data))
			},
			func() {
				rt.circuitsMu.Lock()
				delete(rt.circuits, op.CircuitID)
				rt.circuitsMu.Unlock()
				_ = prevLink.sendJSON(FrameCircuitClose, circuitClosePayload{CircuitID: op.CircuitID, Reason: "closed"})
			},
		)

		rt.circuitsMu.Lock()
		rt.circuits[op.CircuitID] = cc
		rt.circuitsMu.Unlock()

		rt.sendCircuitReady(fromPeer, op.CircuitID, true, "")

		rt.wg.Add(1)
		go func() {
			defer rt.wg.Done()
			rt.serveIncomingTransferCircuit(cc, originID)
		}()
		return
	}

	// Intermediate hop: pure in-memory blind relay (zero decryption, zero disk!).
	nextPeer := op.Path[nextIdx+1]
	rt.mu.RLock()
	nextLink, ok := rt.links[nextPeer]
	rt.mu.RUnlock()
	if !ok {
		rt.sendCircuitReady(fromPeer, op.CircuitID, false, fmt.Sprintf("中继节点 %s 到下一跳 %s 链路不可用", rt.selfID, nextPeer))
		return
	}

	rt.circuitsMu.Lock()
	rt.relays[op.CircuitID] = &relayForward{
		circuitID: op.CircuitID,
		prevPeer:  fromPeer,
		nextPeer:  nextPeer,
	}
	rt.circuitsMu.Unlock()

	fwd := *op
	fwd.HopIndex = nextIdx
	if err := nextLink.sendJSON(FrameCircuitOpen, fwd); err != nil {
		rt.circuitsMu.Lock()
		delete(rt.relays, op.CircuitID)
		rt.circuitsMu.Unlock()
		rt.sendCircuitReady(fromPeer, op.CircuitID, false, "转发中继建立请求失败")
	}
}

func (rt *Runtime) handleCircuitReady(fromPeer string, rdy *circuitReadyPayload) {
	rt.circuitsMu.Lock()
	if waiter, ok := rt.circuitWaiter[rdy.CircuitID]; ok {
		rt.circuitsMu.Unlock()
		select {
		case waiter <- *rdy:
		default:
		}
		return
	}
	relay, ok := rt.relays[rdy.CircuitID]
	if ok && !rdy.OK {
		delete(rt.relays, rdy.CircuitID)
	}
	rt.circuitsMu.Unlock()

	if !ok {
		return
	}
	target := relay.prevPeer
	if fromPeer == relay.prevPeer {
		target = relay.nextPeer
	}
	rt.sendCircuitReady(target, rdy.CircuitID, rdy.OK, rdy.Error)
}

func (rt *Runtime) handleCircuitData(fromPeer, cid string, data []byte) {
	rt.circuitsMu.Lock()
	cc, isLocal := rt.circuits[cid]
	relay, isRelay := rt.relays[cid]
	rt.circuitsMu.Unlock()

	if isLocal {
		cc.pushData(data)
		return
	}
	if !isRelay {
		return
	}
	// Optional sniffer hook for tests verifying blind-relay zero-plaintext property.
	if rt.opts.RelaySniffer != nil {
		rt.opts.RelaySniffer(rt.selfID, cid, data)
	}
	outPeer := relay.nextPeer
	if fromPeer == relay.nextPeer {
		outPeer = relay.prevPeer
	}
	rt.mu.RLock()
	outLink, ok := rt.links[outPeer]
	rt.mu.RUnlock()
	if !ok {
		rt.cleanupSingleRelay(cid, fromPeer)
		return
	}
	if err := outLink.sendFrame(FrameCircuitData, encodeCircuitData(cid, data)); err != nil {
		rt.cleanupSingleRelay(cid, fromPeer)
	}
}

func (rt *Runtime) handleCircuitClose(fromPeer string, cl *circuitClosePayload) {
	rt.circuitsMu.Lock()
	cc, isLocal := rt.circuits[cl.CircuitID]
	if isLocal {
		delete(rt.circuits, cl.CircuitID)
	}
	relay, isRelay := rt.relays[cl.CircuitID]
	if isRelay {
		delete(rt.relays, cl.CircuitID)
	}
	rt.circuitsMu.Unlock()

	if isLocal {
		cc.closeFromRemote()
		return
	}
	if isRelay {
		outPeer := relay.nextPeer
		if fromPeer == relay.nextPeer {
			outPeer = relay.prevPeer
		}
		rt.mu.RLock()
		outLink, ok := rt.links[outPeer]
		rt.mu.RUnlock()
		if ok {
			_ = outLink.sendJSON(FrameCircuitClose, *cl)
		}
	}
}

func (rt *Runtime) cleanupSingleRelay(cid, notifyPeer string) {
	rt.circuitsMu.Lock()
	delete(rt.relays, cid)
	rt.circuitsMu.Unlock()
	rt.mu.RLock()
	l, ok := rt.links[notifyPeer]
	rt.mu.RUnlock()
	if ok {
		_ = l.sendJSON(FrameCircuitClose, circuitClosePayload{CircuitID: cid, Reason: "relay link lost"})
	}
}

func (rt *Runtime) cleanupCircuitsForPeer(deadPeer string) {
	var (
		closeLocal []*CircuitConn
		notifyList []struct {
			peer string
			cid  string
		}
	)
	rt.circuitsMu.Lock()
	for cid, r := range rt.relays {
		if r.prevPeer == deadPeer || r.nextPeer == deadPeer {
			other := r.prevPeer
			if other == deadPeer {
				other = r.nextPeer
			}
			notifyList = append(notifyList, struct {
				peer string
				cid  string
			}{peer: other, cid: cid})
			delete(rt.relays, cid)
		}
	}
	for cid, cc := range rt.circuits {
		if cc.remoteAddr.String() == "group://"+deadPeer {
			closeLocal = append(closeLocal, cc)
			delete(rt.circuits, cid)
		}
	}
	rt.circuitsMu.Unlock()

	for _, cc := range closeLocal {
		cc.closeFromRemote()
	}
	for _, n := range notifyList {
		rt.mu.RLock()
		l, ok := rt.links[n.peer]
		rt.mu.RUnlock()
		if ok {
			_ = l.sendJSON(FrameCircuitClose, circuitClosePayload{CircuitID: n.cid, Reason: "hop disconnected"})
		}
	}
}

func (rt *Runtime) sendCircuitReady(peerID, cid string, ok bool, errMsg string) {
	rt.mu.RLock()
	l, exists := rt.links[peerID]
	rt.mu.RUnlock()
	if exists {
		_ = l.sendJSON(FrameCircuitReady, circuitReadyPayload{CircuitID: cid, OK: ok, Error: errMsg})
	}
}

// --- End-to-End nested TLS 1.3 inside multi-hop CircuitConn ---

type e2eAuthPayload struct {
	DeviceID  string `json:"device_id"`
	Signature []byte `json:"sig"`
}

func e2eSignMsg(groupID string, ekm []byte, role string) []byte {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(endToEndSignDomain))
	_, _ = h.Write([]byte(groupID))
	_, _ = h.Write([]byte(role))
	_, _ = h.Write(ekm)
	return h.Sum(nil)
}

func (rt *Runtime) upgradeE2EClient(cc *CircuitConn, expectedPeerID string) (*crypto.Channel, error) {
	ch, err := crypto.WrapTLSClient(cc, defaultLinkTimeout)
	if err != nil {
		return nil, err
	}
	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		_ = ch.Close()
		return nil, err
	}
	gid := rt.GroupID()
	if err := WriteJSONFrame(ch, FrameLinkAuth, e2eAuthPayload{
		DeviceID:  rt.selfID,
		Signature: rt.opts.Identity.Sign(e2eSignMsg(gid, ekm, "client")),
	}); err != nil {
		_ = ch.Close()
		return nil, err
	}
	_ = ch.SetReadDeadline(time.Now().Add(defaultLinkTimeout))
	f, err := ReadFrame(ch)
	_ = ch.SetReadDeadline(time.Time{})
	if err != nil || f.Type != FrameLinkAuthAck {
		_ = ch.Close()
		return nil, errors.New("目标节点端到端认证无响应")
	}
	var ack e2eAuthPayload
	if err := json.Unmarshal(f.Payload, &ack); err != nil || ack.DeviceID != expectedPeerID {
		_ = ch.Close()
		return nil, errors.New("端到端目标身份不匹配")
	}
	rt.mu.RLock()
	member, ok := rt.record.ActiveMember(expectedPeerID)
	rt.mu.RUnlock()
	if !ok || !crypto.Verify(member.PublicKey, e2eSignMsg(gid, ekm, "server"), ack.Signature) {
		_ = ch.Close()
		return nil, errors.New("目标节点端到端签名校验失败")
	}
	return ch, nil
}

func (rt *Runtime) upgradeE2EServer(cc *CircuitConn) (*crypto.Channel, string, error) {
	ch, err := crypto.WrapTLSServer(cc, defaultLinkTimeout)
	if err != nil {
		return nil, "", err
	}
	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		_ = ch.Close()
		return nil, "", err
	}
	_ = ch.SetReadDeadline(time.Now().Add(defaultLinkTimeout))
	f, err := ReadFrame(ch)
	_ = ch.SetReadDeadline(time.Time{})
	if err != nil || f.Type != FrameLinkAuth {
		_ = ch.Close()
		return nil, "", errors.New("发送端端到端认证失败")
	}
	var req e2eAuthPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		_ = ch.Close()
		return nil, "", err
	}
	gid := rt.GroupID()
	rt.mu.RLock()
	member, ok := rt.record.ActiveMember(req.DeviceID)
	rt.mu.RUnlock()
	if !ok || !crypto.Verify(member.PublicKey, e2eSignMsg(gid, ekm, "client"), req.Signature) {
		_ = ch.Close()
		return nil, "", errors.New("发送端不在有效群成员名册中或签名无效")
	}
	if err := WriteJSONFrame(ch, FrameLinkAuthAck, e2eAuthPayload{
		DeviceID:  rt.selfID,
		Signature: rt.opts.Identity.Sign(e2eSignMsg(gid, ekm, "server")),
	}); err != nil {
		_ = ch.Close()
		return nil, "", err
	}
	return ch, req.DeviceID, nil
}

func (rt *Runtime) serveIncomingTransferCircuit(cc *CircuitConn, expectedOrigin string) {
	defer func() { _ = cc.Close() }()

	e2eCh, peerID, err := rt.upgradeE2EServer(cc)
	if err != nil {
		rt.logger.Warn("group", logx.ErrHandshakeProtocol, "group e2e server auth failed", map[string]any{
			"group_id": rt.GroupID(),
			"origin":   expectedOrigin,
			"error":    err.Error(),
		})
		return
	}
	defer func() { _ = e2eCh.Close() }()

	peerName := rt.memberName(peerID)
	rt.mu.RLock()
	var fp string
	if m, ok := rt.record.Members[peerID]; ok {
		fp = crypto.FingerprintFromPublicKey(m.PublicKey)
	}
	gid := rt.record.ID
	gname := rt.record.Name
	rt.mu.RUnlock()

	res, err := transfer.Receive(rt.ctx, e2eCh, transfer.ReceiveOptions{
		SaveDir:           rt.opts.SaveDir,
		SourceFingerprint: fp,
		ConflictPolicy:    rt.opts.ConflictPolicy,
		Concurrency:       1,
		Logger:            rt.logger,
		AcceptManifest: func(actx context.Context, m manifest.Manifest) (bool, error) {
			if rt.opts.OnAcceptManifest == nil {
				return false, errors.New("未配置群文件接收确认回调")
			}
			return rt.opts.OnAcceptManifest(actx, gid, peerID, peerName, m)
		},
		OnProgress: func(p transfer.Progress) {
			if rt.opts.OnProgress != nil {
				rt.opts.OnProgress(gid, peerID, peerName, p)
			}
		},
	})
	if err != nil {
		rt.logger.Warn("group", logx.ErrTransferFailed, "group file receive failed", map[string]any{
			"group_id": gid,
			"peer_id":  peerID,
			"error":    err.Error(),
		})
		return
	}
	if rt.opts.OnReceiveComplete != nil {
		rt.opts.OnReceiveComplete(ReceiveEvent{
			GroupID:   gid,
			GroupName: gname,
			PeerID:    peerID,
			PeerName:  peerName,
			Result:    res,
		})
	}
}

// --- Maintenance: heartbeat, TTL expiry, Hub+Ring topology rebalancing, and rejoin ---

func (rt *Runtime) maintenanceLoop() {
	defer rt.wg.Done()
	pingTicker := time.NewTicker(rt.opts.PingInterval)
	rebalTicker := time.NewTicker(rt.opts.RebalanceInterval)
	rejoinTicker := time.NewTicker(rt.opts.ReconnectInterval)
	defer pingTicker.Stop()
	defer rebalTicker.Stop()
	defer rejoinTicker.Stop()

	for {
		select {
		case <-rt.ctx.Done():
			return
		case <-pingTicker.C:
			rt.pingAndPrune()
		case <-rebalTicker.C:
			rt.rebalanceTopology()
		case <-rejoinTicker.C:
			rt.rejoinOfflinePeers()
		}
	}
}

func (rt *Runtime) pingAndPrune() {
	now := time.Now()
	rt.mu.Lock()
	linksCopy := make([]*peerLink, 0, len(rt.links))
	for _, l := range rt.links {
		linksCopy = append(linksCopy, l)
	}
	// Refresh our own state timestamp and prune stale remote states.
	if ls := rt.states[rt.selfID]; ls != nil {
		ls.UpdatedAt = now.UnixMilli()
	}
	pruned := false
	for id, ls := range rt.states {
		if id == rt.selfID {
			continue
		}
		if _, direct := rt.links[id]; direct {
			ls.UpdatedAt = now.UnixMilli()
			continue
		}
		if now.Sub(time.UnixMilli(ls.UpdatedAt)) > rt.opts.LinkStateTTL {
			delete(rt.states, id)
			pruned = true
		}
	}
	localCopy := rt.states[rt.selfID].Clone()
	rt.mu.Unlock()

	for _, l := range linksCopy {
		if now.Sub(time.UnixMilli(l.lastSeenMs.Load())) > rt.opts.PingInterval*4 {
			l.close()
			continue
		}
		_ = l.sendJSON(FramePing, pingPayload{SentAtMs: now.UnixMilli()})
		// Also gossip our local state as soft keepalive for multi-hop peers.
		_ = l.sendJSON(FrameGossip, gossipPayload{
			GroupID: rt.GroupID(),
			States:  []*LinkState{localCopy},
		})
	}
	if pruned {
		rt.emitSnapshot()
	}
}

func (rt *Runtime) rebalanceTopology() {
	rt.mu.RLock()
	now := time.Now()
	fresh := rt.cloneFreshStatesLocked(now)
	onlineCaps := make(map[string]NodeCapabilities, len(fresh))
	addrBook := make(map[string][]string, len(fresh))
	for id, ls := range fresh {
		if _, active := rt.record.ActiveMember(id); active {
			onlineCaps[id] = ls.Caps
			addrBook[id] = append([]string(nil), ls.ListenAddrs...)
		}
	}
	onlineCaps[rt.selfID] = rt.opts.Capabilities
	desired := ComputeDesiredTopology(rt.selfID, onlineCaps)

	var toDial []string
	desiredSet := make(map[string]bool, len(desired.DesiredNeighbors))
	for _, nbr := range desired.DesiredNeighbors {
		desiredSet[nbr] = true
		if _, connected := rt.links[nbr]; !connected {
			// Lower ID dials first to avoid duplicate simultaneous links;
			// higher ID still dials if unreachable via ring to ensure convergence.
			if rt.selfID < nbr || len(rt.links) == 0 {
				toDial = append(toDial, nbr)
			}
		}
	}

	// Prune excess non-desired links only when N >= 4 and no active circuit/relay uses them,
	// keeping the overlay strictly sparse O(N) instead of drifting into full mesh.
	var toPrune []*peerLink
	if len(onlineCaps) >= 4 && len(rt.links) > len(desired.DesiredNeighbors) {
		for pid, l := range rt.links {
			if !desiredSet[pid] && !rt.peerHasActiveTraffic(pid) {
				toPrune = append(toPrune, l)
			}
		}
	}
	rt.mu.RUnlock()

	for _, targetID := range toDial {
		addrs := addrBook[targetID]
		if len(addrs) == 0 {
			rt.mu.RLock()
			if m, ok := rt.record.Members[targetID]; ok {
				addrs = append([]string(nil), m.LastAddrs...)
			}
			rt.mu.RUnlock()
		}
		if len(addrs) == 0 {
			continue
		}
		go func(pid string, eps []string) {
			for _, ep := range eps {
				dctx, cancel := context.WithTimeout(rt.ctx, 4*time.Second)
				err := rt.ConnectPeer(dctx, pid, ep)
				cancel()
				if err == nil {
					return
				}
			}
		}(targetID, addrs)
	}

	for _, l := range toPrune {
		l.close()
	}
}

func (rt *Runtime) rejoinOfflinePeers() {
	rt.mu.RLock()
	if rt.record.Mode != ModePersistent {
		rt.mu.RUnlock()
		return
	}
	linkCount := len(rt.links)
	candidates := make(map[string][]string)
	for id, m := range rt.record.Members {
		if id == rt.selfID || m.Removed {
			continue
		}
		if _, connected := rt.links[id]; connected {
			continue
		}
		if _, online := rt.states[id]; online && linkCount > 0 {
			continue
		}
		if len(m.LastAddrs) > 0 {
			candidates[id] = append([]string(nil), m.LastAddrs...)
		}
	}
	rt.mu.RUnlock()

	if linkCount == 0 && rt.lanDisc != nil {
		rt.lanDisc.ProbeNow()
	}

	for pid, addrs := range candidates {
		go func(target string, eps []string) {
			for _, ep := range eps {
				dctx, cancel := context.WithTimeout(rt.ctx, 3*time.Second)
				err := rt.ConnectPeer(dctx, target, ep)
				cancel()
				if err == nil {
					return
				}
			}
		}(pid, addrs)
	}

	// If isolated (no links) and persistent with other members, try optional E2EE rendezvous.
	if linkCount == 0 && len(candidates) > 0 && rt.opts.EnableRendezvous {
		rt.ensureRendezvousRejoin()
	}
}

func (rt *Runtime) onDiscoveredMember(peerID, addr string) {
	if peerID == "" || peerID == rt.selfID || addr == "" {
		return
	}
	rt.mu.RLock()
	_, active := rt.record.ActiveMember(peerID)
	_, connected := rt.links[peerID]
	rt.mu.RUnlock()
	if !active || connected {
		return
	}
	go func() {
		dctx, cancel := context.WithTimeout(rt.ctx, 4*time.Second)
		defer cancel()
		_ = rt.ConnectPeer(dctx, peerID, addr)
	}()
}

func (rt *Runtime) peerHasActiveTraffic(peerID string) bool {
	rt.circuitsMu.Lock()
	defer rt.circuitsMu.Unlock()
	for _, r := range rt.relays {
		if r.prevPeer == peerID || r.nextPeer == peerID {
			return true
		}
	}
	for _, cc := range rt.circuits {
		if cc.remoteAddr.String() == "group://"+peerID {
			return true
		}
	}
	return false
}

func (rt *Runtime) dialRaw(ctx context.Context, targetPeerID, addr string) (net.Conn, error) {
	if rt.opts.DialFunc != nil {
		return rt.opts.DialFunc(ctx, targetPeerID, addr)
	}
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", addr)
}

func (rt *Runtime) refreshLocalLinkStateLocked() {
	rt.localSeq++
	nbrs := make(map[string]int64, len(rt.links))
	for pid, l := range rt.links {
		rtt := l.rttMs.Load()
		if rtt < 1 {
			rtt = 1
		}
		nbrs[pid] = rtt
	}
	adv := rt.computeAdvertisedAddrs()
	rt.states[rt.selfID] = &LinkState{
		DeviceID:    rt.selfID,
		Seq:         rt.localSeq,
		Neighbors:   nbrs,
		Caps:        rt.opts.Capabilities,
		ListenAddrs: adv,
		UpdatedAt:   time.Now().UnixMilli(),
	}
}

func (rt *Runtime) buildFullGossipLocked() *gossipPayload {
	states := make([]*LinkState, 0, len(rt.states))
	for _, ls := range rt.states {
		states = append(states, ls.Clone())
	}
	members := make([]*MemberRecord, 0, len(rt.record.Members))
	for _, m := range rt.record.Members {
		members = append(members, m.Clone())
	}
	joins := make([]PendingJoinNotice, 0, len(rt.pendingJoins))
	for _, pj := range rt.pendingJoins {
		joins = append(joins, pj)
	}
	resolved := make([]string, 0, len(rt.resolvedJoins))
	for id := range rt.resolvedJoins {
		resolved = append(resolved, id)
	}
	return &gossipPayload{
		GroupID:       rt.record.ID,
		States:        states,
		Members:       members,
		PendingJoins:  joins,
		ResolvedJoins: resolved,
	}
}

func (rt *Runtime) broadcastLocalState(excludePeer string) {
	rt.mu.RLock()
	g := &gossipPayload{
		GroupID: rt.record.ID,
		States:  []*LinkState{rt.states[rt.selfID].Clone()},
	}
	rt.broadcastGossipLocked(g, excludePeer)
	rt.mu.RUnlock()
}

func (rt *Runtime) broadcastGossipLocked(g *gossipPayload, excludePeer string) {
	for pid, l := range rt.links {
		if pid == excludePeer {
			continue
		}
		link := l
		payload := g
		go func() {
			_ = link.sendJSON(FrameGossip, payload)
		}()
	}
}

func (rt *Runtime) cloneFreshStatesLocked(now time.Time) map[string]*LinkState {
	out := make(map[string]*LinkState, len(rt.states))
	for id, ls := range rt.states {
		if id == rt.selfID || rt.links[id] != nil || now.Sub(time.UnixMilli(ls.UpdatedAt)) <= rt.opts.LinkStateTTL {
			out[id] = ls.Clone()
		}
	}
	return out
}

func (rt *Runtime) memberName(deviceID string) string {
	rt.mu.RLock()
	defer rt.mu.RUnlock()
	return rt.memberNameLocked(deviceID)
}

func (rt *Runtime) memberNameLocked(deviceID string) string {
	if m, ok := rt.record.Members[deviceID]; ok && m.Name != "" {
		return m.Name
	}
	if len(deviceID) >= 8 {
		return deviceID[:8]
	}
	return deviceID
}

func (rt *Runtime) computeAdvertisedAddrs() []string {
	var eps []string
	if len(rt.opts.AdvertisedAddrs) > 0 {
		eps = append(eps, rt.opts.AdvertisedAddrs...)
	}
	if !rt.opts.AllowLoopback && rt.listenPort > 0 {
		eps = append(eps, collectLocalEndpoints(rt.listenPort)...)
	}
	if len(eps) == 0 && rt.listenAddr != "" {
		eps = append(eps, rt.listenAddr)
	}
	return mergeUniqueStrings(nil, eps, 8)
}

func (rt *Runtime) persistLocked() {
	if rt.opts.Store != nil && rt.record.Mode == ModePersistent {
		_ = rt.opts.Store.Upsert(rt.record)
	}
}

func (rt *Runtime) emitSnapshot() {
	if rt.opts.OnChanged == nil {
		return
	}
	snap := rt.Snapshot()
	go rt.opts.OnChanged(snap)
}
