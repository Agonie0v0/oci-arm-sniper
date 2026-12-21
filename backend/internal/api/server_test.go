package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/auth"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/notify"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/oci"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/sniper"
)

type fakeOCIClient struct {
	discoverRes *oci.DiscoverResult
	testRes     *oci.TestConnectionResult
	preflight   *oci.PreflightResult
	alive       *oci.InstanceSummary
	instanceSum *oci.InstanceSummary
	launchRes   *config.SniperResult
	launchErr   error
	upgradeRes  *config.SniperResult
	upgradeErr  error
}

func (f *fakeOCIClient) FindAliveInstance(_ context.Context, _, _ string) (*oci.InstanceSummary, error) {
	return f.alive, nil
}

func (f *fakeOCIClient) GetInstanceSummary(_ context.Context, _ string) (*oci.InstanceSummary, error) {
	return f.instanceSum, nil
}

func (f *fakeOCIClient) LaunchInstance(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
	if f.launchErr != nil {
		return nil, f.launchErr
	}
	return f.launchRes, nil
}

func (f *fakeOCIClient) UpgradeInstance(_ context.Context, _ config.Preset) (*config.SniperResult, error) {
	if f.upgradeErr != nil {
		return nil, f.upgradeErr
	}
	return f.upgradeRes, nil
}

func (f *fakeOCIClient) WaitForInstanceIP(_ context.Context, _ string, _ time.Duration) (string, string, string, string, error) {
	return "RUNNING", "203.0.113.10", "10.0.0.5", "", nil
}

func (f *fakeOCIClient) Preflight(_ context.Context, _ config.Preset) (*oci.PreflightResult, error) {
	if f.preflight != nil {
		return f.preflight, nil
	}
	return &oci.PreflightResult{
		Passed: true,
		Checks: []oci.PreflightCheck{{Name: "mock", Passed: true, Message: "ok"}},
	}, nil
}

func (f *fakeOCIClient) TestConnection(_ context.Context) (*oci.TestConnectionResult, error) {
	if f.testRes != nil {
		return f.testRes, nil
	}
	return &oci.TestConnectionResult{TenancyName: "demo-tenancy", Region: "ap-tokyo-1"}, nil
}

func (f *fakeOCIClient) Discover(ctx context.Context, region, shape, compartmentID string) (*oci.DiscoverResult, error) {
	return f.DiscoverWithOptions(ctx, region, shape, compartmentID, false)
}

func (f *fakeOCIClient) DiscoverWithOptions(_ context.Context, region, _, _ string, _ bool) (*oci.DiscoverResult, error) {
	if f.discoverRes != nil {
		return f.discoverRes, nil
	}
	return &oci.DiscoverResult{
		Region:              region,
		AvailabilityDomains: []string{"AbCd:AP-TOKYO-1-AD-1"},
		FaultDomains:        []string{"FAULT-DOMAIN-1", "FAULT-DOMAIN-2", "FAULT-DOMAIN-3"},
	}, nil
}

func newTestServer(t *testing.T, fakeOCI *fakeOCIClient) (*Server, *config.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	authMgr, err := auth.NewManager(store, "")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	logs, err := sniper.NewLogHub(store.LogFilePath(), 100, 1024*1024, 1)
	if err != nil {
		t.Fatalf("NewLogHub: %v", err)
	}
	t.Cleanup(func() { _ = logs.Close() })

	notifier := notify.NewManager()
	ociFactory := func(_ config.OCIConfig, _ string) (oci.Client, error) {
		return fakeOCI, nil
	}
	engine := sniper.NewEngine(
		store,
		logs,
		NewSniperNotifierAdapter(notifier, logs),
		NewSniperCloudFactory(ociFactory),
	)

	staticDir := filepath.Join(dir, "dist")
	if err := os.MkdirAll(staticDir, 0o755); err != nil {
		t.Fatalf("mkdir static: %v", err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<html>spa</html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	srv := NewServer(Options{
		Store:      store,
		Auth:       authMgr,
		Engine:     engine,
		Logs:       logs,
		Notifier:   notifier,
		OCIFactory: ociFactory,
		StaticDir:  staticDir,
	})
	return srv, store
}

func doReq(t *testing.T, h http.Handler, method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAPIAuthAndProtectedLifecycle(t *testing.T) {
	srv, _ := newTestServer(t, &fakeOCIClient{})

	// 1. Health check is public
	rec := doReq(t, srv, http.MethodGet, "/api/health", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}

	// 2. Protected route rejects unauthenticated
	rec = doReq(t, srv, http.MethodGet, "/api/config", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/config = %d, want 401", rec.Code)
	}

	// 3. First-time setup returns session cookie
	rec = doReq(t, srv, http.MethodPost, "/api/auth/setup", map[string]string{"password": "secret123"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("setup status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var sessionCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("expected session cookie after setup")
	}

	// 4. Authed config fetch works and returns starter presets
	rec = doReq(t, srv, http.MethodGet, "/api/config", nil, sessionCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("get config = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "arm-2c12g") {
		t.Fatalf("expected starter preset arm-2c12g, got: %s", rec.Body.String())
	}

	// 5. Parse OCI config snippet
	rawOCI := "[DEFAULT]\nuser=ocid1.user.oc1..aaa\nfingerprint=11:22:33\ntenancy=ocid1.tenancy.oc1..bbb\nregion=ap-tokyo-1\n"
	rec = doReq(t, srv, http.MethodPost, "/api/config/oci/parse", map[string]string{"raw_config": rawOCI}, sessionCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ocid1.user.oc1..aaa") {
		t.Fatalf("parse oci failed: %d %s", rec.Code, rec.Body.String())
	}

	// 6. Generate SSH keypair
	rec = doReq(t, srv, http.MethodPost, "/api/config/ssh/generate", nil, sessionCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ssh-ed25519") {
		t.Fatalf("ssh generate failed: %d %s", rec.Code, rec.Body.String())
	}

	// 7. Create, activate, and delete preset
	newPreset := config.Preset{
		Name:                "自定义方案",
		DisplayName:         "ARM-2",
		Region:              "ap-tokyo-1",
		Shape:               "VM.Standard.A1.Flex",
		OCPUs:               2,
		MemoryInGBs:         12,
		BootVolumeSizeInGBs: 50,
		AssignPublicIP:      true,
		Retry: config.RetryConfig{
			MaxHours:              24,
			MinIntervalSec:        60,
			MaxIntervalSec:        120,
			Max429Streak:          3,
			Backoff429BaseSec:     600,
			MaxNetworkErrorStreak: 5,
		},
	}
	rec = doReq(t, srv, http.MethodPost, "/api/presets", newPreset, sessionCookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create preset = %d, body = %s", rec.Code, rec.Body.String())
	}
	var createResp struct {
		OK   bool `json:"ok"`
		Data struct {
			Preset config.Preset `json:"preset"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal preset: %v", err)
	}
	if createResp.Data.Preset.ID == "" {
		t.Fatal("expected generated preset id")
	}

	rec = doReq(t, srv, http.MethodPost, "/api/presets/"+createResp.Data.Preset.ID+"/activate", nil, sessionCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("activate preset = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, srv, http.MethodDelete, "/api/presets/"+createResp.Data.Preset.ID, nil, sessionCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete preset = %d, body = %s", rec.Code, rec.Body.String())
	}

	// 8. SPA fallback serves index.html on frontend routes, 404 on unknown /api/
	rec = doReq(t, srv, http.MethodGet, "/presets", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<html>spa</html>") {
		t.Fatalf("SPA fallback failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodGet, "/api/nonexistent", nil, sessionCookie)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown api route = %d, want 404", rec.Code)
	}
}

func TestAPIOciDiscoverAndNotifyTestAndSSE(t *testing.T) {
	srv, _ := newTestServer(t, &fakeOCIClient{})

	// Setup and authenticate
	rec := doReq(t, srv, http.MethodPost, "/api/auth/setup", map[string]string{"password": "password123"}, nil)
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			cookie = c
		}
	}

	// Discover (first call hits OCI; second immediate call without cooldown error should be rate-limited or served from cache)
	rec = doReq(t, srv, http.MethodPost, "/api/oci/discover", map[string]string{"region": "ap-tokyo-1"}, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "AP-TOKYO-1-AD-1") {
		t.Fatalf("discover failed: %d %s", rec.Code, rec.Body.String())
	}

	// Rate status endpoint
	rec = doReq(t, srv, http.MethodGet, "/api/oci/rate-status", nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"max_requests_per_hour":60`) {
		t.Fatalf("rate-status failed: %d %s", rec.Code, rec.Body.String())
	}

	// Update rate-limit config
	rec = doReq(t, srv, http.MethodPut, "/api/config/rate-limit", config.RateLimitConfig{
		MaxRequestsPerHour:   45,
		MinRequestGapMs:      2000,
		DiscoverCacheSec:     600,
		ActionCooldownSec:    30,
		ProbeCooldownSec:     60,
		Global429CooldownSec: 900,
	}, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"max_requests_per_hour":45`) {
		t.Fatalf("update rate-limit failed: %d %s", rec.Code, rec.Body.String())
	}

	// Back-to-back OCI test enforces action cooldown (2nd immediate call returns 429)
	rec = doReq(t, srv, http.MethodPost, "/api/oci/test", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("first oci test failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, srv, http.MethodPost, "/api/oci/test", nil, cookie)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second immediate oci test = %d, want 429 cooldown", rec.Code)
	}

	// Preflight
	rec = doReq(t, srv, http.MethodPost, "/api/sniper/preflight", nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"passed":true`) {
		t.Fatalf("preflight failed: %d %s", rec.Code, rec.Body.String())
	}

	// Notify test (both disabled by default)
	rec = doReq(t, srv, http.MethodPost, "/api/notify/test", nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"telegram"`) {
		t.Fatalf("notify test failed: %d %s", rec.Code, rec.Body.String())
	}

	// SSE stream pushes initial status event cleanly when canceled
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream", nil).WithContext(ctx)
	req.AddCookie(cookie)
	sseRec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.ServeHTTP(sseRec, req)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if sseRec.Code != http.StatusOK || !strings.Contains(sseRec.Body.String(), "event: status") {
		t.Fatalf("SSE initial status missing: %d %s", sseRec.Code, sseRec.Body.String())
	}
}

func TestAPISwitchAndSavePresetDoNotInterruptRunningTask(t *testing.T) {
	fake := &fakeOCIClient{
		launchErr: &oci.LaunchError{
			Kind:       oci.ErrKindCapacity,
			StatusCode: 500,
			Code:       "InternalError",
			Message:    "Out of host capacity.",
		},
	}
	srv, store := newTestServer(t, fake)

	// Setup auth
	rec := doReq(t, srv, http.MethodPost, "/api/auth/setup", map[string]string{"password": "password123"}, nil)
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			cookie = c
		}
	}

	// Prepare valid OCI credentials + private key so engine.Start() succeeds.
	keyPath := filepath.Join(store.DataDir(), "keys", "oci_api_key.pem")
	if err := os.WriteFile(keyPath, []byte("dummy-key"), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	if err := store.UpdateOCI(config.OCIConfig{
		UserOCID:    "ocid1.user.oc1..u",
		TenancyOCID: "ocid1.tenancy.oc1..t",
		Fingerprint: "aa:bb:cc",
		Region:      "ap-tokyo-1",
	}); err != nil {
		t.Fatalf("UpdateOCI: %v", err)
	}

	// Complete starter preset arm-2c12g so it can start.
	p1, ok := store.GetPreset("arm-2c12g")
	if !ok {
		t.Fatal("missing arm-2c12g")
	}
	p1.AvailabilityDomains = []string{"AD-1"}
	p1.SubnetID = "ocid1.subnet.oc1..s1"
	p1.ImageID = "ocid1.image.oc1..i1"
	p1.Retry.MinIntervalSec = 60
	p1.Retry.MaxIntervalSec = 120
	if _, err := store.UpdatePreset(p1.ID, p1); err != nil {
		t.Fatalf("UpdatePreset p1: %v", err)
	}

	// Start sniping on arm-2c12g.
	rec = doReq(t, srv, http.MethodPost, "/api/sniper/start", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("start sniper = %d, body = %s", rec.Code, rec.Body.String())
	}
	t.Cleanup(func() { srv.engine.Stop() })

	// 1. Switching selected preset to incomplete arm-4c24g MUST NOT interrupt arm-2c12g!
	rec = doReq(t, srv, http.MethodPost, "/api/presets/arm-4c24g/activate", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("activate arm-4c24g = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"restarted":false`) {
		t.Fatalf("expected restarted=false, got: %s", rec.Body.String())
	}
	if got := srv.engine.RunningPresetID(); got != "arm-2c12g" {
		t.Fatalf("expected running preset to stay arm-2c12g, got %q", got)
	}

	// 2. Deleting the running preset arm-2c12g is still blocked even though arm-4c24g is selected.
	rec = doReq(t, srv, http.MethodDelete, "/api/presets/arm-2c12g", nil, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete running preset = %d, want 400", rec.Code)
	}

	// 3. Updating arm-2c12g saves without restarting and returns affects_running=true.
	p1.DisplayName = "ARM-Updated"
	rec = doReq(t, srv, http.MethodPut, "/api/presets/arm-2c12g", p1, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("update arm-2c12g = %d, body = %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"affects_running":true`) || !strings.Contains(rec.Body.String(), `"restarted":false`) {
		t.Fatalf("expected affects_running=true & restarted=false, got: %s", rec.Body.String())
	}
	if got := srv.engine.RunningPresetID(); got != "arm-2c12g" {
		t.Fatalf("expected running preset to stay arm-2c12g after save, got %q", got)
	}

	// 4. Explicit /api/sniper/restart while incomplete arm-4c24g is selected fails validation WITHOUT killing arm-2c12g!
	rec = doReq(t, srv, http.MethodPost, "/api/sniper/restart", nil, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("restart with incomplete preset = %d, want 400", rec.Code)
	}
	if got := srv.engine.RunningPresetID(); got != "arm-2c12g" {
		t.Fatalf("invalid restart should keep arm-2c12g running, got %q", got)
	}

	// 5. Complete arm-4c24g and explicitly restart -> now switches cleanly to arm-4c24g!
	p2, _ := store.GetPreset("arm-4c24g")
	p2.AvailabilityDomains = []string{"AD-1"}
	p2.SubnetID = "ocid1.subnet.oc1..s2"
	p2.ImageID = "ocid1.image.oc1..i2"
	if _, err := store.UpdatePreset(p2.ID, p2); err != nil {
		t.Fatalf("UpdatePreset p2: %v", err)
	}
	rec = doReq(t, srv, http.MethodPost, "/api/sniper/restart", nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("explicit restart = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := srv.engine.RunningPresetID(); got != "arm-4c24g" {
		t.Fatalf("expected running preset arm-4c24g after explicit restart, got %q", got)
	}
}
