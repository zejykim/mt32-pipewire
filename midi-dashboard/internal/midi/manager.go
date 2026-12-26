package midi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"midi-dashboard/internal/config"
	"midi-dashboard/internal/platform"
)

const (
	MaxSF2UploadBytes  int64 = 512 << 20 // 512 MiB
	MaxCFGUploadBytes  int64 = 64 << 10  // 64 KiB
	MaxROMUploadBytes  int64 = 16 << 20  // 16 MiB
	MaxMidiUploadBytes int64 = 16 << 20  // 16 MiB
	minROMHashBytes    int64 = 32 << 10  // 32 KiB
	maxROMHashBytes    int64 = 4 << 20   // 4 MiB
)

// Status reflects the JSON returned by `midi-ctl status --json`.
type Status struct {
	Engine            string `json:"engine"`
	SoundFont         string `json:"soundfont"`
	Volume            int    `json:"volume"`
	Muted             bool   `json:"muted"`
	Sink              string `json:"sink"`
	IP                string `json:"ip"`
	ROMsReady         bool   `json:"roms_ready"`
	ROMSet            string `json:"rom_set,omitempty"`
	ROMSetLabel       string `json:"rom_set_label,omitempty"`
	MIDIEnabled       bool   `json:"midi_enabled"`
	LastEngine        string `json:"last_engine"`
	AutoConnect       bool   `json:"auto_connect"`
	PanelInstalled    bool   `json:"panel_installed"`
	PanelEnabled      bool   `json:"panel_enabled"`
	PanelActive       bool   `json:"panel_active"`
	UARTInstalled     bool   `json:"uart_installed"`
	UARTEnabled       bool   `json:"uart_enabled"`
	UARTActive        bool   `json:"uart_active"`
	UARTDevicePresent bool   `json:"uart_device_present"`
}

// Sink represents a PipeWire audio output sink.
type Sink struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

// AssetFile represents a SoundFont or ROM file on disk.
type AssetFile struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	Active    bool   `json:"active,omitempty"`
	ROMType   string `json:"rom_type,omitempty"`
	HasCFG    bool   `json:"has_cfg,omitempty"`
	CFGName   string `json:"cfg_name,omitempty"`
}

// MidiPort represents an ALSA sequencer port.
type MidiPort struct {
	Client int    `json:"client"`
	Port   int    `json:"port"`
	Name   string `json:"name"`
}

// MidiPorts holds ALSA MIDI inputs and outputs.
type MidiPorts struct {
	Inputs  []MidiPort `json:"inputs"`
	Outputs []MidiPort `json:"outputs"`
}

// ROMSet represents a selectable MT-32 / CM-32L ROM pair.
type ROMSet struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Short   string `json:"short"`
	Control string `json:"control"`
	PCM     string `json:"pcm"`
	Active  bool   `json:"active"`
}

// PlaybackState describes active MIDI file playback.
type PlaybackState struct {
	Playing   bool   `json:"playing"`
	File      string `json:"file,omitempty"`
	Port      string `json:"port,omitempty"`
	StartedAt int64  `json:"started_at,omitempty"`
}

// DashboardSnapshot is the aggregated response for GET /api/status.
type DashboardSnapshot struct {
	Status               Status            `json:"status"`
	Sinks                []Sink            `json:"sinks"`
	SF2Files             []AssetFile       `json:"sf2_files"`
	ROMFiles             []AssetFile       `json:"rom_files"`
	ROMSets              []ROMSet          `json:"rom_sets"`
	MidiFiles            []AssetFile       `json:"midi_files"`
	Playback             PlaybackState     `json:"playback"`
	MidiPorts            MidiPorts         `json:"midi_ports"`
	HatConfig            map[string]string `json:"hat_config"`
	AppVersion           string            `json:"app_version"`
	AppPort              int               `json:"app_port"`
	Hostname             string            `json:"hostname"`
	MockMode             bool              `json:"mock_mode"`
	MusicDashboardActive bool              `json:"music_dashboard_active"`
	MusicDashboardPort   int               `json:"music_dashboard_port,omitempty"`
}

type mockState struct {
	status    Status
	sinks     []Sink
	sf2Files  []AssetFile
	romFiles  []AssetFile
	romSets   []ROMSet
	midiFiles []AssetFile
	playback  PlaybackState
	midiPorts MidiPorts
	hatConfig map[string]string
	lastPanel bool
	lastUART  bool
}

// Manager coordinates midi-ctl execution, asset file management, and mock state.
type Manager struct {
	cfg    config.Config
	runner platform.CmdRunner
	logger *slog.Logger
	auth   *platform.AuthManager

	mu   sync.Mutex
	mock *mockState

	playMu   sync.Mutex
	playback PlaybackState
	playCmd  *exec.Cmd
	playGen  uint64

	musicDashMu      sync.Mutex
	startedAt        time.Time
	musicDashChecked bool
	musicDashActive  bool
	musicDashPort    int

	httpClient     *http.Client
	updateMu       sync.Mutex
	updateCache    *UpdateInfo
	updateCachedAt time.Time
	mockUpdateJob  UpdateJobStatus
}

// NewManager constructs a MIDI Manager.
func NewManager(cfg config.Config, runner platform.CmdRunner, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	m := &Manager{
		cfg:        cfg,
		runner:     runner,
		logger:     logger,
		auth:       platform.NewAuthManager(cfg.ConfigDir),
		startedAt:  time.Now(),
		httpClient: &http.Client{Timeout: 6 * time.Second},
	}
	if cfg.MockMode {
		m.mock = defaultMockState()
	}
	return m
}

func defaultMockState() *mockState {
	return &mockState{
		status: Status{
			Engine:            "fluidsynth",
			SoundFont:         "FluidR3_GM.sf2",
			Volume:            75,
			Muted:             false,
			Sink:              "Built-in Audio Analog Stereo",
			IP:                "192.168.1.50",
			ROMsReady:         true,
			ROMSet:            "cm32l",
			ROMSetLabel:       "CM-32L v1.02",
			MIDIEnabled:       true,
			LastEngine:        "fluidsynth",
			AutoConnect:       true,
			PanelInstalled:    true,
			PanelEnabled:      true,
			PanelActive:       true,
			UARTInstalled:     true,
			UARTEnabled:       false,
			UARTActive:        false,
			UARTDevicePresent: true,
		},
		sinks: []Sink{
			{ID: 42, Name: "Built-in Audio Analog Stereo", Default: true},
			{ID: 55, Name: "USB DAC Hi-Fi Output", Default: false},
		},
		sf2Files: []AssetFile{
			{Name: "FluidR3_GM.sf2", SizeBytes: 148398306, Active: true},
			{Name: "GeneralUser_GS.sf2", SizeBytes: 31297008, Active: false},
		},
		romFiles: []AssetFile{
			{Name: "MT32_CONTROL.ROM", SizeBytes: 65536, ROMType: "MT-32 Control v1.07"},
			{Name: "MT32_PCM.ROM", SizeBytes: 524288, ROMType: "MT-32 PCM"},
		},
		romSets: []ROMSet{
			{ID: "cm32l", Label: "CM-32L v1.02", Short: "CM-32L 1.02", Control: "ctrl_cm32l_1_02.rom", PCM: "pcm_cm32l.rom", Active: true},
			{ID: "mt32_old", Label: "MT-32 Old v1.07", Short: "MT-32 1.07", Control: "ctrl_mt32_1_07.rom", PCM: "pcm_mt32.rom", Active: false},
		},
		midiFiles: []AssetFile{
			{Name: "mt32-sample.mid", SizeBytes: 846},
		},
		midiPorts: MidiPorts{
			Inputs: []MidiPort{
				{Client: 20, Port: 0, Name: "USB MIDI Adapter - MIDI 1"},
				{Client: 131, Port: 0, Name: "ttymidi - MIDI in"},
			},
			Outputs: []MidiPort{
				{Client: 128, Port: 0, Name: "FLUID Synth - Synth input port"},
			},
		},
		hatConfig: map[string]string{
			"CONTROL_SCHEME": "simple_encoder",
			"OLED_HEIGHT":    "64",
			"OLED_I2C_BUS":   "1",
			"OLED_I2C_ADDR":  "0x3C",
		},
		lastPanel: true,
		lastUART:  false,
	}
}

func (m *Manager) mockSuspendHatLocked() {
	if m.mock.status.MIDIEnabled {
		m.mock.lastPanel = m.mock.status.PanelEnabled
		m.mock.lastUART = m.mock.status.UARTEnabled
	}
	m.mock.status.PanelEnabled = false
	m.mock.status.PanelActive = false
	m.mock.status.UARTEnabled = false
	m.mock.status.UARTActive = false
}

func (m *Manager) mockRestoreHatLocked() {
	if m.mock.status.PanelInstalled && m.mock.lastPanel {
		m.mock.status.PanelEnabled = true
		m.mock.status.PanelActive = true
	}
	if m.mock.status.UARTInstalled && m.mock.lastUART {
		m.mock.status.UARTEnabled = true
		m.mock.status.UARTActive = m.mock.status.UARTDevicePresent
	}
}

type knownROM struct {
	Kind  string
	Label string
}

var knownROMHashes = map[string]knownROM{
	"a439fbb390da38cada95a7cbb1d6ca199cd66ef8": {Kind: "cm32l_ctrl", Label: "CM-32L Control v1.02"},
	"73683d585cd6948cc19547942ca0e14a0319456d": {Kind: "cm32l_ctrl", Label: "CM-32L Control v1.00"},
	"dc1c5b1b90a4646d00f7daf3679733c7badc7077": {Kind: "cm32l_ctrl", Label: "CM-32LN Control v1.00"},
	"289cc298ad532b702461bfc738009d9ebe8025ea": {Kind: "cm32l_pcm", Label: "CM-32L PCM"},
	"b083518fffb7f66b03c23b7eb4f868e62dc5a987": {Kind: "mt32_ctrl", Label: "MT-32 Control v1.07"},
	"a553481f4e2794c10cfe597fef154eef0d8257de": {Kind: "mt32_ctrl", Label: "MT-32 Control v1.06"},
	"e17a3a6d265bf1fa150312061134293d2b58288c": {Kind: "mt32_ctrl", Label: "MT-32 Control v1.05"},
	"5a5cb5a77d7d55ee69657c2f870416daed52dea7": {Kind: "mt32_ctrl", Label: "MT-32 Control v1.04"},
	"7b8c2a5ddb42fd0732e2f22b3340dcf5360edf92": {Kind: "mt32_ctrl", Label: "MT-32 Control Blue Ridge"},
	"47b52adefedaec475c925e54340e37673c11707c": {Kind: "mt32_ctrl", Label: "MT-32 Control v2.07"},
	"2869cf4c235d671668cfcb62415e2ce8323ad4ed": {Kind: "mt32_ctrl", Label: "MT-32 Control v2.06"},
	"2c16432b6c73dd2a3947cba950a0f4c19d6180eb": {Kind: "mt32_ctrl", Label: "MT-32 Control v2.04"},
	"f6b1eebc4b2d200ec6d3d21d51325d5b48c60252": {Kind: "mt32_pcm", Label: "MT-32 PCM"},
}

// DetectROMBySHA1 identifies an official Roland MT-32 / CM-32L ROM by SHA-1 hash.
func DetectROMBySHA1(sumHex string) (kind, label string, ok bool) {
	info, exists := knownROMHashes[strings.ToLower(strings.TrimSpace(sumHex))]
	if !exists {
		return "", "", false
	}
	return info.Kind, info.Label, true
}

// IsSoundFontHeader checks for RIFF....sfbk (SF2/SF3) or RIFF....DLS  magic bytes.
func IsSoundFontHeader(hdr []byte) bool {
	if len(hdr) < 12 {
		return false
	}
	if string(hdr[0:4]) != "RIFF" {
		return false
	}
	form := string(hdr[8:12])
	return form == "sfbk" || form == "DLS "
}

// ValidateSafeFilename rejects path traversal, hidden files, and control chars regardless of extension.
func ValidateSafeFilename(name string) error {
	if name == "" {
		return platform.ErrBadRequest("파일명이 비어 있습니다.")
	}
	if strings.ContainsAny(name, "/\\") || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return platform.ErrBadRequest("유효하지 않은 파일명입니다.")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return platform.ErrBadRequest("파일명에 허용되지 않는 제어 문자가 포함되어 있습니다.")
		}
	}
	return nil
}

// ValidateAssetFilename rejects path traversal, hidden files, control chars, and disallowed extensions.
func ValidateAssetFilename(name string, allowedExts ...string) error {
	if err := ValidateSafeFilename(name); err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, allowed := range allowedExts {
		if ext == strings.ToLower(allowed) {
			return nil
		}
	}
	return platform.ErrBadRequest(fmt.Sprintf("허용되지 않는 파일 확장자입니다: %s (허용: %s)", ext, strings.Join(allowedExts, ", ")))
}

func isIgnoredAssetName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".txt" || ext == ".md" || ext == ".cfg"
}

func sf2Stem(name string) string {
	return strings.TrimSuffix(name, filepath.Ext(name))
}

var supportedSF2CFGKeys = map[string]struct{}{
	"gain":             {},
	"polyphony":        {},
	"reverb":           {},
	"reverb_damping":   {},
	"reverb_level":     {},
	"reverb_room_size": {},
	"reverb_width":     {},
	"chorus":           {},
	"chorus_depth":     {},
	"chorus_level":     {},
	"chorus_voices":    {},
	"chorus_speed":     {},
}

var timidityCFGDirectives = map[string]struct{}{
	"soundfont": {},
	"bank":      {},
	"dir":       {},
	"drumset":   {},
	"source":    {},
}

// ValidateSoundFontCFG checks that data is a safe mt32-pi per-SoundFont config file.
func ValidateSoundFontCFG(data []byte) error {
	if len(data) == 0 {
		return platform.ErrBadRequest("빈 .cfg 파일은 업로드할 수 없습니다.")
	}
	if int64(len(data)) > MaxCFGUploadBytes {
		return platform.ErrBadRequest(".cfg 파일 크기가 최대 허용 용량(64KB)을 초과했습니다.")
	}
	if bytes.IndexByte(data, 0) >= 0 {
		return platform.ErrBadRequest("바이너리 파일은 .cfg 설정으로 업로드할 수 없습니다.")
	}

	matched := 0
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimSuffix(scanner.Text(), "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			continue
		}
		if !strings.Contains(line, "=") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				tok := strings.ToLower(fields[0])
				if _, isTimidity := timidityCFGDirectives[tok]; isTimidity {
					return platform.ErrBadRequest("TiMidity++ 형식의 .cfg 파일은 FluidSynth에서 필요하지 않습니다. mt32-pi 사운드폰트 설정(.cfg: gain, reverb, chorus 등)만 업로드할 수 있습니다.")
				}
			}
			continue
		}
		k, v, _ := strings.Cut(line, "=")
		key := strings.ToLower(strings.TrimSpace(k))
		if idx := strings.IndexByte(v, '#'); idx >= 0 {
			v = v[:idx]
		}
		if strings.TrimSpace(v) == "" {
			continue
		}
		if _, ok := supportedSF2CFGKeys[key]; ok {
			matched++
		}
	}
	if err := scanner.Err(); err != nil {
		return platform.ErrBadRequest(".cfg 파일을 읽을 수 없습니다: " + err.Error())
	}
	if matched == 0 {
		return platform.ErrBadRequest("유효한 mt32-pi SoundFont 설정(gain, reverb, chorus 등)이 없는 .cfg 파일입니다.")
	}
	return nil
}

func findCompanionCFG(dir, sf2Name string) (string, bool) {
	stem := sf2Stem(sf2Name)
	for _, ext := range []string{".cfg", ".CFG"} {
		cand := stem + ext
		info, err := os.Stat(filepath.Join(dir, cand))
		if err == nil && !info.IsDir() {
			return cand, true
		}
	}
	return "", false
}

func hasSoundFontFileHeader(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [12]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil || n < 12 {
		return false
	}
	return IsSoundFontHeader(hdr[:])
}

func hashFileSHA1(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func listSF2Assets(dir string, activeName string) []AssetFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []AssetFile{}
	}
	cfgByStem := make(map[string]string)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		ext := filepath.Ext(name)
		if !strings.EqualFold(ext, ".cfg") {
			continue
		}
		stem := sf2Stem(name)
		if existing, exists := cfgByStem[stem]; !exists || (ext == ".cfg" && filepath.Ext(existing) != ".cfg") {
			cfgByStem[stem] = name
		}
	}

	out := make([]AssetFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if isIgnoredAssetName(name) {
			continue
		}
		fullPath := filepath.Join(dir, name)
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".sf2" && ext != ".sf3" && !hasSoundFontFileHeader(fullPath) {
			continue
		}
		var size int64
		if info, err := os.Stat(fullPath); err == nil {
			size = info.Size()
		}
		item := AssetFile{
			Name:      name,
			SizeBytes: size,
			Active:    activeName != "" && name == activeName,
		}
		if cfgName, ok := cfgByStem[sf2Stem(name)]; ok {
			item.HasCFG = true
			item.CFGName = cfgName
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func listROMAssets(dir string) []AssetFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []AssetFile{}
	}
	out := make([]AssetFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if isIgnoredAssetName(name) {
			continue
		}
		fullPath := filepath.Join(dir, name)
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		romType := ""
		if info.Size() >= minROMHashBytes && info.Size() <= maxROMHashBytes {
			if sum, err := hashFileSHA1(fullPath); err == nil {
				if _, label, ok := DetectROMBySHA1(sum); ok {
					romType = label
				}
			}
		}
		if romType == "" {
			if ext == ".rom" {
				romType = "Custom ROM"
			} else {
				continue
			}
		}
		out = append(out, AssetFile{
			Name:      name,
			SizeBytes: info.Size(),
			ROMType:   romType,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (m *Manager) runCtl(ctx context.Context, args ...string) (string, error) {
	stdout, stderr, err := m.runner.Run(ctx, m.cfg.MidiCtlBin, args...)
	if err != nil {
		msg := stderr
		if msg == "" {
			msg = stdout
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", platform.ErrBadRequest(msg)
	}
	return stdout, nil
}

func readHatConfig(path string) map[string]string {
	cfg := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return cfg
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.Trim(strings.TrimSpace(v), `"'`)
		if key != "" {
			cfg[key] = val
		}
	}
	return cfg
}

// GetSnapshot returns the full dashboard snapshot.
func (m *Manager) GetSnapshot(ctx context.Context) (DashboardSnapshot, error) {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "mt32-pipewire"
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mockSnapshotLocked(hostname), nil
	}

	stRaw, err := m.runCtl(ctx, "status", "--json")
	if err != nil {
		return DashboardSnapshot{}, fmt.Errorf("midi-ctl status 실패: %w", err)
	}
	var st Status
	if err := json.Unmarshal([]byte(stRaw), &st); err != nil {
		return DashboardSnapshot{}, platform.ErrInternal("midi-ctl status JSON 파싱 실패: " + err.Error())
	}

	sinks := []Sink{}
	if raw, err := m.runCtl(ctx, "sink", "list", "--json"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &sinks)
	}

	ports := MidiPorts{Inputs: []MidiPort{}, Outputs: []MidiPort{}}
	if raw, err := m.runCtl(ctx, "midi", "list", "--json"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &ports)
	}
	if ports.Inputs == nil {
		ports.Inputs = []MidiPort{}
	}
	if ports.Outputs == nil {
		ports.Outputs = []MidiPort{}
	}

	romSets := []ROMSet{}
	if raw, err := m.runCtl(ctx, "rom", "sets", "--json"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &romSets)
	}

	pb := m.getPlayback()
	appPort := m.cfg.Port
	if appPort <= 0 {
		appPort = 8080
	}
	musicActive, musicPort := m.DetectMusicDashboard(ctx)

	return DashboardSnapshot{
		Status:               st,
		Sinks:                sinks,
		SF2Files:             listSF2Assets(m.cfg.SF2Dir, st.SoundFont),
		ROMFiles:             listROMAssets(m.cfg.ROMDir),
		ROMSets:              romSets,
		MidiFiles:            listMidiAssets(m.cfg.MidiDir, pb.File),
		Playback:             pb,
		MidiPorts:            ports,
		HatConfig:            readHatConfig(m.cfg.HatConfPath),
		AppVersion:           config.AppVersion,
		AppPort:              appPort,
		Hostname:             hostname,
		MockMode:             false,
		MusicDashboardActive: musicActive,
		MusicDashboardPort:   musicPort,
	}, nil
}

func (m *Manager) mockSnapshotLocked(hostname string) DashboardSnapshot {
	sinks := make([]Sink, len(m.mock.sinks))
	copy(sinks, m.mock.sinks)
	sf2 := make([]AssetFile, len(m.mock.sf2Files))
	for i, f := range m.mock.sf2Files {
		f.Active = f.Name == m.mock.status.SoundFont
		sf2[i] = f
	}
	roms := make([]AssetFile, len(m.mock.romFiles))
	copy(roms, m.mock.romFiles)
	romSets := make([]ROMSet, len(m.mock.romSets))
	copy(romSets, m.mock.romSets)
	midiFiles := make([]AssetFile, len(m.mock.midiFiles))
	for i, f := range m.mock.midiFiles {
		f.Active = m.mock.playback.Playing && f.Name == m.mock.playback.File
		midiFiles[i] = f
	}
	inputs := make([]MidiPort, len(m.mock.midiPorts.Inputs))
	copy(inputs, m.mock.midiPorts.Inputs)
	outputs := make([]MidiPort, len(m.mock.midiPorts.Outputs))
	copy(outputs, m.mock.midiPorts.Outputs)
	hat := make(map[string]string, len(m.mock.hatConfig))
	for k, v := range m.mock.hatConfig {
		hat[k] = v
	}
	appPort := m.cfg.Port
	if appPort <= 0 {
		appPort = 8080
	}
	return DashboardSnapshot{
		Status:     m.mock.status,
		Sinks:      sinks,
		SF2Files:   sf2,
		ROMFiles:   roms,
		ROMSets:    romSets,
		MidiFiles:  midiFiles,
		Playback:   m.mock.playback,
		MidiPorts:  MidiPorts{Inputs: inputs, Outputs: outputs},
		HatConfig:  hat,
		AppVersion: config.AppVersion,
		AppPort:    appPort,
		Hostname:   hostname,
		MockMode:   true,
	}
}

// SetEngine changes the active synthesizer engine persistently.
func (m *Manager) SetEngine(ctx context.Context, engine string, force bool) error {
	switch engine {
	case "mt32", "fluidsynth", "both", "standby":
	default:
		return platform.ErrBadRequest("지원하지 않는 엔진입니다: " + engine + " (허용: mt32, fluidsynth, both, standby)")
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		if (engine == "mt32" || engine == "both") && !force && !m.mock.status.ROMsReady {
			return platform.ErrBadRequest("MT-32 ROM 파일이 없습니다. 먼저 ROM을 업로드하세요.")
		}
		wasOff := !m.mock.status.MIDIEnabled
		m.mock.status.Engine = engine
		if engine == "standby" {
			m.mockSuspendHatLocked()
			m.mock.status.MIDIEnabled = false
			m.mock.status.AutoConnect = false
			m.mock.midiPorts.Outputs = []MidiPort{}
		} else {
			m.mock.status.MIDIEnabled = true
			m.mock.status.AutoConnect = true
			m.mock.status.LastEngine = engine
			if wasOff {
				m.mockRestoreHatLocked()
			}
			switch engine {
			case "mt32":
				m.mock.midiPorts.Outputs = []MidiPort{{Client: 129, Port: 0, Name: "MT-32 - Standard"}}
			case "fluidsynth":
				m.mock.midiPorts.Outputs = []MidiPort{{Client: 128, Port: 0, Name: "FLUID Synth - Synth input port"}}
			case "both":
				m.mock.midiPorts.Outputs = []MidiPort{
					{Client: 128, Port: 0, Name: "FLUID Synth - Synth input port"},
					{Client: 129, Port: 0, Name: "MT-32 - Standard"},
				}
			}
		}
		return nil
	}

	args := []string{"engine", "set", engine}
	if force {
		args = append(args, "--force")
	}
	_, err := m.runCtl(ctx, args...)
	return err
}

// SetService toggles midi, panel, or uart persistently.
func (m *Manager) SetService(ctx context.Context, name string, enabled bool) error {
	switch name {
	case "midi", "panel", "uart":
	default:
		return platform.ErrBadRequest("지원하지 않는 서비스입니다: " + name + " (허용: midi, panel, uart)")
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		switch name {
		case "midi":
			if enabled {
				wasOff := !m.mock.status.MIDIEnabled
				eng := m.mock.status.LastEngine
				if eng == "" || ((eng == "mt32" || eng == "both") && !m.mock.status.ROMsReady) {
					eng = "fluidsynth"
				}
				m.mock.status.Engine = eng
				m.mock.status.MIDIEnabled = true
				m.mock.status.AutoConnect = true
				if wasOff {
					m.mockRestoreHatLocked()
				}
			} else {
				m.mockSuspendHatLocked()
				m.mock.status.Engine = "standby"
				m.mock.status.MIDIEnabled = false
				m.mock.status.AutoConnect = false
			}
		case "panel":
			if !m.mock.status.PanelInstalled {
				return platform.ErrBadRequest("panel 서비스가 설치되어 있지 않습니다.")
			}
			m.mock.lastPanel = enabled
			m.mock.status.PanelEnabled = enabled
			m.mock.status.PanelActive = enabled
		case "uart":
			if !m.mock.status.UARTInstalled {
				return platform.ErrBadRequest("uart 서비스가 설치되어 있지 않습니다.")
			}
			m.mock.lastUART = enabled
			m.mock.status.UARTEnabled = enabled
			m.mock.status.UARTActive = enabled && m.mock.status.UARTDevicePresent
		}
		return nil
	}

	action := "off"
	if enabled {
		action = "on"
	}
	_, err := m.runCtl(ctx, "service", name, action)
	return err
}

// SetVolumeRequest updates volume percentage, mute state, or relative step.
type SetVolumeRequest struct {
	Volume *int   `json:"volume"`
	Muted  *bool  `json:"muted"`
	Action string `json:"action"`
	Step   string `json:"step"`
}

// SetVolume updates the PipeWire default sink volume/mute state.
func (m *Manager) SetVolume(ctx context.Context, req SetVolumeRequest) error {
	if req.Volume != nil {
		if *req.Volume < 0 || *req.Volume > 100 {
			return platform.ErrBadRequest("볼륨은 0~100 사이여야 합니다.")
		}
	}
	step := req.Step
	if step == "" {
		step = "5%"
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		if req.Volume != nil {
			m.mock.status.Volume = *req.Volume
		}
		if req.Muted != nil {
			m.mock.status.Muted = *req.Muted
		}
		switch req.Action {
		case "toggle":
			m.mock.status.Muted = !m.mock.status.Muted
		case "up":
			delta := parseStepPct(step)
			m.mock.status.Volume = min(100, m.mock.status.Volume+delta)
		case "down":
			delta := parseStepPct(step)
			m.mock.status.Volume = max(0, m.mock.status.Volume-delta)
		}
		return nil
	}

	if req.Volume != nil {
		if _, err := m.runCtl(ctx, "volume", "set", strconv.Itoa(*req.Volume)+"%"); err != nil {
			return err
		}
	}
	if req.Muted != nil {
		val := "unmute"
		if *req.Muted {
			val = "mute"
		}
		if _, err := m.runCtl(ctx, "volume", "set", val); err != nil {
			return err
		}
	}
	switch req.Action {
	case "":
	case "toggle":
		_, err := m.runCtl(ctx, "volume", "set", "toggle")
		return err
	case "up":
		_, err := m.runCtl(ctx, "volume", "up", step)
		return err
	case "down":
		_, err := m.runCtl(ctx, "volume", "down", step)
		return err
	default:
		return platform.ErrBadRequest("지원하지 않는 볼륨 동작입니다: " + req.Action)
	}
	return nil
}

func parseStepPct(s string) int {
	clean := strings.TrimSuffix(strings.TrimSpace(s), "%")
	n, err := strconv.Atoi(clean)
	if err != nil || n <= 0 {
		return 5
	}
	return n
}

// SetSink changes the default PipeWire output sink.
func (m *Manager) SetSink(ctx context.Context, id int) error {
	if id <= 0 {
		return platform.ErrBadRequest("유효한 Sink ID를 입력하세요.")
	}
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		found := false
		for i := range m.mock.sinks {
			if m.mock.sinks[i].ID == id {
				m.mock.sinks[i].Default = true
				m.mock.status.Sink = m.mock.sinks[i].Name
				found = true
			} else {
				m.mock.sinks[i].Default = false
			}
		}
		if !found {
			return platform.ErrNotFound(fmt.Sprintf("Sink ID %d를 찾을 수 없습니다.", id))
		}
		return nil
	}
	_, err := m.runCtl(ctx, "sink", "set", strconv.Itoa(id))
	return err
}

// ListSF2 returns available SoundFont files.
func (m *Manager) ListSF2(ctx context.Context) ([]AssetFile, error) {
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		out := make([]AssetFile, len(m.mock.sf2Files))
		for i, f := range m.mock.sf2Files {
			f.Active = f.Name == m.mock.status.SoundFont
			out[i] = f
		}
		return out, nil
	}
	active, _ := m.runCtl(ctx, "sf2", "get")
	return listSF2Assets(m.cfg.SF2Dir, strings.TrimSpace(active)), nil
}

// SelectSF2 selects (and optionally activates) a SoundFont file.
func (m *Manager) SelectSF2(ctx context.Context, name string, activate bool) error {
	if err := ValidateSafeFilename(name); err != nil {
		return err
	}
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		found := false
		for _, f := range m.mock.sf2Files {
			if f.Name == name {
				found = true
				break
			}
		}
		if !found {
			return platform.ErrNotFound("사운드폰트를 찾을 수 없습니다: " + name)
		}
		if activate {
			wasOff := !m.mock.status.MIDIEnabled
			m.mock.status.SoundFont = name
			m.mock.status.Engine = "fluidsynth"
			m.mock.status.MIDIEnabled = true
			m.mock.status.LastEngine = "fluidsynth"
			m.mock.status.AutoConnect = true
			if wasOff {
				m.mockRestoreHatLocked()
			}
		} else {
			m.mock.status.SoundFont = name
		}
		return nil
	}

	args := []string{"sf2", "set", name}
	if activate {
		args = append(args, "--activate")
	}
	_, err := m.runCtl(ctx, args...)
	return err
}

// UploadSF2 validates a SoundFont (RIFF sfbk/DLS) or companion mt32-pi .cfg file and stores it atomically.
func (m *Manager) UploadSF2(ctx context.Context, name string, r io.Reader) (AssetFile, error) {
	if err := ValidateSafeFilename(name); err != nil {
		return AssetFile{}, err
	}

	if strings.EqualFold(filepath.Ext(name), ".cfg") {
		data, err := io.ReadAll(io.LimitReader(r, MaxCFGUploadBytes+1))
		if err != nil {
			return AssetFile{}, platform.ErrInternal(err.Error())
		}
		if err := ValidateSoundFontCFG(data); err != nil {
			return AssetFile{}, err
		}
		if m.cfg.MockMode {
			m.mu.Lock()
			defer m.mu.Unlock()
			stem := sf2Stem(name)
			for i := range m.mock.sf2Files {
				if sf2Stem(m.mock.sf2Files[i].Name) == stem {
					m.mock.sf2Files[i].HasCFG = true
					m.mock.sf2Files[i].CFGName = name
				}
			}
			return AssetFile{Name: name, SizeBytes: int64(len(data)), HasCFG: true, CFGName: name}, nil
		}
		dst := filepath.Join(m.cfg.SF2Dir, name)
		written, err := platform.WriteFileAtomic(dst, bytes.NewReader(data), 0o664, MaxCFGUploadBytes)
		if err != nil {
			return AssetFile{}, platform.ErrBadRequest(err.Error())
		}
		if active, err := m.runCtl(ctx, "sf2", "get"); err == nil {
			active = strings.TrimSpace(active)
			if active != "" && sf2Stem(active) == sf2Stem(name) {
				_, _ = m.runCtl(ctx, "sf2", "set", active)
			}
		}
		return AssetFile{Name: name, SizeBytes: written, HasCFG: true, CFGName: name}, nil
	}

	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return AssetFile{}, platform.ErrBadRequest("유효한 SoundFont(RIFF sfbk/DLS) 파일이 아닙니다.")
	}
	if !IsSoundFontHeader(hdr[:]) {
		return AssetFile{}, platform.ErrBadRequest("유효한 SoundFont(RIFF sfbk/DLS) 파일이 아닙니다.")
	}
	combined := io.MultiReader(bytes.NewReader(hdr[:]), r)

	if m.cfg.MockMode {
		n, err := io.Copy(io.Discard, io.LimitReader(combined, MaxSF2UploadBytes+1))
		if err != nil {
			return AssetFile{}, platform.ErrInternal(err.Error())
		}
		if n > MaxSF2UploadBytes {
			return AssetFile{}, platform.ErrBadRequest("파일 크기가 최대 허용 용량을 초과했습니다.")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, f := range m.mock.sf2Files {
			if f.Name == name {
				m.mock.sf2Files[i].SizeBytes = n
				return m.mock.sf2Files[i], nil
			}
		}
		item := AssetFile{Name: name, SizeBytes: n}
		m.mock.sf2Files = append(m.mock.sf2Files, item)
		sort.Slice(m.mock.sf2Files, func(i, j int) bool {
			return strings.ToLower(m.mock.sf2Files[i].Name) < strings.ToLower(m.mock.sf2Files[j].Name)
		})
		return item, nil
	}

	dst := filepath.Join(m.cfg.SF2Dir, name)
	written, err := platform.WriteFileAtomic(dst, combined, 0o664, MaxSF2UploadBytes)
	if err != nil {
		return AssetFile{}, platform.ErrBadRequest(err.Error())
	}
	item := AssetFile{Name: name, SizeBytes: written}
	if cfgName, ok := findCompanionCFG(m.cfg.SF2Dir, name); ok {
		item.HasCFG = true
		item.CFGName = cfgName
	}
	return item, nil
}

// DeleteSF2 deletes a SoundFont file (if not currently active) or a companion .cfg file.
func (m *Manager) DeleteSF2(ctx context.Context, name string) error {
	if err := ValidateSafeFilename(name); err != nil {
		return err
	}

	if strings.EqualFold(filepath.Ext(name), ".cfg") {
		if m.cfg.MockMode {
			m.mu.Lock()
			defer m.mu.Unlock()
			found := false
			for i := range m.mock.sf2Files {
				if m.mock.sf2Files[i].CFGName == name {
					m.mock.sf2Files[i].HasCFG = false
					m.mock.sf2Files[i].CFGName = ""
					found = true
				}
			}
			if !found {
				return platform.ErrNotFound("설정 파일을 찾을 수 없습니다: " + name)
			}
			return nil
		}
		target := filepath.Join(m.cfg.SF2Dir, name)
		if err := os.Remove(target); err != nil {
			if os.IsNotExist(err) {
				return platform.ErrNotFound("설정 파일을 찾을 수 없습니다: " + name)
			}
			return platform.ErrInternal(err.Error())
		}
		if active, err := m.runCtl(ctx, "sf2", "get"); err == nil {
			active = strings.TrimSpace(active)
			if active != "" && sf2Stem(active) == sf2Stem(name) {
				_, _ = m.runCtl(ctx, "sf2", "set", active)
			}
		}
		return nil
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.mock.status.SoundFont == name {
			return platform.ErrConflict("현재 사용 중인 사운드폰트는 삭제할 수 없습니다.")
		}
		for i, f := range m.mock.sf2Files {
			if f.Name == name {
				m.mock.sf2Files = append(m.mock.sf2Files[:i], m.mock.sf2Files[i+1:]...)
				return nil
			}
		}
		return platform.ErrNotFound("사운드폰트를 찾을 수 없습니다: " + name)
	}

	active, _ := m.runCtl(ctx, "sf2", "get")
	if strings.TrimSpace(active) == name {
		return platform.ErrConflict("현재 사용 중인 사운드폰트는 삭제할 수 없습니다.")
	}
	target := filepath.Join(m.cfg.SF2Dir, name)
	if err := os.Remove(target); err != nil {
		if os.IsNotExist(err) {
			return platform.ErrNotFound("사운드폰트를 찾을 수 없습니다: " + name)
		}
		return platform.ErrInternal(err.Error())
	}
	stem := sf2Stem(name)
	for _, ext := range []string{".cfg", ".CFG"} {
		_ = os.Remove(filepath.Join(m.cfg.SF2Dir, stem+ext))
	}
	return nil
}

// ListROMs returns installed MT-32 / CM-32L ROM files.
func (m *Manager) ListROMs() []AssetFile {
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		out := make([]AssetFile, len(m.mock.romFiles))
		copy(out, m.mock.romFiles)
		return out
	}
	return listROMAssets(m.cfg.ROMDir)
}

// UploadROM identifies Roland ROMs by SHA-1 regardless of filename/extension (or allows .rom) and stores atomically.
func (m *Manager) UploadROM(name string, r io.Reader) (AssetFile, error) {
	if err := ValidateSafeFilename(name); err != nil {
		return AssetFile{}, err
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxROMUploadBytes+1))
	if err != nil {
		return AssetFile{}, platform.ErrInternal(err.Error())
	}
	if len(data) == 0 {
		return AssetFile{}, platform.ErrBadRequest("빈 파일은 업로드할 수 없습니다.")
	}
	if int64(len(data)) > MaxROMUploadBytes {
		return AssetFile{}, platform.ErrBadRequest("파일 크기가 최대 허용 용량을 초과했습니다.")
	}
	sum := sha1.Sum(data)
	_, romType, matched := DetectROMBySHA1(hex.EncodeToString(sum[:]))
	if !matched {
		if !strings.EqualFold(filepath.Ext(name), ".rom") {
			return AssetFile{}, platform.ErrBadRequest("유효한 MT-32 / CM-32L ROM 파일이 아닙니다 (SHA-1 불일치).")
		}
		romType = "Custom ROM"
	}

	if m.cfg.MockMode {
		n := int64(len(data))
		m.mu.Lock()
		defer m.mu.Unlock()
		m.mock.status.ROMsReady = true
		for i, f := range m.mock.romFiles {
			if f.Name == name {
				m.mock.romFiles[i].SizeBytes = n
				m.mock.romFiles[i].ROMType = romType
				return m.mock.romFiles[i], nil
			}
		}
		item := AssetFile{Name: name, SizeBytes: n, ROMType: romType}
		m.mock.romFiles = append(m.mock.romFiles, item)
		sort.Slice(m.mock.romFiles, func(i, j int) bool {
			return strings.ToLower(m.mock.romFiles[i].Name) < strings.ToLower(m.mock.romFiles[j].Name)
		})
		return item, nil
	}

	dst := filepath.Join(m.cfg.ROMDir, name)
	written, err := platform.WriteFileAtomic(dst, bytes.NewReader(data), 0o664, MaxROMUploadBytes)
	if err != nil {
		return AssetFile{}, platform.ErrBadRequest(err.Error())
	}
	return AssetFile{Name: name, SizeBytes: written, ROMType: romType}, nil
}

// DeleteROM removes a ROM file.
func (m *Manager) DeleteROM(name string) error {
	if err := ValidateSafeFilename(name); err != nil {
		return err
	}
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, f := range m.mock.romFiles {
			if f.Name == name {
				m.mock.romFiles = append(m.mock.romFiles[:i], m.mock.romFiles[i+1:]...)
				m.mock.status.ROMsReady = len(m.mock.romFiles) > 0
				return nil
			}
		}
		return platform.ErrNotFound("ROM 파일을 찾을 수 없습니다: " + name)
	}

	target := filepath.Join(m.cfg.ROMDir, name)
	if err := os.Remove(target); err != nil {
		if os.IsNotExist(err) {
			return platform.ErrNotFound("ROM 파일을 찾을 수 없습니다: " + name)
		}
		return platform.ErrInternal(err.Error())
	}
	return nil
}

// SelectROMSet selects (and optionally activates) an MT-32 / CM-32L ROM set persistently.
func (m *Manager) SelectROMSet(ctx context.Context, id string, activate bool) error {
	switch id {
	case "cm32l", "mt32_old", "mt32_new", "auto":
	default:
		return platform.ErrBadRequest("지원하지 않는 ROM 세트입니다: " + id + " (허용: cm32l, mt32_old, mt32_new, auto)")
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		targetIdx := -1
		if id == "auto" {
			if len(m.mock.romSets) > 0 {
				targetIdx = 0
			}
		} else {
			for i := range m.mock.romSets {
				if m.mock.romSets[i].ID == id {
					targetIdx = i
					break
				}
			}
		}
		if targetIdx < 0 {
			return platform.ErrNotFound("ROM 세트를 찾을 수 없습니다: " + id)
		}
		for i := range m.mock.romSets {
			m.mock.romSets[i].Active = i == targetIdx
		}
		m.mock.status.ROMSet = m.mock.romSets[targetIdx].ID
		m.mock.status.ROMSetLabel = m.mock.romSets[targetIdx].Label
		if activate {
			wasOff := !m.mock.status.MIDIEnabled
			m.mock.status.Engine = "mt32"
			m.mock.status.MIDIEnabled = true
			m.mock.status.LastEngine = "mt32"
			m.mock.status.AutoConnect = true
			m.mock.midiPorts.Outputs = []MidiPort{{Client: 129, Port: 0, Name: "MT-32 - Standard"}}
			if wasOff {
				m.mockRestoreHatLocked()
			}
		}
		return nil
	}

	args := []string{"rom", "set", id}
	if activate {
		args = append(args, "--activate")
	}
	_, err := m.runCtl(ctx, args...)
	return err
}

var reALSAPort = regexp.MustCompile(`^[0-9]+:[0-9]+$`)

// IsMidiHeader checks for the Standard MIDI File "MThd" magic bytes.
func IsMidiHeader(hdr []byte) bool {
	return len(hdr) >= 4 && string(hdr[0:4]) == "MThd"
}

func hasMidiFileHeader(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [4]byte
	n, err := io.ReadFull(f, hdr[:])
	return err == nil && n == 4 && IsMidiHeader(hdr[:])
}

func listMidiAssets(dir string, playingFile string) []AssetFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []AssetFile{}
	}
	out := make([]AssetFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if isIgnoredAssetName(name) {
			continue
		}
		fullPath := filepath.Join(dir, name)
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".mid", ".midi", ".smf", ".kar":
		default:
			if !hasMidiFileHeader(fullPath) {
				continue
			}
		}
		var size int64
		if info, err := os.Stat(fullPath); err == nil {
			size = info.Size()
		}
		out = append(out, AssetFile{
			Name:      name,
			SizeBytes: size,
			Active:    playingFile != "" && name == playingFile,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func (m *Manager) getPlayback() PlaybackState {
	m.playMu.Lock()
	defer m.playMu.Unlock()
	return m.playback
}

// GetPlayback returns the current MIDI file playback state.
func (m *Manager) GetPlayback() PlaybackState {
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mock.playback
	}
	return m.getPlayback()
}

// ListMidiFiles returns uploaded MIDI files on disk (or mock state).
func (m *Manager) ListMidiFiles() []AssetFile {
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		out := make([]AssetFile, len(m.mock.midiFiles))
		for i, f := range m.mock.midiFiles {
			f.Active = m.mock.playback.Playing && f.Name == m.mock.playback.File
			out[i] = f
		}
		return out
	}
	pb := m.getPlayback()
	return listMidiAssets(m.cfg.MidiDir, pb.File)
}

// UploadMidi validates the SMF MThd header and saves a MIDI file atomically.
func (m *Manager) UploadMidi(name string, r io.Reader) (AssetFile, error) {
	if err := ValidateSafeFilename(name); err != nil {
		return AssetFile{}, err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil || !IsMidiHeader(hdr[:]) {
		return AssetFile{}, platform.ErrBadRequest("유효한 Standard MIDI(MThd) 파일이 아닙니다.")
	}
	combined := io.MultiReader(bytes.NewReader(hdr[:]), r)

	if m.cfg.MockMode {
		n, err := io.Copy(io.Discard, io.LimitReader(combined, MaxMidiUploadBytes+1))
		if err != nil {
			return AssetFile{}, platform.ErrInternal(err.Error())
		}
		if n > MaxMidiUploadBytes {
			return AssetFile{}, platform.ErrBadRequest("MIDI 파일 크기가 최대 허용 용량(16MB)을 초과했습니다.")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, f := range m.mock.midiFiles {
			if f.Name == name {
				m.mock.midiFiles[i].SizeBytes = n
				return m.mock.midiFiles[i], nil
			}
		}
		item := AssetFile{Name: name, SizeBytes: n}
		m.mock.midiFiles = append(m.mock.midiFiles, item)
		sort.Slice(m.mock.midiFiles, func(i, j int) bool {
			return strings.ToLower(m.mock.midiFiles[i].Name) < strings.ToLower(m.mock.midiFiles[j].Name)
		})
		return item, nil
	}

	_ = os.MkdirAll(m.cfg.MidiDir, 0o2775)
	dst := filepath.Join(m.cfg.MidiDir, name)
	written, err := platform.WriteFileAtomic(dst, combined, 0o664, MaxMidiUploadBytes)
	if err != nil {
		return AssetFile{}, platform.ErrBadRequest(err.Error())
	}
	return AssetFile{Name: name, SizeBytes: written}, nil
}

// DeleteMidi deletes a MIDI file unless it is currently playing.
func (m *Manager) DeleteMidi(name string) error {
	if err := ValidateSafeFilename(name); err != nil {
		return err
	}
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.mock.playback.Playing && m.mock.playback.File == name {
			return platform.ErrConflict("현재 재생 중인 MIDI 파일은 삭제할 수 없습니다. 먼저 정지하세요.")
		}
		for i, f := range m.mock.midiFiles {
			if f.Name == name {
				m.mock.midiFiles = append(m.mock.midiFiles[:i], m.mock.midiFiles[i+1:]...)
				return nil
			}
		}
		return platform.ErrNotFound("MIDI 파일을 찾을 수 없습니다: " + name)
	}

	pb := m.getPlayback()
	if pb.Playing && pb.File == name {
		return platform.ErrConflict("현재 재생 중인 MIDI 파일은 삭제할 수 없습니다. 먼저 정지하세요.")
	}
	target := filepath.Join(m.cfg.MidiDir, name)
	if err := os.Remove(target); err != nil {
		if os.IsNotExist(err) {
			return platform.ErrNotFound("MIDI 파일을 찾을 수 없습니다: " + name)
		}
		return platform.ErrInternal(err.Error())
	}
	return nil
}

func allNotesOffSMF() []byte {
	var track []byte
	for ch := byte(0); ch < 16; ch++ {
		// delta=0, CC All Sound Off (120)=0
		track = append(track, 0x00, 0xB0|ch, 120, 0)
		// delta=0, CC All Notes Off (123)=0
		track = append(track, 0x00, 0xB0|ch, 123, 0)
	}
	// End of track
	track = append(track, 0x00, 0xFF, 0x2F, 0x00)
	tlen := len(track)
	header := []byte{
		'M', 'T', 'h', 'd', 0, 0, 0, 6, 0, 0, 0, 1, 0, 96,
		'M', 'T', 'r', 'k', byte(tlen >> 24), byte(tlen >> 16), byte(tlen >> 8), byte(tlen),
	}
	return append(header, track...)
}

func (m *Manager) sendAllNotesOff(port string) {
	if port == "" {
		return
	}
	aplayBin := m.cfg.AplayMidiBin
	if aplayBin == "" {
		aplayBin = "aplaymidi"
	}
	tmp, err := os.CreateTemp("", "midi-stop-*.mid")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(allNotesOffSMF()); err != nil {
		_ = tmp.Close()
		return
	}
	_ = tmp.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, aplayBin, "-p", port, tmpPath).Run()
}

// PlayMidi starts playing a MIDI file via aplaymidi (default port 14:0 Midi Through).
func (m *Manager) PlayMidi(ctx context.Context, name string, port string) error {
	if err := ValidateSafeFilename(name); err != nil {
		return err
	}
	targetPort := strings.TrimSpace(port)
	if targetPort == "" || targetPort == "auto" || targetPort == "through" {
		targetPort = "14:0"
	}
	if !reALSAPort.MatchString(targetPort) {
		return platform.ErrBadRequest("유효하지 않은 ALSA MIDI 포트 형식입니다: " + targetPort + " (예: 14:0)")
	}

	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.mock.status.Engine == "standby" {
			return platform.ErrBadRequest("신디사이저가 대기 상태입니다. 먼저 MT-32 또는 FluidSynth 엔진을 켜세요.")
		}
		found := false
		for _, f := range m.mock.midiFiles {
			if f.Name == name {
				found = true
				break
			}
		}
		if !found {
			return platform.ErrNotFound("MIDI 파일을 찾을 수 없습니다: " + name)
		}
		m.mock.playback = PlaybackState{
			Playing:   true,
			File:      name,
			Port:      targetPort,
			StartedAt: time.Now().Unix(),
		}
		return nil
	}

	fullPath := filepath.Join(m.cfg.MidiDir, name)
	if info, err := os.Stat(fullPath); err != nil || info.IsDir() {
		return platform.ErrNotFound("MIDI 파일을 찾을 수 없습니다: " + name)
	}
	if eng, err := m.runCtl(ctx, "engine", "get"); err == nil && strings.TrimSpace(eng) == "standby" {
		return platform.ErrBadRequest("신디사이저가 대기 상태입니다. 먼저 MT-32 또는 FluidSynth 엔진을 켜세요.")
	}

	_ = m.StopMidi()

	aplayBin := m.cfg.AplayMidiBin
	if aplayBin == "" {
		aplayBin = "aplaymidi"
	}
	cmd := exec.Command(aplayBin, "-p", targetPort, fullPath)
	if err := cmd.Start(); err != nil {
		return platform.ErrInternal("aplaymidi 실행 실패: " + err.Error())
	}

	m.playMu.Lock()
	m.playGen++
	gen := m.playGen
	m.playCmd = cmd
	m.playback = PlaybackState{
		Playing:   true,
		File:      name,
		Port:      targetPort,
		StartedAt: time.Now().Unix(),
	}
	m.playMu.Unlock()

	go func() {
		_ = cmd.Wait()
		m.playMu.Lock()
		if m.playGen == gen {
			m.playCmd = nil
			m.playback = PlaybackState{}
		}
		m.playMu.Unlock()
	}()

	return nil
}

// StopMidi stops active MIDI file playback and sends All Notes Off.
func (m *Manager) StopMidi() error {
	if m.cfg.MockMode {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.mock.playback = PlaybackState{}
		return nil
	}

	m.playMu.Lock()
	cmd := m.playCmd
	port := m.playback.Port
	m.playGen++
	m.playCmd = nil
	m.playback = PlaybackState{}
	m.playMu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		done := make(chan struct{})
		go func() {
			_, _ = cmd.Process.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(300 * time.Millisecond):
			_ = cmd.Process.Kill()
		}
		go m.sendAllNotesOff(port)
	}
	return nil
}
