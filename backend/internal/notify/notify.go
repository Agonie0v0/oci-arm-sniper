package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

const (
	ChannelTelegram = "telegram"
	ChannelWeCom    = "wecom"

	defaultTelegramAPIBase = "https://api.telegram.org"
	defaultWeComAPIBase    = "https://qyapi.weixin.qq.com"
	defaultRequestTimeout  = 10 * time.Second
	defaultDispatchTimeout = 35 * time.Second
	defaultRetryBackoff    = 500 * time.Millisecond
	defaultMaxRetries      = 2
	maxResponseBodyBytes   = 1 << 20 // 1 MiB
)

// EventType identifies the category of notification event.
type EventType string

const (
	EventSuccess    EventType = "success"
	EventFatalError EventType = "fatal_error"
	EventTimeout    EventType = "timeout"
	EventHeartbeat  EventType = "heartbeat"
	EventTest       EventType = "test"
)

// Message is the channel-agnostic payload rendered by each notification channel.
type Message struct {
	Event  EventType
	Title  string
	Body   string
	Fields [][2]string
}

// DeliveryResult captures the outcome of delivering a notification to one channel.
type DeliveryResult struct {
	Channel   string `json:"channel"` // "telegram" | "wecom"
	Enabled   bool   `json:"enabled"`
	Success   bool   `json:"success"`
	Error     string `json:"error,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
}

// Notifier dispatches notifications across configured channels.
type Notifier interface {
	Send(ctx context.Context, cfg config.NotifyConfig, msg Message) []DeliveryResult
	SendTest(ctx context.Context, cfg config.NotifyConfig) []DeliveryResult
}

// Manager implements Notifier with concurrent channel delivery, retries, and WeCom token caching.
type Manager struct {
	httpClient      *http.Client
	telegramAPIBase string
	wecomAPIBase    string
	reqTimeout      time.Duration
	dispatchTimeout time.Duration
	retryBackoff    time.Duration
	maxRetries      int

	tokenMu    sync.Mutex
	tokenCache map[wecomTokenKey]wecomCachedToken
}

// NewManager creates a production Notifier with standard timeouts and default API endpoints.
func NewManager() Notifier {
	return newManager()
}

func newManager() *Manager {
	return &Manager{
		httpClient: &http.Client{
			Timeout: defaultRequestTimeout,
		},
		telegramAPIBase: defaultTelegramAPIBase,
		wecomAPIBase:    defaultWeComAPIBase,
		reqTimeout:      defaultRequestTimeout,
		dispatchTimeout: defaultDispatchTimeout,
		retryBackoff:    defaultRetryBackoff,
		maxRetries:      defaultMaxRetries,
		tokenCache:      make(map[wecomTokenKey]wecomCachedToken),
	}
}

// SetHTTPClient overrides the HTTP client used for outgoing requests (primarily for testing).
func (m *Manager) SetHTTPClient(client *http.Client) {
	if client != nil {
		m.httpClient = client
	}
}

// SetWeComAPIBase overrides the Enterprise WeChat API base URL (primarily for testing).
func (m *Manager) SetWeComAPIBase(base string) {
	if strings.TrimSpace(base) != "" {
		m.wecomAPIBase = strings.TrimRight(strings.TrimSpace(base), "/")
	}
}

// Send dispatches msg to all enabled channels if msg.Event passes event gating rules.
func (m *Manager) Send(ctx context.Context, cfg config.NotifyConfig, msg Message) []DeliveryResult {
	if !shouldSendEvent(cfg, msg.Event) {
		return nil
	}
	return m.dispatch(ctx, cfg, msg, false)
}

// SendTest sends a friendly test notification to every enabled channel and reports all channels.
func (m *Manager) SendTest(ctx context.Context, cfg config.NotifyConfig) []DeliveryResult {
	msg := Message{
		Event: EventTest,
		Title: "OCI ARM 抢机助手 - 通知测试",
		Body:  "如果您收到此消息，说明通知渠道配置正常。",
		Fields: [][2]string{
			{"测试时间", time.Now().Format("2006-01-02 15:04:05 MST")},
		},
	}
	return m.dispatch(ctx, cfg, msg, true)
}

func shouldSendEvent(cfg config.NotifyConfig, event EventType) bool {
	switch event {
	case EventSuccess:
		return cfg.OnSuccess
	case EventFatalError:
		return cfg.OnFatalError
	case EventTimeout:
		return cfg.OnTimeout
	case EventHeartbeat, EventTest:
		return true
	default:
		return true
	}
}

func (m *Manager) dispatch(ctx context.Context, cfg config.NotifyConfig, msg Message, includeDisabled bool) []DeliveryResult {
	if ctx == nil {
		ctx = context.Background()
	}

	dispatchCtx, cancel := context.WithTimeout(ctx, m.dispatchTimeout)
	defer cancel()

	var (
		tgRes    DeliveryResult
		wecomRes DeliveryResult
		wg       sync.WaitGroup
	)

	if cfg.Telegram.Enabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tgRes = m.runChannel(ChannelTelegram, func() error {
				return m.sendTelegram(dispatchCtx, cfg.Telegram, msg)
			})
		}()
	} else {
		tgRes = DeliveryResult{
			Channel: ChannelTelegram,
			Enabled: false,
			Success: false,
		}
	}

	if cfg.WeCom.Enabled {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wecomRes = m.runChannel(ChannelWeCom, func() error {
				return m.sendWeCom(dispatchCtx, cfg.WeCom, msg)
			})
		}()
	} else {
		wecomRes = DeliveryResult{
			Channel: ChannelWeCom,
			Enabled: false,
			Success: false,
		}
	}

	wg.Wait()

	results := make([]DeliveryResult, 0, 2)
	if cfg.Telegram.Enabled || includeDisabled {
		results = append(results, tgRes)
	}
	if cfg.WeCom.Enabled || includeDisabled {
		results = append(results, wecomRes)
	}
	return results
}

func (m *Manager) runChannel(channel string, fn func() error) (res DeliveryResult) {
	start := time.Now()
	res = DeliveryResult{
		Channel: channel,
		Enabled: true,
	}
	defer func() {
		if r := recover(); r != nil {
			res.Success = false
			res.Error = fmt.Sprintf("internal panic: %v", r)
		}
		res.LatencyMs = time.Since(start).Milliseconds()
	}()

	if err := fn(); err != nil {
		res.Success = false
		res.Error = err.Error()
		return res
	}
	res.Success = true
	return res
}

type retryableError struct {
	err error
}

func (e *retryableError) Error() string { return e.err.Error() }
func (e *retryableError) Unwrap() error { return e.err }

func wrapRetryable(err error) error {
	if err == nil {
		return nil
	}
	return &retryableError{err: err}
}

func isRetryable(err error) bool {
	var re *retryableError
	return errors.As(err, &re)
}

func (m *Manager) doWithRetry(ctx context.Context, fn func(attemptCtx context.Context) error) error {
	attempts := 1 + m.maxRetries
	if attempts < 1 {
		attempts = 1
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		}

		reqCtx, cancel := context.WithTimeout(ctx, m.reqTimeout)
		err := fn(reqCtx)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err

		if !isRetryable(err) || ctx.Err() != nil || attempt == attempts-1 {
			return err
		}

		delay := m.retryBackoff * time.Duration(attempt+1)
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return lastErr
}

func sanitizeSecrets(text string, secrets ...string) string {
	out := text
	for _, s := range secrets {
		if s != "" {
			out = strings.ReplaceAll(out, s, "***")
		}
	}
	return out
}
