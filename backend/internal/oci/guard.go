package oci

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

const (
	CategoryLaunch        = "launch"
	CategoryInstanceCheck = "instance_check"
	CategoryDiscover      = "discover"
	CategoryPreflight     = "preflight"
	CategoryTest          = "test"
	CategoryIPWait        = "ip_wait"
)

// RateGuardError represents a local rate-guard rejection before hitting OCI APIs.
type RateGuardError struct {
	Reason     string
	RetryAfter time.Duration
	Is429      bool
	IsBudget   bool
	IsCooldown bool
}

// Error implements the error interface.
func (e *RateGuardError) Error() string {
	if e == nil {
		return ""
	}
	return e.Reason
}

type rateEvent struct {
	at       time.Time
	category string
}

type discoverCacheEntry struct {
	result    *DiscoverResult
	expiresAt time.Time
}

// RateGuard enforces global OCI API pacing, hourly request budgets, global 429
// circuit-breaker locks, action cooldown/in-flight deduplication, and discover caching.
type RateGuard struct {
	mu          sync.Mutex
	cfgProvider func() config.RateLimitConfig
	nowFunc     func() time.Time

	hourEvents        []rateEvent
	todayKey          string
	todayCount        int
	byCategory        map[string]int
	lastRequestAt     time.Time
	nextAllowedAt     time.Time
	global429Until    time.Time
	inFlight          map[string]bool
	actionLastAt      map[string]time.Time
	actionCooldownDur map[string]time.Duration
	discoverCache     map[string]discoverCacheEntry
}

// NewRateGuard creates a new global OCI API RateGuard.
// If cfgProvider is nil, config.DefaultRateLimitConfig is used.
func NewRateGuard(cfgProvider func() config.RateLimitConfig) *RateGuard {
	if cfgProvider == nil {
		cfgProvider = config.DefaultRateLimitConfig
	}
	return &RateGuard{
		cfgProvider:       cfgProvider,
		nowFunc:           time.Now,
		byCategory:        make(map[string]int),
		inFlight:          make(map[string]bool),
		actionLastAt:      make(map[string]time.Time),
		actionCooldownDur: make(map[string]time.Duration),
		discoverCache:     make(map[string]discoverCacheEntry),
	}
}

func (g *RateGuard) now() time.Time {
	if g.nowFunc != nil {
		return g.nowFunc()
	}
	return time.Now()
}

func (g *RateGuard) getConfig() config.RateLimitConfig {
	if g.cfgProvider != nil {
		return g.cfgProvider()
	}
	return config.DefaultRateLimitConfig()
}

func (g *RateGuard) pruneLocked(now time.Time) {
	cutoff := now.Add(-time.Hour)
	keepIdx := 0
	for keepIdx < len(g.hourEvents) && !g.hourEvents[keepIdx].at.After(cutoff) {
		keepIdx++
	}
	if keepIdx > 0 {
		remaining := len(g.hourEvents) - keepIdx
		if remaining == 0 {
			g.hourEvents = g.hourEvents[:0]
		} else {
			copy(g.hourEvents, g.hourEvents[keepIdx:])
			g.hourEvents = g.hourEvents[:remaining]
		}
	}

	dayKey := now.Local().Format("2006-01-02")
	if g.todayKey != dayKey {
		g.todayKey = dayKey
		g.todayCount = 0
	}
}

func (g *RateGuard) recordEventLocked(now time.Time, category string) {
	if category == "" {
		category = "other"
	}
	g.hourEvents = append(g.hourEvents, rateEvent{at: now, category: category})
	g.todayCount++
	g.byCategory[category]++
	g.lastRequestAt = now
}

// Acquire gates an outbound OCI API request across global 429 cooldowns, hourly budget limits,
// and minimum request pacing gaps.
func (g *RateGuard) Acquire(ctx context.Context, category string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	g.mu.Lock()
	now := g.now()
	cfg := g.getConfig()

	if now.Before(g.global429Until) {
		rem := g.global429Until.Sub(now)
		g.mu.Unlock()
		return &RateGuardError{
			Is429:      true,
			RetryAfter: rem,
			Reason:     fmt.Sprintf("OCI 全局 429 冷却中，请等待 %s", formatDurationCN(rem)),
		}
	}

	g.pruneLocked(now)

	if cfg.MaxRequestsPerHour > 0 && len(g.hourEvents) >= cfg.MaxRequestsPerHour {
		retryAfter := g.hourEvents[0].at.Add(time.Hour).Sub(now)
		if retryAfter < 5*time.Second {
			retryAfter = 5 * time.Second
		}
		used := len(g.hourEvents)
		g.mu.Unlock()
		return &RateGuardError{
			IsBudget:   true,
			RetryAfter: retryAfter,
			Reason:     fmt.Sprintf("已达到每小时 OCI API 总请求上限 (%d/%d)，请等待 %s", used, cfg.MaxRequestsPerHour, formatDurationCN(retryAfter)),
		}
	}

	gap := time.Duration(cfg.MinRequestGapMs) * time.Millisecond
	if gap < 0 {
		gap = 0
	}
	slot := now
	if g.nextAllowedAt.After(slot) {
		slot = g.nextAllowedAt
	}
	expectedNext := slot.Add(gap)
	g.nextAllowedAt = expectedNext
	waitDur := slot.Sub(now)

	if waitDur <= 0 {
		g.recordEventLocked(now, category)
		g.mu.Unlock()
		return nil
	}
	g.mu.Unlock()

	timer := time.NewTimer(waitDur)
	select {
	case <-ctx.Done():
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		g.mu.Lock()
		if g.nextAllowedAt.Equal(expectedNext) {
			g.nextAllowedAt = slot
		}
		g.mu.Unlock()
		return ctx.Err()
	case <-timer.C:
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	now = g.now()
	cfg = g.getConfig()

	if now.Before(g.global429Until) {
		rem := g.global429Until.Sub(now)
		return &RateGuardError{
			Is429:      true,
			RetryAfter: rem,
			Reason:     fmt.Sprintf("OCI 全局 429 冷却中，请等待 %s", formatDurationCN(rem)),
		}
	}

	g.pruneLocked(now)

	if cfg.MaxRequestsPerHour > 0 && len(g.hourEvents) >= cfg.MaxRequestsPerHour {
		retryAfter := g.hourEvents[0].at.Add(time.Hour).Sub(now)
		if retryAfter < 5*time.Second {
			retryAfter = 5 * time.Second
		}
		return &RateGuardError{
			IsBudget:   true,
			RetryAfter: retryAfter,
			Reason:     fmt.Sprintf("已达到每小时 OCI API 总请求上限 (%d/%d)，请等待 %s", len(g.hourEvents), cfg.MaxRequestsPerHour, formatDurationCN(retryAfter)),
		}
	}

	g.recordEventLocked(now, category)
	return nil
}

// TriggerGlobal429 engages or extends the global 429 circuit-breaker lock.
// If duration <= 0, the configured Global429CooldownSec is used.
func (g *RateGuard) TriggerGlobal429(duration time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	if duration <= 0 {
		cfg := g.getConfig()
		sec := cfg.Global429CooldownSec
		if sec <= 0 {
			sec = config.DefaultRateLimitConfig().Global429CooldownSec
		}
		duration = time.Duration(sec) * time.Second
	}
	until := now.Add(duration)
	if until.After(g.global429Until) {
		g.global429Until = until
	}
}

// TryBeginAction deduplicates concurrent executions and enforces per-action cooldowns.
// The returned release callback is idempotent; passing markCooldown=true starts the cooldown window.
func (g *RateGuard) TryBeginAction(action string, cooldown time.Duration) (release func(markCooldown bool), err error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	if now.Before(g.global429Until) {
		rem := g.global429Until.Sub(now)
		return nil, &RateGuardError{
			Is429:      true,
			RetryAfter: rem,
			Reason:     fmt.Sprintf("OCI 全局 429 冷却中，请等待 %s", formatDurationCN(rem)),
		}
	}

	if g.inFlight[action] {
		return nil, &RateGuardError{
			IsCooldown: true,
			RetryAfter: 3 * time.Second,
			Reason:     "该操作正在执行中，请勿重复点击",
		}
	}

	if cooldown > 0 {
		if lastAt, ok := g.actionLastAt[action]; ok {
			until := lastAt.Add(cooldown)
			if now.Before(until) {
				rem := until.Sub(now)
				return nil, &RateGuardError{
					IsCooldown: true,
					RetryAfter: rem,
					Reason:     fmt.Sprintf("操作过于频繁，请 %d 秒后再试", ceilSeconds(rem)),
				}
			}
		}
	}

	g.inFlight[action] = true
	released := false
	release = func(markCooldown bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if released {
			return
		}
		released = true
		delete(g.inFlight, action)
		if markCooldown {
			g.actionLastAt[action] = g.now()
			if cooldown > 0 {
				g.actionCooldownDur[action] = cooldown
			}
		}
	}
	return release, nil
}

// GetDiscoverCache returns a deep copy of a non-expired cached DiscoverResult.
func (g *RateGuard) GetDiscoverCache(key string) (*DiscoverResult, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	entry, ok := g.discoverCache[key]
	if !ok || entry.result == nil {
		return nil, false
	}
	now := g.now()
	if !now.Before(entry.expiresAt) {
		delete(g.discoverCache, key)
		return nil, false
	}

	cloned := cloneDiscoverResult(entry.result)
	cloned.FromCache = true
	exp := entry.expiresAt
	cloned.CachedUntil = &exp
	return cloned, true
}

// SetDiscoverCache stores a deep copy of res in the discover cache using DiscoverCacheSec TTL.
func (g *RateGuard) SetDiscoverCache(key string, res *DiscoverResult) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if res == nil {
		delete(g.discoverCache, key)
		return
	}
	cfg := g.getConfig()
	if cfg.DiscoverCacheSec <= 0 {
		return
	}
	now := g.now()
	g.discoverCache[key] = discoverCacheEntry{
		result:    cloneDiscoverResult(res),
		expiresAt: now.Add(time.Duration(cfg.DiscoverCacheSec) * time.Second),
	}
}

// Status returns a live telemetry snapshot of OCI API usage, budgets, cache expiry, and cooldowns.
func (g *RateGuard) Status() config.OCIRateStatus {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := g.now()
	cfg := g.getConfig()
	g.pruneLocked(now)

	oneMinAgo := now.Add(-time.Minute)
	reqLastMin := 0
	for _, ev := range g.hourEvents {
		if ev.at.After(oneMinAgo) {
			reqLastMin++
		}
	}
	reqLastHour := len(g.hourEvents)

	budgetRemaining := -1
	if cfg.MaxRequestsPerHour > 0 {
		budgetRemaining = cfg.MaxRequestsPerHour - reqLastHour
		if budgetRemaining < 0 {
			budgetRemaining = 0
		}
	}

	byCat := make(map[string]int, len(g.byCategory))
	for k, v := range g.byCategory {
		byCat[k] = v
	}

	status := config.OCIRateStatus{
		RequestsLastMinute:  reqLastMin,
		RequestsLastHour:    reqLastHour,
		RequestsToday:       g.todayCount,
		MaxRequestsPerHour:  cfg.MaxRequestsPerHour,
		MinRequestGapMs:     cfg.MinRequestGapMs,
		BudgetRemainingHour: budgetRemaining,
		ByCategory:          byCat,
	}

	if !g.lastRequestAt.IsZero() {
		t := g.lastRequestAt
		status.LastRequestAt = &t
	}
	if g.global429Until.After(now) {
		t := g.global429Until
		status.Global429Until = &t
	}

	var latestCacheExpiry time.Time
	for k, entry := range g.discoverCache {
		if !now.Before(entry.expiresAt) {
			delete(g.discoverCache, k)
			continue
		}
		if entry.expiresAt.After(latestCacheExpiry) {
			latestCacheExpiry = entry.expiresAt
		}
	}
	if !latestCacheExpiry.IsZero() {
		t := latestCacheExpiry
		status.DiscoverCachedUntil = &t
	}

	cooldownActions := []struct {
		name       string
		defaultSec int
	}{
		{name: "discover", defaultSec: cfg.ActionCooldownSec},
		{name: "test", defaultSec: cfg.ActionCooldownSec},
		{name: "preflight", defaultSec: cfg.ActionCooldownSec},
		{name: "probe", defaultSec: cfg.ProbeCooldownSec},
	}
	cooldowns := make(map[string]int, len(cooldownActions))
	for _, a := range cooldownActions {
		remSec := 0
		if lastAt, ok := g.actionLastAt[a.name]; ok {
			cd := g.actionCooldownDur[a.name]
			if cd <= 0 && a.defaultSec > 0 {
				cd = time.Duration(a.defaultSec) * time.Second
			}
			if cd > 0 {
				until := lastAt.Add(cd)
				if now.Before(until) {
					remSec = ceilSeconds(until.Sub(now))
				}
			}
		}
		cooldowns[a.name] = remSec
	}
	status.Cooldowns = cooldowns

	return status
}

func cloneDiscoverResult(src *DiscoverResult) *DiscoverResult {
	if src == nil {
		return nil
	}
	dst := &DiscoverResult{
		Region:    src.Region,
		FromCache: src.FromCache,
	}
	if src.CachedUntil != nil {
		t := *src.CachedUntil
		dst.CachedUntil = &t
	}
	if src.AvailabilityDomains != nil {
		dst.AvailabilityDomains = append([]string(nil), src.AvailabilityDomains...)
	}
	if src.FaultDomains != nil {
		dst.FaultDomains = append([]string(nil), src.FaultDomains...)
	}
	if src.Subnets != nil {
		dst.Subnets = append([]SubnetItem(nil), src.Subnets...)
	}
	if src.Images != nil {
		dst.Images = append([]ImageItem(nil), src.Images...)
	}
	if src.Instances != nil {
		dst.Instances = append([]InstanceSummary(nil), src.Instances...)
	}
	return dst
}

func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		return 1
	}
	return secs
}

func formatDurationCN(d time.Duration) string {
	secs := ceilSeconds(d)
	if secs < 60 {
		if secs < 1 {
			secs = 1
		}
		return fmt.Sprintf("%d 秒", secs)
	}
	mins := secs / 60
	rem := secs % 60
	if rem == 0 {
		return fmt.Sprintf("%d 分钟", mins)
	}
	return fmt.Sprintf("%d 分 %d 秒", mins, rem)
}
