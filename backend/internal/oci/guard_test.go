package oci

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

func TestRateGuard_GlobalPacingAndCancel(t *testing.T) {
	cfg := config.DefaultRateLimitConfig()
	cfg.MinRequestGapMs = 60
	cfg.MaxRequestsPerHour = 100

	g := NewRateGuard(func() config.RateLimitConfig { return cfg })

	start := time.Now()
	if err := g.Acquire(context.Background(), CategoryLaunch); err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if err := g.Acquire(context.Background(), CategoryDiscover); err != nil {
		t.Fatalf("second Acquire failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 45*time.Millisecond {
		t.Errorf("expected second Acquire to wait for pacing gap (~60ms), elapsed=%v", elapsed)
	}

	// Third Acquire with a short canceled context should fail without recording a call.
	cfg.MinRequestGapMs = 500
	// Force nextAllowedAt into the future by acquiring once more at current gap or setting nextAllowedAt.
	g.mu.Lock()
	g.nextAllowedAt = time.Now().Add(400 * time.Millisecond)
	g.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := g.Acquire(ctx, CategoryTest)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded during pacing wait, got: %v", err)
	}

	st := g.Status()
	if st.RequestsLastHour != 2 {
		t.Errorf("canceled Acquire must not be recorded; got RequestsLastHour=%d, want 2", st.RequestsLastHour)
	}
	if st.ByCategory[CategoryTest] != 0 {
		t.Errorf("canceled Acquire must not increment CategoryTest; got %d", st.ByCategory[CategoryTest])
	}
}

func TestRateGuard_HourlyBudgetAndWindowExpiry(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.Local)
	cfg := config.RateLimitConfig{
		MaxRequestsPerHour:   3,
		MinRequestGapMs:      0,
		DiscoverCacheSec:     600,
		ActionCooldownSec:    30,
		ProbeCooldownSec:     60,
		Global429CooldownSec: 900,
	}

	g := NewRateGuard(func() config.RateLimitConfig { return cfg })
	g.nowFunc = func() time.Time { return now }

	// Record 3 calls spread across 2 minutes.
	for i := 0; i < 3; i++ {
		if err := g.Acquire(context.Background(), CategoryLaunch); err != nil {
			t.Fatalf("Acquire #%d failed: %v", i+1, err)
		}
		now = now.Add(30 * time.Second)
	}

	// 4th call within the hour must be rejected with IsBudget.
	err := g.Acquire(context.Background(), CategoryDiscover)
	var rgErr *RateGuardError
	if !errors.As(err, &rgErr) {
		t.Fatalf("expected *RateGuardError, got: %v", err)
	}
	if !rgErr.IsBudget || rgErr.Is429 || rgErr.IsCooldown {
		t.Fatalf("expected IsBudget=true only, got: %+v", rgErr)
	}
	if rgErr.RetryAfter < 5*time.Second {
		t.Errorf("expected RetryAfter >= 5s, got %v", rgErr.RetryAfter)
	}
	if !strings.Contains(rgErr.Reason, "3/3") {
		t.Errorf("expected Reason to include 3/3 quota details, got %q", rgErr.Reason)
	}

	// Near-expiry floor check: 1 second before earliest event expires, RetryAfter must still be >= 5s.
	now = time.Date(2026, 12, 21, 10, 59, 59, 0, time.Local)
	err = g.Acquire(context.Background(), CategoryLaunch)
	if !errors.As(err, &rgErr) || !rgErr.IsBudget {
		t.Fatalf("expected budget error right before expiry, got: %v", err)
	}
	if rgErr.RetryAfter != 5*time.Second {
		t.Errorf("expected minimum 5s RetryAfter floor, got %v", rgErr.RetryAfter)
	}

	// Advance clock to exactly 1 hour after the 1st event -> earliest event pruned, 1 slot opens.
	now = time.Date(2026, 12, 21, 11, 0, 0, 0, time.Local)
	if err := g.Acquire(context.Background(), CategoryTest); err != nil {
		t.Fatalf("expected Acquire to succeed after oldest event expired, got: %v", err)
	}

	st := g.Status()
	if st.RequestsLastHour != 3 || st.BudgetRemainingHour != 0 {
		t.Errorf("unexpected hourly stats after rollover: lastHour=%d remaining=%d", st.RequestsLastHour, st.BudgetRemainingHour)
	}
	if st.RequestsToday != 4 {
		t.Errorf("expected RequestsToday=4, got %d", st.RequestsToday)
	}

	// Advance to next local calendar day -> daily counter resets.
	now = time.Date(2026, 12, 22, 0, 1, 0, 0, time.Local)
	st = g.Status()
	if st.RequestsToday != 0 {
		t.Errorf("expected RequestsToday to reset on new calendar day, got %d", st.RequestsToday)
	}

	// Unlimited budget mode (MaxRequestsPerHour == 0).
	cfg.MaxRequestsPerHour = 0
	st = g.Status()
	if st.BudgetRemainingHour != -1 {
		t.Errorf("expected BudgetRemainingHour=-1 when unlimited, got %d", st.BudgetRemainingHour)
	}
}

func TestRateGuard_Global429BlocksAllCategories(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.Local)
	cfg := config.DefaultRateLimitConfig()
	cfg.MinRequestGapMs = 0
	cfg.Global429CooldownSec = 300

	g := NewRateGuard(func() config.RateLimitConfig { return cfg })
	g.nowFunc = func() time.Time { return now }

	// Trigger with duration <= 0 uses configured Global429CooldownSec (300s).
	g.TriggerGlobal429(0)

	// Calling TriggerGlobal429 with a shorter duration must NOT shrink existing cooldown.
	g.TriggerGlobal429(30 * time.Second)

	categories := []string{
		CategoryLaunch,
		CategoryInstanceCheck,
		CategoryDiscover,
		CategoryPreflight,
		CategoryTest,
		CategoryIPWait,
	}
	for _, cat := range categories {
		err := g.Acquire(context.Background(), cat)
		var rgErr *RateGuardError
		if !errors.As(err, &rgErr) || !rgErr.Is429 {
			t.Fatalf("category %q: expected RateGuardError{Is429:true}, got %v", cat, err)
		}
		if rgErr.RetryAfter != 300*time.Second {
			t.Errorf("category %q: RetryAfter = %v, want 300s", cat, rgErr.RetryAfter)
		}
	}

	// TryBeginAction must also be blocked during global 429 cooldown.
	if _, err := g.TryBeginAction("test", 30*time.Second); err == nil {
		t.Fatal("expected TryBeginAction to fail during global 429 lock")
	} else {
		var rgErr *RateGuardError
		if !errors.As(err, &rgErr) || !rgErr.Is429 {
			t.Fatalf("expected Is429 error from TryBeginAction, got %v", err)
		}
	}

	// Extend cooldown further.
	g.TriggerGlobal429(600 * time.Second)
	st := g.Status()
	if st.Global429Until == nil || !st.Global429Until.Equal(now.Add(600*time.Second)) {
		t.Fatalf("expected Global429Until=%v, got %v", now.Add(600*time.Second), st.Global429Until)
	}

	// Advance past 600s -> lock cleared.
	now = now.Add(600 * time.Second)
	if err := g.Acquire(context.Background(), CategoryLaunch); err != nil {
		t.Fatalf("expected Acquire to succeed after 429 cooldown expired, got: %v", err)
	}
	if g.Status().Global429Until != nil {
		t.Errorf("expected Global429Until=nil after expiry, got %v", g.Status().Global429Until)
	}
}

func TestRateGuard_ActionCooldownAndInFlightDedup(t *testing.T) {
	now := time.Date(2026, 12, 21, 14, 0, 0, 0, time.Local)
	g := NewRateGuard(nil)
	g.nowFunc = func() time.Time { return now }

	release, err := g.TryBeginAction("preflight", 30*time.Second)
	if err != nil {
		t.Fatalf("TryBeginAction failed: %v", err)
	}

	// Second concurrent call on the same action must be rejected as in-flight.
	_, err = g.TryBeginAction("preflight", 30*time.Second)
	var rgErr *RateGuardError
	if !errors.As(err, &rgErr) || !rgErr.IsCooldown {
		t.Fatalf("expected in-flight RateGuardError{IsCooldown:true}, got: %v", err)
	}
	if rgErr.RetryAfter != 3*time.Second {
		t.Errorf("expected in-flight RetryAfter=3s, got %v", rgErr.RetryAfter)
	}

	// Different action can still run concurrently.
	relOther, err := g.TryBeginAction("test", 30*time.Second)
	if err != nil {
		t.Fatalf("different action should not be blocked by preflight in-flight: %v", err)
	}
	relOther(false)

	// Releasing with markCooldown=false clears in-flight without imposing cooldown.
	release(false)
	release2, err := g.TryBeginAction("preflight", 30*time.Second)
	if err != nil {
		t.Fatalf("expected immediate retry after release(false), got: %v", err)
	}

	// Release with markCooldown=true starts the 30s cooldown; subsequent duplicate calls are no-ops.
	release2(true)
	release2(false)

	now = now.Add(10 * time.Second)
	_, err = g.TryBeginAction("preflight", 30*time.Second)
	if !errors.As(err, &rgErr) || !rgErr.IsCooldown {
		t.Fatalf("expected cooldown rejection, got: %v", err)
	}
	if rgErr.RetryAfter != 20*time.Second {
		t.Errorf("expected remaining cooldown 20s, got %v", rgErr.RetryAfter)
	}

	// Advance past remaining 20s -> allowed again.
	now = now.Add(20 * time.Second)
	release3, err := g.TryBeginAction("preflight", 30*time.Second)
	if err != nil {
		t.Fatalf("expected action allowed after cooldown elapsed, got: %v", err)
	}
	release3(true)
}

func TestRateGuard_DiscoverCacheHitExpiryAndDeepCopy(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local)
	cfg := config.DefaultRateLimitConfig()
	cfg.DiscoverCacheSec = 120

	g := NewRateGuard(func() config.RateLimitConfig { return cfg })
	g.nowFunc = func() time.Time { return now }

	key := "ap-tokyo-1|VM.Standard.A1.Flex|ocid1.tenancy.oc1..test"
	if res, ok := g.GetDiscoverCache(key); ok || res != nil {
		t.Fatalf("expected cache miss initially, got %+v, %v", res, ok)
	}

	orig := &DiscoverResult{
		Region:              "ap-tokyo-1",
		AvailabilityDomains: []string{"AD-1", "AD-2"},
		FaultDomains:        []string{"FD-1"},
		Subnets:             []SubnetItem{{ID: "sub-1", DisplayName: "public"}},
		Images:              []ImageItem{{ID: "img-1", DisplayName: "Ubuntu"}},
		Instances:           []InstanceSummary{{ID: "inst-1", DisplayName: "ARM"}},
		FromCache:           false,
	}
	g.SetDiscoverCache(key, orig)

	// Mutating original must not affect cached copy.
	orig.AvailabilityDomains[0] = "MUTATED"

	cached, ok := g.GetDiscoverCache(key)
	if !ok || cached == nil {
		t.Fatal("expected cache hit")
	}
	if !cached.FromCache {
		t.Error("expected FromCache=true on cached result")
	}
	if cached.CachedUntil == nil || !cached.CachedUntil.Equal(now.Add(120*time.Second)) {
		t.Errorf("unexpected CachedUntil: %v", cached.CachedUntil)
	}
	if cached.AvailabilityDomains[0] != "AD-1" {
		t.Errorf("cache was mutated via original slice: %v", cached.AvailabilityDomains)
	}

	// Mutating returned copy must not affect subsequent reads.
	cached.Subnets[0].DisplayName = "HACKED"
	cached2, ok := g.GetDiscoverCache(key)
	if !ok || cached2.Subnets[0].DisplayName != "public" {
		t.Errorf("cache was mutated via returned copy: %+v", cached2)
	}

	// Advance past TTL -> expired.
	now = now.Add(120 * time.Second)
	if res, ok := g.GetDiscoverCache(key); ok || res != nil {
		t.Fatalf("expected cache miss after TTL expiry, got %+v, %v", res, ok)
	}
}

func TestRateGuard_StatusTelemetry(t *testing.T) {
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.Local)
	cfg := config.RateLimitConfig{
		MaxRequestsPerHour:   50,
		MinRequestGapMs:      0,
		DiscoverCacheSec:     600,
		ActionCooldownSec:    30,
		ProbeCooldownSec:     60,
		Global429CooldownSec: 900,
	}

	g := NewRateGuard(func() config.RateLimitConfig { return cfg })
	g.nowFunc = func() time.Time { return now }

	// 1 request 2 minutes ago (in last hour, NOT in last minute)
	if err := g.Acquire(context.Background(), CategoryDiscover); err != nil {
		t.Fatalf("Acquire 1 failed: %v", err)
	}
	now = now.Add(2 * time.Minute)

	// 2 requests now (in last minute and last hour)
	if err := g.Acquire(context.Background(), CategoryLaunch); err != nil {
		t.Fatalf("Acquire 2 failed: %v", err)
	}
	if err := g.Acquire(context.Background(), CategoryLaunch); err != nil {
		t.Fatalf("Acquire 3 failed: %v", err)
	}

	// Set two discover cache entries with different expiries.
	g.SetDiscoverCache("k1", &DiscoverResult{Region: "ap-tokyo-1"})
	now = now.Add(10 * time.Second)
	g.SetDiscoverCache("k2", &DiscoverResult{Region: "us-ashburn-1"})
	expectedLatestCache := now.Add(600 * time.Second)

	// Mark probe cooldown.
	rel, err := g.TryBeginAction("probe", 60*time.Second)
	if err != nil {
		t.Fatalf("TryBeginAction probe failed: %v", err)
	}
	rel(true)

	now = now.Add(15 * time.Second)

	st := g.Status()
	if st.RequestsLastMinute != 2 {
		t.Errorf("RequestsLastMinute = %d, want 2", st.RequestsLastMinute)
	}
	if st.RequestsLastHour != 3 {
		t.Errorf("RequestsLastHour = %d, want 3", st.RequestsLastHour)
	}
	if st.RequestsToday != 3 {
		t.Errorf("RequestsToday = %d, want 3", st.RequestsToday)
	}
	if st.MaxRequestsPerHour != 50 {
		t.Errorf("MaxRequestsPerHour = %d, want 50", st.MaxRequestsPerHour)
	}
	if st.BudgetRemainingHour != 47 {
		t.Errorf("BudgetRemainingHour = %d, want 47", st.BudgetRemainingHour)
	}
	if st.ByCategory == nil {
		t.Fatal("expected non-nil ByCategory map")
	}
	if st.ByCategory[CategoryLaunch] != 2 || st.ByCategory[CategoryDiscover] != 1 {
		t.Errorf("unexpected ByCategory: %+v", st.ByCategory)
	}
	// Mutating returned ByCategory must not mutate guard state.
	st.ByCategory[CategoryLaunch] = 999
	if g.Status().ByCategory[CategoryLaunch] != 2 {
		t.Error("Status().ByCategory must return a cloned map")
	}
	if st.LastRequestAt == nil {
		t.Fatal("expected non-nil LastRequestAt")
	}
	if st.Global429Until != nil {
		t.Errorf("expected nil Global429Until when inactive, got %v", st.Global429Until)
	}
	if st.DiscoverCachedUntil == nil || !st.DiscoverCachedUntil.Equal(expectedLatestCache) {
		t.Errorf("DiscoverCachedUntil = %v, want %v", st.DiscoverCachedUntil, expectedLatestCache)
	}
	for _, key := range []string{"discover", "test", "preflight", "probe"} {
		if _, ok := st.Cooldowns[key]; !ok {
			t.Errorf("missing cooldown key %q in Status().Cooldowns", key)
		}
	}
	if st.Cooldowns["probe"] != 45 {
		t.Errorf("Cooldowns[probe] = %d, want 45", st.Cooldowns["probe"])
	}
	if st.Cooldowns["discover"] != 0 || st.Cooldowns["test"] != 0 || st.Cooldowns["preflight"] != 0 {
		t.Errorf("expected 0 remaining cooldown for unused actions, got %+v", st.Cooldowns)
	}
}

func TestRateGuard_ConcurrentBudgetEnforcement(t *testing.T) {
	cfg := config.RateLimitConfig{
		MaxRequestsPerHour:   5,
		MinRequestGapMs:      5,
		DiscoverCacheSec:     600,
		ActionCooldownSec:    30,
		ProbeCooldownSec:     60,
		Global429CooldownSec: 900,
	}
	g := NewRateGuard(func() config.RateLimitConfig { return cfg })

	const workers = 12
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		allowed  int
		rejected int
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := g.Acquire(context.Background(), CategoryLaunch)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				allowed++
			} else {
				var rgErr *RateGuardError
				if errors.As(err, &rgErr) && rgErr.IsBudget {
					rejected++
				} else {
					t.Errorf("unexpected error: %v", err)
				}
			}
		}()
	}
	wg.Wait()

	if allowed != 5 || rejected != workers-5 {
		t.Fatalf("concurrent budget enforcement failed: allowed=%d rejected=%d (want 5 and %d)", allowed, rejected, workers-5)
	}
}
