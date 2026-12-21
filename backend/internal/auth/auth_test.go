package auth

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

func newTestStore(t *testing.T) *config.Store {
	t.Helper()
	store, err := config.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	return store
}

func TestEnvInitialPassword(t *testing.T) {
	store := newTestStore(t)
	mgr, err := NewManager(store, "initial-secret-123")
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	if !mgr.IsInitialized() {
		t.Fatal("expected manager to be initialized via envInitialPassword")
	}

	token, err := mgr.Login("127.0.0.1", "initial-secret-123")
	if err != nil || token == "" {
		t.Fatalf("Login with env initial password failed: token=%q err=%v", token, err)
	}
	if !mgr.ValidateToken(token) {
		t.Fatal("expected issued token to be valid")
	}
}

func TestSetupLoginCookieAndMiddleware(t *testing.T) {
	store := newTestStore(t)
	mgr, err := NewManager(store, "")
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	if mgr.IsInitialized() {
		t.Fatal("expected manager to start uninitialized")
	}

	// Short password must fail.
	if err := mgr.SetupPassword("12345"); err == nil {
		t.Fatal("expected error for password shorter than 6 chars")
	}

	// Valid setup succeeds.
	if err := mgr.SetupPassword("my-strong-pass"); err != nil {
		t.Fatalf("SetupPassword failed: %v", err)
	}
	if !mgr.IsInitialized() {
		t.Fatal("expected manager to be initialized")
	}

	// Second setup must fail.
	if err := mgr.SetupPassword("another-pass"); err == nil {
		t.Fatal("expected error on duplicate SetupPassword")
	}

	// Login and verify token.
	token, err := mgr.Login("10.0.0.1", "my-strong-pass")
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if !mgr.ValidateToken(token) {
		t.Fatal("ValidateToken returned false for valid token")
	}
	if mgr.ValidateToken(token + "tampered") {
		t.Fatal("ValidateToken returned true for tampered token")
	}

	// SetSessionCookie (with X-Forwarded-Proto: https -> Secure=true).
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	mgr.SetSessionCookie(rec, req, token)

	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != SessionCookieName || c.Value != token || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 7*86400 {
		t.Fatalf("unexpected cookie attributes: %+v", c)
	}

	// TLS request should also mark Secure=true.
	recTLS := httptest.NewRecorder()
	reqTLS := httptest.NewRequest(http.MethodPost, "https://example.com/api/auth/login", nil)
	reqTLS.TLS = &tls.ConnectionState{}
	mgr.SetSessionCookie(recTLS, reqTLS, token)
	if !recTLS.Result().Cookies()[0].Secure {
		t.Fatal("expected Secure cookie for TLS request")
	}

	// Middleware rejects unauthenticated request with 401 JSON.
	protected := mgr.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	unauthRec := httptest.NewRecorder()
	protected.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthRec.Code)
	}
	if !strings.Contains(unauthRec.Body.String(), `"ok":false`) || !strings.Contains(unauthRec.Body.String(), "未登录或会话已过期") {
		t.Fatalf("unexpected 401 body: %s", unauthRec.Body.String())
	}

	// Middleware allows authenticated request.
	authReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	authReq.AddCookie(c)
	authRec := httptest.NewRecorder()
	protected.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d, want 200", authRec.Code)
	}

	// ClearSessionCookie sets MaxAge < 0.
	clearRec := httptest.NewRecorder()
	mgr.ClearSessionCookie(clearRec)
	cleared := clearRec.Result().Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge >= 0 {
		t.Fatalf("expected expired cookie, got %+v", cleared)
	}
}

func TestRateLimitAndExpiry(t *testing.T) {
	store := newTestStore(t)
	mgr, err := NewManager(store, "correct-password")
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	currentTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	mgr.now = func() time.Time { return currentTime }

	// 10 failed attempts should return wrong-password error, 11th should hit rate limit.
	for i := 0; i < 10; i++ {
		if _, err := mgr.Login("192.168.1.50", "wrong-pass"); err == nil {
			t.Fatalf("attempt %d unexpectedly succeeded", i+1)
		}
	}
	if _, err := mgr.Login("192.168.1.50", "correct-password"); err != ErrRateLimited {
		t.Fatalf("11th attempt error = %v, want ErrRateLimited", err)
	}

	// Different IP is unaffected.
	token, err := mgr.Login("192.168.1.51", "correct-password")
	if err != nil || token == "" {
		t.Fatalf("other IP should not be rate limited: err=%v", err)
	}

	// After > 1 minute, rate-limited IP can log in again.
	currentTime = currentTime.Add(61 * time.Second)
	token2, err := mgr.Login("192.168.1.50", "correct-password")
	if err != nil || token2 == "" {
		t.Fatalf("expected login to succeed after sliding window passed: err=%v", err)
	}

	// Token expires after 7 days.
	currentTime = currentTime.Add(7*24*time.Hour + time.Second)
	if mgr.ValidateToken(token2) {
		t.Fatal("expected token to be expired after 7 days")
	}
}

func TestChangePasswordAndClientIP(t *testing.T) {
	store := newTestStore(t)
	mgr, err := NewManager(store, "old-password")
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	if err := mgr.ChangePassword("wrong-old", "new-password"); err == nil {
		t.Fatal("expected error with wrong current password")
	}
	if err := mgr.ChangePassword("old-password", "short"); err == nil {
		t.Fatal("expected error with short new password")
	}
	if err := mgr.ChangePassword("old-password", "new-password"); err != nil {
		t.Fatalf("ChangePassword failed: %v", err)
	}

	if _, err := mgr.Login("127.0.0.1", "old-password"); err == nil {
		t.Fatal("old password should no longer work")
	}
	if _, err := mgr.Login("127.0.0.1", "new-password"); err != nil {
		t.Fatalf("new password login failed: %v", err)
	}

	// ClientIP tests.
	ipTests := []struct {
		remote string
		want   string
	}{
		{"127.0.0.1:54321", "127.0.0.1"},
		{"[::1]:8080", "::1"},
		{"192.168.0.10", "192.168.0.10"},
		{"[::1]", "::1"},
		{"", ""},
	}
	for _, tc := range ipTests {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = tc.remote
		req.Header.Set("X-Forwarded-For", "1.2.3.4") // should be ignored
		if got := ClientIP(req); got != tc.want {
			t.Fatalf("ClientIP(%q) = %q, want %q", tc.remote, got, tc.want)
		}
	}
}
