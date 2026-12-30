package midi

import (
	"net/http"
	"path/filepath"

	"midi-dashboard/internal/platform"
)

// RegisterRoutes attaches all midi-dashboard REST API endpoints to mux.
func (m *Manager) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/status", m.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", m.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", m.handleAuthLogout)
	mux.HandleFunc("POST /api/auth/password", m.requireAdmin(m.handleAuthPassword))

	mux.HandleFunc("GET /api/status", m.handleGetStatus)
	mux.HandleFunc("POST /api/engine", m.handleSetEngine)
	mux.HandleFunc("POST /api/volume", m.handleSetVolume)
	mux.HandleFunc("POST /api/sink", m.handleSetSink)
	mux.HandleFunc("POST /api/services/{name}", m.requireAdmin(m.handleSetService))

	mux.HandleFunc("GET /api/sf2", m.handleListSF2)
	mux.HandleFunc("POST /api/sf2/select", m.handleSelectSF2)
	mux.HandleFunc("POST /api/sf2/upload", m.requireAdmin(m.handleUploadSF2))
	mux.HandleFunc("DELETE /api/sf2/{name}", m.requireAdmin(m.handleDeleteSF2))

	mux.HandleFunc("GET /api/rom", m.handleListROMs)
	mux.HandleFunc("POST /api/rom/select", m.handleSelectROMSet)
	mux.HandleFunc("POST /api/rom/upload", m.requireAdmin(m.handleUploadROM))
	mux.HandleFunc("DELETE /api/rom/{name}", m.requireAdmin(m.handleDeleteROM))

	mux.HandleFunc("GET /api/midi-files", m.handleListMidiFiles)
	mux.HandleFunc("POST /api/midi-files/upload", m.handleUploadMidi)
	mux.HandleFunc("DELETE /api/midi-files/{name}", m.handleDeleteMidi)
	mux.HandleFunc("POST /api/midi-files/play", m.handlePlayMidi)
	mux.HandleFunc("POST /api/midi-files/stop", m.handleStopMidi)

	mux.HandleFunc("GET /api/system/favicon", m.handleFavicon)
	mux.HandleFunc("GET /api/system/favicon.svg", m.handleFavicon)
	mux.HandleFunc("GET /api/system/licenses", m.handleGetLicenses)
	mux.HandleFunc("GET /api/system/update", m.requireAdmin(m.handleGetUpdate))
	mux.HandleFunc("POST /api/system/update/apply", m.requireAdmin(m.handleApplyUpdate))
	mux.HandleFunc("POST /api/system/port", m.requireAdmin(m.handleChangePort))
	mux.HandleFunc("POST /api/system/reboot", m.requireAdmin(m.handleReboot))
	mux.HandleFunc("POST /api/system/shutdown", m.requireAdmin(m.handleShutdown))
}

func (m *Manager) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.auth.IsAuthenticated(r) {
			platform.WriteError(w, &platform.AppError{
				Status: http.StatusUnauthorized,
				Detail: "관리자 인증이 필요합니다.",
			})
			return
		}
		next(w, r)
	}
}

func (m *Manager) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	platform.WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated":    m.auth.IsAuthenticated(r),
		"default_password": m.auth.IsDefaultPassword(),
	})
}

func (m *Manager) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	ip := platform.ClientIP(r)
	if err := m.auth.CheckRateLimit(ip); err != nil {
		platform.WriteError(w, err)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if !m.auth.VerifyPassword(req.Password) {
		m.auth.RecordAuthFailure(ip)
		platform.WriteError(w, &platform.AppError{
			Status: http.StatusUnauthorized,
			Detail: "관리자 암호가 올바르지 않습니다.",
		})
		return
	}
	m.auth.ClearAuthFailures(ip)
	tok, err := m.auth.CreateSession()
	if err != nil {
		platform.WriteError(w, platform.ErrInternal("세션을 생성할 수 없습니다."))
		return
	}
	m.auth.SetSessionCookie(w, tok)
	platform.WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated":    true,
		"default_password": m.auth.IsDefaultPassword(),
	})
}

func (m *Manager) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(platform.AdminSessionCookie); err == nil {
		m.auth.DeleteSession(c.Value)
	}
	m.auth.ClearSessionCookie(w)
	platform.WriteJSON(w, http.StatusOK, map[string]any{
		"authenticated":    false,
		"default_password": m.auth.IsDefaultPassword(),
	})
}

func (m *Manager) handleAuthPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if !m.auth.VerifyPassword(req.CurrentPassword) {
		platform.WriteError(w, &platform.AppError{
			Status: http.StatusUnauthorized,
			Detail: "현재 암호가 올바르지 않습니다.",
		})
		return
	}
	if err := m.auth.SetPassword(req.NewPassword); err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{
		"status":           "ok",
		"default_password": false,
	})
}

func (m *Manager) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleSetEngine(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Engine string `json:"engine"`
		Force  bool   `json:"force"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if err := m.SetEngine(r.Context(), req.Engine, req.Force); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleSetVolume(w http.ResponseWriter, r *http.Request) {
	var req SetVolumeRequest
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if err := m.SetVolume(r.Context(), req); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleSetSink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID int `json:"id"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if err := m.SetSink(r.Context(), req.ID); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleSetService(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if req.Enabled == nil {
		platform.WriteError(w, platform.ErrBadRequest("enabled 필드가 필요합니다."))
		return
	}
	if err := m.SetService(r.Context(), name, *req.Enabled); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleListSF2(w http.ResponseWriter, r *http.Request) {
	items, err := m.ListSF2(r.Context())
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"files": items})
}

func (m *Manager) handleSelectSF2(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Activate *bool  `json:"activate"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	activate := true
	if req.Activate != nil {
		activate = *req.Activate
	}
	if err := m.SelectSF2(r.Context(), req.Name, activate); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleUploadSF2(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxSF2UploadBytes+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		platform.WriteError(w, platform.ErrBadRequest("업로드 요청을 파싱할 수 없습니다: "+err.Error()))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		platform.WriteError(w, platform.ErrBadRequest("file 필드가 필요합니다."))
		return
	}
	defer file.Close()

	item, err := m.UploadSF2(r.Context(), filepath.Base(header.Filename), file)
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusCreated, item)
}

func (m *Manager) handleDeleteSF2(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := m.DeleteSF2(r.Context(), name); err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (m *Manager) handleListROMs(w http.ResponseWriter, _ *http.Request) {
	platform.WriteJSON(w, http.StatusOK, map[string]any{"files": m.ListROMs()})
}

func (m *Manager) handleSelectROMSet(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string `json:"id"`
		Activate *bool  `json:"activate"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	activate := true
	if req.Activate != nil {
		activate = *req.Activate
	}
	if err := m.SelectROMSet(r.Context(), req.ID, activate); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleUploadROM(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxROMUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		platform.WriteError(w, platform.ErrBadRequest("업로드 요청을 파싱할 수 없습니다: "+err.Error()))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		platform.WriteError(w, platform.ErrBadRequest("file 필드가 필요합니다."))
		return
	}
	defer file.Close()

	item, err := m.UploadROM(filepath.Base(header.Filename), file)
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusCreated, item)
}

func (m *Manager) handleDeleteROM(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := m.DeleteROM(name); err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (m *Manager) handleListMidiFiles(w http.ResponseWriter, _ *http.Request) {
	platform.WriteJSON(w, http.StatusOK, map[string]any{
		"files":    m.ListMidiFiles(),
		"playback": m.GetPlayback(),
	})
}

func (m *Manager) handleUploadMidi(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxMidiUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		platform.WriteError(w, platform.ErrBadRequest("업로드 요청을 파싱할 수 없습니다: "+err.Error()))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		platform.WriteError(w, platform.ErrBadRequest("file 필드가 필요합니다."))
		return
	}
	defer file.Close()

	item, err := m.UploadMidi(filepath.Base(header.Filename), file)
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusCreated, item)
}

func (m *Manager) handleDeleteMidi(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := m.DeleteMidi(name); err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"deleted": name})
}

func (m *Manager) handlePlayMidi(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
		Port string `json:"port"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	if err := m.PlayMidi(r.Context(), req.Name, req.Port); err != nil {
		platform.WriteError(w, err)
		return
	}
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleStopMidi(w http.ResponseWriter, r *http.Request) {
	_ = m.StopMidi()
	snap, err := m.GetSnapshot(r.Context())
	if err != nil {
		platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	platform.WriteJSON(w, http.StatusOK, snap)
}

func (m *Manager) handleGetLicenses(w http.ResponseWriter, _ *http.Request) {
	platform.WriteJSON(w, http.StatusOK, m.GetLicenses())
}

func (m *Manager) handleGetUpdate(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("refresh")
	force := q == "1" || q == "true"
	platform.WriteJSON(w, http.StatusOK, UpdateResponse{
		Info: m.CheckUpdate(r.Context(), force),
		Job:  m.GetUpdateJobStatus(),
	})
}

func (m *Manager) handleApplyUpdate(w http.ResponseWriter, r *http.Request) {
	job, err := m.StartUpdate(r.Context())
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusAccepted, job)
}

func (m *Manager) handleChangePort(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Port int `json:"port"`
	}
	if err := platform.DecodeJSON(r, &req); err != nil {
		platform.WriteError(w, err)
		return
	}
	changed, err := m.ChangePort(r.Context(), req.Port)
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	restarting := changed && !m.cfg.MockMode
	platform.WriteJSON(w, http.StatusOK, map[string]any{
		"port":       req.Port,
		"changed":    changed,
		"restarting": restarting,
	})
	if restarting {
		go m.ScheduleSelfRestart()
	}
}

func (m *Manager) handleReboot(w http.ResponseWriter, r *http.Request) {
	msg, err := m.PowerAction(r.Context(), "reboot")
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "message": msg})
}

func (m *Manager) handleShutdown(w http.ResponseWriter, r *http.Request) {
	msg, err := m.PowerAction(r.Context(), "shutdown")
	if err != nil {
		platform.WriteError(w, err)
		return
	}
	platform.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "message": msg})
}
