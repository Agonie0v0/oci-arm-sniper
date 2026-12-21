package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	defaultListenAddr = ":8080"
	defaultRegion     = "ap-tokyo-1"
	defaultAPIBase    = "https://api.telegram.org"
	defaultWeComMode  = "webhook"
	defaultWeComUser  = "@all"
)

// Store provides thread-safe, atomically persisted access to AppConfig.
type Store struct {
	mu         sync.RWMutex
	dataDir    string
	configPath string
	cfg        AppConfig
}

// NewStore initializes a Store rooted at dataDir, creating required subdirectories
// and writing a default config.json if none exists yet.
func NewStore(dataDir string) (*Store, error) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return nil, errors.New("dataDir must not be empty")
	}

	dirs := []struct {
		path string
		perm os.FileMode
	}{
		{dataDir, 0o750},
		{filepath.Join(dataDir, "keys"), 0o700},
		{filepath.Join(dataDir, "logs"), 0o750},
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d.path, d.perm); err != nil {
			return nil, fmt.Errorf("create directory %s: %w", d.path, err)
		}
	}

	s := &Store{
		dataDir:    dataDir,
		configPath: filepath.Join(dataDir, "config.json"),
	}

	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read config %s: %w", s.configPath, err)
		}
		cfg, err := defaultConfig(dataDir)
		if err != nil {
			return nil, err
		}
		s.cfg = cfg
		if err := s.saveLocked(); err != nil {
			return nil, fmt.Errorf("write initial config: %w", err)
		}
		return s, nil
	}

	var loaded AppConfig
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", s.configPath, err)
	}

	dirty, err := normalizeLoadedConfig(&loaded, dataDir)
	if err != nil {
		return nil, err
	}
	s.cfg = loaded
	if dirty {
		if err := s.saveLocked(); err != nil {
			return nil, fmt.Errorf("persist normalized config: %w", err)
		}
	}
	return s, nil
}

func defaultConfig(dataDir string) (AppConfig, error) {
	secret, err := generateRandomHex(32)
	if err != nil {
		return AppConfig{}, fmt.Errorf("generate session secret: %w", err)
	}

	return AppConfig{
		Server: ServerConfig{
			ListenAddr: defaultListenAddr,
		},
		Auth: AuthConfig{
			SessionSecret: secret,
		},
		OCI: OCIConfig{
			Region:      defaultRegion,
			KeyFilePath: filepath.Join(dataDir, "keys", "oci_api_key.pem"),
		},
		ActivePresetID: "arm-2c12g",
		Presets:        starterPresets(),
		Notify: NotifyConfig{
			OnSuccess:      true,
			OnFatalError:   true,
			OnTimeout:      true,
			HeartbeatHours: 0,
			Telegram: TelegramConfig{
				APIBase: defaultAPIBase,
			},
			WeCom: WeComConfig{
				Mode:   defaultWeComMode,
				ToUser: defaultWeComUser,
			},
		},
		RateLimit: DefaultRateLimitConfig(),
	}, nil
}

// DefaultRateLimitConfig returns conservative global OCI API rate protection defaults.
func DefaultRateLimitConfig() RateLimitConfig {
	return RateLimitConfig{
		MaxRequestsPerHour:   60,
		MinRequestGapMs:      1500,
		DiscoverCacheSec:     600,
		ActionCooldownSec:    30,
		ProbeCooldownSec:     60,
		Global429CooldownSec: 900,
	}
}

func starterPresets() []Preset {
	defaultRetry := RetryConfig{
		MaxHours:              48,
		MinIntervalSec:        180,
		MaxIntervalSec:        360,
		Max429Streak:          3,
		Backoff429BaseSec:     900,
		MaxNetworkErrorStreak: 5,
	}

	return []Preset{
		{
			ID:                     "arm-2c12g",
			Name:                   "东京 ARM 2C 12G (推荐)",
			Description:            "Always Free 经典均衡配置，适合东京区抢机",
			DisplayName:            "ARM",
			Region:                 defaultRegion,
			AvailabilityDomains:    []string{},
			Shape:                  "VM.Standard.A1.Flex",
			OCPUs:                  2,
			MemoryInGBs:            12,
			BootVolumeSizeInGBs:    50,
			BootVolumeVpusPerGB:    10,
			AssignPublicIP:         true,
			AssignIPv6IP:           false,
			AssignPrivateDNSRecord: true,
			NsgIDs:                 []string{},
			Retry:                  defaultRetry,
		},
		{
			ID:                     "arm-4c24g",
			Name:                   "ARM 4C 24G (满血)",
			Description:            "Always Free 最大免费 ARM 规格",
			DisplayName:            "ARM",
			Region:                 defaultRegion,
			AvailabilityDomains:    []string{},
			Shape:                  "VM.Standard.A1.Flex",
			OCPUs:                  4,
			MemoryInGBs:            24,
			BootVolumeSizeInGBs:    50,
			BootVolumeVpusPerGB:    10,
			AssignPublicIP:         true,
			AssignIPv6IP:           false,
			AssignPrivateDNSRecord: true,
			NsgIDs:                 []string{},
			Retry:                  defaultRetry,
		},
		{
			ID:                     "arm-1c6g",
			Name:                   "ARM 1C 6G (轻量)",
			Description:            "更小规格，空闲碎片命中率略高",
			DisplayName:            "ARM",
			Region:                 defaultRegion,
			AvailabilityDomains:    []string{},
			Shape:                  "VM.Standard.A1.Flex",
			OCPUs:                  1,
			MemoryInGBs:            6,
			BootVolumeSizeInGBs:    50,
			BootVolumeVpusPerGB:    10,
			AssignPublicIP:         true,
			AssignIPv6IP:           false,
			AssignPrivateDNSRecord: true,
			NsgIDs:                 []string{},
			Retry:                  defaultRetry,
		},
	}
}

func normalizeLoadedConfig(cfg *AppConfig, dataDir string) (bool, error) {
	dirty := false
	if cfg.Server.ListenAddr == "" {
		cfg.Server.ListenAddr = defaultListenAddr
		dirty = true
	}
	if cfg.Auth.SessionSecret == "" {
		secret, err := generateRandomHex(32)
		if err != nil {
			return false, fmt.Errorf("generate session secret: %w", err)
		}
		cfg.Auth.SessionSecret = secret
		dirty = true
	}
	if cfg.OCI.Region == "" {
		cfg.OCI.Region = defaultRegion
		dirty = true
	}
	if cfg.OCI.KeyFilePath == "" {
		cfg.OCI.KeyFilePath = filepath.Join(dataDir, "keys", "oci_api_key.pem")
		dirty = true
	}
	if len(cfg.Presets) == 0 {
		cfg.Presets = starterPresets()
		cfg.ActivePresetID = cfg.Presets[0].ID
		dirty = true
	} else {
		found := false
		for i := range cfg.Presets {
			if cfg.Presets[i].AvailabilityDomains == nil {
				cfg.Presets[i].AvailabilityDomains = []string{}
				dirty = true
			}
			if cfg.Presets[i].NsgIDs == nil {
				cfg.Presets[i].NsgIDs = []string{}
				dirty = true
			}
			if cfg.Presets[i].BootVolumeVpusPerGB == 0 {
				cfg.Presets[i].BootVolumeVpusPerGB = 10
				dirty = true
			}
			if cfg.Presets[i].Retry.MinIntervalSec > 0 && cfg.Presets[i].Retry.MinIntervalSec < 60 {
				cfg.Presets[i].Retry.MinIntervalSec = 60
				if cfg.Presets[i].Retry.MaxIntervalSec < 60 {
					cfg.Presets[i].Retry.MaxIntervalSec = 120
				}
				dirty = true
			}
			if cfg.Presets[i].ID == cfg.ActivePresetID {
				found = true
			}
		}
		if !found {
			cfg.ActivePresetID = cfg.Presets[0].ID
			dirty = true
		}
	}
	if cfg.Notify.Telegram.APIBase == "" {
		cfg.Notify.Telegram.APIBase = defaultAPIBase
		dirty = true
	}
	if cfg.Notify.WeCom.Mode == "" {
		cfg.Notify.WeCom.Mode = defaultWeComMode
		dirty = true
	}
	if cfg.Notify.WeCom.ToUser == "" {
		cfg.Notify.WeCom.ToUser = defaultWeComUser
		dirty = true
	}
	defRL := DefaultRateLimitConfig()
	if cfg.RateLimit.MinRequestGapMs <= 0 {
		cfg.RateLimit.MinRequestGapMs = defRL.MinRequestGapMs
		dirty = true
	}
	if cfg.RateLimit.DiscoverCacheSec <= 0 {
		cfg.RateLimit.DiscoverCacheSec = defRL.DiscoverCacheSec
		dirty = true
	}
	if cfg.RateLimit.ActionCooldownSec <= 0 {
		cfg.RateLimit.ActionCooldownSec = defRL.ActionCooldownSec
		dirty = true
	}
	if cfg.RateLimit.ProbeCooldownSec <= 0 {
		cfg.RateLimit.ProbeCooldownSec = defRL.ProbeCooldownSec
		dirty = true
	}
	if cfg.RateLimit.Global429CooldownSec <= 0 {
		cfg.RateLimit.Global429CooldownSec = defRL.Global429CooldownSec
		dirty = true
	}
	if cfg.RateLimit.MaxRequestsPerHour == 0 && dirty {
		cfg.RateLimit.MaxRequestsPerHour = defRL.MaxRequestsPerHour
	}
	return dirty, nil
}

// DataDir returns the store's root data directory.
func (s *Store) DataDir() string {
	return s.dataDir
}

// KeyFilePath returns the configured OCI private key path (or default path).
func (s *Store) KeyFilePath() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cfg.OCI.KeyFilePath != "" {
		return s.cfg.OCI.KeyFilePath
	}
	return filepath.Join(s.dataDir, "keys", "oci_api_key.pem")
}

// LogFilePath returns the path to the persistent sniper log file.
func (s *Store) LogFilePath() string {
	return filepath.Join(s.dataDir, "logs", "sniper.log")
}

// IsInitialized reports whether an authentication password hash has been set.
func (s *Store) IsInitialized() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg.Auth.PasswordHash != ""
}

// Get returns a deep copy of the full AppConfig.
func (s *Store) Get() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneAppConfig(s.cfg)
}

// Sanitized returns an API-safe view of configuration with secrets masked.
func (s *Store) Sanitized() SanitizedConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()

	hasKey := false
	if s.cfg.OCI.KeyFilePath != "" {
		if info, err := os.Stat(s.cfg.OCI.KeyFilePath); err == nil && !info.IsDir() && info.Size() > 0 {
			hasKey = true
		}
	}

	return SanitizedConfig{
		OCI: SanitizedOCIConfig{
			UserOCID:      s.cfg.OCI.UserOCID,
			Fingerprint:   s.cfg.OCI.Fingerprint,
			TenancyOCID:   s.cfg.OCI.TenancyOCID,
			Region:        s.cfg.OCI.Region,
			CompartmentID: s.cfg.OCI.CompartmentID,
			KeyFilePath:   s.cfg.OCI.KeyFilePath,
			HasPrivateKey: hasKey,
			Passphrase:    maskSecret(s.cfg.OCI.Passphrase),
			HasPassphrase: s.cfg.OCI.Passphrase != "",
		},
		ActivePresetID: s.cfg.ActivePresetID,
		Presets:        clonePresets(s.cfg.Presets),
		Notify: SanitizedNotifyConfig{
			OnSuccess:      s.cfg.Notify.OnSuccess,
			OnFatalError:   s.cfg.Notify.OnFatalError,
			OnTimeout:      s.cfg.Notify.OnTimeout,
			HeartbeatHours: s.cfg.Notify.HeartbeatHours,
			Telegram: SanitizedTelegramConfig{
				Enabled:     s.cfg.Notify.Telegram.Enabled,
				BotToken:    maskSecret(s.cfg.Notify.Telegram.BotToken),
				HasBotToken: s.cfg.Notify.Telegram.BotToken != "",
				ChatID:      s.cfg.Notify.Telegram.ChatID,
				APIBase:     s.cfg.Notify.Telegram.APIBase,
				ProxyURL:    s.cfg.Notify.Telegram.ProxyURL,
			},
			WeCom: SanitizedWeComConfig{
				Enabled:       s.cfg.Notify.WeCom.Enabled,
				Mode:          s.cfg.Notify.WeCom.Mode,
				WebhookURL:    maskWebhookURL(s.cfg.Notify.WeCom.WebhookURL),
				HasWebhookURL: s.cfg.Notify.WeCom.WebhookURL != "",
				CorpID:        s.cfg.Notify.WeCom.CorpID,
				AgentID:       s.cfg.Notify.WeCom.AgentID,
				CorpSecret:    maskSecret(s.cfg.Notify.WeCom.CorpSecret),
				HasCorpSecret: s.cfg.Notify.WeCom.CorpSecret != "",
				ToUser:        s.cfg.Notify.WeCom.ToUser,
			},
		},
		RateLimit: s.cfg.RateLimit,
	}
}

// ActivePreset returns a deep copy of the currently active preset.
func (s *Store) ActivePreset() (Preset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.cfg.Presets {
		if p.ID == s.cfg.ActivePresetID {
			return clonePreset(p), true
		}
	}
	return Preset{}, false
}

// GetPreset returns a deep copy of the preset matching id.
func (s *Store) GetPreset(id string) (Preset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.cfg.Presets {
		if p.ID == id {
			return clonePreset(p), true
		}
	}
	return Preset{}, false
}

// UpdateAuth mutates AuthConfig via fn and atomically persists the result.
func (s *Store) UpdateAuth(fn func(*AuthConfig) error) error {
	if fn == nil {
		return errors.New("update function is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.cfg.Auth
	next := prev
	if err := fn(&next); err != nil {
		return err
	}
	s.cfg.Auth = next
	if err := s.saveLocked(); err != nil {
		s.cfg.Auth = prev
		return err
	}
	return nil
}

// UpdateOCI updates OCI settings, preserving masked/sentinel passphrase and empty key path.
func (s *Store) UpdateOCI(in OCIConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.cfg.OCI
	next := OCIConfig{
		UserOCID:      strings.TrimSpace(in.UserOCID),
		Fingerprint:   strings.TrimSpace(in.Fingerprint),
		TenancyOCID:   strings.TrimSpace(in.TenancyOCID),
		Region:        strings.TrimSpace(in.Region),
		CompartmentID: strings.TrimSpace(in.CompartmentID),
		KeyFilePath:   strings.TrimSpace(in.KeyFilePath),
		Passphrase:    resolveSecret(in.Passphrase, prev.Passphrase),
	}
	if next.KeyFilePath == "" {
		next.KeyFilePath = prev.KeyFilePath
		if next.KeyFilePath == "" {
			next.KeyFilePath = filepath.Join(s.dataDir, "keys", "oci_api_key.pem")
		}
	}

	s.cfg.OCI = next
	if err := s.saveLocked(); err != nil {
		s.cfg.OCI = prev
		return err
	}
	return nil
}

// SavePrivateKey validates PEM bytes, writes them atomically with 0600 permissions,
// and updates OCI.KeyFilePath in config.json.
func (s *Store) SavePrivateKey(pemBytes []byte) (string, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil || len(block.Bytes) == 0 {
		return "", errors.New("无效的 PEM 私钥内容")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	keyPath := s.cfg.OCI.KeyFilePath
	if keyPath == "" {
		keyPath = filepath.Join(s.dataDir, "keys", "oci_api_key.pem")
	}
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return "", fmt.Errorf("create key directory: %w", err)
	}
	if err := atomicWriteFile(keyPath, pemBytes, 0o600); err != nil {
		return "", fmt.Errorf("write private key: %w", err)
	}

	prevPath := s.cfg.OCI.KeyFilePath
	s.cfg.OCI.KeyFilePath = keyPath
	if err := s.saveLocked(); err != nil {
		s.cfg.OCI.KeyFilePath = prevPath
		return "", err
	}
	return keyPath, nil
}

// ValidatePreset validates a Preset's required fields and retry constraints.
func ValidatePreset(p Preset) error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("预设名称不能为空")
	}
	mode := strings.ToLower(strings.TrimSpace(p.Mode))
	if mode != "" && mode != PresetModeLaunch && mode != PresetModeUpgrade {
		return fmt.Errorf("不支持的方案模式: %q", p.Mode)
	}
	isUpgrade := mode == PresetModeUpgrade
	if !isUpgrade && strings.TrimSpace(p.DisplayName) == "" {
		return errors.New("实例显示名称不能为空")
	}
	if strings.TrimSpace(p.Shape) == "" {
		return errors.New("实例规格 (Shape) 不能为空")
	}
	if isUpgrade {
		if p.OCPUs <= 0 || p.MemoryInGBs <= 0 {
			return errors.New("原地升配目标 OCPU 与内存必须大于 0")
		}
	} else {
		if p.BootVolumeSizeInGBs != 0 && p.BootVolumeSizeInGBs < 50 {
			return errors.New("引导卷大小不能小于 50 GB")
		}
		if p.BootVolumeVpusPerGB != 0 && (p.BootVolumeVpusPerGB < 10 || p.BootVolumeVpusPerGB > 120) {
			return errors.New("引导卷性能 VPU/GB 需在 10~120 之间")
		}
		if ip := strings.TrimSpace(p.PrivateIP); ip != "" {
			parsed := net.ParseIP(ip)
			if parsed == nil || parsed.To4() == nil {
				return errors.New("自定义内网 IPv4 格式无效")
			}
		}
		if strings.TrimSpace(p.CloudInitScript) != "" {
			if base64.StdEncoding.EncodedLen(len(p.CloudInitScript)) > 30000 {
				return errors.New("Cloud-Init 初始化脚本过长（Base64 编码后不能超过 30000 字节）")
			}
		}
	}
	if p.Retry.MinIntervalSec < 60 {
		return errors.New("为防止触发甲骨文云限流，最小重试间隔不能小于 60 秒")
	}
	if p.Retry.MaxIntervalSec < p.Retry.MinIntervalSec {
		return errors.New("最大重试间隔不能小于最小重试间隔")
	}
	if p.Retry.MaxHours < 0 {
		return errors.New("最大运行时长不能为负数")
	}
	if p.Retry.Max429Streak < 1 {
		return errors.New("连续 429 触发退避阈值不能小于 1")
	}
	if p.Retry.Backoff429BaseSec < 60 {
		return errors.New("429 退避基础时间不能小于 60 秒")
	}
	if p.Retry.MaxNetworkErrorStreak < 1 {
		return errors.New("连续网络错误上限不能小于 1")
	}
	return nil
}

// CreatePreset validates and appends a new preset, generating a unique ID if empty.
func (s *Store) CreatePreset(p Preset) (Preset, error) {
	p = clonePreset(p)
	p.ID = strings.TrimSpace(p.ID)
	if err := ValidatePreset(p); err != nil {
		return Preset{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if p.ID == "" {
		id, err := s.generateUniquePresetIDLocked()
		if err != nil {
			return Preset{}, err
		}
		p.ID = id
	} else {
		for _, existing := range s.cfg.Presets {
			if existing.ID == p.ID {
				return Preset{}, fmt.Errorf("预设 ID %q 已存在", p.ID)
			}
		}
	}

	prev := s.cfg.Presets
	s.cfg.Presets = append(clonePresets(prev), clonePreset(p))
	if err := s.saveLocked(); err != nil {
		s.cfg.Presets = prev
		return Preset{}, err
	}
	return clonePreset(p), nil
}

// UpdatePreset validates and replaces the preset matching id.
func (s *Store) UpdatePreset(id string, p Preset) (Preset, error) {
	p = clonePreset(p)
	p.ID = id
	if err := ValidatePreset(p); err != nil {
		return Preset{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, existing := range s.cfg.Presets {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return Preset{}, fmt.Errorf("未找到预设 %q", id)
	}

	prev := s.cfg.Presets[idx]
	s.cfg.Presets[idx] = clonePreset(p)
	if err := s.saveLocked(); err != nil {
		s.cfg.Presets[idx] = prev
		return Preset{}, err
	}
	return clonePreset(p), nil
}

// DeletePreset removes the preset matching id, refusing to delete the last preset.
// If the active preset is deleted, ActivePresetID switches to the first remaining preset.
func (s *Store) DeletePreset(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.cfg.Presets) <= 1 {
		return "", errors.New("至少保留一个预设，无法删除")
	}

	idx := -1
	for i, existing := range s.cfg.Presets {
		if existing.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", fmt.Errorf("未找到预设 %q", id)
	}

	prevPresets := s.cfg.Presets
	prevActive := s.cfg.ActivePresetID

	nextPresets := make([]Preset, 0, len(prevPresets)-1)
	nextPresets = append(nextPresets, prevPresets[:idx]...)
	nextPresets = append(nextPresets, prevPresets[idx+1:]...)

	s.cfg.Presets = nextPresets
	if s.cfg.ActivePresetID == id {
		s.cfg.ActivePresetID = nextPresets[0].ID
	}

	if err := s.saveLocked(); err != nil {
		s.cfg.Presets = prevPresets
		s.cfg.ActivePresetID = prevActive
		return "", err
	}
	return s.cfg.ActivePresetID, nil
}

// ActivatePreset switches ActivePresetID to id if it exists.
func (s *Store) ActivatePreset(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	found := false
	for _, existing := range s.cfg.Presets {
		if existing.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("未找到预设 %q", id)
	}

	prev := s.cfg.ActivePresetID
	s.cfg.ActivePresetID = id
	if err := s.saveLocked(); err != nil {
		s.cfg.ActivePresetID = prev
		return err
	}
	return nil
}

// ResolveNotify resolves secret sentinels/masks and normalizes default notification fields
// against stored secrets without mutating the store.
func (s *Store) ResolveNotify(in NotifyConfig) NotifyConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.resolveNotifyLocked(in)
}

// UpdateRateLimit validates and persists global OCI API rate-limiting configuration.
func (s *Store) UpdateRateLimit(in RateLimitConfig) error {
	if in.MaxRequestsPerHour < 0 || in.MaxRequestsPerHour > 1000 {
		return errors.New("每小时最大 OCI 请求数需在 0~1000 之间（0 表示不限小时总量）")
	}
	if in.MinRequestGapMs < 500 || in.MinRequestGapMs > 30000 {
		return errors.New("全局最小请求间隔需在 500~30000 毫秒之间")
	}
	if in.DiscoverCacheSec < 30 || in.DiscoverCacheSec > 86400 {
		return errors.New("云端资源缓存时长需在 30~86400 秒之间")
	}
	if in.ActionCooldownSec < 5 || in.ActionCooldownSec > 600 {
		return errors.New("测试连接/预检冷却时间需在 5~600 秒之间")
	}
	if in.ProbeCooldownSec < 10 || in.ProbeCooldownSec > 3600 {
		return errors.New("单次手动探测冷却时间需在 10~3600 秒之间")
	}
	if in.Global429CooldownSec < 60 || in.Global429CooldownSec > 14400 {
		return errors.New("全局 429 熔断冷却时间需在 60~14400 秒之间")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prev := s.cfg.RateLimit
	s.cfg.RateLimit = in
	if err := s.saveLocked(); err != nil {
		s.cfg.RateLimit = prev
		return err
	}
	return nil
}

// UpdateNotify resolves secrets, validates/normalizes defaults, and persists NotifyConfig.
func (s *Store) UpdateNotify(in NotifyConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	resolved := s.resolveNotifyLocked(in)
	if resolved.WeCom.Mode != "webhook" && resolved.WeCom.Mode != "app" {
		return fmt.Errorf("不支持的企业微信通知模式: %q", resolved.WeCom.Mode)
	}

	prev := s.cfg.Notify
	s.cfg.Notify = resolved
	if err := s.saveLocked(); err != nil {
		s.cfg.Notify = prev
		return err
	}
	return nil
}

func (s *Store) resolveNotifyLocked(in NotifyConfig) NotifyConfig {
	out := in
	if out.HeartbeatHours < 0 {
		out.HeartbeatHours = 0
	}

	out.Telegram.BotToken = resolveSecret(in.Telegram.BotToken, s.cfg.Notify.Telegram.BotToken)
	out.Telegram.ChatID = strings.TrimSpace(in.Telegram.ChatID)
	out.Telegram.APIBase = strings.TrimRight(strings.TrimSpace(in.Telegram.APIBase), "/")
	if out.Telegram.APIBase == "" {
		out.Telegram.APIBase = defaultAPIBase
	}
	out.Telegram.ProxyURL = strings.TrimSpace(in.Telegram.ProxyURL)

	out.WeCom.Mode = strings.ToLower(strings.TrimSpace(in.WeCom.Mode))
	if out.WeCom.Mode == "" {
		out.WeCom.Mode = defaultWeComMode
	}
	out.WeCom.WebhookURL = resolveSecret(in.WeCom.WebhookURL, s.cfg.Notify.WeCom.WebhookURL)
	out.WeCom.CorpID = strings.TrimSpace(in.WeCom.CorpID)
	out.WeCom.CorpSecret = resolveSecret(in.WeCom.CorpSecret, s.cfg.Notify.WeCom.CorpSecret)
	out.WeCom.ToUser = strings.TrimSpace(in.WeCom.ToUser)
	if out.WeCom.ToUser == "" {
		out.WeCom.ToUser = defaultWeComUser
	}

	return out
}

func (s *Store) generateUniquePresetIDLocked() (string, error) {
	for i := 0; i < 16; i++ {
		suffix, err := generateRandomHex(4)
		if err != nil {
			return "", fmt.Errorf("generate preset id: %w", err)
		}
		candidate := "preset-" + suffix
		collision := false
		for _, p := range s.cfg.Presets {
			if p.ID == candidate {
				collision = true
				break
			}
		}
		if !collision {
			return candidate, nil
		}
	}
	return "", errors.New("failed to generate unique preset id")
}

func (s *Store) saveLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	return atomicWriteFile(s.configPath, data, 0o600)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file to %s: %w", path, err)
	}
	cleanup = false
	return nil
}

func resolveSecret(incoming, existing string) string {
	switch {
	case incoming == SecretClearSentinel:
		return ""
	case incoming == "", incoming == SecretKeepSentinel, strings.Contains(incoming, "****"):
		return existing
	default:
		return incoming
	}
}

func maskSecret(v string) string {
	if v == "" {
		return ""
	}
	if len(v) <= 4 {
		return "****"
	}
	if len(v) <= 8 {
		return "****" + v[len(v)-2:]
	}
	return v[:2] + "****" + v[len(v)-4:]
}

func maskWebhookURL(v string) string {
	if v == "" {
		return ""
	}
	if idx := strings.Index(v, "key="); idx >= 0 {
		prefix := v[:idx+len("key=")]
		tail := v[idx+len("key="):]
		if len(tail) > 4 {
			return prefix + "****" + tail[len(tail)-4:]
		}
		return prefix + "****"
	}
	return maskSecret(v)
}

func cloneAppConfig(in AppConfig) AppConfig {
	out := in
	out.Presets = clonePresets(in.Presets)
	return out
}

func clonePresets(in []Preset) []Preset {
	if len(in) == 0 {
		return []Preset{}
	}
	out := make([]Preset, len(in))
	for i, p := range in {
		out[i] = clonePreset(p)
	}
	return out
}

func clonePreset(in Preset) Preset {
	out := in
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == PresetModeUpgrade {
		out.Mode = PresetModeUpgrade
	} else {
		out.Mode = PresetModeLaunch
	}
	out.TargetInstanceID = strings.TrimSpace(in.TargetInstanceID)
	out.AvailabilityDomains = make([]string, len(in.AvailabilityDomains))
	copy(out.AvailabilityDomains, in.AvailabilityDomains)
	out.NsgIDs = make([]string, len(in.NsgIDs))
	copy(out.NsgIDs, in.NsgIDs)
	return out
}

func generateRandomHex(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
