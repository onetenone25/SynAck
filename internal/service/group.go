package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"synack/internal/crypto"
	"synack/internal/group"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/platform"
	"synack/internal/store"
	"synack/internal/transfer"
)

// SetGroupAcceptManifest registers the UI callback used when an incoming file
// arrives over a group overlay (only asks user to accept/reject the file, no
// repeated 12-digit code check since membership is already signed).
func (a *App) SetGroupAcceptManifest(fn func(ctx context.Context, groupID, peerID, peerName string, m manifest.Manifest) (bool, error)) {
	a.groupMu.Lock()
	a.groupAcceptFn = fn
	a.groupMu.Unlock()
}

func (a *App) groupRuntimeOptions() group.RuntimeOptions {
	ipv6 := platform.InspectIPv6Status()
	isDesktop := runtime.GOOS != "android"
	return group.RuntimeOptions{
		Identity:   a.Identity,
		DeviceName: a.Config.DeviceName,
		Capabilities: group.NodeCapabilities{
			IsDesktop:     isDesktop,
			AllowRelay:    a.Config.IsGroupRelayAllowed(),
			HasDirectIPv6: ipv6.HasGlobalIPv6,
			OnlineSince:   time.Now().Unix(),
		},
		SaveDir:           a.Config.SaveDir,
		ConflictPolicy:    a.Config.ConflictPolicy,
		Store:             a.GroupStore,
		Logger:            a.Logger,
		EnableRendezvous:  a.Config.EnableRendezvous,
		RendezvousServers: a.Config.RendezvousServers,
		OnChanged: func(snap group.GroupSnapshot) {
			cp := snap
			a.emit(Event{
				Time:    time.Now(),
				Kind:    EventGroupChanged,
				Group:   &cp,
				Message: fmt.Sprintf("群组 %s 状态已更新（在线 %d/%d）", snap.Name, snap.OnlineCount, snap.TotalMembers),
			})
		},
		OnAcceptManifest: func(ctx context.Context, groupID, peerID, peerName string, m manifest.Manifest) (bool, error) {
			a.groupMu.RLock()
			fn := a.groupAcceptFn
			a.groupMu.RUnlock()
			if fn == nil {
				return false, errors.New("当前界面未就绪，无法确认群文件接收")
			}
			return fn(ctx, groupID, peerID, peerName, m)
		},
		OnProgress: func(groupID, peerID, peerName string, p transfer.Progress) {
			cp := p
			a.emit(Event{
				Time:     time.Now(),
				Kind:     EventProgress,
				Progress: &cp,
				Message:  fmt.Sprintf("[群组] %s · %s", peerName, p.FileName),
			})
		},
		OnReceiveComplete: func(ev group.ReceiveEvent) {
			if ev.Result == nil {
				return
			}
			rec := a.recordGroupReceiveHistory(ev)
			if a.OnReceiveCompleted != nil {
				a.OnReceiveCompleted(rec, ev.Result.Files)
			}
			a.emit(Event{
				Time:    time.Now(),
				Kind:    EventNotice,
				Message: fmt.Sprintf("已从群组「%s」的 %s 接收：%s", ev.GroupName, ev.PeerName, ev.Result.FileName),
			})
		},
	}
}

func (a *App) recordGroupReceiveHistory(ev group.ReceiveEvent) store.HistoryRecord {
	res := ev.Result
	now := time.Now().UTC()
	rec := store.HistoryRecord{
		ID:           now.Format("20060102150405.000000"),
		TransferID:   res.TransferID,
		Direction:    "receive",
		PeerDeviceID: ev.PeerID,
		PeerName:     fmt.Sprintf("%s (群: %s)", ev.PeerName, ev.GroupName),
		FileName:     res.FileName,
		FileCount:    len(res.Files),
		Size:         res.Size,
		FileHash:     res.FileHash,
		LocalPath:    res.SavedPath,
		Status:       "completed",
		DurationMs:   res.Duration.Milliseconds(),
		Timestamp:    now,
	}
	if a.HistoryStore != nil {
		_ = a.HistoryStore.Add(rec)
	}
	return rec
}

func (a *App) closeAllGroups() {
	a.groupMu.Lock()
	rts := make([]*group.Runtime, 0, len(a.groups))
	for _, rt := range a.groups {
		rts = append(rts, rt)
	}
	a.groups = make(map[string]*group.Runtime)
	a.groupMu.Unlock()

	for _, rt := range rts {
		_ = rt.Close()
	}
}

// ListGroups returns snapshots for all active groups plus inactive persisted groups
// stored on disk (remember: no network traffic is generated until a group is started).
func (a *App) ListGroups() []group.GroupSnapshot {
	a.groupMu.RLock()
	active := make(map[string]*group.Runtime, len(a.groups))
	for id, rt := range a.groups {
		active[id] = rt
	}
	a.groupMu.RUnlock()

	out := make([]group.GroupSnapshot, 0, len(active)+4)
	seen := make(map[string]bool, len(active))
	for id, rt := range active {
		seen[id] = true
		out = append(out, rt.Snapshot())
	}

	if a.GroupStore != nil {
		for _, rec := range a.GroupStore.List() {
			if seen[rec.ID] {
				continue
			}
			out = append(out, inactiveGroupSnapshot(rec, a.Identity.DeviceID()))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		if out[i].Mode != out[j].Mode {
			return out[i].Mode == group.ModePersistent
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func inactiveGroupSnapshot(rec *group.GroupRecord, selfID string) group.GroupSnapshot {
	members := make([]group.PeerStatusSnapshot, 0, len(rec.Members))
	for id, m := range rec.Members {
		if m.Removed {
			continue
		}
		members = append(members, group.PeerStatusSnapshot{
			DeviceID:    id,
			Name:        m.Name,
			Fingerprint: crypto.FingerprintFromPublicKey(m.PublicKey),
			IsSelf:      id == selfID,
			Online:      false,
			HopCount:    -1,
			RouteLabel:  "未上线",
		})
	}
	sort.Slice(members, func(i, j int) bool {
		if members[i].IsSelf != members[j].IsSelf {
			return members[i].IsSelf
		}
		return members[i].DeviceID < members[j].DeviceID
	})
	return group.GroupSnapshot{
		ID:           rec.ID,
		Name:         rec.Name,
		Mode:         rec.Mode,
		Active:       false,
		TopologyMode: "standby",
		OnlineCount:  0,
		TotalMembers: len(members),
		Members:      members,
	}
}

// CreateGroup creates a new persistent or ephemeral group and starts its overlay immediately.
func (a *App) CreateGroup(name string, mode group.GroupMode) (group.GroupSnapshot, error) {
	rec, err := group.NewGroupRecord(a.Identity, a.Config.DeviceName, strings.TrimSpace(name), mode, nil)
	if err != nil {
		return group.GroupSnapshot{}, err
	}
	rt, err := group.StartRuntime(context.Background(), rec, a.groupRuntimeOptions())
	if err != nil {
		return group.GroupSnapshot{}, err
	}
	a.groupMu.Lock()
	a.groups[rec.ID] = rt
	a.groupMu.Unlock()

	snap := rt.Snapshot()
	a.Logger.Info("group", "created group", map[string]any{
		"group_id":   rec.ID,
		"group_name": rec.Name,
		"mode":       string(rec.Mode),
		"listen":     rt.ListenAddr(),
	})
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventGroupChanged,
		Group:   &snap,
		Message: fmt.Sprintf("已创建群组「%s」", rec.Name),
	})
	return snap, nil
}

// StartSavedGroup brings a persisted offline group online and automatically
// attempts to rejoin online peers.
func (a *App) StartSavedGroup(groupID string) (group.GroupSnapshot, error) {
	a.groupMu.RLock()
	if existing, ok := a.groups[groupID]; ok {
		a.groupMu.RUnlock()
		return existing.Snapshot(), nil
	}
	a.groupMu.RUnlock()

	if a.GroupStore == nil {
		return group.GroupSnapshot{}, logx.NewError(logx.ErrInvalidState, "群组存储未初始化", "", nil)
	}
	rec, ok := a.GroupStore.Get(groupID)
	if !ok {
		return group.GroupSnapshot{}, logx.NewError(logx.ErrInvalidArgument, "未找到该群组记录", "", nil)
	}
	rt, err := group.StartRuntime(context.Background(), rec, a.groupRuntimeOptions())
	if err != nil {
		return group.GroupSnapshot{}, err
	}
	a.groupMu.Lock()
	a.groups[groupID] = rt
	a.groupMu.Unlock()

	snap := rt.Snapshot()
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventGroupChanged,
		Group:   &snap,
		Message: fmt.Sprintf("群组「%s」已上线，正在寻找在线成员...", rec.Name),
	})
	return snap, nil
}

// StopGroup disconnects from the group's overlay without leaving a persistent group
// (for ephemeral rooms, stopping destroys the room completely).
func (a *App) StopGroup(groupID string) error {
	a.groupMu.Lock()
	rt, ok := a.groups[groupID]
	if ok {
		delete(a.groups, groupID)
	}
	a.groupMu.Unlock()
	if !ok {
		return nil
	}
	err := rt.Close()
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventGroupChanged,
		Message: "群组已离线",
	})
	return err
}

// LeaveGroup voluntarily signs out of the group, notifies peers, and removes local data.
func (a *App) LeaveGroup(groupID string) error {
	a.groupMu.Lock()
	rt, ok := a.groups[groupID]
	if ok {
		delete(a.groups, groupID)
	}
	a.groupMu.Unlock()

	if ok {
		if err := rt.Leave(); err != nil {
			return err
		}
	} else if a.GroupStore != nil {
		if err := a.GroupStore.Delete(groupID); err != nil {
			return err
		}
	}
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventGroupChanged,
		Message: "已退出群组",
	})
	return nil
}

// BuildGroupInvite generates a signed invite code for an active group.
func (a *App) BuildGroupInvite(groupID string) (string, error) {
	a.groupMu.RLock()
	rt, ok := a.groups[groupID]
	a.groupMu.RUnlock()
	if !ok {
		return "", logx.NewError(logx.ErrInvalidState, "群组当前未上线，请先上线后再生成邀请码", "", nil)
	}
	code, _, err := rt.BuildInvite(10 * time.Minute)
	return code, err
}

// JoinGroupWithInvite submits a join request using inviteText, surfaces the
// 12-digit verification code via onVerifyCode, and registers the joined group
// once any single online member approves.
func (a *App) JoinGroupWithInvite(
	ctx context.Context,
	inviteText string,
	onVerifyCode func(code, groupName, inviterName string),
) (group.GroupSnapshot, error) {
	rt, err := group.JoinWithInvite(ctx, inviteText, a.groupRuntimeOptions(), onVerifyCode)
	if err != nil {
		return group.GroupSnapshot{}, err
	}
	gid := rt.GroupID()
	a.groupMu.Lock()
	if old, exists := a.groups[gid]; exists {
		_ = old.Close()
	}
	a.groups[gid] = rt
	a.groupMu.Unlock()

	snap := rt.Snapshot()
	a.emit(Event{
		Time:    time.Now(),
		Kind:    EventGroupChanged,
		Group:   &snap,
		Message: fmt.Sprintf("已加入群组「%s」", snap.Name),
	})
	return snap, nil
}

// ResolveGroupJoin approves or rejects a pending weak-notification join request.
func (a *App) ResolveGroupJoin(groupID, requestID string, approve bool, reason string) error {
	a.groupMu.RLock()
	rt, ok := a.groups[groupID]
	a.groupMu.RUnlock()
	if !ok {
		return logx.NewError(logx.ErrInvalidState, "群组当前未上线", "", nil)
	}
	return rt.ResolvePendingJoin(requestID, approve, reason)
}

// SendPathsToGroup sends local files/folders to selected online peers or broadcasts
// to all online members in the group.
func (a *App) SendPathsToGroup(
	ctx context.Context,
	groupID string,
	paths []string,
	targetIDs []string,
	broadcastAll bool,
) ([]group.TargetSendResult, error) {
	a.groupMu.RLock()
	rt, ok := a.groups[groupID]
	a.groupMu.RUnlock()
	if !ok {
		return nil, logx.NewError(logx.ErrInvalidState, "群组当前未上线", "", nil)
	}
	results, err := rt.SendPathsToPeers(ctx, paths, targetIDs, broadcastAll)
	if err != nil {
		return nil, err
	}
	// Record successful sends in HistoryStore.
	if a.HistoryStore != nil && len(paths) > 0 {
		for _, r := range results {
			if !r.Success {
				continue
			}
			_ = a.HistoryStore.Add(store.HistoryRecord{
				Direction:    "send",
				PeerDeviceID: r.PeerID,
				PeerName:     fmt.Sprintf("%s (群: %s)", r.PeerName, rt.Record().Name),
				FileName:     filepath.Base(paths[0]),
				FileCount:    len(paths),
				LocalPath:    paths[0],
				Status:       "completed",
				Timestamp:    time.Now().UTC(),
			})
		}
	}
	return results, nil
}
