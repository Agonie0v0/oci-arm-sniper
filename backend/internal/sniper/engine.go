package sniper

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

// ErrAlreadyRunning is returned by Start when the sniping loop is already active.
var ErrAlreadyRunning = errors.New("抢机任务已在运行中")

// ErrorKind categorizes errors returned by CloudClient calls.
type ErrorKind string

const (
	ErrKindCapacity  ErrorKind = "capacity"
	ErrKindRateLimit ErrorKind = "rate_limit"
	ErrKindBudget    ErrorKind = "budget"
	ErrKindNetwork   ErrorKind = "network"
	ErrKindFatal     ErrorKind = "fatal"
)

// AttemptError wraps a classified OCI/network error for the sniper state machine.
type AttemptError struct {
	Kind         ErrorKind
	StatusCode   int
	Code         string
	Message      string
	OpcRequestID string
	RetryAfter   time.Duration
	Err          error
}

func (e *AttemptError) Error() string {
	if e == nil {
		return "<nil>"
	}
	var headerParts []string
	if e.Kind != "" {
		headerParts = append(headerParts, string(e.Kind))
	}
	if e.StatusCode > 0 {
		headerParts = append(headerParts, fmt.Sprintf("HTTP %d", e.StatusCode))
	}
	if e.Code != "" {
		headerParts = append(headerParts, e.Code)
	}

	msg := strings.TrimSpace(e.Message)
	if msg == "" && e.Err != nil {
		msg = e.Err.Error()
	}
	if e.OpcRequestID != "" {
		if msg != "" {
			msg = fmt.Sprintf("%s (opc-request-id: %s)", msg, e.OpcRequestID)
		} else {
			msg = fmt.Sprintf("opc-request-id: %s", e.OpcRequestID)
		}
	}

	header := strings.Join(headerParts, " | ")
	if header != "" && msg != "" {
		return header + ": " + msg
	}
	if msg != "" {
		return msg
	}
	return header
}

func (e *AttemptError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// KindLabel returns a simple Chinese label for the error kind.
func (e *AttemptError) KindLabel() string {
	if e == nil {
		return "未知错误"
	}
	switch e.Kind {
	case ErrKindCapacity:
		return "容量不足"
	case ErrKindRateLimit:
		return "接口限流"
	case ErrKindBudget:
		return "安全预算上限"
	case ErrKindNetwork:
		return "网络异常"
	default:
		return "配置或权限错误"
	}
}

// FriendlyMessage returns a simple, easy-to-understand Chinese message for UI banners, logs, and notifications.
func (e *AttemptError) FriendlyMessage() string {
	if e == nil {
		return ""
	}
	msg := strings.TrimSpace(e.Message)
	if msg == "" && e.Err != nil {
		msg = strings.TrimSpace(e.Err.Error())
	}
	msgLower := strings.ToLower(msg)
	codeLower := strings.ToLower(strings.TrimSpace(e.Code))

	hasChinese := func(s string) bool {
		for _, r := range s {
			if r >= 0x4e00 && r <= 0x9fff {
				return true
			}
		}
		return false
	}

	switch e.Kind {
	case ErrKindCapacity:
		return "当前可用区暂时缺货（暂无可用实例容量），将继续自动重试"
	case ErrKindRateLimit:
		if hasChinese(msg) {
			return msg
		}
		return "触发甲骨文接口限流（请求过于频繁），已自动进入冷静期等待"
	case ErrKindBudget:
		if hasChinese(msg) {
			return msg
		}
		return "已达每小时安全请求上限，暂停等待配额恢复"
	case ErrKindNetwork:
		if e.StatusCode >= 500 && e.StatusCode < 600 {
			return fmt.Sprintf("甲骨文服务器暂时繁忙（HTTP %d），稍后自动重试", e.StatusCode)
		}
		if e.StatusCode == 408 || strings.Contains(msgLower, "timeout") || strings.Contains(msgLower, "deadline exceeded") {
			return "连接甲骨文服务器超时，请检查网络，稍后自动重试"
		}
		if strings.Contains(msgLower, "eof") || strings.Contains(msgLower, "connection reset") || strings.Contains(msgLower, "connection refused") || strings.Contains(msgLower, "no such host") {
			return "与甲骨文服务器的网络连接中断，稍后自动重试"
		}
		if hasChinese(msg) {
			return msg
		}
		return "网络请求异常，请检查网络连接，稍后自动重试"
	default:
		if hasChinese(msg) {
			return msg
		}
		if e.StatusCode == 401 || codeLower == "notauthenticated" {
			return "甲骨文身份认证失败（401），请检查 User OCID、指纹、私钥或私钥密码"
		}
		if e.StatusCode == 403 || codeLower == "notauthorized" {
			return "无权访问目标资源（403），请检查账号权限或所在区域"
		}
		if e.StatusCode == 404 || codeLower == "notfound" || codeLower == "notauthorizedornotfound" {
			return "找不到目标资源或无权访问（404），请重新拉取并检查区域、子网或系统镜像"
		}
		if strings.Contains(codeLower, "limitexceeded") || strings.Contains(msgLower, "limit exceeded") || strings.Contains(msgLower, "service limit") {
			return "账号资源配额已满，请检查免费额度或清理已有实例和引导卷"
		}
		if e.StatusCode == 409 || codeLower == "conflict" {
			return "资源状态冲突（409），请检查是否已有同名实例或自定义内网 IP 已被占用"
		}
		if e.StatusCode == 400 || codeLower == "invalidparameter" {
			switch {
			case strings.Contains(msgLower, "ipv6"):
				return "IPv6 参数校验失败，请确认所选子网已开启 IPv6，或关闭 IPv6 开关"
			case strings.Contains(msgLower, "ssh"):
				return "SSH 公钥格式无效，请检查公钥内容"
			case strings.Contains(msgLower, "subnet"):
				return "子网配置无效，请重新拉取并选择子网"
			case strings.Contains(msgLower, "image"):
				return "系统镜像无效或与所选实例规格不兼容，请重新选择镜像"
			case strings.Contains(msgLower, "availability") || strings.Contains(msgLower, "domain"):
				return "可用区 (AD) 配置无效，请重新拉取可用区"
			case strings.Contains(msgLower, "shape") || strings.Contains(msgLower, "ocpu") || strings.Contains(msgLower, "memory") || strings.Contains(msgLower, "boot"):
				return "实例规格（OCPU、内存或引导卷）参数无效，请检查配置"
			case strings.Contains(msgLower, "hostname"):
				return "主机名标签 (Hostname) 格式无效，请仅使用字母、数字和短横线"
			case strings.Contains(msgLower, "privateip") || strings.Contains(msgLower, "private ip"):
				return "自定义内网 IP 无效或不在所选子网网段内"
			default:
				return "请求参数校验失败（400），请检查方案配置是否完整正确"
			}
		}
		if errors.Is(e.Err, context.Canceled) || strings.Contains(msgLower, "context canceled") {
			return "操作已取消"
		}
		if e.StatusCode > 0 {
			return fmt.Sprintf("甲骨文接口返回错误（HTTP %d），请检查账号状态与配置", e.StatusCode)
		}
		return "操作失败，请检查配置与网络连接"
	}
}

// ConfigProvider reads live application configuration and the currently active preset.
type ConfigProvider interface {
	Get() config.AppConfig
	ActivePreset() (config.Preset, bool)
}

// CloudClient abstracts OCI compute operations needed by the sniping engine.
type CloudClient interface {
	FindAliveInstance(ctx context.Context, compartmentID, displayName string) (*config.SniperResult, error)
	GetInstanceSummary(ctx context.Context, instanceID string) (*config.SniperResult, error)
	LaunchInstance(ctx context.Context, preset config.Preset, ad string) (*config.SniperResult, error)
	UpgradeInstance(ctx context.Context, preset config.Preset) (*config.SniperResult, error)
	WaitForInstanceIP(ctx context.Context, instanceID string, timeout time.Duration) (lifecycleState, publicIP, privateIP, ipv6 string, err error)
}

// CloudClientFactory builds a CloudClient for a given OCI config and region override.
type CloudClientFactory func(cfg config.OCIConfig, regionOverride string) (CloudClient, error)

// NotifyEvent categorizes outbound notifications emitted by the engine.
type NotifyEvent string

const (
	NotifySuccess    NotifyEvent = "success"
	NotifyFatalError NotifyEvent = "fatal_error"
	NotifyTimeout    NotifyEvent = "timeout"
	NotifyHeartbeat  NotifyEvent = "heartbeat"
)

// NotifyMessage is a structured notification payload passed to Notifier.
type NotifyMessage struct {
	Event  NotifyEvent
	Title  string
	Body   string
	Fields [][2]string
}

// Notifier dispatches notifications according to NotifyConfig.
type Notifier interface {
	Send(ctx context.Context, cfg config.NotifyConfig, msg NotifyMessage)
}

const (
	defaultIPWaitTimeout      = 180 * time.Second
	defaultMinIntervalSec     = 180
	defaultMaxIntervalSec     = 360
	defaultMax429Streak       = 3
	defaultBackoff429BaseSec  = 900
	defaultMaxNetworkStreak   = 5
	defaultAliveCheckEveryN   = 10
	defaultAliveCheckInterval = 30 * time.Minute
	defaultBudgetWaitDuration = 5 * time.Minute
	networkBackoffBaseSec     = 30
	networkBackoffMaxSec      = 120
	notifySendTimeout         = 15 * time.Second
)

// Engine drives the OCI ARM sniping state machine.
type Engine struct {
	cfg      ConfigProvider
	logs     *LogHub
	notifier Notifier
	factory  CloudClientFactory

	// Periodic alive-instance check throttling to minimize OCI ListInstances calls.
	aliveCheckEveryN   int
	aliveCheckInterval time.Duration

	// Injectable hooks for deterministic unit testing.
	nowFunc       func() time.Time
	sleepFunc     func(ctx context.Context, wake <-chan struct{}, d time.Duration) (woken bool, canceled bool)
	randIntn      func(int) int
	ipWaitTimeout time.Duration

	// opMu serializes lifecycle transitions (Start, Stop, HotRestartIfRunning, synchronous ProbeOnce).
	opMu sync.Mutex

	// mu protects status and active goroutine handles.
	mu      sync.Mutex
	status  config.SniperStatus
	running bool
	cancel  context.CancelFunc
	wakeCh  chan struct{}
	doneCh  chan struct{}
}

// NewEngine constructs a new sniping engine in StateIdle.
func NewEngine(cfg ConfigProvider, logs *LogHub, notifier Notifier, factory CloudClientFactory) *Engine {
	return &Engine{
		cfg:                cfg,
		logs:               logs,
		notifier:           notifier,
		factory:            factory,
		aliveCheckEveryN:   defaultAliveCheckEveryN,
		aliveCheckInterval: defaultAliveCheckInterval,
		nowFunc:            time.Now,
		sleepFunc:          defaultSleep,
		randIntn:           rand.IntN,
		ipWaitTimeout:      defaultIPWaitTimeout,
		status: config.SniperStatus{
			State: config.StateIdle,
		},
	}
}

func defaultSleep(ctx context.Context, wake <-chan struct{}, d time.Duration) (woken bool, canceled bool) {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return false, true
		case <-wake:
			return true, false
		default:
			return false, false
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, true
	case <-wake:
		return true, false
	case <-timer.C:
		return false, false
	}
}

// Status returns a deep-cloned snapshot of the current engine status.
func (e *Engine) Status() config.SniperStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return cloneStatus(e.status)
}

// IsRunning reports whether a background sniping loop is currently active.
func (e *Engine) IsRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.running
}

// Start validates configuration, creates the CloudClient, and starts the sniping loop.
func (e *Engine) Start() (config.SniperStatus, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	return e.startLocked()
}

func (e *Engine) startLocked() (config.SniperStatus, error) {
	e.mu.Lock()
	if e.running {
		st := cloneStatus(e.status)
		e.mu.Unlock()
		return st, ErrAlreadyRunning
	}
	e.mu.Unlock()

	appCfg, preset, err := e.validateConfig()
	if err != nil {
		return e.Status(), err
	}

	effectiveRegion := preset.EffectiveRegion(appCfg.OCI.Region)
	client, err := e.factory(appCfg.OCI, effectiveRegion)
	if err != nil {
		return e.Status(), fmt.Errorf("初始化 OCI 客户端失败: %w", err)
	}

	now := e.nowFunc()
	var deadlinePtr *time.Time
	if preset.Retry.MaxHours > 0 {
		dl := now.Add(time.Duration(preset.Retry.MaxHours * float64(time.Hour)))
		deadlinePtr = &dl
	}

	ctx, cancel := context.WithCancel(context.Background())
	wakeCh := make(chan struct{}, 1)
	doneCh := make(chan struct{})

	e.mu.Lock()
	if e.running {
		st := cloneStatus(e.status)
		e.mu.Unlock()
		cancel()
		return st, ErrAlreadyRunning
	}
	e.running = true
	e.cancel = cancel
	e.wakeCh = wakeCh
	e.doneCh = doneCh
	e.status = config.SniperStatus{
		State:            config.StateRunning,
		ActivePresetID:   preset.ID,
		ActivePresetName: preset.Name,
		StartedAt:        &now,
		DeadlineAt:       deadlinePtr,
	}
	st := cloneStatus(e.status)
	e.mu.Unlock()

	if preset.IsUpgradeMode() {
		e.logInfo("启动原地升配任务：方案 [%s]，目标实例 [%s]，区域 [%s]，目标规格 %s (%.0fC/%.0fG)",
			preset.Name, preset.TargetInstanceID, effectiveRegion,
			preset.Shape, preset.OCPUs, preset.MemoryInGBs)
	} else {
		e.logInfo("启动抢机任务: 方案 [%s]，实例名 [%s]，区域 [%s]，可用区 %v，规格 %s (%.0fC/%.0fG)",
			preset.Name, preset.DisplayName, effectiveRegion, preset.AvailabilityDomains,
			preset.Shape, preset.OCPUs, preset.MemoryInGBs)
	}
	e.broadcastStatus(st)

	go e.runLoop(ctx, client, appCfg.OCI.EffectiveCompartment(), effectiveRegion, preset, now, deadlinePtr, wakeCh, doneCh)
	return st, nil
}

// Stop cancels the running loop, waits for clean shutdown, and returns to StateIdle
// (preserving StateSucceeded if the instance was already created).
func (e *Engine) Stop() config.SniperStatus {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	return e.stopLocked(true)
}

func (e *Engine) stopLocked(logStop bool) config.SniperStatus {
	e.mu.Lock()
	if !e.running {
		st := cloneStatus(e.status)
		e.mu.Unlock()
		return st
	}
	cancel := e.cancel
	doneCh := e.doneCh
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if doneCh != nil {
		<-doneCh
	}

	e.mu.Lock()
	transitioned := false
	if e.status.State == config.StateRunning || e.status.State == config.StateCooling429 {
		e.status.State = config.StateIdle
		e.status.NextAttemptAt = nil
		transitioned = true
	}
	st := cloneStatus(e.status)
	e.mu.Unlock()

	if transitioned {
		if logStop {
			e.logInfo("抢机任务已停止，状态恢复为空闲")
		}
		e.broadcastStatus(st)
	}
	return st
}

// RunningPresetID returns the preset ID currently executing in the engine, or "" when idle.
func (e *Engine) RunningPresetID() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.running {
		return ""
	}
	return e.status.ActivePresetID
}

// HotRestartIfRunning stops and immediately restarts the engine with the latest active preset
// if it is currently running or cooling down from 429.
// It validates the target preset first so an invalid config never kills the currently running loop.
func (e *Engine) HotRestartIfRunning() (bool, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()

	e.mu.Lock()
	active := e.running && (e.status.State == config.StateRunning || e.status.State == config.StateCooling429)
	e.mu.Unlock()

	if !active {
		return false, nil
	}

	if _, _, err := e.validateConfig(); err != nil {
		return false, err
	}

	e.logInfo("收到手动切换/应用配置指令，正在按最新选中方案重启抢机任务...")
	st := e.stopLocked(false)
	if st.State == config.StateSucceeded {
		// Instance succeeded right before restart took effect; do not start another loop.
		return false, nil
	}

	if _, err := e.startLocked(); err != nil {
		e.logError("重启抢机任务失败：%v", err)
		return false, err
	}
	return true, nil
}

// Restart validates the currently selected preset, stops any running task, and starts a new loop with it.
// If the selected preset fails validation, any currently running task remains untouched.
func (e *Engine) Restart() (config.SniperStatus, error) {
	e.opMu.Lock()
	defer e.opMu.Unlock()

	if _, _, err := e.validateConfig(); err != nil {
		return e.Status(), err
	}

	e.mu.Lock()
	wasRunning := e.running && (e.status.State == config.StateRunning || e.status.State == config.StateCooling429)
	e.mu.Unlock()

	if wasRunning {
		e.logInfo("收到手动切换/应用配置指令，正在按当前选中方案重启抢机任务...")
		st := e.stopLocked(false)
		if st.State == config.StateSucceeded {
			return st, nil
		}
	}

	return e.startLocked()
}

// ProbeOnce either wakes a running loop immediately (refusing during 429 cooldown),
// or executes a single synchronous attempt (alive check + launch + IP wait on success) when idle.
func (e *Engine) ProbeOnce(ctx context.Context) (config.SniperStatus, error) {
	// Fast path: if already running, either reject during 429 cooldown or wake immediately without waiting on opMu.
	e.mu.Lock()
	if e.running {
		st := cloneStatus(e.status)
		if e.status.State == config.StateCooling429 {
			e.mu.Unlock()
			return st, errors.New("当前正处于 OCI 429 限流冷静期，禁止手动探测硬冲，请等待冷静期结束")
		}
		if e.status.State == config.StateRunning {
			wakeCh := e.wakeCh
			e.mu.Unlock()
			if wakeCh != nil {
				select {
				case wakeCh <- struct{}{}:
				default:
				}
			}
			e.logInfo("收到手动探测指令，立即唤醒抢机任务")
			return st, nil
		}
	}
	e.mu.Unlock()

	e.opMu.Lock()
	defer e.opMu.Unlock()

	// Re-check under opMu in case Start() raced ahead.
	e.mu.Lock()
	if e.running {
		st := cloneStatus(e.status)
		if e.status.State == config.StateCooling429 {
			e.mu.Unlock()
			return st, errors.New("当前正处于 OCI 429 限流冷静期，禁止手动探测硬冲，请等待冷静期结束")
		}
		if e.status.State == config.StateRunning {
			wakeCh := e.wakeCh
			e.mu.Unlock()
			if wakeCh != nil {
				select {
				case wakeCh <- struct{}{}:
				default:
				}
			}
			e.logInfo("收到手动探测指令，立即唤醒抢机任务")
			return st, nil
		}
	}
	e.mu.Unlock()

	appCfg, preset, err := e.validateConfig()
	if err != nil {
		return e.Status(), err
	}

	effectiveRegion := preset.EffectiveRegion(appCfg.OCI.Region)
	client, err := e.factory(appCfg.OCI, effectiveRegion)
	if err != nil {
		return e.Status(), fmt.Errorf("初始化 OCI 客户端失败: %w", err)
	}

	now := e.nowFunc()
	compartmentID := appCfg.OCI.EffectiveCompartment()

	e.mu.Lock()
	e.status.ActivePresetID = preset.ID
	e.status.ActivePresetName = preset.Name
	e.status.NextAttemptAt = nil
	e.status.LastError = ""
	if e.status.StartedAt == nil {
		t := now
		e.status.StartedAt = &t
	}
	e.mu.Unlock()

	if preset.IsUpgradeMode() {
		e.logInfo("执行单次手动升配探测：方案 [%s]，目标实例 [%s]", preset.Name, preset.TargetInstanceID)

		// 1. Check current instance state & shape.
		cur, err := client.GetInstanceSummary(ctx, preset.TargetInstanceID)
		if err != nil {
			if ctx.Err() != nil {
				return e.Status(), ctx.Err()
			}
			ae := classifyError(err)
			return e.recordProbeError(ae), nil
		}
		if cur != nil {
			if isTerminalLifecycleState(cur.LifecycleState) {
				return e.recordProbeError(&AttemptError{
					Kind:    ErrKindFatal,
					Message: fmt.Sprintf("目标实例当前状态为 %s，无法原地升级", cur.LifecycleState),
				}), nil
			}
			if isTargetSpecSatisfied(cur, preset) {
				return e.completeUpgradeAlreadySatisfied(ctx, client, cur, effectiveRegion, preset, now), nil
			}
		}

		// 2. Single in-place upgrade attempt.
		attemptTime := e.nowFunc()
		e.mu.Lock()
		e.status.Attempts++
		e.status.LastAttemptAt = &attemptTime
		e.mu.Unlock()

		res, err := client.UpgradeInstance(ctx, preset)
		if err != nil {
			if ctx.Err() != nil {
				return e.Status(), ctx.Err()
			}
			ae := classifyError(err)
			return e.recordProbeError(ae), nil
		}
		return e.completeUpgradeSuccess(ctx, client, res, effectiveRegion, preset, now), nil
	}

	ad := preset.AvailabilityDomains[0]
	e.logInfo("执行单次手动探测: 方案 [%s]，可用区 [%s]", preset.Name, ad)

	// 1. Alive instance check.
	alive, err := client.FindAliveInstance(ctx, compartmentID, preset.DisplayName)
	if err != nil {
		if ctx.Err() != nil {
			return e.Status(), ctx.Err()
		}
		ae := classifyError(err)
		st := e.recordProbeError(ae)
		return st, nil
	}
	if alive != nil {
		st := e.completeAliveSuccess(alive, effectiveRegion, preset, now)
		return st, nil
	}

	// 2. Single launch attempt.
	attemptTime := e.nowFunc()
	e.mu.Lock()
	e.status.Attempts++
	e.status.LastAttemptAt = &attemptTime
	e.mu.Unlock()

	res, err := client.LaunchInstance(ctx, preset, ad)
	if err != nil {
		if ctx.Err() != nil {
			return e.Status(), ctx.Err()
		}
		ae := classifyError(err)
		st := e.recordProbeError(ae)
		return st, nil
	}

	st := e.completeLaunchSuccess(ctx, client, res, effectiveRegion, ad, preset, now)
	return st, nil
}

func (e *Engine) recordProbeError(ae *AttemptError) config.SniperStatus {
	errText := ae.FriendlyMessage()
	e.mu.Lock()
	e.status.LastError = errText
	e.status.NextAttemptAt = nil
	switch ae.Kind {
	case ErrKindCapacity:
		e.status.CapacityErrors++
		e.status.State = config.StateIdle
	case ErrKindRateLimit:
		e.status.RateLimitHits++
		e.status.State = config.StateIdle
	case ErrKindBudget:
		e.status.State = config.StateIdle
	case ErrKindNetwork:
		e.status.NetworkErrors++
		e.status.State = config.StateIdle
	default:
		e.status.State = config.StateStoppedError
	}
	st := cloneStatus(e.status)
	e.mu.Unlock()

	switch ae.Kind {
	case ErrKindCapacity, ErrKindRateLimit, ErrKindBudget, ErrKindNetwork:
		e.logWarn("单次探测结果：%s", errText)
	default:
		e.logError("单次探测失败：%s", errText)
	}

	e.broadcastStatus(st)
	return st
}

func (e *Engine) validateConfig() (config.AppConfig, config.Preset, error) {
	if e.cfg == nil {
		return config.AppConfig{}, config.Preset{}, errors.New("未配置参数提供器")
	}
	if e.factory == nil {
		return config.AppConfig{}, config.Preset{}, errors.New("未配置 OCI 客户端工厂")
	}

	appCfg := e.cfg.Get()
	preset, ok := e.cfg.ActivePreset()
	if !ok {
		return config.AppConfig{}, config.Preset{}, errors.New("未找到已激活的抢机方案，请先选择或创建方案")
	}
	if strings.TrimSpace(appCfg.OCI.TenancyOCID) == "" || strings.TrimSpace(appCfg.OCI.KeyFilePath) == "" {
		return config.AppConfig{}, config.Preset{}, errors.New("OCI 认证配置不完整：请先填写 Tenancy OCID 和 API 私钥文件")
	}
	if preset.IsUpgradeMode() {
		if strings.TrimSpace(preset.TargetInstanceID) == "" {
			return config.AppConfig{}, config.Preset{}, errors.New("当前原地升配方案尚未选择目标实例，请先在预选配置中拉取并选择已有实例")
		}
		if strings.TrimSpace(preset.Shape) == "" || preset.OCPUs <= 0 || preset.MemoryInGBs <= 0 {
			return config.AppConfig{}, config.Preset{}, errors.New("当前原地升配方案的目标规格（Shape / OCPU / 内存）不完整")
		}
		return appCfg, preset, nil
	}
	if len(preset.AvailabilityDomains) == 0 {
		return config.AppConfig{}, config.Preset{}, errors.New("当前方案未配置可用区 (Availability Domains)")
	}
	if strings.TrimSpace(preset.SubnetID) == "" {
		return config.AppConfig{}, config.Preset{}, errors.New("当前方案未配置子网 OCID (Subnet ID)")
	}
	if strings.TrimSpace(preset.ImageID) == "" {
		return config.AppConfig{}, config.Preset{}, errors.New("当前方案未配置系统镜像 OCID (Image ID)")
	}

	return appCfg, preset, nil
}

func (e *Engine) runLoop(
	ctx context.Context,
	client CloudClient,
	compartmentID string,
	effectiveRegion string,
	preset config.Preset,
	startedAt time.Time,
	deadline *time.Time,
	wakeCh <-chan struct{},
	doneCh chan struct{},
) {
	defer func() {
		e.mu.Lock()
		if e.doneCh == doneCh {
			e.running = false
			e.cancel = nil
			e.wakeCh = nil
		}
		e.mu.Unlock()
		close(doneCh)
	}()

	minIntervalSec, maxIntervalSec, max429, backoff429BaseSec, maxNetStreak := normalizeRetry(preset.Retry)
	aliveCheckEveryN := e.aliveCheckEveryN
	if aliveCheckEveryN <= 0 {
		aliveCheckEveryN = defaultAliveCheckEveryN
	}
	aliveCheckInterval := e.aliveCheckInterval
	if aliveCheckInterval <= 0 {
		aliveCheckInterval = defaultAliveCheckInterval
	}

	adIdx := 0
	rateLimitStreak := 0
	networkStreak := 0
	lastHeartbeat := startedAt
	var lastAliveCheck time.Time
	attemptsSinceAliveCheck := 0

	for {
		if ctx.Err() != nil {
			return
		}

		now := e.nowFunc()

		// Check deadline before every launch attempt.
		if deadline != nil && !now.Before(*deadline) {
			e.finishTimeout(preset, startedAt, now)
			return
		}

		// Heartbeat check.
		e.maybeSendHeartbeat(preset, startedAt, now, &lastHeartbeat)

		if preset.IsUpgradeMode() {
			// Periodically check whether the target instance has already reached target specs or terminated.
			if lastAliveCheck.IsZero() || attemptsSinceAliveCheck >= aliveCheckEveryN || now.Sub(lastAliveCheck) >= aliveCheckInterval {
				cur, err := client.GetInstanceSummary(ctx, preset.TargetInstanceID)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					ae := classifyError(err)
					if stop := e.handleAttemptError(
						ctx, wakeCh, ae, preset, "", startedAt, deadline,
						minIntervalSec, maxIntervalSec, max429, backoff429BaseSec, maxNetStreak,
						&rateLimitStreak, &networkStreak,
					); stop {
						return
					}
					continue
				}
				if cur != nil {
					if isTerminalLifecycleState(cur.LifecycleState) {
						ae := &AttemptError{
							Kind:    ErrKindFatal,
							Message: fmt.Sprintf("目标实例当前状态为 %s，无法原地升级", cur.LifecycleState),
						}
						e.handleAttemptError(
							ctx, wakeCh, ae, preset, "", startedAt, deadline,
							minIntervalSec, maxIntervalSec, max429, backoff429BaseSec, maxNetStreak,
							&rateLimitStreak, &networkStreak,
						)
						return
					}
					if isTargetSpecSatisfied(cur, preset) {
						e.completeUpgradeAlreadySatisfied(ctx, client, cur, effectiveRegion, preset, startedAt)
						return
					}
				}
				lastAliveCheck = now
				attemptsSinceAliveCheck = 0
			}

			attemptAt := e.nowFunc()
			e.mu.Lock()
			e.status.State = config.StateRunning
			e.status.Attempts++
			e.status.LastAttemptAt = &attemptAt
			e.status.NextAttemptAt = nil
			attemptNum := e.status.Attempts
			st := cloneStatus(e.status)
			e.mu.Unlock()

			e.broadcastStatus(st)
			targetLabel := preset.DisplayName
			if strings.TrimSpace(targetLabel) == "" {
				targetLabel = preset.TargetInstanceID
			}
			e.logInfo("第 %d 次尝试原地升配实例 [%s] (目标规格: %s %.0fC/%.0fG)...",
				attemptNum, targetLabel, preset.Shape, preset.OCPUs, preset.MemoryInGBs)

			res, err := client.UpgradeInstance(ctx, preset)
			attemptsSinceAliveCheck++
			if err == nil {
				e.completeUpgradeSuccess(ctx, client, res, effectiveRegion, preset, startedAt)
				return
			}

			if ctx.Err() != nil {
				return
			}

			ae := classifyError(err)
			if stop := e.handleAttemptError(
				ctx, wakeCh, ae, preset, "", startedAt, deadline,
				minIntervalSec, maxIntervalSec, max429, backoff429BaseSec, maxNetStreak,
				&rateLimitStreak, &networkStreak,
			); stop {
				return
			}
			continue
		}

		// Periodically check whether a live instance already exists before launching.
		if lastAliveCheck.IsZero() || attemptsSinceAliveCheck >= aliveCheckEveryN || now.Sub(lastAliveCheck) >= aliveCheckInterval {
			alive, err := client.FindAliveInstance(ctx, compartmentID, preset.DisplayName)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				ae := classifyError(err)
				if stop := e.handleAttemptError(
					ctx, wakeCh, ae, preset, "", startedAt, deadline,
					minIntervalSec, maxIntervalSec, max429, backoff429BaseSec, maxNetStreak,
					&rateLimitStreak, &networkStreak,
				); stop {
					return
				}
				continue
			}
			if alive != nil {
				e.completeAliveSuccess(alive, effectiveRegion, preset, startedAt)
				return
			}
			lastAliveCheck = now
			attemptsSinceAliveCheck = 0
		}

		// Pick availability domain round-robin.
		ad := preset.AvailabilityDomains[adIdx%len(preset.AvailabilityDomains)]
		adIdx++

		attemptAt := e.nowFunc()
		e.mu.Lock()
		e.status.State = config.StateRunning
		e.status.Attempts++
		e.status.LastAttemptAt = &attemptAt
		e.status.NextAttemptAt = nil
		attemptNum := e.status.Attempts
		st := cloneStatus(e.status)
		e.mu.Unlock()

		e.broadcastStatus(st)
		e.logInfo("第 %d 次尝试创建实例 [%s] (AD: %s, 规格: %s %.0fC/%.0fG)...",
			attemptNum, preset.DisplayName, ad, preset.Shape, preset.OCPUs, preset.MemoryInGBs)

		res, err := client.LaunchInstance(ctx, preset, ad)
		attemptsSinceAliveCheck++
		if err == nil {
			e.completeLaunchSuccess(ctx, client, res, effectiveRegion, ad, preset, startedAt)
			return
		}

		if ctx.Err() != nil {
			return
		}

		ae := classifyError(err)
		if stop := e.handleAttemptError(
			ctx, wakeCh, ae, preset, ad, startedAt, deadline,
			minIntervalSec, maxIntervalSec, max429, backoff429BaseSec, maxNetStreak,
			&rateLimitStreak, &networkStreak,
		); stop {
			return
		}
	}
}

func (e *Engine) handleAttemptError(
	ctx context.Context,
	wakeCh <-chan struct{},
	ae *AttemptError,
	preset config.Preset,
	ad string,
	startedAt time.Time,
	deadline *time.Time,
	minIntervalSec int,
	maxIntervalSec int,
	max429 int,
	backoff429BaseSec int,
	maxNetStreak int,
	rateLimitStreak *int,
	networkStreak *int,
) (shouldStop bool) {
	now := e.nowFunc()
	errText := ae.FriendlyMessage()

	switch ae.Kind {
	case ErrKindCapacity:
		*rateLimitStreak = 0
		*networkStreak = 0

		waitSec := minIntervalSec
		if maxIntervalSec > minIntervalSec {
			waitSec += e.randIntn(maxIntervalSec - minIntervalSec + 1)
		}
		waitDur := time.Duration(waitSec) * time.Second

		if deadline != nil {
			remaining := deadline.Sub(now)
			if remaining <= 0 {
				e.finishTimeout(preset, startedAt, now)
				return true
			}
			if waitDur > remaining {
				waitDur = remaining
			}
		}

		nextAt := now.Add(waitDur)
		e.mu.Lock()
		e.status.State = config.StateRunning
		e.status.CapacityErrors++
		e.status.NextAttemptAt = &nextAt
		e.status.LastError = errText
		st := cloneStatus(e.status)
		e.mu.Unlock()

		adLabel := ad
		if adLabel == "" {
			adLabel = "当前区域"
		}
		e.logInfo("[%s] 暂无可用容量，将在 %s 后继续尝试（下次时间: %s）",
			adLabel, formatDurationCN(waitDur), nextAt.Format("15:04:05"))
		e.broadcastStatus(st)

		woken, canceled := e.sleepFunc(ctx, wakeCh, waitDur)
		if canceled {
			return true
		}
		if woken {
			e.logInfo("等待已被手动探测中断，立即发起下一轮尝试")
		}
		return false

	case ErrKindRateLimit:
		*rateLimitStreak++
		*networkStreak = 0

		if *rateLimitStreak >= max429 {
			e.mu.Lock()
			e.status.State = config.StateStoppedError
			e.status.RateLimitHits++
			e.status.NextAttemptAt = nil
			e.status.LastError = errText
			st := cloneStatus(e.status)
			e.mu.Unlock()

			e.logError("连续触发 OCI 429 限流 %d 次（达到上限 %d），停止抢机: %s",
				*rateLimitStreak, max429, errText)
			e.broadcastStatus(st)
			e.sendFatalNotification(preset, st, ae, fmt.Sprintf("连续触发 429 限流 %d 次，已自动停止", *rateLimitStreak))
			return true
		}

		shift := *rateLimitStreak - 1
		if shift > 20 {
			shift = 20
		}
		backoffSec := backoff429BaseSec * (1 << shift)
		waitDur := time.Duration(backoffSec) * time.Second
		if ae.RetryAfter > waitDur {
			waitDur = ae.RetryAfter
		}

		if deadline != nil {
			remaining := deadline.Sub(now)
			if remaining <= 0 {
				e.finishTimeout(preset, startedAt, now)
				return true
			}
			if waitDur > remaining {
				waitDur = remaining
			}
		}

		nextAt := now.Add(waitDur)
		e.mu.Lock()
		e.status.State = config.StateCooling429
		e.status.RateLimitHits++
		e.status.NextAttemptAt = &nextAt
		e.status.LastError = errText
		st := cloneStatus(e.status)
		e.mu.Unlock()

		e.logWarn("触发 OCI 429 限流（连续第 %d/%d 次），进入冷静期 %s（将于 %s 重试）",
			*rateLimitStreak, max429, formatDurationCN(waitDur), nextAt.Format("15:04:05"))
		e.broadcastStatus(st)

		woken, canceled := e.sleepFunc(ctx, wakeCh, waitDur)
		if canceled {
			return true
		}
		if woken {
			e.logInfo("429 冷静期已被手动探测中断，立即重试")
		}
		return false

	case ErrKindBudget:
		waitDur := ae.RetryAfter
		if waitDur <= 0 {
			waitDur = defaultBudgetWaitDuration
		}

		if deadline != nil {
			remaining := deadline.Sub(now)
			if remaining <= 0 {
				e.finishTimeout(preset, startedAt, now)
				return true
			}
			if waitDur > remaining {
				waitDur = remaining
			}
		}

		nextAt := now.Add(waitDur)
		e.mu.Lock()
		e.status.State = config.StateRunning
		e.status.NextAttemptAt = &nextAt
		e.status.LastError = errText
		st := cloneStatus(e.status)
		e.mu.Unlock()

		e.logWarn("已达到全局每小时 OCI API 安全预算上限，暂停 %s 等待配额窗口恢复（将于 %s 继续）",
			formatDurationCN(waitDur), nextAt.Format("15:04:05"))
		e.broadcastStatus(st)

		woken, canceled := e.sleepFunc(ctx, wakeCh, waitDur)
		if canceled {
			return true
		}
		if woken {
			e.logInfo("预算等待已被手动探测中断，立即尝试")
		}
		return false

	case ErrKindNetwork:
		*networkStreak++

		if *networkStreak >= maxNetStreak {
			e.mu.Lock()
			e.status.State = config.StateStoppedError
			e.status.NetworkErrors++
			e.status.NextAttemptAt = nil
			e.status.LastError = errText
			st := cloneStatus(e.status)
			e.mu.Unlock()

			e.logError("连续网络错误 %d 次（达到上限 %d），停止抢机: %s",
				*networkStreak, maxNetStreak, errText)
			e.broadcastStatus(st)
			e.sendFatalNotification(preset, st, ae, fmt.Sprintf("连续网络异常 %d 次，已自动停止", *networkStreak))
			return true
		}

		shift := *networkStreak - 1
		if shift > 10 {
			shift = 10
		}
		backoffSec := networkBackoffBaseSec * (1 << shift)
		if backoffSec > networkBackoffMaxSec {
			backoffSec = networkBackoffMaxSec
		}
		waitDur := time.Duration(backoffSec) * time.Second

		if deadline != nil {
			remaining := deadline.Sub(now)
			if remaining <= 0 {
				e.finishTimeout(preset, startedAt, now)
				return true
			}
			if waitDur > remaining {
				waitDur = remaining
			}
		}

		nextAt := now.Add(waitDur)
		e.mu.Lock()
		e.status.State = config.StateRunning
		e.status.NetworkErrors++
		e.status.NextAttemptAt = &nextAt
		e.status.LastError = errText
		st := cloneStatus(e.status)
		e.mu.Unlock()

		e.logWarn("网络请求异常（连续第 %d/%d 次）: %s，将在 %s 后重试",
			*networkStreak, maxNetStreak, errText, formatDurationCN(waitDur))
		e.broadcastStatus(st)

		woken, canceled := e.sleepFunc(ctx, wakeCh, waitDur)
		if canceled {
			return true
		}
		if woken {
			e.logInfo("网络重试等待已被手动探测中断，立即尝试")
		}
		return false

	default:
		// ErrKindFatal or unclassified error stops immediately.
		e.mu.Lock()
		e.status.State = config.StateStoppedError
		e.status.NextAttemptAt = nil
		e.status.LastError = errText
		st := cloneStatus(e.status)
		e.mu.Unlock()

		e.logError("遇到不可恢复错误，已自动停止抢机：%s", errText)
		e.broadcastStatus(st)
		e.sendFatalNotification(preset, st, ae, "遇到无法自动恢复的问题，已停止抢机")
		return true
	}
}

func (e *Engine) completeAliveSuccess(
	alive *config.SniperResult,
	effectiveRegion string,
	preset config.Preset,
	startedAt time.Time,
) config.SniperStatus {
	res := *alive
	if res.Region == "" {
		res.Region = effectiveRegion
	}
	if res.DisplayName == "" {
		res.DisplayName = preset.DisplayName
	}

	e.mu.Lock()
	e.status.State = config.StateSucceeded
	e.status.NextAttemptAt = nil
	e.status.LastError = ""
	resCopy := res
	e.status.Result = &resCopy
	st := cloneStatus(e.status)
	e.mu.Unlock()

	if res.IPv6Address != "" {
		e.logSuccess("检测到目标实例已存在 (名称: %s, ID: %s, 状态: %s, 公网IP: %s, IPv6: %s)，停止抢机",
			res.DisplayName, res.InstanceID, res.LifecycleState, fallbackDash(res.PublicIP), res.IPv6Address)
	} else {
		e.logSuccess("检测到目标实例已存在 (名称: %s, ID: %s, 状态: %s, 公网IP: %s)，停止抢机",
			res.DisplayName, res.InstanceID, res.LifecycleState, fallbackDash(res.PublicIP))
	}
	e.broadcastStatus(st)

	aliveFields := [][2]string{
		{"方案", preset.Name},
		{"实例名称", res.DisplayName},
		{"实例 ID", res.InstanceID},
		{"状态", fallbackDash(res.LifecycleState)},
		{"区域", fallbackDash(res.Region)},
		{"可用区", fallbackDash(res.AvailabilityDomain)},
		{"规格", formatSpecs(res)},
		{"公网 IP", fallbackDash(res.PublicIP)},
		{"私网 IP", fallbackDash(res.PrivateIP)},
	}
	if res.IPv6Address != "" {
		aliveFields = append(aliveFields, [2]string{"IPv6 地址", res.IPv6Address})
	}
	aliveFields = append(aliveFields, [2]string{"耗时", formatDurationCN(e.nowFunc().Sub(startedAt))})

	e.sendNotify(NotifySuccess, NotifyMessage{
		Event:  NotifySuccess,
		Title:  "实例已存在，停止抢机",
		Body:   fmt.Sprintf("方案 [%s] 检测到已有存活实例，已自动停止抢机任务。", preset.Name),
		Fields: aliveFields,
	})

	return st
}

func (e *Engine) completeLaunchSuccess(
	ctx context.Context,
	client CloudClient,
	launched *config.SniperResult,
	effectiveRegion string,
	ad string,
	preset config.Preset,
	startedAt time.Time,
) config.SniperStatus {
	var res config.SniperResult
	if launched != nil {
		res = *launched
	}
	if res.DisplayName == "" {
		res.DisplayName = preset.DisplayName
	}
	if res.Region == "" {
		res.Region = effectiveRegion
	}
	if res.AvailabilityDomain == "" {
		res.AvailabilityDomain = ad
	}
	if res.Shape == "" {
		res.Shape = preset.Shape
	}
	if res.OCPUs == 0 {
		res.OCPUs = preset.OCPUs
	}
	if res.MemoryInGBs == 0 {
		res.MemoryInGBs = preset.MemoryInGBs
	}

	e.mu.Lock()
	e.status.State = config.StateSucceeded
	e.status.NextAttemptAt = nil
	e.status.LastError = ""
	initialCopy := res
	e.status.Result = &initialCopy
	st := cloneStatus(e.status)
	e.mu.Unlock()

	e.logSuccess("抢机成功！实例已创建 (ID: %s, AD: %s)，正在等待分配 IP...", res.InstanceID, res.AvailabilityDomain)
	e.broadcastStatus(st)

	// Wait for public/private/IPv6 assignment; failure here does not revert StateSucceeded.
	if res.InstanceID != "" {
		lifecycle, pubIP, privIP, ipv6, err := client.WaitForInstanceIP(ctx, res.InstanceID, e.ipWaitTimeout)
		if err != nil {
			e.logWarn("实例创建成功，但获取 IP 超时或失败 (%v)，请前往 OCI 控制台查看", err)
		} else {
			if lifecycle != "" {
				res.LifecycleState = lifecycle
			}
			if pubIP != "" {
				res.PublicIP = pubIP
			}
			if privIP != "" {
				res.PrivateIP = privIP
			}
			if ipv6 != "" {
				res.IPv6Address = ipv6
			}
			if res.IPv6Address != "" {
				e.logSuccess("实例信息已更新: 状态 [%s], 公网 IP [%s], 私网 IP [%s], IPv6 [%s]",
					fallbackDash(res.LifecycleState), fallbackDash(res.PublicIP), fallbackDash(res.PrivateIP), res.IPv6Address)
			} else {
				e.logSuccess("实例信息已更新: 状态 [%s], 公网 IP [%s], 私网 IP [%s]",
					fallbackDash(res.LifecycleState), fallbackDash(res.PublicIP), fallbackDash(res.PrivateIP))
			}
		}
	}

	e.mu.Lock()
	finalCopy := res
	e.status.Result = &finalCopy
	st = cloneStatus(e.status)
	e.mu.Unlock()

	e.broadcastStatus(st)

	elapsed := e.nowFunc().Sub(startedAt)
	launchFields := [][2]string{
		{"方案", preset.Name},
		{"实例名称", res.DisplayName},
		{"实例 ID", res.InstanceID},
		{"状态", fallbackDash(res.LifecycleState)},
		{"区域", fallbackDash(res.Region)},
		{"可用区", fallbackDash(res.AvailabilityDomain)},
		{"规格", formatSpecs(res)},
		{"公网 IP", fallbackDash(res.PublicIP)},
		{"私网 IP", fallbackDash(res.PrivateIP)},
	}
	if res.IPv6Address != "" {
		launchFields = append(launchFields, [2]string{"IPv6 地址", res.IPv6Address})
	}
	launchFields = append(launchFields,
		[2]string{"尝试次数", fmt.Sprintf("%d", st.Attempts)},
		[2]string{"总耗时", formatDurationCN(elapsed)},
	)

	e.sendNotify(NotifySuccess, NotifyMessage{
		Event:  NotifySuccess,
		Title:  "OCI ARM 实例抢机成功",
		Body:   fmt.Sprintf("方案 [%s] 已成功创建实例！", preset.Name),
		Fields: launchFields,
	})

	return st
}

func isTerminalLifecycleState(state string) bool {
	return strings.EqualFold(strings.TrimSpace(state), "TERMINATED") ||
		strings.EqualFold(strings.TrimSpace(state), "TERMINATING")
}

func isTargetSpecSatisfied(cur *config.SniperResult, preset config.Preset) bool {
	if cur == nil {
		return false
	}
	if strings.TrimSpace(preset.Shape) != "" && cur.Shape != "" &&
		!strings.EqualFold(strings.TrimSpace(cur.Shape), strings.TrimSpace(preset.Shape)) {
		return false
	}
	return cur.OCPUs >= preset.OCPUs && cur.MemoryInGBs >= preset.MemoryInGBs
}

func (e *Engine) completeUpgradeAlreadySatisfied(
	ctx context.Context,
	client CloudClient,
	cur *config.SniperResult,
	effectiveRegion string,
	preset config.Preset,
	startedAt time.Time,
) config.SniperStatus {
	res := *cur
	if res.Region == "" {
		res.Region = effectiveRegion
	}
	if res.DisplayName == "" {
		res.DisplayName = preset.DisplayName
	}

	if res.InstanceID != "" && res.PublicIP == "" {
		if lifecycle, pubIP, privIP, ipv6, err := client.WaitForInstanceIP(ctx, res.InstanceID, 15*time.Second); err == nil {
			if lifecycle != "" {
				res.LifecycleState = lifecycle
			}
			if pubIP != "" {
				res.PublicIP = pubIP
			}
			if privIP != "" {
				res.PrivateIP = privIP
			}
			if ipv6 != "" {
				res.IPv6Address = ipv6
			}
		}
	}

	e.mu.Lock()
	e.status.State = config.StateSucceeded
	e.status.NextAttemptAt = nil
	e.status.LastError = ""
	resCopy := res
	e.status.Result = &resCopy
	st := cloneStatus(e.status)
	e.mu.Unlock()

	e.logSuccess("目标实例 [%s] 已达到目标规格 (%s)，自动停止升配任务",
		fallbackDash(res.DisplayName), formatSpecs(res))
	e.broadcastStatus(st)

	fields := [][2]string{
		{"方案", preset.Name},
		{"实例名称", fallbackDash(res.DisplayName)},
		{"实例 ID", res.InstanceID},
		{"状态", fallbackDash(res.LifecycleState)},
		{"区域", fallbackDash(res.Region)},
		{"当前规格", formatSpecs(res)},
		{"公网 IP", fallbackDash(res.PublicIP)},
		{"私网 IP", fallbackDash(res.PrivateIP)},
	}
	if res.IPv6Address != "" {
		fields = append(fields, [2]string{"IPv6 地址", res.IPv6Address})
	}
	fields = append(fields, [2]string{"耗时", formatDurationCN(e.nowFunc().Sub(startedAt))})

	e.sendNotify(NotifySuccess, NotifyMessage{
		Event:  NotifySuccess,
		Title:  "实例已达到目标规格",
		Body:   fmt.Sprintf("方案 [%s] 检测到目标实例已满足目标配置，任务已自动停止。", preset.Name),
		Fields: fields,
	})
	return st
}

func (e *Engine) completeUpgradeSuccess(
	ctx context.Context,
	client CloudClient,
	upgraded *config.SniperResult,
	effectiveRegion string,
	preset config.Preset,
	startedAt time.Time,
) config.SniperStatus {
	var res config.SniperResult
	if upgraded != nil {
		res = *upgraded
	}
	if res.InstanceID == "" {
		res.InstanceID = preset.TargetInstanceID
	}
	if res.DisplayName == "" {
		res.DisplayName = preset.DisplayName
	}
	if res.Region == "" {
		res.Region = effectiveRegion
	}
	if res.Shape == "" {
		res.Shape = preset.Shape
	}
	if res.OCPUs == 0 {
		res.OCPUs = preset.OCPUs
	}
	if res.MemoryInGBs == 0 {
		res.MemoryInGBs = preset.MemoryInGBs
	}

	e.mu.Lock()
	e.status.State = config.StateSucceeded
	e.status.NextAttemptAt = nil
	e.status.LastError = ""
	initialCopy := res
	e.status.Result = &initialCopy
	st := cloneStatus(e.status)
	e.mu.Unlock()

	e.logSuccess("原地升配请求已成功提交！目标规格 %s，实例正在自动重启生效（约 1~2 分钟）...", formatSpecs(res))
	e.broadcastStatus(st)

	if res.InstanceID != "" {
		lifecycle, pubIP, privIP, ipv6, err := client.WaitForInstanceIP(ctx, res.InstanceID, e.ipWaitTimeout)
		if err != nil {
			e.logWarn("升配已成功，但等待实例重启恢复超时（%v），请稍后检查实例状态", err)
		} else {
			if lifecycle != "" {
				res.LifecycleState = lifecycle
			}
			if pubIP != "" {
				res.PublicIP = pubIP
			}
			if privIP != "" {
				res.PrivateIP = privIP
			}
			if ipv6 != "" {
				res.IPv6Address = ipv6
			}
			if res.IPv6Address != "" {
				e.logSuccess("实例原地升级并重启完成：状态 [%s]，规格 [%s]，公网 IP [%s]，IPv6 [%s]",
					fallbackDash(res.LifecycleState), formatSpecs(res), fallbackDash(res.PublicIP), res.IPv6Address)
			} else {
				e.logSuccess("实例原地升级并重启完成：状态 [%s]，规格 [%s]，公网 IP [%s]",
					fallbackDash(res.LifecycleState), formatSpecs(res), fallbackDash(res.PublicIP))
			}
		}
	}

	e.mu.Lock()
	finalCopy := res
	e.status.Result = &finalCopy
	st = cloneStatus(e.status)
	e.mu.Unlock()

	e.broadcastStatus(st)

	elapsed := e.nowFunc().Sub(startedAt)
	fields := [][2]string{
		{"方案", preset.Name},
		{"实例名称", fallbackDash(res.DisplayName)},
		{"实例 ID", res.InstanceID},
		{"状态", fallbackDash(res.LifecycleState)},
		{"区域", fallbackDash(res.Region)},
		{"升级后规格", formatSpecs(res)},
		{"公网 IP", fallbackDash(res.PublicIP)},
		{"私网 IP", fallbackDash(res.PrivateIP)},
	}
	if res.IPv6Address != "" {
		fields = append(fields, [2]string{"IPv6 地址", res.IPv6Address})
	}
	fields = append(fields,
		[2]string{"尝试次数", fmt.Sprintf("%d", st.Attempts)},
		[2]string{"总耗时", formatDurationCN(elapsed)},
	)

	e.sendNotify(NotifySuccess, NotifyMessage{
		Event:  NotifySuccess,
		Title:  "OCI ARM 实例原地升级成功",
		Body:   fmt.Sprintf("方案 [%s] 已成功原地升级实例配置（数据与 IP 已保留）！", preset.Name),
		Fields: fields,
	})

	return st
}

func (e *Engine) finishTimeout(preset config.Preset, startedAt, now time.Time) {
	e.mu.Lock()
	e.status.State = config.StateStoppedTimeout
	e.status.NextAttemptAt = nil
	st := cloneStatus(e.status)
	e.mu.Unlock()

	elapsed := now.Sub(startedAt)
	e.logWarn("抢机任务已达到最大运行时长上限 (%s)，自动停止。共尝试 %d 次，无容量 %d 次，429 限流 %d 次",
		formatDurationCN(elapsed), st.Attempts, st.CapacityErrors, st.RateLimitHits)
	e.broadcastStatus(st)

	e.sendNotify(NotifyTimeout, NotifyMessage{
		Event: NotifyTimeout,
		Title: "抢机任务已超时停止",
		Body:  fmt.Sprintf("方案 [%s] 已达到最大运行时长，任务已自动结束。", preset.Name),
		Fields: [][2]string{
			{"方案", preset.Name},
			{"运行时长", formatDurationCN(elapsed)},
			{"总尝试次数", fmt.Sprintf("%d", st.Attempts)},
			{"容量不足次数", fmt.Sprintf("%d", st.CapacityErrors)},
			{"429 限流次数", fmt.Sprintf("%d", st.RateLimitHits)},
			{"网络错误次数", fmt.Sprintf("%d", st.NetworkErrors)},
		},
	})
}

func (e *Engine) maybeSendHeartbeat(preset config.Preset, startedAt, now time.Time, lastHeartbeat *time.Time) {
	if e.cfg == nil {
		return
	}
	notifyCfg := e.cfg.Get().Notify
	if notifyCfg.HeartbeatHours <= 0 {
		return
	}
	interval := time.Duration(notifyCfg.HeartbeatHours) * time.Hour
	if now.Sub(*lastHeartbeat) < interval {
		return
	}
	*lastHeartbeat = now

	st := e.Status()
	elapsed := now.Sub(startedAt)
	e.logInfo("发送运行心跳摘要: 已运行 %s，尝试 %d 次，容量不足 %d 次",
		formatDurationCN(elapsed), st.Attempts, st.CapacityErrors)

	e.sendNotify(NotifyHeartbeat, NotifyMessage{
		Event: NotifyHeartbeat,
		Title: "抢机任务运行心跳报告",
		Body:  fmt.Sprintf("方案 [%s] 仍在持续运行中。", preset.Name),
		Fields: [][2]string{
			{"方案", preset.Name},
			{"已运行时长", formatDurationCN(elapsed)},
			{"总尝试次数", fmt.Sprintf("%d", st.Attempts)},
			{"容量不足次数", fmt.Sprintf("%d", st.CapacityErrors)},
			{"429 限流次数", fmt.Sprintf("%d", st.RateLimitHits)},
			{"网络错误次数", fmt.Sprintf("%d", st.NetworkErrors)},
		},
	})
}

func (e *Engine) sendFatalNotification(preset config.Preset, st config.SniperStatus, ae *AttemptError, body string) {
	fields := [][2]string{
		{"方案", preset.Name},
		{"异常类型", ae.KindLabel()},
		{"尝试次数", fmt.Sprintf("%d", st.Attempts)},
		{"原因说明", ae.FriendlyMessage()},
	}

	e.sendNotify(NotifyFatalError, NotifyMessage{
		Event:  NotifyFatalError,
		Title:  "抢机任务已自动停止",
		Body:   body,
		Fields: fields,
	})
}

func (e *Engine) sendNotify(event NotifyEvent, msg NotifyMessage) {
	if e.notifier == nil || e.cfg == nil {
		return
	}
	notifyCfg := e.cfg.Get().Notify
	switch event {
	case NotifySuccess:
		if !notifyCfg.OnSuccess {
			return
		}
	case NotifyFatalError:
		if !notifyCfg.OnFatalError {
			return
		}
	case NotifyTimeout:
		if !notifyCfg.OnTimeout {
			return
		}
	case NotifyHeartbeat:
		if notifyCfg.HeartbeatHours <= 0 {
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), notifySendTimeout)
	defer cancel()
	e.notifier.Send(ctx, notifyCfg, msg)
}

func (e *Engine) logInfo(format string, args ...any) {
	if e.logs != nil {
		e.logs.Info(format, args...)
	}
}

func (e *Engine) logWarn(format string, args ...any) {
	if e.logs != nil {
		e.logs.Warn(format, args...)
	}
}

func (e *Engine) logError(format string, args ...any) {
	if e.logs != nil {
		e.logs.Error(format, args...)
	}
}

func (e *Engine) logSuccess(format string, args ...any) {
	if e.logs != nil {
		e.logs.Success(format, args...)
	}
}

func (e *Engine) broadcastStatus(st config.SniperStatus) {
	if e.logs != nil {
		e.logs.BroadcastStatus(st)
	}
}

func classifyError(err error) *AttemptError {
	var ae *AttemptError
	if errors.As(err, &ae) && ae != nil {
		if ae.Kind == "" {
			copied := *ae
			copied.Kind = ErrKindFatal
			return &copied
		}
		return ae
	}
	return &AttemptError{
		Kind:    ErrKindFatal,
		Message: err.Error(),
		Err:     err,
	}
}

func normalizeRetry(r config.RetryConfig) (minSec, maxSec, max429, backoff429Base, maxNet int) {
	minSec = r.MinIntervalSec
	maxSec = r.MaxIntervalSec
	if minSec <= 0 && maxSec <= 0 {
		minSec = defaultMinIntervalSec
		maxSec = defaultMaxIntervalSec
	} else if minSec < 0 {
		minSec = 0
	}
	if maxSec < minSec {
		maxSec = minSec
	}

	max429 = r.Max429Streak
	if max429 <= 0 {
		max429 = defaultMax429Streak
	}

	backoff429Base = r.Backoff429BaseSec
	if backoff429Base <= 0 {
		backoff429Base = defaultBackoff429BaseSec
	}

	maxNet = r.MaxNetworkErrorStreak
	if maxNet <= 0 {
		maxNet = defaultMaxNetworkStreak
	}
	return minSec, maxSec, max429, backoff429Base, maxNet
}

func cloneStatus(s config.SniperStatus) config.SniperStatus {
	out := s
	if s.StartedAt != nil {
		t := *s.StartedAt
		out.StartedAt = &t
	}
	if s.DeadlineAt != nil {
		t := *s.DeadlineAt
		out.DeadlineAt = &t
	}
	if s.NextAttemptAt != nil {
		t := *s.NextAttemptAt
		out.NextAttemptAt = &t
	}
	if s.LastAttemptAt != nil {
		t := *s.LastAttemptAt
		out.LastAttemptAt = &t
	}
	if s.Result != nil {
		r := *s.Result
		out.Result = &r
	}
	return out
}

func formatSpecs(res config.SniperResult) string {
	if res.Shape == "" {
		return "-"
	}
	if res.OCPUs > 0 || res.MemoryInGBs > 0 {
		return fmt.Sprintf("%s (%.0f OCPU / %.0f GB)", res.Shape, res.OCPUs, res.MemoryInGBs)
	}
	return res.Shape
}

func fallbackDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func formatDurationCN(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSec := int64(d.Round(time.Second) / time.Second)
	if totalSec == 0 && d > 0 {
		totalSec = 1
	}
	hours := totalSec / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	if hours > 0 {
		return fmt.Sprintf("%d小时%d分%d秒", hours, mins, secs)
	}
	if mins > 0 {
		return fmt.Sprintf("%d分%d秒", mins, secs)
	}
	return fmt.Sprintf("%d秒", secs)
}
