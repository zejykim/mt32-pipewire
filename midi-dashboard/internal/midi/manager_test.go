package midi

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"midi-dashboard/internal/config"
	"midi-dashboard/internal/platform"
)

type fakeRunner struct {
	calls [][]string
	reply func(args []string) (string, string, error)
}

func (f *fakeRunner) Run(_ context.Context, _ string, args ...string) (string, string, error) {
	cp := make([]string, len(args))
	copy(cp, args)
	f.calls = append(f.calls, cp)
	if f.reply != nil {
		return f.reply(args)
	}
	return "", "", nil
}

func TestValidateAssetFilename(t *testing.T) {
	valid := []string{"FluidR3_GM.sf2", "MT32_CONTROL.ROM", "my-font_1.SF2"}
	for _, name := range valid {
		if err := ValidateAssetFilename(name, ".sf2", ".rom"); err != nil {
			t.Errorf("expected %q to be valid, got %v", name, err)
		}
	}

	invalid := []string{"", "../evil.sf2", "a/b.sf2", `a\b.sf2`, ".hidden.sf2", "bad.txt"}
	for _, name := range invalid {
		if err := ValidateAssetFilename(name, ".sf2", ".rom"); err == nil {
			t.Errorf("expected %q to be rejected", name)
		}
	}
}

func TestManagerMockModeTransitions(t *testing.T) {
	cfg := config.Config{MockMode: true}
	mgr := NewManager(cfg, &fakeRunner{}, nil)
	ctx := context.Background()

	snap, err := mgr.GetSnapshot(ctx)
	if err != nil {
		t.Fatalf("GetSnapshot failed: %v", err)
	}
	if snap.Status.Engine != "fluidsynth" || !snap.Status.PanelEnabled || snap.Status.UARTEnabled {
		t.Fatalf("unexpected initial mock status: %+v", snap.Status)
	}

	// Independent panel & uart toggles
	if err := mgr.SetService(ctx, "panel", false); err != nil {
		t.Fatalf("panel off failed: %v", err)
	}
	if err := mgr.SetService(ctx, "uart", true); err != nil {
		t.Fatalf("uart on failed: %v", err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	if snap.Status.PanelEnabled || !snap.Status.UARTEnabled || !snap.Status.UARTActive {
		t.Fatalf("unexpected independent toggle state: %+v", snap.Status)
	}

	// MIDI off/on cascades HAT panel & uart and restores last engine + enabled HAT services
	if err := mgr.SetEngine(ctx, "mt32", false); err != nil {
		t.Fatalf("set mt32 failed: %v", err)
	}
	if err := mgr.SetService(ctx, "midi", false); err != nil {
		t.Fatalf("midi off failed: %v", err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	if snap.Status.PanelEnabled || snap.Status.UARTEnabled || snap.Status.MIDIEnabled {
		t.Fatalf("expected panel & uart suspended with midi off, got %+v", snap.Status)
	}
	if err := mgr.SetService(ctx, "midi", true); err != nil {
		t.Fatalf("midi on failed: %v", err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	if snap.Status.Engine != "mt32" || !snap.Status.MIDIEnabled || snap.Status.PanelEnabled || !snap.Status.UARTEnabled {
		t.Fatalf("expected mt32 & uart restored (panel stays off), got %+v", snap.Status)
	}

	// Deleting active SF2 returns 409 Conflict
	err = mgr.DeleteSF2(ctx, "FluidR3_GM.sf2")
	var appErr *platform.AppError
	if !errors.As(err, &appErr) || appErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 conflict deleting active sf2, got %v", err)
	}

	// Upload valid SoundFont with arbitrary extension & delete it
	validSF2 := append([]byte("RIFF\x00\x00\x00\x00sfbk"), []byte("data")...)
	item, err := mgr.UploadSF2(ctx, "CustomBank.bin", bytes.NewReader(validSF2))
	if err != nil || item.SizeBytes != int64(len(validSF2)) {
		t.Fatalf("upload sf2 failed: item=%+v err=%v", item, err)
	}
	if err := mgr.DeleteSF2(ctx, "CustomBank.bin"); err != nil {
		t.Fatalf("delete sf2 failed: %v", err)
	}

	// Reject non-SoundFont content
	if _, err := mgr.UploadSF2(ctx, "Fake.sf2", bytes.NewReader([]byte("not-a-soundfont"))); err == nil {
		t.Fatalf("expected invalid SoundFont content to be rejected")
	}

	// Upload valid companion .cfg for active SF2 & delete it
	validCFG := "gain = 0.2\nreverb = on\nreverb_level = 0.5\n"
	cfgItem, err := mgr.UploadSF2(ctx, "FluidR3_GM.cfg", bytes.NewReader([]byte(validCFG)))
	if err != nil || !cfgItem.HasCFG || cfgItem.CFGName != "FluidR3_GM.cfg" {
		t.Fatalf("upload cfg failed: item=%+v err=%v", cfgItem, err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	var foundActive bool
	for _, f := range snap.SF2Files {
		if f.Name == "FluidR3_GM.sf2" {
			foundActive = f.HasCFG && f.CFGName == "FluidR3_GM.cfg"
		}
	}
	if !foundActive {
		t.Fatalf("expected FluidR3_GM.sf2 to have companion cfg attached: %+v", snap.SF2Files)
	}
	if err := mgr.DeleteSF2(ctx, "FluidR3_GM.cfg"); err != nil {
		t.Fatalf("expected deleting companion cfg for active sf2 to succeed, got %v", err)
	}

	// Reject TiMidity++ .cfg and empty .cfg
	if _, err := mgr.UploadSF2(ctx, "timidity.cfg", bytes.NewReader([]byte("soundfont Foo.sf2\n"))); err == nil {
		t.Fatalf("expected TiMidity++ cfg to be rejected")
	}
	if _, err := mgr.UploadSF2(ctx, "empty.cfg", bytes.NewReader([]byte("# comment only\n"))); err == nil {
		t.Fatalf("expected empty cfg to be rejected")
	}

	// Upload valid .rom & reject unknown non-.rom garbage
	if _, err := mgr.UploadROM("CM32L_CONTROL.ROM", bytes.NewReader([]byte("rom"))); err != nil {
		t.Fatalf("upload rom failed: %v", err)
	}
	if err := mgr.DeleteROM("CM32L_CONTROL.ROM"); err != nil {
		t.Fatalf("delete rom failed: %v", err)
	}
	if _, err := mgr.UploadROM("random.txt", bytes.NewReader([]byte("garbage"))); err == nil {
		t.Fatalf("expected unknown non-.rom file to be rejected")
	}

	// Volume & sink
	v := 42
	if err := mgr.SetVolume(ctx, SetVolumeRequest{Volume: &v, Action: "toggle"}); err != nil {
		t.Fatalf("set volume failed: %v", err)
	}
	if err := mgr.SetSink(ctx, 55); err != nil {
		t.Fatalf("set sink failed: %v", err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	if snap.Status.Volume != 42 || !snap.Status.Muted || snap.Status.Sink != "USB DAC Hi-Fi Output" {
		t.Fatalf("unexpected volume/sink state: %+v", snap.Status)
	}

	// ROM set selection in mock mode
	if err := mgr.SelectROMSet(ctx, "mt32_old", true); err != nil {
		t.Fatalf("SelectROMSet failed: %v", err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	if snap.Status.ROMSet != "mt32_old" || snap.Status.Engine != "mt32" {
		t.Fatalf("unexpected ROMSet state: %+v", snap.Status)
	}
	if err := mgr.SelectROMSet(ctx, "invalid_set", true); err == nil {
		t.Fatalf("expected invalid ROM set to be rejected")
	}

	// MIDI upload, play, delete-conflict, stop, and delete in mock mode
	validMid := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00\x04\x00\xff\x2f\x00")
	if _, err := mgr.UploadMidi("song.mid", bytes.NewReader(validMid)); err != nil {
		t.Fatalf("UploadMidi failed: %v", err)
	}
	if _, err := mgr.UploadMidi("bad.mid", bytes.NewReader([]byte("nope"))); err == nil {
		t.Fatalf("expected invalid MIDI header to be rejected")
	}
	if err := mgr.PlayMidi(ctx, "song.mid", "auto"); err != nil {
		t.Fatalf("PlayMidi failed: %v", err)
	}
	if pb := mgr.GetPlayback(); !pb.Playing || pb.File != "song.mid" || pb.Port != "14:0" {
		t.Fatalf("unexpected playback state: %+v", pb)
	}
	err = mgr.DeleteMidi("song.mid")
	if !errors.As(err, &appErr) || appErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 deleting playing MIDI, got %v", err)
	}
	if err := mgr.StopMidi(); err != nil {
		t.Fatalf("StopMidi failed: %v", err)
	}
	if err := mgr.DeleteMidi("song.mid"); err != nil {
		t.Fatalf("DeleteMidi after stop failed: %v", err)
	}

	// Licenses, PowerAction, and ChangePort
	lic := mgr.GetLicenses()
	if len(lic.Groups) == 0 || lic.FullText == "" {
		t.Fatalf("expected non-empty licenses: %+v", lic)
	}
	if _, err := mgr.PowerAction(ctx, "reboot"); err != nil {
		t.Fatalf("PowerAction reboot failed: %v", err)
	}
	if _, err := mgr.PowerAction(ctx, "invalid"); err == nil {
		t.Fatalf("expected invalid power action to be rejected")
	}
	if _, err := mgr.ChangePort(ctx, 80); err == nil {
		t.Fatalf("expected privileged port 80 to be rejected")
	}
	changed, err := mgr.ChangePort(ctx, 8090)
	if err != nil || !changed {
		t.Fatalf("ChangePort 8090 failed: changed=%v err=%v", changed, err)
	}
	snap, _ = mgr.GetSnapshot(ctx)
	if snap.AppPort != 8090 {
		t.Fatalf("expected app_port 8090, got %d", snap.AppPort)
	}
}

func TestWritePortEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "web.env")
	if err := writePortEnvFile(path, 8085); err != nil {
		t.Fatalf("writePortEnvFile create failed: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if strings.TrimSpace(string(raw)) != "MIDI_DASHBOARD_PORT=8085" {
		t.Fatalf("unexpected web.env: %q", string(raw))
	}
	_ = os.WriteFile(path, []byte("MIDI_DASHBOARD_HOST=0.0.0.0\nMIDI_DASHBOARD_PORT=8080\n"), 0o644)
	if err := writePortEnvFile(path, 9090); err != nil {
		t.Fatalf("writePortEnvFile update failed: %v", err)
	}
	raw, _ = os.ReadFile(path)
	want := "MIDI_DASHBOARD_HOST=0.0.0.0\nMIDI_DASHBOARD_PORT=9090\n"
	if string(raw) != want {
		t.Fatalf("expected %q, got %q", want, string(raw))
	}
}

func TestAuthManagerLifecycle(t *testing.T) {
	auth := platform.NewAuthManager(t.TempDir())
	if !auth.IsDefaultPassword() || !auth.VerifyPassword("0000") || auth.VerifyPassword("wrong") {
		t.Fatalf("unexpected default password behavior")
	}
	if err := auth.SetPassword("12"); err == nil {
		t.Fatalf("expected short password to be rejected")
	}
	if err := auth.SetPassword("secret123"); err != nil {
		t.Fatalf("SetPassword failed: %v", err)
	}
	if auth.IsDefaultPassword() || auth.VerifyPassword("0000") || !auth.VerifyPassword("secret123") {
		t.Fatalf("unexpected password verification after SetPassword")
	}
	tok, err := auth.CreateSession()
	if err != nil || !auth.ValidateSession(tok) {
		t.Fatalf("session creation/validation failed: %v", err)
	}
	auth.DeleteSession(tok)
	if auth.ValidateSession(tok) {
		t.Fatalf("expected deleted session to be invalid")
	}
	for i := 0; i < platform.MaxAuthFailures; i++ {
		auth.RecordAuthFailure("1.2.3.4")
	}
	if auth.CheckRateLimit("1.2.3.4") == nil {
		t.Fatalf("expected rate limit lockout after %d failures", platform.MaxAuthFailures)
	}
}

func TestMusicDashboardPortParsers(t *testing.T) {
	if got := parseNginxListenPort("# listen 9999;\nserver {\n    listen 80 default_server;\n}\n"); got != 80 {
		t.Fatalf("expected 80, got %d", got)
	}
	if got := parseNginxListenPort("server {\n    listen 8081;\n}\n"); got != 8081 {
		t.Fatalf("expected 8081, got %d", got)
	}

	ssOut := strings.Join([]string{
		`LISTEN 0 511 0.0.0.0:80 0.0.0.0:*`,
		`LISTEN 0 4096 *:8050 *:* users:(("music-dashboard",pid=749,fd=3))`,
		`LISTEN 0 4096 *:8100 *:* users:(("music-dashboard",pid=749,fd=4))`,
		`LISTEN 0 4096 *:8080 *:* users:(("midi-dashboard",pid=999,fd=3))`,
	}, "\n")
	ports := parseListeningPortsForPID(ssOut, "749")
	if len(ports) != 2 || ports[0] != 8050 || ports[1] != 8100 {
		t.Fatalf("unexpected parsed ports: %v", ports)
	}
}

func TestRuntimeWebInfoPublishAndRead(t *testing.T) {
	infoPath := filepath.Join(t.TempDir(), "mt32-pipewire", "web.json")
	cfg := config.Config{
		MockMode:        false,
		Port:            8080,
		ConfigDir:       t.TempDir(),
		RuntimeInfoPath: infoPath,
	}
	runner := &fakeRunner{
		reply: func(_ []string) (string, string, error) {
			return "", "", errors.New("no nginx")
		},
	}
	mgr := NewManager(cfg, runner, nil)
	mgr.PublishRuntimeInfo(context.Background())

	info, ok := readRuntimeWebInfo(infoPath)
	if !ok || info.Port != 8080 || info.PID != os.Getpid() {
		t.Fatalf("unexpected runtime info: ok=%v info=%+v", ok, info)
	}

	mgr.ClearRuntimeInfo()
	if _, ok := readRuntimeWebInfo(infoPath); ok {
		t.Fatalf("expected runtime info removed after ClearRuntimeInfo")
	}

	// Dead/bogus PID must be rejected cleanly
	_ = os.WriteFile(infoPath, []byte(`{"port":8080,"pid":99999999}`+"\n"), 0o644)
	if _, ok := readRuntimeWebInfo(infoPath); ok {
		t.Fatalf("expected dead PID runtime info to be rejected")
	}

	// Empty RuntimeInfoPath is a safe no-op (standalone host without XDG_RUNTIME_DIR)
	mgrNoXDG := NewManager(config.Config{MockMode: false, Port: 8080, ConfigDir: t.TempDir()}, runner, nil)
	mgrNoXDG.PublishRuntimeInfo(context.Background())
	mgrNoXDG.ClearRuntimeInfo()
}

func TestManagerLiveModeCommandArgs(t *testing.T) {
	dir := t.TempDir()
	sf2Dir := filepath.Join(dir, "sf2")
	romDir := filepath.Join(dir, "rom")
	_ = os.MkdirAll(sf2Dir, 0o755)
	_ = os.MkdirAll(romDir, 0o755)
	hatConf := filepath.Join(dir, "hat.conf")
	_ = os.WriteFile(hatConf, []byte("# comment\nCONTROL_SCHEME=simple_buttons\nOLED_HEIGHT=32\n"), 0o644)

	runner := &fakeRunner{
		reply: func(args []string) (string, string, error) {
			switch strings.Join(args, " ") {
			case "status --json":
				return `{"engine":"mt32","soundfont":"FluidR3_GM.sf2","volume":50,"muted":false,"sink":"DAC","ip":"10.0.0.2","roms_ready":true,"midi_enabled":true,"last_engine":"mt32","auto_connect":true,"panel_installed":true,"panel_enabled":true,"panel_active":true,"uart_installed":true,"uart_enabled":false,"uart_active":false,"uart_device_present":true}`, "", nil
			case "sink list --json":
				return `[{"id":1,"name":"DAC","default":true}]`, "", nil
			case "midi list --json":
				return `{"inputs":[],"outputs":[]}`, "", nil
			default:
				return "", "", nil
			}
		},
	}

	cfg := config.Config{
		MockMode:    false,
		MidiCtlBin:  "/srv/mt32-pipewire/bin/midi-ctl",
		SF2Dir:      sf2Dir,
		ROMDir:      romDir,
		HatConfPath: hatConf,
	}
	mgr := NewManager(cfg, runner, nil)
	ctx := context.Background()

	snap, err := mgr.GetSnapshot(ctx)
	if err != nil {
		t.Fatalf("live GetSnapshot failed: %v", err)
	}
	if snap.HatConfig["CONTROL_SCHEME"] != "simple_buttons" || snap.HatConfig["OLED_HEIGHT"] != "32" {
		t.Fatalf("unexpected hat config: %+v", snap.HatConfig)
	}

	if err := mgr.SetService(ctx, "panel", false); err != nil {
		t.Fatalf("SetService failed: %v", err)
	}
	last := strings.Join(runner.calls[len(runner.calls)-1], " ")
	if last != "service panel off" {
		t.Fatalf("expected 'service panel off', got %q", last)
	}

	// Live mode companion .cfg upload, detection, and reload of active SoundFont
	activeSF2 := filepath.Join(sf2Dir, "FluidR3_GM.sf2")
	_ = os.WriteFile(activeSF2, []byte("RIFF\x00\x00\x00\x00sfbk"), 0o644)
	runner.reply = func(args []string) (string, string, error) {
		if strings.Join(args, " ") == "sf2 get" {
			return "FluidR3_GM.sf2\n", "", nil
		}
		return "", "", nil
	}
	if _, err := mgr.UploadSF2(ctx, "FluidR3_GM.cfg", bytes.NewReader([]byte("gain = 0.2\n"))); err != nil {
		t.Fatalf("live cfg upload failed: %v", err)
	}
	last = strings.Join(runner.calls[len(runner.calls)-1], " ")
	if last != "sf2 set FluidR3_GM.sf2" {
		t.Fatalf("expected active sf2 reload 'sf2 set FluidR3_GM.sf2', got %q", last)
	}
	list, err := mgr.ListSF2(ctx)
	if err != nil || len(list) != 1 || !list[0].HasCFG || list[0].CFGName != "FluidR3_GM.cfg" {
		t.Fatalf("unexpected live sf2 list with cfg: list=%+v err=%v", list, err)
	}
	if err := mgr.DeleteSF2(ctx, "FluidR3_GM.cfg"); err != nil {
		t.Fatalf("live cfg delete failed: %v", err)
	}
	last = strings.Join(runner.calls[len(runner.calls)-1], " ")
	if last != "sf2 set FluidR3_GM.sf2" {
		t.Fatalf("expected reload after cfg delete, got %q", last)
	}

	if err := mgr.SelectROMSet(ctx, "mt32_new", true); err != nil {
		t.Fatalf("live SelectROMSet failed: %v", err)
	}
	last = strings.Join(runner.calls[len(runner.calls)-1], " ")
	if last != "rom set mt32_new --activate" {
		t.Fatalf("expected 'rom set mt32_new --activate', got %q", last)
	}
}
