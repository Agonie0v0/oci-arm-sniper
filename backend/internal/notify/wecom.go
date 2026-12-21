package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

const (
	wecomErrInvalidToken = 40014
	wecomErrExpiredToken = 42001

	defaultWeComTokenMargin = 5 * time.Minute
)

type wecomTokenKey struct {
	corpID     string
	corpSecret string
}

type wecomCachedToken struct {
	token     string
	expiresAt time.Time
}

type wecomMarkdownContent struct {
	Content string `json:"content"`
}

type wecomWebhookRequest struct {
	MsgType  string               `json:"msgtype"`
	Markdown wecomMarkdownContent `json:"markdown"`
}

type wecomAppSendRequest struct {
	ToUser   string               `json:"touser"`
	MsgType  string               `json:"msgtype"`
	AgentID  int                  `json:"agentid"`
	Markdown wecomMarkdownContent `json:"markdown"`
}

type wecomAPIResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

type wecomTokenResponse struct {
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

func (m *Manager) sendWeCom(ctx context.Context, cfg config.WeComConfig, msg Message) error {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	content := formatWeComMarkdown(msg)

	switch mode {
	case "", "webhook":
		return m.sendWeComWebhook(ctx, cfg, content)
	case "app":
		return m.sendWeComApp(ctx, cfg, content)
	default:
		return fmt.Errorf("unsupported wecom mode: %q", cfg.Mode)
	}
}

func (m *Manager) sendWeComWebhook(ctx context.Context, cfg config.WeComConfig, content string) error {
	webhookURL := strings.TrimSpace(cfg.WebhookURL)
	if webhookURL == "" {
		return fmt.Errorf("wecom webhook_url is required")
	}

	payload := wecomWebhookRequest{
		MsgType: "markdown",
		Markdown: wecomMarkdownContent{
			Content: content,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal wecom webhook payload: %w", err)
	}

	return m.doWithRetry(ctx, func(attemptCtx context.Context) error {
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, webhookURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return fmt.Errorf("build wecom webhook request: %s", sanitizeSecrets(err.Error(), webhookURL))
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := m.httpClient.Do(req)
		if err != nil {
			return wrapRetryable(fmt.Errorf("wecom webhook request failed: %s", sanitizeSecrets(err.Error(), webhookURL)))
		}
		defer resp.Body.Close()

		respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		if err != nil {
			return wrapRetryable(fmt.Errorf("read wecom webhook response: %w", err))
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			return wrapRetryable(fmt.Errorf("wecom webhook HTTP %d", resp.StatusCode))
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("wecom webhook HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		var apiResp wecomAPIResponse
		if err := json.Unmarshal(respBody, &apiResp); err != nil {
			return fmt.Errorf("decode wecom webhook response: %w", err)
		}
		if apiResp.ErrCode != 0 {
			return fmt.Errorf("wecom webhook error %d: %s", apiResp.ErrCode, apiResp.ErrMsg)
		}
		return nil
	})
}

func (m *Manager) sendWeComApp(ctx context.Context, cfg config.WeComConfig, content string) error {
	corpID := strings.TrimSpace(cfg.CorpID)
	corpSecret := strings.TrimSpace(cfg.CorpSecret)
	if corpID == "" {
		return fmt.Errorf("wecom corp_id is required")
	}
	if corpSecret == "" {
		return fmt.Errorf("wecom corp_secret is required")
	}
	if cfg.AgentID <= 0 {
		return fmt.Errorf("wecom agent_id must be positive")
	}

	toUser := strings.TrimSpace(cfg.ToUser)
	if toUser == "" {
		toUser = "@all"
	}

	payload := wecomAppSendRequest{
		ToUser:  toUser,
		MsgType: "markdown",
		AgentID: cfg.AgentID,
		Markdown: wecomMarkdownContent{
			Content: content,
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal wecom app payload: %w", err)
	}

	token, err := m.getWeComAccessToken(ctx, corpID, corpSecret, false)
	if err != nil {
		return err
	}

	errCode, err := m.postWeComAppMessage(ctx, token, bodyBytes)
	if err == nil {
		return nil
	}

	if errCode == wecomErrInvalidToken || errCode == wecomErrExpiredToken {
		m.invalidateWeComToken(corpID, corpSecret, token)
		freshToken, tokErr := m.getWeComAccessToken(ctx, corpID, corpSecret, true)
		if tokErr != nil {
			return tokErr
		}
		_, retryErr := m.postWeComAppMessage(ctx, freshToken, bodyBytes)
		return retryErr
	}

	return err
}

func (m *Manager) postWeComAppMessage(ctx context.Context, accessToken string, bodyBytes []byte) (int, error) {
	endpoint := strings.TrimRight(m.wecomAPIBase, "/") + "/cgi-bin/message/send?access_token=" + url.QueryEscape(accessToken)
	var apiErrCode int

	err := m.doWithRetry(ctx, func(attemptCtx context.Context) error {
		apiErrCode = 0
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return fmt.Errorf("build wecom app request: %s", sanitizeSecrets(err.Error(), accessToken))
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := m.httpClient.Do(req)
		if err != nil {
			return wrapRetryable(fmt.Errorf("wecom app request failed: %s", sanitizeSecrets(err.Error(), accessToken)))
		}
		defer resp.Body.Close()

		respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		if err != nil {
			return wrapRetryable(fmt.Errorf("read wecom app response: %w", err))
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			return wrapRetryable(fmt.Errorf("wecom app HTTP %d", resp.StatusCode))
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("wecom app HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		var apiResp wecomAPIResponse
		if err := json.Unmarshal(respBody, &apiResp); err != nil {
			return fmt.Errorf("decode wecom app response: %w", err)
		}
		if apiResp.ErrCode != 0 {
			apiErrCode = apiResp.ErrCode
			return fmt.Errorf("wecom app error %d: %s", apiResp.ErrCode, apiResp.ErrMsg)
		}
		return nil
	})
	return apiErrCode, err
}

func (m *Manager) getWeComAccessToken(ctx context.Context, corpID, corpSecret string, forceRefresh bool) (string, error) {
	key := wecomTokenKey{corpID: corpID, corpSecret: corpSecret}

	if !forceRefresh {
		m.tokenMu.Lock()
		cached, ok := m.tokenCache[key]
		m.tokenMu.Unlock()
		if ok && cached.token != "" && time.Now().Before(cached.expiresAt) {
			return cached.token, nil
		}
	}

	params := url.Values{}
	params.Set("corpid", corpID)
	params.Set("corpsecret", corpSecret)
	endpoint := strings.TrimRight(m.wecomAPIBase, "/") + "/cgi-bin/gettoken?" + params.Encode()

	var tokenResp wecomTokenResponse
	err := m.doWithRetry(ctx, func(attemptCtx context.Context) error {
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			return fmt.Errorf("build wecom gettoken request: %s", sanitizeSecrets(err.Error(), corpSecret))
		}

		resp, err := m.httpClient.Do(req)
		if err != nil {
			return wrapRetryable(fmt.Errorf("wecom gettoken request failed: %s", sanitizeSecrets(err.Error(), corpSecret)))
		}
		defer resp.Body.Close()

		respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		if err != nil {
			return wrapRetryable(fmt.Errorf("read wecom gettoken response: %w", err))
		}

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			return wrapRetryable(fmt.Errorf("wecom gettoken HTTP %d", resp.StatusCode))
		}
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("wecom gettoken HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		var parsed wecomTokenResponse
		if err := json.Unmarshal(respBody, &parsed); err != nil {
			return fmt.Errorf("decode wecom gettoken response: %w", err)
		}
		if parsed.ErrCode != 0 {
			return fmt.Errorf("wecom gettoken error %d: %s", parsed.ErrCode, parsed.ErrMsg)
		}
		if parsed.AccessToken == "" {
			return fmt.Errorf("wecom gettoken returned empty access_token")
		}
		tokenResp = parsed
		return nil
	})
	if err != nil {
		return "", err
	}

	expiresIn := tokenResp.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 7200
	}
	ttl := time.Duration(expiresIn) * time.Second
	margin := defaultWeComTokenMargin
	if ttl <= margin*2 {
		margin = ttl / 5
	}
	expiresAt := time.Now().Add(ttl - margin)

	m.tokenMu.Lock()
	m.tokenCache[key] = wecomCachedToken{
		token:     tokenResp.AccessToken,
		expiresAt: expiresAt,
	}
	m.tokenMu.Unlock()

	return tokenResp.AccessToken, nil
}

func (m *Manager) invalidateWeComToken(corpID, corpSecret, failedToken string) {
	key := wecomTokenKey{corpID: corpID, corpSecret: corpSecret}
	m.tokenMu.Lock()
	defer m.tokenMu.Unlock()
	if cached, ok := m.tokenCache[key]; ok && (failedToken == "" || cached.token == failedToken) {
		delete(m.tokenCache, key)
	}
}

func formatWeComMarkdown(msg Message) string {
	var b strings.Builder

	title := strings.TrimSpace(msg.Title)
	if title != "" {
		b.WriteString("### ")
		b.WriteString(title)
	}

	body := strings.TrimSpace(msg.Body)
	if body != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(body)
	}

	if len(msg.Fields) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		for i, f := range msg.Fields {
			if i > 0 {
				b.WriteByte('\n')
			}
			val := strings.ReplaceAll(f[1], "`", "'")
			b.WriteString("> **")
			b.WriteString(f[0])
			b.WriteString("**: `")
			b.WriteString(val)
			b.WriteString("`")
		}
	}

	if b.Len() == 0 {
		return string(msg.Event)
	}
	return b.String()
}
