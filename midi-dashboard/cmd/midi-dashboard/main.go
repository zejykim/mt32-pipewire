package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path"
	"time"

	mididashboard "midi-dashboard"
	"midi-dashboard/internal/config"
	"midi-dashboard/internal/midi"
	"midi-dashboard/internal/platform"
)

func resolveStaticFS(staticDir string, embedded fs.FS) fs.FS {
	if staticDir != "" {
		if info, err := os.Stat(staticDir); err == nil && info.IsDir() {
			return os.DirFS(staticDir)
		}
	}
	if embedded != nil {
		if sub, err := fs.Sub(embedded, "static"); err == nil {
			return sub
		}
	}
	return nil
}

func serveFSFile(w http.ResponseWriter, fsys fs.FS, name, contentType string, extraHeaders map[string]string) bool {
	if fsys == nil {
		return false
	}
	data, err := fs.ReadFile(fsys, path.Clean(name))
	if err != nil {
		return false
	}
	for k, v := range extraHeaders {
		w.Header().Set(k, v)
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return true
}

func buildHandler(cfg config.Config, runner platform.CmdRunner, logger *slog.Logger, embedded fs.FS) http.Handler {
	h, _ := buildHandlerWithManager(cfg, runner, logger, embedded)
	return h
}

func buildHandlerWithManager(cfg config.Config, runner platform.CmdRunner, logger *slog.Logger, embedded fs.FS) (http.Handler, *midi.Manager) {
	mux := http.NewServeMux()
	activeFS := resolveStaticFS(cfg.StaticDir, embedded)
	if runner == nil {
		runner = platform.NewExecRunner()
	}

	midiMgr := midi.NewManager(cfg, runner, logger)
	midiMgr.RegisterRoutes(mux)

	if activeFS != nil {
		mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(activeFS)))
	}

	noCacheHeaders := map[string]string{
		"Cache-Control": "no-cache, no-store, must-revalidate",
		"Pragma":        "no-cache",
		"Expires":       "0",
	}

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		if serveFSFile(w, activeFS, "index.html", "text/html; charset=utf-8", noCacheHeaders) {
			return
		}
		platform.WriteJSON(w, http.StatusOK, map[string]string{
			"message": "Midi Dashboard API is running.",
		})
	})

	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		for k, v := range noCacheHeaders {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(midi.RenderFaviconSVGWithColor(r.URL.Query().Get("bg"))))
	})

	return platform.Recover(logger)(mux), midiMgr
}

func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	handler, midiMgr := buildHandlerWithManager(cfg, platform.NewExecRunner(), logger, mididashboard.StaticFS)
	midiMgr.PublishRuntimeInfo(ctx)
	defer func() {
		midiMgr.ClearRuntimeInfo()
		_ = midiMgr.StopMidi()
	}()
	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("midi-dashboard server starting",
			"addr", addr,
			"url", fmt.Sprintf("http://127.0.0.1:%d", cfg.Port),
			"version", config.AppVersion,
			"mock", cfg.MockMode,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received, stopping server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return <-errCh
	}
}

func main() {
	host := flag.String("host", "", "HTTP listen host (default: 0.0.0.0)")
	port := flag.Int("port", 0, "HTTP listen port (default: 8080)")
	staticDir := flag.String("static-dir", "", "Path to external static directory (falls back to embedded static assets)")
	midiCtl := flag.String("midi-ctl", "", "Path to midi-ctl binary (default: /srv/mt32-pipewire/bin/midi-ctl)")
	sf2Dir := flag.String("sf2-dir", "", "Path to SoundFont directory")
	romDir := flag.String("rom-dir", "", "Path to MT-32 ROM directory")
	midiDir := flag.String("midi-dir", "", "Path to MIDI files directory")
	hatConf := flag.String("hat-conf", "", "Path to HAT config file")
	mockFlag := flag.Bool("mock", false, "Enable mock mode without Linux MIDI/PipeWire binaries")
	flag.Parse()

	cfg := config.Load(config.LoadOptions{
		Host:        *host,
		Port:        *port,
		StaticDir:   *staticDir,
		MidiCtlBin:  *midiCtl,
		SF2Dir:      *sf2Dir,
		ROMDir:      *romDir,
		MidiDir:     *midiDir,
		HatConfPath: *hatConf,
		MockFlag:    *mockFlag,
	})
	logger := config.SetupLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), shutdownSignals()...)
	defer stop()

	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("server exited with error", "error", err)
		os.Exit(1)
	}
}
