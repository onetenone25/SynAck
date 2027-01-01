package group

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"synack/internal/crypto"
	"synack/internal/manifest"
)

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", desc)
}

func TestDesiredTopologyHubAndRingScaling(t *testing.T) {
	// 1 node -> standby
	t1 := ComputeDesiredTopology("A", map[string]NodeCapabilities{
		"A": {IsDesktop: true, AllowRelay: true},
	})
	if t1.Mode != "standby" || len(t1.DesiredNeighbors) != 0 || len(t1.HubIDs) != 0 {
		t.Fatalf("unexpected 1-node topology: %+v", t1)
	}

	// 2 nodes -> direct_1v1 (zero hub overhead)
	t2 := ComputeDesiredTopology("A", map[string]NodeCapabilities{
		"A": {IsDesktop: true, AllowRelay: true},
		"B": {IsDesktop: false, AllowRelay: false},
	})
	if t2.Mode != "direct_1v1" || len(t2.HubIDs) != 0 || len(t2.DesiredNeighbors) != 1 || t2.DesiredNeighbors[0] != "B" {
		t.Fatalf("unexpected 2-node topology: %+v", t2)
	}

	// 10 nodes (2 desktops + 8 phones): total undirected edges must be far less than full mesh (45),
	// and desktops must win Hub election over mobile phones.
	online := make(map[string]NodeCapabilities, 10)
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("node-%02d", i)
		online[id] = NodeCapabilities{
			IsDesktop:     i == 3 || i == 7,
			AllowRelay:    i == 3 || i == 7,
			HasDirectIPv6: i == 3,
		}
	}
	hubs := ElectHubs(online)
	if len(hubs) != 2 || hubs[0] != "node-03" || hubs[1] != "node-07" {
		t.Fatalf("expected desktop hubs [node-03 node-07], got %v", hubs)
	}
	edgeSet := make(map[string]struct{})
	for id := range online {
		dt := ComputeDesiredTopology(id, online)
		if dt.Mode != "hub_and_ring" {
			t.Fatalf("expected hub_and_ring for 10 nodes, got %s", dt.Mode)
		}
		if id != "node-03" && len(dt.DesiredNeighbors) > 3 {
			t.Fatalf("non-primary-hub %s has too many desired links: %v", id, dt.DesiredNeighbors)
		}
		for _, nbr := range dt.DesiredNeighbors {
			a, b := id, nbr
			if a > b {
				a, b = b, a
			}
			edgeSet[a+"-"+b] = struct{}{}
		}
	}
	if len(edgeSet) >= 25 {
		t.Fatalf("expected sparse O(N) overlay edges (<25 vs 45 full-mesh), got %d", len(edgeSet))
	}
}

func makePreApprovedGroup(t *testing.T, mode GroupMode, count int) ([]*crypto.Identity, *GroupRecord) {
	t.Helper()
	ids := make([]*crypto.Identity, count)
	for i := 0; i < count; i++ {
		id, err := crypto.NewEphemeralIdentity()
		if err != nil {
			t.Fatalf("new identity: %v", err)
		}
		ids[i] = id
	}
	// Sort identities by DeviceID so A < B < C < D deterministically!
	sort.Slice(ids, func(i, j int) bool {
		return ids[i].DeviceID() < ids[j].DeviceID()
	})
	rec, err := NewGroupRecord(ids[0], "Node-A", "TestGroup", mode, nil)
	if err != nil {
		t.Fatalf("new group record: %v", err)
	}
	now := time.Now().Unix()
	for i := 1; i < count; i++ {
		name := fmt.Sprintf("Node-%c", 'A'+i)
		mr, err := SignMemberRecord(rec.ID, ids[0], ids[i].PublicKey(), name, now+int64(i))
		if err != nil {
			t.Fatalf("sign member: %v", err)
		}
		if _, err := rec.MergeMember(mr); err != nil {
			t.Fatalf("merge member: %v", err)
		}
	}
	return ids, rec
}

func TestBlindRelayViaHubAndZeroPlaintextLeak(t *testing.T) {
	ids, baseRec := makePreApprovedGroup(t, ModeEphemeral, 4)
	idA, idB, idC, idD := ids[0].DeviceID(), ids[1].DeviceID(), ids[2].DeviceID(), ids[3].DeviceID()

	// Block direct connections between A<->D, A<->C, C<->D so A MUST relay through Hub B to reach D!
	blocked := map[string]bool{
		idA + "|" + idD: true, idD + "|" + idA: true,
		idA + "|" + idC: true, idC + "|" + idA: true,
		idC + "|" + idD: true, idD + "|" + idC: true,
	}
	dialFilter := func(selfID string) func(context.Context, string, string) (net.Conn, error) {
		return func(ctx context.Context, targetID, addr string) (net.Conn, error) {
			if targetID != "" && blocked[selfID+"|"+targetID] {
				return nil, errors.New("simulated firewall blocked direct link")
			}
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", addr)
		}
	}

	var (
		sniffMu    sync.Mutex
		sniffBytes []byte
		sniffCalls int
	)

	tmpDir := t.TempDir()
	saveDirs := make([]string, 4)
	rts := make([]*Runtime, 4)
	for i := 0; i < 4; i++ {
		saveDirs[i] = filepath.Join(tmpDir, fmt.Sprintf("recv-%d", i))
		_ = os.MkdirAll(saveDirs[i], 0o755)
		caps := NodeCapabilities{
			IsDesktop:  i == 1, // B is the desktop Hub
			AllowRelay: i == 1,
		}
		var sniffer func(string, string, []byte)
		if i == 1 {
			sniffer = func(hopID, cid string, raw []byte) {
				sniffMu.Lock()
				sniffCalls++
				sniffBytes = append(sniffBytes, raw...)
				sniffMu.Unlock()
			}
		}
		rt, err := StartRuntime(context.Background(), baseRec, RuntimeOptions{
			Identity:          ids[i],
			DeviceName:        fmt.Sprintf("Node-%c", 'A'+i),
			Capabilities:      caps,
			ListenAddr:        "127.0.0.1:0",
			SaveDir:           saveDirs[i],
			AllowLoopback:     true,
			PingInterval:      200 * time.Millisecond,
			RebalanceInterval: 250 * time.Millisecond,
			ReconnectInterval: 500 * time.Millisecond,
			LinkStateTTL:      3 * time.Second,
			DialFunc:          dialFilter(ids[i].DeviceID()),
			RelaySniffer:      sniffer,
			OnAcceptManifest: func(ctx context.Context, gid, pid, pname string, m manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		if err != nil {
			t.Fatalf("start runtime %d: %v", i, err)
		}
		defer func(r *Runtime) { _ = r.Close() }(rt)
		rts[i] = rt
	}

	// Wire A—B, C—B, D—B through Hub B.
	ctx := context.Background()
	if err := rts[0].ConnectPeer(ctx, idB, rts[1].ListenAddr()); err != nil {
		t.Fatalf("A->B connect: %v", err)
	}
	if err := rts[2].ConnectPeer(ctx, idB, rts[1].ListenAddr()); err != nil {
		t.Fatalf("C->B connect: %v", err)
	}
	if err := rts[3].ConnectPeer(ctx, idB, rts[1].ListenAddr()); err != nil {
		t.Fatalf("D->B connect: %v", err)
	}

	// Wait for Link-State gossip to converge so A sees a 2-hop route A -> B -> D.
	waitUntil(t, 5*time.Second, "A routes to D via Hub B", func() bool {
		snap := rts[0].Snapshot()
		for _, m := range snap.Members {
			if m.DeviceID == idD && m.Online && m.HopCount == 2 && len(m.RoutePath) == 3 && m.RoutePath[1] == idB {
				return true
			}
		}
		return false
	})

	// Create a file with distinct plaintext markers to verify zero leakage at relay B.
	secretFileName := "SECRET_SYNACK_FILENAME_42.txt"
	secretMarker := []byte("TOP_SECRET_BLIND_RELAY_PAYLOAD_99999")
	payload := bytes.Repeat(append(secretMarker, '\n'), 2048) // ~75 KiB
	srcPath := filepath.Join(tmpDir, secretFileName)
	if err := os.WriteFile(srcPath, payload, 0o600); err != nil {
		t.Fatalf("write src: %v", err)
	}

	results, err := rts[0].SendPathsToPeers(ctx, []string{srcPath}, []string{idD}, false)
	if err != nil {
		t.Fatalf("SendPathsToPeers failed: %v", err)
	}
	if len(results) != 1 || !results[0].Success {
		t.Fatalf("expected relay send success, got %+v", results)
	}
	if results[0].HopCount != 2 || len(results[0].Path) != 3 || results[0].Path[1] != idB {
		t.Fatalf("expected 2-hop route [A B D], got %+v", results[0].Path)
	}

	// Verify D received exact decrypted file bytes.
	gotBytes, err := os.ReadFile(filepath.Join(saveDirs[3], secretFileName))
	if err != nil {
		t.Fatalf("read received file on D: %v", err)
	}
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("received file content mismatch: got %d bytes, want %d", len(gotBytes), len(payload))
	}

	// Verify intermediate Hub B relayed real ciphertext and ZERO plaintext leaked!
	sniffMu.Lock()
	captured := append([]byte(nil), sniffBytes...)
	calls := sniffCalls
	sniffMu.Unlock()

	if calls == 0 || len(captured) < len(payload) {
		t.Fatalf("expected Hub B to relay encrypted frames, got calls=%d bytes=%d", calls, len(captured))
	}
	if bytes.Contains(captured, secretMarker) {
		t.Fatalf("SECURITY FAILURE: plaintext file payload leaked at intermediate relay B!")
	}
	if bytes.Contains(captured, []byte(secretFileName)) {
		t.Fatalf("SECURITY FAILURE: plaintext filename leaked at intermediate relay B!")
	}
}

func TestReverseRingRerouteOnLinkCut(t *testing.T) {
	ids, baseRec := makePreApprovedGroup(t, ModeEphemeral, 4)
	idA, idB, idC, idD := ids[0].DeviceID(), ids[1].DeviceID(), ids[2].DeviceID(), ids[3].DeviceID()

	// Allow strictly the 4-node ring A - B - C - D - A (block diagonals A-C and B-D).
	var blockMu sync.RWMutex
	blocked := map[string]bool{
		idA + "|" + idC: true, idC + "|" + idA: true,
		idB + "|" + idD: true, idD + "|" + idB: true,
	}
	isBlocked := func(u, v string) bool {
		blockMu.RLock()
		defer blockMu.RUnlock()
		return blocked[u+"|"+v]
	}

	tmpDir := t.TempDir()
	rts := make([]*Runtime, 4)
	saveDirs := make([]string, 4)
	for i := 0; i < 4; i++ {
		saveDirs[i] = filepath.Join(tmpDir, fmt.Sprintf("ring-%d", i))
		_ = os.MkdirAll(saveDirs[i], 0o755)
		selfID := ids[i].DeviceID()
		rt, err := StartRuntime(context.Background(), baseRec, RuntimeOptions{
			Identity:          ids[i],
			DeviceName:        fmt.Sprintf("Ring-%c", 'A'+i),
			Capabilities:      NodeCapabilities{IsDesktop: true, AllowRelay: true},
			ListenAddr:        "127.0.0.1:0",
			SaveDir:           saveDirs[i],
			AllowLoopback:     true,
			PingInterval:      150 * time.Millisecond,
			RebalanceInterval: 200 * time.Millisecond,
			ReconnectInterval: 500 * time.Millisecond,
			LinkStateTTL:      3 * time.Second,
			DialFunc: func(ctx context.Context, targetID, addr string) (net.Conn, error) {
				if targetID != "" && isBlocked(selfID, targetID) {
					return nil, errors.New("simulated cut/blocked link")
				}
				return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", addr)
			},
			OnAcceptManifest: func(ctx context.Context, gid, pid, pname string, m manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		if err != nil {
			t.Fatalf("start ring node %d: %v", i, err)
		}
		defer func(r *Runtime) { _ = r.Close() }(rt)
		rts[i] = rt
	}

	// Connect ring edges: A-B, B-C, C-D, D-A.
	ctx := context.Background()
	_ = rts[0].ConnectPeer(ctx, idB, rts[1].ListenAddr())
	_ = rts[1].ConnectPeer(ctx, idC, rts[2].ListenAddr())
	_ = rts[2].ConnectPeer(ctx, idD, rts[3].ListenAddr())
	_ = rts[0].ConnectPeer(ctx, idD, rts[3].ListenAddr())

	// Initially B -> C is direct (1 hop).
	waitUntil(t, 5*time.Second, "B -> C direct 1-hop", func() bool {
		for _, m := range rts[1].Snapshot().Members {
			if m.DeviceID == idC && m.HopCount == 1 {
				return true
			}
		}
		return false
	})

	// Now CUT the B <-> C edge!
	blockMu.Lock()
	blocked[idB+"|"+idC] = true
	blocked[idC+"|"+idB] = true
	blockMu.Unlock()
	rts[1].DropPeerLink(idC)
	rts[2].DropPeerLink(idB)

	// Wait for B to automatically reroute the OTHER WAY around the ring: B -> A -> D -> C (3 hops)!
	waitUntil(t, 5*time.Second, "B reroutes reverse ring B->A->D->C", func() bool {
		for _, m := range rts[1].Snapshot().Members {
			if m.DeviceID == idC && m.HopCount == 3 && len(m.RoutePath) == 4 &&
				m.RoutePath[0] == idB && m.RoutePath[1] == idA && m.RoutePath[2] == idD && m.RoutePath[3] == idC {
				return true
			}
		}
		return false
	})

	// Actually transfer a file from B to C across the 3-hop reverse ring!
	srcPath := filepath.Join(tmpDir, "reverse-ring.bin")
	data := bytes.Repeat([]byte("REVERSE-RING-OK-"), 1024)
	if err := os.WriteFile(srcPath, data, 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	res, err := rts[1].SendPathsToPeers(ctx, []string{srcPath}, []string{idC}, false)
	if err != nil || len(res) != 1 || !res[0].Success {
		t.Fatalf("reverse ring transfer failed: err=%v res=%+v", err, res)
	}
	if res[0].HopCount != 3 {
		t.Fatalf("expected 3-hop reverse ring transfer, got %d hops (%v)", res[0].HopCount, res[0].Path)
	}
	got, err := os.ReadFile(filepath.Join(saveDirs[2], "reverse-ring.bin"))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("received reverse-ring file mismatch: err=%v len=%d", err, len(got))
	}
}

func TestDynamicShrinkTo1v1HubFailoverAndRejoin(t *testing.T) {
	ids, baseRec := makePreApprovedGroup(t, ModePersistent, 4)
	idA, idB, idC, idD := ids[0].DeviceID(), ids[1].DeviceID(), ids[2].DeviceID(), ids[3].DeviceID()

	tmpDir := t.TempDir()
	stores := make([]*Store, 4)
	rts := make([]*Runtime, 4)
	startNode := func(i int, rec *GroupRecord) *Runtime {
		cfgDir := filepath.Join(tmpDir, fmt.Sprintf("cfg-%d", i))
		st, err := OpenStore(cfgDir)
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		stores[i] = st
		saveDir := filepath.Join(tmpDir, fmt.Sprintf("save-%d", i))
		_ = os.MkdirAll(saveDir, 0o755)
		rt, err := StartRuntime(context.Background(), rec, RuntimeOptions{
			Identity:          ids[i],
			DeviceName:        fmt.Sprintf("Peer-%c", 'A'+i),
			Capabilities:      NodeCapabilities{IsDesktop: i == 1 || i == 2, AllowRelay: true},
			ListenAddr:        "127.0.0.1:0",
			SaveDir:           saveDir,
			Store:             st,
			AllowLoopback:     true,
			PingInterval:      120 * time.Millisecond,
			RebalanceInterval: 150 * time.Millisecond,
			ReconnectInterval: 200 * time.Millisecond,
			LinkStateTTL:      700 * time.Millisecond,
			OnAcceptManifest: func(ctx context.Context, gid, pid, pname string, m manifest.Manifest) (bool, error) {
				return true, nil
			},
		})
		if err != nil {
			t.Fatalf("start node %d: %v", i, err)
		}
		return rt
	}

	for i := 0; i < 4; i++ {
		rts[i] = startNode(i, baseRec)
	}
	defer func() {
		for _, r := range rts {
			if r != nil {
				_ = r.Close()
			}
		}
	}()

	ctx := context.Background()
	_ = rts[0].ConnectPeer(ctx, idB, rts[1].ListenAddr())
	_ = rts[1].ConnectPeer(ctx, idC, rts[2].ListenAddr())
	_ = rts[2].ConnectPeer(ctx, idD, rts[3].ListenAddr())

	// Wait until all 4 are online and B is elected Hub (since B and C are desktops and B < C).
	waitUntil(t, 5*time.Second, "4 peers converged with B as Hub", func() bool {
		snap := rts[2].Snapshot()
		return snap.OnlineCount == 4 && snap.TopologyMode == "hub_and_ring" && len(snap.HubIDs) == 1 && snap.HubIDs[0] == idB
	})

	// Step 1: A goes offline -> shrinks dynamically to 3 peers (B, C, D).
	savedA := rts[0].Record()
	_ = rts[0].Close()
	rts[0] = nil

	waitUntil(t, 4*time.Second, "shrink to 3 online peers", func() bool {
		snap := rts[2].Snapshot()
		return snap.OnlineCount == 3 && snap.TopologyMode == "ring"
	})

	// Step 2: Hub B also goes offline -> shrinks smoothly to 2-peer direct_1v1 (C <-> D)!
	savedB := rts[1].Record()
	_ = rts[1].Close()
	rts[1] = nil

	waitUntil(t, 4*time.Second, "shrink to 2-peer direct_1v1", func() bool {
		snap := rts[2].Snapshot()
		return snap.OnlineCount == 2 && snap.TopologyMode == "direct_1v1" && len(snap.HubIDs) == 0
	})

	// Verify C <-> D still transfers cleanly in direct_1v1 mode.
	f1 := filepath.Join(tmpDir, "two-peer.txt")
	_ = os.WriteFile(f1, []byte("hello 1v1 fallback"), 0o600)
	res, err := rts[2].SendPathsToPeers(ctx, []string{f1}, []string{idD}, false)
	if err != nil || len(res) != 1 || !res[0].Success || res[0].HopCount != 1 {
		t.Fatalf("1v1 fallback send failed: err=%v res=%+v", err, res)
	}

	// Step 3: A and B come back online from their persisted records -> auto-rejoin into 4-peer Hub+Ring!
	rts[0] = startNode(0, savedA)
	rts[1] = startNode(1, savedB)

	waitUntil(t, 6*time.Second, "A and B automatically rejoin into 4-peer group", func() bool {
		snap := rts[0].Snapshot()
		return snap.OnlineCount == 4 && snap.TopologyMode == "hub_and_ring"
	})
	_ = idA
}

func TestWeakJoinNotificationSingleMemberApprovesAndMultiTargetSend(t *testing.T) {
	ids, baseRec := makePreApprovedGroup(t, ModeEphemeral, 3) // A, B, C already in group
	idDIdentity, err := crypto.NewEphemeralIdentity()
	if err != nil {
		t.Fatalf("new D identity: %v", err)
	}
	idB, idC, idD := ids[1].DeviceID(), ids[2].DeviceID(), idDIdentity.DeviceID()

	tmpDir := t.TempDir()
	var (
		bOfferCount atomic.Int32
		cOfferCount atomic.Int32
		dOfferCount atomic.Int32
	)

	makeOpts := func(id *crypto.Identity, name string, saveSub string, counter *atomic.Int32) RuntimeOptions {
		sd := filepath.Join(tmpDir, saveSub)
		_ = os.MkdirAll(sd, 0o755)
		return RuntimeOptions{
			Identity:          id,
			DeviceName:        name,
			Capabilities:      NodeCapabilities{IsDesktop: true, AllowRelay: true},
			ListenAddr:        "127.0.0.1:0",
			SaveDir:           sd,
			AllowLoopback:     true,
			PingInterval:      150 * time.Millisecond,
			RebalanceInterval: 200 * time.Millisecond,
			LinkStateTTL:      3 * time.Second,
			OnAcceptManifest: func(ctx context.Context, gid, pid, pname string, m manifest.Manifest) (bool, error) {
				if counter != nil {
					counter.Add(1)
				}
				return true, nil
			},
		}
	}

	rtA, err := StartRuntime(context.Background(), baseRec, makeOpts(ids[0], "Node-A", "save-a", nil))
	if err != nil {
		t.Fatalf("start A: %v", err)
	}
	defer func() { _ = rtA.Close() }()
	rtB, err := StartRuntime(context.Background(), baseRec, makeOpts(ids[1], "Node-B", "save-b", &bOfferCount))
	if err != nil {
		t.Fatalf("start B: %v", err)
	}
	defer func() { _ = rtB.Close() }()
	rtC, err := StartRuntime(context.Background(), baseRec, makeOpts(ids[2], "Node-C", "save-c", &cOfferCount))
	if err != nil {
		t.Fatalf("start C: %v", err)
	}
	defer func() { _ = rtC.Close() }()

	ctx := context.Background()
	_ = rtA.ConnectPeer(ctx, idB, rtB.ListenAddr())
	_ = rtB.ConnectPeer(ctx, idC, rtC.ListenAddr())
	waitUntil(t, 4*time.Second, "A, B, C online", func() bool {
		return rtA.Snapshot().OnlineCount == 3 && rtB.Snapshot().OnlineCount == 3
	})

	// A generates an invite code; newcomer D requests to join via A.
	inviteStr, _, err := rtA.BuildInvite(5 * time.Minute)
	if err != nil {
		t.Fatalf("build invite: %v", err)
	}

	var (
		applicantCode atomic.Value
		rtDCh         = make(chan *Runtime, 1)
		joinErrCh     = make(chan error, 1)
	)
	go func() {
		rtD, jerr := JoinWithInvite(ctx, inviteStr, makeOpts(idDIdentity, "Newcomer-D", "save-d", &dOfferCount), func(code, gname, inviter string) {
			applicantCode.Store(code)
		})
		if jerr != nil {
			joinErrCh <- jerr
			return
		}
		rtDCh <- rtD
	}()

	// Verify weak notification propagates to ALL online members (including non-host B and C) without blocking!
	var reqIDOnB, codeOnB string
	waitUntil(t, 5*time.Second, "B receives weak pending join notice", func() bool {
		joins := rtB.Snapshot().PendingJoins
		if len(joins) == 1 {
			reqIDOnB = joins[0].RequestID
			codeOnB = joins[0].VerificationCode
			return true
		}
		return false
	})
	waitUntil(t, 5*time.Second, "C also sees weak pending join notice", func() bool {
		return len(rtC.Snapshot().PendingJoins) == 1
	})

	// Verify the 12-digit verification code matches newcomer D's screen exactly.
	if gotApplicantCode, _ := applicantCode.Load().(string); gotApplicantCode == "" || gotApplicantCode != codeOnB {
		t.Fatalf("12-digit verification code mismatch: applicant=%q approverB=%q", gotApplicantCode, codeOnB)
	}

	// Single non-host member B clicks Approve!
	if err := rtB.ResolvePendingJoin(reqIDOnB, true, ""); err != nil {
		t.Fatalf("B approve newcomer D failed: %v", err)
	}

	var rtD *Runtime
	select {
	case err := <-joinErrCh:
		t.Fatalf("D join failed: %v", err)
	case rtD = <-rtDCh:
		defer func() { _ = rtD.Close() }()
	case <-time.After(6 * time.Second):
		t.Fatalf("timed out waiting for D to receive join approval")
	}

	// Verify weak notices auto-dismiss on A, B, and C, and all 4 peers converge!
	waitUntil(t, 5*time.Second, "all pending join notices auto-dismissed and 4 peers online", func() bool {
		return len(rtA.Snapshot().PendingJoins) == 0 &&
			len(rtB.Snapshot().PendingJoins) == 0 &&
			len(rtC.Snapshot().PendingJoins) == 0 &&
			rtA.Snapshot().OnlineCount == 4 &&
			rtD.Snapshot().OnlineCount == 4
	})

	// Selective multi-target send: A sends ONLY to [C, D] -> B must NOT be disturbed at all!
	selFile := filepath.Join(tmpDir, "selected-only.txt")
	_ = os.WriteFile(selFile, []byte("only for C and D"), 0o600)
	selRes, err := rtA.SendPathsToPeers(ctx, []string{selFile}, []string{idC, idD}, false)
	if err != nil || len(selRes) != 2 || !selRes[0].Success || !selRes[1].Success {
		t.Fatalf("selective multi-target send failed: err=%v res=%+v", err, selRes)
	}
	if bOfferCount.Load() != 0 {
		t.Fatalf("unselected peer B should NOT receive any offer, got %d", bOfferCount.Load())
	}
	if cOfferCount.Load() != 1 || dOfferCount.Load() != 1 {
		t.Fatalf("expected C=1 D=1 offers, got C=%d D=%d", cOfferCount.Load(), dOfferCount.Load())
	}

	// Broadcast send: A broadcasts to all online members -> B, C, D all receive!
	bcFile := filepath.Join(tmpDir, "broadcast-all.txt")
	_ = os.WriteFile(bcFile, []byte("broadcast to everyone"), 0o600)
	bcRes, err := rtA.SendPathsToPeers(ctx, []string{bcFile}, nil, true)
	if err != nil || len(bcRes) != 3 {
		t.Fatalf("broadcast send failed: err=%v res=%+v", err, bcRes)
	}
	for _, r := range bcRes {
		if !r.Success {
			t.Fatalf("broadcast recipient %s failed: %s", r.PeerName, r.Error)
		}
	}
	if bOfferCount.Load() != 1 || cOfferCount.Load() != 2 || dOfferCount.Load() != 2 {
		t.Fatalf("expected post-broadcast offers B=1 C=2 D=2, got B=%d C=%d D=%d",
			bOfferCount.Load(), cOfferCount.Load(), dOfferCount.Load())
	}
}
