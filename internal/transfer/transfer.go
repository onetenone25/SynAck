package transfer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"lukechampine.com/blake3"

	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/platform"
	"synack/internal/protocol"
	"synack/internal/store"
)

const (
	// DefaultIdleTimeout marks a transfer stalled/disconnected after 30s with no data (Section 5).
	DefaultIdleTimeout = 30 * time.Second
	maxChunkRetries    = 4
	defaultConcurrency = 4
	maxConcurrency     = 8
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
	TransferID  string
	FileID      uint32
	FileName    string
	FilesDone   int
	FilesTotal  int
	BytesDone   int64
	TotalBytes  int64
	SpeedBPS    float64
	Percent     float64
	ActiveConns int
	State       string // "offering", "transferring", "paused", "verifying", "completed", "failed", "cancelled"
}

// ProgressFunc receives live progress snapshots.
type ProgressFunc func(Progress)

// ManifestDecisionPayload is sent by the receiver after inspecting the manifest.
type ManifestDecisionPayload struct {
	Accepted    bool   `json:"accepted"`
	Concurrency int    `json:"concurrency,omitempty"` // Negotiated parallel data connections (1..8)
	Reason      string `json:"reason,omitempty"`
}

// AcceptManifestFunc asks the receiver whether to accept an incoming file/directory manifest
// (Section 10: must show sender name, file name/count, and size before starting).
type AcceptManifestFunc func(ctx context.Context, m manifest.Manifest) (bool, error)

// DialExtraConnFunc establishes an extra authenticated TLS 1.3 data connection bound to transferID.
type DialExtraConnFunc func(ctx context.Context, transferID string, connIndex int) (net.Conn, error)

// SendOptions configures the sender side of a file or directory transfer.
type SendOptions struct {
	ChunkSize       int32
	Concurrency     int // Desired max parallel connections (default 4, clamped 1..8)
	IdleTimeout     time.Duration
	Controller      *Controller
	RateLimitBPS    int64
	DialExtraConn   DialExtraConnFunc
	ExtraConns      <-chan net.Conn       // Optional inbound extra connections (used when Listener sends to Connector behind NAT/firewall)
	OnManifestBuilt func(transferID string) // Optional hook called right before sending MsgManifest (e.g. to register ExtraConns route)
	OnProgress      ProgressFunc
	Logger          *logx.Logger
}

// ReceiveOptions configures the receiver side of a file or directory transfer.
type ReceiveOptions struct {
	SaveDir            string
	SourceFingerprint  string // Verified peer public key fingerprint for resume binding
	ConflictPolicy     store.ConflictPolicy
	Concurrency        int // Desired parallel connections (default 4, clamped 1..8)
	IdleTimeout        time.Duration
	Controller         *Controller
	RateLimitBPS       int64
	ExtraConns         <-chan net.Conn
	OnManifestAccepted func(transferID string, concurrency int)
	AcceptManifest     AcceptManifestFunc
	OnProgress         ProgressFunc
	Logger             *logx.Logger
	// SkipDiskPreflight is ONLY for unit tests using virtual/tiny temp dirs when needed.
	SkipDiskPreflight bool
}

// ReceivedFile describes one finalized file on disk.
type ReceivedFile struct {
	FileID    uint32
	RelPath   string
	SavedPath string
	Size      int64
	FileHash  string
	Resumed   bool
}

// ReceiveResult summarizes a completed single-file or multi-file/directory reception.
type ReceiveResult struct {
	TransferID      string
	SavedPath       string // First file path (convenience for single-file callers)
	FileName        string // First file rel path
	Size            int64  // Total bytes across all files
	FileHash        string // First file hash
	Files           []ReceivedFile
	ResumedBytes    int64
	PeakConcurrency int
	Duration        time.Duration
}

// Send runs a single-file transfer over an ALREADY-VERIFIED encrypted channel (conn).
func Send(ctx context.Context, conn net.Conn, src Source, opts SendOptions) (manifest.Manifest, error) {
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = protocol.DefaultChunkSize
	}
	m, err := manifest.BuildManifestFromReaderAt(src.Name(), src.Size(), opts.ChunkSize, src)
	if err != nil {
		return manifest.Manifest{}, err
	}
	sources := map[uint32]Source{
		m.Files[0].FileID: src,
	}
	return SendManifest(ctx, conn, m, sources, opts)
}

// SendPaths sends one or more local files and/or directories (preserving directory trees).
func SendPaths(ctx context.Context, conn net.Conn, paths []string, opts SendOptions) (manifest.Manifest, error) {
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = protocol.DefaultChunkSize
	}
	m, refs, err := manifest.BuildPathsManifest(paths, opts.ChunkSize)
	if err != nil {
		return manifest.Manifest{}, err
	}
	sources := make(map[uint32]Source, len(refs))
	closers := make([]*FileSource, 0, len(refs))
	defer func() {
		for _, fs := range closers {
			_ = fs.Close()
		}
	}()
	for _, rf := range refs {
		fs, err := OpenFileSource(rf.LocalPath)
		if err != nil {
			return manifest.Manifest{}, err
		}
		closers = append(closers, fs)
		sources[rf.FileID] = fs
	}
	return SendManifest(ctx, conn, m, sources, opts)
}

// SendManifest sends a pre-built multi-file/directory Manifest and serves random-access
// chunk requests across 1..N parallel verified connections.
func SendManifest(ctx context.Context, primaryConn net.Conn, m manifest.Manifest, sources map[uint32]Source, opts SendOptions) (manifest.Manifest, error) {
	if opts.Logger == nil {
		opts.Logger = logx.NewNop()
	}
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = DefaultIdleTimeout
	}
	wantConc := clampConcurrency(opts.Concurrency)
	if opts.DialExtraConn == nil && opts.ExtraConns == nil {
		wantConc = 1
	}

	if opts.OnManifestBuilt != nil {
		opts.OnManifestBuilt(m.TransferID)
	}

	totalSize := m.TotalSize()
	displayName := manifestDisplayName(m)

	opts.Logger.Info("transfer", "sending manifest", map[string]any{
		"transfer_id": m.TransferID,
		"file_count":  len(m.Files),
		"total_size":  totalSize,
		"file_name":   displayName,
	})

	emitProgress(opts.OnProgress, Progress{
		TransferID:  m.TransferID,
		FileName:    displayName,
		FilesTotal:  len(m.Files),
		TotalBytes:  totalSize,
		ActiveConns: 1,
		State:       "offering",
	})

	_ = primaryConn.SetDeadline(time.Now().Add(opts.IdleTimeout))
	if err := protocol.WriteJSON(primaryConn, protocol.MsgManifest, m); err != nil {
		return m, wrapTransferIOErr(err)
	}

	// Wait for receiver decision (may involve human confirmation).
	_ = primaryConn.SetDeadline(time.Time{})
	stopWatch := watchContextClose(ctx, primaryConn)
	var decision ManifestDecisionPayload
	if err := protocol.ReadJSON(primaryConn, protocol.MsgManifestDecision, &decision); err != nil {
		stopWatch()
		return m, wrapTransferIOErr(err)
	}
	stopWatch()
	if !decision.Accepted {
		reason := decision.Reason
		if reason == "" {
			reason = "对方拒绝接收文件"
		}
		return m, logx.NewError(logx.ErrTransferCancelled, reason, "本次传输已取消", nil)
	}

	negotiated := wantConc
	if decision.Concurrency > 0 && decision.Concurrency < negotiated {
		negotiated = decision.Concurrency
	}
	if negotiated < 1 {
		negotiated = 1
	}

	fileByID := make(map[uint32]manifest.FileEntry, len(m.Files))
	for _, f := range m.Files {
		fileByID[f.FileID] = f
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	start := time.Now()
	limiter := NewTokenBucket(opts.RateLimitBPS)
	var bytesSent atomic.Int64
	var activeConns atomic.Int32
	var primaryErr error
	var primaryErrOnce sync.Once
	var wg sync.WaitGroup

	serveOne := func(c net.Conn, isPrimary bool) {
		defer wg.Done()
		activeConns.Add(1)
		defer activeConns.Add(-1)
		if !isPrimary {
			defer c.Close()
		}
		sw := watchContextClose(runCtx, c)
		defer sw()

		var buf []byte
		for {
			if err := opts.Controller.WaitIfPaused(runCtx); err != nil {
				_ = protocol.WriteJSON(c, protocol.MsgCancel, protocol.CancelPayload{
					TransferID: m.TransferID,
					Reason:     "sender_cancelled",
				})
				primaryErrOnce.Do(func() {
					primaryErr = logx.NewError(logx.ErrTransferCancelled, "发送方已取消传输", "", err)
				})
				cancelRun()
				return
			}

			_ = c.SetDeadline(time.Now().Add(opts.IdleTimeout))
			frame, err := protocol.ReadFrame(c)
			if err != nil {
				if ctx.Err() != nil {
					primaryErrOnce.Do(func() {
						primaryErr = logx.NewError(logx.ErrTransferCancelled, "发送方已取消传输", "", ctx.Err())
					})
					return
				}
				if runCtx.Err() != nil {
					return
				}
				// Non-primary connection EOF after transfer done is harmless.
				if !isPrimary && (errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed)) {
					return
				}
				primaryErrOnce.Do(func() { primaryErr = wrapTransferIOErr(err) })
				cancelRun()
				return
			}

			switch frame.Type {
			case protocol.MsgOpen:
				var req protocol.OpenPayload
				if err := json.Unmarshal(frame.Payload, &req); err != nil {
					primaryErrOnce.Do(func() { primaryErr = logx.NewError(logx.ErrFrameInvalid, "解析分块请求失败", "", err) })
					cancelRun()
					return
				}
				entry, ok := fileByID[req.FileID]
				src, okSrc := sources[req.FileID]
				if !ok || !okSrc || req.Offset < 0 || req.Length <= 0 || req.Offset+int64(req.Length) > entry.Size {
					_ = protocol.WriteJSON(c, protocol.MsgError, protocol.ErrorPayload{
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
					_ = protocol.WriteJSON(c, protocol.MsgError, protocol.ErrorPayload{
						Code:    logx.ErrDiskReadFailed,
						Message: "发送端读取文件分块失败",
					})
					primaryErrOnce.Do(func() {
						primaryErr = logx.NewError(logx.ErrDiskReadFailed, "发送端读取文件分块失败", "请检查源文件是否仍可读", err)
					})
					cancelRun()
					return
				}
				if n != int(req.Length) {
					primaryErrOnce.Do(func() {
						primaryErr = logx.NewError(logx.ErrDiskReadFailed, "源文件读取长度不足", "源文件可能已发生变化", io.ErrUnexpectedEOF)
					})
					cancelRun()
					return
				}
				if limiter != nil {
					if err := limiter.Wait(runCtx, int64(n)); err != nil {
						if ctx.Err() != nil {
							primaryErrOnce.Do(func() {
								primaryErr = logx.NewError(logx.ErrTransferCancelled, "发送方已取消传输", "", ctx.Err())
							})
						}
						return
					}
				}

				payload := protocol.EncodeDataPayload(req.FileID, req.Offset, chunk)
				if err := protocol.WriteFrame(c, protocol.MsgData, protocol.FlagBinary, payload); err != nil {
					if !isPrimary {
						return
					}
					primaryErrOnce.Do(func() { primaryErr = wrapTransferIOErr(err) })
					cancelRun()
					return
				}

				doneNow := bytesSent.Add(int64(n))
				if doneNow > totalSize {
					doneNow = totalSize
				}
				emitProgress(opts.OnProgress, calcMultiProgress(m.TransferID, displayName, 0, len(m.Files), doneNow, totalSize, int(activeConns.Load()), start, "transferring"))

			case protocol.MsgDone:
				var done protocol.DonePayload
				_ = json.Unmarshal(frame.Payload, &done)
				_ = c.SetDeadline(time.Time{})
				if !done.Success {
					primaryErrOnce.Do(func() {
						primaryErr = logx.NewError(logx.ErrTransferFailed, fmt.Sprintf("接收端报告失败: %s", done.Message), "请查看接收端日志并重试", nil)
					})
				}
				cancelRun()
				return

			case protocol.MsgCancel:
				var cp protocol.CancelPayload
				_ = json.Unmarshal(frame.Payload, &cp)
				primaryErrOnce.Do(func() {
					primaryErr = logx.NewError(logx.ErrTransferCancelled, "对方取消了传输", cp.Reason, nil)
				})
				cancelRun()
				return

			default:
				primaryErrOnce.Do(func() {
					primaryErr = logx.NewError(logx.ErrFrameInvalid, fmt.Sprintf("发送端收到未知消息 0x%02x", frame.Type), "", nil)
				})
				cancelRun()
				return
			}
		}
	}

	// Start primary connection immediately.
	wg.Add(1)
	go serveOne(primaryConn, true)

	// Dial N-1 extra parallel data connections concurrently if negotiated > 1,
	// OR serve inbound ExtraConns when Listener is sending to Connector.
	if negotiated > 1 && opts.DialExtraConn != nil {
		for i := 1; i < negotiated; i++ {
			connIdx := i
			wg.Add(1)
			go func() {
				dialCtx, cancelDial := context.WithTimeout(runCtx, 5*time.Second)
				extra, err := opts.DialExtraConn(dialCtx, m.TransferID, connIdx)
				cancelDial()
				if err != nil {
					opts.Logger.Warn("transfer", logx.ErrConnectFailed, "extra data connection attach failed; continuing with remaining connections", map[string]any{
						"transfer_id": m.TransferID,
						"conn_index":  connIdx,
						"error":       err.Error(),
					})
					wg.Done()
					return
				}
				serveOne(extra, false)
			}()
		}
	} else if negotiated > 1 && opts.ExtraConns != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-runCtx.Done():
					return
				case extra, ok := <-opts.ExtraConns:
					if !ok {
						return
					}
					if extra == nil {
						continue
					}
					wg.Add(1)
					go serveOne(extra, false)
				}
			}
		}()
	}

	wg.Wait()
	if primaryErr != nil {
		return m, primaryErr
	}
	if ctx.Err() != nil {
		return m, logx.NewError(logx.ErrTransferCancelled, "发送方已取消传输", "", ctx.Err())
	}

	emitProgress(opts.OnProgress, calcMultiProgress(m.TransferID, displayName, len(m.Files), len(m.Files), totalSize, totalSize, 0, start, "completed"))
	opts.Logger.Info("transfer", "send completed", map[string]any{
		"transfer_id": m.TransferID,
		"file_count":  len(m.Files),
		"total_size":  totalSize,
		"duration_ms": time.Since(start).Milliseconds(),
		"concurrency": negotiated,
	})
	return m, nil
}

type rxFileState struct {
	entry        manifest.FileEntry
	resumeKey    string
	partPath     string
	statePath    string
	partFile     *os.File
	resume       *ResumeState
	resumed      bool
	remaining    atomic.Int32
	finalized    atomic.Bool
	savedPath    string
	mu           sync.Mutex
}

// Receive runs the multi-connection, resumable, BLAKE3-verified receiver engine over
// an ALREADY-VERIFIED primary encrypted channel (primaryConn) plus optional ExtraConns.
func Receive(ctx context.Context, primaryConn net.Conn, opts ReceiveOptions) (*ReceiveResult, error) {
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
	wantConc := clampConcurrency(opts.Concurrency)

	stopWatch := watchContextClose(ctx, primaryConn)
	defer stopWatch()

	_ = primaryConn.SetDeadline(time.Now().Add(opts.IdleTimeout))
	var m manifest.Manifest
	if err := protocol.ReadJSON(primaryConn, protocol.MsgManifest, &m); err != nil {
		return nil, wrapTransferIOErr(err)
	}
	_ = primaryConn.SetDeadline(time.Time{})

	if err := manifest.ValidateManifest(m); err != nil {
		_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: err.Error()})
		return nil, err
	}
	if !opts.SkipDiskPreflight {
		if err := manifest.PreflightDiskCheck(opts.SaveDir, m); err != nil {
			_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: err.Error()})
			return nil, err
		}
	}

	// Mandatory receiver acceptance before pulling any bytes (Hard Constraint #4 / Section 10).
	if opts.AcceptManifest == nil {
		_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "未配置接收确认回调"})
		return nil, logx.NewError(logx.ErrTransferCancelled, "未配置接收确认回调，已拒绝接收", "请通过界面或交互终端确认接收", nil)
	}
	accepted, err := opts.AcceptManifest(ctx, m)
	if err != nil || !accepted {
		_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "接收方拒绝接收该文件"})
		return nil, logx.NewError(logx.ErrTransferCancelled, "你已拒绝接收该文件", "未写入任何文件数据", err)
	}

	if err := os.MkdirAll(opts.SaveDir, 0o755); err != nil {
		_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "无法创建保存目录"})
		return nil, logx.NewError(logx.ErrDiskWriteFailed, "无法创建保存目录", "请检查目录权限", err)
	}

	// Prepare per-file ".part" + ".part.state" resume states and enqueue missing chunks.
	fileStates := make([]*rxFileState, len(m.Files))
	defer func() {
		for _, fs := range fileStates {
			if fs != nil && fs.partFile != nil {
				_ = fs.partFile.Close()
			}
		}
	}()

	totalSize := m.TotalSize()
	displayName := manifestDisplayName(m)
	var resumedBytes int64
	var totalMissing int64
	var filesDone atomic.Int32

	q := newWorkQueue(64)

	for i, entry := range m.Files {
		rkey := ComputeResumeKey(opts.SourceFingerprint, entry.RelPath, entry.Size, entry.ChunkSize, entry.FileHash)
		partPath, statePath := PartPaths(opts.SaveDir, rkey)
		fs := &rxFileState{
			entry:     entry,
			resumeKey: rkey,
			partPath:  partPath,
			statePath: statePath,
		}
		fileStates[i] = fs

		if entry.Size == 0 {
			// Validate empty BLAKE3 hash and write empty file immediately.
			emptyHash := blake3.Sum256(nil)
			if hex.EncodeToString(emptyHash[:]) != entry.FileHash {
				_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "空文件哈希异常"})
				return nil, logx.NewError(logx.ErrFileHashMismatch, "空文件哈希校验失败", "", nil)
			}
			finalPath, err := finalizeEmptyFile(opts.SaveDir, entry.RelPath, opts.ConflictPolicy)
			if err != nil {
				_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: err.Error()})
				return nil, err
			}
			fs.savedPath = finalPath
			fs.finalized.Store(true)
			filesDone.Add(1)
			continue
		}

		numChunks := entry.ChunkCount()
		st, resumed, err := OpenOrCreateResumeState(
			statePath, m.TransferID, rkey, entry.RelPath, entry.FileHash, opts.SourceFingerprint,
			entry.Size, entry.ChunkSize, numChunks,
		)
		if err != nil {
			_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "无法初始化断点状态文件"})
			return nil, logx.NewError(logx.ErrDiskWriteFailed, "无法初始化断点状态文件", "请检查保存目录权限", err)
		}

		// Verify .part actually exists if resuming; otherwise start fresh.
		if resumed {
			if info, statErr := os.Stat(partPath); statErr != nil || info.Size() < entry.Size {
				resumed = false
				_ = os.Remove(statePath)
				st, _, err = OpenOrCreateResumeState(
					statePath, m.TransferID, rkey, entry.RelPath, entry.FileHash, opts.SourceFingerprint,
					entry.Size, entry.ChunkSize, numChunks,
				)
				if err != nil {
					return nil, logx.NewError(logx.ErrDiskWriteFailed, "重建断点状态失败", "", err)
				}
			}
		}

		flags := os.O_CREATE | os.O_RDWR
		if !resumed {
			flags |= os.O_TRUNC
		}
		pf, err := os.OpenFile(partPath, flags, 0o600)
		if err != nil {
			_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "无法打开临时接收文件"})
			return nil, logx.NewError(logx.ErrDiskWriteFailed, "无法打开临时接收文件", "请检查保存目录写入权限", err)
		}
		if !resumed {
			if err := platform.PreallocateFile(pf, entry.Size); err != nil {
				_ = pf.Close()
				_ = protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{Accepted: false, Reason: "磁盘预分配失败"})
				return nil, logx.NewError(logx.ErrPreallocateFailed, "传输前磁盘空间预分配失败", "请检查磁盘剩余空间是否充足", err)
			}
		}

		fs.partFile = pf
		fs.resume = st
		fs.resumed = resumed

		if resumed {
			rb := st.CompletedBytes()
			resumedBytes += rb
			opts.Logger.Info("transfer", "resuming file from persisted bitmap", map[string]any{
				"transfer_id":      m.TransferID,
				"file_name":        entry.RelPath,
				"completed_chunks": st.CompletedChunks(),
				"total_chunks":     numChunks,
				"resumed_bytes":    rb,
			})
		}

		missing := st.MissingChunks()
		fs.remaining.Store(int32(len(missing)))
		if len(missing) == 0 {
			// All chunks were already persisted before a crash right prior to rename!
			if err := finalizeResumedFile(fs, opts.SaveDir, opts.ConflictPolicy); err != nil {
				return nil, err
			}
			filesDone.Add(1)
			continue
		}
		for _, cidx := range missing {
			q.Push(chunkTask{fileIdx: i, chunkIdx: cidx})
			totalMissing++
		}
	}

	// Register session for incoming extra data connections BEFORE sending MsgManifestDecision!
	if totalMissing == 0 {
		wantConc = 1
	}
	if opts.OnManifestAccepted != nil && wantConc > 1 {
		opts.OnManifestAccepted(m.TransferID, wantConc)
	}

	if err := protocol.WriteJSON(primaryConn, protocol.MsgManifestDecision, ManifestDecisionPayload{
		Accepted:    true,
		Concurrency: wantConc,
	}); err != nil {
		return nil, wrapTransferIOErr(err)
	}

	start := time.Now()
	if totalMissing == 0 {
		// Everything was empty or already 100% present on disk.
		_ = protocol.WriteJSON(primaryConn, protocol.MsgDone, protocol.DonePayload{FileID: 0, Success: true})
		return buildReceiveResult(m, fileStates, resumedBytes, 1, time.Since(start)), nil
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	limiter := NewTokenBucket(opts.RateLimitBPS)
	var pendingTotal atomic.Int64
	pendingTotal.Store(totalMissing)

	var bytesDone atomic.Int64
	bytesDone.Store(resumedBytes)

	var activeWorkers atomic.Int32
	var peakConns atomic.Int32
	var fatalErr error
	var fatalOnce sync.Once
	var workerWG sync.WaitGroup

	failAll := func(err error) {
		fatalOnce.Do(func() {
			fatalErr = err
			q.Close()
			cancelRun()
		})
	}

	runWorker := func(conn net.Conn, isPrimary bool) {
		defer workerWG.Done()
		cur := activeWorkers.Add(1)
		for {
			pk := peakConns.Load()
			if cur <= pk || peakConns.CompareAndSwap(pk, cur) {
				break
			}
		}
		defer func() {
			rem := activeWorkers.Add(-1)
			if !isPrimary {
				_ = conn.Close()
			}
			// If ALL workers have died while chunks are still pending, fail the transfer cleanly
			// (leaving .part and .part.state intact on disk for future resume!).
			if rem == 0 && pendingTotal.Load() > 0 {
				failAll(logx.NewError(logx.ErrTransferFailed, "所有传输连接均已断开（断点已保存，重连后自动续传）", "请检查网络后重新发起传输", nil))
			}
		}()

		sw := watchContextClose(runCtx, conn)
		defer sw()

		for {
			if err := opts.Controller.WaitIfPaused(runCtx); err != nil {
				_ = protocol.WriteJSON(conn, protocol.MsgCancel, protocol.CancelPayload{
					TransferID: m.TransferID,
					Reason:     "receiver_cancelled",
				})
				failAll(logx.NewError(logx.ErrTransferCancelled, "接收方已取消传输（已完成进度已保存，可随时续传）", "", err))
				return
			}

			task, ok := q.Pop(runCtx)
			if !ok {
				// Queue closed (completed or cancelled). Notify sender cleanly on this connection.
				if fatalErr == nil && pendingTotal.Load() == 0 {
					_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
					_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{FileID: 0, Success: true})
					_ = conn.SetDeadline(time.Time{})
				}
				return
			}

			fs := fileStates[task.fileIdx]
			entry := fs.entry
			offset := int64(task.chunkIdx) * int64(entry.ChunkSize)
			length := int64(entry.ChunkSize)
			if remain := entry.Size - offset; remain < length {
				length = remain
			}
			wantHash := entry.ChunkHashes[task.chunkIdx]

			_ = conn.SetDeadline(time.Now().Add(opts.IdleTimeout))
			if err := protocol.WriteJSON(conn, protocol.MsgOpen, protocol.OpenPayload{
				FileID: entry.FileID,
				Offset: offset,
				Length: int32(length),
			}); err != nil {
				// Re-enqueue so healthy sibling connections can finish this chunk!
				q.Push(task)
				opts.Logger.Warn("transfer", logx.ErrTransferFailed, "worker write failed; re-enqueuing chunk", map[string]any{
					"transfer_id": m.TransferID,
					"chunk_index": task.chunkIdx,
					"error":       err.Error(),
				})
				return
			}

			frame, err := protocol.ReadFrame(conn)
			if err != nil {
				q.Push(task)
				opts.Logger.Warn("transfer", logx.ErrTransferFailed, "worker read failed; re-enqueuing chunk", map[string]any{
					"transfer_id": m.TransferID,
					"chunk_index": task.chunkIdx,
					"error":       err.Error(),
				})
				return
			}

			if frame.Type == protocol.MsgCancel {
				failAll(logx.NewError(logx.ErrTransferCancelled, "发送方取消了传输（已完成进度已保存）", "", nil))
				return
			}
			if frame.Type != protocol.MsgData {
				if retryOrFail(runCtx, q, task, opts.Logger, m.TransferID, logx.ErrFrameInvalid, "收到非数据帧") != nil {
					failAll(logx.NewError(logx.ErrFrameInvalid, fmt.Sprintf("分块 #%d 多次收到非数据帧", task.chunkIdx), "", nil))
					return
				}
				continue
			}

			fid, gotOff, data, err := protocol.DecodeDataPayload(frame.Payload)
			if err != nil || fid != entry.FileID || gotOff != offset || int64(len(data)) != length {
				if retryOrFail(runCtx, q, task, opts.Logger, m.TransferID, logx.ErrFrameInvalid, "分块长度或偏移不匹配") != nil {
					failAll(logx.NewError(logx.ErrFrameInvalid, fmt.Sprintf("分块 #%d 元数据持续不匹配", task.chunkIdx), "", err))
					return
				}
				continue
			}

			if limiter != nil {
				if err := limiter.Wait(runCtx, int64(len(data))); err != nil {
					q.Push(task)
					return
				}
			}

			sum := blake3.Sum256(data)
			if hex.EncodeToString(sum[:]) != wantHash {
				opts.Logger.Warn("transfer", logx.ErrChunkHashMismatch, "chunk BLAKE3 mismatch; re-enqueuing with backoff", map[string]any{
					"transfer_id": m.TransferID,
					"file_name":   entry.RelPath,
					"chunk_index": task.chunkIdx,
					"attempt":     task.attempts + 1,
				})
				if retryOrFail(runCtx, q, task, opts.Logger, m.TransferID, logx.ErrChunkHashMismatch, "分块 BLAKE3 校验失败") != nil {
					err := logx.NewError(logx.ErrChunkHashMismatch, fmt.Sprintf("文件 %s 分块 #%d 多次 BLAKE3 校验失败", entry.RelPath, task.chunkIdx), "网络可能存在严重数据损坏，请检查连接后重试", nil)
					_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{
						FileID:  entry.FileID,
						Success: false,
						Code:    logx.ErrChunkHashMismatch,
						Message: err.Message,
					})
					failAll(err)
					return
				}
				continue
			}

			if _, err := fs.partFile.WriteAt(data, offset); err != nil {
				failAll(logx.NewError(logx.ErrDiskWriteFailed, "写入临时文件失败", "请检查磁盘空间与权限", err))
				return
			}
			if err := fs.resume.MarkDone(task.chunkIdx); err != nil {
				failAll(logx.NewError(logx.ErrDiskWriteFailed, "保存断点位图失败", "请检查保存目录权限", err))
				return
			}

			doneNow := bytesDone.Add(int64(len(data)))
			emitProgress(opts.OnProgress, calcMultiProgress(
				m.TransferID, entry.RelPath, int(filesDone.Load()), len(m.Files),
				doneNow, totalSize, int(activeWorkers.Load()), start, "transferring",
			))

			// Check if this specific file now has all chunks written -> verify whole-file BLAKE3 and finalize!
			if fs.remaining.Add(-1) == 0 {
				emitProgress(opts.OnProgress, calcMultiProgress(
					m.TransferID, entry.RelPath, int(filesDone.Load()), len(m.Files),
					doneNow, totalSize, int(activeWorkers.Load()), start, "verifying",
				))
				if err := finalizeResumedFile(fs, opts.SaveDir, opts.ConflictPolicy); err != nil {
					_ = protocol.WriteJSON(conn, protocol.MsgDone, protocol.DonePayload{
						FileID:  entry.FileID,
						Success: false,
						Code:    logx.ErrFileHashMismatch,
						Message: err.Error(),
					})
					failAll(err)
					return
				}
				filesDone.Add(1)
			}

			if pendingTotal.Add(-1) == 0 {
				q.Close()
			}
		}
	}

	// Start primary worker immediately (zero wait for extra connections!).
	workerWG.Add(1)
	go runWorker(primaryConn, true)

	// Dynamically attach any incoming extra data connections as additional workers.
	if opts.ExtraConns != nil && wantConc > 1 {
		go func() {
			for {
				select {
				case <-runCtx.Done():
					return
				case ec, ok := <-opts.ExtraConns:
					if !ok {
						return
					}
					if pendingTotal.Load() == 0 {
						_ = protocol.WriteJSON(ec, protocol.MsgDone, protocol.DonePayload{FileID: 0, Success: true})
						_ = ec.Close()
						continue
					}
					workerWG.Add(1)
					go runWorker(ec, false)
				}
			}
		}()
	}

	workerWG.Wait()
	if fatalErr != nil {
		return nil, fatalErr
	}

	dur := time.Since(start)
	emitProgress(opts.OnProgress, calcMultiProgress(
		m.TransferID, displayName, len(m.Files), len(m.Files),
		totalSize, totalSize, 0, start, "completed",
	))
	opts.Logger.Info("transfer", "receive completed", map[string]any{
		"transfer_id":      m.TransferID,
		"file_count":       len(m.Files),
		"total_size":       totalSize,
		"resumed_bytes":    resumedBytes,
		"peak_concurrency": int(peakConns.Load()),
		"duration_ms":      dur.Milliseconds(),
	})

	return buildReceiveResult(m, fileStates, resumedBytes, int(peakConns.Load()), dur), nil
}

func retryOrFail(ctx context.Context, q *workQueue, task chunkTask, logger *logx.Logger, tid, code, reason string) error {
	task.attempts++
	if task.attempts >= maxChunkRetries {
		return fmt.Errorf("%s (exhausted %d attempts)", reason, task.attempts)
	}
	// Exponential backoff before re-enqueueing so another healthy worker can pick it up.
	backoff := time.Duration(100*(1<<(task.attempts-1))) * time.Millisecond
	go func() {
		timer := time.NewTimer(backoff)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			q.Push(task)
		}
	}()
	return nil
}

func finalizeEmptyFile(saveDir, relPath string, policy store.ConflictPolicy) (string, error) {
	finalPath, err := manifest.ResolveTargetPath(saveDir, relPath, policy)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(finalPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", logx.NewError(logx.ErrDiskWriteFailed, "创建空文件失败", "请检查目录权限", err)
	}
	_ = f.Close()
	return finalPath, nil
}

// finalizeResumedFile verifies the ENTIRE ".part" file on disk with streaming BLAKE3
// (covering chunks from both previous resumed sessions and current session), then
// atomically renames it into SaveDir and cleans up ".part.state".
func finalizeResumedFile(fs *rxFileState, saveDir string, policy store.ConflictPolicy) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.finalized.Load() {
		return nil
	}

	if err := fs.partFile.Sync(); err != nil {
		return logx.NewError(logx.ErrDiskWriteFailed, "同步磁盘数据失败", "请检查磁盘状态", err)
	}
	if _, err := fs.partFile.Seek(0, io.SeekStart); err != nil {
		return logx.NewError(logx.ErrDiskReadFailed, "重置临时文件指针失败", "", err)
	}

	// Whole-file streaming BLAKE3 check with constant 1MB buffer (Section 4, 6, 14).
	h := blake3.New(32, nil)
	buf := make([]byte, 1024*1024)
	if _, err := io.CopyBuffer(h, io.LimitReader(fs.partFile, fs.entry.Size), buf); err != nil {
		return logx.NewError(logx.ErrDiskReadFailed, "整文件校验读取失败", "请检查磁盘健康状态", err)
	}
	gotHash := hex.EncodeToString(h.Sum(nil))
	if gotHash != fs.entry.FileHash {
		_ = fs.partFile.Close()
		fs.partFile = nil
		_ = os.Remove(fs.partPath)
		_ = os.Remove(fs.statePath)
		return logx.NewError(
			logx.ErrFileHashMismatch,
			fmt.Sprintf("文件 %s 整文件 BLAKE3 校验不一致", fs.entry.RelPath),
			"临时文件已损坏并自动清理，请重新传输",
			nil,
		)
	}

	if err := fs.partFile.Close(); err != nil {
		return logx.NewError(logx.ErrDiskWriteFailed, "关闭临时文件失败", "", err)
	}
	fs.partFile = nil

	finalPath, err := manifest.ResolveTargetPath(saveDir, fs.entry.RelPath, policy)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return logx.NewError(logx.ErrDiskWriteFailed, "创建目标子目录失败", "请检查保存目录权限", err)
	}
	if policy == store.ConflictOverwrite {
		_ = os.Remove(finalPath)
	}
	if err := os.Rename(fs.partPath, finalPath); err != nil {
		return logx.NewError(logx.ErrDiskWriteFailed, "重命名最终文件失败", "请检查目标文件是否被其他程序占用", err)
	}
	_ = os.Remove(fs.statePath)

	fs.savedPath = finalPath
	fs.finalized.Store(true)
	return nil
}

func buildReceiveResult(m manifest.Manifest, states []*rxFileState, resumedBytes int64, peakConc int, dur time.Duration) *ReceiveResult {
	files := make([]ReceivedFile, 0, len(states))
	for _, st := range states {
		files = append(files, ReceivedFile{
			FileID:    st.entry.FileID,
			RelPath:   st.entry.RelPath,
			SavedPath: st.savedPath,
			Size:      st.entry.Size,
			FileHash:  st.entry.FileHash,
			Resumed:   st.resumed,
		})
	}
	res := &ReceiveResult{
		TransferID:      m.TransferID,
		Size:            m.TotalSize(),
		Files:           files,
		ResumedBytes:    resumedBytes,
		PeakConcurrency: peakConc,
		Duration:        dur,
	}
	if len(files) > 0 {
		res.SavedPath = files[0].SavedPath
		res.FileName = files[0].RelPath
		res.FileHash = files[0].FileHash
	}
	return res
}

func manifestDisplayName(m manifest.Manifest) string {
	if len(m.Files) == 0 {
		return ""
	}
	if len(m.Files) == 1 {
		return m.Files[0].RelPath
	}
	return fmt.Sprintf("%s 等 %d 个文件", m.Files[0].RelPath, len(m.Files))
}

func clampConcurrency(n int) int {
	if n <= 0 {
		return defaultConcurrency
	}
	if n > maxConcurrency {
		return maxConcurrency
	}
	return n
}

func calcMultiProgress(tid, name string, filesDone, filesTotal int, done, total int64, activeConns int, start time.Time, state string) Progress {
	elapsed := time.Since(start).Seconds()
	var speed float64
	if elapsed > 0.001 {
		speed = float64(done) / elapsed
	}
	var pct float64
	if total == 0 {
		if state == "completed" {
			pct = 100
		}
	} else {
		pct = float64(done) * 100.0 / float64(total)
		if pct > 100 {
			pct = 100
		}
	}
	return Progress{
		TransferID:  tid,
		FileName:    name,
		FilesDone:   filesDone,
		FilesTotal:  filesTotal,
		BytesDone:   done,
		TotalBytes:  total,
		SpeedBPS:    speed,
		Percent:     pct,
		ActiveConns: activeConns,
		State:       state,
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
		return logx.NewError(logx.ErrTransferTimeout, "传输超时（30 秒无数据响应）", "已完成进度已保留，请检查网络连接后重试续传", err)
	}
	return logx.NewError(logx.ErrTransferFailed, "传输连接中断（已完成进度已保留）", "请检查双方网络状态后重试续传", err)
}
