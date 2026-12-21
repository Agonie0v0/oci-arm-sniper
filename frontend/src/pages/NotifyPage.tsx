import { useEffect, useState } from 'react';
import {
  Bell,
  Send,
  Save,
  MessageSquare,
  Building2,
  Loader2,
  CheckCircle2,
  XCircle,
  Trash2,
  Clock,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  NotifyTestChannelResult,
  NotifyUpdatePayload,
  SanitizedConfig,
} from '../types/api';
import type { ToastKind } from '../components/Toast';

interface NotifyPageProps {
  config: SanitizedConfig | null;
  onRefreshConfig: () => Promise<void>;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
}

const KEEP_TOKEN = '__KEEP__';
const CLEAR_TOKEN = '__CLEAR__';

interface GlassSwitchProps {
  checked: boolean;
  onChange: (next: boolean) => void;
  accent?: 'indigo' | 'sky' | 'emerald';
  ariaLabel: string;
}

const SWITCH_ACCENT_CLASSES: Record<NonNullable<GlassSwitchProps['accent']>, string> = {
  indigo: 'bg-indigo-500 dark:bg-indigo-500',
  sky: 'bg-sky-500 dark:bg-sky-500',
  emerald: 'bg-emerald-500 dark:bg-emerald-500',
};

function GlassSwitch({
  checked,
  onChange,
  accent = 'indigo',
  ariaLabel,
}: GlassSwitchProps) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      onClick={(e) => {
        e.stopPropagation();
        onChange(!checked);
      }}
      className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full p-0.5 transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/30 ${
        checked
          ? `${SWITCH_ACCENT_CLASSES[accent]} shadow-[inset_0_1px_2px_rgba(0,0,0,0.16)]`
          : 'bg-slate-300/85 shadow-[inset_0_1px_2px_rgba(15,23,42,0.14)] dark:bg-white/15'
      }`}
    >
      <span
        className={`pointer-events-none block h-5 w-5 rounded-full bg-white shadow-[0_2px_5px_rgba(15,23,42,0.24)] transition-transform duration-200 ${
          checked ? 'translate-x-5' : 'translate-x-0'
        }`}
      />
    </button>
  );
}

export function NotifyPage({
  config,
  onRefreshConfig,
  onToast,
}: NotifyPageProps) {
  // Global event toggles
  const [onSuccess, setOnSuccess] = useState(true);
  const [onFatalError, setOnFatalError] = useState(true);
  const [onTimeout, setOnTimeout] = useState(true);
  const [heartbeatHours, setHeartbeatHours] = useState(0);

  // Telegram
  const [tgEnabled, setTgEnabled] = useState(false);
  const [tgBotToken, setTgBotToken] = useState('');
  const [tgClearToken, setTgClearToken] = useState(false);
  const [tgChatId, setTgChatId] = useState('');
  const [tgApiBase, setTgApiBase] = useState('https://api.telegram.org');
  const [tgProxyUrl, setTgProxyUrl] = useState('');

  // WeCom
  const [wcEnabled, setWcEnabled] = useState(false);
  const [wcMode, setWcMode] = useState<'webhook' | 'app'>('webhook');
  const [wcWebhookUrl, setWcWebhookUrl] = useState('');
  const [wcClearWebhook, setWcClearWebhook] = useState(false);
  const [wcCorpId, setWcCorpId] = useState('');
  const [wcAgentId, setWcAgentId] = useState<number>(0);
  const [wcCorpSecret, setWcCorpSecret] = useState('');
  const [wcClearSecret, setWcClearSecret] = useState(false);
  const [wcToUser, setWcToUser] = useState('@all');

  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResults, setTestResults] = useState<NotifyTestChannelResult[] | null>(
    null
  );

  useEffect(() => {
    if (!config) return;
    const n = config.notify;
    setOnSuccess(n.on_success);
    setOnFatalError(n.on_fatal_error);
    setOnTimeout(n.on_timeout);
    setHeartbeatHours(n.heartbeat_hours ?? 0);

    setTgEnabled(n.telegram.enabled);
    setTgBotToken('');
    setTgClearToken(false);
    setTgChatId(n.telegram.chat_id || '');
    setTgApiBase(n.telegram.api_base || 'https://api.telegram.org');
    setTgProxyUrl(n.telegram.proxy_url || '');

    setWcEnabled(n.wecom.enabled);
    setWcMode(n.wecom.mode === 'app' ? 'app' : 'webhook');
    setWcWebhookUrl('');
    setWcClearWebhook(false);
    setWcCorpId(n.wecom.corp_id || '');
    setWcAgentId(n.wecom.agent_id || 0);
    setWcCorpSecret('');
    setWcClearSecret(false);
    setWcToUser(n.wecom.to_user || '@all');
  }, [config]);

  const buildPayload = (): NotifyUpdatePayload => {
    const hasTgToken = Boolean(config?.notify.telegram.has_bot_token);
    const hasWcWebhook = Boolean(config?.notify.wecom.has_webhook_url);
    const hasWcSecret = Boolean(config?.notify.wecom.has_corp_secret);

    const resolveSecret = (
      input: string,
      clearFlag: boolean,
      hasSaved: boolean
    ) => {
      if (clearFlag) return CLEAR_TOKEN;
      if (input.trim()) return input.trim();
      return hasSaved ? KEEP_TOKEN : '';
    };

    return {
      on_success: onSuccess,
      on_fatal_error: onFatalError,
      on_timeout: onTimeout,
      heartbeat_hours: Math.max(0, Number(heartbeatHours) || 0),
      telegram: {
        enabled: tgEnabled,
        bot_token: resolveSecret(tgBotToken, tgClearToken, hasTgToken),
        chat_id: tgChatId.trim(),
        api_base: tgApiBase.trim() || 'https://api.telegram.org',
        proxy_url: tgProxyUrl.trim(),
      },
      wecom: {
        enabled: wcEnabled,
        mode: wcMode,
        webhook_url: resolveSecret(wcWebhookUrl, wcClearWebhook, hasWcWebhook),
        corp_id: wcCorpId.trim(),
        agent_id: Number(wcAgentId) || 0,
        corp_secret: resolveSecret(wcCorpSecret, wcClearSecret, hasWcSecret),
        to_user: wcToUser.trim() || '@all',
      },
    };
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      await api.updateNotifyConfig(buildPayload());
      await onRefreshConfig();
      onToast('success', '通知配置已保存');
    } catch (err) {
      onToast('error', '保存通知配置失败', err instanceof Error ? err.message : undefined);
    } finally {
      setSaving(false);
    }
  };

  const handleTest = async () => {
    setTesting(true);
    setTestResults(null);
    try {
      const res = await api.testNotify({
        use_unsaved: true,
        notify: buildPayload(),
      });
      const results = res.results ?? [];
      setTestResults(results);
      const enabledResults = results.filter((r) => r.enabled);
      if (enabledResults.length === 0) {
        onToast('warning', '未启用任何通知渠道', '请先开启 Telegram 或企业微信开关');
      } else if (enabledResults.every((r) => r.success)) {
        onToast('success', '测试通知发送成功', '请检查对应终端是否收到消息');
      } else {
        onToast('warning', '部分通知渠道发送失败', '请查看下方回执详情');
      }
    } catch (err) {
      onToast('error', '发送测试通知失败', err instanceof Error ? err.message : undefined);
    } finally {
      setTesting(false);
    }
  };

  const hasTgToken = Boolean(config?.notify.telegram.has_bot_token);
  const hasWcWebhook = Boolean(config?.notify.wecom.has_webhook_url);
  const hasWcSecret = Boolean(config?.notify.wecom.has_corp_secret);

  return (
    <div className="space-y-5">
      {/* Global Trigger Rules */}
      <div className="glass-card p-5">
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-indigo-200/80 bg-indigo-50/90 text-indigo-600 dark:border-indigo-400/20 dark:bg-indigo-500/15 dark:text-indigo-300">
              <Bell className="h-4 w-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                全局事件推送策略
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                控制抢机成功、异常止损、超时结束与定时心跳的推送开关
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2.5">
            <button
              type="button"
              onClick={handleTest}
              disabled={testing || saving}
              className="btn-secondary"
            >
              {testing ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Send className="h-4 w-4 text-indigo-500 dark:text-indigo-400" />
              )}
              发送测试通知
            </button>
            <button
              type="button"
              onClick={handleSave}
              disabled={saving || testing}
              className="btn-primary"
            >
              {saving ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Save className="h-4 w-4" />
              )}
              保存配置
            </button>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-4">
          <div
            onClick={() => setOnSuccess((v) => !v)}
            className="glass-inset flex cursor-pointer items-center justify-between gap-3 p-4 transition-all hover:border-slate-300/90 dark:hover:border-white/15"
          >
            <div>
              <div className="text-xs font-semibold text-slate-800 dark:text-slate-100">
                抢机成功通知
              </div>
              <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                推送实例 IP 与规格
              </div>
            </div>
            <GlassSwitch
              checked={onSuccess}
              onChange={setOnSuccess}
              accent="indigo"
              ariaLabel="抢机成功通知"
            />
          </div>

          <div
            onClick={() => setOnFatalError((v) => !v)}
            className="glass-inset flex cursor-pointer items-center justify-between gap-3 p-4 transition-all hover:border-slate-300/90 dark:hover:border-white/15"
          >
            <div>
              <div className="text-xs font-semibold text-slate-800 dark:text-slate-100">
                致命错误止损
              </div>
              <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                鉴权/配额异常停止时提醒
              </div>
            </div>
            <GlassSwitch
              checked={onFatalError}
              onChange={setOnFatalError}
              accent="indigo"
              ariaLabel="致命错误止损"
            />
          </div>

          <div
            onClick={() => setOnTimeout((v) => !v)}
            className="glass-inset flex cursor-pointer items-center justify-between gap-3 p-4 transition-all hover:border-slate-300/90 dark:hover:border-white/15"
          >
            <div>
              <div className="text-xs font-semibold text-slate-800 dark:text-slate-100">
                超时结束通知
              </div>
              <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                达到最大运行时长后通知
              </div>
            </div>
            <GlassSwitch
              checked={onTimeout}
              onChange={setOnTimeout}
              accent="indigo"
              ariaLabel="超时结束通知"
            />
          </div>

          <div className="glass-inset flex items-center justify-between gap-3 p-4">
            <div>
              <div className="flex items-center gap-1.5 text-xs font-semibold text-slate-800 dark:text-slate-100">
                <Clock className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                心跳间隔（小时）
              </div>
              <div className="mt-0.5 text-[11px] text-slate-500 dark:text-slate-400">
                0 表示关闭心跳播报
              </div>
            </div>
            <input
              type="number"
              min={0}
              max={168}
              value={heartbeatHours}
              onChange={(e) => setHeartbeatHours(Number(e.target.value))}
              className="input-base w-20 py-1.5 text-center font-mono text-xs"
            />
          </div>
        </div>
      </div>

      {/* Test Delivery Receipt */}
      {testResults && (
        <div className="glass-card p-5">
          <div className="mb-3.5 flex items-center justify-between gap-2">
            <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-500 dark:text-slate-400">
              测试通知回执
            </h3>
            <span className="rounded-full border border-slate-200/80 bg-white/75 px-2.5 py-0.5 text-[11px] font-medium text-slate-600 dark:border-white/10 dark:bg-white/[0.06] dark:text-slate-300">
              共检测 {testResults.length} 个渠道
            </span>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {testResults.map((item) => (
              <div
                key={item.channel}
                className="glass-inset flex items-start justify-between gap-3 p-4 text-xs"
              >
                <div className="flex min-w-0 items-start gap-2.5">
                  {!item.enabled ? (
                    <Bell className="mt-0.5 h-4 w-4 shrink-0 text-slate-400 dark:text-slate-500" />
                  ) : item.success ? (
                    <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                  ) : (
                    <XCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-600 dark:text-rose-400" />
                  )}
                  <div className="min-w-0">
                    <div className="font-semibold text-slate-900 dark:text-slate-100">
                      {item.channel === 'telegram'
                        ? 'Telegram'
                        : item.channel === 'wecom'
                          ? '企业微信'
                          : item.channel}
                    </div>
                    <div className="mt-0.5 break-words text-slate-500 dark:text-slate-400">
                      {!item.enabled
                        ? '渠道未启用，已跳过'
                        : item.success
                          ? '消息投递成功'
                          : item.error || '发送失败'}
                    </div>
                  </div>
                </div>

                <div className="flex shrink-0 flex-wrap items-center justify-end gap-1.5">
                  {!item.enabled ? (
                    <span className="inline-flex items-center rounded-full border border-slate-200/90 bg-slate-100/80 px-2.5 py-0.5 text-[11px] font-medium text-slate-600 dark:border-white/10 dark:bg-white/[0.06] dark:text-slate-400">
                      未启用
                    </span>
                  ) : item.success ? (
                    <span className="inline-flex items-center rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                      投递成功
                    </span>
                  ) : (
                    <span className="inline-flex items-center rounded-full border border-rose-200/90 bg-rose-50/90 px-2.5 py-0.5 text-[11px] font-medium text-rose-700 dark:border-rose-500/30 dark:bg-rose-500/15 dark:text-rose-300">
                      发送失败
                    </span>
                  )}

                  {item.enabled && (
                    <span className="rounded-full border border-slate-200/80 bg-white/80 px-2.5 py-0.5 font-mono text-[11px] font-medium text-slate-700 shadow-sm dark:border-white/10 dark:bg-white/[0.08] dark:text-slate-200">
                      {item.latency_ms} ms
                    </span>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Channels Grid (VoHive 2 airy 2-column card rhythm) */}
      <div className="grid grid-cols-1 gap-5 lg:grid-cols-2">
        {/* Telegram Card */}
        <div className="glass-card p-5">
          <div className="mb-5 flex items-center justify-between gap-3 border-b border-slate-200/70 pb-4 dark:border-white/10">
            <div className="flex items-center gap-3">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl border border-sky-200/80 bg-sky-50/90 text-sky-600 dark:border-sky-400/20 dark:bg-sky-500/15 dark:text-sky-300">
                <MessageSquare className="h-5 w-5" />
              </div>
              <div>
                <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  Telegram Bot
                </h3>
                <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                  支持自建反代 API Base 与 HTTP/SOCKS5 代理
                </p>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-2.5">
              <span
                className={`text-xs font-medium ${
                  tgEnabled
                    ? 'text-sky-700 dark:text-sky-300'
                    : 'text-slate-500 dark:text-slate-400'
                }`}
              >
                {tgEnabled ? '已启用' : '未启用'}
              </span>
              <GlassSwitch
                checked={tgEnabled}
                onChange={setTgEnabled}
                accent="sky"
                ariaLabel="启用 Telegram Bot 通知"
              />
            </div>
          </div>

          <div className="space-y-4">
            <div>
              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                  Bot Token
                </label>
                {hasTgToken && !tgClearToken && (
                  <div className="flex items-center gap-2">
                    <span className="inline-flex items-center rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                      已保存 ({config?.notify.telegram.bot_token || '***'})
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setTgClearToken(true);
                        setTgBotToken('');
                      }}
                      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-50 hover:text-rose-700 dark:text-rose-400 dark:hover:bg-rose-500/15 dark:hover:text-rose-300"
                    >
                      <Trash2 className="h-3 w-3" />
                      清除
                    </button>
                  </div>
                )}
                {tgClearToken && (
                  <button
                    type="button"
                    onClick={() => setTgClearToken(false)}
                    className="rounded-full px-2 py-0.5 text-[11px] font-medium text-indigo-600 transition-colors hover:bg-indigo-50 hover:text-indigo-700 dark:text-indigo-400 dark:hover:bg-indigo-500/15 dark:hover:text-indigo-300"
                  >
                    撤销清除
                  </button>
                )}
              </div>
              <input
                type="password"
                value={tgBotToken}
                disabled={tgClearToken}
                onChange={(e) => setTgBotToken(e.target.value)}
                placeholder={
                  tgClearToken
                    ? '保存时将清除 Bot Token'
                    : hasTgToken
                      ? '留空保留已保存 Token，输入新值可覆盖'
                      : '123456789:AAHxxxxxxx...'
                }
                className="input-base font-mono text-xs"
                autoComplete="new-password"
              />
            </div>

            <div>
              <label className="label-base">Chat ID</label>
              <input
                type="text"
                value={tgChatId}
                onChange={(e) => setTgChatId(e.target.value)}
                placeholder="例如：123456789 或群组 ID -100xxxx"
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">API Base URL</label>
              <input
                type="text"
                value={tgApiBase}
                onChange={(e) => setTgApiBase(e.target.value)}
                placeholder="https://api.telegram.org"
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">代理地址 Proxy URL（可选）</label>
              <input
                type="text"
                value={tgProxyUrl}
                onChange={(e) => setTgProxyUrl(e.target.value)}
                placeholder="例如：http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
                className="input-base font-mono text-xs"
              />
            </div>
          </div>
        </div>

        {/* WeCom Card */}
        <div className="glass-card p-5">
          <div className="mb-5 flex items-center justify-between gap-3 border-b border-slate-200/70 pb-4 dark:border-white/10">
            <div className="flex items-center gap-3">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl border border-emerald-200/80 bg-emerald-50/90 text-emerald-600 dark:border-emerald-400/20 dark:bg-emerald-500/15 dark:text-emerald-300">
                <Building2 className="h-5 w-5" />
              </div>
              <div>
                <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  企业微信 (WeCom)
                </h3>
                <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                  支持群机器人 Webhook 与自建应用消息推送
                </p>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-2.5">
              <span
                className={`text-xs font-medium ${
                  wcEnabled
                    ? 'text-emerald-700 dark:text-emerald-300'
                    : 'text-slate-500 dark:text-slate-400'
                }`}
              >
                {wcEnabled ? '已启用' : '未启用'}
              </span>
              <GlassSwitch
                checked={wcEnabled}
                onChange={setWcEnabled}
                accent="emerald"
                ariaLabel="启用企业微信通知"
              />
            </div>
          </div>

          {/* Mode Switch (Liquid Glass Segmented Track) */}
          <div className="glass-segment-track mb-4">
            <button
              type="button"
              onClick={() => setWcMode('webhook')}
              className={`glass-segment-btn text-xs ${
                wcMode === 'webhook' ? 'glass-segment-btn-active' : ''
              }`}
            >
              群机器人 Webhook
            </button>
            <button
              type="button"
              onClick={() => setWcMode('app')}
              className={`glass-segment-btn text-xs ${
                wcMode === 'app' ? 'glass-segment-btn-active' : ''
              }`}
            >
              自建应用
            </button>
          </div>

          {wcMode === 'webhook' ? (
            <div className="space-y-4">
              <div>
                <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                  <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                    Webhook URL
                  </label>
                  {hasWcWebhook && !wcClearWebhook && (
                    <div className="flex items-center gap-2">
                      <span className="inline-flex items-center rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                        已保存
                      </span>
                      <button
                        type="button"
                        onClick={() => {
                          setWcClearWebhook(true);
                          setWcWebhookUrl('');
                        }}
                        className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-50 hover:text-rose-700 dark:text-rose-400 dark:hover:bg-rose-500/15 dark:hover:text-rose-300"
                      >
                        <Trash2 className="h-3 w-3" />
                        清除
                      </button>
                    </div>
                  )}
                  {wcClearWebhook && (
                    <button
                      type="button"
                      onClick={() => setWcClearWebhook(false)}
                      className="rounded-full px-2 py-0.5 text-[11px] font-medium text-indigo-600 transition-colors hover:bg-indigo-50 hover:text-indigo-700 dark:text-indigo-400 dark:hover:bg-indigo-500/15 dark:hover:text-indigo-300"
                    >
                      撤销清除
                    </button>
                  )}
                </div>
                <input
                  type="password"
                  value={wcWebhookUrl}
                  disabled={wcClearWebhook}
                  onChange={(e) => setWcWebhookUrl(e.target.value)}
                  placeholder={
                    wcClearWebhook
                      ? '保存时将清除 Webhook URL'
                      : hasWcWebhook
                        ? '留空保留已保存 Webhook，输入新值可覆盖'
                        : 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'
                  }
                  className="input-base font-mono text-xs"
                  autoComplete="new-password"
                />
              </div>

              <div className="glass-inset p-4 text-xs leading-relaxed text-slate-600 dark:text-slate-300">
                在企业微信群聊中点击「添加群机器人」获取完整 Webhook 地址。无需配置企业 ID 或应用密钥，开箱即用。
              </div>
            </div>
          ) : (
            <div className="space-y-4">
              <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                <div>
                  <label className="label-base">企业 ID (Corp ID)</label>
                  <input
                    type="text"
                    value={wcCorpId}
                    onChange={(e) => setWcCorpId(e.target.value)}
                    placeholder="wwxxxxxxxxxxxxxxxx"
                    className="input-base font-mono text-xs"
                  />
                </div>
                <div>
                  <label className="label-base">应用 Agent ID</label>
                  <input
                    type="number"
                    value={wcAgentId || ''}
                    onChange={(e) => setWcAgentId(Number(e.target.value))}
                    placeholder="1000002"
                    className="input-base font-mono text-xs"
                  />
                </div>
              </div>

              <div>
                <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                  <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                    应用密钥 (Corp Secret)
                  </label>
                  {hasWcSecret && !wcClearSecret && (
                    <div className="flex items-center gap-2">
                      <span className="inline-flex items-center rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                        已保存
                      </span>
                      <button
                        type="button"
                        onClick={() => {
                          setWcClearSecret(true);
                          setWcCorpSecret('');
                        }}
                        className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-50 hover:text-rose-700 dark:text-rose-400 dark:hover:bg-rose-500/15 dark:hover:text-rose-300"
                      >
                        <Trash2 className="h-3 w-3" />
                        清除
                      </button>
                    </div>
                  )}
                  {wcClearSecret && (
                    <button
                      type="button"
                      onClick={() => setWcClearSecret(false)}
                      className="rounded-full px-2 py-0.5 text-[11px] font-medium text-indigo-600 transition-colors hover:bg-indigo-50 hover:text-indigo-700 dark:text-indigo-400 dark:hover:bg-indigo-500/15 dark:hover:text-indigo-300"
                    >
                      撤销清除
                    </button>
                  )}
                </div>
                <input
                  type="password"
                  value={wcCorpSecret}
                  disabled={wcClearSecret}
                  onChange={(e) => setWcCorpSecret(e.target.value)}
                  placeholder={
                    wcClearSecret
                      ? '保存时将清除 Corp Secret'
                      : hasWcSecret
                        ? '留空保留已保存 Secret，输入新值可覆盖'
                        : '输入自建应用 Secret'
                  }
                  className="input-base font-mono text-xs"
                  autoComplete="new-password"
                />
              </div>

              <div>
                <label className="label-base">接收成员 (ToUser)</label>
                <input
                  type="text"
                  value={wcToUser}
                  onChange={(e) => setWcToUser(e.target.value)}
                  placeholder="@all 或指定成员账号（多个用 | 分隔）"
                  className="input-base font-mono text-xs"
                />
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
