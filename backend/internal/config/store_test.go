package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreDefaultsAndReload(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	// Verify directories were created.
	for _, sub := range []string{"", "keys", "logs"} {
		info, err := os.Stat(filepath.Join(dir, sub))
		if err != nil || !info.IsDir() {
			t.Fatalf("expected directory %q to exist: err=%v", sub, err)
		}
	}

	if store.DataDir() != dir {
		t.Fatalf("DataDir() = %q, want %q", store.DataDir(), dir)
	}
	wantKeyPath := filepath.Join(dir, "keys", "oci_api_key.pem")
	if store.KeyFilePath() != wantKeyPath {
		t.Fatalf("KeyFilePath() = %q, want %q", store.KeyFilePath(), wantKeyPath)
	}
	wantLogPath := filepath.Join(dir, "logs", "sniper.log")
	if store.LogFilePath() != wantLogPath {
		t.Fatalf("LogFilePath() = %q, want %q", store.LogFilePath(), wantLogPath)
	}

	cfg := store.Get()
	if cfg.Server.ListenAddr != ":8080" {
		t.Fatalf("ListenAddr = %q, want :8080", cfg.Server.ListenAddr)
	}
	if len(cfg.Auth.SessionSecret) != 64 {
		t.Fatalf("SessionSecret len = %d, want 64 hex chars", len(cfg.Auth.SessionSecret))
	}
	if cfg.OCI.Region != "ap-tokyo-1" {
		t.Fatalf("OCI.Region = %q, want ap-tokyo-1", cfg.OCI.Region)
	}
	if cfg.ActivePresetID != "arm-2c12g" {
		t.Fatalf("ActivePresetID = %q, want arm-2c12g", cfg.ActivePresetID)
	}
	if len(cfg.Presets) != 3 {
		t.Fatalf("len(Presets) = %d, want 3", len(cfg.Presets))
	}
	if !cfg.Notify.OnSuccess || !cfg.Notify.OnFatalError || !cfg.Notify.OnTimeout || cfg.Notify.HeartbeatHours != 0 {
		t.Fatalf("unexpected default notify flags: %+v", cfg.Notify)
	}
	if cfg.Notify.Telegram.APIBase != "https://api.telegram.org" {
		t.Fatalf("Telegram.APIBase = %q", cfg.Notify.Telegram.APIBase)
	}
	if cfg.Notify.WeCom.Mode != "webhook" || cfg.Notify.WeCom.ToUser != "@all" {
		t.Fatalf("WeCom defaults = %+v", cfg.Notify.WeCom)
	}

	// Ensure Get() returns a deep copy.
	cfg.Presets[0].Name = "mutated"
	if got := store.Get().Presets[0].Name; got == "mutated" {
		t.Fatal("Get() did not deep copy Presets")
	}

	// Reload from disk and verify persistence.
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reload NewStore failed: %v", err)
	}
	if reloaded.Get().Auth.SessionSecret != cfg.Auth.SessionSecret {
		t.Fatal("reloaded SessionSecret does not match original")
	}

	// Verify JSON serialization never emits null for preset availability_domains.
	sanitizedJSON, err := json.Marshal(reloaded.Sanitized())
	if err != nil {
		t.Fatalf("json.Marshal(Sanitized) failed: %v", err)
	}
	if strings.Contains(string(sanitizedJSON), `"availability_domains":null`) {
		t.Fatalf("expected non-null availability_domains array, got: %s", string(sanitizedJSON))
	}
	if !strings.Contains(string(sanitizedJSON), `"availability_domains":[]`) {
		t.Fatalf("expected empty availability_domains array, got: %s", string(sanitizedJSON))
	}
}

func TestSecretMaskingKeepAndClear(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	// Set OCI credentials with passphrase.
	err = store.UpdateOCI(OCIConfig{
		UserOCID:    "ocid1.user.oc1..aaa",
		Fingerprint: "aa:bb:cc",
		TenancyOCID: "ocid1.tenancy.oc1..bbb",
		Region:      "ap-tokyo-1",
		Passphrase:  "super-secret-passphrase",
	})
	if err != nil {
		t.Fatalf("UpdateOCI failed: %v", err)
	}

	// Empty KeyFilePath should preserve default key path.
	if got := store.Get().OCI.KeyFilePath; got != filepath.Join(dir, "keys", "oci_api_key.pem") {
		t.Fatalf("KeyFilePath was not preserved: %q", got)
	}

	// Set Notify secrets.
	webhook := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=abcdef12-3456-7890-abcd-ef1234567890"
	err = store.UpdateNotify(NotifyConfig{
		OnSuccess:    true,
		OnFatalError: true,
		Telegram: TelegramConfig{
			Enabled:  true,
			BotToken: "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11",
			ChatID:   "999888",
		},
		WeCom: WeComConfig{
			Enabled:    true,
			Mode:       "webhook",
			WebhookURL: webhook,
			CorpSecret: "corp-secret-value-9988",
		},
	})
	if err != nil {
		t.Fatalf("UpdateNotify failed: %v", err)
	}

	san := store.Sanitized()
	if san.OCI.HasPrivateKey {
		t.Fatal("HasPrivateKey should be false before key upload")
	}
	if !san.OCI.HasPassphrase || !strings.Contains(san.OCI.Passphrase, "****") || san.OCI.Passphrase == "super-secret-passphrase" {
		t.Fatalf("unexpected sanitized passphrase: %+v", san.OCI)
	}
	if !san.Notify.Telegram.HasBotToken || !strings.Contains(san.Notify.Telegram.BotToken, "****") {
		t.Fatalf("unexpected sanitized bot token: %+v", san.Notify.Telegram)
	}
	wantMaskedWebhook := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=****7890"
	if !san.Notify.WeCom.HasWebhookURL || san.Notify.WeCom.WebhookURL != wantMaskedWebhook {
		t.Fatalf("sanitized WebhookURL = %q, want %q", san.Notify.WeCom.WebhookURL, wantMaskedWebhook)
	}
	if !san.Notify.WeCom.HasCorpSecret || !strings.Contains(san.Notify.WeCom.CorpSecret, "****") {
		t.Fatalf("unexpected sanitized corp secret: %+v", san.Notify.WeCom)
	}

	// Keep via sentinel and via masked string.
	if err := store.UpdateOCI(OCIConfig{
		UserOCID:   "ocid1.user.oc1..aaa",
		Region:     "ap-osaka-1",
		Passphrase: SecretKeepSentinel,
	}); err != nil {
		t.Fatalf("UpdateOCI keep sentinel failed: %v", err)
	}
	if got := store.Get().OCI.Passphrase; got != "super-secret-passphrase" {
		t.Fatalf("Passphrase changed on keep sentinel: %q", got)
	}

	if err := store.UpdateOCI(OCIConfig{
		UserOCID:   "ocid1.user.oc1..aaa",
		Region:     "ap-osaka-1",
		Passphrase: san.OCI.Passphrase,
	}); err != nil {
		t.Fatalf("UpdateOCI masked value failed: %v", err)
	}
	if got := store.Get().OCI.Passphrase; got != "super-secret-passphrase" {
		t.Fatalf("Passphrase changed on masked value: %q", got)
	}

	// ResolveNotify must resolve sentinels without mutating stored config.
	resolved := store.ResolveNotify(NotifyConfig{
		Telegram: TelegramConfig{
			Enabled:  true,
			BotToken: SecretKeepSentinel,
			ChatID:   "111",
		},
		WeCom: WeComConfig{
			Enabled:    true,
			WebhookURL: san.Notify.WeCom.WebhookURL,
			CorpSecret: SecretClearSentinel,
		},
	})
	if resolved.Telegram.BotToken != "123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11" {
		t.Fatalf("ResolveNotify BotToken = %q", resolved.Telegram.BotToken)
	}
	if resolved.Telegram.APIBase != "https://api.telegram.org" {
		t.Fatalf("ResolveNotify default APIBase = %q", resolved.Telegram.APIBase)
	}
	if resolved.WeCom.WebhookURL != webhook {
		t.Fatalf("ResolveNotify WebhookURL = %q", resolved.WeCom.WebhookURL)
	}
	if resolved.WeCom.CorpSecret != "" {
		t.Fatalf("ResolveNotify CorpSecret should be cleared, got %q", resolved.WeCom.CorpSecret)
	}
	if resolved.WeCom.Mode != "webhook" || resolved.WeCom.ToUser != "@all" {
		t.Fatalf("ResolveNotify WeCom defaults = %+v", resolved.WeCom)
	}
	// Stored CorpSecret must remain intact after ResolveNotify.
	if store.Get().Notify.WeCom.CorpSecret != "corp-secret-value-9988" {
		t.Fatal("ResolveNotify unexpectedly mutated stored config")
	}

	// Explicit clear via SecretClearSentinel.
	if err := store.UpdateOCI(OCIConfig{Passphrase: SecretClearSentinel}); err != nil {
		t.Fatalf("UpdateOCI clear failed: %v", err)
	}
	if got := store.Get().OCI.Passphrase; got != "" {
		t.Fatalf("expected empty passphrase after clear, got %q", got)
	}
	if store.Sanitized().OCI.HasPassphrase {
		t.Fatal("HasPassphrase should be false after clear")
	}

	if err := store.UpdateNotify(NotifyConfig{
		Telegram: TelegramConfig{BotToken: SecretClearSentinel},
		WeCom:    WeComConfig{WebhookURL: SecretClearSentinel, CorpSecret: SecretClearSentinel},
	}); err != nil {
		t.Fatalf("UpdateNotify clear failed: %v", err)
	}
	sanAfterClear := store.Sanitized()
	if sanAfterClear.Notify.Telegram.HasBotToken || sanAfterClear.Notify.WeCom.HasWebhookURL || sanAfterClear.Notify.WeCom.HasCorpSecret {
		t.Fatalf("expected notify secrets to be cleared: %+v", sanAfterClear.Notify)
	}
}

func TestSavePrivateKey(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	// Invalid PEM should fail.
	if _, err := store.SavePrivateKey([]byte("not a pem key")); err == nil {
		t.Fatal("expected error for invalid PEM")
	}

	// Generate valid RSA PEM key.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})

	savedPath, err := store.SavePrivateKey(pemBytes)
	if err != nil {
		t.Fatalf("SavePrivateKey failed: %v", err)
	}
	if savedPath != store.KeyFilePath() {
		t.Fatalf("savedPath = %q, want %q", savedPath, store.KeyFilePath())
	}
	if !store.Sanitized().OCI.HasPrivateKey {
		t.Fatal("HasPrivateKey should be true after SavePrivateKey")
	}
}

func TestPresetCRUDAndValidation(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	validRetry := RetryConfig{
		MaxHours:              24,
		MinIntervalSec:        60,
		MaxIntervalSec:        120,
		Max429Streak:          2,
		Backoff429BaseSec:     120,
		MaxNetworkErrorStreak: 3,
	}

	// Validation error cases.
	badCases := []struct {
		name   string
		preset Preset
	}{
		{"empty name", Preset{DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: validRetry}},
		{"empty display name", Preset{Name: "p", Shape: "VM.Standard.A1.Flex", Retry: validRetry}},
		{"empty shape", Preset{Name: "p", DisplayName: "ARM", Retry: validRetry}},
		{"boot volume too small", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", BootVolumeSizeInGBs: 30, Retry: validRetry}},
		{"min interval < 60", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: RetryConfig{MaxHours: 1, MinIntervalSec: 30, MaxIntervalSec: 60, Max429Streak: 1, Backoff429BaseSec: 60, MaxNetworkErrorStreak: 1}}},
		{"max < min interval", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: RetryConfig{MaxHours: 1, MinIntervalSec: 120, MaxIntervalSec: 60, Max429Streak: 1, Backoff429BaseSec: 60, MaxNetworkErrorStreak: 1}}},
		{"negative max hours", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: RetryConfig{MaxHours: -1, MinIntervalSec: 60, MaxIntervalSec: 120, Max429Streak: 1, Backoff429BaseSec: 60, MaxNetworkErrorStreak: 1}}},
		{"max429 < 1", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: RetryConfig{MaxHours: 0, MinIntervalSec: 60, MaxIntervalSec: 120, Max429Streak: 0, Backoff429BaseSec: 60, MaxNetworkErrorStreak: 1}}},
		{"backoff < 60", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: RetryConfig{MaxHours: 0, MinIntervalSec: 60, MaxIntervalSec: 120, Max429Streak: 1, Backoff429BaseSec: 30, MaxNetworkErrorStreak: 1}}},
		{"network streak < 1", Preset{Name: "p", DisplayName: "ARM", Shape: "VM.Standard.A1.Flex", Retry: RetryConfig{MaxHours: 0, MinIntervalSec: 60, MaxIntervalSec: 120, Max429Streak: 1, Backoff429BaseSec: 60, MaxNetworkErrorStreak: 0}}},
	}
	for _, tc := range badCases {
		if err := ValidatePreset(tc.preset); err == nil {
			t.Fatalf("expected validation error for case %q", tc.name)
		}
	}

	// Create preset with auto-generated ID.
	created, err := store.CreatePreset(Preset{
		Name:                "自定义 ARM",
		DisplayName:         "ARM-Custom",
		Shape:               "VM.Standard.A1.Flex",
		OCPUs:               2,
		MemoryInGBs:         12,
		BootVolumeSizeInGBs: 0, // 0 is allowed
		AvailabilityDomains: []string{"AD-1"},
		Retry:               validRetry,
	})
	if err != nil {
		t.Fatalf("CreatePreset failed: %v", err)
	}
	if created.ID == "" {
		t.Fatal("expected auto-generated preset ID")
	}

	// Update preset keeps ID.
	updated, err := store.UpdatePreset(created.ID, Preset{
		ID:          "ignored-id",
		Name:        "自定义 ARM v2",
		DisplayName: "ARM-Custom-2",
		Shape:       "VM.Standard.A1.Flex",
		Retry:       validRetry,
	})
	if err != nil {
		t.Fatalf("UpdatePreset failed: %v", err)
	}
	if updated.ID != created.ID || updated.Name != "自定义 ARM v2" {
		t.Fatalf("unexpected updated preset: %+v", updated)
	}

	// Activate created preset.
	if err := store.ActivatePreset(created.ID); err != nil {
		t.Fatalf("ActivatePreset failed: %v", err)
	}
	active, ok := store.ActivePreset()
	if !ok || active.ID != created.ID {
		t.Fatalf("ActivePreset = %+v (ok=%v), want %q", active, ok, created.ID)
	}

	// Delete active preset switches active to first remaining preset.
	newActiveID, err := store.DeletePreset(created.ID)
	if err != nil {
		t.Fatalf("DeletePreset failed: %v", err)
	}
	if newActiveID != "arm-2c12g" {
		t.Fatalf("newActiveID = %q, want arm-2c12g", newActiveID)
	}

	// Delete until 1 preset remains, then deleting last must fail.
	if _, err := store.DeletePreset("arm-4c24g"); err != nil {
		t.Fatalf("DeletePreset arm-4c24g failed: %v", err)
	}
	if _, err := store.DeletePreset("arm-1c6g"); err != nil {
		t.Fatalf("DeletePreset arm-1c6g failed: %v", err)
	}
	if _, err := store.DeletePreset("arm-2c12g"); err == nil {
		t.Fatal("expected error when deleting the last remaining preset")
	}

	// Verify persistence across reload.
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if got := len(reloaded.Get().Presets); got != 1 {
		t.Fatalf("reloaded preset count = %d, want 1", got)
	}
}
