package service

import (
	"context"
	"time"

	"synack/internal/diag"
	"synack/internal/manifest"
	"synack/internal/store"
	"synack/internal/transfer"
	"synack/internal/updater"
	"synack/internal/webdrop"
)

// ExportDiagnostics packs logs, system/IPv6 info, and non-secret config into a zip (Section 11).
func (a *App) ExportDiagnostics(outputPath string) (string, error) {
	return diag.ExportBundle(diag.ExportOptions{
		OutputPath: outputPath,
		Paths:      a.Paths,
		DeviceID:   a.Identity.DeviceID(),
		PubKeyFP:   a.Identity.Fingerprint(),
		Config:     a.Config,
	})
}

// MarkRepro inserts a timestamped reproduction marker into the structured log (Section 11).
func (a *App) MarkRepro(note string) {
	if a.Logger != nil {
		a.Logger.MarkRepro(note)
	}
}

// CheckForUpdate queries GitHub Releases ONLY when explicitly called by the user (Section 13).
func (a *App) CheckForUpdate(ctx context.Context, customAPIURL string) (updater.ReleaseInfo, error) {
	return updater.CheckForUpdate(ctx, customAPIURL)
}

// StartBrowserShare starts the optional browser-receive HTTP server for filePath (Section 4).
func (a *App) StartBrowserShare(filePath string, listenPort int) (*webdrop.Server, error) {
	return webdrop.Start(filePath, listenPort, a.Logger)
}

// SaveConfig persists updated user settings and updates live logger sanitization.
func (a *App) SaveConfig(cfg store.Config) error {
	if err := a.ConfigStore.Save(cfg); err != nil {
		return err
	}
	a.Config = cfg
	if a.Logger != nil {
		a.Logger.SetSanitizeSensitive(cfg.SanitizeLogs)
	}
	return nil
}

func (a *App) recordReceiveHistory(peerID, peerName, peerFP string, res *transfer.ReceiveResult, contentURI string, err error) {
	if a.HistoryStore == nil {
		return
	}
	rec := store.HistoryRecord{
		Direction:       "receive",
		PeerDeviceID:    peerID,
		PeerName:        peerName,
		PeerFingerprint: peerFP,
		ContentURI:      contentURI,
		Timestamp:       time.Now().UTC(),
	}
	if err != nil {
		rec.Status = "failed"
		rec.ErrorMessage = err.Error()
	} else if res != nil {
		rec.Status = "completed"
		rec.TransferID = res.TransferID
		rec.FileName = res.FileName
		rec.FileCount = len(res.Files)
		rec.LocalPath = res.SavedPath
		rec.Size = res.Size
		rec.FileHash = res.FileHash
		rec.DurationMs = res.Duration.Milliseconds()
	}
	_ = a.HistoryStore.Add(rec)
}

func (a *App) recordSendHistory(peerID, peerName, peerFP string, m manifest.Manifest, localPath string, dur time.Duration, err error) {
	if a.HistoryStore == nil {
		return
	}
	rec := store.HistoryRecord{
		Direction:       "send",
		PeerDeviceID:    peerID,
		PeerName:        peerName,
		PeerFingerprint: peerFP,
		TransferID:      m.TransferID,
		FileCount:       len(m.Files),
		LocalPath:       localPath,
		Size:            m.TotalSize(),
		DurationMs:      dur.Milliseconds(),
		Timestamp:       time.Now().UTC(),
	}
	if len(m.Files) > 0 {
		rec.FileName = m.Files[0].RelPath
		rec.FileHash = m.Files[0].FileHash
	}
	if err != nil {
		rec.Status = "failed"
		rec.ErrorMessage = err.Error()
	} else {
		rec.Status = "completed"
	}
	_ = a.HistoryStore.Add(rec)
}
