package logx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultMaxFileSize is 20MB per Section 11 of 企划.md.
	DefaultMaxFileSize int64 = 20 * 1024 * 1024
	// DefaultMaxFiles keeps up to 10 rotated log files (approx 200MB total cap).
	DefaultMaxFiles = 10
	// asyncQueueSize buffers log entries so logging never blocks transfer.
	asyncQueueSize = 512
)

// Level represents log severity.
type Level string

const (
	LevelDebug Level = "DEBUG"
	LevelInfo  Level = "INFO"
	LevelWarn  Level = "WARN"
	LevelError Level = "ERROR"
)

// Entry is one JSON line written to the structured log file.
type Entry struct {
	Time       string         `json:"time"`
	Level      Level          `json:"level"`
	Module     string         `json:"module"`
	Code       string         `json:"code,omitempty"`
	Message    string         `json:"msg"`
	Suggestion string         `json:"suggestion,omitempty"`
	Fields     map[string]any `json:"fields,omitempty"`
	Stack      string         `json:"stack,omitempty"`
}

// Config configures a Logger instance.
type Config struct {
	Dir               string
	MaxFileSize       int64
	MaxFiles          int
	SanitizeSensitive bool
	AlsoWriteTo       io.Writer // Optional secondary writer (e.g. stderr in dev)
}

// Logger provides asynchronous, rotating, privacy-scrubbed JSON-lines logging.
type Logger struct {
	cfg               Config
	sanitizeSensitive atomic.Bool

	ch     chan Entry
	done   chan struct{}
	sendMu sync.RWMutex
	closed bool

	mu          sync.Mutex
	currentFile *os.File
	currentSize int64
}

// New creates and starts a new Logger. If cfg.Dir is empty, logs are only written
// to cfg.AlsoWriteTo (useful in unit tests).
func New(cfg Config) (*Logger, error) {
	if cfg.MaxFileSize <= 0 {
		cfg.MaxFileSize = DefaultMaxFileSize
	}
	if cfg.MaxFiles <= 0 {
		cfg.MaxFiles = DefaultMaxFiles
	}
	if cfg.Dir != "" {
		if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
			return nil, fmt.Errorf("create log dir %s: %w", cfg.Dir, err)
		}
	}

	l := &Logger{
		cfg:  cfg,
		ch:   make(chan Entry, asyncQueueSize),
		done: make(chan struct{}),
	}
	l.sanitizeSensitive.Store(cfg.SanitizeSensitive)

	if cfg.Dir != "" {
		if err := l.openCurrentFile(); err != nil {
			return nil, err
		}
	}

	go l.loop()
	return l, nil
}

// NewNop returns a discard logger safe for tests.
func NewNop() *Logger {
	l, _ := New(Config{})
	return l
}

// SetSanitizeSensitive toggles optional redaction of filenames and IPs.
func (l *Logger) SetSanitizeSensitive(v bool) {
	if l == nil {
		return
	}
	l.sanitizeSensitive.Store(v)
}

// Close flushes all queued log entries and closes the underlying file.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.sendMu.Lock()
	if l.closed {
		l.sendMu.Unlock()
		return nil
	}
	l.closed = true
	close(l.ch)
	l.sendMu.Unlock()

	<-l.done
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.currentFile != nil {
		err := l.currentFile.Close()
		l.currentFile = nil
		return err
	}
	return nil
}

// Debug logs a debug-level event.
func (l *Logger) Debug(module, msg string, fields map[string]any) {
	l.log(LevelDebug, module, "", msg, "", "", fields)
}

// Info logs an info-level event.
func (l *Logger) Info(module, msg string, fields map[string]any) {
	l.log(LevelInfo, module, "", msg, "", "", fields)
}

// Warn logs a warning-level event.
func (l *Logger) Warn(module, code, msg string, fields map[string]any) {
	l.log(LevelWarn, module, code, msg, "", "", fields)
}

// Error logs an error-level event. If err wraps an *AppError, its code, suggestion,
// and stack trace are automatically extracted.
func (l *Logger) Error(module string, err error, msg string, fields map[string]any) {
	var code, suggestion, stack string
	merged := cloneMap(fields)
	if err != nil {
		var appErr *AppError
		if errors.As(err, &appErr) {
			code = appErr.Code
			suggestion = appErr.Suggestion
			stack = appErr.Stack
			if msg == "" {
				msg = appErr.Message
			}
			if appErr.Cause != nil {
				merged["cause"] = appErr.Cause.Error()
			}
		} else {
			merged["error"] = err.Error()
		}
	}
	l.log(LevelError, module, code, msg, suggestion, stack, merged)
}

// MarkRepro writes a high-visibility reproduction marker for AI diagnosis (Section 11).
func (l *Logger) MarkRepro(note string) {
	l.Info("repro", "=== USER REPRO MARKER ===", map[string]any{
		"marker": true,
		"note":   note,
	})
}

// StateChange records every state machine transition (Section 9 & 11).
func (l *Logger) StateChange(module, from, to, reason string, fields map[string]any) {
	merged := cloneMap(fields)
	merged["from_state"] = from
	merged["to_state"] = to
	if reason != "" {
		merged["reason"] = reason
	}
	l.Info(module, "state transition", merged)
}

func (l *Logger) log(level Level, module, code, msg, suggestion, stack string, fields map[string]any) {
	if l == nil {
		return
	}
	l.sendMu.RLock()
	if l.closed {
		l.sendMu.RUnlock()
		return
	}
	entry := Entry{
		Time:       time.Now().Format("2006-01-02T15:04:05.000Z07:00"),
		Level:      level,
		Module:     module,
		Code:       code,
		Message:    msg,
		Suggestion: suggestion,
		Fields:     scrubFields(fields, l.sanitizeSensitive.Load()),
		Stack:      stack,
	}

	// Non-blocking send under RLock so logging never races with Close() and never stalls transfers.
	select {
	case l.ch <- entry:
	default:
	}
	l.sendMu.RUnlock()
}

func (l *Logger) loop() {
	defer close(l.done)
	for entry := range l.ch {
		l.writeEntry(entry)
	}
}

func (l *Logger) writeEntry(entry Entry) {
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	data = append(data, '\n')

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.cfg.AlsoWriteTo != nil {
		_, _ = l.cfg.AlsoWriteTo.Write(data)
	}
	if l.currentFile == nil {
		return
	}

	if l.currentSize+int64(len(data)) > l.cfg.MaxFileSize {
		_ = l.rotateLocked()
	}
	if l.currentFile != nil {
		n, err := l.currentFile.Write(data)
		if err == nil {
			l.currentSize += int64(n)
		}
	}
}

func (l *Logger) openCurrentFile() error {
	path := filepath.Join(l.cfg.Dir, "synack.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open log file %s: %w", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.currentFile = f
	l.currentSize = info.Size()
	return nil
}

func (l *Logger) rotateLocked() error {
	if l.currentFile != nil {
		_ = l.currentFile.Close()
		l.currentFile = nil
	}
	base := filepath.Join(l.cfg.Dir, "synack.log")
	rotated := filepath.Join(l.cfg.Dir, fmt.Sprintf("synack-%s.log", time.Now().Format("20060102-150405.000")))
	_ = os.Rename(base, rotated)

	l.pruneOldFilesLocked()
	return l.openCurrentFile()
}

func (l *Logger) pruneOldFilesLocked() {
	entries, err := os.ReadDir(l.cfg.Dir)
	if err != nil {
		return
	}
	var rotated []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "synack-") && strings.HasSuffix(name, ".log") {
			rotated = append(rotated, filepath.Join(l.cfg.Dir, name))
		}
	}
	sort.Strings(rotated)
	// Keep at most MaxFiles - 1 rotated files (+1 active synack.log = MaxFiles).
	keep := l.cfg.MaxFiles - 1
	if keep < 0 {
		keep = 0
	}
	for len(rotated) > keep {
		_ = os.Remove(rotated[0])
		rotated = rotated[1:]
	}
}

// Privacy red line (Hard Constraint #6):
// NEVER log private keys, session keys, secrets, or raw file content.
var forbiddenKeyTokens = []string{
	"priv", "private", "secret", "session_key", "shared_key",
	"ekm", "file_content", "chunk_data", "raw_data", "password", "passphrase",
}

// Optional sensitive fields redacted when user enables "敏感日志脱敏".
var optionalSensitiveTokens = []string{
	"file_name", "filename", "path", "remote_addr", "local_addr", "ip", "addr",
}

func scrubFields(in map[string]any, sanitizeSensitive bool) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		lower := strings.ToLower(k)
		if isForbiddenKey(lower) {
			out[k] = "[REDACTED]"
			continue
		}
		if sanitizeSensitive && isOptionalSensitiveKey(lower) {
			out[k] = "[MASKED]"
			continue
		}
		out[k] = v
	}
	return out
}

func isForbiddenKey(lowerKey string) bool {
	// Safe public fingerprint identifiers are explicitly allowed.
	if lowerKey == "pubkey_fp" || lowerKey == "key_fingerprint" || lowerKey == "peer_pubkey_fp" {
		return false
	}
	for _, tok := range forbiddenKeyTokens {
		if strings.Contains(lowerKey, tok) {
			return true
		}
	}
	return false
}

func isOptionalSensitiveKey(lowerKey string) bool {
	for _, tok := range optionalSensitiveTokens {
		if strings.Contains(lowerKey, tok) {
			return true
		}
	}
	return false
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+2)
	for k, v := range in {
		out[k] = v
	}
	return out
}
