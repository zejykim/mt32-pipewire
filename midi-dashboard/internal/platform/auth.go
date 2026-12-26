package platform

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	DefaultAdminPassword = "0000"
	AdminSessionCookie   = "midi_admin_session"
	PBKDF2Iterations     = 200_000
	PBKDF2KeyLen         = 32
	MaxAuthFailures      = 5
	LockoutDuration      = 300 * time.Second
	AdminSessionTTL      = 1800 * time.Second
)

type adminAuthRecord struct {
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	Hash       string `json:"hash"`
}

type rateLimitEntry struct {
	count       int
	lockedUntil time.Time
}

// AuthManager handles PBKDF2 admin password storage, sessions, and IP rate limiting.
type AuthManager struct {
	authFile string
	now      func() time.Time

	mu         sync.Mutex
	rateLimits map[string]*rateLimitEntry
	sessions   map[string]time.Time
}

// NewAuthManager constructs an AuthManager backed by <configDir>/admin_auth.json.
func NewAuthManager(configDir string) *AuthManager {
	if strings.TrimSpace(configDir) == "" {
		configDir = filepath.Join(os.TempDir(), "mt32-pipewire")
	}
	return &AuthManager{
		authFile:   filepath.Join(configDir, "admin_auth.json"),
		now:        time.Now,
		rateLimits: make(map[string]*rateLimitEntry),
		sessions:   make(map[string]time.Time),
	}
}

// AuthFilePath returns the path to admin_auth.json.
func (a *AuthManager) AuthFilePath() string {
	return a.authFile
}

// ClientIP extracts the client IP address without port.
func ClientIP(r *http.Request) string {
	if r == nil || strings.TrimSpace(r.RemoteAddr) == "" {
		return "unknown"
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (a *AuthManager) loadRecord() (adminAuthRecord, bool) {
	raw, err := os.ReadFile(a.authFile)
	if err != nil {
		return adminAuthRecord{}, false
	}
	var rec adminAuthRecord
	if err := json.Unmarshal(raw, &rec); err != nil || rec.Salt == "" || rec.Hash == "" {
		return adminAuthRecord{}, false
	}
	return rec, true
}

// IsDefaultPassword reports whether the unconfigured default password ("0000") is active.
func (a *AuthManager) IsDefaultPassword() bool {
	_, ok := a.loadRecord()
	return !ok
}

// VerifyPassword verifies password against admin_auth.json or the default "0000".
func (a *AuthManager) VerifyPassword(password string) bool {
	if password == "" {
		return false
	}
	rec, configured := a.loadRecord()
	if !configured {
		return subtle.ConstantTimeCompare([]byte(password), []byte(DefaultAdminPassword)) == 1
	}
	salt, err := hex.DecodeString(rec.Salt)
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(rec.Hash)
	if err != nil {
		return false
	}
	iters := rec.Iterations
	if iters <= 0 {
		iters = PBKDF2Iterations
	}
	actual, err := pbkdf2.Key(sha256.New, password, salt, iters, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// SetPassword validates length (4..128), hashes with PBKDF2-HMAC-SHA256, and writes atomically (0600).
func (a *AuthManager) SetPassword(newPassword string) error {
	n := utf8.RuneCountInString(newPassword)
	if n < 4 || n > 128 {
		return ErrBadRequest("관리자 암호는 4~128자 사이여야 합니다.")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	dk, err := pbkdf2.Key(sha256.New, newPassword, salt, PBKDF2Iterations, PBKDF2KeyLen)
	if err != nil {
		return err
	}
	rec := adminAuthRecord{
		KDF:        "pbkdf2_hmac_sha256",
		Iterations: PBKDF2Iterations,
		Salt:       hex.EncodeToString(salt),
		Hash:       hex.EncodeToString(dk),
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.authFile), 0o755); err != nil {
		return err
	}
	_, err = WriteFileAtomic(a.authFile, strings.NewReader(string(data)+"\n"), 0o600, 64<<10)
	return err
}

// CheckRateLimit returns a 429 AppError if clientIP is locked out.
func (a *AuthManager) CheckRateLimit(clientIP string) *AppError {
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.rateLimits[clientIP]
	if !ok {
		return nil
	}
	if entry.lockedUntil.After(now) {
		remaining := int(entry.lockedUntil.Sub(now).Seconds()) + 1
		return &AppError{
			Status: http.StatusTooManyRequests,
			Detail: fmt.Sprintf("인증 시도가 너무 많습니다. %d초 후 다시 시도하세요.", remaining),
		}
	}
	if !entry.lockedUntil.IsZero() {
		delete(a.rateLimits, clientIP)
	}
	return nil
}

// RecordAuthFailure increments failed attempt count and triggers temporary lockout at MaxAuthFailures.
func (a *AuthManager) RecordAuthFailure(clientIP string) {
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.rateLimits[clientIP]
	if !ok {
		entry = &rateLimitEntry{}
		a.rateLimits[clientIP] = entry
	}
	entry.count++
	if entry.count >= MaxAuthFailures {
		entry.lockedUntil = now.Add(LockoutDuration)
	}
}

// ClearAuthFailures clears failure history for clientIP.
func (a *AuthManager) ClearAuthFailures(clientIP string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.rateLimits, clientIP)
}

// CreateSession generates a random session token with AdminSessionTTL.
func (a *AuthManager) CreateSession() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	now := a.now()

	a.mu.Lock()
	defer a.mu.Unlock()
	for k, exp := range a.sessions {
		if !exp.After(now) {
			delete(a.sessions, k)
		}
	}
	a.sessions[token] = now.Add(AdminSessionTTL)
	return token, nil
}

// ValidateSession reports whether token is active and unexpired.
func (a *AuthManager) ValidateSession(token string) bool {
	if token == "" {
		return false
	}
	now := a.now()
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[token]
	if !ok || !exp.After(now) {
		delete(a.sessions, token)
		return false
	}
	return true
}

// DeleteSession invalidates token immediately.
func (a *AuthManager) DeleteSession(token string) {
	if token == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, token)
}

// IsAuthenticated checks the admin session cookie on r.
func (a *AuthManager) IsAuthenticated(r *http.Request) bool {
	c, err := r.Cookie(AdminSessionCookie)
	if err != nil {
		return false
	}
	return a.ValidateSession(c.Value)
}

// SetSessionCookie writes the HttpOnly admin session cookie.
func (a *AuthManager) SetSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     AdminSessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(AdminSessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie expires the admin session cookie.
func (a *AuthManager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     AdminSessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
