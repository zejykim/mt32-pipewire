package midi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"midi-dashboard/internal/config"
	"midi-dashboard/internal/platform"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type fakeUpdateRunner struct {
	fn func(name string, args ...string) (string, string, error)
}

func (f *fakeUpdateRunner) Run(_ context.Context, name string, args ...string) (string, string, error) {
	return f.fn(name, args...)
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.2.0", "1.1.0", 1},
		{"v1.1.0", "1.1.0", 0},
		{"1.1.0", "1.2.0", -1},
		{"1.10.0", "1.2.0", 1},
		{"1.1.0", "1.1.0-rc.1", 1},
		{"1.1.0-alpha", "1.1.0-beta", -1},
		{"bad", "1.0.0", 0},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestCheckUpdateCacheAndOffline(t *testing.T) {
	tmp := t.TempDir()
	script := filepath.Join(tmp, "update-mt32-pipewire.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	calls := 0
	failNet := false
	runner := &fakeUpdateRunner{
		fn: func(name string, args ...string) (string, string, error) {
			if name == "dpkg-query" && len(args) >= 3 && strings.Contains(args[2], "mt32-pipewire-core") && strings.Contains(args[1], "Version") {
				return "1.1.0\n", "", nil
			}
			if name == "dpkg" {
				return "arm64\n", "", nil
			}
			if name == "dpkg-query" && strings.Contains(args[1], "Status") {
				return "install ok installed\n", "", nil
			}
			if name == "sudo" {
				return "", "", nil
			}
			return "", "", nil
		},
	}

	cfg := config.Config{
		UpdateRepo:       "zejykim/mt32-pipewire",
		UpdateScriptBin:  script,
		UpdateStatusPath: filepath.Join(tmp, "status.json"),
		UpdateLogPath:    filepath.Join(tmp, "update.log"),
		GitHubAPIBase:    "https://api.example.test",
	}
	m := NewManager(cfg, runner, nil)
	m.httpClient = &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			calls++
			if failNet {
				return nil, errors.New("offline")
			}
			body := `{"tag_name":"v1.2.0","html_url":"https://github.com/zejykim/mt32-pipewire/releases/tag/v1.2.0","body":"notes"}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     make(http.Header),
			}, nil
		}),
	}

	info := m.CheckUpdate(context.Background(), false)
	if !info.UpdateAvailable || !info.CanApply || info.LatestVersion != "1.2.0" || info.Error != "" {
		t.Fatalf("unexpected info: %+v", info)
	}
	if calls != 1 {
		t.Fatalf("expected 1 API call, got %d", calls)
	}

	// Second call hits cache.
	_ = m.CheckUpdate(context.Background(), false)
	if calls != 1 {
		t.Fatalf("expected cache hit (1 call), got %d", calls)
	}

	// Force refresh hits API and handles offline gracefully.
	failNet = true
	infoErr := m.CheckUpdate(context.Background(), true)
	if infoErr.Error == "" {
		t.Fatalf("expected error on offline refresh, got %+v", infoErr)
	}
	if calls != 2 {
		t.Fatalf("expected 2 API calls, got %d", calls)
	}
}

func TestStartUpdateConflictAndForbidden(t *testing.T) {
	tmp := t.TempDir()
	statusPath := filepath.Join(tmp, "status.json")
	logPath := filepath.Join(tmp, "update.log")
	script := filepath.Join(tmp, "update-mt32-pipewire.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755)
	_ = os.WriteFile(logPath, []byte("line1\nline2\n"), 0o644)

	denySudo := false
	runner := &fakeUpdateRunner{
		fn: func(name string, args ...string) (string, string, error) {
			if name == "dpkg" {
				return "arm64\n", "", nil
			}
			if name == "sudo" {
				if denySudo {
					return "", "permission denied", errors.New("exit 1")
				}
				return "", "", nil
			}
			return "1.1.0\n", "", nil
		},
	}

	cfg := config.Config{
		UpdateScriptBin:  script,
		UpdateStatusPath: statusPath,
		UpdateLogPath:    logPath,
	}
	m := NewManager(cfg, runner, nil)

	// Running conflict -> 409
	_ = os.WriteFile(statusPath, []byte(`{"state":"running","message":"busy"}`), 0o644)
	_, err := m.StartUpdate(context.Background())
	var appErr *platform.AppError
	if !errors.As(err, &appErr) || appErr.Status != http.StatusConflict {
		t.Fatalf("expected 409 conflict, got %v", err)
	}
	job := m.GetUpdateJobStatus()
	if !strings.Contains(job.LogTail, "line2") {
		t.Fatalf("expected log tail, got %+v", job)
	}

	// Idle + sudo denied -> 403
	_ = os.Remove(statusPath)
	denySudo = true
	_, err = m.StartUpdate(context.Background())
	if !errors.As(err, &appErr) || appErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 forbidden, got %v", err)
	}

	// Idle + sudo ok -> running
	denySudo = false
	job, err = m.StartUpdate(context.Background())
	if err != nil || job.State != "running" {
		t.Fatalf("expected running job, got job=%+v err=%v", job, err)
	}
}
