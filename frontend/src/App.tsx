import { useCallback, useEffect, useRef, useState } from 'react';
import {
  LayoutDashboard,
  Sliders,
  Shield,
  Bell,
  Cpu,
  KeyRound,
  LogOut,
  Loader2,
} from 'lucide-react';
import { api, setUnauthorizedHandler } from './api/client';
import type {
  AuthStatus,
  LogEntry,
  SanitizedConfig,
  SniperStatus,
} from './types/api';
import { AuthPage } from './pages/AuthPage';
import { DashboardPage } from './pages/DashboardPage';
import { PresetsPage } from './pages/PresetsPage';
import { AccountPage } from './pages/AccountPage';
import { NotifyPage } from './pages/NotifyPage';
import { StatusBadge } from './components/StatusBadge';
import { ChangePasswordModal } from './components/ChangePasswordModal';
import { ToastContainer, type ToastItem, type ToastKind } from './components/Toast';
import type { SseState } from './components/LogTerminal';

type TabKey = 'dashboard' | 'presets' | 'account' | 'notify';

interface NavItem {
  key: TabKey;
  label: string;
  desc: string;
  icon: typeof LayoutDashboard;
}

const NAV_ITEMS: NavItem[] = [
  {
    key: 'dashboard',
    label: '总控仪表盘',
    desc: '状态监控、一键抢机与实时日志',
    icon: LayoutDashboard,
  },
  {
    key: 'presets',
    label: '预选配置方案',
    desc: '规格模板、云端资源探测与重试策略',
    icon: Sliders,
  },
  {
    key: 'account',
    label: 'OCI 凭据',
    desc: 'API 密钥解析、私钥管理与连通测试',
    icon: Shield,
  },
  {
    key: 'notify',
    label: '通知中心',
    desc: 'Telegram 与企业微信告警推送',
    icon: Bell,
  },
];

const INITIAL_SNIPER_STATUS: SniperStatus = {
  state: 'idle',
  active_preset_id: '',
  active_preset_name: '',
  attempts: 0,
  capacity_errors: 0,
  rate_limit_hits: 0,
  network_errors: 0,
};

const MAX_LOG_ENTRIES = 1000;

function normalizeConfig(cfg: SanitizedConfig): SanitizedConfig {
  return {
    ...cfg,
    presets: (cfg.presets ?? []).map((p) => ({
      ...p,
      availability_domains: Array.isArray(p.availability_domains)
        ? p.availability_domains
        : [],
    })),
  };
}

export default function App() {
  const [authLoading, setAuthLoading] = useState(true);
  const [authStatus, setAuthStatus] = useState<AuthStatus>({
    initialized: true,
    authenticated: false,
  });

  const [activeTab, setActiveTab] = useState<TabKey>('dashboard');
  const [config, setConfig] = useState<SanitizedConfig | null>(null);
  const [status, setStatus] = useState<SniperStatus>(INITIAL_SNIPER_STATUS);
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [sseState, setSseState] = useState<SseState>('disconnected');

  const [passwordModalOpen, setPasswordModalOpen] = useState(false);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const sseRef = useRef<EventSource | null>(null);

  const pushToast = useCallback(
    (kind: ToastKind, title: string, detail?: string) => {
      const id = `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
      setToasts((prev) => [...prev.slice(-4), { id, kind, title, detail }]);
      window.setTimeout(() => {
        setToasts((prev) => prev.filter((item) => item.id !== id));
      }, 4500);
    },
    []
  );

  const dismissToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const checkAuthStatus = useCallback(async () => {
    setAuthLoading(true);
    try {
      const st = await api.getAuthStatus();
      setAuthStatus(st);
    } catch {
      setAuthStatus({ initialized: true, authenticated: false });
    } finally {
      setAuthLoading(false);
    }
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      sseRef.current?.close();
      sseRef.current = null;
      setSseState('disconnected');
      setAuthStatus((prev) => ({ ...prev, authenticated: false }));
    });
    void checkAuthStatus();
    return () => setUnauthorizedHandler(null);
  }, [checkAuthStatus]);

  const refreshConfig = useCallback(async () => {
    try {
      const cfg = await api.getConfig();
      setConfig(normalizeConfig(cfg));
    } catch (err) {
      pushToast(
        'error',
        '加载配置失败',
        err instanceof Error ? err.message : undefined
      );
    }
  }, [pushToast]);

  // Load initial data + establish SSE stream when authenticated
  useEffect(() => {
    if (!authStatus.authenticated) {
      sseRef.current?.close();
      sseRef.current = null;
      setSseState('disconnected');
      return;
    }

    let cancelled = false;

    const bootstrap = async () => {
      try {
        const [cfg, st, recent] = await Promise.all([
          api.getConfig(),
          api.getSniperStatus(),
          api.getRecentLogs(200),
        ]);
        if (cancelled) return;
        setConfig(normalizeConfig(cfg));
        setStatus(st);
        setLogs(recent.entries ?? []);
      } catch (err) {
        if (!cancelled) {
          pushToast(
            'error',
            '初始化控制台数据失败',
            err instanceof Error ? err.message : undefined
          );
        }
      }
    };

    void bootstrap();

    // SSE connection with graceful reconnect handling
    let reconnectTimer: number | null = null;

    const connectSse = () => {
      if (cancelled) return;
      setSseState('connecting');
      const es = new EventSource('/api/logs/stream', { withCredentials: true });
      sseRef.current = es;

      es.onopen = () => {
        if (!cancelled) setSseState('connected');
      };

      es.addEventListener('log', (evt) => {
        if (cancelled) return;
        try {
          const entry = JSON.parse((evt as MessageEvent).data) as LogEntry;
          setLogs((prev) => {
            if (prev.length > 0 && prev[prev.length - 1].id === entry.id) {
              return prev;
            }
            const next = [...prev, entry];
            return next.length > MAX_LOG_ENTRIES
              ? next.slice(next.length - MAX_LOG_ENTRIES)
              : next;
          });
        } catch {
          // ignore malformed SSE payload
        }
      });

      es.addEventListener('status', (evt) => {
        if (cancelled) return;
        try {
          const nextStatus = JSON.parse(
            (evt as MessageEvent).data
          ) as SniperStatus;
          setStatus(nextStatus);
        } catch {
          // ignore malformed SSE payload
        }
      });

      es.onerror = () => {
        if (cancelled) return;
        if (es.readyState === EventSource.CLOSED) {
          setSseState('disconnected');
          reconnectTimer = window.setTimeout(() => {
            if (!cancelled) connectSse();
          }, 3000);
        } else {
          setSseState('connecting');
        }
      };
    };

    connectSse();

    return () => {
      cancelled = true;
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
      }
      sseRef.current?.close();
      sseRef.current = null;
    };
  }, [authStatus.authenticated, pushToast]);

  const handleClearLogs = useCallback(async () => {
    try {
      await api.clearLogs();
      setLogs([]);
      pushToast('info', '日志已清空');
    } catch (err) {
      pushToast(
        'error',
        '清空日志失败',
        err instanceof Error ? err.message : undefined
      );
    }
  }, [pushToast]);

  const handleLogout = async () => {
    try {
      await api.logout();
    } catch {
      // proceed to clear local state regardless
    } finally {
      sseRef.current?.close();
      sseRef.current = null;
      setSseState('disconnected');
      setConfig(null);
      setLogs([]);
      setStatus(INITIAL_SNIPER_STATUS);
      setAuthStatus({ initialized: true, authenticated: false });
      pushToast('info', '已退出登录');
    }
  };

  if (authLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-slate-950 text-slate-400">
        <div className="flex items-center gap-3 text-sm">
          <Loader2 className="h-5 w-5 animate-spin text-indigo-400" />
          正在连接控制台服务...
        </div>
      </div>
    );
  }

  if (!authStatus.authenticated) {
    return (
      <>
        <ToastContainer toasts={toasts} onDismiss={dismissToast} />
        <AuthPage
          initialized={authStatus.initialized}
          onAuthenticated={() => {
            setAuthStatus({ initialized: true, authenticated: true });
            pushToast('success', '登录成功', '欢迎回到 OCI ARM Sniper 控制台');
          }}
        />
      </>
    );
  }

  const currentNav =
    NAV_ITEMS.find((item) => item.key === activeTab) ?? NAV_ITEMS[0];

  return (
    <div className="flex min-h-screen bg-slate-950 text-slate-100">
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />
      <ChangePasswordModal
        open={passwordModalOpen}
        onClose={() => setPasswordModalOpen(false)}
        onToast={pushToast}
      />

      {/* Desktop Sidebar */}
      <aside className="hidden w-64 shrink-0 flex-col border-r border-slate-800/90 bg-slate-950/95 lg:flex">
        <div className="flex h-16 items-center gap-3 border-b border-slate-800/90 px-5">
          <div className="flex h-9 w-9 items-center justify-center rounded-xl border border-indigo-500/30 bg-indigo-500/15 text-indigo-400">
            <Cpu className="h-5 w-5" />
          </div>
          <div className="min-w-0">
            <div className="truncate text-sm font-bold tracking-tight text-slate-100">
              OCI ARM Sniper
            </div>
            <div className="text-[11px] text-slate-500">Cloud Ops Console</div>
          </div>
        </div>

        <nav className="flex-1 space-y-1 p-3">
          {NAV_ITEMS.map((item) => {
            const Icon = item.icon;
            const active = activeTab === item.key;
            return (
              <button
                key={item.key}
                type="button"
                onClick={() => setActiveTab(item.key)}
                className={`flex w-full items-center gap-3 rounded-xl px-3.5 py-2.5 text-left text-sm font-medium transition-all ${
                  active
                    ? 'bg-indigo-600/20 text-indigo-200 ring-1 ring-inset ring-indigo-500/40'
                    : 'text-slate-400 hover:bg-slate-900 hover:text-slate-200'
                }`}
              >
                <Icon
                  className={`h-4 w-4 shrink-0 ${
                    active ? 'text-indigo-400' : 'text-slate-500'
                  }`}
                />
                <span>{item.label}</span>
              </button>
            );
          })}
        </nav>

        {/* Sidebar Live Status Footer */}
        <div className="border-t border-slate-800/90 p-4">
          <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-3">
            <div className="mb-2 flex items-center justify-between text-[11px] text-slate-400">
              <span>引擎实时状态</span>
              <span className="font-mono text-slate-500">
                #{status.attempts}
              </span>
            </div>
            <StatusBadge state={status.state} size="sm" />
            {status.active_preset_name && (
              <div className="mt-2 truncate text-[11px] text-slate-400">
                方案：{status.active_preset_name}
              </div>
            )}
          </div>
        </div>
      </aside>

      {/* Main Content Area */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Top Header */}
        <header className="sticky top-0 z-30 border-b border-slate-800/90 bg-slate-950/90 backdrop-blur-md">
          <div className="flex h-16 items-center justify-between gap-4 px-4 sm:px-6">
            <div className="flex min-w-0 items-center gap-3">
              <div className="flex h-8 w-8 items-center justify-center rounded-lg border border-indigo-500/30 bg-indigo-500/15 text-indigo-400 lg:hidden">
                <Cpu className="h-4 w-4" />
              </div>
              <div className="min-w-0">
                <h1 className="truncate text-base font-semibold text-slate-100">
                  {currentNav.label}
                </h1>
                <p className="hidden truncate text-xs text-slate-400 sm:block">
                  {currentNav.desc}
                </p>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-2">
              <div className="hidden sm:block lg:hidden">
                <StatusBadge state={status.state} size="sm" />
              </div>

              <button
                type="button"
                onClick={() => setPasswordModalOpen(true)}
                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-800 bg-slate-900/80 px-3 py-1.5 text-xs font-medium text-slate-300 transition-colors hover:border-slate-700 hover:bg-slate-800 hover:text-white"
                title="修改管理员密码"
              >
                <KeyRound className="h-3.5 w-3.5 text-indigo-400" />
                <span className="hidden sm:inline">修改密码</span>
              </button>

              <button
                type="button"
                onClick={handleLogout}
                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-800 bg-slate-900/80 px-3 py-1.5 text-xs font-medium text-slate-300 transition-colors hover:border-rose-500/40 hover:bg-rose-500/15 hover:text-rose-300"
                title="退出登录"
              >
                <LogOut className="h-3.5 w-3.5" />
                <span className="hidden sm:inline">退出</span>
              </button>
            </div>
          </div>

          {/* Tablet / Mobile Navigation Tabs */}
          <div className="flex gap-1 overflow-x-auto border-t border-slate-800/80 px-3 py-2 lg:hidden">
            {NAV_ITEMS.map((item) => {
              const Icon = item.icon;
              const active = activeTab === item.key;
              return (
                <button
                  key={item.key}
                  type="button"
                  onClick={() => setActiveTab(item.key)}
                  className={`inline-flex shrink-0 items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                    active
                      ? 'bg-indigo-600 text-white'
                      : 'text-slate-400 hover:bg-slate-900 hover:text-slate-200'
                  }`}
                >
                  <Icon className="h-3.5 w-3.5" />
                  {item.label}
                </button>
              );
            })}
          </div>
        </header>

        {/* Page Container */}
        <main className="mx-auto w-full max-w-[1440px] flex-1 p-4 sm:p-6">
          {activeTab === 'dashboard' && (
            <DashboardPage
              config={config}
              status={status}
              logs={logs}
              sseState={sseState}
              onStatusUpdate={setStatus}
              onRefreshConfig={refreshConfig}
              onClearLogs={handleClearLogs}
              onToast={pushToast}
              onNavigatePresets={() => setActiveTab('presets')}
            />
          )}
          {activeTab === 'presets' && (
            <PresetsPage
              config={config}
              onRefreshConfig={refreshConfig}
              onToast={pushToast}
            />
          )}
          {activeTab === 'account' && (
            <AccountPage
              config={config}
              onRefreshConfig={refreshConfig}
              onToast={pushToast}
            />
          )}
          {activeTab === 'notify' && (
            <NotifyPage
              config={config}
              onRefreshConfig={refreshConfig}
              onToast={pushToast}
            />
          )}
        </main>
      </div>
    </div>
  );
}
