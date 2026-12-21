package config

import "time"

const (
	// SecretKeepSentinel is sent by the frontend when a masked secret was not modified.
	SecretKeepSentinel = "__KEEP__"
	// SecretClearSentinel is sent when the user explicitly clears a stored secret.
	SecretClearSentinel = "__CLEAR__"

	// PresetModeLaunch creates a new OCI compute instance.
	PresetModeLaunch = "launch"
	// PresetModeUpgrade resizes an existing OCI compute instance in place via UpdateInstance.
	PresetModeUpgrade = "upgrade"
)

// AppConfig represents the full persisted configuration stored on disk.
type AppConfig struct {
	Auth           AuthConfig      `json:"auth"`
	OCI            OCIConfig       `json:"oci"`
	ActivePresetID string          `json:"active_preset_id"`
	Presets        []Preset        `json:"presets"`
	Notify         NotifyConfig    `json:"notify"`
	RateLimit      RateLimitConfig `json:"rate_limit"`
	Server         ServerConfig    `json:"server"`
}

// RateLimitConfig controls global OCI API request pacing, hourly quota budget,
// response caching, and action cooldowns across all OCI endpoints.
type RateLimitConfig struct {
	MaxRequestsPerHour   int `json:"max_requests_per_hour"`
	MinRequestGapMs      int `json:"min_request_gap_ms"`
	DiscoverCacheSec     int `json:"discover_cache_sec"`
	ActionCooldownSec    int `json:"action_cooldown_sec"`
	ProbeCooldownSec     int `json:"probe_cooldown_sec"`
	Global429CooldownSec int `json:"global_429_cooldown_sec"`
}

// OCIRateStatus exposes live global OCI API request telemetry and active cooldowns.
type OCIRateStatus struct {
	RequestsLastMinute  int            `json:"requests_last_minute"`
	RequestsLastHour    int            `json:"requests_last_hour"`
	RequestsToday       int            `json:"requests_today"`
	MaxRequestsPerHour  int            `json:"max_requests_per_hour"`
	MinRequestGapMs     int            `json:"min_request_gap_ms"`
	BudgetRemainingHour int            `json:"budget_remaining_hour"`
	ByCategory          map[string]int `json:"by_category"`
	LastRequestAt       *time.Time     `json:"last_request_at,omitempty"`
	Global429Until      *time.Time     `json:"global_429_until,omitempty"`
	DiscoverCachedUntil *time.Time     `json:"discover_cached_until,omitempty"`
	Cooldowns           map[string]int `json:"cooldowns"`
}

// AuthConfig stores authentication secrets on disk and is never serialized to API clients.
type AuthConfig struct {
	PasswordHash  string `json:"password_hash,omitempty"`
	SessionSecret string `json:"session_secret,omitempty"`
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	ListenAddr string `json:"listen_addr"`
}

// OCIConfig holds Oracle Cloud Infrastructure API credentials.
type OCIConfig struct {
	UserOCID      string `json:"user_ocid"`
	Fingerprint   string `json:"fingerprint"`
	TenancyOCID   string `json:"tenancy_ocid"`
	Region        string `json:"region"`
	CompartmentID string `json:"compartment_id"`
	KeyFilePath   string `json:"key_file_path"`
	Passphrase    string `json:"passphrase,omitempty"`
}

// EffectiveCompartment returns CompartmentID if set, otherwise TenancyOCID.
func (c OCIConfig) EffectiveCompartment() string {
	if c.CompartmentID != "" {
		return c.CompartmentID
	}
	return c.TenancyOCID
}

// Preset is a named, reusable instance sniping or in-place upgrade profile.
type Preset struct {
	ID                             string      `json:"id"`
	Name                           string      `json:"name"`
	Description                    string      `json:"description"`
	Mode                           string      `json:"mode,omitempty"`               // "launch" (default) | "upgrade"
	TargetInstanceID               string      `json:"target_instance_id,omitempty"` // Used when Mode == "upgrade"
	DisplayName                    string      `json:"display_name"`
	Region                         string      `json:"region"`
	AvailabilityDomains            []string    `json:"availability_domains"`
	FaultDomain                    string      `json:"fault_domain"`
	Shape                          string      `json:"shape"`
	OCPUs                          float32     `json:"ocpus"`
	MemoryInGBs                    float32     `json:"memory_in_gbs"`
	BootVolumeSizeInGBs            int64       `json:"boot_volume_size_in_gbs"`
	BootVolumeVpusPerGB            int64       `json:"boot_volume_vpus_per_gb"`
	SubnetID                       string      `json:"subnet_id"`
	ImageID                        string      `json:"image_id"`
	AssignPublicIP                 bool        `json:"assign_public_ip"`
	AssignIPv6IP                   bool        `json:"assign_ipv6_ip"`
	AssignPrivateDNSRecord         bool        `json:"assign_private_dns_record"`
	PrivateIP                      string      `json:"private_ip"`
	HostnameLabel                  string      `json:"hostname_label"`
	NsgIDs                         []string    `json:"nsg_ids"`
	IsPvEncryptionInTransitEnabled bool        `json:"is_pv_encryption_in_transit_enabled"`
	DisableLegacyIMDS              bool        `json:"disable_legacy_imds"`
	SSHPublicKey                   string      `json:"ssh_public_key"`
	CloudInitScript                string      `json:"cloud_init_script"`
	Retry                          RetryConfig `json:"retry"`
}

// EffectiveMode returns PresetModeUpgrade for upgrade presets, otherwise PresetModeLaunch.
func (p Preset) EffectiveMode() string {
	if p.Mode == PresetModeUpgrade {
		return PresetModeUpgrade
	}
	return PresetModeLaunch
}

// IsUpgradeMode reports whether this preset resizes an existing instance in place.
func (p Preset) IsUpgradeMode() bool {
	return p.EffectiveMode() == PresetModeUpgrade
}

// EffectiveRegion returns Preset.Region if set, otherwise falls back to OCIConfig.Region.
func (p Preset) EffectiveRegion(fallback string) string {
	if p.Region != "" {
		return p.Region
	}
	return fallback
}

// RetryConfig governs conservative retry and rate-limit backoff behavior.
type RetryConfig struct {
	MaxHours              float64 `json:"max_hours"`
	MinIntervalSec        int     `json:"min_interval_sec"`
	MaxIntervalSec        int     `json:"max_interval_sec"`
	Max429Streak          int     `json:"max_429_streak"`
	Backoff429BaseSec     int     `json:"backoff_429_base_sec"`
	MaxNetworkErrorStreak int     `json:"max_network_error_streak"`
}

// NotifyConfig configures notification events and channel credentials.
type NotifyConfig struct {
	OnSuccess      bool           `json:"on_success"`
	OnFatalError   bool           `json:"on_fatal_error"`
	OnTimeout      bool           `json:"on_timeout"`
	HeartbeatHours int            `json:"heartbeat_hours"`
	Telegram       TelegramConfig `json:"telegram"`
	WeCom          WeComConfig    `json:"wecom"`
}

// TelegramConfig configures Telegram Bot API delivery.
type TelegramConfig struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token"`
	ChatID   string `json:"chat_id"`
	APIBase  string `json:"api_base"`
	ProxyURL string `json:"proxy_url"`
}

// WeComConfig configures Enterprise WeChat (WeCom) delivery via webhook or self-built app.
type WeComConfig struct {
	Enabled    bool   `json:"enabled"`
	Mode       string `json:"mode"` // "webhook" | "app"
	WebhookURL string `json:"webhook_url"`
	CorpID     string `json:"corp_id"`
	AgentID    int    `json:"agent_id"`
	CorpSecret string `json:"corp_secret"`
	ToUser     string `json:"to_user"`
}

// SanitizedConfig is the API-safe representation returned to the frontend.
type SanitizedConfig struct {
	OCI            SanitizedOCIConfig    `json:"oci"`
	ActivePresetID string                `json:"active_preset_id"`
	Presets        []Preset              `json:"presets"`
	Notify         SanitizedNotifyConfig `json:"notify"`
	RateLimit      RateLimitConfig       `json:"rate_limit"`
}

// SanitizedOCIConfig masks sensitive OCI fields while indicating whether they are configured.
type SanitizedOCIConfig struct {
	UserOCID      string `json:"user_ocid"`
	Fingerprint   string `json:"fingerprint"`
	TenancyOCID   string `json:"tenancy_ocid"`
	Region        string `json:"region"`
	CompartmentID string `json:"compartment_id"`
	KeyFilePath   string `json:"key_file_path"`
	HasPrivateKey bool   `json:"has_private_key"`
	Passphrase    string `json:"passphrase"`
	HasPassphrase bool   `json:"has_passphrase"`
}

// SanitizedNotifyConfig masks channel secrets while indicating configured state.
type SanitizedNotifyConfig struct {
	OnSuccess      bool                    `json:"on_success"`
	OnFatalError   bool                    `json:"on_fatal_error"`
	OnTimeout      bool                    `json:"on_timeout"`
	HeartbeatHours int                     `json:"heartbeat_hours"`
	Telegram       SanitizedTelegramConfig `json:"telegram"`
	WeCom          SanitizedWeComConfig    `json:"wecom"`
}

// SanitizedTelegramConfig masks BotToken.
type SanitizedTelegramConfig struct {
	Enabled     bool   `json:"enabled"`
	BotToken    string `json:"bot_token"`
	HasBotToken bool   `json:"has_bot_token"`
	ChatID      string `json:"chat_id"`
	APIBase     string `json:"api_base"`
	ProxyURL    string `json:"proxy_url"`
}

// SanitizedWeComConfig masks WebhookURL and CorpSecret.
type SanitizedWeComConfig struct {
	Enabled       bool   `json:"enabled"`
	Mode          string `json:"mode"`
	WebhookURL    string `json:"webhook_url"`
	HasWebhookURL bool   `json:"has_webhook_url"`
	CorpID        string `json:"corp_id"`
	AgentID       int    `json:"agent_id"`
	CorpSecret    string `json:"corp_secret"`
	HasCorpSecret bool   `json:"has_corp_secret"`
	ToUser        string `json:"to_user"`
}

// SniperState represents the finite state of the sniping engine.
type SniperState string

const (
	StateIdle           SniperState = "idle"
	StateRunning        SniperState = "running"
	StateCooling429     SniperState = "cooling_429"
	StateSucceeded      SniperState = "succeeded"
	StateStoppedError   SniperState = "stopped_error"
	StateStoppedTimeout SniperState = "stopped_timeout"
)

// SniperResult captures the provisioned (or discovered existing) instance details.
type SniperResult struct {
	InstanceID         string  `json:"instance_id"`
	DisplayName        string  `json:"display_name"`
	LifecycleState     string  `json:"lifecycle_state"`
	Region             string  `json:"region"`
	AvailabilityDomain string  `json:"availability_domain"`
	Shape              string  `json:"shape"`
	OCPUs              float32 `json:"ocpus"`
	MemoryInGBs        float32 `json:"memory_in_gbs"`
	PublicIP           string  `json:"public_ip"`
	PrivateIP          string  `json:"private_ip"`
	IPv6Address        string  `json:"ipv6_address,omitempty"`
}

// SniperStatus is the live telemetry snapshot shared over REST and SSE.
type SniperStatus struct {
	State            SniperState   `json:"state"`
	ActivePresetID   string        `json:"active_preset_id"`
	ActivePresetName string        `json:"active_preset_name"`
	StartedAt        *time.Time    `json:"started_at,omitempty"`
	DeadlineAt       *time.Time    `json:"deadline_at,omitempty"`
	NextAttemptAt    *time.Time    `json:"next_attempt_at,omitempty"`
	Attempts         int           `json:"attempts"`
	CapacityErrors   int           `json:"capacity_errors"`
	RateLimitHits    int           `json:"rate_limit_hits"`
	NetworkErrors    int           `json:"network_errors"`
	LastError        string        `json:"last_error,omitempty"`
	LastAttemptAt    *time.Time    `json:"last_attempt_at,omitempty"`
	Result           *SniperResult `json:"result,omitempty"`
}

// LogEntry represents a single structured log line pushed via SSE and stored in ring buffer.
type LogEntry struct {
	ID        int64     `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	Level     string    `json:"level"` // INFO | WARN | ERROR | SUCCESS
	Message   string    `json:"message"`
}
