package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/api"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/auth"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/config"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/lock"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/notify"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/oci"
	"github.com/Agonie0v0/oci-arm-sniper/backend/internal/sniper"
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	dataDir := envOr("DATA_DIR", "./data")
	staticDir := envOr("STATIC_DIR", "")
	envListenAddr := strings.TrimSpace(os.Getenv("LISTEN_ADDR"))
	envAdminPassword := os.Getenv("ADMIN_PASSWORD")

	store, err := config.NewStore(dataDir)
	if err != nil {
		log.Fatalf("初始化配置存储失败: %v", err)
	}

	lockPath := filepath.Join(store.DataDir(), "oci-sniper.lock")
	fileLock, err := lock.Acquire(lockPath)
	if err != nil {
		log.Fatalf("获取进程互斥锁失败 (%s): %v（请确认没有其他实例正在运行）", lockPath, err)
	}
	defer func() {
		if relErr := fileLock.Release(); relErr != nil {
			log.Printf("释放进程锁失败: %v", relErr)
		}
	}()

	authMgr, err := auth.NewManager(store, envAdminPassword)
	if err != nil {
		log.Fatalf("初始化鉴权模块失败: %v", err)
	}

	logHub, err := sniper.NewLogHub(store.LogFilePath(), 500, 5*1024*1024, 3)
	if err != nil {
		log.Fatalf("初始化日志中心失败: %v", err)
	}
	defer func() { _ = logHub.Close() }()

	notifier := notify.NewManager()
	rateGuard := oci.NewRateGuard(func() config.RateLimitConfig {
		return store.Get().RateLimit
	})
	ociFactory := func(cfg config.OCIConfig, regionOverride string) (oci.Client, error) {
		return oci.NewClientWithGuard(cfg, regionOverride, rateGuard)
	}
	engine := sniper.NewEngine(
		store,
		logHub,
		api.NewSniperNotifierAdapter(notifier, logHub),
		api.NewSniperCloudFactory(ociFactory),
	)

	listenAddr := envListenAddr
	if listenAddr == "" {
		listenAddr = store.Get().Server.ListenAddr
	}
	if listenAddr == "" {
		listenAddr = ":8080"
	}

	// Auto-detect ../frontend/dist or ./dist when STATIC_DIR is omitted.
	if staticDir == "" {
		for _, candidate := range []string{"/app/dist", "./dist", "../frontend/dist"} {
			if info, statErr := os.Stat(filepath.Join(candidate, "index.html")); statErr == nil && !info.IsDir() {
				staticDir = candidate
				break
			}
		}
	}

	apiSrv := api.NewServer(api.Options{
		Store:      store,
		Auth:       authMgr,
		Engine:     engine,
		Logs:       logHub,
		Notifier:   notifier,
		RateGuard:  rateGuard,
		OCIFactory: ociFactory,
		StaticDir:  staticDir,
	})

	httpSrv := &http.Server{
		Addr:              listenAddr,
		Handler:           apiSrv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// WriteTimeout is intentionally 0 so long-lived SSE connections stay open.
	}

	logHub.Info("OCI ARM Sniper v%s 启动成功，监听地址: %s，数据目录: %s", api.AppVersion, listenAddr, store.DataDir())
	if staticDir != "" {
		logHub.Info("已启用静态前端托管目录: %s", staticDir)
	}
	if !authMgr.IsInitialized() {
		logHub.Warn("首次运行：请打开 Web 面板设置管理员密码（或设置环境变量 ADMIN_PASSWORD）")
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		if serveErr := httpSrv.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-sigCtx.Done():
		logHub.Info("收到退出信号，正在优雅停止抢机引擎与 HTTP 服务...")
	case serveErr := <-errCh:
		if serveErr != nil {
			logHub.Error("HTTP 服务异常退出: %v", serveErr)
		}
	}

	engine.Stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		logHub.Warn("HTTP 服务优雅关闭超时: %v", err)
	}
	logHub.Info("OCI ARM Sniper 已安全退出。")
}
