package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
)

type telegramSendRequest struct {
	ChatID                string `json:"chat_id"`
	Text                  string `json:"text"`
	ParseMode             string `json:"parse_mode"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview"`
}

type telegramSendResponse struct {
	OK          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
}

func (m *Manager) sendTelegram(ctx context.Context, cfg config.TelegramConfig, msg Message) error {
	botToken := strings.TrimSpace(cfg.BotToken)
	chatID := strings.TrimSpace(cfg.ChatID)
	if botToken == "" {
		return fmt.Errorf("telegram bot_token is required")
	}
	if chatID == "" {
		return fmt.Errorf("telegram chat_id is required")
	}

	apiBase := strings.TrimSpace(cfg.APIBase)
	if apiBase == "" {
		apiBase = m.telegramAPIBase
	}
	endpoint := strings.TrimRight(apiBase, "/") + "/bot" + botToken + "/sendMessage"

	client, cleanup, err := m.telegramHTTPClient(cfg.ProxyURL)
	if err != nil {
		return err
	}
	defer cleanup()

	payload := telegramSendRequest{
		ChatID:                chatID,
		Text:                  formatTelegramHTML(msg),
		ParseMode:             "HTML",
		DisableWebPagePreview: true,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal telegram payload: %w", err)
	}

	return m.doWithRetry(ctx, func(attemptCtx context.Context) error {
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return fmt.Errorf("build telegram request: %s", sanitizeSecrets(err.Error(), botToken))
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			return wrapRetryable(fmt.Errorf("telegram request failed: %s", sanitizeSecrets(err.Error(), botToken)))
		}
		defer resp.Body.Close()

		respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
		if err != nil {
			return wrapRetryable(fmt.Errorf("read telegram response: %w", err))
		}

		var tgResp telegramSendResponse
		decodeErr := json.Unmarshal(respBody, &tgResp)

		if resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			if decodeErr == nil && tgResp.Description != "" {
				return wrapRetryable(fmt.Errorf("telegram HTTP %d: %s", resp.StatusCode, tgResp.Description))
			}
			return wrapRetryable(fmt.Errorf("telegram HTTP %d", resp.StatusCode))
		}

		if resp.StatusCode != http.StatusOK {
			if decodeErr == nil && tgResp.Description != "" {
				return fmt.Errorf("telegram HTTP %d: %s", resp.StatusCode, tgResp.Description)
			}
			return fmt.Errorf("telegram HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		if decodeErr != nil {
			return fmt.Errorf("decode telegram response: %w", decodeErr)
		}
		if !tgResp.OK {
			if tgResp.Description != "" {
				return fmt.Errorf("telegram API error: %s", tgResp.Description)
			}
			return fmt.Errorf("telegram API returned ok=false")
		}
		return nil
	})
}

func (m *Manager) telegramHTTPClient(proxyURL string) (*http.Client, func(), error) {
	noop := func() {}
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return m.httpClient, noop, nil
	}

	parsedURL, err := url.Parse(proxyURL)
	if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
		return nil, noop, fmt.Errorf("invalid telegram proxy_url")
	}

	var tr *http.Transport
	if baseTr, ok := m.httpClient.Transport.(*http.Transport); ok && baseTr != nil {
		tr = baseTr.Clone()
	} else if defTr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = defTr.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.Proxy = http.ProxyURL(parsedURL)

	client := &http.Client{
		Transport: tr,
		Timeout:   m.reqTimeout,
	}
	return client, tr.CloseIdleConnections, nil
}

func formatTelegramHTML(msg Message) string {
	var b strings.Builder

	title := strings.TrimSpace(msg.Title)
	if title != "" {
		b.WriteString("<b>")
		b.WriteString(html.EscapeString(title))
		b.WriteString("</b>")
	}

	body := strings.TrimSpace(msg.Body)
	if body != "" {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(html.EscapeString(body))
	}

	if len(msg.Fields) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		for i, f := range msg.Fields {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("<b>")
			b.WriteString(html.EscapeString(f[0]))
			b.WriteString(":</b> <code>")
			b.WriteString(html.EscapeString(f[1]))
			b.WriteString("</code>")
		}
	}

	if b.Len() == 0 {
		return html.EscapeString(string(msg.Event))
	}
	return b.String()
}
