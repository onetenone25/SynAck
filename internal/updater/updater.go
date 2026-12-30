package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"synack/internal/version"
)

// DefaultReleasesURL is the GitHub Releases API endpoint queried ONLY when the
// user explicitly clicks "检查更新" (Hard Constraint #7 & Section 13).
const DefaultReleasesURL = "https://api.github.com/repos/synack-transfer/synack/releases/latest"

// ReleaseInfo holds parsed latest-release metadata returned to the user.
type ReleaseInfo struct {
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	HasUpdate      bool   `json:"has_update"`
	ReleaseNotes   string `json:"release_notes"`
	DownloadURL    string `json:"download_url"`
	PublishedAt    string `json:"published_at"`
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
}

// CheckForUpdate queries apiURL (defaults to DefaultReleasesURL) ON DEMAND ONLY.
// Never downloads or installs anything automatically (Section 13).
func CheckForUpdate(ctx context.Context, apiURL string) (ReleaseInfo, error) {
	if apiURL == "" {
		apiURL = DefaultReleasesURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return ReleaseInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", fmt.Sprintf("SynAck/%s", version.AppVersion))

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ReleaseInfo{}, fmt.Errorf("检查更新失败（无法访问发布服务器）: %w", err)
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
	return ReleaseInfo{
		CurrentVersion: version.AppVersion,
		LatestVersion:  rel.TagName,
		HasUpdate:      hasUpdate,
		ReleaseNotes:   rel.Body,
		DownloadURL:    rel.HTMLURL,
		PublishedAt:    rel.PublishedAt,
	}, nil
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
