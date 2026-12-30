package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mididashboard "midi-dashboard"
	"midi-dashboard/internal/config"
	"midi-dashboard/internal/midi"
	"midi-dashboard/internal/platform"
)

func TestHTTPContract(t *testing.T) {
	cfg := config.Config{MockMode: true, Host: "127.0.0.1", Port: 0, ConfigDir: t.TempDir()}
	handler := buildHandler(cfg, nil, config.SetupLogger("error"), mididashboard.StaticFS)

	// GET / serves index.html with title "Midi Dashboard"
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Midi Dashboard</title>") {
		t.Fatalf("unexpected GET /: status=%d", rec.Code)
	}

	// GET /static/css/style.css & /favicon.ico
	req = httptest.NewRequest(http.MethodGet, "/static/css/style.css", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for style.css, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for favicon, got %d", rec.Code)
	}

	// GET /api/status (accessible without admin login)
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /api/status, got %d", rec.Code)
	}
	var snap midi.DashboardSnapshot
	if err := json.NewDecoder(rec.Body).Decode(&snap); err != nil {
		t.Fatalf("decode status failed: %v", err)
	}
	if !snap.MockMode || snap.Status.Engine != "fluidsynth" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	// Admin-protected routes return 401 before login
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/services/uart", `{"enabled":true}`},
		{http.MethodGet, "/api/system/update", ``},
		{http.MethodPost, "/api/system/update/apply", ``},
		{http.MethodPost, "/api/system/reboot", ``},
		{http.MethodPost, "/api/system/port", `{"port":8085}`},
	} {
		req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated %s %s, got %d", tc.method, tc.path, rec.Code)
		}
	}

	// Login with default password "0000"
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"password":"0000"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for login, got %d: %s", rec.Code, rec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == platform.AdminSessionCookie {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatalf("expected %s cookie after login", platform.AdminSessionCookie)
	}

	// POST /api/services/uart (authenticated)
	req = httptest.NewRequest(http.MethodPost, "/api/services/uart", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	_ = json.NewDecoder(rec.Body).Decode(&snap)
	if rec.Code != http.StatusOK || !snap.Status.UARTEnabled {
		t.Fatalf("expected uart enabled, status=%d uart=%v", rec.Code, snap.Status.UARTEnabled)
	}

	// POST /api/sf2/upload (arbitrary extension with valid RIFF sfbk header)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "TestBank.bin")
	_, _ = fw.Write([]byte("RIFF\x00\x00\x00\x00sfbkmock-sf2-bytes"))
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "/api/sf2/upload", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for sf2 upload, got %d: %s", rec.Code, rec.Body.String())
	}

	// DELETE /api/sf2/TestBank.bin
	req = httptest.NewRequest(http.MethodDelete, "/api/sf2/TestBank.bin", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for sf2 delete, got %d: %s", rec.Code, rec.Body.String())
	}

	// POST /api/sf2/upload (companion mt32-pi .cfg)
	var cfgBuf bytes.Buffer
	cfgMW := multipart.NewWriter(&cfgBuf)
	cfgFW, _ := cfgMW.CreateFormFile("file", "FluidR3_GM.cfg")
	_, _ = cfgFW.Write([]byte("gain = 0.2\nreverb = on\n"))
	_ = cfgMW.Close()

	req = httptest.NewRequest(http.MethodPost, "/api/sf2/upload", &cfgBuf)
	req.Header.Set("Content-Type", cfgMW.FormDataContentType())
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for cfg upload, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/sf2/FluidR3_GM.cfg", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for cfg delete, got %d: %s", rec.Code, rec.Body.String())
	}

	// POST /api/rom/select
	req = httptest.NewRequest(http.MethodPost, "/api/rom/select", strings.NewReader(`{"id":"mt32_old","activate":true}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for rom select, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.NewDecoder(rec.Body).Decode(&snap); err != nil {
		t.Fatalf("decode rom select snapshot failed: %v", err)
	}
	if snap.Status.ROMSet != "mt32_old" || snap.Status.Engine != "mt32" {
		t.Fatalf("unexpected rom select state: %+v", snap.Status)
	}

	// POST /api/midi-files/upload -> play -> stop -> delete (no admin login needed)
	var midBuf bytes.Buffer
	midMW := multipart.NewWriter(&midBuf)
	midFW, _ := midMW.CreateFormFile("file", "demo.mid")
	_, _ = midFW.Write([]byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60MTrk\x00\x00\x00\x04\x00\xff\x2f\x00"))
	_ = midMW.Close()

	req = httptest.NewRequest(http.MethodPost, "/api/midi-files/upload", &midBuf)
	req.Header.Set("Content-Type", midMW.FormDataContentType())
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for midi upload, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/midi-files/play", strings.NewReader(`{"name":"demo.mid"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for midi play, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.NewDecoder(rec.Body).Decode(&snap); err != nil {
		t.Fatalf("decode midi play snapshot failed: %v", err)
	}
	if !snap.Playback.Playing || snap.Playback.File != "demo.mid" {
		t.Fatalf("unexpected playback after play: %+v", snap.Playback)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/midi-files/stop", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for midi stop, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.NewDecoder(rec.Body).Decode(&snap); err != nil {
		t.Fatalf("decode midi stop snapshot failed: %v", err)
	}
	if snap.Playback.Playing {
		t.Fatalf("expected playback stopped, got %+v", snap.Playback)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/midi-files/demo.mid", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for midi delete, got %d: %s", rec.Code, rec.Body.String())
	}

	// GET /api/system/licenses
	req = httptest.NewRequest(http.MethodGet, "/api/system/licenses", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "THIRD_PARTY_LICENSES.md") {
		t.Fatalf("unexpected licenses response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// GET /api/system/update & POST /api/system/update/apply (authenticated mock)
	req = httptest.NewRequest(http.MethodGet, "/api/system/update", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"update_available":true`) {
		t.Fatalf("unexpected GET /api/system/update: code=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/system/update/apply", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"state":"completed"`) {
		t.Fatalf("unexpected POST /api/system/update/apply: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// POST /api/system/reboot & /api/system/port (authenticated)
	req = httptest.NewRequest(http.MethodPost, "/api/system/reboot", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for mock reboot, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/system/port", strings.NewReader(`{"port":80}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for port 80, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/system/port", strings.NewReader(`{"port":8085}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for port 8085, got %d: %s", rec.Code, rec.Body.String())
	}

	// POST /api/auth/password & /api/auth/logout
	req = httptest.NewRequest(http.MethodPost, "/api/auth/password", strings.NewReader(`{"current_password":"0000","new_password":"1234"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for password change, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/auth/status", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"default_password":false`) {
		t.Fatalf("expected default_password=false, got %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for logout, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/system/reboot", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", rec.Code)
	}
}

func TestFaviconAccentSync(t *testing.T) {
	cfg := config.Config{MockMode: true, Host: "127.0.0.1", Port: 0, ConfigDir: t.TempDir()}
	handler := buildHandler(cfg, nil, config.SetupLogger("error"), mididashboard.StaticFS)

	// Default favicon uses flat DefaultFaviconBg (no legacy purple gradient)
	for _, path := range []string{"/favicon.ico", "/api/system/favicon", "/api/system/favicon.svg"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "image/svg+xml") {
			t.Fatalf("unexpected %s response: code=%d ct=%q", path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Header().Get("Cache-Control"), "no-cache") {
			t.Fatalf("expected no-cache header for %s, got %q", path, rec.Header().Get("Cache-Control"))
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<svg") || !strings.Contains(body, `fill="#D92638"`) {
			t.Fatalf("expected %s SVG body with default flat accent fill, got %q", path, body)
		}
		if strings.Contains(body, "#9333ea") || strings.Contains(body, "#6366f1") || strings.Contains(body, "linearGradient") {
			t.Fatalf("expected legacy purple gradient removed from %s, got %q", path, body)
		}
	}

	// Dynamic bg=#E12D39 on all favicon endpoints
	for _, path := range []string{"/api/system/favicon?bg=%23E12D39", "/api/system/favicon.svg?bg=%23E12D39", "/favicon.ico?bg=%23E12D39"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `fill="#E12D39"`) {
			t.Fatalf("expected %s to use fill=\"#E12D39\", code=%d body=%q", path, rec.Code, rec.Body.String())
		}
	}

	// Invalid/injection bg safely falls back to DefaultFaviconBg
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/api/system/favicon.svg?bg=red%22%3E%3Cscript%3E", nil))
	if recBad.Code != http.StatusOK || !strings.Contains(recBad.Body.String(), `fill="#D92638"`) || strings.Contains(recBad.Body.String(), "<script>") {
		t.Fatalf("expected invalid bg fallback to default color, code=%d body=%q", recBad.Code, recBad.Body.String())
	}
}
