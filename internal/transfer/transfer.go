package transfer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/protocol"
	"synack/internal/store"
)

const (
	// DefaultIdleTimeout marks a transfer stalled/disconnected after 30s with no data (Section 5).
	DefaultIdleTimeout = 30 * time.Second
	maxChunkRetries    = 3
)

// Source is the ONLY data-reading interface the transfer engine depends on (Design Principle #2).
// Local files, memory buffers, and virtual test sources all satisfy this interface.
type Source interface {
	io.ReaderAt
	Size() int64
	Name() string
}

// FileSource adapts a local *os.File to Source.
type FileSource struct {
	file *os.File
	size int64
	name string
}

// OpenFileSource opens a local file as a Source.
func OpenFileSource(path string) (*FileSource, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, logx.NewError(logx.ErrDiskReadFailed, "无法打开文件", "请检查文件路径与读取权限", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &FileSource{file: f, size: info.Size(), name: filepath.Base(path)}, nil
}

func (s *FileSource) ReadAt(p []byte, off int64) (int, error) { return s.file.ReadAt(p, off) }
func (s *FileSource) Size() int64                             { return s.size }
func (s *FileSource) Name() string                            { return s.name }
func (s *FileSource) Close() error                            { return s.file.Close() }

// Progress reports live transfer metrics for UI/CLI subscription (Design Principle #3).
type Progress struct {
	TransferID string
	FileID     uint32
	FileName   string
	BytesDone  int64
	TotalBytes int64
	SpeedBPS   float64
	Percent    float64
	State      string // "offering", "transferring", "verifying", "completed", "failed", "cancelled"
}

// ProgressFunc receives live progress snapshots.
type ProgressFunc func(Progress)

// ManifestDecisionPayload is sent by the receiver after inspecting the manifest.
type ManifestDecisionPayload struct {
	Accepted bool   `json:"accepted"`
	Reason   string `json:"reason,omitempty"`
}

// AcceptManifestFunc asks the receiver whether to accept an incoming file manifest
// (Section 10: must show sender name, file name, and size before starting).
type AcceptManifestFunc func(ctx context.Context, m manifest.Manifest) (bool, error)

// SendOptions configures the sender side of a file transfer.
type SendOptions struct {
	ChunkSize   int32
	IdleTimeout time.Duration
	OnProgress  ProgressFunc
	Logger      *logx.Logger
}

// ReceiveOptions configures the receiver side of a file transfer.
type ReceiveOptions struct {
	SaveDir        string
	ConflictPolicy store.ConflictPolicy
	IdleTimeout    time.Duration
	AcceptManifest AcceptManifestFunc
	OnProgress     ProgressFunc
	Logger         *logx.Logger
	// SkipDiskPreflight is ONLY for unit tests using virtual/tiny temp dirs when needed.
	SkipDiskPreflight bool
}

// ReceiveResult summarizes a completed file reception.
type ReceiveResult struct {
	TransferID string
	SavedPath  string
	FileName   string
	Size       int64
	FileHash   string
	Duration   time.Duration
}

// Send runs the sender loop over an ALREADY-VERIFIED encrypted channel (conn).
// It serves random-access chunk requests (OPEN -> DATA) from src until DONE or CANCEL.
func Send(ctx context.Context, conn net.Conn, src Source, opts SendOptions) (manifest.Manifest, error) {
	if opts.Logger == nil {
		opts.Logger = logx.NewNop()
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = protocol.DefaultChunkSize
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}

	m, err := manifest.BuildManifestFromReaderAt(src.Name(), src.Size(), opts.ChunkSize, src)
	if err != nil {
		return manifest.Manifest{}, err
	}
	entry := m.Files[0]

	opts.Logger.Info("transfer", "sending manifest", map[string]any{
		"transfer_id": m.TransferID,
		"file_name":   entry.RelPath,
		"size":        entry.Size,
		"chunks":      entry.ChunkCount(),
	})

	emitProgress(opts.OnProgress, Progress{
		TransferID: m.TransferID,
		FileID:     entry.FileID,
		FileName:   entry.RelPath,
		TotalBytes: entry.Size,
		State:      "offering",
	})

	_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
	if err := protocol.WriteJSON(conn, protocol.MsgManifest, m); err != nil {
		return m, wrapTransferIOErr(err)
	}

	// Wait for receiver decision (may involve human confirmation, so clear short deadline and watch ctx).
	_ = conn.SetDeadline(time.Time{})
	stopWatch := watchContextClose(ctx, conn)
	var decision ManifestDecisionPayload
	if err := protocol.ReadJSON(conn, protocol.MsgManifestDecision, &decision); err != nil {
		stopWatch()
		return m, wrapTransferIOErr(err)
	}
	if !decision.Accepted {
		stopWatch()
		reason := decision.Reason
		if reason == "" {
			reason = "对方拒绝接收文件"
		}
		return m, logx.NewError(logx.ErrTransferCancelled, reason, "本次传输已取消", nil)
	}

	start := time.Now()
	var bytesSent int64
	buf := make([]byte, opts.ChunkSize)

	for {
		if ctx.Err() != nil {
			_ = protocol.WriteJSON(conn, protocol.MsgCancel, protocol.CancelPayload{
				TransferID: m.TransferID,
				Reason:     "sender_cancelled",
			})
			stopWatch()
			return m, logx.NewError(logx.ErrTransferCancelled, "发送方已取消传输", "", ctx.Err())
		}

		_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
		frame, err := protocol.ReadFrame(conn)
		if err != nil {
			stopWatch()
			return m, wrapTransferIOErr(err)
		}

		switch frame.Type {
		case protocol.MsgOpen:
			var req protocol.OpenPayload
			if err := json.Unmarshal(frame.Payload, &req); err != nil {
				stopWatch()
				return m, logx.NewError(logx.ErrFrameInvalid, "解析分块请求失败", "", err)
			}
			if req.FileID != entry.FileID || req.Offset < 0 || req.Length <= 0 || req.Offset+int64(req.Length) > entry.Size {
				_ = protocol.WriteJSON(conn, protocol.MsgError, protocol.ErrorPayload{
					Code:    logx.ErrFrameInvalid,
					Message: "请求的字节区间超出文件范围",
				})
				continue
			}
			if int(req.Length) > len(buf) {
				buf = make([]byte, req.Length)
			}
			chunk := buf[:req.Length]
			n, err := src.ReadAt(chunk, req.Offset)
			if err != nil && err != io.EOF {
				_ = protocol.WriteJSON(conn, protocol.MsgError, protocol.ErrorPayload{
					Code:    logx.ErrDiskReadFailed,
					Message: "发送端读取文件分块失败",
				})
				stopWatch()
				return m, logx.NewError(logx.ErrDiskReadFailed, "发送端读取文件分块失败", "请检查源文件是否仍可读", err)
			}
			if n != int(req.Length) {
				stopWatch()
				return m, logx.NewError(logx.ErrDiskReadFailed, "源文件读取长度不足", "源文件可能已发生变化", io.ErrUnexpectedEOF)
			}

			payload := protocol.EncodeDataPayload(req.FileID, req.Offset, chunk)
			if err := protocol.WriteFrame(conn, protocol.MsgData, protocol.FlagBinary, payload); err != nil {
				stopWatch()
				return m, wrapTransferIOErr(err)
			}
			bytesSent += int64(n)
			if bytesSent > entry.Size {
				bytesSent = entry.Size
			}
			emitProgress(opts.OnProgress, calcProgress(m.TransferID, entry, bytesSent, start, "transferring"))

		case protocol.MsgDone:
			var done protocol.DonePayload
			_ = json.Unmarshal(frame.Payload, &done)
			stopWatch()
			_ = conn.SetDeadline(time.Time{})
			if !done.Success {
				return m, logx.NewError(logx.ErrTransferFailed, fmt.Sprintf("接收端报告失败: %s", done.Message), "请查看接收端日志并重试", nil)
			}
			emitProgress(opts.OnProgress, calcProgress(m.TransferID, entry, entry.Size, start, "completed"))
			opts.Logger.Info("transfer", "send completed", map[string]any{
				"transfer_id": m.TransferID,
				"file_name":   entry.RelPath,
				"size":        entry.Size,
				"duration_ms": time.Since(start).Milliseconds(),
			})
			return m, nil

		case protocol.MsgCancel:
			var c protocol.CancelPayload
			_ = json.Unmarshal(frame.Payload, &c)
			stopWatch()
			return m, logx.NewError(logx.ErrTransferCancelled, "对方取消了传输", c.Reason, nil)

		default:
			stopWatch()
			return m, logx.NewError(logx.ErrFrameInvalid, fmt.Sprintf("发送端收到未知消息 0x%02x", frame.Type), "", nil)
		}
	}
}

// Receive runs the receiver pull loop over an ALREADY-VERIFIED encrypted channel (conn).
// It validates the manifest, performs disk preflight, pulls each chunk via OPEN -> DATA,
// verifies per-chunk BLAKE3 immediately (retrying corrupted chunks), verifies whole-file
// BLAKE3, and atomically renames the ".part" file into SaveDir.
func Receive(ctx context.Context, conn net.Conn, opts ReceiveOptions) (*ReceiveResult, error) {
	if opts.Logger == nil {
		opts.Logger = logx.NewNop()
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	if opts.ConflictPolicy == "" {
		opts.ConflictPolicy = store.ConflictRename
	}
	if opts.SaveDir == "" {
		return nil, logx.NewError(logx.ErrInvalidArgument, "未指定保存目录", "请在设置中选择文件保存目录", nil)
	}

	stopWatch := watchContextClose(ctx, conn)
	defer stopWatch()

	_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
	var m manifest.Manifest
	if err := protocol.ReadJSON(conn, protocol.MsgManifest, &m); err != nil {
		return nil, wrapTransferIOErr(err)
	}
	_ = conn.SetDeadline(time.Time{})

	if err := manifest.ValidateManifest(m); err != nil {
		_ = protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: err.Error()})
		return nil, err
	}
	if !opts.SkipDiskPreflight {
		if err := manifest.PreflightDiskCheck(opts.SaveDir, m); err != nil {
			_ = protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: err.Error()})
			return nil, err
		}
	}

	// Mandatory receiver acceptance before pulling any bytes (Hard Constraint #4 / Section 10).
	if opts.AcceptManifest == nil {
		_ = protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "未配置接收确认回调"})
		return nil, logx.NewError(logx.ErrTransferCancelled, "未配置接收确认回调，已拒绝接收", "请通过界面或交互终端确认接收", nil)
	}
	accepted, err := opts.AcceptManifest(ctx, m)
	if err != nil || !accepted {
		_ = protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "接收方拒绝接收该文件"})
		return nil, logx.NewError(logx.ErrTransferCancelled, "你已拒绝接收该文件", "未写入任何文件数据", err)
	}

	entry := m.Files[0]
	if err := os.MkdirAll(opts.SaveDir, 0o755); err != nil {
		_ = protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "无法创建保存目录"})
		return nil, logx.NewError(logx.ErrDiskWriteFailed, "无法创建保存目录", "请检查目录权限", err)
	}

	// Create temporary .part file inside SaveDir for atomic completion.
	partPath := filepath.Join(opts.SaveDir, fmt.Sprintf(".synack-%s.part", m.TransferID))
	partFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		_ = protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "无法创建临时文件"})
		return nil, logx.NewError(logx.ErrDiskWriteFailed, "无法创建临时接收文件", "请检查保存目录写入权限", err)
	}
	cleanupPart := true
	defer func() {
		_ = partFile.Close()
		if cleanupPart {
			_ = os.Remove(partPath)
		}
	}()

	if err := protocol.WriteJSON(conn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: true}); err != nil {
		return nil, wrapTransferIOErr(err)
	}

	start := time.Now()
	wholeHasher := blake3.New(32, nil)
	var bytesDone int64
	numChunks := entry.ChunkCount()

	opts.Logger.Info("transfer", "receiving file", map[string]any{
		"transfer_id": m.TransferID,
		"file_name":   entry.RelPath,
		"size":        entry.Size,
		"chunks":      numChunks,
	})

	for idx := 0; idx < numChunks; idx++ {
		if ctx.Err() != nil {
			_ = protocol.WriteJSON(conn, protocol.MsgCancel, protocol.CancelPayload{TransferID: m.TransferID, Reason: "receiver_cancelled"})
			return nil, logx.NewError(logx.ErrTransferCancelled, "已取消接收", "", ctx.Err())
		}

		offset := int64(idx) * int64(entry.ChunkSize)
		length := int64(entry.ChunkSize)
		if remain := entry.Size - offset; remain < length {
			length = remain
		}
		wantHash := entry.ChunkHashes[idx]

		var chunkData []byte
		var chunkErr error
		for attempt := 1; attempt <= maxChunkRetries; attempt++ {
			_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
			if err := protocol.WriteJSON(conn, protocol.MsgOpen, protocol.OpenPayload{
				FileID: entry.FileID,
				Offset: offset,
				Length: int32(length),
			}); err != nil {
				return nil, wrapTransferIOErr(err)
			}

			frame, err := protocol.ReadFrame(conn)
			if err != nil {
				return nil, wrapTransferIOErr(err)
			}
			if frame.Type == protocol.MsgCancel {
				return nil, logx.NewError(logx.ErrTransferCancelled, "发送方取消了传输", "", nil)
			}
			if frame.Type != protocol.MsgData {
				chunkErr = logx.NewError(logx.ErrFrameInvalid, fmt.Sprintf("分块 #%d 收到非数据帧 0x%02x", idx, frame.Type), "", nil)
				continue
			}

			fid, gotOff, data, err := protocol.DecodeDataPayload(frame.Payload)
			if err != nil || fid != entry.FileID || gotOff != offset || int64(len(data)) != length {
				chunkErr = logx.NewError(logx.ErrFrameInvalid, fmt.Sprintf("分块 #%d 元数据或长度不匹配", idx), "将重试拉取", err)
				continue
			}

			sum := blake3.Sum256(data)
			gotHash := hex.EncodeToString(sum[:])
			if gotHash != wantHash {
				opts.Logger.Warn("transfer", logx.ErrChunkHashMismatch, "chunk BLAKE3 mismatch, retrying", map[string]any{
					"transfer_id": m.TransferID,
					"chunk_index": idx,
					"attempt":     attempt,
				})
				chunkErr = logx.NewError(logx.ErrChunkHashMismatch, fmt.Sprintf("分块 #%d BLAKE3 校验失败", idx), "网络可能发生数据损坏", nil)
				time.Sleep(time.Duration(attempt*100) * time.Millisecond)
				continue
			}

			chunkData = data
			chunkErr = nil
			break
		}

		if chunkErr != nil {
			_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{
				FileID:  entry.FileID,
				Success: false,
				Code:    logx.ErrChunkHashMismatch,
				Message: chunkErr.Error(),
			})
			return nil, chunkErr
		}

		if _, err := partFile.WriteAt(chunkData, offset); err != nil {
			_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{
				FileID:  entry.FileID,
				Success: false,
				Code:    logx.ErrDiskWriteFailed,
				Message: "接收端写盘失败",
			})
			return nil, logx.NewError(logx.ErrDiskWriteFailed, "写入临时文件失败", "请检查磁盘空间与权限", err)
		}
		_, _ = wholeHasher.Write(chunkData)
		bytesDone += int64(len(chunkData))
		emitProgress(opts.OnProgress, calcProgress(m.TransferID, entry, bytesDone, start, "transferring"))
	}

	// Whole-file BLAKE3 verification (Section 4 & 6).
	emitProgress(opts.OnProgress, calcProgress(m.TransferID, entry, entry.Size, start, "verifying"))
	gotFileHash := hex.EncodeToString(wholeHasher.Sum(nil))
	if gotFileHash != entry.FileHash {
		err := logx.NewError(logx.ErrFileHashMismatch, "整文件 BLAKE3 校验不一致", "文件数据不完整，已自动丢弃临时文件，请重试", nil)
		_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{
			FileID:  entry.FileID,
			Success: false,
			Code:    logx.ErrFileHashMismatch,
			Message: err.Message,
		})
		return nil, err
	}

	if err := partFile.Sync(); err != nil {
		return nil, logx.NewError(logx.ErrDiskWriteFailed, "同步磁盘数据失败", "请检查磁盘状态", err)
	}
	if err := partFile.Close(); err != nil {
		return nil, logx.NewError(logx.ErrDiskWriteFailed, "关闭临时文件失败", "", err)
	}

	finalPath, err := manifest.ResolveTargetPath(opts.SaveDir, entry.RelPath, opts.ConflictPolicy)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return nil, err
	}
	if opts.ConflictPolicy == store.ConflictOverwrite {
		_ = os.Remove(finalPath)
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return nil, logx.NewError(logx.ErrDiskWriteFailed, "重命名最终文件失败", "请检查目标文件是否被其他程序占用", err)
	}
	cleanupPart = false

	_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
	_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{
		FileID:  entry.FileID,
		Success: true,
	})
	_ = conn.SetDeadline(time.Time{})

	dur := time.Since(start)
	emitProgress(opts.OnProgress, calcProgress(m.TransferID, entry, entry.Size, start, "completed"))
	opts.Logger.Info("transfer", "receive completed", map[string]any{
		"transfer_id": m.TransferID,
		"file_name":   entry.RelPath,
		"size":        entry.Size,
		"duration_ms": dur.Milliseconds(),
	})

	return &ReceiveResult{
		TransferID: m.TransferID,
		SavedPath:  finalPath,
		FileName:   entry.RelPath,
		Size:       entry.Size,
		FileHash:   gotFileHash,
		Duration:   dur,
	}, nil
}

func calcProgress(tid string, entry manifest.FileEntry, done int64, start time.Time, state string) Progress {
	elapsed := time.Since(start).Seconds()
	var speed float64
	if elapsed > 0.001 {
		speed = float64(done) / elapsed
	}
	var pct float64
	if entry.Size == 0 {
		if state == "completed" {
			pct = 100
		}
	} else {
		pct = float64(done) * 100.0 / float64(entry.Size)
		if pct > 100 {
			pct = 100
		}
	}
	return Progress{
		TransferID: tid,
		FileID:     entry.FileID,
		FileName:   entry.RelPath,
		BytesDone:  done,
		TotalBytes: entry.Size,
		SpeedBPS:   speed,
		Percent:    pct,
		State:      state,
	}
}

func emitProgress(fn ProgressFunc, p Progress) {
	if fn != nil {
		fn(p)
	}
}

func watchContextClose(ctx context.Context, conn net.Conn) func() {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()
	return func() { close(done) }
}

func wrapTransferIOErr(err error) error {
	if nerr, ok := err.(net.Error); ok && nerr.Timeout() {
		return logx.NewError(logx.ErrTransferTimeout, "传输超时（30 秒无数据响应）", "请检查网络连接并重试", err)
	}
	return logx.NewError(logx.ErrTransferFailed, "传输连接中断", "请检查双方网络状态", err)
}
