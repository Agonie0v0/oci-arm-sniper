package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/auth"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/notify"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/oci"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/sniper"
)

const (
	AppVersion       = "1.0.0"
	maxJSONBodyBytes = 1 << 20 // 1 MiB
	ssePingInterval  = 15 * time.Second
)

// Server wires HTTP routes for REST API, SSE streaming, and optional SPA static hosting.
type Server struct {
	store      *config.Store
	auth       *auth.Manager
	engine     *sniper.Engine
	logs       *sniper.LogHub
	notifier   notify.Notifier
	rateGuard  *oci.RateGuard
	ociFactory OCIFactory
	staticDir  string
	mux        *http.ServeMux
}

// Options configures Server construction.
type Options struct {
	Store      *config.Store
	Auth       *auth.Manager
	Engine     *sniper.Engine
	Logs       *sniper.LogHub
	Notifier   notify.Notifier
	RateGuard  *oci.RateGuard
	OCIFactory OCIFactory
	StaticDir  string
}

// NewServer constructs a fully wired HTTP handler for oci-arm-sniper.
func NewServer(opts Options) *Server {
	rateGuard := opts.RateGuard
	if rateGuard == nil && opts.Store != nil {
		rateGuard = oci.NewRateGuard(func() config.RateLimitConfig {
			return opts.Store.Get().RateLimit
		})
	}
	factory := opts.OCIFactory
	if factory == nil {
		factory = func(cfg config.OCIConfig, regionOverride string) (oci.Client, error) {
			return oci.NewClientWithGuard(cfg, regionOverride, rateGuard)
		}
	}
	s := &Server{
		store:      opts.Store,
		auth:       opts.Auth,
		engine:     opts.Engine,
		logs:       opts.Logs,
		notifier:   opts.Notifier,
		rateGuard:  rateGuard,
		ociFactory: factory,
		staticDir:  strings.TrimSpace(opts.StaticDir),
		mux:        http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	// Public routes
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	// Authenticated routes
	protect := func(h http.HandlerFunc) http.Handler {
		return s.auth.Middleware(h)
	}

	s.mux.Handle("POST /api/auth/password", protect(s.handleChangePassword))

	s.mux.Handle("GET /api/config", protect(s.handleGetConfig))
	s.mux.Handle("PUT /api/config/oci", protect(s.handleUpdateOCI))
	s.mux.Handle("POST /api/config/oci/parse", protect(s.handleParseOCIConfig))
	s.mux.Handle("POST /api/config/oci/key", protect(s.handleUploadOCIKey))
	s.mux.Handle("POST /api/config/ssh/generate", protect(s.handleGenerateSSHKey))
	s.mux.Handle("PUT /api/config/notify", protect(s.handleUpdateNotify))
	s.mux.Handle("PUT /api/config/rate-limit", protect(s.handleUpdateRateLimit))

	s.mux.Handle("GET /api/presets", protect(s.handleListPresets))
	s.mux.Handle("POST /api/presets", protect(s.handleCreatePreset))
	s.mux.Handle("PUT /api/presets/{id}", protect(s.handleUpdatePreset))
	s.mux.Handle("DELETE /api/presets/{id}", protect(s.handleDeletePreset))
	s.mux.Handle("POST /api/presets/{id}/activate", protect(s.handleActivatePreset))

	s.mux.Handle("GET /api/oci/rate-status", protect(s.handleOCIRateStatus))
	s.mux.Handle("POST /api/oci/test", protect(s.handleOCITest))
	s.mux.Handle("POST /api/oci/discover", protect(s.handleOCIDiscover))

	s.mux.Handle("POST /api/notify/test", protect(s.handleNotifyTest))

	s.mux.Handle("GET /api/sniper/status", protect(s.handleSniperStatus))
	s.mux.Handle("POST /api/sniper/preflight", protect(s.handleSniperPreflight))
	s.mux.Handle("POST /api/sniper/start", protect(s.handleSniperStart))
	s.mux.Handle("POST /api/sniper/restart", protect(s.handleSniperRestart))
	s.mux.Handle("POST /api/sniper/stop", protect(s.handleSniperStop))
	s.mux.Handle("POST /api/sniper/probe", protect(s.handleSniperProbe))

	s.mux.Handle("GET /api/logs/recent", protect(s.handleLogsRecent))
	s.mux.Handle("GET /api/logs/stream", protect(s.handleLogsStream))
	s.mux.Handle("DELETE /api/logs", protect(s.handleLogsClear))
	s.mux.Handle("GET /api/logs/download", protect(s.handleLogsDownload))

	// Static SPA fallback for non-API routes
	s.mux.HandleFunc("/", s.handleSPA)
}

// --- JSON helpers ---

type apiEnvelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

func writeOK(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiEnvelope{OK: true, Data: data})
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(apiEnvelope{OK: false, Error: msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("请求体不能为空")
		}
		return fmt.Errorf("JSON 解析失败: %w", err)
	}
	return nil
}

// --- Public / Auth handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeOK(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": AppVersion,
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeOK(w, http.StatusOK, map[string]bool{
		"initialized":   s.auth.IsInitialized(),
		"authenticated": s.auth.IsAuthenticated(r),
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.auth.SetupPassword(body.Password); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	token, err := s.auth.Login(auth.ClientIP(r), body.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.auth.SetSessionCookie(w, r, token)
	s.logs.Info("管理员初始密码已设置")
	writeOK(w, http.StatusOK, map[string]bool{
		"initialized":   true,
		"authenticated": true,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	token, err := s.auth.Login(auth.ClientIP(r), body.Password)
	if err != nil {
		status := http.StatusUnauthorized
		if errors.Is(err, auth.ErrRateLimited) {
			status = http.StatusTooManyRequests
		}
		writeErr(w, status, err.Error())
		return
	}
	s.auth.SetSessionCookie(w, r, token)
	writeOK(w, http.StatusOK, map[string]bool{
		"initialized":   true,
		"authenticated": true,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, _ *http.Request) {
	s.auth.ClearSessionCookie(w)
	writeOK(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.auth.ChangePassword(body.CurrentPassword, body.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logs.Info("管理员密码已修改")
	writeOK(w, http.StatusOK, map[string]bool{"changed": true})
}

// --- Config & Presets handlers ---

func (s *Server) handleGetConfig(w http.ResponseWriter, _ *http.Request) {
	writeOK(w, http.StatusOK, s.store.Sanitized())
}

func (s *Server) handleUpdateOCI(w http.ResponseWriter, r *http.Request) {
	var body config.OCIConfig
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateOCI(body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logs.Info("OCI 账户凭据配置已更新（区域: %s）", s.store.Get().OCI.Region)
	writeOK(w, http.StatusOK, s.store.Sanitized().OCI)
}

func (s *Server) handleParseOCIConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		RawConfig string `json:"raw_config"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	parsed, err := oci.ParseRawConfig(body.RawConfig)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, http.StatusOK, parsed)
}

func (s *Server) handleUploadOCIKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PrivateKeyPEM string `json:"private_key_pem"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	keyPath, err := s.store.SavePrivateKey([]byte(body.PrivateKeyPEM))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logs.Info("OCI 私钥文件已安全保存（权限 0600）")
	writeOK(w, http.StatusOK, map[string]any{
		"key_file_path":   keyPath,
		"has_private_key": true,
	})
}

func (s *Server) handleGenerateSSHKey(w http.ResponseWriter, _ *http.Request) {
	kp, err := oci.GenerateEd25519KeyPair()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("生成 SSH 密钥失败: %v", err))
		return
	}
	writeOK(w, http.StatusOK, kp)
}

func (s *Server) handleUpdateNotify(w http.ResponseWriter, r *http.Request) {
	var body config.NotifyConfig
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateNotify(body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logs.Info("通知配置已更新（Telegram=%v, 企业微信=%v）", body.Telegram.Enabled, body.WeCom.Enabled)
	writeOK(w, http.StatusOK, s.store.Sanitized().Notify)
}

func (s *Server) handleUpdateRateLimit(w http.ResponseWriter, r *http.Request) {
	var body config.RateLimitConfig
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateRateLimit(body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rl := s.store.Get().RateLimit
	s.logs.Info("全局 OCI 频率保护配置已更新（每小时上限: %d 次，最小请求间隔: %dms，资源缓存: %ds）",
		rl.MaxRequestsPerHour, rl.MinRequestGapMs, rl.DiscoverCacheSec)
	writeOK(w, http.StatusOK, rl)
}

func (s *Server) handleOCIRateStatus(w http.ResponseWriter, _ *http.Request) {
	if s.rateGuard == nil {
		writeOK(w, http.StatusOK, config.OCIRateStatus{
			ByCategory: map[string]int{},
			Cooldowns:  map[string]int{},
		})
		return
	}
	writeOK(w, http.StatusOK, s.rateGuard.Status())
}

func (s *Server) handleListPresets(w http.ResponseWriter, _ *http.Request) {
	cfg := s.store.Get()
	writeOK(w, http.StatusOK, map[string]any{
		"active_preset_id": cfg.ActivePresetID,
		"presets":          cfg.Presets,
	})
}

func (s *Server) handleCreatePreset(w http.ResponseWriter, r *http.Request) {
	var body config.Preset
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreatePreset(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logs.Info("已新建预选方案: %s (%s)", created.Name, created.ID)
	writeOK(w, http.StatusCreated, map[string]any{
		"preset": created,
	})
}

func (s *Server) handleUpdatePreset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body config.Preset
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.store.UpdatePreset(id, body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	affectsRunning := s.engine.RunningPresetID() == id
	if affectsRunning {
		s.logs.Info("已保存预选方案：%s（未打断当前正在运行的任务，如需生效请手动重启）", updated.Name)
	} else {
		s.logs.Info("已保存预选方案：%s", updated.Name)
	}
	writeOK(w, http.StatusOK, map[string]any{
		"preset":          updated,
		"restarted":       false,
		"affects_running": affectsRunning,
	})
}

func (s *Server) handleDeletePreset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.engine.RunningPresetID() == id {
		writeErr(w, http.StatusBadRequest, "该方案正在后台运行抢机，请先停止任务后再删除")
		return
	}
	activeID, err := s.store.DeletePreset(id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.logs.Info("已删除预选方案: %s", id)
	writeOK(w, http.StatusOK, map[string]string{
		"active_preset_id": activeID,
	})
}

func (s *Server) handleActivatePreset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.ActivatePreset(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	presetName := id
	if p, ok := s.store.GetPreset(id); ok && p.Name != "" {
		presetName = p.Name
	}
	if runningID := s.engine.RunningPresetID(); runningID != "" && runningID != id {
		s.logs.Info("已选中方案「%s」（后台原抢机任务继续运行，未被打断）", presetName)
	} else {
		s.logs.Info("已选中方案「%s」", presetName)
	}
	writeOK(w, http.StatusOK, map[string]any{
		"active_preset_id": id,
		"restarted":        false,
	})
}

// --- OCI discovery & connectivity handlers ---

func writeOCIActionErr(w http.ResponseWriter, prefix string, err error) {
	var rgErr *oci.RateGuardError
	if errors.As(err, &rgErr) {
		writeErr(w, http.StatusTooManyRequests, rgErr.Error())
		return
	}
	writeErr(w, http.StatusBadGateway, fmt.Sprintf("%s：%s", prefix, oci.FormatFriendlyError(err)))
}

func (s *Server) handleOCITest(w http.ResponseWriter, r *http.Request) {
	appCfg := s.store.Get()
	if s.rateGuard != nil {
		cooldown := time.Duration(appCfg.RateLimit.ActionCooldownSec) * time.Second
		release, err := s.rateGuard.TryBeginAction("test", cooldown)
		if err != nil {
			writeErr(w, http.StatusTooManyRequests, err.Error())
			return
		}
		markCooldown := false
		defer func() { release(markCooldown) }()
		client, err := s.ociFactory(appCfg.OCI, "")
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("初始化 OCI 客户端失败: %v", err))
			return
		}
		markCooldown = true
		res, err := client.TestConnection(r.Context())
		if err != nil {
			writeOCIActionErr(w, "OCI 连接测试失败", err)
			return
		}
		writeOK(w, http.StatusOK, res)
		return
	}

	client, err := s.ociFactory(appCfg.OCI, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("初始化 OCI 客户端失败: %v", err))
		return
	}
	res, err := client.TestConnection(r.Context())
	if err != nil {
		writeOCIActionErr(w, "OCI 连接测试失败", err)
		return
	}
	writeOK(w, http.StatusOK, res)
}

func (s *Server) handleOCIDiscover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Region        string `json:"region"`
		Shape         string `json:"shape"`
		CompartmentID string `json:"compartment_id"`
		ForceRefresh  bool   `json:"force_refresh"`
	}
	// Body is optional for discover.
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	appCfg := s.store.Get()
	cfg := appCfg.OCI
	region := strings.TrimSpace(body.Region)
	if region == "" {
		region = cfg.Region
	}
	compartmentID := strings.TrimSpace(body.CompartmentID)
	if compartmentID == "" {
		compartmentID = cfg.EffectiveCompartment()
	}
	shape := strings.TrimSpace(body.Shape)
	if shape == "" {
		shape = "VM.Standard.A1.Flex"
	}

	// Serve fresh cache directly without touching OCI or consuming cooldown.
	if !body.ForceRefresh && s.rateGuard != nil {
		cacheKey := fmt.Sprintf("%s|%s|%s", region, shape, compartmentID)
		if cached, ok := s.rateGuard.GetDiscoverCache(cacheKey); ok {
			writeOK(w, http.StatusOK, cached)
			return
		}
	}

	if s.rateGuard != nil {
		cooldown := time.Duration(appCfg.RateLimit.ActionCooldownSec) * time.Second
		release, err := s.rateGuard.TryBeginAction("discover", cooldown)
		if err != nil {
			writeErr(w, http.StatusTooManyRequests, err.Error())
			return
		}
		markCooldown := false
		defer func() { release(markCooldown) }()
		client, err := s.ociFactory(cfg, region)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("初始化 OCI 客户端失败: %v", err))
			return
		}
		markCooldown = true
		res, err := client.DiscoverWithOptions(r.Context(), region, shape, compartmentID, body.ForceRefresh)
		if err != nil {
			writeOCIActionErr(w, "拉取云端资源失败", err)
			return
		}
		writeOK(w, http.StatusOK, res)
		return
	}

	client, err := s.ociFactory(cfg, region)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("初始化 OCI 客户端失败: %v", err))
		return
	}
	res, err := client.DiscoverWithOptions(r.Context(), region, shape, compartmentID, body.ForceRefresh)
	if err != nil {
		writeOCIActionErr(w, "拉取云端资源失败", err)
		return
	}
	writeOK(w, http.StatusOK, res)
}

// --- Notification test handler ---

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UseUnsaved bool                 `json:"use_unsaved"`
		Notify     *config.NotifyConfig `json:"notify"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	var notifyCfg config.NotifyConfig
	if body.UseUnsaved && body.Notify != nil {
		notifyCfg = s.store.ResolveNotify(*body.Notify)
	} else {
		notifyCfg = s.store.Get().Notify
	}

	results := s.notifier.SendTest(r.Context(), notifyCfg)
	writeOK(w, http.StatusOK, map[string]any{
		"results": results,
	})
}

// --- Sniper control handlers ---

func (s *Server) handleSniperStatus(w http.ResponseWriter, _ *http.Request) {
	writeOK(w, http.StatusOK, s.engine.Status())
}

func (s *Server) handleSniperPreflight(w http.ResponseWriter, r *http.Request) {
	preset, ok := s.store.ActivePreset()
	if !ok {
		writeErr(w, http.StatusBadRequest, "未找到激活的预选方案")
		return
	}
	appCfg := s.store.Get()
	cfg := appCfg.OCI
	region := preset.EffectiveRegion(cfg.Region)

	if s.rateGuard != nil {
		cooldown := time.Duration(appCfg.RateLimit.ActionCooldownSec) * time.Second
		release, err := s.rateGuard.TryBeginAction("preflight", cooldown)
		if err != nil {
			writeErr(w, http.StatusTooManyRequests, err.Error())
			return
		}
		markCooldown := false
		defer func() { release(markCooldown) }()

		client, err := s.ociFactory(cfg, region)
		if err != nil {
			writeOK(w, http.StatusOK, &oci.PreflightResult{
				Passed: false,
				Checks: []oci.PreflightCheck{
					{
						Name:    "OCI 客户端初始化",
						Passed:  false,
						Message: err.Error(),
					},
				},
			})
			return
		}
		markCooldown = true
		res, err := client.Preflight(r.Context(), preset)
		if err != nil {
			writeOCIActionErr(w, "预检执行失败", err)
			return
		}
		writeOK(w, http.StatusOK, res)
		return
	}

	client, err := s.ociFactory(cfg, region)
	if err != nil {
		writeOK(w, http.StatusOK, &oci.PreflightResult{
			Passed: false,
			Checks: []oci.PreflightCheck{
				{
					Name:    "OCI 客户端初始化",
					Passed:  false,
					Message: err.Error(),
				},
			},
		})
		return
	}
	res, err := client.Preflight(r.Context(), preset)
	if err != nil {
		writeOCIActionErr(w, "预检执行失败", err)
		return
	}
	writeOK(w, http.StatusOK, res)
}

func (s *Server) handleSniperStart(w http.ResponseWriter, _ *http.Request) {
	status, err := s.engine.Start()
	if err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, sniper.ErrAlreadyRunning) {
			code = http.StatusConflict
		}
		writeErr(w, code, err.Error())
		return
	}
	writeOK(w, http.StatusOK, status)
}

func (s *Server) handleSniperRestart(w http.ResponseWriter, _ *http.Request) {
	status, err := s.engine.Restart()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, http.StatusOK, status)
}

func (s *Server) handleSniperStop(w http.ResponseWriter, _ *http.Request) {
	status := s.engine.Stop()
	writeOK(w, http.StatusOK, status)
}

func (s *Server) handleSniperProbe(w http.ResponseWriter, r *http.Request) {
	if s.rateGuard != nil {
		cooldown := time.Duration(s.store.Get().RateLimit.ProbeCooldownSec) * time.Second
		release, err := s.rateGuard.TryBeginAction("probe", cooldown)
		if err != nil {
			writeErr(w, http.StatusTooManyRequests, err.Error())
			return
		}
		markCooldown := false
		defer func() { release(markCooldown) }()

		status, err := s.engine.ProbeOnce(r.Context())
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		markCooldown = true
		writeOK(w, http.StatusOK, status)
		return
	}

	status, err := s.engine.ProbeOnce(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, http.StatusOK, status)
}

// --- Logs & SSE handlers ---

func (s *Server) handleLogsRecent(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	writeOK(w, http.StatusOK, map[string]any{
		"entries": s.logs.Recent(limit),
	})
}

func (s *Server) handleLogsClear(w http.ResponseWriter, _ *http.Request) {
	s.logs.Clear()
	writeOK(w, http.StatusOK, map[string]bool{"cleared": true})
}

func (s *Server) handleLogsDownload(w http.ResponseWriter, r *http.Request) {
	fp := s.logs.FilePath()
	if fp == "" {
		writeErr(w, http.StatusNotFound, "未启用文件日志")
		return
	}
	if _, err := os.Stat(fp); err != nil {
		writeErr(w, http.StatusNotFound, "日志文件尚不存在")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="oci-sniper.log"`)
	http.ServeFile(w, r, fp)
}

func (s *Server) handleLogsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "当前服务端不支持流式推送")
		return
	}

	// Ensure long-lived SSE stream is not killed by server write deadlines.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	writeSSE := func(event string, payload any) bool {
		b, err := json.Marshal(payload)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Push initial status immediately upon connection.
	if !writeSSE("status", s.engine.Status()) {
		return
	}

	ch, unsubscribe := s.logs.Subscribe()
	defer unsubscribe()

	ticker := time.NewTicker(ssePingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			switch ev.Type {
			case "log":
				if ev.Log != nil && !writeSSE("log", ev.Log) {
					return
				}
			case "status":
				if ev.Status != nil && !writeSSE("status", ev.Status) {
					return
				}
			}
		}
	}
}

// --- Static SPA handler ---

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
		writeErr(w, http.StatusNotFound, "API 路由不存在")
		return
	}

	if s.staticDir == "" {
		writeOK(w, http.StatusOK, map[string]string{
			"message": "oci-arm-sniper backend is running (STATIC_DIR not configured)",
		})
		return
	}

	indexPath := filepath.Join(s.staticDir, "index.html")
	if _, err := os.Stat(indexPath); err != nil {
		writeOK(w, http.StatusOK, map[string]string{
			"message": "oci-arm-sniper backend is running (frontend build not found in STATIC_DIR)",
		})
		return
	}

	// Clean path safely within staticDir.
	relPath := strings.TrimPrefix(filepath.Clean("/"+r.URL.Path), string(filepath.Separator))
	target := filepath.Join(s.staticDir, relPath)
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.ServeFile(w, r, target)
		return
	}

	// SPA fallback to index.html.
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, indexPath)
}
