package protocol

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"

	"lukechampine.com/blake3"

	"synack/internal/logx"
)

const (
	// HeaderSize is 1B Type + 1B Flags + 4B Length = 6 bytes (Section 7.4).
	HeaderSize = 6
	// DefaultChunkSize is 4MB per Section 7.4 and Section 8.
	DefaultChunkSize = 4 * 1024 * 1024
	// MaxFrameSize guards against malicious length prefixes causing OOM.
	MaxFrameSize = 16 * 1024 * 1024
)

// Message types.
const (
	MsgHello            uint8 = 0x01
	MsgVerifyDecision   uint8 = 0x02
	MsgAuthProof        uint8 = 0x03
	MsgAttachData       uint8 = 0x04
	MsgAttachAck        uint8 = 0x05
	MsgManifest         uint8 = 0x10
	MsgManifestDecision uint8 = 0x11
	MsgOpen             uint8 = 0x12
	MsgData             uint8 = 0x13
	MsgDone             uint8 = 0x14
	MsgCancel           uint8 = 0x15
	MsgError            uint8 = 0x1F

	// Persistent bidirectional session control messages (v0.3.0+).
	MsgSessionStartTransfer uint8 = 0x20
	MsgSessionTransferReady uint8 = 0x21
	MsgSessionPing          uint8 = 0x22
	MsgSessionPong          uint8 = 0x23
	MsgSessionBye           uint8 = 0x24
)

// Frame flags.
const (
	FlagJSON   uint8 = 0x01
	FlagBinary uint8 = 0x02
)

// Capability bits advertised during handshake (Section 7.2 / 7.3).
const (
	CapSingleFile           uint16 = 1 << 0
	CapResume               uint16 = 1 << 1
	CapDirectory            uint16 = 1 << 2
	CapFilenameE2E          uint16 = 1 << 3
	CapBidirectionalSession uint16 = 1 << 4
)

// Frame represents a single wire-level protocol message.
type Frame struct {
	Type    uint8
	Flags   uint8
	Payload []byte
}

// WriteFrame writes a length-prefixed frame to w.
func WriteFrame(w io.Writer, msgType, flags uint8, payload []byte) error {
	if len(payload) > MaxFrameSize {
		return logx.NewError(logx.ErrFrameTooLarge, "协议消息超过最大长度限制", "请检查分块大小配置或升级版本", nil)
	}
	var hdr [HeaderSize]byte
	hdr[0] = msgType
	hdr[1] = flags
	binary.BigEndian.PutUint32(hdr[2:6], uint32(len(payload)))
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

// ReadFrame reads a single length-prefixed frame from r.
func ReadFrame(r io.Reader) (Frame, error) {
	var hdr [HeaderSize]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Frame{}, err
	}
	length := binary.BigEndian.Uint32(hdr[2:6])
	if length > MaxFrameSize {
		return Frame{}, logx.NewError(
			logx.ErrFrameTooLarge,
			fmt.Sprintf("收到非法超长消息 (%d 字节)", length),
			"对方协议可能不兼容或连接异常，已断开连接",
			nil,
		)
	}
	var payload []byte
	if length > 0 {
		payload = make([]byte, length)
		if _, err := io.ReadFull(r, payload); err != nil {
			return Frame{}, err
		}
	}
	return Frame{
		Type:    hdr[0],
		Flags:   hdr[1],
		Payload: payload,
	}, nil
}

// WriteJSON marshals v as JSON and writes it as a control frame.
func WriteJSON(w io.Writer, msgType uint8, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFrame(w, msgType, FlagJSON, data)
}

// ReadJSON reads the next frame and unmarshals it into dst, verifying expectedType.
func ReadJSON(r io.Reader, expectedType uint8, dst any) error {
	f, err := ReadFrame(r)
	if err != nil {
		return err
	}
	if f.Type == MsgError && expectedType != MsgError {
		var errMsg ErrorPayload
		_ = json.Unmarshal(f.Payload, &errMsg)
		return logx.NewError(
			errMsg.Code,
			fmt.Sprintf("对方返回错误: %s", errMsg.Message),
			"请查看双方日志确认具体原因",
			nil,
		)
	}
	if f.Type != expectedType {
		return logx.NewError(
			logx.ErrFrameInvalid,
			fmt.Sprintf("收到非预期消息类型 0x%02x（期望 0x%02x）", f.Type, expectedType),
			"请确认双方软件版本一致",
			nil,
		)
	}
	if err := json.Unmarshal(f.Payload, dst); err != nil {
		return logx.NewError(logx.ErrFrameInvalid, "解析协议消息失败", "请确认双方版本一致", err)
	}
	return nil
}

// ErrorPayload is carried by MsgError frames.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// OpenPayload requests a byte range of a file (Section 7.5).
type OpenPayload struct {
	FileID uint32 `json:"file_id"`
	Offset int64  `json:"offset"`
	Length int32  `json:"length"`
}

// DonePayload signals completion or failure of a file transfer.
type DonePayload struct {
	FileID  uint32 `json:"file_id"`
	Success bool   `json:"success"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// CancelPayload requests immediate cancellation of a transfer.
type CancelPayload struct {
	TransferID string `json:"transfer_id"`
	Reason     string `json:"reason,omitempty"`
}

// AttachDataPayload authenticates an extra parallel TLS 1.3 data connection to an
// already-verified primary transfer session without reusing extra ports or bypassing verification.
type AttachDataPayload struct {
	TransferID string `json:"transfer_id"`
	ConnIndex  int    `json:"conn_index"`
	AuthMACHex string `json:"auth_mac"`
}

// AttachAckPayload acknowledges whether an extra data connection was accepted.
type AttachAckPayload struct {
	Accepted bool   `json:"accepted"`
	Message  string `json:"message,omitempty"`
}

// SessionStartTransferPayload announces a file/directory transfer inside an
// already-verified persistent bidirectional session.
type SessionStartTransferPayload struct {
	SessionTransferID string `json:"session_transfer_id"`
	SenderRole        string `json:"sender_role"` // "connector" | "listener"
}

// SessionTransferReadyPayload acknowledges readiness to accept the transfer's
// authenticated data sub-connection(s).
type SessionTransferReadyPayload struct {
	SessionTransferID string `json:"session_transfer_id"`
	Accepted          bool   `json:"accepted"`
	Message           string `json:"message,omitempty"`
}

// SessionByePayload signals an explicit manual disconnect or graceful app shutdown.
type SessionByePayload struct {
	Reason string `json:"reason,omitempty"`
}

// ComputeAttachMAC binds a sub-connection to BOTH the primary verified session secret
// and the sub-connection's own TLS 1.3 EKM, preventing hijacking or MITM injection.
func ComputeAttachMAC(sessionSecret []byte, transferID string, connIndex int, subEKM []byte) string {
	h := blake3.New(32, nil)
	_, _ = h.Write([]byte("synack-attach-v1|"))
	_, _ = h.Write(sessionSecret)
	_, _ = h.Write([]byte("|"))
	_, _ = h.Write([]byte(transferID))
	_, _ = h.Write([]byte(fmt.Sprintf("|%d|", connIndex)))
	_, _ = h.Write(subEKM)
	return hex.EncodeToString(h.Sum(nil))
}

// EncodeDataPayload encodes a binary DATA chunk payload: [4B file_id][8B offset][raw bytes].
func EncodeDataPayload(fileID uint32, offset int64, data []byte) []byte {
	buf := make([]byte, 12+len(data))
	binary.BigEndian.PutUint32(buf[0:4], fileID)
	binary.BigEndian.PutUint64(buf[4:12], uint64(offset))
	copy(buf[12:], data)
	return buf
}

// DecodeDataPayload decodes a binary DATA chunk payload.
func DecodeDataPayload(payload []byte) (fileID uint32, offset int64, data []byte, err error) {
	if len(payload) < 12 {
		return 0, 0, nil, logx.NewError(logx.ErrFrameInvalid, "数据块消息头不完整", "将自动重试该分块", nil)
	}
	fileID = binary.BigEndian.Uint32(payload[0:4])
	offset = int64(binary.BigEndian.Uint64(payload[4:12]))
	data = payload[12:]
	return fileID, offset, data, nil
}
