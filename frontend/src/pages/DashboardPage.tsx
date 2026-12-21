import { useEffect, useMemo, useState } from 'react';
import {
  Play,
  Square,
  Radar,
  ShieldCheck,
  Clock,
  Activity,
  ServerCrash,
  Gauge,
  CheckCircle2,
  XCircle,
  Copy,
  Check,
  Sliders,
  AlertTriangle,
  Sparkles,
  Loader2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  LogEntry,
  PreflightResult,
  SanitizedConfig,
  SniperStatus,
} from '../types/api';
import { StatusBadge } from '../components/StatusBadge';
import { LogTerminal, type SseState } from '../components/LogTerminal';
import type { ToastKind } from '../components/Toast';
import {
  copyToClipboard,
  formatCountdownMs,
  formatDateTime,
  formatElapsedFromIso,
} from '../utils/format';

interface DashboardPageProps {
  config: SanitizedConfig | null;
  status: SniperStatus;
  logs: LogEntry[];
  sseState: SseState;
  onStatusUpdate: (next: SniperStatus) => void;
  onRefreshConfig: () => Promise<void>;
  onClearLogs: () => Promise<void>;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
  onNavigatePresets: () => void;
}

export function DashboardPage({
  config,
  status,
  logs,
  sseState,
  onStatusUpdate,
  onRefreshConfig,
  onClearLogs,
  onToast,
  onNavigatePresets,
}: DashboardPageProps) {
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [switchingPreset, setSwitchingPreset] = useState(false);
  const [preflight, setPreflight] = useState<PreflightResult | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  useEffect(() => {
    const timer = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const isRunning =
    status.state === 'running' || status.state === 'cooling_429';

  const activePreset = useMemo(() => {
    if (!config) return null;
    return (
      config.presets.find((p) => p.id === config.active_preset_id) ??
      config.presets.find((p) => p.id === status.active_preset_id) ??
      null
    );
  }, [config, status.active_preset_id]);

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

  const handleStart = async () => {
    setBusyAction('start');
    try {
      const next = await api.startSniper();
      onStatusUpdate(next);
      onToast('success', '抢机任务已启动', `当前激活方案：${next.active_preset_name || activePreset?.name || '默认方案'}`);
    } catch (err) {
      onToast('error', '启动抢机失败', err instanceof Error ? err.message : undefined);
    } finally {
      setBusyAction(null);
    }
  };

  const handleStop = async () => {
    setBusyAction('stop');
    try {
      const next = await api.stopSniper();
      onStatusUpdate(next);
      onToast('info', '已停止抢机任务');
    } catch (err) {
      onToast('error', '停止失败', err instanceof Error ? err.message : undefined);
    } finally {
      setBusyAction(null);
    }
  };

  const handleProbe = async () => {
    setBusyAction('probe');
    try {
      const next = await api.probeSniper();
      onStatusUpdate(next);
      if (next.state === 'succeeded') {
        onToast('success', '探测成功！已抢到实例');
      } else {
        onToast('info', '单次探测已触发', '请查看实时运行日志了解探测结果');
      }
    } catch (err) {
      onToast('error', '立即探测失败', err instanceof Error ? err.message : undefined);
    } finally {
      setBusyAction(null);
    }
  };

  const handlePreflight = async () => {
    setBusyAction('preflight');
    try {
      const result = await api.preflight();
      setPreflight(result);
      if (result.passed) {
        onToast('success', '预检全部通过', '可以放心启动抢机任务');
      } else {
        onToast('warning', '预检发现未通过项', '请根据下方预检列表逐项排查');
      }
    } catch (err) {
      onToast('error', '预检执行失败', err instanceof Error ? err.message : undefined);
    } finally {
      setBusyAction(null);
    }
  };

  const handleSwitchPreset = async (presetId: string) => {
    if (!presetId || presetId === config?.active_preset_id) return;
    setSwitchingPreset(true);
    try {
      const res = await api.activatePreset(presetId);
      await onRefreshConfig();
      const targetName =
        config?.presets.find((p) => p.id === presetId)?.name ?? presetId;
      onToast(
        'success',
        `已切换激活方案：${targetName}`,
        res.restarted ? '运行中的抢机任务已热重启应用新方案' : undefined
      );
    } catch (err) {
      onToast('error', '切换方案失败', err instanceof Error ? err.message : undefined);
    } finally {
      setSwitchingPreset(false);
    }
  };

  const handleCopy = async (key: string, text: string, label: string) => {
    const ok = await copyToClipboard(text);
    if (ok) {
      setCopiedKey(key);
      onToast('success', `已复制${label}`);
      window.setTimeout(() => setCopiedKey(null), 2000);
    } else {
      onToast('error', '复制失败，请手动选中复制');
    }
  };

  return (
    <div className="space-y-5">
      {/* Status Banner + Primary Action Controls */}
      <div className="card overflow-hidden p-5">
        <div className="flex flex-col gap-5 lg:flex-row lg:items-center lg:justify-between">
          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center gap-3">
              <StatusBadge state={status.state} />
              {nextCountdown && (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-indigo-500/30 bg-indigo-500/10 px-3 py-1 font-mono text-xs text-indigo-300">
                  <Clock className="h-3.5 w-3.5" />
                  下次探测倒计时：{nextCountdown}
                </span>
              )}
              {isRunning && status.deadline_at && (
                <span className="text-xs text-slate-400">
                  截止时间：{formatDateTime(status.deadline_at)}
                </span>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-xs text-slate-400">
              <span>
                当前方案：
                <strong className="font-medium text-slate-200">
                  {status.active_preset_name || activePreset?.name || '未选择'}
                </strong>
              </span>
              {status.started_at && (
                <span>启动于：{formatDateTime(status.started_at)}</span>
              )}
              {status.last_attempt_at && (
                <span>最近探测：{formatDateTime(status.last_attempt_at)}</span>
              )}
            </div>
          </div>

          {/* Action Buttons */}
          <div className="flex flex-wrap items-center gap-2.5">
            {!isRunning ? (
              <button
                type="button"
                onClick={handleStart}
                disabled={busyAction !== null}
                className="btn-emerald"
              >
                {busyAction === 'start' ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Play className="h-4 w-4 fill-current" />
                )}
                开始抢机
              </button>
            ) : (
              <button
                type="button"
                onClick={handleStop}
                disabled={busyAction !== null}
                className="btn-danger"
              >
                {busyAction === 'stop' ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Square className="h-4 w-4 fill-current" />
                )}
                停止抢机
              </button>
            )}

            <button
              type="button"
              onClick={handleProbe}
              disabled={busyAction !== null}
              className="btn-primary"
              title="立即发起一次实例创建探测"
            >
              {busyAction === 'probe' ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Radar className="h-4 w-4" />
              )}
              立即探测
            </button>

            <button
              type="button"
              onClick={handlePreflight}
              disabled={busyAction !== null}
              className="btn-secondary"
              title="检查 OCI 凭据、私钥、网络与方案配置"
            >
              {busyAction === 'preflight' ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <ShieldCheck className="h-4 w-4 text-indigo-400" />
              )}
              预检
            </button>
          </div>
        </div>

        {/* Last Error Banner */}
        {status.last_error && status.state !== 'succeeded' && (
          <div className="mt-4 flex items-start gap-2.5 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-200">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-400" />
            <div className="min-w-0 flex-1 break-all">
              <span className="font-medium text-amber-300">最近返回信息：</span>
              {status.last_error}
            </div>
          </div>
        )}
      </div>

      {/* Preflight Check Results Panel */}
      {preflight && (
        <div
          className={`card border p-4 ${
            preflight.passed
              ? 'border-emerald-500/40 bg-emerald-950/15'
              : 'border-rose-500/40 bg-rose-950/15'
          }`}
        >
          <div className="mb-3 flex items-center justify-between">
            <div className="flex items-center gap-2">
              {preflight.passed ? (
                <CheckCircle2 className="h-5 w-5 text-emerald-400" />
              ) : (
                <XCircle className="h-5 w-5 text-rose-400" />
              )}
              <h3 className="text-sm font-semibold text-slate-100">
                启动前预检结果 — {preflight.passed ? '全部通过' : '存在未通过项'}
              </h3>
            </div>
            <button
              type="button"
              onClick={() => setPreflight(null)}
              className="rounded-md p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
              aria-label="收起预检结果"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-3">
            {preflight.checks.map((check, idx) => (
              <div
                key={`${check.name}-${idx}`}
                className={`flex items-start gap-2.5 rounded-lg border px-3 py-2 text-xs ${
                  check.passed
                    ? 'border-emerald-500/25 bg-slate-950/60'
                    : 'border-rose-500/35 bg-rose-950/30'
                }`}
              >
                {check.passed ? (
                  <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
                ) : (
                  <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-400" />
                )}
                <div className="min-w-0">
                  <div className="font-medium text-slate-200">{check.name}</div>
                  <div className="mt-0.5 break-words text-slate-400">
                    {check.message}
                  </div>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Highlighted Success Result Card */}
      {status.result && (
        <div className="relative overflow-hidden rounded-xl border border-emerald-500/50 bg-gradient-to-br from-emerald-950/50 via-slate-900/95 to-slate-900 p-5 shadow-xl shadow-emerald-950/30">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-emerald-500/20 text-emerald-400">
                <Sparkles className="h-5 w-5" />
              </div>
              <div>
                <h3 className="text-base font-semibold text-emerald-300">
                  实例抢购成功：{status.result.display_name}
                </h3>
                <p className="text-xs text-slate-400">
                  {status.result.region} · {status.result.availability_domain} ·{' '}
                  {status.result.shape} ({status.result.ocpus} OCPU /{' '}
                  {status.result.memory_in_gbs} GB)
                </p>
              </div>
            </div>
            <span className="rounded-full border border-emerald-500/40 bg-emerald-500/15 px-3 py-1 text-xs font-medium text-emerald-300">
              {status.result.lifecycle_state || 'RUNNING'}
            </span>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
              <div className="text-xs text-slate-400">公网 IP (Public IP)</div>
              <div className="mt-1 flex items-center justify-between gap-2">
                <span className="font-mono text-sm font-semibold text-emerald-300">
                  {status.result.public_ip || '未分配'}
                </span>
                {status.result.public_ip && (
                  <button
                    type="button"
                    onClick={() =>
                      handleCopy('pubip', status.result!.public_ip, '公网 IP')
                    }
                    className="rounded p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-100"
                    title="复制公网 IP"
                  >
                    {copiedKey === 'pubip' ? (
                      <Check className="h-3.5 w-3.5 text-emerald-400" />
                    ) : (
                      <Copy className="h-3.5 w-3.5" />
                    )}
                  </button>
                )}
              </div>
            </div>

            <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
              <div className="text-xs text-slate-400">内网 IP (Private IP)</div>
              <div className="mt-1 font-mono text-sm text-slate-200">
                {status.result.private_ip || '—'}
              </div>
            </div>

            <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
              <div className="text-xs text-slate-400">实例 OCID</div>
              <div className="mt-1 flex items-center justify-between gap-2">
                <span className="truncate font-mono text-xs text-slate-300">
                  {status.result.instance_id}
                </span>
                <button
                  type="button"
                  onClick={() =>
                    handleCopy('ocid', status.result!.instance_id, '实例 OCID')
                  }
                  className="shrink-0 rounded p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-100"
                  title="复制实例 OCID"
                >
                  {copiedKey === 'ocid' ? (
                    <Check className="h-3.5 w-3.5 text-emerald-400" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
            </div>
          </div>

          {status.result.public_ip && (
            <div className="mt-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-emerald-500/30 bg-slate-950/90 px-4 py-2.5">
              <code className="font-mono text-xs text-emerald-200 sm:text-sm">
                ssh ubuntu@{status.result.public_ip}
              </code>
              <button
                type="button"
                onClick={() =>
                  handleCopy(
                    'ssh',
                    `ssh ubuntu@${status.result!.public_ip}`,
                    'SSH 连接命令'
                  )
                }
                className="btn-emerald py-1.5 text-xs"
              >
                {copiedKey === 'ssh' ? (
                  <Check className="h-3.5 w-3.5" />
                ) : (
                  <Copy className="h-3.5 w-3.5" />
                )}
                {copiedKey === 'ssh' ? '已复制' : '一键复制 SSH 命令'}
              </button>
            </div>
          )}
        </div>
      )}

      {/* 4 Metric Cards */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <div className="card p-4">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-slate-400">已运行时长</span>
            <Clock className="h-4 w-4 text-indigo-400" />
          </div>
          <div className="mt-2 font-mono text-2xl font-semibold tracking-tight text-slate-100">
            {elapsedDisplay}
          </div>
          <div className="mt-1 text-xs text-slate-500">
            {isRunning ? '实时计时中' : '当前未运行'}
          </div>
        </div>

        <div className="card p-4">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-slate-400">总尝试次数</span>
            <Activity className="h-4 w-4 text-sky-400" />
          </div>
          <div className="mt-2 font-mono text-2xl font-semibold tracking-tight text-slate-100">
            {status.attempts.toLocaleString()}
          </div>
          <div className="mt-1 text-xs text-slate-500">
            累计发起 LaunchInstance 探测
          </div>
        </div>

        <div className="card p-4">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-slate-400">容量不足次数</span>
            <ServerCrash className="h-4 w-4 text-amber-400" />
          </div>
          <div className="mt-2 font-mono text-2xl font-semibold tracking-tight text-amber-300">
            {status.capacity_errors.toLocaleString()}
          </div>
          <div className="mt-1 text-xs text-slate-500">
            Out of host capacity 响应
          </div>
        </div>

        <div className="card p-4">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-slate-400">429 冷却次数</span>
            <Gauge className="h-4 w-4 text-rose-400" />
          </div>
          <div className="mt-2 flex items-baseline gap-2.5">
            <span className="font-mono text-2xl font-semibold tracking-tight text-rose-300">
              {status.rate_limit_hits.toLocaleString()}
            </span>
            {status.network_errors > 0 && (
              <span className="rounded bg-slate-800 px-1.5 py-0.5 text-[11px] text-slate-400">
                网络异常 {status.network_errors}
              </span>
            )}
          </div>
          <div className="mt-1 text-xs text-slate-500">
            触发 API 限流并自动指数退避
          </div>
        </div>
      </div>

      {/* Quick Active Preset Switcher + Summary Card */}
      <div className="card p-4">
        <div className="flex flex-col gap-4 md:flex-row md:items-center md:justify-between">
          <div className="flex flex-wrap items-center gap-3">
            <div className="flex items-center gap-2 text-sm font-semibold text-slate-100">
              <Sliders className="h-4 w-4 text-indigo-400" />
              当前激活方案
            </div>

            <div className="flex items-center gap-2">
              <select
                value={config?.active_preset_id ?? ''}
                onChange={(e) => handleSwitchPreset(e.target.value)}
                disabled={switchingPreset || !config || config.presets.length === 0}
                className="input-base w-56 py-1.5 text-xs"
              >
                {!config || config.presets.length === 0 ? (
                  <option value="">暂无配置方案</option>
                ) : (
                  config.presets.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name} ({p.region})
                    </option>
                  ))
                )}
              </select>
              {switchingPreset && (
                <Loader2 className="h-4 w-4 animate-spin text-indigo-400" />
              )}
            </div>
          </div>

          <button
            type="button"
            onClick={onNavigatePresets}
            className="btn-secondary py-1.5 text-xs"
          >
            管理与编辑方案
          </button>
        </div>

        {activePreset ? (
          <div className="mt-3 grid grid-cols-2 gap-3 border-t border-slate-800/80 pt-3 text-xs sm:grid-cols-3 lg:grid-cols-6">
            <div>
              <div className="text-slate-500">区域 (Region)</div>
              <div className="mt-0.5 font-mono text-slate-200">
                {activePreset.region || '未设置'}
              </div>
            </div>
            <div>
              <div className="text-slate-500">实例规格 (Shape)</div>
              <div className="mt-0.5 font-mono text-slate-200">
                {activePreset.shape}
              </div>
            </div>
            <div>
              <div className="text-slate-500">算力 / 内存 / 盘</div>
              <div className="mt-0.5 font-mono text-indigo-300">
                {activePreset.ocpus} OCPU / {activePreset.memory_in_gbs}G /{' '}
                {activePreset.boot_volume_size_in_gbs}G
              </div>
            </div>
            <div>
              <div className="text-slate-500">可用域 (AD)</div>
              <div
                className="mt-0.5 truncate font-mono text-slate-200"
                title={(activePreset.availability_domains ?? []).join(', ')}
              >
                {(activePreset.availability_domains ?? []).length > 0
                  ? `${(activePreset.availability_domains ?? []).length} 个轮询`
                  : '未选择'}
              </div>
            </div>
            <div>
              <div className="text-slate-500">探测间隔</div>
              <div className="mt-0.5 font-mono text-slate-200">
                {activePreset.retry.min_interval_sec}~
                {activePreset.retry.max_interval_sec} 秒
              </div>
            </div>
            <div>
              <div className="text-slate-500">公网 IP / 容错域</div>
              <div className="mt-0.5 font-mono text-slate-200">
                {activePreset.assign_public_ip ? '分配公网' : '仅内网'} ·{' '}
                {activePreset.fault_domain || '自动 FD'}
              </div>
            </div>
          </div>
        ) : (
          <div className="mt-3 border-t border-slate-800/80 pt-3 text-xs text-slate-400">
            尚未配置激活方案，请前往「预选配置方案」新建并保存方案。
          </div>
        )}
      </div>

      {/* Real-time SSE Log Terminal */}
      <LogTerminal
        logs={logs}
        sseState={sseState}
        onClear={onClearLogs}
        downloadUrl={api.getLogsDownloadUrl()}
      />
    </div>
  );
}
