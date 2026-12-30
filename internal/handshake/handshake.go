package handshake

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/logx"
	"synack/internal/protocol"
	"synack/internal/store"
	"synack/internal/version"
)

const (
	// DefaultConnectTimeout is 10 seconds per Section 5.
	DefaultConnectTimeout = 10 * time.Second
	// DefaultHandshakeTimeout is 30 seconds per Section 5.
	DefaultHandshakeTimeout = 30 * time.Second
)

// Role indicates which side of the symmetric handshake this peer is playing.
type Role string

const (
	RoleConnector Role = "connector"
	RoleListener  Role = "listener"
)

// VerifyRequest contains everything displayed to the user in the verification modal (Section 10).
// Per Hard Constraint #4, there is NO "skip" or "remember forever" bypass option for remote sessions.
type VerifyRequest struct {
	Role             Role
	PeerDeviceID     string
	PeerName         string
	PeerFingerprint  string
	VerificationCode string // "XXX XXX XXX XXX"
	IsLAN            bool
	KeyChanged       bool // True if a previously known DeviceID presented a DIFFERENT public key!
	RemoteAddr       string
}

// VerifyFunc asks the user (UI or CLI) to compare the 12-digit verification code and
// explicitly accept or reject. It MUST NEVER auto-accept when verification is required.
type VerifyFunc func(ctx context.Context, req VerifyRequest) (accepted bool, err error)

// Options configures a handshake execution.
type Options struct {
	Identity     *crypto.Identity
	DeviceName   string
	Capabilities uint16
	IsLAN        bool
	TrustStore   *store.TrustStore
	RateLimiter  *RateLimiter // Used on listener side for stranger cooldown
	Verify       VerifyFunc   // Mandatory callback whenever manual verification is required
	Logger       *logx.Logger
	Timeout      time.Duration
}

// Result is returned ONLY after TLS 1.3, protocol version check, 12-digit user verification
// (or LAN TOFU trust), and mutual Ed25519 identity signature proof all succeed (Hard Constraint #5).
type Result struct {
	Channel          *crypto.Channel
	SessionSecret    []byte // Derived from TLS 1.3 EKM for authenticating parallel data connections (never logged)
	PeerDeviceID     string
	PeerName         string
	PeerPublicKey    ed25519.PublicKey
	PeerFingerprint  string
	PeerCapabilities uint16
	PeerVersion      string
	VerificationCode string
	UsedTOFU         bool // True if LAN trusted peer skipped manual 12-digit prompt
}

type helloPayload struct {
	ProtocolVersion string `json:"protocol_version"`
	AppVersion      string `json:"app_version"`
	DeviceID        string `json:"device_id"`
	DeviceName      string `json:"device_name"`
	PublicKeyB64    string `json:"public_key"`
	NonceHex        string `json:"nonce"`
	Capabilities    uint16 `json:"capabilities"`
	IsLAN           bool   `json:"is_lan"`
}

type verifyDecisionPayload struct {
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason,omitempty"`
}

type authProofPayload struct {
	SignatureB64 string `json:"signature"`
}

// AsConnector performs the 5-step SynAck handshake on the initiating side.
func AsConnector(ctx context.Context, rawConn net.Conn, opts Options) (*Result, error) {
	return runHandshake(ctx, rawConn, nil, nil, RoleConnector, opts)
}

// AsListener performs the 5-step SynAck handshake on the receiving side.
func AsListener(ctx context.Context, rawConn net.Conn, opts Options) (*Result, error) {
	return runHandshake(ctx, rawConn, nil, nil, RoleListener, opts)
}

// AsListenerWithEstablishedTLS continues the listener handshake when the caller
// already established TLS 1.3 and peeked the initial MsgHello frame (used to multiplex
// primary handshakes and authenticated MsgAttachData sub-connections on the same TCP port).
func AsListenerWithEstablishedTLS(ctx context.Context, ch *crypto.Channel, firstHelloFrame []byte, opts Options) (*Result, error) {
	return runHandshake(ctx, ch, ch, firstHelloFrame, RoleListener, opts)
}

func runHandshake(ctx context.Context, rawConn net.Conn, existingTLS *crypto.Channel, preReadHello []byte, role Role, opts Options) (*Result, error) {
	if opts.Identity == nil {
		return nil, logx.NewError(logx.ErrInvalidArgument, "缺少本机身份密钥", "请重启程序", nil)
	}
	if opts.Logger == nil {
		opts.Logger = logx.NewNop()
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultHandshakeTimeout
	}
	if opts.Capabilities == 0 {
		opts.Capabilities = protocol.CapSingleFile
	}

	remoteAddr := ""
	if rawConn.RemoteAddr() != nil {
		remoteAddr = rawConn.RemoteAddr().String()
	}

	// Stranger cooldown check on listener side (Section 6).
	if role == RoleListener && opts.RateLimiter != nil {
		if allowed, remain := opts.RateLimiter.Allow(remoteAddr); !allowed {
			err := logx.NewError(
				logx.ErrRateLimited,
				fmt.Sprintf("来自 %s 的请求过于频繁，冷却中（剩余 %s）", remoteAddr, remain.Round(time.Second)),
				"请稍后再试，或在确认对方身份后重试",
				nil,
			)
			opts.Logger.Warn("handshake", logx.ErrRateLimited, "rate limited incoming connection", map[string]any{
				"remote_addr": remoteAddr,
				"remaining_s": int(remain.Seconds()),
			})
			return nil, err
		}
	}

	opts.Logger.Info("handshake", "starting handshake", map[string]any{
		"role":        string(role),
		"remote_addr": remoteAddr,
		"is_lan":      opts.IsLAN,
	})

	// Step 2: Establish TLS 1.3 encrypted channel with ephemeral X25519 (forward secrecy).
	var (
		ch  *crypto.Channel
		err error
	)
	if existingTLS != nil {
		ch = existingTLS
	} else if role == RoleConnector {
		ch, err = crypto.WrapTLSClient(rawConn, opts.Timeout)
	} else {
		ch, err = crypto.WrapTLSServer(rawConn, opts.Timeout)
	}
	if err != nil {
		recordFailure(role, opts.RateLimiter, remoteAddr)
		appErr := logx.NewError(logx.ErrTLSHandshakeFailed, "TLS 1.3 加密握手失败", "请确认网络连接稳定且对方运行的是握手 SynAck", err)
		opts.Logger.Error("handshake", appErr, "", map[string]any{"role": string(role), "remote_addr": remoteAddr})
		return nil, appErr
	}

	ekm, err := ch.ExportBindingMaterial()
	if err != nil {
		_ = ch.Close()
		return nil, logx.NewError(logx.ErrTLSHandshakeFailed, "无法导出 TLS 会话绑定材料", "请升级软件版本", err)
	}

	// Step 3: Mutual Hello exchange.
	nonceBytes, err := crypto.RandomBytes(16)
	if err != nil {
		_ = ch.Close()
		return nil, err
	}
	localHello := helloPayload{
		ProtocolVersion: version.ProtocolVersion,
		AppVersion:      version.AppVersion,
		DeviceID:        opts.Identity.DeviceID(),
		DeviceName:      opts.DeviceName,
		PublicKeyB64:    opts.Identity.PublicKeyBase64(),
		NonceHex:        hex.EncodeToString(nonceBytes),
		Capabilities:    opts.Capabilities,
		IsLAN:           opts.IsLAN,
	}

	_ = ch.SetDeadline(time.Now().Add(opts.Timeout))
	var peerHello helloPayload
	if role == RoleConnector {
		if err := protocol.WriteJSON(ch, protocol.MsgHello, localHello); err != nil {
			_ = ch.Close()
			return nil, wrapHandshakeIOErr(err)
		}
		if err := protocol.ReadJSON(ch, protocol.MsgHello, &peerHello); err != nil {
			_ = ch.Close()
			return nil, err
		}
	} else {
		if len(preReadHello) > 0 {
			if err := json.Unmarshal(preReadHello, &peerHello); err != nil {
				_ = ch.Close()
				recordFailure(role, opts.RateLimiter, remoteAddr)
				return nil, logx.NewError(logx.ErrFrameInvalid, "解析握手 Hello 失败", "请确认双方版本一致", err)
			}
		} else if err := protocol.ReadJSON(ch, protocol.MsgHello, &peerHello); err != nil {
			_ = ch.Close()
			recordFailure(role, opts.RateLimiter, remoteAddr)
			return nil, err
		}
		if err := protocol.WriteJSON(ch, protocol.MsgHello, localHello); err != nil {
			_ = ch.Close()
			return nil, wrapHandshakeIOErr(err)
		}
	}

	// Validate protocol version compatibility (Section 13).
	if compatErr := version.CheckProtocolCompatible(peerHello.ProtocolVersion); compatErr != nil {
		sendErrorFrame(ch, logx.ErrProtocolIncompatible, compatErr.Error())
		_ = ch.Close()
		appErr := logx.NewError(logx.ErrProtocolIncompatible, compatErr.Error(), "请将两端软件更新到相同主版本", compatErr)
		opts.Logger.Error("handshake", appErr, "", map[string]any{
			"local_proto":  version.ProtocolVersion,
			"remote_proto": peerHello.ProtocolVersion,
		})
		return nil, appErr
	}

	peerPubRaw, err := base64.StdEncoding.DecodeString(peerHello.PublicKeyB64)
	if err != nil || len(peerPubRaw) != ed25519.PublicKeySize {
		sendErrorFrame(ch, logx.ErrHandshakeProtocol, "对方设备公钥格式无效")
		_ = ch.Close()
		recordFailure(role, opts.RateLimiter, remoteAddr)
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "对方设备公钥格式无效", "已中止连接", err)
	}
	peerPub := ed25519.PublicKey(peerPubRaw)

	// Verify that claimed DeviceID matches BLAKE3(peerPub).
	expectedPeerID := crypto.DeviceIDFromPublicKey(peerPub)
	if peerHello.DeviceID != expectedPeerID {
		sendErrorFrame(ch, logx.ErrHandshakeProtocol, "对方设备 ID 与公钥不匹配")
		_ = ch.Close()
		recordFailure(role, opts.RateLimiter, remoteAddr)
		return nil, logx.NewError(logx.ErrHandshakeProtocol, "对方设备 ID 与公钥不匹配", "可能存在伪造或异常客户端，已断开", nil)
	}
	peerFP := crypto.FingerprintFromPublicKey(peerPub)

	// Build canonical transcript hash (connector hello first, then listener hello).
	var connHello, listHello helloPayload
	if role == RoleConnector {
		connHello, listHello = localHello, peerHello
	} else {
		connHello, listHello = peerHello, localHello
	}
	transcriptHash, err := computeTranscriptHash(connHello, listHello)
	if err != nil {
		_ = ch.Close()
		return nil, err
	}

	// Step 4: Derive identical 12-digit verification code on both sides.
	verifyCode := crypto.DeriveVerificationCode(ekm, transcriptHash)

	// Determine trust state:
	// - Remote (isLAN == false || !peerHello.IsLAN): ALWAYS require manual 12-digit verification (Section 6).
	// - LAN: skip manual 12-digit confirmation ONLY if peer is already in TrustStore with matching public key.
	// - Key changed: ALWAYS require manual verification and warn user!
	effectiveLAN := opts.IsLAN && peerHello.IsLAN
	var trustRes store.TrustCheckResult
	if opts.TrustStore != nil {
		trustRes, _ = opts.TrustStore.Check(peerHello.DeviceID, peerPub)
	}
	if trustRes == store.TrustKeyChanged {
		opts.Logger.Warn("handshake", logx.ErrKeyChanged, "peer public key changed; reverting to unverified", map[string]any{
			"peer_device_id": peerHello.DeviceID,
			"peer_pubkey_fp": peerFP,
		})
	}

	needManualVerify := !effectiveLAN || trustRes != store.TrustVerified
	usedTOFU := !needManualVerify

	opts.Logger.Info("handshake", "verification policy evaluated", map[string]any{
		"role":               string(role),
		"peer_device_id":     peerHello.DeviceID,
		"peer_pubkey_fp":     peerFP,
		"effective_lan":      effectiveLAN,
		"need_manual_verify": needManualVerify,
		"key_changed":        trustRes == store.TrustKeyChanged,
	})

	// Clear network deadline while awaiting human confirmation (bounded by ctx).
	_ = ch.SetDeadline(time.Time{})

	localAccepted := true
	if needManualVerify {
		if opts.Verify == nil {
			// Hard Constraint #4: NEVER silently auto-accept when verification is required!
			_ = ch.Close()
			return nil, logx.NewError(
				logx.ErrVerificationRejected,
				"未配置人工验证回调，已拒绝连接",
				"握手验证不允许跳过，请通过界面或交互终端确认 12 位验证码",
				nil,
			)
		}
		var verifyErr error
		localAccepted, verifyErr = opts.Verify(ctx, VerifyRequest{
			Role:             role,
			PeerDeviceID:     peerHello.DeviceID,
			PeerName:         peerHello.DeviceName,
			PeerFingerprint:  peerFP,
			VerificationCode: verifyCode,
			IsLAN:            effectiveLAN,
			KeyChanged:       trustRes == store.TrustKeyChanged,
			RemoteAddr:       remoteAddr,
		})
		if verifyErr != nil {
			_ = protocol.WriteJSON(ch, protocol.MsgVerifyDecision, verifyDecisionPayload{Accepted: false, Reason: "cancelled"})
			_ = ch.Close()
			return nil, logx.NewError(logx.ErrVerificationRejected, "验证码确认已取消", "如需传输请重新发起连接", verifyErr)
		}
	}

	// Exchange verification decisions concurrently-safely (connector sends first, listener responds,
	// or both respect deadline).
	_ = ch.SetDeadline(time.Now().Add(opts.Timeout))
	localDecision := verifyDecisionPayload{Accepted: localAccepted}
	if !localAccepted {
		localDecision.Reason = "user_rejected"
	}

	var peerDecision verifyDecisionPayload
	if role == RoleConnector {
		if err := protocol.WriteJSON(ch, protocol.MsgVerifyDecision, localDecision); err != nil {
			_ = ch.Close()
			return nil, wrapHandshakeIOErr(err)
		}
		if err := protocol.ReadJSON(ch, protocol.MsgVerifyDecision, &peerDecision); err != nil {
			_ = ch.Close()
			return nil, err
		}
	} else {
		// Note: wait for connector's decision too; send ours immediately after local decision.
		// To avoid deadlock when connector finishes after listener, send in parallel via goroutine.
		writeErrCh := make(chan error, 1)
		go func() {
			writeErrCh <- protocol.WriteJSON(ch, protocol.MsgVerifyDecision, localDecision)
		}()
		readErr := protocol.ReadJSON(ch, protocol.MsgVerifyDecision, &peerDecision)
		writeErr := <-writeErrCh
		if writeErr != nil {
			_ = ch.Close()
			return nil, wrapHandshakeIOErr(writeErr)
		}
		if readErr != nil {
			_ = ch.Close()
			return nil, readErr
		}
	}

	if !localAccepted {
		_ = ch.Close()
		recordFailure(role, opts.RateLimiter, remoteAddr)
		return nil, logx.NewError(logx.ErrVerificationRejected, "你已拒绝本次连接验证", "连接已断开，未传输任何数据", nil)
	}
	if !peerDecision.Accepted {
		_ = ch.Close()
		return nil, logx.NewError(logx.ErrVerificationRejected, "对方拒绝了本次连接验证", "请确认双方验证码一致并重新发起", nil)
	}

	// Step 5: Mutual Ed25519 signature over (roleTag || TLS EKM || transcriptHash).
	localSig := opts.Identity.Sign(buildAuthMessage(role, ekm, transcriptHash))
	localProof := authProofPayload{SignatureB64: base64.StdEncoding.EncodeToString(localSig)}
	var peerProof authProofPayload

	if role == RoleConnector {
		if err := protocol.WriteJSON(ch, protocol.MsgAuthProof, localProof); err != nil {
			_ = ch.Close()
			return nil, wrapHandshakeIOErr(err)
		}
		if err := protocol.ReadJSON(ch, protocol.MsgAuthProof, &peerProof); err != nil {
			_ = ch.Close()
			return nil, err
		}
	} else {
		if err := protocol.ReadJSON(ch, protocol.MsgAuthProof, &peerProof); err != nil {
			_ = ch.Close()
			recordFailure(role, opts.RateLimiter, remoteAddr)
			return nil, err
		}
		if err := protocol.WriteJSON(ch, protocol.MsgAuthProof, localProof); err != nil {
			_ = ch.Close()
			return nil, wrapHandshakeIOErr(err)
		}
	}

	peerSig, err := base64.StdEncoding.DecodeString(peerProof.SignatureB64)
	if err != nil {
		_ = ch.Close()
		recordFailure(role, opts.RateLimiter, remoteAddr)
		return nil, logx.NewError(logx.ErrSignatureInvalid, "对方身份签名格式无效", "已中止连接", err)
	}

	peerRole := RoleListener
	if role == RoleListener {
		peerRole = RoleConnector
	}
	if !crypto.Verify(peerPub, buildAuthMessage(peerRole, ekm, transcriptHash), peerSig) {
		_ = ch.Close()
		recordFailure(role, opts.RateLimiter, remoteAddr)
		appErr := logx.NewError(logx.ErrSignatureInvalid, "对方长期身份签名验证失败", "可能存在冒充或中间人攻击，已立即断开", nil)
		opts.Logger.Error("handshake", appErr, "", map[string]any{
			"peer_device_id": peerHello.DeviceID,
			"peer_pubkey_fp": peerFP,
		})
		return nil, appErr
	}

	// Clear handshake deadline for subsequent transfer phase.
	_ = ch.SetDeadline(time.Time{})

	// Record success in rate limiter and update TOFU trust store (only for LAN or updating LastSeen).
	if role == RoleListener && opts.RateLimiter != nil {
		opts.RateLimiter.RecordSuccess(remoteAddr)
	}
	if opts.TrustStore != nil {
		if effectiveLAN {
			_ = opts.TrustStore.Trust(peerHello.DeviceID, peerHello.DeviceName, peerPub)
		} else if trustRes == store.TrustVerified {
			_ = opts.TrustStore.TouchLastSeen(peerHello.DeviceID)
		}
	}

	opts.Logger.Info("handshake", "handshake verified and completed", map[string]any{
		"role":           string(role),
		"peer_device_id": peerHello.DeviceID,
		"peer_pubkey_fp": peerFP,
		"used_tofu":      usedTOFU,
	})

	sessionSecretHash := blake3.Sum256(append([]byte("synack-session-data-v1|"), ekm...))
	sessionSecret := make([]byte, len(sessionSecretHash))
	copy(sessionSecret, sessionSecretHash[:])

	return &Result{
		Channel:          ch,
		SessionSecret:    sessionSecret,
		PeerDeviceID:     peerHello.DeviceID,
		PeerName:         peerHello.DeviceName,
		PeerPublicKey:    peerPub,
		PeerFingerprint:  peerFP,
		PeerCapabilities: peerHello.Capabilities,
		PeerVersion:      peerHello.ProtocolVersion,
		VerificationCode: verifyCode,
		UsedTOFU:         usedTOFU,
	}, nil
}

func computeTranscriptHash(connHello, listHello helloPayload) ([32]byte, error) {
	b1, err := json.Marshal(connHello)
	if err != nil {
		return [32]byte{}, err
	}
	b2, err := json.Marshal(listHello)
	if err != nil {
		return [32]byte{}, err
	}
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte("synack-transcript-v1"))
	_, _ = h.Write(b1)
	_, _ = h.Write(b2)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out, nil
}

func buildAuthMessage(role Role, ekm []byte, transcriptHash [32]byte) []byte {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte("synack-auth-v1:"))
	_, _ = h.Write([]byte(role))
	_, _ = h.Write(ekm)
	_, _ = h.Write(transcriptHash[:])
	return h.Sum(nil)
}

func sendErrorFrame(ch *crypto.Channel, code, msg string) {
	_ = protocol.WriteJSON(ch, protocol.MsgError, protocol.ErrorPayload{Code: code, Message: msg})
}

func wrapHandshakeIOErr(err error) error {
	if nerr, ok := err.(net.Error); ok && nerr.Timeout() {
		return logx.NewError(logx.ErrHandshakeTimeout, "握手超时（30 秒内未完成）", "请检查网络连接并重试", err)
	}
	return logx.NewError(logx.ErrHandshakeProtocol, "握手通信中断", "请确认对方仍在等待连接并重试", err)
}

func recordFailure(role Role, rl *RateLimiter, remoteAddr string) {
	if role == RoleListener && rl != nil {
		rl.RecordFailure(remoteAddr)
	}
}
