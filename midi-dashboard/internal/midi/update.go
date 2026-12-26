package midi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"midi-dashboard/internal/config"
	"midi-dashboard/internal/platform"
)

const (
	updateCacheTTL  = 15 * time.Minute
	maxReleaseNotes = 4000
	maxLogTailLines = 30
)

// UpdateInfo describes the local vs. latest GitHub Release state.
type UpdateInfo struct {
	CurrentVersion    string   `json:"current_version"`
	LatestVersion     string   `json:"latest_version,omitempty"`
	LatestTag         string   `json:"latest_tag,omitempty"`
	UpdateAvailable   bool     `json:"update_available"`
	Supported         bool     `json:"supported"`
	Arch              string   `json:"arch"`
	InstalledPackages []string `json:"installed_packages"`
	CanApply          bool     `json:"can_apply"`
	ReleaseURL        string   `json:"release_url,omitempty"`
	ReleaseNotes      string   `json:"release_notes,omitempty"`
	PublishedAt       string   `json:"published_at,omitempty"`
	CheckedAt         int64    `json:"checked_at"`
	Repo              string   `json:"repo"`
	Error             string   `json:"error,omitempty"`
}

// UpdateJobStatus describes the live status of a background update run.
type UpdateJobStatus struct {
	State          string `json:"state"`
	CurrentVersion string `json:"current_version,omitempty"`
	TargetVersion  string `json:"target_version,omitempty"`
	Message        string `json:"message,omitempty"`
	UpdatedAt      string `json:"updated_at,omitempty"`
	LogTail        string `json:"log_tail,omitempty"`
}

// UpdateResponse is returned by GET /api/system/update.
type UpdateResponse struct {
	Info UpdateInfo      `json:"info"`
	Job  UpdateJobStatus `json:"job"`
}

type githubReleasePayload struct {
	TagName     string `json:"tag_name"`
	HTMLURL     string `json:"html_url"`
	Body        string `json:"body"`
	PublishedAt string `json:"published_at"`
}

func normalizeVersion(raw string) (nums [3]int, prerelease string, ok bool) {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return nums, "", false
	}
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		prerelease = v[idx+1:]
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return nums, "", false
	}
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return nums, "", false
		}
		nums[i] = n
	}
	return nums, prerelease, true
}

// compareSemver returns 1 if a > b, -1 if a < b, and 0 if equal (or invalid).
func compareSemver(a, b string) int {
	na, pa, oka := normalizeVersion(a)
	nb, pb, okb := normalizeVersion(b)
	if !oka || !okb {
		return 0
	}
	for i := 0; i < 3; i++ {
		if na[i] > nb[i] {
			return 1
		}
		if na[i] < nb[i] {
			return -1
		}
	}
	// Release version is greater than prerelease of same numeric core.
	if pa == "" && pb != "" {
		return 1
	}
	if pa != "" && pb == "" {
		return -1
	}
	if pa > pb {
		return 1
	}
	if pa < pb {
		return -1
	}
	return 0
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "\n…"
}

func readLogTail(path string, maxLines int) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	// Trim trailing blank lines.
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}

func (m *Manager) detectLocalPackageInfo(ctx context.Context) (version, arch string, installed []string) {
	version = config.AppVersion
	if out, _, err := m.runner.Run(ctx, "dpkg-query", "-W", "-f=${Version}\n", "mt32-pipewire-core"); err == nil {
		if v := strings.TrimSpace(out); v != "" {
			version = v
		}
	}

	arch = runtime.GOARCH
	if out, _, err := m.runner.Run(ctx, "dpkg", "--print-architecture"); err == nil {
		if a := strings.TrimSpace(out); a != "" {
			arch = a
		}
	}

	for _, pkg := range []string{"mt32-pipewire-core", "mt32-pipewire-hat", "mt32-pipewire-web"} {
		if out, _, err := m.runner.Run(ctx, "dpkg-query", "-W", "-f=${Status}\n", pkg); err == nil {
			if strings.Contains(out, "install ok installed") {
				installed = append(installed, pkg)
			}
		}
	}
	if installed == nil {
		installed = []string{}
	}
	return version, arch, installed
}

func (m *Manager) canApplyUpdate(ctx context.Context, supported bool) bool {
	if !supported {
		return false
	}
	script := strings.TrimSpace(m.cfg.UpdateScriptBin)
	if script == "" {
		return false
	}
	if _, err := os.Stat(script); err != nil {
		return false
	}
	_, _, err := m.runner.Run(ctx, "sudo", "-n", "-l", script, "--apply-bg")
	return err == nil
}

// CheckUpdate returns current vs. latest GitHub Release info, using a 15-minute cache for successes.
func (m *Manager) CheckUpdate(ctx context.Context, force bool) UpdateInfo {
	repo := strings.TrimSpace(m.cfg.UpdateRepo)
	if repo == "" {
		repo = "zejykim/mt32-pipewire"
	}

	if m.cfg.MockMode {
		return UpdateInfo{
			CurrentVersion:    config.AppVersion,
			LatestVersion:     "1.2.0",
			LatestTag:         "v1.2.0",
			UpdateAvailable:   true,
			Supported:         true,
			Arch:              "arm64",
			InstalledPackages: []string{"mt32-pipewire-core", "mt32-pipewire-hat", "mt32-pipewire-web"},
			CanApply:          true,
			ReleaseURL:        fmt.Sprintf("https://github.com/%s/releases/tag/v1.2.0", repo),
			ReleaseNotes:      "Mock 릴리즈 노트: GitHub 자동 업데이트 테스트",
			CheckedAt:         time.Now().Unix(),
			Repo:              repo,
		}
	}

	m.updateMu.Lock()
	if !force && m.updateCache != nil && time.Since(m.updateCachedAt) < updateCacheTTL {
		cached := *m.updateCache
		m.updateMu.Unlock()
		return cached
	}
	m.updateMu.Unlock()

	curVer, arch, installed := m.detectLocalPackageInfo(ctx)
	supported := arch == "amd64" || arch == "arm64"
	canApply := m.canApplyUpdate(ctx, supported)

	info := UpdateInfo{
		CurrentVersion:    curVer,
		Supported:         supported,
		Arch:              arch,
		InstalledPackages: installed,
		CanApply:          canApply,
		CheckedAt:         time.Now().Unix(),
		Repo:              repo,
	}

	apiBase := strings.TrimRight(strings.TrimSpace(m.cfg.GitHubAPIBase), "/")
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	url := fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, repo)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		info.Error = "업데이트 확인 요청을 생성할 수 없습니다: " + err.Error()
		return info
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mt32-pipewire-dashboard/"+config.AppVersion)

	client := m.httpClient
	if client == nil {
		client = &http.Client{Timeout: 6 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		info.Error = "GitHub Releases에 연결할 수 없습니다 (오프라인 또는 네트워크 오류)."
		return info
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		info.Error = fmt.Sprintf("GitHub Releases API 응답 오류 (HTTP %d)", resp.StatusCode)
		return info
	}

	var payload githubReleasePayload
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		info.Error = "GitHub Releases 응답을 해석할 수 없습니다."
		return info
	}
	tag := strings.TrimSpace(payload.TagName)
	latestVer := strings.TrimPrefix(tag, "v")
	if _, _, ok := normalizeVersion(latestVer); !ok {
		info.Error = "릴리즈 버전 형식이 올바르지 않습니다: " + tag
		return info
	}

	info.LatestTag = tag
	info.LatestVersion = latestVer
	info.ReleaseURL = strings.TrimSpace(payload.HTMLURL)
	info.ReleaseNotes = truncateRunes(strings.TrimSpace(payload.Body), maxReleaseNotes)
	info.PublishedAt = strings.TrimSpace(payload.PublishedAt)
	info.UpdateAvailable = compareSemver(latestVer, curVer) > 0

	m.updateMu.Lock()
	copyInfo := info
	m.updateCache = &copyInfo
	m.updateCachedAt = time.Now()
	m.updateMu.Unlock()

	return info
}

// GetUpdateJobStatus returns the latest background updater job status and log tail.
func (m *Manager) GetUpdateJobStatus() UpdateJobStatus {
	if m.cfg.MockMode {
		m.updateMu.Lock()
		defer m.updateMu.Unlock()
		if m.mockUpdateJob.State == "" {
			return UpdateJobStatus{State: "idle"}
		}
		return m.mockUpdateJob
	}

	path := strings.TrimSpace(m.cfg.UpdateStatusPath)
	if path == "" {
		return UpdateJobStatus{State: "idle"}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return UpdateJobStatus{State: "idle"}
	}
	var job UpdateJobStatus
	if err := json.Unmarshal(raw, &job); err != nil || strings.TrimSpace(job.State) == "" {
		return UpdateJobStatus{State: "idle"}
	}
	if job.State != "idle" {
		job.LogTail = readLogTail(m.cfg.UpdateLogPath, maxLogTailLines)
	}
	return job
}

// StartUpdate triggers the detached background update script via restricted sudoers rule.
func (m *Manager) StartUpdate(ctx context.Context) (UpdateJobStatus, error) {
	if m.cfg.MockMode {
		m.updateMu.Lock()
		m.mockUpdateJob = UpdateJobStatus{
			State:          "completed",
			CurrentVersion: "1.2.0",
			TargetVersion:  "1.2.0",
			Message:        "Mock 모드: v1.2.0 업데이트가 완료되었습니다.",
			UpdatedAt:      time.Now().UTC().Format(time.RFC3339),
			LogTail:        "[mock] SHA-256 verified\n[mock] apt-get install complete",
		}
		job := m.mockUpdateJob
		m.updateMu.Unlock()
		return job, nil
	}

	if m.GetUpdateJobStatus().State == "running" {
		return UpdateJobStatus{}, platform.ErrConflict("이미 업데이트가 진행 중입니다.")
	}

	_, arch, _ := m.detectLocalPackageInfo(ctx)
	if arch != "amd64" && arch != "arm64" {
		return UpdateJobStatus{}, platform.ErrBadRequest(fmt.Sprintf("지원하지 않는 아키텍처입니다(%s). 소스에서 직접 빌드해 주세요.", arch))
	}

	script := strings.TrimSpace(m.cfg.UpdateScriptBin)
	if script == "" {
		return UpdateJobStatus{}, platform.ErrInternal("업데이트 스크립트 경로가 설정되지 않았습니다.")
	}

	if _, stderr, err := m.runner.Run(ctx, "sudo", "-n", script, "--apply-bg"); err != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return UpdateJobStatus{}, &platform.AppError{
			Status: http.StatusForbidden,
			Detail: "자동 업데이트 권한이 없거나 시작에 실패했습니다 (터미널에서 'sudo midi-ctl update' 실행 가능): " + msg,
		}
	}

	m.updateMu.Lock()
	m.updateCache = nil
	m.updateMu.Unlock()

	job := m.GetUpdateJobStatus()
	if job.State == "idle" {
		job.State = "running"
		job.Message = "백그라운드 업데이트를 시작하는 중..."
	}
	return job, nil
}
