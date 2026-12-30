package webdrop

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"synack/internal/crypto"
	"synack/internal/logx"
)

// Server is the optional browser-receive fallback HTTP server (Section 4 & 17).
// Zero external dependencies (pure net/http). Protected by an unguessable per-session
// random token in the URL and ONLY runs while explicitly started by the user.
type Server struct {
	filePath string
	fileName string
	fileSize int64
	token    string
	logger   *logx.Logger

	ln     net.Listener
	httpSv *http.Server
	port   int
}

// Start creates and starts an ephemeral browser-download HTTP server for filePath.
func Start(filePath string, listenPort int, logger *logx.Logger) (*Server, error) {
	if logger == nil {
		logger = logx.NewNop()
	}
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, logx.NewError(logx.ErrDiskReadFailed, "无法打开待分享文件", "请检查文件路径是否存在", err)
	}
	if info.IsDir() {
		return nil, logx.NewError(logx.ErrInvalidArgument, "浏览器接收暂只支持单个文件", "请先打包或选择单个文件", nil)
	}

	tokBytes, err := crypto.RandomBytes(12)
	if err != nil {
		return nil, err
	}
	token := hex.EncodeToString(tokBytes)

	addr := ":0"
	if listenPort > 0 {
		addr = fmt.Sprintf(":%d", listenPort)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, logx.NewError(logx.ErrPortBindFailed, "无法启动浏览器接收 HTTP 端口", "请检查端口占用或防火墙", err)
	}

	s := &Server{
		filePath: filePath,
		fileName: filepath.Base(filePath),
		fileSize: info.Size(),
		token:    token,
		logger:   logger,
		ln:       ln,
		port:     ln.Addr().(*net.TCPAddr).Port,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/s/"+token, s.handleLanding)
	mux.HandleFunc("/d/"+token, s.handleDownload)

	s.httpSv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	logger.Info("webdrop", "browser receive HTTP server started", map[string]any{
		"port":      s.port,
		"file_name": s.fileName,
		"size":      s.fileSize,
	})

	go func() {
		_ = s.httpSv.Serve(ln)
	}()

	return s, nil
}

// Port returns the bound TCP port.
func (s *Server) Port() int { return s.port }

// ShareURL returns the tokenized browser URL for a given host IP.
func (s *Server) ShareURL(host string) string {
	return fmt.Sprintf("http://%s/s/%s", net.JoinHostPort(host, fmt.Sprintf("%d", s.port)), s.token)
}

// DownloadURL returns the direct tokenized download URL for a given host IP.
func (s *Server) DownloadURL(host string) string {
	return fmt.Sprintf("http://%s/d/%s", net.JoinHostPort(host, fmt.Sprintf("%d", s.port)), s.token)
}

// Stop gracefully shuts down the HTTP server and closes the listening socket.
func (s *Server) Stop(ctx context.Context) error {
	if s.httpSv == nil {
		return nil
	}
	s.logger.Info("webdrop", "browser receive HTTP server stopped", map[string]any{"port": s.port})
	return s.httpSv.Shutdown(ctx)
}

func (s *Server) handleLanding(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte("/s/"+s.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>握手 SynAck - 浏览器接收</title>
<style>body{font-family:system-ui,sans-serif;max-width:520px;margin:48px auto;padding:0 16px;color:#1f2937}
.card{border:1px solid #e5e7eb;border-radius:12px;padding:24px;box-shadow:0 2px 8px rgba(0,0,0,.06)}
.btn{display:inline-block;margin-top:16px;padding:12px 24px;background:#2563eb;color:#fff;text-decoration:none;border-radius:8px;font-weight:600}
.muted{color:#6b7280;font-size:14px}</style></head>
<body><div class="card"><h2>握手 SynAck · 浏览器接收</h2>
<p><strong>文件名：</strong>%s</p>
<p><strong>大小：</strong>%d 字节</p>
<p class="muted">此链接仅在本次局域网分享期间有效，关闭后立即失效。</p>
<a class="btn" href="/d/%s">下载文件</a></div></body></html>`,
		html.EscapeString(s.fileName), s.fileSize, s.token)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Path), []byte("/d/"+s.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", s.fileName))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, s.filePath)
}
