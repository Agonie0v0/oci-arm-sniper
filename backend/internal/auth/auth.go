package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

const (
	// SessionCookieName is the HTTP cookie storing the signed session token.
	SessionCookieName = "oci_sniper_session"

	minPasswordLen     = 6
	sessionDuration    = 7 * 24 * time.Hour
	sessionMaxAgeSec   = 7 * 86400
	rateLimitWindow    = time.Minute
	rateLimitMaxFails  = 10
)

var (
	// ErrRateLimited is returned when an IP exceeds failed login attempts within the sliding window.
	ErrRateLimited = errors.New("登录失败次数过多，请 1 分钟后再试")
)

type sessionPayload struct {
	IssuedAt  int64 `json:"iat"`
	ExpiresAt int64 `json:"exp"`
}

// Manager handles password setup/change, login rate limiting, and HMAC-signed session tokens.
type Manager struct {
	store    *config.Store
	mu       sync.Mutex
	failures map[string][]time.Time
	now      func() time.Time
}

// NewManager creates an auth Manager backed by store. If no password is set yet and
// envInitialPassword is non-empty, it hashes and persists the initial password.
func NewManager(store *config.Store, envInitialPassword string) (*Manager, error) {
	if store == nil {
		return nil, errors.New("config store must not be nil")
	}

	m := &Manager{
		store:    store,
		failures: make(map[string][]time.Time),
		now:      time.Now,
	}

	if !store.IsInitialized() {
		if pw := strings.TrimSpace(envInitialPassword); pw != "" {
			hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
			if err != nil {
				return nil, err
			}
			err = store.UpdateAuth(func(a *config.AuthConfig) error {
				if a.PasswordHash == "" {
					a.PasswordHash = string(hash)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}

	return m, nil
}

// IsInitialized reports whether a password has been configured.
func (m *Manager) IsInitialized() bool {
	return m.store.IsInitialized()
}

// SetupPassword sets the initial password. It fails if already initialized or password < 6 chars.
func (m *Manager) SetupPassword(password string) error {
	if len(password) < minPasswordLen {
		return errors.New("密码长度至少为 6 位")
	}
	if m.IsInitialized() {
		return errors.New("密码已初始化，无法重复设置")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	return m.store.UpdateAuth(func(a *config.AuthConfig) error {
		if a.PasswordHash != "" {
			return errors.New("密码已初始化，无法重复设置")
		}
		a.PasswordHash = string(hash)
		return nil
	})
}

// ChangePassword verifies current password and replaces it with next (min length 6).
func (m *Manager) ChangePassword(current, next string) error {
	if len(next) < minPasswordLen {
		return errors.New("新密码长度至少为 6 位")
	}

	currentHash := m.store.Get().Auth.PasswordHash
	if currentHash == "" {
		return errors.New("尚未初始化密码")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(currentHash), []byte(current)); err != nil {
		return errors.New("当前密码错误")
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	return m.store.UpdateAuth(func(a *config.AuthConfig) error {
		a.PasswordHash = string(newHash)
		return nil
	})
}

// Login authenticates password with per-IP sliding-window rate limiting and returns a signed session token.
func (m *Manager) Login(clientIP, password string) (string, error) {
	if clientIP == "" {
		clientIP = "unknown"
	}

	now := m.now()
	if m.isRateLimited(clientIP, now) {
		return "", ErrRateLimited
	}

	cfg := m.store.Get()
	if cfg.Auth.PasswordHash == "" {
		return "", errors.New("尚未初始化密码")
	}

	if err := bcrypt.CompareHashAndPassword([]byte(cfg.Auth.PasswordHash), []byte(password)); err != nil {
		m.recordFailure(clientIP, now)
		return "", errors.New("密码错误")
	}

	m.clearFailures(clientIP)
	return m.signToken(cfg.Auth.SessionSecret, now)
}

// ValidateToken verifies the token's HMAC-SHA256 signature and expiration.
func (m *Manager) ValidateToken(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}

	secret := m.store.Get().Auth.SessionSecret
	if secret == "" {
		return false
	}

	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expected := computeHMAC(parts[0], secret)
	if !hmac.Equal(sig, expected) {
		return false
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return false
	}
	var payload sessionPayload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		return false
	}

	return payload.ExpiresAt > m.now().Unix()
}

// SetSessionCookie writes the signed session token as an HttpOnly SameSite=Lax cookie.
func (m *Manager) SetSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   sessionMaxAgeSec,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

// ClearSessionCookie expires the session cookie on the client.
func (m *Manager) ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// IsAuthenticated checks whether the HTTP request carries a valid session cookie.
func (m *Manager) IsAuthenticated(r *http.Request) bool {
	if r == nil {
		return false
	}
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	return m.ValidateToken(cookie.Value)
}

// Middleware protects an HTTP handler, returning 401 JSON if unauthenticated.
func (m *Manager) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !m.IsAuthenticated(r) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error":"未登录或会话已过期"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ClientIP extracts the remote IP from r.RemoteAddr, cleanly stripping any port.
func ClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	addr := strings.TrimSpace(r.RemoteAddr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(addr, "[]")
}

func (m *Manager) isRateLimited(ip string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	recent := pruneOldAttempts(m.failures[ip], now.Add(-rateLimitWindow))
	if len(recent) == 0 {
		delete(m.failures, ip)
		return false
	}
	m.failures[ip] = recent
	return len(recent) >= rateLimitMaxFails
}

func (m *Manager) recordFailure(ip string, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()

	recent := pruneOldAttempts(m.failures[ip], now.Add(-rateLimitWindow))
	m.failures[ip] = append(recent, now)
}

func (m *Manager) clearFailures(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.failures, ip)
}

func pruneOldAttempts(attempts []time.Time, cutoff time.Time) []time.Time {
	if len(attempts) == 0 {
		return nil
	}
	kept := attempts[:0]
	for _, ts := range attempts {
		if !ts.Before(cutoff) {
			kept = append(kept, ts)
		}
	}
	return kept
}

func (m *Manager) signToken(secret string, now time.Time) (string, error) {
	if secret == "" {
		return "", errors.New("session secret is empty")
	}
	payload := sessionPayload{
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(sessionDuration).Unix(),
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(payloadBytes)
	sigB64 := base64.RawURLEncoding.EncodeToString(computeHMAC(payloadB64, secret))
	return payloadB64 + "." + sigB64, nil
}

func computeHMAC(data, secret string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func isHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if idx := strings.IndexByte(proto, ','); idx >= 0 {
		proto = proto[:idx]
	}
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}
