package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"synack/internal/version"
)

// DefaultReleasesURL is the GitHub Releases API endpoint for SynAck updates.
const DefaultReleasesURL = "https://api.github.com/repos/onetenone25/SynAck/releases/latest"

// ReleaseAsset describes one downloadable file attached to a GitHub Release.
type ReleaseAsset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"browser_download_url"`
	Size        int64  `json:"size"`
}

// TargetSpec describes the current running binary so the updater picks the
// exact matching package from GitHub Releases.
type TargetSpec struct {
	GOOS       string
	GOARCH     string
	IsPortable bool
	IsCLI      bool
	AppImage   string // Non-empty when running from a Linux AppImage ($APPIMAGE)
}

// CurrentTarget returns the TargetSpec for the running process.
func CurrentTarget(isPortable, isCLI bool) TargetSpec {
	return TargetSpec{
		GOOS:       runtime.GOOS,
		GOARCH:     runtime.GOARCH,
		IsPortable: isPortable,
		IsCLI:      isCLI,
		AppImage:   strings.TrimSpace(os.Getenv("APPIMAGE")),
	}
}

// ReleaseInfo holds parsed latest-release metadata returned to the caller.
type ReleaseInfo struct {
	CurrentVersion string         `json:"current_version"`
	LatestVersion  string         `json:"latest_version"`
	HasUpdate      bool           `json:"has_update"`
	ReleaseNotes   string         `json:"release_notes"`
	DownloadURL    string         `json:"download_url"`
	PublishedAt    string         `json:"published_at"`
	Assets         []ReleaseAsset `json:"assets,omitempty"`
	MatchedAsset   *ReleaseAsset  `json:"matched_asset,omitempty"`
	ChecksumsURL   string         `json:"checksums_url,omitempty"`
}

// ApplyResult describes the outcome of applying a verified update package.
type ApplyResult struct {
	NeedRestart bool   // Caller should exit cleanly so the replacement/installer takes over
	Launched    bool   // True when the new binary or installer was started
	FilePath    string // Local verified package path (used by Android / Linux package installers)
	ActionHint  string // Human-readable next step when manual confirmation is required
}

type githubRelease struct {
	TagName     string         `json:"tag_name"`
	Body        string         `json:"body"`
	HTMLURL     string         `json:"html_url"`
	PublishedAt string         `json:"published_at"`
	Assets      []ReleaseAsset `json:"assets"`
}

// CheckForUpdate queries apiURL (defaults to DefaultReleasesURL) using default
// runtime target detection.
func CheckForUpdate(ctx context.Context, apiURL string) (ReleaseInfo, error) {
	return CheckForUpdateForTarget(ctx, apiURL, CurrentTarget(false, false))
}

// CheckForUpdateForTarget queries GitHub Releases and selects the matching
// platform package and SHA256SUMS.txt URL for spec.
func CheckForUpdateForTarget(ctx context.Context, apiURL string, spec TargetSpec) (ReleaseInfo, error) {
	if apiURL == "" {
		apiURL = DefaultReleasesURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", fmt.Sprintf("SynAck/%s", version.AppVersion))

	client := newHTTPClient(15 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("检查更新失败（无法访问 GitHub Releases）: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ReleaseInfo{}, fmt.Errorf("检查更新失败: HTTP %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return ReleaseInfo{}, fmt.Errorf("解析更新信息失败: %w", err)
	}

	latest := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	current := strings.TrimPrefix(strings.Split(version.AppVersion, "-")[0], "v")

	hasUpdate := compareSemVer(latest, current) > 0
	var checksumsURL string
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, "SHA256SUMS.txt") {
			checksumsURL = a.DownloadURL
			break
		}
	}
	matched := SelectAsset(rel.Assets, latest, spec)

	return ReleaseInfo{
		CurrentVersion: version.AppVersion,
		LatestVersion:  rel.TagName,
		HasUpdate:      hasUpdate,
		ReleaseNotes:   rel.Body,
		DownloadURL:    rel.HTMLURL,
		PublishedAt:    rel.PublishedAt,
		Assets:         rel.Assets,
		MatchedAsset:   matched,
		ChecksumsURL:   checksumsURL,
	}, nil
}

// SelectAsset picks the best downloadable update asset for spec from a release's assets.
func SelectAsset(assets []ReleaseAsset, ver string, spec TargetSpec) *ReleaseAsset {
	ver = strings.TrimPrefix(strings.TrimSpace(ver), "v")
	findByExact := func(name string) *ReleaseAsset {
		for i := range assets {
			if strings.EqualFold(assets[i].Name, name) {
				cp := assets[i]
				return &cp
			}
		}
		return nil
	}
	findBySuffix := func(suffix string) *ReleaseAsset {
		for i := range assets {
			if strings.HasSuffix(strings.ToLower(assets[i].Name), strings.ToLower(suffix)) {
				cp := assets[i]
				return &cp
			}
		}
		return nil
	}

	switch spec.GOOS {
	case "windows":
		if spec.IsCLI {
			if a := findByExact(fmt.Sprintf("synack-cli-%s-windows-%s.exe", ver, spec.GOARCH)); a != nil {
				return a
			}
			return findBySuffix(fmt.Sprintf("-windows-%s.exe", spec.GOARCH))
		}
		if spec.IsPortable {
			// Single-file portable GUI replaces synack.exe cleanly in place.
			if a := findByExact(fmt.Sprintf("synack-%s-windows-%s.exe", ver, spec.GOARCH)); a != nil {
				return a
			}
		} else {
			// Installed Windows GUI prefers Inno Setup installer for clean upgrade.
			if a := findByExact(fmt.Sprintf("synack-%s-windows-%s-setup.exe", ver, spec.GOARCH)); a != nil {
				return a
			}
			if a := findByExact(fmt.Sprintf("synack-%s-windows-%s.exe", ver, spec.GOARCH)); a != nil {
				return a
			}
		}
	case "android":
		if a := findByExact(fmt.Sprintf("synack-%s-android-universal.apk", ver)); a != nil {
			return a
		}
		return findBySuffix(".apk")
	case "linux":
		if spec.IsCLI {
			if a := findByExact(fmt.Sprintf("synack-cli-%s-linux-%s", ver, spec.GOARCH)); a != nil {
				return a
			}
			return findBySuffix(fmt.Sprintf("-linux-%s", spec.GOARCH))
		}
		if spec.AppImage != "" {
			if a := findBySuffix(".AppImage"); a != nil {
				return a
			}
		}
		if hasCommand("dpkg") {
			if a := findBySuffix(".deb"); a != nil {
				return a
			}
		}
		if hasCommand("rpm") {
			if a := findBySuffix(".rpm"); a != nil {
				return a
			}
		}
		if a := findByExact(fmt.Sprintf("synack-%s-linux-%s", ver, spec.GOARCH)); a != nil {
			return a
		}
		if a := findBySuffix(".AppImage"); a != nil {
			return a
		}
	}
	return nil
}

// DownloadAndVerify downloads info.MatchedAsset into stagingDir, verifies its
// SHA-256 digest against SHA256SUMS.txt from the same release, removes temporary
// files on any failure, and returns the verified local file path.
func DownloadAndVerify(ctx context.Context, info ReleaseInfo, stagingDir string, onProgress func(downloaded, total int64)) (string, error) {
	if info.MatchedAsset == nil || info.MatchedAsset.DownloadURL == "" {
		return "", fmt.Errorf("未在 Release 中找到适配当前平台（%s/%s）的升级包", runtime.GOOS, runtime.GOARCH)
	}
	if strings.TrimSpace(info.ChecksumsURL) == "" {
		return "", fmt.Errorf("该 Release 缺少 SHA256SUMS.txt 校验文件，为安全起见已取消自动更新")
	}

	expectedHash, err := fetchExpectedSHA256(ctx, info.ChecksumsURL, info.MatchedAsset.Name)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return "", fmt.Errorf("创建更新暂存目录失败: %w", err)
	}
	// Clean any old leftover temp/package files before starting a fresh download.
	cleanupDirFiles(stagingDir)

	finalPath := filepath.Join(stagingDir, filepath.Base(info.MatchedAsset.Name))
	tmpPath := finalPath + ".update.tmp"
	_ = os.Remove(tmpPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.MatchedAsset.DownloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("SynAck/%s", version.AppVersion))

	// Allow generous download timeout (10 minutes) for larger mobile/desktop packages.
	client := newHTTPClient(10 * time.Minute)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载升级包失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载升级包失败: HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = info.MatchedAsset.Size
	}

	out, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("写入临时升级文件失败: %w", err)
	}

	hasher := sha256.New()
	buf := make([]byte, 64*1024)
	var downloaded int64
	var lastReport time.Time
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				_ = os.Remove(tmpPath)
				return "", fmt.Errorf("保存升级包数据失败: %w", werr)
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if onProgress != nil && (time.Since(lastReport) >= 120*time.Millisecond || rerr == io.EOF) {
				lastReport = time.Now()
				onProgress(downloaded, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = out.Close()
			_ = os.Remove(tmpPath)
			return "", fmt.Errorf("下载升级包中断: %w", rerr)
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotHash, expectedHash) {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("升级包 SHA-256 校验失败（已自动删除损坏文件）: 期望 %s，实际 %s", expectedHash, gotHash)
	}

	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("落盘升级包失败: %w", err)
	}
	if onProgress != nil {
		onProgress(downloaded, total)
	}
	return finalPath, nil
}

// ApplyUpdate applies a verified update package cleanly according to platform:
//   - Windows portable / CLI & Linux binary / AppImage: atomic rename-swap + relaunch
//   - Windows setup.exe: silent Inno Setup upgrade (/SILENT /CLOSEAPPLICATIONS /RESTARTAPPLICATIONS)
//   - Android APK / Linux .deb & .rpm: returns verified path for native installer handoff
func ApplyUpdate(verifiedPath string, spec TargetSpec) (ApplyResult, error) {
	lower := strings.ToLower(verifiedPath)

	// Android APK is handed off to the UI Android MediaStore + Package Installer bridge.
	if spec.GOOS == "android" || strings.HasSuffix(lower, ".apk") {
		return ApplyResult{
			FilePath:   verifiedPath,
			ActionHint: "升级包已通过 SHA-256 校验，正在唤起 Android 系统安装器完成覆盖升级。",
		}, nil
	}

	// Windows Inno Setup installer: run clean silent upgrade and exit current app.
	if spec.GOOS == "windows" && strings.HasSuffix(lower, "-setup.exe") {
		cmd := exec.Command(verifiedPath, "/SILENT", "/CLOSEAPPLICATIONS", "/RESTARTAPPLICATIONS")
		if err := cmd.Start(); err != nil {
			return ApplyResult{}, fmt.Errorf("启动安装程序失败: %w", err)
		}
		return ApplyResult{
			NeedRestart: true,
			Launched:    true,
			FilePath:    verifiedPath,
			ActionHint:  "已启动新版安装程序，应用即将退出并自动完成干净升级。",
		}, nil
	}

	// Linux .deb / .rpm packages require system package manager privileges.
	if strings.HasSuffix(lower, ".deb") {
		return ApplyResult{
			FilePath:   verifiedPath,
			ActionHint: fmt.Sprintf("升级包已校验通过并保存至 %s，请运行：sudo apt install -y %q", verifiedPath, verifiedPath),
		}, nil
	}
	if strings.HasSuffix(lower, ".rpm") {
		return ApplyResult{
			FilePath:   verifiedPath,
			ActionHint: fmt.Sprintf("升级包已校验通过并保存至 %s，请运行：sudo rpm -Uvh %q", verifiedPath, verifiedPath),
		}, nil
	}

	// Clean atomic self-replace for Windows portable/CLI, Linux AppImage, or single binary.
	targetExe, err := resolveSelfExecutable(spec)
	if err != nil {
		return ApplyResult{}, err
	}
	if err := replaceBinaryAtomically(targetExe, verifiedPath); err != nil {
		return ApplyResult{}, err
	}
	// Remove staging copy if replace copied it across volumes.
	_ = os.Remove(verifiedPath)

	// Relaunch the newly replaced binary cleanly (GUI or non-CLI restart).
	if !spec.IsCLI {
		args := filterRestartArgs(os.Args[1:])
		cmd := exec.Command(targetExe, args...)
		cmd.Dir = filepath.Dir(targetExe)
		if err := cmd.Start(); err != nil {
			return ApplyResult{
				NeedRestart: true,
				Launched:    false,
				FilePath:    targetExe,
				ActionHint:  "程序已替换为最新版本，请重新双击打开。",
			}, nil
		}
		return ApplyResult{
			NeedRestart: true,
			Launched:    true,
			FilePath:    targetExe,
			ActionHint:  "升级完成，正在重启到最新版本。",
		}, nil
	}

	return ApplyResult{
		NeedRestart: true,
		Launched:    false,
		FilePath:    targetExe,
		ActionHint:  "已干净替换为最新版本，下次运行即生效。",
	}, nil
}

// CleanupStaleUpdateFiles removes any leftover .old executable backup from a
// previous Windows/Linux self-replace and clears temporary files in stagingDir.
// Calling this once at startup guarantees clean, zero-residue updates.
func CleanupStaleUpdateFiles(stagingDir string) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		_ = os.Remove(exe + ".old")
		_ = os.Remove(exe + ".new")
	}
	if appImg := strings.TrimSpace(os.Getenv("APPIMAGE")); appImg != "" {
		_ = os.Remove(appImg + ".old")
		_ = os.Remove(appImg + ".new")
	}
	if stagingDir != "" {
		cleanupDirFiles(stagingDir)
		// Remove stagingDir itself if it is now empty so no empty junk dir remains.
		_ = os.Remove(stagingDir)
	}
}

func cleanupDirFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		// Clean temp files, Windows installers/exes, and APKs after restart; keep
		// .deb/.rpm only if they are less than 24h old in case user hasn't run apt/rpm yet.
		if strings.HasSuffix(name, ".deb") || strings.HasSuffix(name, ".rpm") {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) < 24*time.Hour {
				continue
			}
		}
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

func resolveSelfExecutable(spec TargetSpec) (string, error) {
	if spec.AppImage != "" {
		return spec.AppImage, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("无法定位当前程序路径: %w", err)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// replaceBinaryAtomically replaces targetExe with newFile cleanly, backing up
// targetExe to targetExe.old first and rolling back if replacement fails.
func replaceBinaryAtomically(targetExe, newFile string) error {
	stageNextToExe := targetExe + ".new"
	_ = os.Remove(stageNextToExe)

	// Place the new binary in the same directory so os.Rename is atomic on the same volume.
	if err := os.Rename(newFile, stageNextToExe); err != nil {
		if cerr := copyFile(newFile, stageNextToExe, 0o755); cerr != nil {
			return fmt.Errorf("无法将升级包写入程序目录（可能缺少写权限）: %w", cerr)
		}
	}
	_ = os.Chmod(stageNextToExe, 0o755)

	backupExe := targetExe + ".old"
	_ = os.Remove(backupExe)

	if err := os.Rename(targetExe, backupExe); err != nil {
		_ = os.Remove(stageNextToExe)
		return fmt.Errorf("无法替换正在运行的程序文件: %w", err)
	}
	if err := os.Rename(stageNextToExe, targetExe); err != nil {
		// Roll back so the original binary is never lost.
		_ = os.Rename(backupExe, targetExe)
		_ = os.Remove(stageNextToExe)
		return fmt.Errorf("写入新版程序失败（已自动回滚）: %w", err)
	}
	// On Unix we can unlink the old backup immediately; on Windows it stays locked
	// until the old process exits and CleanupStaleUpdateFiles removes it on startup.
	if runtime.GOOS != "windows" {
		_ = os.Remove(backupExe)
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func filterRestartArgs(args []string) []string {
	out := make([]string, 0, len(args))
	skipNext := false
	for _, a := range args {
		if skipNext {
			skipNext = false
			continue
		}
		if a == "-mem-probe" || a == "--mem-probe" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(a, "-mem-probe=") || strings.HasPrefix(a, "--mem-probe=") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func fetchExpectedSHA256(ctx context.Context, checksumsURL, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", fmt.Sprintf("SynAck/%s", version.AppVersion))

	client := newHTTPClient(15 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("获取 SHA256SUMS.txt 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取 SHA256SUMS.txt 失败: HTTP %d", resp.StatusCode)
	}

	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hashHex := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[len(fields)-1]), "*")
		if strings.EqualFold(name, assetName) && len(hashHex) == 64 {
			return hashHex, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("读取 SHA256SUMS.txt 失败: %w", err)
	}
	return "", fmt.Errorf("SHA256SUMS.txt 中未找到 %s 的校验值，已中止更新", assetName)
}

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func compareSemVer(a, b string) int {
	va, errA := version.ParseSemVer(a)
	vb, errB := version.ParseSemVer(b)
	if errA != nil || errB != nil {
		if a == b {
			return 0
		}
		if a > b {
			return 1
		}
		return -1
	}
	if va.Major != vb.Major {
		if va.Major > vb.Major {
			return 1
		}
		return -1
	}
	if va.Minor != vb.Minor {
		if va.Minor > vb.Minor {
			return 1
		}
		return -1
	}
	if va.Patch != vb.Patch {
		if va.Patch > vb.Patch {
			return 1
		}
		return -1
	}
	return 0
}
