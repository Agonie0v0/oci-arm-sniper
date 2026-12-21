import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  Bell,
  Check,
  CheckCircle2,
  ChevronRight,
  Clock,
  Cpu,
  Globe,
  KeyRound,
  LayoutGrid,
  Loader2,
  LogOut,
  MessageSquare,
  Play,
  Plus,
  Radar,
  RefreshCw,
  Send,
  Server,
  Shield,
  ShieldCheck,
  Sliders,
  Square,
} from 'lucide-react';
import { api, setUnauthorizedHandler } from './api/client';
import type {
  AuthStatus,
  LogEntry,
  OciRateStatus,
  PreflightResult,
  Preset,
  SanitizedConfig,
  SniperState,
  SniperStatus,
} from './types/api';
import { useTheme } from './hooks/useTheme';
import { ThemeToggle } from './components/ThemeToggle';
import { AuthPage } from './pages/AuthPage';
import { DashboardPage } from './pages/DashboardPage';
import { PresetsPage } from './pages/PresetsPage';
import { AccountPage } from './pages/AccountPage';
import { NotifyPage } from './pages/NotifyPage';
import { ChangePasswordModal } from './components/ChangePasswordModal';
import {
  ToastContainer,
  type ToastItem,
  type ToastKind,
} from './components/Toast';
import type { SseState } from './components/LogTerminal';
import { formatCountdownMs, formatElapsedFromIso } from './utils/format';

export type TabKey = 'dashboard' | 'presets' | 'account' | 'notify';
type BusyAction = 'start' | 'restart' | 'stop' | 'probe' | 'preflight' | null;

const SEGMENT_TABS: Array<{
  key: TabKey;
  label: string;
  icon: typeof LayoutGrid;
}> = [
  { key: 'dashboard', label: '概览', icon: LayoutGrid },
  { key: 'presets', label: '预选配置', icon: Sliders },
  { key: 'account', label: 'OCI 凭据', icon: Shield },
  { key: 'notify', label: '通知中心', icon: Bell },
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
      mode: p.mode === 'upgrade' ? 'upgrade' : 'launch',
      target_instance_id: p.target_instance_id ?? '',
      availability_domains: Array.isArray(p.availability_domains)
        ? p.availability_domains
        : [],
      nsg_ids: Array.isArray(p.nsg_ids) ? p.nsg_ids : [],
      boot_volume_vpus_per_gb: p.boot_volume_vpus_per_gb || 10,
      assign_ipv6_ip: Boolean(p.assign_ipv6_ip),
      assign_private_dns_record: p.assign_private_dns_record ?? true,
      private_ip: p.private_ip ?? '',
      hostname_label: p.hostname_label ?? '',
      is_pv_encryption_in_transit_enabled: Boolean(
        p.is_pv_encryption_in_transit_enabled
      ),
      disable_legacy_imds: Boolean(p.disable_legacy_imds),
      cloud_init_script: p.cloud_init_script ?? '',
    })),
  };
}

function getHeaderPillMeta(state: SniperState): {
  label: string;
  dotClass: string;
  pillTint: string;
  pulse: boolean;
} {
  switch (state) {
    case 'running':
      return {
        label: '抢机中',
        dotClass: 'bg-indigo-500 dark:bg-indigo-400',
        pillTint:
          'border-indigo-200/90 bg-indigo-50/80 text-indigo-700 hover:bg-indigo-50 dark:border-indigo-400/30 dark:bg-indigo-500/15 dark:text-indigo-200 dark:hover:bg-indigo-500/20',
        pulse: true,
      };
    case 'cooling_429':
      return {
        label: '限流冷却',
        dotClass: 'bg-amber-500 dark:bg-amber-400',
        pillTint:
          'border-amber-200/90 bg-amber-50/80 text-amber-700 hover:bg-amber-50 dark:border-amber-400/30 dark:bg-amber-500/15 dark:text-amber-200 dark:hover:bg-amber-500/20',
        pulse: true,
      };
    case 'succeeded':
      return {
        label: '已抢到',
        dotClass: 'bg-emerald-500 dark:bg-emerald-400',
        pillTint:
          'border-emerald-200/90 bg-emerald-50/85 text-emerald-700 hover:bg-emerald-50 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-200 dark:hover:bg-emerald-500/20',
        pulse: false,
      };
    case 'stopped_error':
      return {
        label: '异常止损',
        dotClass: 'bg-rose-500 dark:bg-rose-400',
        pillTint:
          'border-rose-200/90 bg-rose-50/80 text-rose-700 hover:bg-rose-50 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-200 dark:hover:bg-rose-500/20',
        pulse: false,
      };
    case 'stopped_timeout':
      return {
        label: '超时结束',
        dotClass: 'bg-orange-500 dark:bg-orange-400',
        pillTint:
          'border-orange-200/90 bg-orange-50/80 text-orange-700 hover:bg-orange-50 dark:border-orange-400/30 dark:bg-orange-500/15 dark:text-orange-200 dark:hover:bg-orange-500/20',
        pulse: false,
      };
    default:
      return {
        label: '空闲待命',
        dotClass: 'bg-emerald-500 dark:bg-emerald-400',
        pillTint:
          'border-emerald-200/80 bg-emerald-50/75 text-emerald-700 hover:bg-white/90 dark:border-emerald-400/25 dark:bg-emerald-500/[0.12] dark:text-emerald-200 dark:hover:bg-emerald-500/20',
        pulse: false,
      };
  }
}

function getPipelineBadgeMeta(state: SniperState): {
  label: string;
  className: string;
  showCheck: boolean;
} {
  switch (state) {
    case 'succeeded':
      return {
        label: '已成功',
        className:
          'border-emerald-500/25 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300',
        showCheck: true,
      };
    case 'running':
      return {
        label: '探测中',
        className:
          'border-indigo-500/25 bg-indigo-500/[0.12] text-indigo-700 dark:border-indigo-400/30 dark:bg-indigo-500/15 dark:text-indigo-300',
        showCheck: false,
      };
    case 'cooling_429':
      return {
        label: '冷却中',
        className:
          'border-amber-500/25 bg-amber-500/[0.12] text-amber-700 dark:border-amber-400/30 dark:bg-amber-500/15 dark:text-amber-300',
        showCheck: false,
      };
    case 'stopped_error':
      return {
        label: '已止损',
        className:
          'border-rose-500/25 bg-rose-500/[0.12] text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-300',
        showCheck: false,
      };
    case 'stopped_timeout':
      return {
        label: '已超时',
        className:
          'border-orange-500/25 bg-orange-500/[0.12] text-orange-700 dark:border-orange-400/30 dark:bg-orange-500/15 dark:text-orange-300',
        showCheck: false,
      };
    default:
      return {
        label: '就绪',
        className:
          'border-emerald-500/25 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300',
        showCheck: true,
      };
  }
}

function getSummaryMeta(state: SniperState): {
  title: string;
  desc: string;
  icon: typeof Cpu;
  iconClass: string;
} {
  switch (state) {
    case 'running':
      return {
        title: '抢机进行中',
        desc: '按随机间隔自动轮询中',
        icon: Radar,
        iconClass: 'text-indigo-600 dark:text-indigo-300',
      };
    case 'cooling_429':
      return {
        title: '限流退避中',
        desc: '429 冷却后自动恢复',
        icon: Clock,
        iconClass: 'text-amber-600 dark:text-amber-300',
      };
    case 'succeeded':
      return {
        title: '实例已就绪',
        desc: '可在下方复制公网 IP',
        icon: CheckCircle2,
        iconClass: 'text-emerald-600 dark:text-emerald-300',
      };
    case 'stopped_error':
      return {
        title: '已异常止损',
        desc: '请查看日志与凭据',
        icon: AlertTriangle,
        iconClass: 'text-rose-600 dark:text-rose-300',
      };
    case 'stopped_timeout':
      return {
        title: '已超时停止',
        desc: '已达方案最大时长',
        icon: Clock,
        iconClass: 'text-orange-600 dark:text-orange-300',
      };
    default:
      return {
        title: '空闲待命',
        desc: '等待启动',
        icon: Cpu,
        iconClass: 'text-slate-700 dark:text-slate-200',
      };
  }
}

export default function App() {
  const { mode: themeMode, setMode: setThemeMode } = useTheme();

  const [authLoading, setAuthLoading] = useState(true);
  const [authStatus, setAuthStatus] = useState<AuthStatus>({
    initialized: true,
    authenticated: false,
  });

  const [activeTab, setActiveTab] = useState<TabKey>('dashboard');
  const [config, setConfig] = useState<SanitizedConfig | null>(null);
  const [status, setStatus] = useState<SniperStatus>(INITIAL_SNIPER_STATUS);
  const [rateStatus, setRateStatus] = useState<OciRateStatus | null>(null);
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [sseState, setSseState] = useState<SseState>('disconnected');
  const [preflight, setPreflight] = useState<PreflightResult | null>(null);
  const [busyAction, setBusyAction] = useState<BusyAction>(null);
  const [activatingPresetId, setActivatingPresetId] = useState<string | null>(
    null
  );
  const [runningPresetDirty, setRunningPresetDirty] = useState(false);
  const [createNewSignal, setCreateNewSignal] = useState(0);
  const [nowMs, setNowMs] = useState(() => Date.now());

  const [passwordModalOpen, setPasswordModalOpen] = useState(false);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const sseRef = useRef<EventSource | null>(null);

  const isRunning =
    status.state === 'running' || status.state === 'cooling_429';

  const isGlobal429Active = useMemo(() => {
    if (!rateStatus?.global_429_until) return false;
    const untilMs = Date.parse(rateStatus.global_429_until);
    return !Number.isNaN(untilMs) && untilMs > nowMs;
  }, [rateStatus?.global_429_until, nowMs]);

  const probeBlockedBy429 =
    isGlobal429Active || status.state === 'cooling_429';

  const presets = useMemo(() => config?.presets ?? [], [config]);
  const activePreset = useMemo<Preset | null>(() => {
    if (!config) return null;
    return (
      config.presets.find((p) => p.id === config.active_preset_id) ?? null
    );
  }, [config]);

  const runningPreset = useMemo<Preset | null>(() => {
    if (!isRunning || !config || !status.active_preset_id) return null;
    return (
      config.presets.find((p) => p.id === status.active_preset_id) ?? null
    );
  }, [config, isRunning, status.active_preset_id]);

  // While sniping is active, Hero displays the actually running preset so switching
  // selection in the sidebar never misleads or interrupts the running job.
  const heroPreset = isRunning && runningPreset ? runningPreset : activePreset;
  const hasDifferentSelected =
    isRunning &&
    Boolean(activePreset) &&
    Boolean(status.active_preset_id) &&
    activePreset!.id !== status.active_preset_id;

  useEffect(() => {
    if (!isRunning) {
      setRunningPresetDirty(false);
    }
  }, [isRunning]);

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

  // 1-second ticker while running or during global 429 cooldown
  useEffect(() => {
    if (!isRunning && !isGlobal429Active) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [isRunning, isGlobal429Active]);

  const refreshRateStatus = useCallback(async () => {
    try {
      const rs = await api.getRateStatus();
      setRateStatus(rs);
    } catch {
      // keep previous rate status on transient errors
    }
  }, []);

  const refreshConfig = useCallback(async () => {
    try {
      const cfg = await api.getConfig();
      setConfig(normalizeConfig(cfg));
      void refreshRateStatus();
    } catch (err) {
      pushToast(
        'error',
        '加载配置失败',
        err instanceof Error ? err.message : undefined
      );
    }
  }, [pushToast, refreshRateStatus]);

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
        const [cfg, st, recent, rs] = await Promise.all([
          api.getConfig(),
          api.getSniperStatus(),
          api.getRecentLogs(200),
          api.getRateStatus().catch(() => null),
        ]);
        if (cancelled) return;
        setConfig(normalizeConfig(cfg));
        setStatus(st);
        setLogs(recent.entries ?? []);
        if (rs) setRateStatus(rs);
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

    const rateTimer = window.setInterval(() => {
      if (!cancelled) {
        void refreshRateStatus();
      }
    }, 15000);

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
          void refreshRateStatus();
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
      window.clearInterval(rateTimer);
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
      }
      sseRef.current?.close();
      sseRef.current = null;
    };
  }, [authStatus.authenticated, pushToast, refreshRateStatus]);

  const handleSelectPreset = useCallback(
    async (preset: Preset) => {
      if (preset.id === config?.active_preset_id) {
        setActiveTab('presets');
        return;
      }
      if (activatingPresetId) return;

      setActivatingPresetId(preset.id);
      try {
        await api.activatePreset(preset.id);
        await refreshConfig();
        if (isRunning && status.active_preset_id && preset.id !== status.active_preset_id) {
          pushToast(
            'info',
            `已选中方案「${preset.name}」`,
            `后台原任务不受影响，仍在抢「${runningPreset?.name || status.active_preset_name || '原方案'}」`
          );
        } else {
          pushToast('success', `已选中方案「${preset.name}」`);
        }
      } catch (err) {
        pushToast(
          'error',
          '切换方案失败',
          err instanceof Error ? err.message : undefined
        );
      } finally {
        setActivatingPresetId(null);
      }
    },
    [
      activatingPresetId,
      config?.active_preset_id,
      isRunning,
      pushToast,
      refreshConfig,
      runningPreset?.name,
      status.active_preset_id,
      status.active_preset_name,
    ]
  );

  const handleAddPreset = useCallback(() => {
    setCreateNewSignal((n) => n + 1);
    setActiveTab('presets');
  }, []);

  const handleStart = useCallback(async () => {
    setBusyAction('start');
    try {
      const next = await api.startSniper();
      setStatus(next);
      setRunningPresetDirty(false);
      pushToast(
        'success',
        '抢机引擎已启动',
        activePreset ? `当前方案：${activePreset.name}` : undefined
      );
    } catch (err) {
      pushToast(
        'error',
        '启动抢机失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyAction(null);
      void refreshRateStatus();
    }
  }, [activePreset, pushToast, refreshRateStatus]);

  const handleRestart = useCallback(async () => {
    setBusyAction('restart');
    try {
      const next = await api.restartSniper();
      setStatus(next);
      setRunningPresetDirty(false);
      pushToast(
        'success',
        '已按当前选中方案重启抢机',
        activePreset ? `当前运行：${activePreset.name}` : undefined
      );
    } catch (err) {
      pushToast(
        'error',
        '切换/重启失败（原任务未被打断）',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyAction(null);
      void refreshRateStatus();
    }
  }, [activePreset, pushToast, refreshRateStatus]);

  const handleStop = useCallback(async () => {
    setBusyAction('stop');
    try {
      const next = await api.stopSniper();
      setStatus(next);
      setRunningPresetDirty(false);
      pushToast('info', '已停止抢机任务');
    } catch (err) {
      pushToast(
        'error',
        '停止抢机失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyAction(null);
      void refreshRateStatus();
    }
  }, [pushToast, refreshRateStatus]);

  const handleProbe = useCallback(async () => {
    setBusyAction('probe');
    try {
      const next = await api.probeSniper();
      setStatus(next);
      if (next.state === 'succeeded') {
        pushToast('success', '单次探测成功', '实例已创建，请在概览中查看详情');
      } else {
        pushToast('info', '已执行单次探测', '详细输出请查看实时运行日志');
      }
    } catch (err) {
      pushToast(
        'error',
        '执行单次探测失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyAction(null);
      void refreshRateStatus();
    }
  }, [pushToast, refreshRateStatus]);

  const handlePreflight = useCallback(async () => {
    setBusyAction('preflight');
    try {
      const res = await api.preflight();
      setPreflight(res);
      setActiveTab('dashboard');
      if (res.passed) {
        pushToast(
          'success',
          '配置预检通过',
          `共 ${res.checks.length} 项检查全部就绪`
        );
      } else {
        const failedCount = res.checks.filter((c) => !c.passed).length;
        pushToast(
          'warning',
          '预检发现待修复项',
          `有 ${failedCount} 项检查未通过，请在概览页查看详情`
        );
      }
    } catch (err) {
      pushToast(
        'error',
        '执行预检失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyAction(null);
      void refreshRateStatus();
    }
  }, [pushToast, refreshRateStatus]);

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
      setRateStatus(null);
      setLogs([]);
      setPreflight(null);
      setStatus(INITIAL_SNIPER_STATUS);
      setAuthStatus({ initialized: true, authenticated: false });
      pushToast('info', '已退出登录');
    }
  };

  if (authLoading) {
    return (
      <div className="aurora-canvas flex items-center justify-center px-4 text-slate-700 dark:text-slate-200">
        <div className="glass-pill gap-3 px-5 py-3 text-sm font-medium">
          <Loader2 className="h-4 w-4 animate-spin text-indigo-500 dark:text-indigo-400" />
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
          themeMode={themeMode}
          onThemeChange={setThemeMode}
        />
      </>
    );
  }

  // Computed Hero Pipeline & Spec state
  const headerPill = getHeaderPillMeta(status.state);
  const pipelineBadge = getPipelineBadgeMeta(status.state);
  const summaryMeta = getSummaryMeta(status.state);
  const SummaryIcon = summaryMeta.icon;

  const ociReady = Boolean(
    config?.oci.has_private_key && config?.oci.tenancy_ocid
  );
  const isHeroUpgrade = heroPreset?.mode === 'upgrade';
  const presetReady = Boolean(
    heroPreset &&
      (isHeroUpgrade
        ? Boolean(
            heroPreset.target_instance_id &&
              heroPreset.ocpus > 0 &&
              heroPreset.memory_in_gbs > 0
          )
        : Boolean(
            heroPreset.subnet_id &&
              heroPreset.image_id &&
              (heroPreset.availability_domains?.length ?? 0) > 0
          ))
  );
  const instanceReady =
    status.state === 'succeeded' || Boolean(status.result);

  type StepStatus = 'done' | 'active' | 'pending';
  const pipelineSteps: Array<{ label: string; state: StepStatus }> = [
    { label: 'OCI 凭据', state: ociReady ? 'done' : 'pending' },
    { label: '方案配置', state: presetReady ? 'done' : 'pending' },
    {
      label: '探测循环',
      state:
        status.state === 'succeeded'
          ? 'done'
          : isRunning
            ? 'active'
            : 'pending',
    },
    { label: '实例就绪', state: instanceReady ? 'done' : 'pending' },
  ];

  const elapsedText = status.started_at
    ? formatElapsedFromIso(status.started_at, nowMs)
    : '00:00:00';

  const sseLabel =
    sseState === 'connected'
      ? isRunning && status.next_attempt_at
        ? `实时 · 下次 ${formatCountdownMs(status.next_attempt_at, nowMs)}`
        : `实时 · ${pipelineBadge.label}`
      : sseState === 'connecting'
        ? '重连中...'
        : '连接断开';

  const sseDotClass =
    sseState === 'connected'
      ? 'bg-emerald-500 dark:bg-emerald-400'
      : sseState === 'connecting'
        ? 'bg-amber-500 dark:bg-amber-400'
        : 'bg-rose-500 dark:bg-rose-400';

  const adCount = heroPreset?.availability_domains?.length ?? 0;
  const telegramEnabled = Boolean(config?.notify.telegram.enabled);
  const wecomEnabled = Boolean(config?.notify.wecom.enabled);
  const assignPublicIp = Boolean(heroPreset?.assign_public_ip);
  const assignIpv6Ip = Boolean(heroPreset?.assign_ipv6_ip);

  const pipelineHeadline =
    status.state === 'succeeded' || status.result
      ? status.result?.public_ip
        ? `实例已就绪 · ${status.result.public_ip}`
        : '实例创建成功'
      : status.state === 'running'
        ? '自动探测运行中'
        : status.state === 'cooling_429'
          ? '触发限流 · 冷却退避中'
          : status.state === 'stopped_error'
            ? '任务已异常止损'
            : status.state === 'stopped_timeout'
              ? '已达定时上限'
              : ociReady && presetReady
                ? '配置完备 · 随时开抢'
                : !ociReady
                  ? '待配置 OCI 凭据'
                  : '待完善方案网络与镜像';

  return (
    <div className="aurora-canvas pb-12 text-slate-800 dark:text-slate-100">
      <ToastContainer toasts={toasts} onDismiss={dismissToast} />
      <ChangePasswordModal
        open={passwordModalOpen}
        onClose={() => setPasswordModalOpen(false)}
        onToast={pushToast}
      />

      {/* Top Minimal Floating Header */}
      <header className="mx-auto flex h-16 max-w-[1180px] items-center justify-between px-4 sm:px-6">
        {/* Brand Mark */}
        <button
          type="button"
          onClick={() => setActiveTab('dashboard')}
          className="group flex items-center gap-2.5 focus:outline-none"
        >
          <img
            src="/favicon.svg"
            alt="OCI Sniper"
            className="h-8 w-8 drop-shadow-[0_4px_10px_rgba(79,70,229,0.28)] transition-transform duration-200 group-hover:scale-[1.06]"
          />
          <span className="text-lg font-bold tracking-tight text-slate-900 dark:text-white">
            OCI Sniper
          </span>
        </button>

        {/* Header Right Controls */}
        <div className="flex items-center gap-2">
          <button
            type="button"
            onClick={() => setActiveTab('dashboard')}
            className={`glass-pill gap-1.5 px-3 py-1.5 text-xs font-medium ${headerPill.pillTint}`}
            title="前往总控概览"
          >
            <span className="relative flex h-2 w-2">
              {headerPill.pulse && (
                <span
                  className={`absolute inline-flex h-full w-full animate-ping rounded-full opacity-75 ${headerPill.dotClass}`}
                />
              )}
              <span
                className={`relative inline-flex h-2 w-2 rounded-full ${headerPill.dotClass}`}
              />
            </span>
            <span>{headerPill.label}</span>
            <ChevronRight className="h-3.5 w-3.5 opacity-60" />
          </button>

          <button
            type="button"
            onClick={() => setPasswordModalOpen(true)}
            className="glass-pill h-9 w-9 justify-center text-slate-600 hover:bg-white hover:text-indigo-600 dark:text-slate-300 dark:hover:bg-slate-800/80 dark:hover:text-indigo-300"
            title="修改管理员密码"
            aria-label="修改管理员密码"
          >
            <KeyRound className="h-4 w-4" />
          </button>

          <button
            type="button"
            onClick={handleLogout}
            className="glass-pill h-9 w-9 justify-center text-slate-600 hover:bg-white hover:text-rose-600 dark:text-slate-300 dark:hover:bg-slate-800/80 dark:hover:text-rose-300"
            title="退出登录"
            aria-label="退出登录"
          >
            <LogOut className="h-4 w-4" />
          </button>

          <ThemeToggle mode={themeMode} onChange={setThemeMode} />
        </div>
      </header>

      {/* Two-Column Asymmetric Workspace */}
      <div className="mx-auto grid max-w-[1180px] grid-cols-1 gap-5 px-4 pt-2 sm:px-6 lg:grid-cols-[232px_minmax(0,1fr)]">
        {/* Left Narrow Column: My Presets */}
        <aside className="space-y-2.5">
          <div className="flex items-center justify-between px-1.5">
            <span className="text-xs font-semibold tracking-wide text-slate-700 dark:text-slate-200">
              我的方案
            </span>
            <span className="font-mono text-xs text-slate-400 dark:text-slate-500">
              {presets.length}
            </span>
          </div>

          {presets.length === 0 ? (
            <div className="glass-card-sm p-4 text-center text-xs text-slate-500 dark:text-slate-400">
              暂无配置方案，点击下方按钮新建
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-1">
              {presets.map((preset) => {
                const isSelected = preset.id === config?.active_preset_id;
                const isPresetRunning =
                  isRunning && status.active_preset_id === preset.id;
                const isActivating = activatingPresetId === preset.id;
                return (
                  <button
                    key={preset.id}
                    type="button"
                    onClick={() => void handleSelectPreset(preset)}
                    disabled={Boolean(activatingPresetId)}
                    className={`glass-card-sm group flex w-full items-center gap-2.5 p-3 text-left ${
                      isSelected
                        ? 'border-indigo-200/80 bg-indigo-100/70 dark:border-indigo-400/35 dark:bg-indigo-500/20'
                        : isPresetRunning
                          ? 'border-emerald-300/80 bg-emerald-50/70 dark:border-emerald-400/30 dark:bg-emerald-500/[0.12]'
                          : 'hover:border-white hover:bg-white/90 dark:hover:border-white/20 dark:hover:bg-slate-900/75'
                    }`}
                  >
                    <div
                      className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-xl transition-colors ${
                        isPresetRunning
                          ? 'bg-emerald-500/15 text-emerald-600 dark:bg-emerald-400/20 dark:text-emerald-300'
                          : isSelected
                            ? 'bg-indigo-500/15 text-indigo-600 dark:bg-indigo-400/20 dark:text-indigo-200'
                            : 'bg-indigo-500/10 text-indigo-500 group-hover:bg-indigo-500/15 dark:bg-indigo-400/10 dark:text-indigo-300'
                      }`}
                    >
                      <Server className="h-4 w-4" />
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-[13px] font-semibold text-slate-900 dark:text-white">
                        {preset.name}
                      </div>
                      <div className="truncate text-[11px] text-slate-500 dark:text-slate-400">
                        {preset.region || 'ap-tokyo-1'} ·{' '}
                        {preset.mode === 'upgrade' ? '升配 ' : ''}
                        {preset.ocpus}C {preset.memory_in_gbs}G
                      </div>
                      {(isActivating || isPresetRunning || isSelected) && (
                        <div className="mt-1 flex items-center gap-1.5 text-[11px]">
                          {isActivating ? (
                            <>
                              <Loader2 className="h-3 w-3 animate-spin text-indigo-500 dark:text-indigo-300" />
                              <span className="text-indigo-600 dark:text-indigo-300">
                                切换中...
                              </span>
                            </>
                          ) : isPresetRunning ? (
                            <>
                              <span
                                className={`h-1.5 w-1.5 rounded-full animate-pulse ${
                                  status.state === 'cooling_429'
                                    ? 'bg-amber-500 dark:bg-amber-400'
                                    : 'bg-emerald-500 dark:bg-emerald-400'
                                }`}
                              />
                              <span
                                className={`font-medium ${
                                  status.state === 'cooling_429'
                                    ? 'text-amber-700 dark:text-amber-300'
                                    : 'text-emerald-700 dark:text-emerald-300'
                                }`}
                              >
                                {status.state === 'cooling_429'
                                  ? '429 冷却中'
                                  : '抢机中'}
                              </span>
                            </>
                          ) : (
                            <>
                              <span className="h-1.5 w-1.5 rounded-full bg-indigo-500 dark:bg-indigo-400" />
                              <span className="font-medium text-indigo-700 dark:text-indigo-300">
                                {isRunning ? '已选中（未启动）' : '默认方案'}
                              </span>
                            </>
                          )}
                        </div>
                      )}
                    </div>
                  </button>
                );
              })}
            </div>
          )}

          <button
            type="button"
            onClick={handleAddPreset}
            className="flex w-full items-center justify-center gap-1.5 rounded-2xl border border-white/85 bg-white/80 py-2.5 text-xs font-medium text-slate-700 shadow-sm transition-all hover:bg-white active:scale-[0.99] dark:border-white/10 dark:bg-white/[0.07] dark:text-slate-200 dark:hover:bg-white/[0.12]"
          >
            <Plus className="h-3.5 w-3.5" />
            添加方案
          </button>
        </aside>

        {/* Right Main Column */}
        <main className="min-w-0 space-y-4">
          {/* Top Hero Glass Card */}
          <section className="glass-card p-5">
            {/* Hero Top Row */}
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div className="flex min-w-0 items-center gap-3">
                <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl bg-indigo-500/[0.12] text-indigo-600 ring-1 ring-indigo-500/15 dark:bg-indigo-400/15 dark:text-indigo-300 dark:ring-indigo-400/20">
                  <Cpu className="h-5 w-5" />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <h1 className="truncate text-lg font-bold tracking-tight text-slate-900 dark:text-white">
                      {heroPreset?.name || '尚未选择方案'}
                    </h1>
                    {isHeroUpgrade && (
                      <span className="shrink-0 rounded-full border border-sky-400/35 bg-sky-500/[0.12] px-2 py-0.5 text-[10px] font-semibold text-sky-700 dark:border-sky-400/30 dark:bg-sky-500/20 dark:text-sky-200">
                        原地升配
                      </span>
                    )}
                  </div>
                  <p className="truncate text-xs text-slate-500 dark:text-slate-400">
                    {heroPreset
                      ? `${heroPreset.region || config?.oci.region || '未设置区域'} · ${heroPreset.shape || 'VM.Standard.A1.Flex'} · ${heroPreset.display_name || (isHeroUpgrade ? '已有实例' : '未命名实例')}`
                      : '请选择或新建方案'}
                  </p>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2 sm:justify-end">
                <span className="inline-flex items-center gap-1.5 px-2 py-1 text-xs font-medium text-slate-600 dark:text-slate-300">
                  <span
                    className={`h-1.5 w-1.5 rounded-full ${sseDotClass}`}
                  />
                  <span>{sseLabel}</span>
                </span>

                {!isRunning ? (
                  <button
                    type="button"
                    onClick={() => void handleStart()}
                    disabled={busyAction !== null || !activePreset}
                    className="btn-primary !rounded-xl !px-3.5 !py-1.5 !text-xs"
                  >
                    {busyAction === 'start' ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Play className="h-3.5 w-3.5 fill-current" />
                    )}
                    开始抢机
                  </button>
                ) : (
                  <button
                    type="button"
                    onClick={() => void handleStop()}
                    disabled={busyAction !== null}
                    className="btn-danger !rounded-xl !px-3.5 !py-1.5 !text-xs"
                  >
                    {busyAction === 'stop' ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <Square className="h-3 w-3 fill-current" />
                    )}
                    停止抢机
                  </button>
                )}

                <button
                  type="button"
                  onClick={() => void handleProbe()}
                  disabled={
                    busyAction !== null ||
                    isRunning ||
                    !activePreset ||
                    probeBlockedBy429
                  }
                  className={`btn-secondary !rounded-xl !px-3 !py-1.5 !text-xs ${
                    probeBlockedBy429
                      ? '!border-rose-300/75 !bg-rose-50/70 !text-rose-600/80 dark:!border-rose-400/30 dark:!bg-rose-500/10 dark:!text-rose-300/80'
                      : ''
                  }`}
                  title={
                    probeBlockedBy429
                      ? 'OCI 全局 429 冷却期中，禁止手动硬冲'
                      : '执行单次即时探测'
                  }
                >
                  {busyAction === 'probe' ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Radar
                      className={`h-3.5 w-3.5 ${
                        probeBlockedBy429
                          ? 'text-rose-500 dark:text-rose-400'
                          : 'text-indigo-500 dark:text-indigo-400'
                      }`}
                    />
                  )}
                  立即探测
                </button>

                <button
                  type="button"
                  onClick={() => void handlePreflight()}
                  disabled={busyAction !== null}
                  className="btn-secondary !rounded-xl !px-3 !py-1.5 !text-xs"
                  title="检查凭据与方案配置完整性"
                >
                  {busyAction === 'preflight' ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <ShieldCheck className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                  )}
                  预检
                </button>
              </div>
            </div>

            {/* Explicit Switch / Apply Notice Bar (never auto-interrupts running job) */}
            {(hasDifferentSelected || (isRunning && runningPresetDirty)) && (
              <div className="mt-3.5 flex flex-wrap items-center justify-between gap-2.5 rounded-2xl border border-indigo-200/80 bg-indigo-50/75 px-3.5 py-2.5 text-xs text-indigo-900 dark:border-indigo-400/25 dark:bg-indigo-500/[0.12] dark:text-indigo-100">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="h-2 w-2 shrink-0 rounded-full bg-indigo-500 dark:bg-indigo-400" />
                  <span className="truncate">
                    {hasDifferentSelected
                      ? `后台仍在抢「${runningPreset?.name || status.active_preset_name}」，当前仅选中「${activePreset?.name}」（未打断原任务）`
                      : '当前运行中的方案配置已保存，现有任务仍按旧参数运行'}
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => void handleRestart()}
                  disabled={busyAction !== null}
                  className="btn-primary !rounded-xl !px-3 !py-1 !text-[11px]"
                >
                  {busyAction === 'restart' ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <RefreshCw className="h-3 w-3" />
                  )}
                  {hasDifferentSelected
                    ? `改抢「${activePreset?.name}」`
                    : '应用新配置并重启'}
                </button>
              </div>
            )}

            {/* Hero Inner 2-Column Insets */}
            <div className="mt-4 grid grid-cols-1 gap-3.5 lg:grid-cols-12">
              {/* Left Inset: Pipeline */}
              <div className="glass-inset flex flex-col justify-between p-4 lg:col-span-7">
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 text-xs font-medium text-slate-600 dark:text-slate-300">
                      <Activity className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                      <span>抢机流水线</span>
                    </div>
                    <span
                      className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${pipelineBadge.className}`}
                    >
                      {pipelineBadge.showCheck && (
                        <Check className="h-3 w-3 stroke-[2.5]" />
                      )}
                      {pipelineBadge.label}
                    </span>
                  </div>

                  <div className="mt-3">
                    <div className="truncate text-xl font-bold tracking-tight text-slate-900 dark:text-white">
                      {pipelineHeadline}
                    </div>
                    <p className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                      已运行 <span className="font-mono">{elapsedText}</span> ·
                      累计尝试{' '}
                      <span className="font-mono">{status.attempts}</span> 次 ·
                      容量不足{' '}
                      <span className="font-mono">
                        {status.capacity_errors}
                      </span>{' '}
                      次
                    </p>
                  </div>

                  {/* 4-Step Horizontal Stepper */}
                  <div className="mt-5 px-1">
                    <div className="flex items-center">
                      {pipelineSteps.map((step, idx) => {
                        const isDone = step.state === 'done';
                        const isStepActive = step.state === 'active';
                        const nextConnected = idx < pipelineSteps.length - 1;
                        return (
                          <div
                            key={step.label}
                            className={`flex items-center ${
                              nextConnected ? 'flex-1' : ''
                            }`}
                          >
                            <div className="relative flex flex-col items-center">
                              <div
                                className={`flex h-6 w-6 items-center justify-center rounded-full transition-all ${
                                  isDone
                                    ? 'bg-emerald-500 text-white shadow-[0_2px_8px_rgba(16,185,129,0.35)]'
                                    : isStepActive
                                      ? status.state === 'cooling_429'
                                        ? 'bg-amber-500 text-white ring-4 ring-amber-500/20'
                                        : 'bg-indigo-500 text-white ring-4 ring-indigo-500/20'
                                      : 'border border-slate-300/90 bg-white/85 text-slate-400 dark:border-white/15 dark:bg-white/[0.07] dark:text-slate-500'
                                }`}
                              >
                                {isDone ? (
                                  <Check className="h-3.5 w-3.5 stroke-[2.6]" />
                                ) : isStepActive ? (
                                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                                ) : (
                                  <span className="h-1.5 w-1.5 rounded-full bg-current" />
                                )}
                              </div>
                            </div>
                            {nextConnected && (
                              <div
                                className={`mx-1.5 h-[1.5px] flex-1 rounded-full transition-colors ${
                                  isDone
                                    ? 'bg-emerald-400/75 dark:bg-emerald-400/50'
                                    : 'bg-slate-300/75 dark:bg-white/10'
                                }`}
                              />
                            )}
                          </div>
                        );
                      })}
                    </div>
                    <div className="mt-2 grid grid-cols-4 gap-1 text-center text-[11px]">
                      {pipelineSteps.map((step) => (
                        <span
                          key={step.label}
                          className={`truncate ${
                            step.state === 'done'
                              ? 'font-medium text-slate-700 dark:text-slate-200'
                              : step.state === 'active'
                                ? 'font-medium text-indigo-600 dark:text-indigo-300'
                                : 'text-slate-400 dark:text-slate-500'
                          }`}
                        >
                          {step.label}
                        </span>
                      ))}
                    </div>
                  </div>
                </div>

                {/* Bottom 3 Compact Capability Pills */}
                <div className="mt-4 grid grid-cols-1 gap-2 sm:grid-cols-3">
                  <div className="flex items-center justify-center gap-1.5 rounded-full border border-white/80 bg-white/75 px-2.5 py-1.5 text-[11px] shadow-[inset_0_1px_0_rgba(255,255,255,0.9)] dark:border-white/[0.08] dark:bg-white/[0.05] dark:shadow-none">
                    <Send
                      className={`h-3 w-3 shrink-0 ${
                        telegramEnabled
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-slate-400 dark:text-slate-500'
                      }`}
                    />
                    <span className="text-slate-500 dark:text-slate-400">
                      Telegram
                    </span>
                    <span
                      className={`font-semibold ${
                        telegramEnabled
                          ? 'text-slate-800 dark:text-slate-100'
                          : 'text-slate-400 dark:text-slate-500'
                      }`}
                    >
                      {telegramEnabled ? '已启用' : '未启用'}
                    </span>
                  </div>

                  <div className="flex items-center justify-center gap-1.5 rounded-full border border-white/80 bg-white/75 px-2.5 py-1.5 text-[11px] shadow-[inset_0_1px_0_rgba(255,255,255,0.9)] dark:border-white/[0.08] dark:bg-white/[0.05] dark:shadow-none">
                    <MessageSquare
                      className={`h-3 w-3 shrink-0 ${
                        wecomEnabled
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-slate-400 dark:text-slate-500'
                      }`}
                    />
                    <span className="text-slate-500 dark:text-slate-400">
                      企业微信
                    </span>
                    <span
                      className={`font-semibold ${
                        wecomEnabled
                          ? 'text-slate-800 dark:text-slate-100'
                          : 'text-slate-400 dark:text-slate-500'
                      }`}
                    >
                      {wecomEnabled ? '已启用' : '未启用'}
                    </span>
                  </div>

                  <div className="flex items-center justify-center gap-1.5 rounded-full border border-white/80 bg-white/75 px-2.5 py-1.5 text-[11px] shadow-[inset_0_1px_0_rgba(255,255,255,0.9)] dark:border-white/[0.08] dark:bg-white/[0.05] dark:shadow-none">
                    <Globe
                      className={`h-3 w-3 shrink-0 ${
                        assignPublicIp || assignIpv6Ip
                          ? 'text-indigo-600 dark:text-indigo-400'
                          : 'text-slate-400 dark:text-slate-500'
                      }`}
                    />
                    {assignIpv6Ip && assignPublicIp ? (
                      <span className="font-semibold text-slate-800 dark:text-slate-100">
                        公网 IPv4 + IPv6
                      </span>
                    ) : assignIpv6Ip ? (
                      <span className="font-semibold text-slate-800 dark:text-slate-100">
                        仅 IPv6
                      </span>
                    ) : (
                      <>
                        <span className="text-slate-500 dark:text-slate-400">
                          公网 IP
                        </span>
                        <span
                          className={`font-semibold ${
                            assignPublicIp
                              ? 'text-slate-800 dark:text-slate-100'
                              : 'text-slate-500 dark:text-slate-400'
                          }`}
                        >
                          {assignPublicIp ? '自动分配' : '仅内网'}
                        </span>
                      </>
                    )}
                  </div>
                </div>
              </div>

              {/* Right Inset: Specs & Cadence */}
              <div className="glass-inset flex flex-col justify-between p-4 lg:col-span-5">
                <div>
                  <div className="flex items-center gap-1.5 text-xs font-medium text-slate-600 dark:text-slate-300">
                    <Sliders className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                    <span>规格与节奏</span>
                  </div>

                  <div className="mt-3 flex items-start gap-3">
                    <div
                      className={`mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl border border-white/80 bg-white/80 shadow-sm dark:border-white/[0.09] dark:bg-white/[0.06] ${summaryMeta.iconClass}`}
                    >
                      <SummaryIcon className="h-4 w-4" />
                    </div>
                    <div className="min-w-0">
                      <div className="text-sm font-bold text-slate-900 dark:text-white">
                        {summaryMeta.title}
                      </div>
                      <p className="mt-0.5 text-[11px] leading-relaxed text-slate-500 dark:text-slate-400">
                        {summaryMeta.desc}
                      </p>
                    </div>
                  </div>
                </div>

                <dl className="mt-4 space-y-2 border-t border-slate-200/75 pt-3 text-xs dark:border-white/[0.07]">
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-slate-500 dark:text-slate-400">
                      目标规格
                    </dt>
                    <dd className="font-mono font-medium text-slate-800 dark:text-slate-100">
                      {heroPreset
                        ? isHeroUpgrade
                          ? `${heroPreset.ocpus} OCPU / ${heroPreset.memory_in_gbs} GB`
                          : `${heroPreset.ocpus} OCPU / ${heroPreset.memory_in_gbs} GB / ${heroPreset.boot_volume_size_in_gbs} GB`
                        : '未配置'}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-slate-500 dark:text-slate-400">
                      探测间隔
                    </dt>
                    <dd className="font-mono font-medium text-slate-800 dark:text-slate-100">
                      {heroPreset
                        ? `${heroPreset.retry.min_interval_sec}~${heroPreset.retry.max_interval_sec} 秒`
                        : '—'}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-slate-500 dark:text-slate-400">
                      429 冷却
                    </dt>
                    <dd className="font-mono font-medium text-slate-800 dark:text-slate-100">
                      {status.rate_limit_hits} 次
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <dt className="text-slate-500 dark:text-slate-400">
                      {isHeroUpgrade ? '任务模式' : '可用域 AD'}
                    </dt>
                    <dd className="font-medium text-slate-800 dark:text-slate-100">
                      {isHeroUpgrade
                        ? heroPreset?.target_instance_id
                          ? '原地升配已有实例'
                          : '未选目标实例'
                        : adCount > 0
                          ? `${adCount} 个已选`
                          : '未配置'}
                    </dd>
                  </div>
                </dl>
              </div>
            </div>
          </section>

          {/* Full-Width Frosted Segmented Tab Bar */}
          <div role="tablist" aria-label="功能分区" className="glass-segment-track">
            {SEGMENT_TABS.map((tab) => {
              const Icon = tab.icon;
              const active = activeTab === tab.key;
              return (
                <button
                  key={tab.key}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  onClick={() => setActiveTab(tab.key)}
                  className={`glass-segment-btn inline-flex items-center justify-center gap-1.5 ${
                    active ? 'glass-segment-btn-active' : ''
                  }`}
                >
                  <Icon
                    className={`h-3.5 w-3.5 shrink-0 ${
                      active
                        ? 'text-indigo-600 dark:text-indigo-300'
                        : 'opacity-70'
                    }`}
                  />
                  <span>{tab.label}</span>
                </button>
              );
            })}
          </div>

          {/* Tab Page Content */}
          <div>
            {activeTab === 'dashboard' && (
              <DashboardPage
                config={config}
                status={status}
                rateStatus={rateStatus}
                logs={logs}
                sseState={sseState}
                preflight={preflight}
                busyAction={busyAction}
                onPreflight={handlePreflight}
                onDismissPreflight={() => setPreflight(null)}
                onClearLogs={handleClearLogs}
                onToast={pushToast}
                onNavigateTab={setActiveTab}
              />
            )}
            {activeTab === 'presets' && (
              <PresetsPage
                config={config}
                createNewSignal={createNewSignal}
                runningPresetId={isRunning ? status.active_preset_id : ''}
                runningPresetDirty={runningPresetDirty}
                restartingSniper={busyAction === 'restart'}
                onPresetSavedAffectsRunning={() => setRunningPresetDirty(true)}
                onRestartSniper={handleRestart}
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
          </div>
        </main>
      </div>
    </div>
  );
}
