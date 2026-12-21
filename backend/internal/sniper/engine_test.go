package sniper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

// --- Test Fakes ---

type fakeConfigProvider struct {
	mu  sync.RWMutex
	cfg config.AppConfig
}

func newFakeConfigProvider(preset config.Preset) *fakeConfigProvider {
	return &fakeConfigProvider{
		cfg: config.AppConfig{
			OCI: config.OCIConfig{
				UserOCID:      "ocid1.user.oc1..test",
				Fingerprint:   "aa:bb:cc",
				TenancyOCID:   "ocid1.tenancy.oc1..test",
				Region:        "ap-tokyo-1",
				CompartmentID: "ocid1.compartment.oc1..test",
				KeyFilePath:   "/tmp/oci.pem",
			},
			ActivePresetID: preset.ID,
			Presets:        []config.Preset{preset},
			Notify: config.NotifyConfig{
				OnSuccess:    true,
				OnFatalError: true,
				OnTimeout:    true,
			},
		},
	}
}

func (p *fakeConfigProvider) Get() config.AppConfig {
	p.mu.RLock()
	defer p.mu.RUnlock()
	cp := p.cfg
	cp.Presets = append([]config.Preset(nil), p.cfg.Presets...)
	return cp
}

func (p *fakeConfigProvider) ActivePreset() (config.Preset, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, pr := range p.cfg.Presets {
		if pr.ID == p.cfg.ActivePresetID {
			cp := pr
			cp.AvailabilityDomains = append([]string(nil), pr.AvailabilityDomains...)
			return cp, true
		}
	}
	return config.Preset{}, false
}

func (p *fakeConfigProvider) Update(fn func(*config.AppConfig)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(&p.cfg)
}

func defaultTestPreset() config.Preset {
	return config.Preset{
		ID:                  "preset-arm-4c24g",
		Name:                "东京 4C24G",
		DisplayName:         "arm-node-1",
		Region:              "ap-tokyo-1",
		AvailabilityDomains: []string{"AD-1", "AD-2"},
		Shape:               "VM.Standard.A1.Flex",
		OCPUs:               4,
		MemoryInGBs:         24,
		BootVolumeSizeInGBs: 100,
		SubnetID:            "ocid1.subnet.oc1..test",
		ImageID:             "ocid1.image.oc1..test",
		AssignPublicIP:      true,
		Retry: config.RetryConfig{
			MaxHours:              0,
			MinIntervalSec:        30,
			MaxIntervalSec:        60,
			Max429Streak:          3,
			Backoff429BaseSec:     100,
			MaxNetworkErrorStreak: 4,
		},
	}
}

type fakeNotifier struct {
	mu   sync.Mutex
	msgs []NotifyMessage
}

func (n *fakeNotifier) Send(_ context.Context, _ config.NotifyConfig, msg NotifyMessage) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.msgs = append(n.msgs, msg)
}

func (n *fakeNotifier) Messages() []NotifyMessage {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]NotifyMessage, len(n.msgs))
	copy(out, n.msgs)
	return out
}

type fakeCloudClient struct {
	findAliveFn   func(ctx context.Context, compartmentID, displayName string) (*config.SniperResult, error)
	getInstanceFn func(ctx context.Context, instanceID string) (*config.SniperResult, error)
	launchFn      func(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error)
	upgradeFn     func(ctx context.Context, preset config.Preset) (*config.SniperResult, error)
	waitIPFn      func(ctx context.Context, instanceID string, timeout time.Duration) (string, string, string, string, error)
}

func (c *fakeCloudClient) FindAliveInstance(ctx context.Context, compartmentID, displayName string) (*config.SniperResult, error) {
	if c.findAliveFn != nil {
		return c.findAliveFn(ctx, compartmentID, displayName)
	}
	return nil, nil
}

func (c *fakeCloudClient) GetInstanceSummary(ctx context.Context, instanceID string) (*config.SniperResult, error) {
	if c.getInstanceFn != nil {
		return c.getInstanceFn(ctx, instanceID)
	}
	return nil, nil
}

func (c *fakeCloudClient) LaunchInstance(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error) {
	if c.launchFn != nil {
		return c.launchFn(ctx, preset, ad)
	}
	return nil, &AttemptError{Kind: ErrKindCapacity, StatusCode: 500, Code: "InternalError", Message: "Out of host capacity."}
}

func (c *fakeCloudClient) UpgradeInstance(ctx context.Context, preset config.Preset) (*config.SniperResult, error) {
	if c.upgradeFn != nil {
		return c.upgradeFn(ctx, preset)
	}
	return nil, &AttemptError{Kind: ErrKindCapacity, StatusCode: 500, Code: "InternalError", Message: "Out of host capacity."}
}

func (c *fakeCloudClient) WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (string, string, string, string, error) {
	if c.waitIPFn != nil {
		return c.waitIPFn(ctx, instanceID, timeout)
	}
	return "RUNNING", "203.0.113.10", "10.0.0.5", "", nil
}

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, wake <-chan struct{}, d time.Duration) (bool, bool) {
	select {
	case <-ctx.Done():
		return false, true
	case <-wake:
		return true, false
	default:
	}
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return false, false
}

func (c *fakeClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Duration, len(c.sleeps))
	copy(out, c.sleeps)
	return out
}

func newSilentLogHub(t *testing.T) *LogHub {
	t.Helper()
	hub, err := NewLogHub("", 100, 0, 0)
	if err != nil {
		t.Fatalf("NewLogHub failed: %v", err)
	}
	hub.stdout = io.Discard
	t.Cleanup(func() { _ = hub.Close() })
	return hub
}

func waitUntilStopped(t *testing.T, eng *Engine) config.SniperStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !eng.IsRunning() {
			return eng.Status()
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("engine did not finish in time; current status: %+v", eng.Status())
	return config.SniperStatus{}
}

// --- Tests ---

func TestEngine_ExistingAliveInstanceStopsImmediately(t *testing.T) {
	preset := defaultTestPreset()
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	launchCalled := false
	client := &fakeCloudClient{
		findAliveFn: func(_ context.Context, compartmentID, displayName string) (*config.SniperResult, error) {
			if compartmentID != "ocid1.compartment.oc1..test" || displayName != preset.DisplayName {
				t.Errorf("unexpected FindAliveInstance args: %q, %q", compartmentID, displayName)
			}
			return &config.SniperResult{
				InstanceID:         "ocid1.instance.oc1..existing",
				DisplayName:        displayName,
				LifecycleState:     "RUNNING",
				AvailabilityDomain: "AD-1",
				Shape:              preset.Shape,
				OCPUs:              preset.OCPUs,
				MemoryInGBs:        preset.MemoryInGBs,
				PublicIP:           "198.51.100.42",
				PrivateIP:          "10.0.0.12",
			}, nil
		},
		launchFn: func(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
			launchCalled = true
			return nil, errors.New("should not be called")
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if launchCalled {
		t.Fatalf("LaunchInstance must not be called when alive instance already exists")
	}
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded, got %s", st.State)
	}
	if st.Result == nil || st.Result.InstanceID != "ocid1.instance.oc1..existing" {
		t.Fatalf("unexpected result: %+v", st.Result)
	}

	msgs := notifier.Messages()
	if len(msgs) != 1 || msgs[0].Event != NotifySuccess || !strings.Contains(msgs[0].Title, "实例已存在") {
		t.Fatalf("expected NotifySuccess for existing instance, got %+v", msgs)
	}
}

func TestEngine_CapacityRetryWithJitterThenSuccessAndIP(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.MinIntervalSec = 30
	preset.Retry.MaxIntervalSec = 60
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	var adsTried []string
	attempt := 0
	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, ad string) (*config.SniperResult, error) {
			attempt++
			adsTried = append(adsTried, ad)
			if attempt <= 2 {
				return nil, &AttemptError{
					Kind:       ErrKindCapacity,
					StatusCode: 500,
					Code:       "InternalError",
					Message:    "Out of host capacity.",
				}
			}
			return &config.SniperResult{
				InstanceID:         "ocid1.instance.oc1..newarm",
				DisplayName:        preset.DisplayName,
				LifecycleState:     "PROVISIONING",
				AvailabilityDomain: ad,
				Shape:              preset.Shape,
				OCPUs:              preset.OCPUs,
				MemoryInGBs:        preset.MemoryInGBs,
			}, nil
		},
		waitIPFn: func(_ context.Context, instanceID string, _ time.Duration) (string, string, string, string, error) {
			if instanceID != "ocid1.instance.oc1..newarm" {
				t.Errorf("unexpected instanceID: %s", instanceID)
			}
			return "RUNNING", "203.0.113.88", "10.0.0.88", "2001:db8::88", nil
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep
	// Deterministic jitter: randIntn returns 10 -> 30 + 10 = 40s
	eng.randIntn = func(n int) int {
		if n != 31 { // max - min + 1 = 60 - 30 + 1 = 31
			t.Errorf("expected rand range 31, got %d", n)
		}
		return 10
	}

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded, got %s", st.State)
	}
	if st.Attempts != 3 || st.CapacityErrors != 2 {
		t.Fatalf("expected 3 attempts / 2 capacity errors, got %d / %d", st.Attempts, st.CapacityErrors)
	}
	if st.Result == nil || st.Result.PublicIP != "203.0.113.88" || st.Result.PrivateIP != "10.0.0.88" || st.Result.IPv6Address != "2001:db8::88" || st.Result.LifecycleState != "RUNNING" {
		t.Fatalf("expected populated IP/IPv6 & RUNNING state, got %+v", st.Result)
	}

	// Verify AD round-robin: AD-1 -> AD-2 -> AD-1.
	wantADs := []string{"AD-1", "AD-2", "AD-1"}
	if strings.Join(adsTried, ",") != strings.Join(wantADs, ",") {
		t.Fatalf("expected AD round-robin %v, got %v", wantADs, adsTried)
	}

	// Verify jitter sleeps: 40s, 40s.
	sleeps := clock.Sleeps()
	if len(sleeps) != 2 || sleeps[0] != 40*time.Second || sleeps[1] != 40*time.Second {
		t.Fatalf("expected two 40s sleeps, got %v", sleeps)
	}

	msgs := notifier.Messages()
	if len(msgs) != 1 || msgs[0].Event != NotifySuccess {
		t.Fatalf("expected 1 NotifySuccess, got %+v", msgs)
	}
	foundIPv6Field := false
	for _, f := range msgs[0].Fields {
		if f[0] == "IPv6 地址" && f[1] == "2001:db8::88" {
			foundIPv6Field = true
			break
		}
	}
	if !foundIPv6Field {
		t.Fatalf("expected IPv6 地址 field in success notification, got %+v", msgs[0].Fields)
	}
	foundIPv6Log := false
	for _, entry := range hub.Recent(0) {
		if strings.Contains(entry.Message, "2001:db8::88") {
			foundIPv6Log = true
			break
		}
	}
	if !foundIPv6Log {
		t.Fatal("expected IPv6 address to be logged on success")
	}
}

func TestEngine_IPWaitErrorPreservesSucceededState(t *testing.T) {
	preset := defaultTestPreset()
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}

	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, ad string) (*config.SniperResult, error) {
			return &config.SniperResult{
				InstanceID:         "ocid1.instance.oc1..noip",
				DisplayName:        preset.DisplayName,
				LifecycleState:     "PROVISIONING",
				AvailabilityDomain: ad,
			}, nil
		},
		waitIPFn: func(_ context.Context, _ string, _ time.Duration) (string, string, string, string, error) {
			return "", "", "", "", errors.New("ip lookup timeout")
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded even when IP wait fails, got %s", st.State)
	}
	if st.Result == nil || st.Result.InstanceID != "ocid1.instance.oc1..noip" {
		t.Fatalf("unexpected result: %+v", st.Result)
	}
}

func TestEngine_429BackoffStreakResetAndStop(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.MinIntervalSec = 20
	preset.Retry.MaxIntervalSec = 20
	preset.Retry.Backoff429BaseSec = 100
	preset.Retry.Max429Streak = 3
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	// Sequence:
	// 1. 429 -> streak 1 -> sleep 100s (cooling_429)
	// 2. 429 -> streak 2 -> sleep 200s (cooling_429)
	// 3. Capacity -> resets 429 streak to 0! -> sleep 20s
	// 4. 429 -> streak 1 -> sleep 100s
	// 5. 429 -> streak 2 -> sleep 200s
	// 6. 429 -> streak 3 == Max429Streak -> stop with StateStoppedError + NotifyFatalError
	seq := []ErrorKind{
		ErrKindRateLimit,
		ErrKindRateLimit,
		ErrKindCapacity,
		ErrKindRateLimit,
		ErrKindRateLimit,
		ErrKindRateLimit,
	}
	idx := 0
	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
			kind := seq[idx]
			idx++
			if kind == ErrKindRateLimit {
				return nil, &AttemptError{Kind: ErrKindRateLimit, StatusCode: 429, Code: "TooManyRequests", Message: "Too many requests"}
			}
			return nil, &AttemptError{Kind: ErrKindCapacity, StatusCode: 500, Code: "InternalError", Message: "Out of host capacity."}
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateStoppedError {
		t.Fatalf("expected StateStoppedError, got %s", st.State)
	}
	if st.Attempts != 6 || st.RateLimitHits != 5 || st.CapacityErrors != 1 {
		t.Fatalf("unexpected counters: attempts=%d 429=%d cap=%d", st.Attempts, st.RateLimitHits, st.CapacityErrors)
	}

	wantSleeps := []time.Duration{
		100 * time.Second,
		200 * time.Second,
		20 * time.Second,
		100 * time.Second,
		200 * time.Second,
	}
	gotSleeps := clock.Sleeps()
	if len(gotSleeps) != len(wantSleeps) {
		t.Fatalf("expected sleeps %v, got %v", wantSleeps, gotSleeps)
	}
	for i := range wantSleeps {
		if gotSleeps[i] != wantSleeps[i] {
			t.Fatalf("sleep[%d]: expected %v, got %v", i, wantSleeps[i], gotSleeps[i])
		}
	}

	msgs := notifier.Messages()
	if len(msgs) != 1 || msgs[0].Event != NotifyFatalError {
		t.Fatalf("expected 1 NotifyFatalError, got %+v", msgs)
	}
}

func TestEngine_FatalErrorStopsImmediately(t *testing.T) {
	preset := defaultTestPreset()
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
			return nil, &AttemptError{
				Kind:         ErrKindFatal,
				StatusCode:   401,
				Code:         "NotAuthenticated",
				Message:      "Invalid API key signature",
				OpcRequestID: "opc-req-999",
			}
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateStoppedError {
		t.Fatalf("expected StateStoppedError, got %s", st.State)
	}
	if st.Attempts != 1 {
		t.Fatalf("expected 1 attempt before immediate stop, got %d", st.Attempts)
	}
	if !strings.Contains(st.LastError, "甲骨文身份认证失败") || !strings.Contains(st.LastError, "401") {
		t.Fatalf("expected friendly Chinese 401 error in LastError, got %q", st.LastError)
	}
	if strings.Contains(st.LastError, "opc-req-999") {
		t.Fatalf("did not expect raw opc-request-id noise in LastError, got %q", st.LastError)
	}
	if len(clock.Sleeps()) != 0 {
		t.Fatalf("expected no sleeps on fatal error, got %v", clock.Sleeps())
	}

	msgs := notifier.Messages()
	if len(msgs) != 1 || msgs[0].Event != NotifyFatalError {
		t.Fatalf("expected 1 NotifyFatalError, got %+v", msgs)
	}
}

func TestEngine_NetworkErrorRetriesUpToMaxStreakThenStops(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.MaxNetworkErrorStreak = 5
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
			return nil, &AttemptError{
				Kind:    ErrKindNetwork,
				Message: "dial tcp timeout",
			}
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateStoppedError {
		t.Fatalf("expected StateStoppedError, got %s", st.State)
	}
	if st.NetworkErrors != 5 || st.Attempts != 5 {
		t.Fatalf("expected 5 network errors / 5 attempts, got %d / %d", st.NetworkErrors, st.Attempts)
	}

	// Expected backoff sequence for streaks 1..4: 30s, 60s, 120s, 120s (streak 5 stops).
	wantSleeps := []time.Duration{
		30 * time.Second,
		60 * time.Second,
		120 * time.Second,
		120 * time.Second,
	}
	gotSleeps := clock.Sleeps()
	if len(gotSleeps) != len(wantSleeps) {
		t.Fatalf("expected sleeps %v, got %v", wantSleeps, gotSleeps)
	}
	for i := range wantSleeps {
		if gotSleeps[i] != wantSleeps[i] {
			t.Fatalf("sleep[%d]: expected %v, got %v", i, wantSleeps[i], gotSleeps[i])
		}
	}

	msgs := notifier.Messages()
	if len(msgs) != 1 || msgs[0].Event != NotifyFatalError {
		t.Fatalf("expected 1 NotifyFatalError, got %+v", msgs)
	}
}

func TestEngine_DeadlineTimeoutAndHeartbeat(t *testing.T) {
	preset := defaultTestPreset()
	// 1.5 hours deadline, 3000s (50m) fixed interval -> attempt 1 (t=0) sleeps 50m (t=50m),
	// attempt 2 (t=50m) sleeps 40m (clamped to deadline at t=90m), next loop sees t=90m >= deadline.
	// With HeartbeatHours=1, heartbeat fires when t>=60m (on check at t=90m or let's use 2.5h + 1h heartbeat).
	preset.Retry.MaxHours = 2.5
	preset.Retry.MinIntervalSec = 3600 // 1 hour
	preset.Retry.MaxIntervalSec = 3600
	cfg := newFakeConfigProvider(preset)
	cfg.Update(func(c *config.AppConfig) {
		c.Notify.HeartbeatHours = 1
	})

	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	client := &fakeCloudClient{} // always returns capacity error

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateStoppedTimeout {
		t.Fatalf("expected StateStoppedTimeout, got %s", st.State)
	}

	// Sleeps: 1h (t=0->1h), 1h (t=1h->2h), 30m clamped (t=2h->2.5h).
	wantSleeps := []time.Duration{
		time.Hour,
		time.Hour,
		30 * time.Minute,
	}
	gotSleeps := clock.Sleeps()
	if len(gotSleeps) != len(wantSleeps) {
		t.Fatalf("expected sleeps %v, got %v", wantSleeps, gotSleeps)
	}
	for i := range wantSleeps {
		if gotSleeps[i] != wantSleeps[i] {
			t.Fatalf("sleep[%d]: expected %v, got %v", i, wantSleeps[i], gotSleeps[i])
		}
	}

	msgs := notifier.Messages()
	heartbeatCount := 0
	timeoutCount := 0
	for _, m := range msgs {
		switch m.Event {
		case NotifyHeartbeat:
			heartbeatCount++
		case NotifyTimeout:
			timeoutCount++
		}
	}
	if heartbeatCount != 2 {
		t.Fatalf("expected 2 heartbeats (at 1h and 2h), got %d (%+v)", heartbeatCount, msgs)
	}
	if timeoutCount != 1 {
		t.Fatalf("expected 1 NotifyTimeout, got %d (%+v)", timeoutCount, msgs)
	}
}

func TestEngine_StopInterruptsSleepAndReturnsToIdle(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.MinIntervalSec = 3600
	preset.Retry.MaxIntervalSec = 3600
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)

	enteredSleep := make(chan struct{}, 1)
	client := &fakeCloudClient{} // always returns capacity error

	eng := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.sleepFunc = func(ctx context.Context, wake <-chan struct{}, d time.Duration) (bool, bool) {
		select {
		case enteredSleep <- struct{}{}:
		default:
		}
		return defaultSleep(ctx, wake, d)
	}

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	select {
	case <-enteredSleep:
	case <-time.After(2 * time.Second):
		t.Fatal("engine did not reach sleep state")
	}

	st := eng.Stop()
	if st.State != config.StateIdle {
		t.Fatalf("expected StateIdle after Stop, got %s", st.State)
	}
	if eng.IsRunning() {
		t.Fatal("expected IsRunning() == false after Stop")
	}
	if st.NextAttemptAt != nil {
		t.Fatalf("expected NextAttemptAt to be cleared on Stop, got %v", st.NextAttemptAt)
	}
}

func TestEngine_HotRestartIfRunningUsesUpdatedPreset(t *testing.T) {
	preset1 := defaultTestPreset()
	preset1.ID = "p1"
	preset1.Name = "方案一"
	preset1.DisplayName = "node-1"
	preset1.Retry.MinIntervalSec = 3600
	preset1.Retry.MaxIntervalSec = 3600

	preset2 := defaultTestPreset()
	preset2.ID = "p2"
	preset2.Name = "方案二"
	preset2.DisplayName = "node-2"
	preset2.Region = "ap-osaka-1"
	preset2.Retry.MinIntervalSec = 3600
	preset2.Retry.MaxIntervalSec = 3600

	cfg := newFakeConfigProvider(preset1)
	hub := newSilentLogHub(t)

	// When idle, HotRestartIfRunning should return (false, nil).
	var launchedNames sync.Map
	enteredSleep1 := make(chan struct{}, 1)
	launchedPreset2 := make(chan struct{}, 1)
	var regionsMu sync.Mutex
	var regions []string

	eng := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, regionOverride string) (CloudClient, error) {
		regionsMu.Lock()
		regions = append(regions, regionOverride)
		regionsMu.Unlock()
		return &fakeCloudClient{
			launchFn: func(_ context.Context, p config.Preset, _ string) (*config.SniperResult, error) {
				launchedNames.Store(p.DisplayName, true)
				if p.DisplayName == "node-2" {
					select {
					case launchedPreset2 <- struct{}{}:
					default:
					}
				}
				return nil, &AttemptError{Kind: ErrKindCapacity, Message: "Out of host capacity."}
			},
		}, nil
	})
	eng.sleepFunc = func(ctx context.Context, wake <-chan struct{}, d time.Duration) (bool, bool) {
		select {
		case enteredSleep1 <- struct{}{}:
		default:
		}
		return defaultSleep(ctx, wake, d)
	}

	restarted, err := eng.HotRestartIfRunning()
	if err != nil || restarted {
		t.Fatalf("expected (false, nil) when idle, got (%v, %v)", restarted, err)
	}

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	<-enteredSleep1

	// Switch active preset to preset2 and trigger hot restart.
	cfg.Update(func(c *config.AppConfig) {
		c.Presets = []config.Preset{preset1, preset2}
		c.ActivePresetID = preset2.ID
	})

	restarted, err = eng.HotRestartIfRunning()
	if err != nil || !restarted {
		t.Fatalf("expected (true, nil), got (%v, %v)", restarted, err)
	}

	select {
	case <-launchedPreset2:
	case <-time.After(2 * time.Second):
		t.Fatal("restarted engine did not launch with updated preset")
	}

	st := eng.Status()
	if st.ActivePresetID != "p2" || st.ActivePresetName != "方案二" {
		t.Fatalf("expected updated preset in status, got %+v", st)
	}

	eng.Stop()

	regionsMu.Lock()
	gotRegions := append([]string(nil), regions...)
	regionsMu.Unlock()
	if len(gotRegions) != 2 || gotRegions[0] != "ap-tokyo-1" || gotRegions[1] != "ap-osaka-1" {
		t.Fatalf("expected factory regions [ap-tokyo-1 ap-osaka-1], got %v", gotRegions)
	}

	// Verify restart log message was emitted.
	foundLog := false
	for _, entry := range hub.Recent(0) {
		if strings.Contains(entry.Message, "重启抢机任务") {
			foundLog = true
			break
		}
	}
	if !foundLog {
		t.Fatal("expected hot-restart log message to be recorded")
	}
}

func TestEngine_ProbeOnce_WakeRunningAndSyncWhenIdle(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.MinIntervalSec = 3600
	preset.Retry.MaxIntervalSec = 3600
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)

	// 1. Synchronous ProbeOnce when idle -> succeeds without starting background loop.
	eng := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return &fakeCloudClient{
			launchFn: func(_ context.Context, _ config.Preset, ad string) (*config.SniperResult, error) {
				return &config.SniperResult{
					InstanceID:         "ocid1.instance.oc1..probe",
					DisplayName:        preset.DisplayName,
					AvailabilityDomain: ad,
				}, nil
			},
		}, nil
	})

	st, err := eng.ProbeOnce(context.Background())
	if err != nil {
		t.Fatalf("ProbeOnce failed: %v", err)
	}
	if st.State != config.StateSucceeded || st.Result == nil || st.Result.PublicIP != "203.0.113.10" {
		t.Fatalf("expected succeeded probe with IP, got %+v", st)
	}
	if eng.IsRunning() {
		t.Fatal("synchronous ProbeOnce must not leave loop running")
	}

	// 2. ProbeOnce while running wakes sleeping loop immediately.
	var attempts atomic.Int32
	enteredSleep := make(chan struct{}, 2)
	secondAttempt := make(chan struct{}, 1)
	eng2 := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return &fakeCloudClient{
			launchFn: func(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
				if attempts.Add(1) == 2 {
					select {
					case secondAttempt <- struct{}{}:
					default:
					}
				}
				return nil, &AttemptError{Kind: ErrKindCapacity, Message: "Out of host capacity."}
			},
		}, nil
	})
	eng2.sleepFunc = func(ctx context.Context, wake <-chan struct{}, d time.Duration) (bool, bool) {
		select {
		case enteredSleep <- struct{}{}:
		default:
		}
		return defaultSleep(ctx, wake, d)
	}

	if _, err := eng2.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	<-enteredSleep

	if _, err := eng2.ProbeOnce(context.Background()); err != nil {
		t.Fatalf("ProbeOnce wake failed: %v", err)
	}

	select {
	case <-secondAttempt:
	case <-time.After(2 * time.Second):
		t.Fatal("ProbeOnce did not wake sleeping loop")
	}

	eng2.Stop()
}

func TestEngine_StartValidationAndAlreadyRunning(t *testing.T) {
	preset := defaultTestPreset()
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)

	// Missing SubnetID
	cfg.Update(func(c *config.AppConfig) {
		c.Presets[0].SubnetID = ""
	})
	eng := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return &fakeCloudClient{}, nil
	})
	if _, err := eng.Start(); err == nil {
		t.Fatal("expected error when SubnetID is missing")
	}

	// Restore valid preset, start, and verify second Start returns ErrAlreadyRunning.
	cfg.Update(func(c *config.AppConfig) {
		c.Presets[0].SubnetID = "ocid1.subnet.oc1..ok"
	})
	if _, err := eng.Start(); err != nil {
		t.Fatalf("unexpected Start error: %v", err)
	}
	defer eng.Stop()

	if _, err := eng.Start(); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning, got %v", err)
	}
}

func TestLogHub_RingBufferSSEBroadcastAndFileRotation(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "logs", "sniper.log")

	// Small ring capacity (3) and small maxFileBytes (120 bytes) with 2 backups.
	hub, err := NewLogHub(logPath, 3, 120, 2)
	if err != nil {
		t.Fatalf("NewLogHub failed: %v", err)
	}
	hub.stdout = io.Discard
	defer func() { _ = hub.Close() }()

	if hub.FilePath() != logPath {
		t.Fatalf("expected FilePath %q, got %q", logPath, hub.FilePath())
	}

	// Subscribe an active listener and a slow listener that never drains.
	ch, unsub := hub.Subscribe()
	defer unsub()
	slowCh, slowUnsub := hub.Subscribe()
	defer slowUnsub()

	// Write enough messages to overflow both ring buffer (3) and subscriber buffer (64) and trigger rotation.
	for i := 1; i <= 70; i++ {
		hub.Info("log message number %02d padding-for-rotation-check", i)
	}

	// Verify ring buffer retains only last 3 entries in chronological order.
	recent := hub.Recent(0)
	if len(recent) != 3 {
		t.Fatalf("expected 3 entries in ring buffer, got %d", len(recent))
	}
	if !strings.Contains(recent[0].Message, "68") || !strings.Contains(recent[2].Message, "70") {
		t.Fatalf("unexpected ring buffer entries: %+v", recent)
	}

	// Verify Recent(2) returns last 2.
	recent2 := hub.Recent(2)
	if len(recent2) != 2 || !strings.Contains(recent2[0].Message, "69") || !strings.Contains(recent2[1].Message, "70") {
		t.Fatalf("unexpected Recent(2): %+v", recent2)
	}

	// Verify slow subscriber never blocked logging and has latest events buffered.
	if len(slowCh) != subscriberBufSize {
		t.Fatalf("expected slow subscriber channel to be full (%d), got %d", subscriberBufSize, len(slowCh))
	}

	// Drain ch and verify BroadcastStatus delivers status event.
	for len(ch) > 0 {
		<-ch
	}
	hub.BroadcastStatus(config.SniperStatus{
		State:    config.StateRunning,
		Attempts: 7,
	})
	select {
	case ev := <-ch:
		if ev.Type != "status" || ev.Status == nil || ev.Status.State != config.StateRunning || ev.Status.Attempts != 7 {
			t.Fatalf("unexpected status event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("did not receive status event")
	}

	// Verify file rotation created main file, .1, and .2, and did NOT create .3.
	for _, p := range []string{logPath, logPath + ".1", logPath + ".2"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected rotated log file %s to exist: %v", p, err)
		}
		if info.Size() == 0 {
			t.Fatalf("expected log file %s to be non-empty", p)
		}
	}
	if _, err := os.Stat(logPath + ".3"); !os.IsNotExist(err) {
		t.Fatalf("expected %s.3 not to exist (backupCount=2)", logPath)
	}

	// Verify Clear empties ring buffer.
	hub.Clear()
	if got := hub.Recent(0); len(got) != 0 {
		t.Fatalf("expected 0 entries after Clear, got %d", len(got))
	}

	// Verify AttemptError Error() & Unwrap().
	baseErr := errors.New("root cause")
	ae := &AttemptError{
		Kind:         ErrKindFatal,
		StatusCode:   400,
		Code:         "InvalidParameter",
		Message:      "bad subnet",
		OpcRequestID: "req-1",
		Err:          baseErr,
	}
	if !errors.Is(ae, baseErr) {
		t.Fatal("AttemptError.Unwrap did not preserve wrapped error")
	}
	if !strings.Contains(ae.Error(), "InvalidParameter") || !strings.Contains(ae.Error(), "req-1") {
		t.Fatalf("unexpected AttemptError string: %s", ae.Error())
	}

	// Close should close subscriber channels cleanly.
	if err := hub.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	// Ensure no panic logging after close.
	hub.Warn("after close %s", fmt.Sprintf("ok"))
}

func TestEngine_AliveCheckThrottledAcrossCapacityRetries(t *testing.T) {
	// Part 1: Default aliveCheckEveryN (10) -> 5 consecutive capacity retries + 1 success only checks FindAliveInstance ONCE.
	preset := defaultTestPreset()
	preset.Retry.MinIntervalSec = 30
	preset.Retry.MaxIntervalSec = 30
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	var findAliveCalls atomic.Int32
	var launchCalls atomic.Int32
	client := &fakeCloudClient{
		findAliveFn: func(_ context.Context, _, _ string) (*config.SniperResult, error) {
			findAliveCalls.Add(1)
			return nil, nil
		},
		launchFn: func(_ context.Context, _ config.Preset, ad string) (*config.SniperResult, error) {
			n := launchCalls.Add(1)
			if n <= 5 {
				return nil, &AttemptError{
					Kind:       ErrKindCapacity,
					StatusCode: 500,
					Code:       "InternalError",
					Message:    "Out of host capacity.",
				}
			}
			return &config.SniperResult{
				InstanceID:         "ocid1.instance.oc1..throttled-ok",
				DisplayName:        preset.DisplayName,
				LifecycleState:     "PROVISIONING",
				AvailabilityDomain: ad,
			}, nil
		},
	}

	eng := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	st := waitUntilStopped(t, eng)
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded, got %s", st.State)
	}
	if st.Attempts != 6 || st.CapacityErrors != 5 {
		t.Fatalf("expected 6 attempts / 5 capacity errors, got %d / %d", st.Attempts, st.CapacityErrors)
	}
	if got := findAliveCalls.Load(); got != 1 {
		t.Fatalf("expected FindAliveInstance called ONCE across 5 capacity retries + 1 success, got %d", got)
	}

	// Part 2: After aliveCheckEveryN attempts, FindAliveInstance is called again.
	clock2 := newFakeClock(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC))
	var findAliveCalls2 atomic.Int32
	var launchCalls2 atomic.Int32
	client2 := &fakeCloudClient{
		findAliveFn: func(_ context.Context, _, _ string) (*config.SniperResult, error) {
			findAliveCalls2.Add(1)
			return nil, nil
		},
		launchFn: func(_ context.Context, _ config.Preset, ad string) (*config.SniperResult, error) {
			n := launchCalls2.Add(1)
			if n <= 5 {
				return nil, &AttemptError{
					Kind:       ErrKindCapacity,
					StatusCode: 500,
					Code:       "InternalError",
					Message:    "Out of host capacity.",
				}
			}
			return &config.SniperResult{
				InstanceID:         "ocid1.instance.oc1..rechecked-ok",
				DisplayName:        preset.DisplayName,
				LifecycleState:     "PROVISIONING",
				AvailabilityDomain: ad,
			}, nil
		},
	}

	eng2 := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client2, nil
	})
	eng2.aliveCheckEveryN = 5
	eng2.nowFunc = clock2.Now
	eng2.sleepFunc = clock2.Sleep

	if _, err := eng2.Start(); err != nil {
		t.Fatalf("Start (eng2) failed: %v", err)
	}
	st2 := waitUntilStopped(t, eng2)
	if st2.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded, got %s", st2.State)
	}
	if got := findAliveCalls2.Load(); got != 2 {
		t.Fatalf("expected FindAliveInstance called twice after aliveCheckEveryN=5 attempts, got %d", got)
	}
}

func TestEngine_BudgetExhaustedWaitsGracefully(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.Max429Streak = 2
	preset.Retry.MaxNetworkErrorStreak = 2
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))

	var attempt atomic.Int32
	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, ad string) (*config.SniperResult, error) {
			switch attempt.Add(1) {
			case 1:
				return nil, &AttemptError{
					Kind:       ErrKindBudget,
					Message:    "hourly OCI API budget reached",
					RetryAfter: 7 * time.Minute,
				}
			case 2:
				// RetryAfter <= 0 should fall back to default 5 minutes.
				return nil, &AttemptError{
					Kind:    ErrKindBudget,
					Message: "hourly OCI API budget reached",
				}
			default:
				return &config.SniperResult{
					InstanceID:         "ocid1.instance.oc1..budget-ok",
					DisplayName:        preset.DisplayName,
					LifecycleState:     "PROVISIONING",
					AvailabilityDomain: ad,
				}, nil
			}
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	st := waitUntilStopped(t, eng)
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded after budget pause, got %s (lastError=%q)", st.State, st.LastError)
	}
	if st.Attempts != 3 || st.RateLimitHits != 0 || st.NetworkErrors != 0 || st.CapacityErrors != 0 {
		t.Fatalf("unexpected status counters: attempts=%d 429=%d net=%d cap=%d",
			st.Attempts, st.RateLimitHits, st.NetworkErrors, st.CapacityErrors)
	}

	wantSleeps := []time.Duration{7 * time.Minute, 5 * time.Minute}
	gotSleeps := clock.Sleeps()
	if len(gotSleeps) != len(wantSleeps) || gotSleeps[0] != wantSleeps[0] || gotSleeps[1] != wantSleeps[1] {
		t.Fatalf("expected budget sleeps %v, got %v", wantSleeps, gotSleeps)
	}

	msgs := notifier.Messages()
	if len(msgs) != 1 || msgs[0].Event != NotifySuccess {
		t.Fatalf("expected only NotifySuccess (no fatal error notification), got %+v", msgs)
	}

	foundBudgetLog := false
	for _, entry := range hub.Recent(0) {
		if strings.Contains(entry.Message, "已达到全局每小时 OCI API 安全预算上限") {
			foundBudgetLog = true
			break
		}
	}
	if !foundBudgetLog {
		t.Fatal("expected Chinese budget pause log message to be recorded")
	}
}

func TestEngine_ProbeOnceBlockedDuring429Cooldown(t *testing.T) {
	preset := defaultTestPreset()
	preset.Retry.Backoff429BaseSec = 600
	preset.Retry.Max429Streak = 3
	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)

	var launchCalls atomic.Int32
	var sleepWoken atomic.Bool
	enteredCooldown := make(chan time.Duration, 1)

	client := &fakeCloudClient{
		launchFn: func(_ context.Context, _ config.Preset, _ string) (*config.SniperResult, error) {
			launchCalls.Add(1)
			return nil, &AttemptError{
				Kind:       ErrKindRateLimit,
				StatusCode: 429,
				Code:       "TooManyRequests",
				Message:    "Too many requests",
				RetryAfter: 1800 * time.Second,
			}
		},
	}

	eng := NewEngine(cfg, hub, nil, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.sleepFunc = func(ctx context.Context, wake <-chan struct{}, d time.Duration) (bool, bool) {
		select {
		case enteredCooldown <- d:
		default:
		}
		woken, canceled := defaultSleep(ctx, wake, d)
		if woken {
			sleepWoken.Store(true)
		}
		return woken, canceled
	}

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer eng.Stop()

	select {
	case gotDur := <-enteredCooldown:
		if gotDur != 1800*time.Second {
			t.Fatalf("expected RetryAfter (1800s) to override shorter 600s backoff, got %v", gotDur)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("engine did not enter 429 cooldown sleep")
	}

	st, err := eng.ProbeOnce(context.Background())
	if err == nil {
		t.Fatal("expected ProbeOnce to return an error during StateCooling429")
	}
	if !strings.Contains(err.Error(), "429") {
		t.Fatalf("expected 429 cooldown error message, got %q", err.Error())
	}
	if st.State != config.StateCooling429 {
		t.Fatalf("expected status StateCooling429, got %s", st.State)
	}

	// Give the goroutine a brief moment to verify cooldown sleep was NOT interrupted.
	time.Sleep(50 * time.Millisecond)
	if got := launchCalls.Load(); got != 1 {
		t.Fatalf("expected no additional launch attempts during 429 cooldown, got %d", got)
	}
	if sleepWoken.Load() {
		t.Fatal("ProbeOnce must not wake the 429 cooldown sleep")
	}
	if eng.Status().State != config.StateCooling429 {
		t.Fatalf("expected engine to remain in StateCooling429, got %s", eng.Status().State)
	}
}

func TestAttemptError_FriendlyMessage(t *testing.T) {
	cases := []struct {
		name     string
		ae       *AttemptError
		contains string
	}{
		{
			name: "capacity",
			ae: &AttemptError{
				Kind:         ErrKindCapacity,
				StatusCode:   500,
				Code:         "InternalError",
				Message:      "Out of host capacity.",
				OpcRequestID: "abc/def",
			},
			contains: "当前可用区暂时缺货",
		},
		{
			name: "rate_limit",
			ae: &AttemptError{
				Kind:       ErrKindRateLimit,
				StatusCode: 429,
				Code:       "TooManyRequests",
				Message:    "Too many requests for the user",
			},
			contains: "触发甲骨文接口限流",
		},
		{
			name: "network_timeout",
			ae: &AttemptError{
				Kind:    ErrKindNetwork,
				Message: "context deadline exceeded",
			},
			contains: "连接甲骨文服务器超时",
		},
		{
			name: "fatal_limit",
			ae: &AttemptError{
				Kind:       ErrKindFatal,
				StatusCode: 400,
				Code:       "LimitExceeded",
				Message:    "Service limit reached",
			},
			contains: "账号资源配额已满",
		},
		{
			name: "fatal_ipv6",
			ae: &AttemptError{
				Kind:       ErrKindFatal,
				StatusCode: 400,
				Code:       "InvalidParameter",
				Message:    "Subnet does not have IPv6 enabled",
			},
			contains: "IPv6 参数校验失败",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.ae.FriendlyMessage()
			if !strings.Contains(got, tc.contains) {
				t.Fatalf("FriendlyMessage() = %q, want substring %q", got, tc.contains)
			}
			if strings.Contains(got, "opc-request-id") {
				t.Fatalf("FriendlyMessage() should not contain opc-request-id: %q", got)
			}
		})
	}
}

func TestEngine_InPlaceUpgradeRetriesCapacityThenSucceeds(t *testing.T) {
	preset := defaultTestPreset()
	preset.Mode = config.PresetModeUpgrade
	preset.TargetInstanceID = "ocid1.instance.oc1.ap-tokyo-1.target"
	preset.AvailabilityDomains = nil
	preset.SubnetID = ""
	preset.ImageID = ""
	preset.Shape = "VM.Standard.A1.Flex"
	preset.OCPUs = 4
	preset.MemoryInGBs = 24

	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}
	clock := newFakeClock(time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC))

	var upgradeCalls atomic.Int32
	client := &fakeCloudClient{
		getInstanceFn: func(_ context.Context, id string) (*config.SniperResult, error) {
			return &config.SniperResult{
				InstanceID:     id,
				DisplayName:    "ARM",
				LifecycleState: "RUNNING",
				Shape:          "VM.Standard.A1.Flex",
				OCPUs:          2,
				MemoryInGBs:    12,
			}, nil
		},
		upgradeFn: func(_ context.Context, p config.Preset) (*config.SniperResult, error) {
			if upgradeCalls.Add(1) < 3 {
				return nil, &AttemptError{
					Kind:       ErrKindCapacity,
					StatusCode: 500,
					Code:       "InternalError",
					Message:    "Out of host capacity.",
				}
			}
			return &config.SniperResult{
				InstanceID:     p.TargetInstanceID,
				DisplayName:    "ARM",
				LifecycleState: "STOPPING",
				Shape:          p.Shape,
				OCPUs:          p.OCPUs,
				MemoryInGBs:    p.MemoryInGBs,
			}, nil
		},
		waitIPFn: func(_ context.Context, _ string, _ time.Duration) (string, string, string, string, error) {
			return "RUNNING", "168.110.27.54", "10.0.0.174", "2603:c021::1", nil
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	eng.nowFunc = clock.Now
	eng.sleepFunc = clock.Sleep

	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start upgrade failed: %v", err)
	}
	st := waitUntilStopped(t, eng)
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded, got %s (lastError=%q)", st.State, st.LastError)
	}
	if st.Attempts != 3 || st.CapacityErrors != 2 {
		t.Fatalf("expected 3 attempts & 2 capacity errors, got %d / %d", st.Attempts, st.CapacityErrors)
	}
	if st.Result == nil || st.Result.OCPUs != 4 || st.Result.MemoryInGBs != 24 || st.Result.IPv6Address != "2603:c021::1" {
		t.Fatalf("unexpected upgrade result: %+v", st.Result)
	}
	msgs := notifier.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Title, "原地升级成功") {
		t.Fatalf("expected upgrade success notification, got %+v", msgs)
	}
}

func TestEngine_InPlaceUpgradeSkipsWhenAlreadySatisfied(t *testing.T) {
	preset := defaultTestPreset()
	preset.Mode = config.PresetModeUpgrade
	preset.TargetInstanceID = "ocid1.instance.oc1.ap-tokyo-1.already4c"
	preset.AvailabilityDomains = nil
	preset.SubnetID = ""
	preset.ImageID = ""
	preset.Shape = "VM.Standard.A1.Flex"
	preset.OCPUs = 4
	preset.MemoryInGBs = 24

	cfg := newFakeConfigProvider(preset)
	hub := newSilentLogHub(t)
	notifier := &fakeNotifier{}

	var upgradeCalls atomic.Int32
	client := &fakeCloudClient{
		getInstanceFn: func(_ context.Context, id string) (*config.SniperResult, error) {
			return &config.SniperResult{
				InstanceID:     id,
				DisplayName:    "ARM",
				LifecycleState: "RUNNING",
				Shape:          "VM.Standard.A1.Flex",
				OCPUs:          4,
				MemoryInGBs:    24,
			}, nil
		},
		upgradeFn: func(_ context.Context, _ config.Preset) (*config.SniperResult, error) {
			upgradeCalls.Add(1)
			return nil, errors.New("should not call upgrade when already satisfied")
		},
	}

	eng := NewEngine(cfg, hub, notifier, func(_ config.OCIConfig, _ string) (CloudClient, error) {
		return client, nil
	})
	if _, err := eng.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	st := waitUntilStopped(t, eng)
	if st.State != config.StateSucceeded {
		t.Fatalf("expected StateSucceeded, got %s", st.State)
	}
	if upgradeCalls.Load() != 0 {
		t.Fatalf("expected 0 upgrade calls when already 4C/24G, got %d", upgradeCalls.Load())
	}
}
