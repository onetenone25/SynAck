// Package group implements SynAck's decentralized, self-healing Hub-and-Ring
// overlay network for multi-device encrypted file transfers.
//
// Core properties:
//   - Avoids O(N^2) full-mesh connections: maintains O(N) ring links plus
//     1-2 dynamically elected hub shortcuts.
//   - Graceful scaling: 4+ peers -> Hub+Ring, 3 peers -> triangle ring,
//     2 peers -> direct 1-to-1 link (no hub overhead), 1 peer -> standby.
//   - Decentralized hub failover & reverse-ring rerouting on any link or hub failure.
//   - Zero-trust blind relay: intermediate hops forward opaque bytes strictly
//     in memory (zero disk writes) while source and target run end-to-end
//     nested TLS 1.3 authenticated with signed group member Ed25519 keys.
//   - Weak-notification join approval: any single online member can claim and
//     approve a newcomer after standard 12-digit verification, broadcasting a
//     signed membership record that dismisses pending notices everywhere.
package group

import (
	"crypto/ed25519"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
)

// GroupMode distinguishes persistent member circles from ephemeral rooms.
type GroupMode string

const (
	ModePersistent GroupMode = "persistent"
	ModeEphemeral  GroupMode = "ephemeral"
)

const (
	inviteCodePrefix    = "SYNG1-"
	inviteDefaultTTL    = 10 * time.Minute
	memberSignDomain    = "synack-group-member-v1"
	removeSignDomain    = "synack-group-remove-v1"
	inviteSignDomain    = "synack-group-invite-v1"
	endToEndSignDomain  = "synack-group-e2e-v1"
	linkAuthSignDomain  = "synack-group-link-v1"
	joinClaimSignDomain = "synack-group-join-v1"
)

// NodeCapabilities describes a peer's hardware/network suitability for acting
// as a dynamic Hub or relay hop.
type NodeCapabilities struct {
	IsDesktop     bool  `json:"is_desktop"`
	AllowRelay    bool  `json:"allow_relay"`
	HasDirectIPv6 bool  `json:"has_direct_ipv6"`
	OnlineSince   int64 `json:"online_since"`
}

// HubScore deterministically ranks peers for dynamic hub election.
// Desktop/plugged-in devices with relay enabled and direct IPv6 always win over
// battery/metered mobile devices.
func (c NodeCapabilities) HubScore() int {
	score := 0
	if c.IsDesktop {
		score += 40
	}
	if c.AllowRelay {
		score += 30
	}
	if c.HasDirectIPv6 {
		score += 20
	}
	return score
}

// MemberRecord is a cryptographically signed membership entry forming a
// decentralized chain of trust rooted at the group creator.
type MemberRecord struct {
	DeviceID  string   `json:"device_id"`
	PublicKey []byte   `json:"public_key"` // 32-byte Ed25519 public key
	Name      string   `json:"name"`
	AddedBy   string   `json:"added_by"`  // Approver's DeviceID (self for creator)
	AddedAt   int64    `json:"added_at"`  // Unix seconds
	Signature []byte   `json:"signature"` // Ed25519 signature by AddedBy
	LastAddrs []string `json:"last_addrs,omitempty"`
	Removed   bool     `json:"removed,omitempty"`
	RemovedAt int64    `json:"removed_at,omitempty"`
	RemoveSig []byte   `json:"remove_sig,omitempty"` // Self-signed leave record
}

// Clone returns a deep copy of MemberRecord.
func (m *MemberRecord) Clone() *MemberRecord {
	if m == nil {
		return nil
	}
	cp := *m
	cp.PublicKey = append([]byte(nil), m.PublicKey...)
	cp.Signature = append([]byte(nil), m.Signature...)
	cp.LastAddrs = append([]string(nil), m.LastAddrs...)
	cp.RemoveSig = append([]byte(nil), m.RemoveSig...)
	return &cp
}

// SignMemberRecord signs a member endorsement using approver's identity key.
func SignMemberRecord(groupID string, approver *crypto.Identity, targetPub ed25519.PublicKey, targetName string, addedAt int64) (*MemberRecord, error) {
	if approver == nil || len(targetPub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid approver or target public key")
	}
	devID := crypto.DeviceIDFromPublicKey(targetPub)
	rec := &MemberRecord{
		DeviceID:  devID,
		PublicKey: append([]byte(nil), targetPub...),
		Name:      strings.TrimSpace(targetName),
		AddedBy:   approver.DeviceID(),
		AddedAt:   addedAt,
	}
	if rec.Name == "" {
		rec.Name = "SynAck-" + crypto.FingerprintFromPublicKey(targetPub)
	}
	msg := memberSignPayload(groupID, rec)
	rec.Signature = approver.Sign(msg)
	return rec, nil
}

// SignSelfLeave marks a member record as voluntarily left, signed by the leaving peer.
func SignSelfLeave(groupID string, self *crypto.Identity, rec *MemberRecord, removedAt int64) error {
	if self == nil || rec == nil || rec.DeviceID != self.DeviceID() {
		return errors.New("only the member itself can sign a voluntary leave")
	}
	rec.Removed = true
	rec.RemovedAt = removedAt
	rec.RemoveSig = self.Sign(removeSignPayload(groupID, rec.DeviceID, removedAt))
	return nil
}

// VerifyMemberSignature verifies a member record against its approver's public key.
func VerifyMemberSignature(groupID string, rec *MemberRecord, approverPub ed25519.PublicKey) bool {
	if rec == nil || len(rec.PublicKey) != ed25519.PublicKeySize || len(approverPub) != ed25519.PublicKeySize {
		return false
	}
	if crypto.DeviceIDFromPublicKey(rec.PublicKey) != rec.DeviceID {
		return false
	}
	if crypto.DeviceIDFromPublicKey(approverPub) != rec.AddedBy {
		return false
	}
	if !crypto.Verify(approverPub, memberSignPayload(groupID, rec), rec.Signature) {
		return false
	}
	if rec.Removed {
		if !crypto.Verify(rec.PublicKey, removeSignPayload(groupID, rec.DeviceID, rec.RemovedAt), rec.RemoveSig) {
			return false
		}
	}
	return true
}

func memberSignPayload(groupID string, rec *MemberRecord) []byte {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(memberSignDomain))
	_, _ = h.Write([]byte(groupID))
	_, _ = h.Write([]byte(rec.DeviceID))
	_, _ = h.Write(rec.PublicKey)
	_, _ = h.Write([]byte(rec.AddedBy))
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(rec.AddedAt))
	_, _ = h.Write(ts[:])
	return h.Sum(nil)
}

func removeSignPayload(groupID, deviceID string, removedAt int64) []byte {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(removeSignDomain))
	_, _ = h.Write([]byte(groupID))
	_, _ = h.Write([]byte(deviceID))
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(removedAt))
	_, _ = h.Write(ts[:])
	return h.Sum(nil)
}

// GroupRecord holds the metadata, secret, and signed member directory of a group.
type GroupRecord struct {
	ID        string                   `json:"id"`
	Name      string                   `json:"name"`
	Mode      GroupMode                `json:"mode"`
	Secret    []byte                   `json:"secret"` // 32B secret for anonymous discovery/rendezvous only
	CreatorID string                   `json:"creator_id"`
	CreatedAt int64                    `json:"created_at"`
	Members   map[string]*MemberRecord `json:"members"`
}

// Clone returns a deep copy of GroupRecord.
func (g *GroupRecord) Clone() *GroupRecord {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Secret = append([]byte(nil), g.Secret...)
	cp.Members = make(map[string]*MemberRecord, len(g.Members))
	for k, v := range g.Members {
		cp.Members[k] = v.Clone()
	}
	return &cp
}

// ActiveMember returns the active (non-removed) member record if present.
func (g *GroupRecord) ActiveMember(deviceID string) (*MemberRecord, bool) {
	if g == nil {
		return nil, false
	}
	m, ok := g.Members[deviceID]
	if !ok || m == nil || m.Removed {
		return nil, false
	}
	return m, true
}

// MergeMember verifies and merges a signed member record into the group's
// decentralized trust chain. Returns true if the local record was added or updated.
func (g *GroupRecord) MergeMember(rec *MemberRecord) (bool, error) {
	if g == nil || rec == nil {
		return false, errors.New("nil group or member")
	}
	var approverPub ed25519.PublicKey
	if rec.DeviceID == g.CreatorID && rec.AddedBy == g.CreatorID {
		approverPub = rec.PublicKey
	} else {
		approver, ok := g.Members[rec.AddedBy]
		if !ok || approver == nil {
			return false, fmt.Errorf("unknown approver %s", rec.AddedBy)
		}
		approverPub = approver.PublicKey
	}
	if !VerifyMemberSignature(g.ID, rec, approverPub) {
		return false, errors.New("invalid member endorsement signature")
	}

	existing, ok := g.Members[rec.DeviceID]
	if !ok {
		g.Members[rec.DeviceID] = rec.Clone()
		return true, nil
	}
	changed := false
	if rec.Removed && !existing.Removed {
		existing.Removed = true
		existing.RemovedAt = rec.RemovedAt
		existing.RemoveSig = append([]byte(nil), rec.RemoveSig...)
		changed = true
	}
	if rec.Name != "" && rec.Name != existing.Name {
		existing.Name = rec.Name
		changed = true
	}
	if len(rec.LastAddrs) > 0 {
		merged := mergeUniqueStrings(existing.LastAddrs, rec.LastAddrs, 8)
		if len(merged) != len(existing.LastAddrs) {
			existing.LastAddrs = merged
			changed = true
		}
	}
	return changed, nil
}

// NewGroupRecord creates a new group rooted at creator.
func NewGroupRecord(creator *crypto.Identity, creatorName, groupName string, mode GroupMode, initialAddrs []string) (*GroupRecord, error) {
	if creator == nil {
		return nil, errors.New("nil creator identity")
	}
	if mode != ModePersistent && mode != ModeEphemeral {
		mode = ModePersistent
	}
	groupName = strings.TrimSpace(groupName)
	if groupName == "" {
		groupName = "SynAck 群组"
	}
	idBytes, err := crypto.RandomBytes(16)
	if err != nil {
		return nil, err
	}
	secret, err := crypto.RandomBytes(32)
	if err != nil {
		return nil, err
	}
	groupID := hex.EncodeToString(idBytes)
	now := time.Now().Unix()
	rec, err := SignMemberRecord(groupID, creator, creator.PublicKey(), creatorName, now)
	if err != nil {
		return nil, err
	}
	rec.LastAddrs = mergeUniqueStrings(nil, initialAddrs, 8)
	return &GroupRecord{
		ID:        groupID,
		Name:      groupName,
		Mode:      mode,
		Secret:    secret,
		CreatorID: creator.DeviceID(),
		CreatedAt: now,
		Members: map[string]*MemberRecord{
			rec.DeviceID: rec,
		},
	}, nil
}

// InviteCode is a signed, time-bounded invitation string that lets a newcomer
// locate an online group member and submit a join request.
// Security: InviteCode NEVER contains GroupRecord.Secret; the secret is only
// delivered after an online member completes 12-digit verification and clicks Accept.
type InviteCode struct {
	GroupID       string    `json:"gid"`
	GroupName     string    `json:"gn"`
	Mode          GroupMode `json:"m"`
	InviterID     string    `json:"iid"`
	InviterName   string    `json:"in"`
	InviterPubKey []byte    `json:"ipk"`
	Endpoints     []string  `json:"ep"`
	Nonce         []byte    `json:"n"`
	ExpiresAt     int64     `json:"exp"`
	Signature     []byte    `json:"sig"`
}

// BuildInviteCode creates and signs an invite code for the group.
func BuildInviteCode(g *GroupRecord, inviter *crypto.Identity, inviterName string, endpoints []string, ttl time.Duration) (string, *InviteCode, error) {
	if g == nil || inviter == nil {
		return "", nil, errors.New("invalid group or inviter")
	}
	if ttl <= 0 {
		ttl = inviteDefaultTTL
	}
	nonce, err := crypto.RandomBytes(12)
	if err != nil {
		return "", nil, err
	}
	inv := &InviteCode{
		GroupID:       g.ID,
		GroupName:     g.Name,
		Mode:          g.Mode,
		InviterID:     inviter.DeviceID(),
		InviterName:   strings.TrimSpace(inviterName),
		InviterPubKey: inviter.PublicKey(),
		Endpoints:     mergeUniqueStrings(nil, endpoints, 8),
		Nonce:         nonce,
		ExpiresAt:     time.Now().Add(ttl).Unix(),
	}
	inv.Signature = inviter.Sign(inviteSignPayload(inv))
	encoded, err := inv.Encode()
	if err != nil {
		return "", nil, err
	}
	return encoded, inv, nil
}

// Encode serializes InviteCode into a copy-friendly prefixed Base32 string with a 4-byte BLAKE3 checksum.
func (c *InviteCode) Encode() (string, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sum := blake3.Sum256(raw)
	buf := make([]byte, len(raw)+4)
	copy(buf, raw)
	copy(buf[len(raw):], sum[:4])
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf)
	return inviteCodePrefix + enc, nil
}

// ParseInviteCode decodes, checksum-checks, signature-verifies, and expiry-checks an invite code.
func ParseInviteCode(text string, now time.Time) (*InviteCode, error) {
	s := strings.TrimSpace(text)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ToUpper(s)
	if !strings.HasPrefix(s, inviteCodePrefix) {
		return nil, errors.New("不是有效的握手群组邀请码（缺少 SYNG1- 前缀）")
	}
	payloadStr := strings.TrimPrefix(s, inviteCodePrefix)
	buf, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(payloadStr)
	if err != nil || len(buf) < 8 {
		return nil, errors.New("群组邀请码格式损坏，请重新复制")
	}
	raw := buf[:len(buf)-4]
	gotSum := buf[len(buf)-4:]
	wantSum := blake3.Sum256(raw)
	if string(gotSum) != string(wantSum[:4]) {
		return nil, errors.New("群组邀请码校验失败，请检查是否漏字")
	}
	var inv InviteCode
	if err := json.Unmarshal(raw, &inv); err != nil {
		return nil, errors.New("群组邀请码内容无法解析")
	}
	if len(inv.InviterPubKey) != ed25519.PublicKeySize || crypto.DeviceIDFromPublicKey(inv.InviterPubKey) != inv.InviterID {
		return nil, errors.New("群组邀请码身份字段无效")
	}
	if !crypto.Verify(inv.InviterPubKey, inviteSignPayload(&inv), inv.Signature) {
		return nil, errors.New("群组邀请码签名校验失败")
	}
	if !now.IsZero() && inv.ExpiresAt > 0 && now.Unix() > inv.ExpiresAt {
		return nil, errors.New("群组邀请码已过期，请让群内成员重新生成")
	}
	return &inv, nil
}

func inviteSignPayload(inv *InviteCode) []byte {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte(inviteSignDomain))
	_, _ = h.Write([]byte(inv.GroupID))
	_, _ = h.Write([]byte(inv.GroupName))
	_, _ = h.Write([]byte(inv.Mode))
	_, _ = h.Write([]byte(inv.InviterID))
	_, _ = h.Write(inv.InviterPubKey)
	_, _ = h.Write(inv.Nonce)
	for _, ep := range inv.Endpoints {
		_, _ = h.Write([]byte(ep))
		_, _ = h.Write([]byte{0})
	}
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(inv.ExpiresAt))
	_, _ = h.Write(ts[:])
	return h.Sum(nil)
}

// PendingJoinNotice is a non-blocking weak notification shown to all online
// group members when a newcomer requests to join. Any single member can open
// and approve it; once resolved, it disappears across all members automatically.
type PendingJoinNotice struct {
	RequestID            string `json:"request_id"`
	GroupID              string `json:"group_id"`
	ApplicantID          string `json:"applicant_id"`
	ApplicantName        string `json:"applicant_name"`
	ApplicantFingerprint string `json:"applicant_fingerprint"`
	HostPeerID           string `json:"host_peer_id"`
	VerificationCode     string `json:"verification_code,omitempty"`
	ClaimedBy            string `json:"claimed_by,omitempty"`
	CreatedAt            int64  `json:"created_at"`
	ExpiresAt            int64  `json:"expires_at"`
}

// PeerStatusSnapshot describes one group member's live status and route for the UI.
type PeerStatusSnapshot struct {
	DeviceID       string   `json:"device_id"`
	Name           string   `json:"name"`
	Fingerprint    string   `json:"fingerprint"`
	IsSelf         bool     `json:"is_self"`
	Online         bool     `json:"online"`
	IsHub          bool     `json:"is_hub"`
	IsDesktop      bool     `json:"is_desktop"`
	AllowRelay     bool     `json:"allow_relay"`
	DirectNeighbor bool     `json:"direct_neighbor"`
	HopCount       int      `json:"hop_count"` // 0 = self, 1 = direct, >=2 = relayed, -1 = offline/unreachable
	RoutePath      []string `json:"route_path,omitempty"`
	RouteLabel     string   `json:"route_label"`
	RTTMs          int64    `json:"rtt_ms"`
}

// TopologyEdge describes an active undirected link in the group overlay.
type TopologyEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	RTTMs int64  `json:"rtt_ms"`
	Kind  string `json:"kind"` // "direct_1v1" | "ring" | "hub"
}

// GroupSnapshot is a thread-safe read-only summary pushed to Service/Bridge/UI.
type GroupSnapshot struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	Mode          GroupMode            `json:"mode"`
	Active        bool                 `json:"active"`
	ListenAddr    string               `json:"listen_addr,omitempty"`
	TopologyMode  string               `json:"topology_mode"` // "standby" | "direct_1v1" | "ring" | "hub_and_ring"
	OnlineCount   int                  `json:"online_count"`
	TotalMembers  int                  `json:"total_members"`
	HubIDs        []string             `json:"hub_ids,omitempty"`
	Members       []PeerStatusSnapshot `json:"members"`
	Edges         []TopologyEdge       `json:"edges,omitempty"`
	PendingJoins  []PendingJoinNotice  `json:"pending_joins,omitempty"`
	DirectLinkCnt int                  `json:"direct_link_count"`
}

func mergeUniqueStrings(base, extra []string, maxLen int) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range base {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range extra {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	if maxLen > 0 && len(out) > maxLen {
		out = out[len(out)-maxLen:]
	}
	return out
}
