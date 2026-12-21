import { useEffect, useMemo, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  Check,
  CheckCircle2,
  Clock,
  Copy,
  Gauge,
  KeyRound,
  Loader2,
  RefreshCw,
  Server,
  ServerCrash,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Sliders,
  Sparkles,
  Terminal,
  X,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  LogEntry,
  OciRateStatus,
  PreflightResult,
  SanitizedConfig,
  SniperStatus,
} from '../types/api';
import { LogTerminal, type SseState } from '../components/LogTerminal';
import type { ToastKind } from '../components/Toast';
import {
  copyToClipboard,
  formatCountdownMs,
  formatDateTime,
  formatElapsedFromIso,
  formatFriendlyNotice,
} from '../utils/format';

export interface DashboardPageProps {
  config: SanitizedConfig | null;
  status: SniperStatus;
  rateStatus: OciRateStatus | null;
  logs: LogEntry[];
  sseState: SseState;
  preflight: PreflightResult | null;
  busyAction: string | null;
  onPreflight: () => Promise<void>;
  onDismissPreflight: () => void;
  onClearLogs: () => Promise<void>;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
  onNavigateTab: (tab: 'dashboard' | 'presets' | 'account' | 'notify') => void;
}

const RATE_CATEGORIES: Array<{ key: string; label: string }> = [
  { key: 'launch', label: '下单 (launch)' },
  { key: 'instance_check', label: '查实例 (instance_check)' },
  { key: 'discover', label: '资源探测 (discover)' },
  { key: 'preflight', label: '预检 (preflight)' },
  { key: 'test', label: '测试 (test)' },
  { key: 'ip_wait', label: '查 IP (ip_wait)' },
];

export function DashboardPage({
  config,
  status,
  rateStatus,
  logs,
  sseState,
  preflight,
  busyAction,
  onPreflight,
  onDismissPreflight,
  onClearLogs,
  onToast,
  onNavigateTab,
}: DashboardPageProps) {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  useEffect(() => {
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const isRunning =
    status.state === 'running' || status.state === 'cooling_429';

  const presets = config?.presets ?? [];

  const activePreset = useMemo(() => {
    if (!config) return null;
    const list = config.presets ?? [];
    if (isRunning && status.active_preset_id) {
      return (
        list.find((p) => p.id === status.active_preset_id) ??
        list.find((p) => p.id === config.active_preset_id) ??
        null
      );
    }
    return (
      list.find((p) => p.id === config.active_preset_id) ??
      list.find((p) => p.id === status.active_preset_id) ??
      null
    );
  }, [config, isRunning, status.active_preset_id]);

  const friendlyNotice = useMemo(
    () => formatFriendlyNotice(status.last_error),
    [status.last_error]
  );

  const availabilityDomains = activePreset?.availability_domains ?? [];
  const preflightChecks = preflight?.checks ?? [];
  const safeLogs = logs ?? [];

  const elapsedDisplay = useMemo(() => {
    if (!status.started_at) return '00:00:00';
    if (isRunning) return formatElapsedFromIso(status.started_at, nowMs);
    if (status.last_attempt_at) {
      const endMs = Date.parse(status.last_attempt_at);
      if (!Number.isNaN(endMs)) {
        return formatElapsedFromIso(status.started_at, endMs);
      }
    }
    return formatElapsedFromIso(status.started_at, nowMs);
  }, [status.started_at, status.last_attempt_at, isRunning, nowMs]);

  const nextCountdown = useMemo(() => {
    if (!isRunning || !status.next_attempt_at) return null;
    return formatCountdownMs(status.next_attempt_at, nowMs);
  }, [isRunning, status.next_attempt_at, nowMs]);

  const hasOciCredentials = Boolean(
    config?.oci?.user_ocid &&
      config?.oci?.tenancy_ocid &&
      config?.oci?.fingerprint &&
      config?.oci?.has_private_key
  );

  const isUpgradePreset = activePreset?.mode === 'upgrade';
  const hasTargetInstance = Boolean(activePreset?.target_instance_id);
  const hasSubnet = Boolean(activePreset?.subnet_id);
  const hasImage = Boolean(activePreset?.image_id);
  const hasAds = availabilityDomains.length > 0;
  const presetIncomplete =
    !activePreset ||
    (isUpgradePreset ? !hasTargetInstance : !hasSubnet || !hasImage || !hasAds);

  // Global OCI API Rate Guard computed state
  const global429UntilMs = rateStatus?.global_429_until
    ? Date.parse(rateStatus.global_429_until)
    : Number.NaN;
  const isGlobal429Active =
    !Number.isNaN(global429UntilMs) && global429UntilMs > nowMs;
  const global429Countdown = isGlobal429Active
    ? formatCountdownMs(rateStatus?.global_429_until, nowMs)
    : null;

  const reqLastHour = rateStatus?.requests_last_hour ?? 0;
  const maxReqPerHour =
    rateStatus?.max_requests_per_hour ??
    config?.rate_limit?.max_requests_per_hour ??
    0;
  const reqToday = rateStatus?.requests_today ?? 0;
  const minGapMs =
    rateStatus?.min_request_gap_ms ??
    config?.rate_limit?.min_request_gap_ms ??
    1500;
  const budgetRatio =
    maxReqPerHour > 0 ? Math.min(1, reqLastHour / maxReqPerHour) : 0;
  const budgetPercent = Math.round(budgetRatio * 100);

  const rateGuardBadge = useMemo(() => {
    if (isGlobal429Active || status.state === 'cooling_429') {
      return {
        label: '全局 429 冷却中',
        dot: 'bg-rose-500 animate-pulse',
        cls: 'border-rose-300/75 bg-rose-500/[0.12] text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-300',
        barCls: 'from-rose-500 to-pink-500',
      };
    }
    if (maxReqPerHour > 0 && budgetRatio >= 0.75) {
      return {
        label: '接近上限',
        dot: 'bg-amber-500 animate-pulse',
        cls: 'border-amber-300/75 bg-amber-500/[0.12] text-amber-700 dark:border-amber-400/30 dark:bg-amber-500/15 dark:text-amber-300',
        barCls: 'from-amber-500 to-orange-400',
      };
    }
    return {
      label: '预算充足',
      dot: 'bg-emerald-500',
      cls: 'border-emerald-300/75 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300',
      barCls: 'from-emerald-500 to-teal-400',
    };
  }, [isGlobal429Active, status.state, maxReqPerHour, budgetRatio]);

  const handleCopy = async (key: string, text: string, label: string) => {
    const ok = await copyToClipboard(text);
    if (ok) {
      setCopiedKey(key);
      onToast('success', `已复制${label}`);
      window.setTimeout(() => {
        setCopiedKey((prev) => (prev === key ? null : prev));
      }, 2000);
    } else {
      onToast('error', '复制失败，请手动选中复制');
    }
  };

  const stateBadge = useMemo(() => {
    switch (status.state) {
      case 'running':
        return {
          label: '运行中',
          dot: 'bg-emerald-500 animate-pulse',
          cls: 'border-emerald-300/70 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-300',
        };
      case 'cooling_429':
        return {
          label: '429 冷却中',
          dot: 'bg-amber-500 animate-pulse',
          cls: 'border-amber-300/70 bg-amber-500/10 text-amber-700 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-300',
        };
      case 'succeeded':
        return {
          label: '已抢购成功',
          dot: 'bg-emerald-500',
          cls: 'border-emerald-300/70 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-300',
        };
      case 'stopped_error':
        return {
          label: '异常停止',
          dot: 'bg-rose-500',
          cls: 'border-rose-300/70 bg-rose-500/10 text-rose-700 dark:border-rose-400/25 dark:bg-rose-500/15 dark:text-rose-300',
        };
      case 'stopped_timeout':
        return {
          label: '超时停止',
          dot: 'bg-amber-500',
          cls: 'border-amber-300/70 bg-amber-500/10 text-amber-700 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-300',
        };
      default:
        return {
          label: '已停止',
          dot: 'bg-slate-400 dark:bg-slate-500',
          cls: 'border-slate-200/80 bg-slate-100/80 text-slate-600 dark:border-white/10 dark:bg-white/[0.06] dark:text-slate-300',
        };
    }
  }, [status.state]);

  return (
    <div className="space-y-4">
      {/* Optional Last Error Notice */}
      {friendlyNotice && status.state !== 'succeeded' && (
        <div
          role="status"
          className={`flex items-start gap-3 rounded-2xl border px-4 py-3 text-xs shadow-sm backdrop-blur-xl ${
            status.state === 'stopped_error'
              ? 'border-rose-300/80 bg-rose-50/85 text-rose-900 dark:border-rose-400/30 dark:bg-rose-500/[0.12] dark:text-rose-100'
              : 'border-amber-300/80 bg-amber-50/80 text-amber-900 dark:border-amber-400/25 dark:bg-amber-500/[0.12] dark:text-amber-100'
          }`}
        >
          <AlertTriangle
            className={`mt-0.5 h-4 w-4 shrink-0 ${
              status.state === 'stopped_error'
                ? 'text-rose-600 dark:text-rose-400'
                : 'text-amber-600 dark:text-amber-400'
            }`}
          />
          <div className="min-w-0 flex-1 break-words leading-relaxed">
            <span
              className={`font-semibold ${
                status.state === 'stopped_error'
                  ? 'text-rose-800 dark:text-rose-300'
                  : 'text-amber-800 dark:text-amber-300'
              }`}
            >
              {status.state === 'stopped_error'
                ? '异常停止原因：'
                : status.state === 'cooling_429'
                  ? '限流提示：'
                  : '当前状态提示：'}
            </span>
            {friendlyNotice}
          </div>
        </div>
      )}

      {/* Optional Preflight Check Results Card */}
      {preflight && (
        <div className="glass-card p-5">
          <div className="mb-3.5 flex items-center justify-between gap-3">
            <div className="flex flex-wrap items-center gap-2.5">
              <ShieldCheck
                className={`h-4 w-4 ${
                  preflight.passed
                    ? 'text-emerald-600 dark:text-emerald-400'
                    : 'text-rose-600 dark:text-rose-400'
                }`}
              />
              <h3 className="text-[15px] font-semibold text-slate-900 dark:text-slate-100">
                启动前预检结果
              </h3>
              <span
                className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
                  preflight.passed
                    ? 'border-emerald-300/75 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300'
                    : 'border-rose-300/75 bg-rose-500/10 text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-300'
                }`}
              >
                {preflight.passed ? (
                  <CheckCircle2 className="h-3 w-3" />
                ) : (
                  <XCircle className="h-3 w-3" />
                )}
                {preflight.passed ? '全部通过' : '存在未通过项'}
              </span>
            </div>
            <button
              type="button"
              onClick={onDismissPreflight}
              className="rounded-xl p-1.5 text-slate-400 transition-colors hover:bg-slate-200/70 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
              aria-label="关闭预检结果"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
            {preflightChecks.map((check, idx) => (
              <div
                key={`${check.name}-${idx}`}
                className={`glass-inset flex items-start gap-2.5 px-3.5 py-2.5 text-xs ${
                  check.passed
                    ? ''
                    : 'border-rose-300/80 bg-rose-50/70 dark:border-rose-400/30 dark:bg-rose-500/10'
                }`}
              >
                {check.passed ? (
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                ) : (
                  <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600 dark:text-rose-400" />
                )}
                <div className="min-w-0">
                  <div className="font-medium text-slate-800 dark:text-slate-100">
                    {check.name}
                  </div>
                  <div className="mt-0.5 break-words text-slate-500 dark:text-slate-400">
                    {check.message}
                  </div>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Two-Column Glass Cards (VoHive 2 lower-half layout) */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        {/* Left Card: 实例与连接信息 (mirrors VoHive 2 SIM 卡 card) */}
        <section className="glass-card flex flex-col justify-between p-5">
          <div>
            {/* Card Header */}
            <div className="mb-4 flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Server className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
                <h2 className="text-[15px] font-semibold text-slate-900 dark:text-slate-100">
                  实例状态
                </h2>
              </div>

              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => void onPreflight()}
                  disabled={busyAction !== null}
                  className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200/85 bg-white/80 px-2.5 py-1 text-xs font-medium text-slate-700 shadow-sm transition-all hover:border-slate-300 hover:bg-white disabled:cursor-not-allowed disabled:opacity-50 dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-slate-200 dark:hover:bg-white/[0.12]"
                >
                  {busyAction === 'preflight' ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin text-indigo-500 dark:text-indigo-400" />
                  ) : (
                    <RefreshCw className="h-3.5 w-3.5 text-slate-500 dark:text-slate-400" />
                  )}
                  刷新预检
                </button>
                <button
                  type="button"
                  onClick={() => onNavigateTab('presets')}
                  className="inline-flex items-center gap-1 rounded-xl border border-slate-200/85 bg-white/80 px-2.5 py-1 text-xs font-medium text-slate-700 shadow-sm transition-all hover:border-slate-300 hover:bg-white dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-slate-200 dark:hover:bg-white/[0.12]"
                >
                  <Sliders className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                  编辑方案
                </button>
              </div>
            </div>

            {status.result ? (
              <div className="space-y-4">
                {/* Highlighted Instance Summary Banner */}
                <div className="glass-inset flex items-center justify-between gap-3 border-emerald-200/80 bg-emerald-50/55 p-3.5 dark:border-emerald-400/20 dark:bg-emerald-500/[0.08]">
                  <div className="flex min-w-0 items-center gap-3">
                    <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl bg-emerald-500/15 text-emerald-600 dark:bg-emerald-500/20 dark:text-emerald-300">
                      <Sparkles className="h-5 w-5" />
                    </div>
                    <div className="min-w-0">
                      <div className="truncate text-sm font-semibold text-slate-900 dark:text-white">
                        {status.result.display_name}
                      </div>
                      <div className="mt-0.5 truncate text-xs text-slate-500 dark:text-slate-400">
                        {status.result.region} · {status.result.availability_domain}
                      </div>
                    </div>
                  </div>
                  <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-emerald-300/80 bg-emerald-500/15 px-2.5 py-0.5 text-[11px] font-semibold text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/20 dark:text-emerald-300">
                    <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
                    {status.result.lifecycle_state || 'RUNNING'}
                  </span>
                </div>

                {/* Clean 2-Column Copyable Key-Value Grid */}
                <div className="grid grid-cols-1 gap-x-6 gap-y-4 px-1 sm:grid-cols-2">
                  <div>
                    <div className="text-xs text-slate-500 dark:text-slate-400">
                      公网 IP
                    </div>
                    <div className="mt-1 flex items-center gap-1.5">
                      <span className="font-mono text-sm font-semibold text-emerald-700 dark:text-emerald-300">
                        {status.result.public_ip || '未分配'}
                      </span>
                      {status.result.public_ip && (
                        <button
                          type="button"
                          onClick={() =>
                            handleCopy(
                              'pubip',
                              status.result!.public_ip,
                              '公网 IP'
                            )
                          }
                          className="rounded-lg p-1 text-slate-400 transition-colors hover:bg-slate-200/70 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                          title="复制公网 IP"
                          aria-label="复制公网 IP"
                        >
                          {copiedKey === 'pubip' ? (
                            <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                          ) : (
                            <Copy className="h-3.5 w-3.5" />
                          )}
                        </button>
                      )}
                    </div>
                  </div>

                  <div>
                    <div className="text-xs text-slate-500 dark:text-slate-400">
                      内网 IP
                    </div>
                    <div className="mt-1 flex items-center gap-1.5">
                      <span className="font-mono text-sm font-medium text-slate-800 dark:text-slate-100">
                        {status.result.private_ip || '—'}
                      </span>
                      {status.result.private_ip && (
                        <button
                          type="button"
                          onClick={() =>
                            handleCopy(
                              'privip',
                              status.result!.private_ip,
                              '内网 IP'
                            )
                          }
                          className="rounded-lg p-1 text-slate-400 transition-colors hover:bg-slate-200/70 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                          title="复制内网 IP"
                          aria-label="复制内网 IP"
                        >
                          {copiedKey === 'privip' ? (
                            <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                          ) : (
                            <Copy className="h-3.5 w-3.5" />
                          )}
                        </button>
                      )}
                    </div>
                  </div>

                  {status.result.ipv6_address && (
                    <div className="min-w-0 sm:col-span-2">
                      <div className="text-xs text-slate-500 dark:text-slate-400">
                        IPv6 地址
                      </div>
                      <div className="mt-1 flex items-center gap-1.5">
                        <span
                          className="truncate font-mono text-xs font-semibold text-indigo-700 dark:text-indigo-300"
                          title={status.result.ipv6_address}
                        >
                          {status.result.ipv6_address}
                        </span>
                        <button
                          type="button"
                          onClick={() =>
                            handleCopy(
                              'ipv6',
                              status.result!.ipv6_address!,
                              'IPv6 地址'
                            )
                          }
                          className="shrink-0 rounded-lg p-1 text-slate-400 transition-colors hover:bg-slate-200/70 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                          title="复制 IPv6 地址"
                          aria-label="复制 IPv6 地址"
                        >
                          {copiedKey === 'ipv6' ? (
                            <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                          ) : (
                            <Copy className="h-3.5 w-3.5" />
                          )}
                        </button>
                      </div>
                    </div>
                  )}

                  <div className="min-w-0">
                    <div className="text-xs text-slate-500 dark:text-slate-400">
                      实例 OCID
                    </div>
                    <div className="mt-1 flex items-center gap-1.5">
                      <span
                        className="truncate font-mono text-xs font-medium text-slate-700 dark:text-slate-200"
                        title={status.result.instance_id}
                      >
                        {status.result.instance_id}
                      </span>
                      <button
                        type="button"
                        onClick={() =>
                          handleCopy(
                            'ocid',
                            status.result!.instance_id,
                            '实例 OCID'
                          )
                        }
                        className="shrink-0 rounded-lg p-1 text-slate-400 transition-colors hover:bg-slate-200/70 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
                        title="复制实例 OCID"
                        aria-label="复制实例 OCID"
                      >
                        {copiedKey === 'ocid' ? (
                          <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )}
                      </button>
                    </div>
                  </div>

                  <div>
                    <div className="text-xs text-slate-500 dark:text-slate-400">
                      实例规格
                    </div>
                    <div
                      className="mt-1 font-mono text-sm font-medium text-slate-800 dark:text-slate-100"
                      title={status.result.shape}
                    >
                      {status.result.ocpus} OCPU · {status.result.memory_in_gbs} GB
                    </div>
                  </div>
                </div>

                {/* One-click Copyable SSH Command Pill Bar */}
                {status.result.public_ip && (
                  <div className="glass-inset flex flex-wrap items-center justify-between gap-2.5 px-3.5 py-2.5">
                    <div className="flex min-w-0 items-center gap-2">
                      <Terminal className="h-3.5 w-3.5 shrink-0 text-indigo-500 dark:text-indigo-400" />
                      <code className="truncate font-mono text-xs font-medium text-slate-800 dark:text-emerald-200">
                        ssh ubuntu@{status.result.public_ip}
                      </code>
                    </div>
                    <button
                      type="button"
                      onClick={() =>
                        handleCopy(
                          'ssh',
                          `ssh ubuntu@${status.result!.public_ip}`,
                          'SSH 连接命令'
                        )
                      }
                      className="btn-emerald rounded-full px-3 py-1 text-xs"
                    >
                      {copiedKey === 'ssh' ? (
                        <Check className="h-3.5 w-3.5" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                      {copiedKey === 'ssh' ? '已复制' : '复制 SSH'}
                    </button>
                  </div>
                )}
              </div>
            ) : (
              /* Target Preset Summary (when instance not yet acquired) */
              <div className="space-y-4">
                <div className="glass-inset p-4">
                  {activePreset ? (
                    <div className="space-y-3.5">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="flex items-center gap-2">
                            <span className="truncate text-sm font-semibold text-slate-900 dark:text-white">
                              {activePreset.display_name || activePreset.name}
                            </span>
                            <span className="rounded-full border border-indigo-200/80 bg-indigo-500/10 px-2 py-0.5 font-mono text-[11px] font-medium text-indigo-700 dark:border-indigo-400/25 dark:bg-indigo-500/15 dark:text-indigo-300">
                              {activePreset.region || '未设置区域'}
                            </span>
                          </div>
                          <p className="mt-0.5 truncate text-xs text-slate-500 dark:text-slate-400">
                            {isRunning ? '当前抢机方案：' : '默认方案：'}
                            {activePreset.name}
                            {presets.length > 1
                              ? `（共 ${presets.length} 套方案）`
                              : ''}
                          </p>
                        </div>
                      </div>

                      <div className="grid grid-cols-1 gap-x-5 gap-y-3 border-t border-slate-200/75 pt-3 sm:grid-cols-2 dark:border-white/[0.08]">
                        <div>
                          <div className="text-[11px] text-slate-500 dark:text-slate-400">
                            目标规格 (Shape)
                          </div>
                          <div className="mt-0.5 truncate font-mono text-xs font-medium text-slate-800 dark:text-slate-100">
                            {activePreset.shape || '—'}
                          </div>
                        </div>

                        <div>
                          <div className="text-[11px] text-slate-500 dark:text-slate-400">
                            {isUpgradePreset
                              ? '目标算力 / 内存'
                              : '算力 / 内存 / 系统盘'}
                          </div>
                          <div className="mt-0.5 font-mono text-xs font-semibold text-indigo-700 dark:text-indigo-300">
                            {isUpgradePreset
                              ? `${activePreset.ocpus} OCPU · ${activePreset.memory_in_gbs} GB`
                              : `${activePreset.ocpus} OCPU · ${activePreset.memory_in_gbs} GB · ${activePreset.boot_volume_size_in_gbs} GB`}
                          </div>
                        </div>

                        <div className="sm:col-span-2">
                          <div className="text-[11px] text-slate-500 dark:text-slate-400">
                            {isUpgradePreset
                              ? '目标实例 OCID'
                              : '目标可用域 (Availability Domains)'}
                          </div>
                          <div
                            className="mt-0.5 truncate font-mono text-xs text-slate-700 dark:text-slate-200"
                            title={
                              isUpgradePreset
                                ? activePreset.target_instance_id || ''
                                : availabilityDomains.join(', ')
                            }
                          >
                            {isUpgradePreset
                              ? activePreset.target_instance_id || '未选择目标实例'
                              : availabilityDomains.join(', ') || '未配置 AD'}
                          </div>
                        </div>
                      </div>

                      {/* Readiness Badges */}
                      <div className="flex flex-wrap items-center gap-2 border-t border-slate-200/75 pt-3 dark:border-white/[0.08]">
                        {isUpgradePreset ? (
                          <>
                            <span className="inline-flex items-center gap-1 rounded-full border border-sky-300/75 bg-sky-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-sky-700 dark:border-sky-400/30 dark:bg-sky-500/15 dark:text-sky-300">
                              原地升配
                            </span>
                            <span
                              className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
                                hasTargetInstance
                                  ? 'border-emerald-300/75 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-300'
                                  : 'border-amber-300/80 bg-amber-500/10 text-amber-700 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-300'
                              }`}
                            >
                              {hasTargetInstance ? (
                                <CheckCircle2 className="h-3 w-3" />
                              ) : (
                                <AlertTriangle className="h-3 w-3" />
                              )}
                              {hasTargetInstance ? '目标实例已选' : '未选目标实例'}
                            </span>
                          </>
                        ) : (
                          <>
                            <span
                              className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
                                hasSubnet
                                  ? 'border-emerald-300/75 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-300'
                                  : 'border-amber-300/80 bg-amber-500/10 text-amber-700 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-300'
                              }`}
                            >
                              {hasSubnet ? (
                                <CheckCircle2 className="h-3 w-3" />
                              ) : (
                                <AlertTriangle className="h-3 w-3" />
                              )}
                              {hasSubnet ? '子网已配置' : '未配置子网'}
                            </span>

                            <span
                              className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
                                hasImage
                                  ? 'border-emerald-300/75 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-300'
                                  : 'border-amber-300/80 bg-amber-500/10 text-amber-700 dark:border-amber-400/25 dark:bg-amber-500/15 dark:text-amber-300'
                              }`}
                            >
                              {hasImage ? (
                                <CheckCircle2 className="h-3 w-3" />
                              ) : (
                                <AlertTriangle className="h-3 w-3" />
                              )}
                              {hasImage ? '镜像已配置' : '未配置镜像'}
                            </span>
                          </>
                        )}

                        <span
                          className={`inline-flex items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
                            hasOciCredentials
                              ? 'border-emerald-300/75 bg-emerald-500/10 text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/15 dark:text-emerald-300'
                              : 'border-rose-300/80 bg-rose-500/10 text-rose-700 dark:border-rose-400/25 dark:bg-rose-500/15 dark:text-rose-300'
                          }`}
                        >
                          {hasOciCredentials ? (
                            <CheckCircle2 className="h-3 w-3" />
                          ) : (
                            <XCircle className="h-3 w-3" />
                          )}
                          {hasOciCredentials ? 'OCI 凭据就绪' : '凭据未完善'}
                        </span>

                        {activePreset.assign_ipv6_ip && (
                          <span className="inline-flex items-center gap-1 rounded-full border border-indigo-300/75 bg-indigo-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-indigo-700 dark:border-indigo-400/30 dark:bg-indigo-500/15 dark:text-indigo-300">
                            IPv6
                          </span>
                        )}
                      </div>
                    </div>
                  ) : (
                    <div className="py-3 text-center text-xs text-slate-500 dark:text-slate-400">
                      尚未选择目标方案
                    </div>
                  )}
                </div>

                {/* Quick Jump Buttons if Configuration is Incomplete */}
                {(presetIncomplete || !hasOciCredentials) && (
                  <div className="flex flex-wrap items-center gap-2">
                    {presetIncomplete && (
                      <button
                        type="button"
                        onClick={() => onNavigateTab('presets')}
                        className="btn-secondary rounded-full px-3.5 py-1.5 text-xs"
                      >
                        <Sliders className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                        配置方案
                      </button>
                    )}
                    {!hasOciCredentials && (
                      <button
                        type="button"
                        onClick={() => onNavigateTab('account')}
                        className="btn-secondary rounded-full px-3.5 py-1.5 text-xs"
                      >
                        <KeyRound className="h-3.5 w-3.5 text-amber-500 dark:text-amber-400" />
                        OCI 凭据
                      </button>
                    )}
                  </div>
                )}
              </div>
            )}
          </div>
        </section>

        {/* Right Card: 探测统计指标 */}
        <section className="glass-card flex flex-col justify-between p-5">
          <div>
            {/* Card Header */}
            <div className="mb-4 flex items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <Activity className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
                <h2 className="text-[15px] font-semibold text-slate-900 dark:text-slate-100">
                  运行与探测指标
                </h2>
              </div>

              <span
                className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${stateBadge.cls}`}
              >
                <span className={`h-1.5 w-1.5 rounded-full ${stateBadge.dot}`} />
                {stateBadge.label}
              </span>
            </div>

            {/* 2x2 Glass Inset Metric Tiles */}
            <div className="grid grid-cols-2 gap-3">
              {/* 1. Elapsed Duration */}
              <div className="glass-inset p-3.5">
                <div className="flex items-center justify-between gap-1">
                  <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
                    已运行时长
                  </span>
                  <Clock className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                </div>
                <div className="mt-2 font-mono text-xl font-semibold tracking-tight text-slate-900 sm:text-2xl dark:text-white">
                  {elapsedDisplay}
                </div>
                {nextCountdown && (
                  <div className="mt-1 truncate text-[11px] text-indigo-600 dark:text-indigo-300">
                    下次 {nextCountdown}
                  </div>
                )}
              </div>

              {/* 2. Total Attempts */}
              <div className="glass-inset p-3.5">
                <div className="flex items-center justify-between gap-1">
                  <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
                    总尝试次数
                  </span>
                  <Activity className="h-3.5 w-3.5 text-sky-500 dark:text-sky-400" />
                </div>
                <div className="mt-2 font-mono text-xl font-semibold tracking-tight text-slate-900 sm:text-2xl dark:text-white">
                  {(status.attempts ?? 0).toLocaleString()}
                </div>
              </div>

              {/* 3. Capacity Errors */}
              <div className="glass-inset p-3.5">
                <div className="flex items-center justify-between gap-1">
                  <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
                    容量不足
                  </span>
                  <ServerCrash className="h-3.5 w-3.5 text-amber-500 dark:text-amber-400" />
                </div>
                <div className="mt-2 font-mono text-xl font-semibold tracking-tight text-amber-600 sm:text-2xl dark:text-amber-300">
                  {(status.capacity_errors ?? 0).toLocaleString()}
                </div>
              </div>

              {/* 4. 429 Cooldown & Network Errors */}
              <div className="glass-inset p-3.5">
                <div className="flex items-center justify-between gap-1">
                  <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
                    429 冷却
                  </span>
                  <Gauge className="h-3.5 w-3.5 text-rose-500 dark:text-rose-400" />
                </div>
                <div className="mt-2 flex flex-wrap items-baseline gap-2">
                  <span className="font-mono text-xl font-semibold tracking-tight text-rose-600 sm:text-2xl dark:text-rose-300">
                    {(status.rate_limit_hits ?? 0).toLocaleString()}
                  </span>
                  {(status.network_errors ?? 0) > 0 && (
                    <span className="rounded-md border border-slate-200/80 bg-white/75 px-1.5 py-0.5 font-mono text-[11px] font-medium text-slate-600 dark:border-white/10 dark:bg-white/[0.06] dark:text-slate-300">
                      网络 {(status.network_errors ?? 0).toLocaleString()}
                    </span>
                  )}
                </div>
              </div>
            </div>
          </div>

          {/* Compact Footer Row */}
          <div className="mt-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 border-t border-slate-200/75 pt-3 text-xs text-slate-500 dark:border-white/[0.08] dark:text-slate-400">
            <div className="flex items-center gap-1.5">
              <span>启动时间</span>
              <span className="font-mono text-slate-700 dark:text-slate-200">
                {formatDateTime(status.started_at)}
              </span>
            </div>
            <div className="flex items-center gap-1.5">
              <span>最近探测</span>
              <span className="font-mono text-slate-700 dark:text-slate-200">
                {formatDateTime(status.last_attempt_at)}
              </span>
            </div>
          </div>
        </section>
      </div>

      {/* Global OCI API Rate Guard Card */}
      <section className="glass-card p-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5">
            <Shield className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
            <h2 className="text-[15px] font-semibold text-slate-900 dark:text-slate-100">
              OCI API 频率守卫
            </h2>
            <span
              className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${rateGuardBadge.cls}`}
            >
              <span
                className={`h-1.5 w-1.5 rounded-full ${rateGuardBadge.dot}`}
              />
              {rateGuardBadge.label}
            </span>
          </div>

          <button
            type="button"
            onClick={() => onNavigateTab('account')}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200/85 bg-white/80 px-2.5 py-1 text-xs font-medium text-slate-700 shadow-sm transition-all hover:border-slate-300 hover:bg-white dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-slate-200 dark:hover:bg-white/[0.12]"
          >
            <Sliders className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
            调整频率阈值
          </button>
        </div>

        {/* Active Global 429 Lock Countdown Banner */}
        {isGlobal429Active && (
          <div
            role="alert"
            className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-rose-300/80 bg-rose-50/85 px-4 py-3 text-xs text-rose-900 shadow-sm backdrop-blur-md dark:border-rose-400/30 dark:bg-rose-500/[0.12] dark:text-rose-100"
          >
            <div className="flex items-center gap-2">
              <ShieldAlert className="h-4 w-4 shrink-0 text-rose-600 dark:text-rose-400" />
              <span className="font-medium text-rose-800 dark:text-rose-200">
                429 全局冷却中 · 预计 {formatDateTime(rateStatus?.global_429_until)} 解除
              </span>
            </div>
            <div className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-rose-300/80 bg-white/80 px-3 py-1 font-mono text-xs font-semibold text-rose-700 dark:border-rose-400/30 dark:bg-rose-950/50 dark:text-rose-200">
              <Clock className="h-3.5 w-3.5" />
              剩余冷却 {global429Countdown}
            </div>
          </div>
        )}

        {/* Hourly Budget Progress Inset */}
        <div className="glass-inset p-4">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-slate-500 dark:text-slate-400">
                近 1 小时请求：
              </span>
              <span className="font-mono text-sm font-semibold text-slate-900 dark:text-white">
                {reqLastHour} / {maxReqPerHour > 0 ? maxReqPerHour : '不限'}
              </span>
              {maxReqPerHour > 0 && (
                <span className="rounded-md bg-white/80 px-1.5 py-0.5 font-mono text-[11px] font-medium text-slate-600 dark:bg-white/[0.06] dark:text-slate-300">
                  {budgetPercent}%
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-slate-500 dark:text-slate-400">
              <span>
                今日总计：
                <strong className="font-mono font-semibold text-slate-800 dark:text-slate-100">
                  {reqToday} 次
                </strong>
              </span>
              <span className="text-slate-300 dark:text-slate-600">·</span>
              <span>
                最小请求间隔：
                <strong className="font-mono font-semibold text-slate-800 dark:text-slate-100">
                  {minGapMs}ms
                </strong>
              </span>
            </div>
          </div>

          {/* Progress Bar */}
          <div className="mt-3 h-2 w-full overflow-hidden rounded-full bg-slate-200/80 dark:bg-white/10">
            <div
              className={`h-full rounded-full bg-gradient-to-r transition-all duration-500 ${rateGuardBadge.barCls}`}
              style={{
                width:
                  maxReqPerHour > 0
                    ? `${Math.min(100, Math.max(reqLastHour > 0 ? 3 : 0, budgetPercent))}%`
                    : reqLastHour > 0
                      ? '14%'
                      : '0%',
              }}
            />
          </div>

          {/* Category Breakdown Chips */}
          <div className="mt-3.5 flex flex-wrap items-center gap-2 border-t border-slate-200/70 pt-3 dark:border-white/[0.08]">
            {RATE_CATEGORIES.map((cat) => {
              const count = rateStatus?.by_category?.[cat.key] ?? 0;
              return (
                <div
                  key={cat.key}
                  className="inline-flex items-center gap-1.5 rounded-full border border-slate-200/80 bg-white/75 px-2.5 py-1 text-[11px] shadow-[inset_0_1px_0_rgba(255,255,255,0.9)] dark:border-white/[0.08] dark:bg-white/[0.05] dark:shadow-none"
                >
                  <span className="text-slate-600 dark:text-slate-300">
                    {cat.label}
                  </span>
                  <span
                    className={`font-mono font-semibold ${
                      count > 0
                        ? 'text-indigo-600 dark:text-indigo-300'
                        : 'text-slate-400 dark:text-slate-500'
                    }`}
                  >
                    {count}
                  </span>
                </div>
              );
            })}
          </div>
        </div>
      </section>

      {/* Bottom Full-Width Card: Real-time SSE Log Terminal */}
      <LogTerminal
        logs={safeLogs}
        sseState={sseState}
        onClear={onClearLogs}
        downloadUrl={api.getLogsDownloadUrl()}
      />
    </div>
  );
}
