package midi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"midi-dashboard/internal/platform"
)

// LicenseItem represents a single third-party library or component license entry.
type LicenseItem struct {
	Name    string `json:"name"`
	Note    string `json:"note,omitempty"`
	License string `json:"license"`
}

// LicenseGroup groups open-source license entries by category.
type LicenseGroup struct {
	Category string        `json:"category"`
	Items    []LicenseItem `json:"items"`
}

// LicensesResponse is returned by GET /api/system/licenses.
type LicensesResponse struct {
	Filename string         `json:"filename"`
	Groups   []LicenseGroup `json:"groups"`
	FullText string         `json:"full_text"`
}

func defaultLicenseGroups() []LicenseGroup {
	return []LicenseGroup{
		{
			Category: "신디사이저 & MIDI 엔진",
			Items: []LicenseItem{
				{Name: "Munt (mt32emu / mt32d)", Note: "Roland MT-32 / CM-32L 에뮬레이터", License: "LGPL-2.1+ / GPL-3.0+"},
				{Name: "FluidSynth", Note: "SoundFont 소프트웨어 신디사이저", License: "LGPL-2.1-or-later"},
				{Name: "bento_ttymidi", Note: "UART 5핀 DIN-MIDI 브리지", License: "MIT"},
				{Name: "PipeWire / WirePlumber", Note: "저지연 오디오 라우팅 서버", License: "MIT"},
				{Name: "ALSA Utils (aconnect / aplaymidi / aseqdump)", Note: "ALSA 시퀀서 유틸리티", License: "GPL-2.0-or-later"},
				{Name: "FluidR3 GM/GS SoundFont", Note: "기본 내장 General MIDI 사운드폰트", License: "MIT"},
			},
		},
		{
			Category: "HAT OLED & GPIO 패널 (Python)",
			Items: []LicenseItem{
				{Name: "Pillow (PIL)", Note: "OLED 프레임버퍼 렌더링", License: "MIT-CMU"},
				{Name: "gpiozero", Note: "버튼 및 로터리 엔코더 제어", License: "BSD-3-Clause"},
				{Name: "smbus2 / lgpio", Note: "I2C 및 Raspberry Pi GPIO 백엔드", License: "MIT / Unlicense"},
			},
		},
		{
			Category: "Go 백엔드 (midi-dashboard)",
			Items: []LicenseItem{
				{Name: "Go Standard Library", Note: "외부 Go 모듈 의존성 없음 (stdlib-only)", License: "BSD-3-Clause"},
			},
		},
		{
			Category: "프론트엔드 라이브러리 (CDN)",
			Items: []LicenseItem{
				{Name: "Vue.js", Note: "v3.5.13", License: "MIT"},
				{Name: "Tailwind CSS", Note: "Play CDN", License: "MIT"},
				{Name: "Lucide Icons", Note: "v0.469.0", License: "ISC"},
			},
		},
	}
}

func formatLicenseSummaryText(groups []LicenseGroup) string {
	var b strings.Builder
	b.WriteString("# Third-Party Licenses\n\n")
	b.WriteString("mt32-pipewire 및 Midi Dashboard에 사용된 주요 오픈소스 구성 요소 목록입니다.\n")
	for _, g := range groups {
		b.WriteString("\n## ")
		b.WriteString(g.Category)
		b.WriteString("\n")
		for _, item := range g.Items {
			b.WriteString("- ")
			b.WriteString(item.Name)
			if item.Note != "" {
				b.WriteString(" — ")
				b.WriteString(item.Note)
			}
			b.WriteString(" (")
			b.WriteString(item.License)
			b.WriteString(")\n")
		}
	}
	return b.String()
}

// GetLicenses returns structured open-source license notices and full text.
func (m *Manager) GetLicenses() LicensesResponse {
	groups := defaultLicenseGroups()
	fullText := ""
	for _, cand := range []string{
		"THIRD_PARTY_LICENSES.md",
		"/srv/mt32-pipewire/THIRD_PARTY_LICENSES.md",
	} {
		if data, err := os.ReadFile(cand); err == nil && len(bytes.TrimSpace(data)) > 0 {
			fullText = string(data)
			break
		}
	}
	if fullText == "" {
		fullText = formatLicenseSummaryText(groups)
	}
	return LicensesResponse{
		Filename: "THIRD_PARTY_LICENSES.md",
		Groups:   groups,
		FullText: fullText,
	}
}

// PowerAction triggers a host reboot or shutdown (mocked in mock mode).
func (m *Manager) PowerAction(ctx context.Context, action string) (string, error) {
	if action != "reboot" && action != "shutdown" {
		return "", platform.ErrBadRequest("지원하지 않는 전원 동작입니다: " + action)
	}
	if m.cfg.MockMode {
		if action == "reboot" {
			return "Mock 모드: 시스템 재부팅이 요청되었습니다.", nil
		}
		return "Mock 모드: 시스템 종료가 요청되었습니다.", nil
	}

	var sudoCmd, fallbackCmd string
	if action == "reboot" {
		sudoCmd = "reboot"
		fallbackCmd = "reboot"
	} else {
		sudoCmd = "poweroff"
		fallbackCmd = "poweroff"
	}

	if _, stderr, err := m.runner.Run(ctx, "sudo", "-n", sudoCmd); err == nil {
		if action == "reboot" {
			return "시스템 재부팅을 시작합니다...", nil
		}
		return "시스템 종료를 시작합니다...", nil
	} else {
		if _, _, err2 := m.runner.Run(ctx, "systemctl", fallbackCmd); err2 == nil {
			if action == "reboot" {
				return "시스템 재부팅을 시작합니다...", nil
			}
			return "시스템 종료를 시작합니다...", nil
		}
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return "", &platform.AppError{Status: http.StatusForbidden, Detail: "전원 제어 권한이 없습니다 (NOPASSWD sudo 또는 polkit 설정 필요): " + msg}
	}
}

// CheckPortAvailable verifies that host:port can be bound.
func CheckPortAvailable(host string, port int) error {
	bindHost := strings.TrimSpace(host)
	if bindHost == "" {
		bindHost = "0.0.0.0"
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", bindHost, port))
	if err != nil {
		return platform.ErrConflict(fmt.Sprintf("포트 %d은(는) 이미 다른 서비스에서 사용 중입니다.", port))
	}
	_ = ln.Close()
	return nil
}

func updateEnvPortContent(existing string, newPort int) string {
	targetLine := fmt.Sprintf("MIDI_DASHBOARD_PORT=%d", newPort)
	if strings.TrimSpace(existing) == "" {
		return targetLine + "\n"
	}
	lines := strings.Split(strings.ReplaceAll(existing, "\r\n", "\n"), "\n")
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "MIDI_DASHBOARD_PORT=") {
			lines[i] = targetLine
			replaced = true
		}
	}
	if !replaced {
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = append(lines[:len(lines)-1], targetLine, "")
		} else {
			lines = append(lines, targetLine, "")
		}
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

func writePortEnvFile(path string, newPort int) error {
	if strings.TrimSpace(path) == "" {
		return platform.ErrInternal("포트 설정 파일 경로(UserWebEnvPath)가 비어 있습니다.")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return platform.ErrInternal("설정 디렉터리를 생성할 수 없습니다: " + err.Error())
	}
	existing := ""
	if raw, err := os.ReadFile(path); err == nil {
		existing = string(raw)
	}
	updated := updateEnvPortContent(existing, newPort)
	if _, err := platform.WriteFileAtomic(path, strings.NewReader(updated), 0o644, 64<<10); err != nil {
		return platform.ErrInternal("포트 설정 파일을 저장할 수 없습니다: " + err.Error())
	}
	return nil
}

// ChangePort validates, checks conflict, persists MIDI_DASHBOARD_PORT, and updates in-memory port.
func (m *Manager) ChangePort(_ context.Context, newPort int) (changed bool, err error) {
	if newPort < 1024 || newPort > 65535 {
		return false, platform.ErrBadRequest("포트 번호는 1024~65535 사이여야 합니다.")
	}

	m.mu.Lock()
	curPort := m.cfg.Port
	if curPort <= 0 {
		curPort = 8080
	}
	host := m.cfg.Host
	envPath := m.cfg.UserWebEnvPath
	isMock := m.cfg.MockMode
	m.mu.Unlock()

	if newPort == curPort {
		return false, nil
	}

	if !isMock {
		if err := CheckPortAvailable(host, newPort); err != nil {
			return false, err
		}
		if err := writePortEnvFile(envPath, newPort); err != nil {
			return false, err
		}
	}

	m.mu.Lock()
	m.cfg.Port = newPort
	m.mu.Unlock()
	return true, nil
}

// ScheduleSelfRestart restarts midi-dashboard.service shortly after HTTP response flush.
func (m *Manager) ScheduleSelfRestart() {
	time.Sleep(400 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _, _ = m.runner.Run(ctx, "systemctl", "--user", "restart", "midi-dashboard.service")
}

var (
	rePortFlag    = regexp.MustCompile(`--port(?:=|\s+)([0-9]+)`)
	reEnvPort     = regexp.MustCompile(`(?m)^[ \t]*(?:MUSIC_DASHBOARD_PORT|APP_PORT|PORT)=([0-9]+)[ \t]*$`)
	reNginxListen = regexp.MustCompile(`(?i)^\s*listen\s+(?:\[[^\]]+\]:|[0-9.]+:)?([0-9]+)\b`)
	reSSLocalPort = regexp.MustCompile(`:([0-9]+)$`)
)

func parseNginxListenPort(conf string) int {
	for _, raw := range strings.Split(conf, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := reNginxListen.FindStringSubmatch(line); len(m) >= 2 {
			if p, err := strconv.Atoi(m[1]); err == nil && p > 0 && p <= 65535 {
				return p
			}
		}
	}
	return 0
}

func parseListeningPortsForPID(ssOut string, pid string) []int {
	needle := ""
	if strings.TrimSpace(pid) != "" && strings.TrimSpace(pid) != "0" {
		needle = "pid=" + strings.TrimSpace(pid) + ","
	}
	seen := make(map[int]struct{})
	var ports []int
	for _, line := range strings.Split(ssOut, "\n") {
		if needle != "" {
			if !strings.Contains(line, needle) && !strings.Contains(line, "pid="+strings.TrimSpace(pid)+")") {
				continue
			}
		} else if !strings.Contains(line, `"music-dashboard"`) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		if m := reSSLocalPort.FindStringSubmatch(fields[3]); len(m) >= 2 {
			if p, err := strconv.Atoi(m[1]); err == nil && p > 0 && p <= 65535 {
				if _, exists := seen[p]; !exists {
					seen[p] = struct{}{}
					ports = append(ports, p)
				}
			}
		}
	}
	return ports
}

// RuntimeWebInfo is written to $XDG_RUNTIME_DIR/mt32-pipewire/web.json for zero-cost peer discovery.
type RuntimeWebInfo struct {
	Port      int `json:"port"`
	NginxPort int `json:"nginx_port,omitempty"`
	PID       int `json:"pid"`
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func readRuntimeWebInfo(path string) (RuntimeWebInfo, bool) {
	if strings.TrimSpace(path) == "" {
		return RuntimeWebInfo{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return RuntimeWebInfo{}, false
	}
	var info RuntimeWebInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return RuntimeWebInfo{}, false
	}
	if info.Port <= 0 || info.Port > 65535 || !isProcessAlive(info.PID) {
		return RuntimeWebInfo{}, false
	}
	return info, true
}

// PublishRuntimeInfo writes $XDG_RUNTIME_DIR/mt32-pipewire/web.json best-effort.
// Safe no-op when running in mock mode or on standalone hosts without XDG_RUNTIME_DIR.
func (m *Manager) PublishRuntimeInfo(ctx context.Context) {
	if m.cfg.MockMode || strings.TrimSpace(m.cfg.RuntimeInfoPath) == "" {
		return
	}
	m.mu.Lock()
	appPort := m.cfg.Port
	m.mu.Unlock()
	if appPort <= 0 {
		appPort = 8080
	}

	nginxPort := 0
	if _, _, err := m.runner.Run(ctx, "systemctl", "is-active", "--quiet", "nginx"); err == nil {
		if raw, err := os.ReadFile("/etc/nginx/sites-enabled/midi-dashboard"); err == nil {
			conf := string(raw)
			if strings.Contains(conf, "server_name _") || strings.Contains(conf, "default_server") {
				nginxPort = parseNginxListenPort(conf)
			}
		}
	}

	info := RuntimeWebInfo{
		Port:      appPort,
		NginxPort: nginxPort,
		PID:       os.Getpid(),
	}
	data, err := json.Marshal(info)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.cfg.RuntimeInfoPath), 0o755); err != nil {
		m.logger.Debug("runtime info mkdir skipped", "error", err)
		return
	}
	if _, err := platform.WriteFileAtomic(m.cfg.RuntimeInfoPath, bytes.NewReader(append(data, '\n')), 0o644, 4<<10); err != nil {
		m.logger.Debug("runtime info write skipped", "error", err)
	}
}

// ClearRuntimeInfo removes the runtime presence file on graceful shutdown.
func (m *Manager) ClearRuntimeInfo() {
	if m.cfg.MockMode || strings.TrimSpace(m.cfg.RuntimeInfoPath) == "" {
		return
	}
	_ = os.Remove(m.cfg.RuntimeInfoPath)
}

// DetectMusicDashboard reports whether music-dashboard is active on the same host and its live accessible port.
func (m *Manager) DetectMusicDashboard(ctx context.Context) (bool, int) {
	if m.cfg.MockMode {
		return false, 0
	}

	// Fast path: zero-subprocess runtime presence file published by music-dashboard.
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		if info, ok := readRuntimeWebInfo(filepath.Join(xdg, "music-dashboard", "web.json")); ok {
			if info.NginxPort > 0 {
				return true, info.NginxPort
			}
			return true, info.Port
		}
	}

	m.musicDashMu.Lock()
	if m.musicDashChecked && (m.musicDashActive || time.Since(m.startedAt) >= 30*time.Second) {
		active, port := m.musicDashActive, m.musicDashPort
		m.musicDashMu.Unlock()
		return active, port
	}
	m.musicDashMu.Unlock()

	active := false
	isUserUnit := false
	if _, _, err := m.runner.Run(ctx, "systemctl", "--user", "is-active", "--quiet", "music-dashboard.service"); err == nil {
		active = true
		isUserUnit = true
	} else if _, _, err := m.runner.Run(ctx, "systemctl", "is-active", "--quiet", "music-dashboard.service"); err == nil {
		active = true
	}

	port := 0
	if active {
		if _, _, err := m.runner.Run(ctx, "systemctl", "is-active", "--quiet", "nginx"); err == nil {
			if raw, err := os.ReadFile("/etc/nginx/sites-enabled/music-dashboard"); err == nil {
				port = parseNginxListenPort(string(raw))
			}
		}

		if port == 0 {
			unitPort := 0
			var catOut, pidOut string
			var catErr error
			if isUserUnit {
				pidOut, _, _ = m.runner.Run(ctx, "systemctl", "--user", "show", "-p", "MainPID", "--value", "music-dashboard.service")
				catOut, _, catErr = m.runner.Run(ctx, "systemctl", "--user", "cat", "music-dashboard.service")
			} else {
				pidOut, _, _ = m.runner.Run(ctx, "systemctl", "show", "-p", "MainPID", "--value", "music-dashboard.service")
				catOut, _, catErr = m.runner.Run(ctx, "systemctl", "cat", "music-dashboard.service")
			}
			if catErr == nil {
				if match := rePortFlag.FindStringSubmatch(catOut); len(match) >= 2 {
					if p, err := strconv.Atoi(match[1]); err == nil && p > 0 && p <= 65535 {
						unitPort = p
					}
				} else if match := reEnvPort.FindStringSubmatch(catOut); len(match) >= 2 {
					if p, err := strconv.Atoi(match[1]); err == nil && p > 0 && p <= 65535 {
						unitPort = p
					}
				}
			}

			if ssOut, _, err := m.runner.Run(ctx, "ss", "-tlnp"); err == nil {
				livePorts := parseListeningPortsForPID(ssOut, strings.TrimSpace(pidOut))
				if len(livePorts) == 1 {
					port = livePorts[0]
				} else if len(livePorts) > 1 {
					for _, lp := range livePorts {
						if unitPort > 0 && lp == unitPort {
							port = lp
							break
						}
					}
					if port == 0 {
						for _, lp := range livePorts {
							if lp != 8100 {
								port = lp
								break
							}
						}
					}
					if port == 0 {
						port = livePorts[0]
					}
				}
			}

			if port == 0 {
				if unitPort > 0 {
					port = unitPort
				} else {
					port = 8000
				}
			}
		}
	}

	m.musicDashMu.Lock()
	m.musicDashActive = active
	m.musicDashPort = port
	m.musicDashChecked = true
	m.musicDashMu.Unlock()
	return active, port
}
