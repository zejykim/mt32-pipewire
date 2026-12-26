package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// AppVersion is the single source of truth for the midi-dashboard version.
var AppVersion = "1.1.0"

// Config holds runtime settings for midi-dashboard.
type Config struct {
	Host             string
	Port             int
	StaticDir        string
	MidiCtlBin       string
	SF2Dir           string
	ROMDir           string
	MidiDir          string
	AplayMidiBin     string
	HatConfPath      string
	ConfigDir        string
	UserWebEnvPath   string
	RuntimeInfoPath  string
	UpdateRepo       string
	UpdateScriptBin  string
	UpdateStatusPath string
	UpdateLogPath    string
	GitHubAPIBase    string
	MockMode         bool
	LogLevel         string
}

// LoadOptions supplies CLI flag overrides on top of environment defaults.
type LoadOptions struct {
	Host             string
	Port             int
	StaticDir        string
	MidiCtlBin       string
	SF2Dir           string
	ROMDir           string
	MidiDir          string
	AplayMidiBin     string
	HatConfPath      string
	ConfigDir        string
	UserWebEnvPath   string
	RuntimeInfoPath  string
	UpdateRepo       string
	UpdateScriptBin  string
	UpdateStatusPath string
	UpdateLogPath    string
	GitHubAPIBase    string
	MockFlag         bool
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envIntOrDefault(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 65535 {
			return n
		}
	}
	return fallback
}

// Load builds Config from defaults, environment variables, and CLI flags.
func Load(opts LoadOptions) Config {
	defaultConfigDir := ""
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		defaultConfigDir = filepath.Join(home, ".config", "mt32-pipewire")
	}
	cfgDir := envOrDefault("MT32_CONFIG_DIR", defaultConfigDir)
	if opts.ConfigDir != "" {
		cfgDir = opts.ConfigDir
	}
	defaultUserWebEnv := ""
	if cfgDir != "" {
		defaultUserWebEnv = filepath.Join(cfgDir, "web.env")
	}

	defaultRuntimeInfo := ""
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" {
		defaultRuntimeInfo = filepath.Join(xdg, "mt32-pipewire", "web.json")
	}

	cfg := Config{
		Host:             envOrDefault("MIDI_DASHBOARD_HOST", "0.0.0.0"),
		Port:             envIntOrDefault("MIDI_DASHBOARD_PORT", 8080),
		StaticDir:        strings.TrimSpace(opts.StaticDir),
		MidiCtlBin:       envOrDefault("MIDI_CTL_BIN", "/srv/mt32-pipewire/bin/midi-ctl"),
		SF2Dir:           envOrDefault("MT32_SF2_DIR", "/var/lib/fluidsynth/soundfonts"),
		ROMDir:           envOrDefault("MT32_ROM_DIR", "/var/lib/munt/roms"),
		MidiDir:          envOrDefault("MT32_MIDI_DIR", "/var/lib/mt32-pipewire/midi"),
		AplayMidiBin:     envOrDefault("APLAYMIDI_BIN", "aplaymidi"),
		HatConfPath:      envOrDefault("MT32_HAT_CONF", "/etc/mt32-pipewire/hat.conf"),
		ConfigDir:        cfgDir,
		UserWebEnvPath:   envOrDefault("MT32_USER_WEB_ENV", defaultUserWebEnv),
		RuntimeInfoPath:  envOrDefault("MT32_RUNTIME_INFO", defaultRuntimeInfo),
		UpdateRepo:       envOrDefault("MT32_UPDATE_REPO", "zejykim/mt32-pipewire"),
		UpdateScriptBin:  envOrDefault("MT32_UPDATE_SCRIPT", "/srv/mt32-pipewire/bin/update-mt32-pipewire.sh"),
		UpdateStatusPath: envOrDefault("MT32_UPDATE_STATUS_PATH", "/var/lib/mt32-pipewire/update-status.json"),
		UpdateLogPath:    envOrDefault("MT32_UPDATE_LOG_PATH", "/var/lib/mt32-pipewire/update.log"),
		GitHubAPIBase:    envOrDefault("MT32_GITHUB_API_BASE", "https://api.github.com"),
		LogLevel:         envOrDefault("MIDI_DASHBOARD_LOG_LEVEL", "info"),
	}

	if opts.Host != "" {
		cfg.Host = opts.Host
	}
	if opts.Port > 0 && opts.Port <= 65535 {
		cfg.Port = opts.Port
	}
	if opts.MidiCtlBin != "" {
		cfg.MidiCtlBin = opts.MidiCtlBin
	}
	if opts.SF2Dir != "" {
		cfg.SF2Dir = opts.SF2Dir
	}
	if opts.ROMDir != "" {
		cfg.ROMDir = opts.ROMDir
	}
	if opts.MidiDir != "" {
		cfg.MidiDir = opts.MidiDir
	}
	if opts.AplayMidiBin != "" {
		cfg.AplayMidiBin = opts.AplayMidiBin
	}
	if opts.HatConfPath != "" {
		cfg.HatConfPath = opts.HatConfPath
	}
	if opts.UserWebEnvPath != "" {
		cfg.UserWebEnvPath = opts.UserWebEnvPath
	}
	if opts.RuntimeInfoPath != "" {
		cfg.RuntimeInfoPath = opts.RuntimeInfoPath
	}
	if opts.UpdateRepo != "" {
		cfg.UpdateRepo = opts.UpdateRepo
	}
	if opts.UpdateScriptBin != "" {
		cfg.UpdateScriptBin = opts.UpdateScriptBin
	}
	if opts.UpdateStatusPath != "" {
		cfg.UpdateStatusPath = opts.UpdateStatusPath
	}
	if opts.UpdateLogPath != "" {
		cfg.UpdateLogPath = opts.UpdateLogPath
	}
	if opts.GitHubAPIBase != "" {
		cfg.GitHubAPIBase = opts.GitHubAPIBase
	}

	envMock := strings.TrimSpace(os.Getenv("MIDI_DASHBOARD_MOCK"))
	if opts.MockFlag || envMock == "1" || strings.EqualFold(envMock, "true") {
		cfg.MockMode = true
	} else if runtime.GOOS != "linux" {
		if _, err := os.Stat(cfg.MidiCtlBin); err != nil {
			cfg.MockMode = true
		}
	}

	return cfg
}

// SetupLogger creates a structured slog logger writing strictly to stderr.
func SetupLogger(levelStr string) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(strings.TrimSpace(levelStr)) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}
