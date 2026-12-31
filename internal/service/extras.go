package service

import (
	"context"
	"path/filepath"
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

// UpdateStagingDir returns the isolated directory used for verifying update packages.
func (a *App) UpdateStagingDir() string {
	return filepath.Join(a.Paths.ConfigDir, "updates")
}

// CleanupStaleUpdates removes leftover .old binaries and staging files from a
// completed self-update so no temporary residue remains on disk.
func (a *App) CleanupStaleUpdates() {
	updater.CleanupStaleUpdateFiles(a.UpdateStagingDir())
}

// CheckForUpdate queries GitHub Releases and selects the matching package for
// the current platform and installation mode (portable vs installed).
func (a *App) CheckForUpdate(ctx context.Context, customAPIURL string) (updater.ReleaseInfo, error) {
	return updater.CheckForUpdateForTarget(ctx, customAPIURL, updater.CurrentTarget(a.Paths.Portable, false))
}

// CheckForUpdateCLI queries GitHub Releases for the standalone CLI binary.
func (a *App) CheckForUpdateCLI(ctx context.Context, customAPIURL string) (updater.ReleaseInfo, error) {
	return updater.CheckForUpdateForTarget(ctx, customAPIURL, updater.CurrentTarget(a.Paths.Portable, true))
}

// DownloadAndApplyUpdate downloads info.MatchedAsset from GitHub Releases,
// verifies its SHA-256 against SHA256SUMS.txt, and applies a clean update.
func (a *App) DownloadAndApplyUpdate(ctx context.Context, info updater.ReleaseInfo, isCLI bool, onProgress func(downloaded, total int64)) (updater.ApplyResult, error) {
	spec := updater.CurrentTarget(a.Paths.Portable, isCLI)
	verifiedPath, err := updater.DownloadAndVerify(ctx, info, a.UpdateStagingDir(), onProgress)
	if err != nil {
		if a.Logger != nil {
			a.Logger.Error("service", err, "download/verify update failed", map[string]any{
				"target_version": info.LatestVersion,
			})
		}
		return updater.ApplyResult{}, err
	}
	res, err := updater.ApplyUpdate(verifiedPath, spec)
	if err != nil {
		if a.Logger != nil {
			a.Logger.Error("service", err, "apply update failed", map[string]any{
				"target_version": info.LatestVersion,
			})
		}
		return updater.ApplyResult{}, err
	}
	if a.Logger != nil {
		a.Logger.Info("service", "update applied cleanly", map[string]any{
			"target_version": info.LatestVersion,
			"need_restart":   res.NeedRestart,
			"launched":       res.Launched,
		})
	}
	return res, nil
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

func (a *App) recordReceiveHistory(peerID, peerName, peerFP string, res *transfer.ReceiveResult, contentURI string, err error) store.HistoryRecord {
	now := time.Now().UTC()
	rec := store.HistoryRecord{
		ID:              now.Format("20060102150405.000000"),
		Direction:       "receive",
		PeerDeviceID:    peerID,
		PeerName:        peerName,
		PeerFingerprint: peerFP,
		ContentURI:      contentURI,
		Timestamp:       now,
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
	if a.HistoryStore != nil {
		_ = a.HistoryStore.Add(rec)
	}
	return rec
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
