package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

func TestTelegramSuccessAndHTMLEscaping(t *testing.T) {
	var gotPath string
	var gotPayload telegramSendRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())

	cfg := config.NotifyConfig{
		OnSuccess: true,
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "123456:ABC-DEF",
			ChatID:   "987654321",
			APIBase:  srv.URL,
		},
	}

	msg := Message{
		Event: EventSuccess,
		Title: "Instance <ARM> & Ready",
		Body:  "Check <script> & > 0",
		Fields: [][2]string{
			{"Region & AD", "ap-tokyo-1 <AD-1>"},
			{"Public IP", "1.2.3.4"},
		},
	}

	results := mgr.Send(context.Background(), cfg, msg)
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d: %+v", len(results), results)
	}
	res := results[0]
	if res.Channel != ChannelTelegram || !res.Enabled || !res.Success || res.Error != "" {
		t.Fatalf("unexpected delivery result: %+v", res)
	}
	if gotPath != "/bot123456:ABC-DEF/sendMessage" {
		t.Fatalf("unexpected endpoint path: %s", gotPath)
	}
	if gotPayload.ChatID != "987654321" || gotPayload.ParseMode != "HTML" || !gotPayload.DisableWebPagePreview {
		t.Fatalf("unexpected telegram payload metadata: %+v", gotPayload)
	}

	expectedSnippets := []string{
		"<b>Instance &lt;ARM&gt; &amp; Ready</b>",
		"Check &lt;script&gt; &amp; &gt; 0",
		"<b>Region &amp; AD:</b> <code>ap-tokyo-1 &lt;AD-1&gt;</code>",
		"<b>Public IP:</b> <code>1.2.3.4</code>",
	}
	for _, want := range expectedSnippets {
		if !strings.Contains(gotPayload.Text, want) {
			t.Errorf("expected text to contain %q, got:\n%s", want, gotPayload.Text)
		}
	}
}

func TestTelegramAPIErrorResponse(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())
	mgr.retryBackoff = 5 * time.Millisecond

	cfg := config.NotifyConfig{
		OnFatalError: true,
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "secret-token",
			ChatID:   "bad-chat",
			APIBase:  srv.URL,
		},
	}

	results := mgr.Send(context.Background(), cfg, Message{
		Event: EventFatalError,
		Title: "Fatal Error",
		Body:  "Auth failed",
	})
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].Success {
		t.Fatalf("expected failure, got success")
	}
	if !strings.Contains(results[0].Error, "Bad Request: chat not found") {
		t.Fatalf("expected telegram description in error, got: %q", results[0].Error)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected no retry on 4xx error, got %d calls", calls.Load())
	}
}

func TestTelegramHTTP200OkFalse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":false,"description":"bot was blocked by the user"}`))
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())

	cfg := config.NotifyConfig{
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "token",
			ChatID:   "123",
			APIBase:  srv.URL,
		},
	}

	results := mgr.Send(context.Background(), cfg, Message{
		Event: EventHeartbeat,
		Title: "Heartbeat",
	})
	if len(results) != 1 || results[0].Success {
		t.Fatalf("expected failure on ok=false, got: %+v", results)
	}
	if !strings.Contains(results[0].Error, "bot was blocked by the user") {
		t.Fatalf("unexpected error: %q", results[0].Error)
	}
}

func TestTelegramRetryOn5xxThenSucceed(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n < 3 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"ok":false,"description":"bad gateway"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())
	mgr.retryBackoff = 5 * time.Millisecond

	cfg := config.NotifyConfig{
		OnTimeout: true,
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "token",
			ChatID:   "123",
			APIBase:  srv.URL,
		},
	}

	results := mgr.Send(context.Background(), cfg, Message{
		Event: EventTimeout,
		Title: "Timed out",
	})
	if len(results) != 1 || !results[0].Success {
		t.Fatalf("expected success after retries, got: %+v", results)
	}
	if calls.Load() != 3 {
		t.Fatalf("expected 3 attempts (1 + 2 retries), got %d", calls.Load())
	}
}

func TestWeComWebhookSuccessAndFailure(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		var gotPayload wecomWebhookRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewDecoder(r.Body).Decode(&gotPayload); err != nil {
				t.Errorf("decode webhook payload: %v", err)
			}
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
		}))
		defer srv.Close()

		mgr := newManager()
		mgr.SetHTTPClient(srv.Client())

		cfg := config.NotifyConfig{
			OnSuccess: true,
			WeCom: config.WeComConfig{
				Enabled:    true,
				Mode:       "webhook",
				WebhookURL: srv.URL + "/cgi-bin/webhook/send?key=abc",
			},
		}

		results := mgr.Send(context.Background(), cfg, Message{
			Event: EventSuccess,
			Title: "抢占成功",
			Body:  "ARM 实例已创建",
			Fields: [][2]string{
				{"公网 IP", "129.150.1.2"},
				{"OCID", "ocid1.instance.oc1.iad.xyz"},
			},
		})
		if len(results) != 1 || !results[0].Success || results[0].Channel != ChannelWeCom {
			t.Fatalf("unexpected wecom webhook result: %+v", results)
		}
		if gotPayload.MsgType != "markdown" {
			t.Fatalf("expected msgtype markdown, got %q", gotPayload.MsgType)
		}
		if !strings.Contains(gotPayload.Markdown.Content, "### 抢占成功") ||
			!strings.Contains(gotPayload.Markdown.Content, "`129.150.1.2`") ||
			!strings.Contains(gotPayload.Markdown.Content, "`ocid1.instance.oc1.iad.xyz`") {
			t.Fatalf("unexpected markdown content:\n%s", gotPayload.Markdown.Content)
		}
	})

	t.Run("non-zero errcode", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"errcode":93000,"errmsg":"invalid webhook url"}`))
		}))
		defer srv.Close()

		mgr := newManager()
		mgr.SetHTTPClient(srv.Client())

		cfg := config.NotifyConfig{
			OnSuccess: true,
			WeCom: config.WeComConfig{
				Enabled:    true,
				Mode:       "", // defaults to webhook
				WebhookURL: srv.URL,
			},
		}

		results := mgr.Send(context.Background(), cfg, Message{
			Event: EventSuccess,
			Title: "Test",
		})
		if len(results) != 1 || results[0].Success {
			t.Fatalf("expected failure on non-zero errcode, got: %+v", results)
		}
		if !strings.Contains(results[0].Error, "93000") || !strings.Contains(results[0].Error, "invalid webhook url") {
			t.Fatalf("unexpected error: %q", results[0].Error)
		}
	})
}

func TestWeComAppTokenCachingAndAutoRefreshOn42001(t *testing.T) {
	var tokenFetches atomic.Int32
	var sendCalls atomic.Int32
	var expireNextSend atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			n := tokenFetches.Add(1)
			if r.URL.Query().Get("corpid") != "ww123" || r.URL.Query().Get("corpsecret") != "sec456" {
				t.Errorf("unexpected gettoken query: %s", r.URL.RawQuery)
			}
			tok := "token-v1"
			if n >= 2 {
				tok = "token-v2"
			}
			_ = json.NewEncoder(w).Encode(wecomTokenResponse{
				ErrCode:     0,
				ErrMsg:      "ok",
				AccessToken: tok,
				ExpiresIn:   7200,
			})

		case "/cgi-bin/message/send":
			sendCalls.Add(1)
			tok := r.URL.Query().Get("access_token")
			var payload wecomAppSendRequest
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode app send payload: %v", err)
			}
			if payload.ToUser != "@all" || payload.AgentID != 1000002 || payload.MsgType != "markdown" {
				t.Errorf("unexpected app send payload: %+v", payload)
			}
			if expireNextSend.Load() && tok == "token-v1" {
				_ = json.NewEncoder(w).Encode(wecomAPIResponse{
					ErrCode: 42001,
					ErrMsg:  "access_token expired",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(wecomAPIResponse{
				ErrCode: 0,
				ErrMsg:  "ok",
			})

		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())
	mgr.SetWeComAPIBase(srv.URL)

	cfg := config.NotifyConfig{
		OnSuccess: true,
		WeCom: config.WeComConfig{
			Enabled:    true,
			Mode:       "app",
			CorpID:     "ww123",
			AgentID:    1000002,
			CorpSecret: "sec456",
		},
	}

	// 1st send: fetches token-v1 and caches it.
	res1 := mgr.Send(context.Background(), cfg, Message{Event: EventSuccess, Title: "First"})
	if len(res1) != 1 || !res1[0].Success {
		t.Fatalf("first send failed: %+v", res1)
	}
	if tokenFetches.Load() != 1 || sendCalls.Load() != 1 {
		t.Fatalf("expected 1 token fetch and 1 send call, got %d / %d", tokenFetches.Load(), sendCalls.Load())
	}

	// 2nd send: reuses cached token-v1 (no additional gettoken call).
	res2 := mgr.Send(context.Background(), cfg, Message{Event: EventSuccess, Title: "Second"})
	if len(res2) != 1 || !res2[0].Success {
		t.Fatalf("second send failed: %+v", res2)
	}
	if tokenFetches.Load() != 1 || sendCalls.Load() != 2 {
		t.Fatalf("expected cached token reuse (1 fetch, 2 sends), got %d / %d", tokenFetches.Load(), sendCalls.Load())
	}

	// 3rd send: server rejects token-v1 with 42001 -> manager invalidates cache, fetches token-v2, and retries once.
	expireNextSend.Store(true)
	res3 := mgr.Send(context.Background(), cfg, Message{Event: EventSuccess, Title: "Third"})
	if len(res3) != 1 || !res3[0].Success {
		t.Fatalf("third send after 42001 refresh failed: %+v", res3)
	}
	if tokenFetches.Load() != 2 || sendCalls.Load() != 4 {
		t.Fatalf("expected 2 token fetches and 4 send calls, got %d / %d", tokenFetches.Load(), sendCalls.Load())
	}
}

func TestEventGating(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())

	cfg := config.NotifyConfig{
		OnSuccess:    false,
		OnFatalError: false,
		OnTimeout:    false,
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "token",
			ChatID:   "123",
			APIBase:  srv.URL,
		},
	}

	for _, ev := range []EventType{EventSuccess, EventFatalError, EventTimeout} {
		results := mgr.Send(context.Background(), cfg, Message{Event: ev, Title: "Gated"})
		if len(results) != 0 {
			t.Fatalf("expected event %s to be skipped, got %+v", ev, results)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for gated events, got %d", calls.Load())
	}

	// Heartbeat and Test always send regardless of gating flags.
	for _, ev := range []EventType{EventHeartbeat, EventTest} {
		results := mgr.Send(context.Background(), cfg, Message{Event: ev, Title: "Always"})
		if len(results) != 1 || !results[0].Success {
			t.Fatalf("expected event %s to send, got %+v", ev, results)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 HTTP calls for heartbeat+test, got %d", calls.Load())
	}
}

func TestSendTestOneEnabledOneDisabled(t *testing.T) {
	var gotText string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload telegramSendRequest
		_ = json.NewDecoder(r.Body).Decode(&payload)
		gotText = payload.Text
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())

	cfg := config.NotifyConfig{
		OnSuccess:    false,
		OnFatalError: false,
		OnTimeout:    false,
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "token",
			ChatID:   "123",
			APIBase:  srv.URL,
		},
		WeCom: config.WeComConfig{
			Enabled:    false,
			Mode:       "webhook",
			WebhookURL: "http://127.0.0.1:1/should-not-be-called",
		},
	}

	results := mgr.SendTest(context.Background(), cfg)
	if len(results) != 2 {
		t.Fatalf("expected 2 channel results from SendTest, got %d: %+v", len(results), results)
	}

	var tg, wc DeliveryResult
	for _, r := range results {
		switch r.Channel {
		case ChannelTelegram:
			tg = r
		case ChannelWeCom:
			wc = r
		default:
			t.Fatalf("unexpected channel: %q", r.Channel)
		}
	}

	if !tg.Enabled || !tg.Success || tg.Error != "" {
		t.Fatalf("expected enabled telegram success, got: %+v", tg)
	}
	if wc.Enabled || wc.Success || wc.Error != "" {
		t.Fatalf("expected disabled wecom result (Enabled:false, Success:false), got: %+v", wc)
	}
	if !strings.Contains(gotText, "OCI ARM 抢机助手 - 通知测试") ||
		!strings.Contains(gotText, "如果您收到此消息，说明通知渠道配置正常。") {
		t.Fatalf("unexpected SendTest message text:\n%s", gotText)
	}
}

func TestWeComAppAutoRefreshOn40014(t *testing.T) {
	var tokenFetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			n := tokenFetches.Add(1)
			tok := "stale"
			if n >= 2 {
				tok = "fresh"
			}
			_ = json.NewEncoder(w).Encode(wecomTokenResponse{
				ErrCode:     0,
				ErrMsg:      "ok",
				AccessToken: tok,
				ExpiresIn:   7200,
			})
		case "/cgi-bin/message/send":
			if r.URL.Query().Get("access_token") == "stale" {
				_ = json.NewEncoder(w).Encode(wecomAPIResponse{
					ErrCode: 40014,
					ErrMsg:  "invalid access_token",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(wecomAPIResponse{ErrCode: 0, ErrMsg: "ok"})
		}
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())
	mgr.SetWeComAPIBase(srv.URL)

	cfg := config.NotifyConfig{
		OnSuccess: true,
		WeCom: config.WeComConfig{
			Enabled:    true,
			Mode:       "app",
			CorpID:     "corp",
			AgentID:    1001,
			CorpSecret: "secret",
			ToUser:     "alice",
		},
	}

	res := mgr.Send(context.Background(), cfg, Message{Event: EventSuccess, Title: "Retry 40014"})
	if len(res) != 1 || !res[0].Success {
		t.Fatalf("expected success after 40014 refresh, got: %+v", res)
	}
	if tokenFetches.Load() != 2 {
		t.Fatalf("expected 2 token fetches, got %d", tokenFetches.Load())
	}
}

func TestTelegramProxyURLAndConcurrentDispatch(t *testing.T) {
	var proxyHit atomic.Bool
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHit.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer proxySrv.Close()

	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"ok"}`))
	}))
	defer wecomSrv.Close()

	mgr := newManager()
	cfg := config.NotifyConfig{
		OnSuccess: true,
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "tok",
			ChatID:   "42",
			APIBase:  "http://telegram.example.invalid",
			ProxyURL: proxySrv.URL,
		},
		WeCom: config.WeComConfig{
			Enabled:    true,
			Mode:       "webhook",
			WebhookURL: wecomSrv.URL,
		},
	}

	results := mgr.Send(context.Background(), cfg, Message{Event: EventSuccess, Title: "Both"})
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d: %+v", len(results), results)
	}
	for _, r := range results {
		if !r.Enabled || !r.Success {
			t.Fatalf("expected both channels to succeed, got: %+v", results)
		}
	}
	if !proxyHit.Load() {
		t.Fatalf("expected telegram request to route through proxy server")
	}
}

func TestRetryHonorsContextCancellation(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	mgr := newManager()
	mgr.SetHTTPClient(srv.Client())
	mgr.retryBackoff = 5 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()

	cfg := config.NotifyConfig{
		Telegram: config.TelegramConfig{
			Enabled:  true,
			BotToken: "tok",
			ChatID:   "1",
			APIBase:  srv.URL,
		},
	}

	start := time.Now()
	results := mgr.Send(ctx, cfg, Message{Event: EventHeartbeat, Title: "Cancel"})
	elapsed := time.Since(start)

	if len(results) != 1 || results[0].Success {
		t.Fatalf("expected failure on canceled context, got: %+v", results)
	}
	if elapsed > time.Second {
		t.Fatalf("expected prompt cancellation, took %v", elapsed)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 attempt before cancellation during backoff, got %d", calls.Load())
	}
}

