import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import {
  FileText,
  Gauge,
  KeyRound,
  Upload,
  CheckCircle2,
  AlertCircle,
  Save,
  PlugZap,
  Loader2,
  Server,
  Trash2,
  Wand2,
  ShieldCheck,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  OciTestResult,
  RateLimitConfig,
  SanitizedConfig,
} from '../types/api';
import { COMMON_OCI_REGIONS } from '../constants/oci';
import type { ToastKind } from '../components/Toast';

interface AccountPageProps {
  config: SanitizedConfig | null;
  onRefreshConfig: () => Promise<void>;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
}

const KEEP_TOKEN = '__KEEP__';
const CLEAR_TOKEN = '__CLEAR__';

const DEFAULT_RATE_LIMIT: RateLimitConfig = {
  max_requests_per_hour: 60,
  min_request_gap_ms: 1500,
  discover_cache_sec: 600,
  action_cooldown_sec: 30,
  probe_cooldown_sec: 60,
  global_429_cooldown_sec: 900,
};

function lifecycleBadge(state: string): string {
  const upper = (state || '').toUpperCase();
  if (upper === 'RUNNING') {
    return 'border-emerald-200/90 bg-emerald-50/90 text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300';
  }
  if (upper === 'PROVISIONING' || upper === 'STARTING') {
    return 'border-indigo-200/90 bg-indigo-50/90 text-indigo-700 dark:border-indigo-500/30 dark:bg-indigo-500/15 dark:text-indigo-300';
  }
  if (upper === 'STOPPED' || upper === 'STOPPING') {
    return 'border-amber-200/90 bg-amber-50/90 text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300';
  }
  return 'border-slate-200/90 bg-slate-100/80 text-slate-600 dark:border-white/10 dark:bg-white/[0.06] dark:text-slate-300';
}

export function AccountPage({
  config,
  onRefreshConfig,
  onToast,
}: AccountPageProps) {
  const [rawConfig, setRawConfig] = useState('');
  const [parsing, setParsing] = useState(false);

  const [userOcid, setUserOcid] = useState('');
  const [fingerprint, setFingerprint] = useState('');
  const [tenancyOcid, setTenancyOcid] = useState('');
  const [region, setRegion] = useState('ap-tokyo-1');
  const [compartmentId, setCompartmentId] = useState('');

  // Passphrase handling: empty means keep when has_passphrase === true, unless cleared explicitly
  const [passphraseInput, setPassphraseInput] = useState('');
  const [clearPassphrase, setClearPassphrase] = useState(false);

  const [privateKeyPem, setPrivateKeyPem] = useState('');
  const [uploadingKey, setUploadingKey] = useState(false);
  const [savingOci, setSavingOci] = useState(false);

  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<OciTestResult | null>(null);

  const [rateLimit, setRateLimit] =
    useState<RateLimitConfig>(DEFAULT_RATE_LIMIT);
  const [savingRateLimit, setSavingRateLimit] = useState(false);

  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!config) return;
    setUserOcid(config.oci.user_ocid || '');
    setFingerprint(config.oci.fingerprint || '');
    setTenancyOcid(config.oci.tenancy_ocid || '');
    setRegion(config.oci.region || 'ap-tokyo-1');
    setCompartmentId(config.oci.compartment_id || '');
    setPassphraseInput('');
    setClearPassphrase(false);
    if (config.rate_limit) {
      setRateLimit({
        max_requests_per_hour:
          config.rate_limit.max_requests_per_hour ??
          DEFAULT_RATE_LIMIT.max_requests_per_hour,
        min_request_gap_ms:
          config.rate_limit.min_request_gap_ms ??
          DEFAULT_RATE_LIMIT.min_request_gap_ms,
        discover_cache_sec:
          config.rate_limit.discover_cache_sec ??
          DEFAULT_RATE_LIMIT.discover_cache_sec,
        action_cooldown_sec:
          config.rate_limit.action_cooldown_sec ??
          DEFAULT_RATE_LIMIT.action_cooldown_sec,
        probe_cooldown_sec:
          config.rate_limit.probe_cooldown_sec ??
          DEFAULT_RATE_LIMIT.probe_cooldown_sec,
        global_429_cooldown_sec:
          config.rate_limit.global_429_cooldown_sec ??
          DEFAULT_RATE_LIMIT.global_429_cooldown_sec,
      });
    }
  }, [config]);

  const handleParseConfig = async () => {
    if (!rawConfig.trim()) {
      onToast('warning', '请先粘贴 ~/.oci/config 文本内容');
      return;
    }
    setParsing(true);
    try {
      const parsed = await api.parseOciConfig(rawConfig);
      if (parsed.user_ocid) setUserOcid(parsed.user_ocid);
      if (parsed.fingerprint) setFingerprint(parsed.fingerprint);
      if (parsed.tenancy_ocid) setTenancyOcid(parsed.tenancy_ocid);
      if (parsed.region) setRegion(parsed.region);
      onToast('success', '解析成功并已自动填充', '请确认无误后点击「保存 OCI 凭据」');
    } catch (err) {
      onToast('error', '解析配置文件失败', err instanceof Error ? err.message : undefined);
    } finally {
      setParsing(false);
    }
  };

  const handleSaveOci = async () => {
    setSavingOci(true);
    try {
      const hasPass = Boolean(config?.oci.has_passphrase);
      let passphraseValue = passphraseInput;
      if (clearPassphrase) {
        passphraseValue = CLEAR_TOKEN;
      } else if (!passphraseInput && hasPass) {
        passphraseValue = KEEP_TOKEN;
      }

      await api.updateOciConfig({
        user_ocid: userOcid.trim(),
        fingerprint: fingerprint.trim(),
        tenancy_ocid: tenancyOcid.trim(),
        region: region.trim(),
        compartment_id: compartmentId.trim(),
        passphrase: passphraseValue,
      });
      await onRefreshConfig();
      onToast('success', 'OCI 凭据已保存');
    } catch (err) {
      onToast('error', '保存 OCI 凭据失败', err instanceof Error ? err.message : undefined);
    } finally {
      setSavingOci(false);
    }
  };

  const handleSelectPemFile = async (e: ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      setPrivateKeyPem(text);
      onToast('info', `已读取文件：${file.name}`, '请点击「上传并保存私钥」完成入库');
    } catch {
      onToast('error', '读取私钥文件失败');
    } finally {
      e.target.value = '';
    }
  };

  const handleUploadKey = async () => {
    const trimmed = privateKeyPem.trim();
    if (!trimmed) {
      onToast('warning', '请先选择 .pem 文件或粘贴私钥内容');
      return;
    }
    setUploadingKey(true);
    try {
      await api.uploadOciKey(trimmed);
      setPrivateKeyPem('');
      await onRefreshConfig();
      onToast('success', 'API 私钥已安全保存 (0600)');
    } catch (err) {
      onToast('error', '上传私钥失败', err instanceof Error ? err.message : undefined);
    } finally {
      setUploadingKey(false);
    }
  };

  const handleSaveRateLimit = async () => {
    setSavingRateLimit(true);
    try {
      const clamp = (val: number, min: number, max: number, fallback: number) =>
        Number.isFinite(val) ? Math.min(max, Math.max(min, Math.round(val))) : fallback;

      const payload: RateLimitConfig = {
        max_requests_per_hour: clamp(
          Number(rateLimit.max_requests_per_hour),
          0,
          1000,
          DEFAULT_RATE_LIMIT.max_requests_per_hour
        ),
        min_request_gap_ms: clamp(
          Number(rateLimit.min_request_gap_ms),
          500,
          30000,
          DEFAULT_RATE_LIMIT.min_request_gap_ms
        ),
        discover_cache_sec: clamp(
          Number(rateLimit.discover_cache_sec),
          30,
          86400,
          DEFAULT_RATE_LIMIT.discover_cache_sec
        ),
        action_cooldown_sec: clamp(
          Number(rateLimit.action_cooldown_sec),
          5,
          600,
          DEFAULT_RATE_LIMIT.action_cooldown_sec
        ),
        probe_cooldown_sec: clamp(
          Number(rateLimit.probe_cooldown_sec),
          10,
          3600,
          DEFAULT_RATE_LIMIT.probe_cooldown_sec
        ),
        global_429_cooldown_sec: clamp(
          Number(rateLimit.global_429_cooldown_sec),
          60,
          14400,
          DEFAULT_RATE_LIMIT.global_429_cooldown_sec
        ),
      };

      const saved = await api.updateRateLimit(payload);
      setRateLimit(saved);
      await onRefreshConfig();
      onToast('success', '全局频率保护参数已保存');
    } catch (err) {
      onToast(
        'error',
        '保存频率保护参数失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setSavingRateLimit(false);
    }
  };

  const handleTestConnection = async () => {
    setTesting(true);
    try {
      const res = await api.testOci();
      const instances = res.instances ?? [];
      setTestResult({
        ...res,
        instances,
      });
      onToast(
        'success',
        `连接成功：${res.tenancy_name}`,
        `区域 ${res.region}，共检测到 ${instances.length} 台实例`
      );
    } catch (err) {
      onToast('error', 'OCI 连接测试失败', err instanceof Error ? err.message : undefined);
    } finally {
      setTesting(false);
    }
  };

  const hasPrivateKey = Boolean(config?.oci.has_private_key);
  const hasPassphrase = Boolean(config?.oci.has_passphrase);
  const testInstances = testResult?.instances ?? [];

  return (
    <div className="space-y-5">
      {/* Smart Paste Box */}
      <div className="glass-card p-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-indigo-200/80 bg-indigo-50/90 text-indigo-600 dark:border-indigo-400/20 dark:bg-indigo-500/15 dark:text-indigo-300">
              <FileText className="h-4 w-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                智能解析 OCI 配置文件 (~/.oci/config)
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                粘贴控制台生成的配置文本，自动提取 User、Fingerprint、Tenancy 与 Region
              </p>
            </div>
          </div>

          <button
            type="button"
            onClick={handleParseConfig}
            disabled={parsing}
            className="btn-primary py-1.5 text-xs"
          >
            {parsing ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Wand2 className="h-3.5 w-3.5" />
            )}
            解析填充
          </button>
        </div>

        <div className="glass-inset p-4">
          <textarea
            value={rawConfig}
            onChange={(e) => setRawConfig(e.target.value)}
            rows={5}
            placeholder={`将 OCI 控制台生成的配置文件预览直接粘贴到此处，例如：\n[DEFAULT]\nuser=ocid1.user.oc1..xxxx\nfingerprint=aa:bb:cc:...\ntenancy=ocid1.tenancy.oc1..xxxx\nregion=ap-tokyo-1\nkey_file=<path to your private keyfile>`}
            className="input-base font-mono text-xs leading-relaxed"
          />
        </div>
      </div>

      {/* Main Grid: Credentials Form + Private Key Upload */}
      <div className="grid grid-cols-1 gap-5 xl:grid-cols-12">
        {/* OCI Credentials Form */}
        <div className="glass-card p-5 xl:col-span-7">
          <div className="mb-5 flex flex-wrap items-center justify-between gap-3 border-b border-slate-200/70 pb-4 dark:border-white/10">
            <div className="flex items-center gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-indigo-200/80 bg-indigo-50/90 text-indigo-600 dark:border-indigo-400/20 dark:bg-indigo-500/15 dark:text-indigo-300">
                <ShieldCheck className="h-4 w-4" />
              </div>
              <div>
                <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                  OCI API 凭据参数
                </h2>
                <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                  配置身份 OCID、公钥指纹与默认工作区域
                </p>
              </div>
            </div>

            <button
              type="button"
              onClick={handleSaveOci}
              disabled={savingOci}
              className="btn-primary py-1.5 text-xs"
            >
              {savingOci ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Save className="h-3.5 w-3.5" />
              )}
              保存 OCI 凭据
            </button>
          </div>

          <div className="space-y-4">
            <div>
              <label className="label-base">User OCID</label>
              <input
                type="text"
                value={userOcid}
                onChange={(e) => setUserOcid(e.target.value)}
                placeholder="ocid1.user.oc1..aaaaaaaa..."
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">Fingerprint（公钥指纹）</label>
              <input
                type="text"
                value={fingerprint}
                onChange={(e) => setFingerprint(e.target.value)}
                placeholder="aa:bb:cc:dd:ee:ff:..."
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">Tenancy OCID</label>
              <input
                type="text"
                value={tenancyOcid}
                onChange={(e) => setTenancyOcid(e.target.value)}
                placeholder="ocid1.tenancy.oc1..aaaaaaaa..."
                className="input-base font-mono text-xs"
              />
            </div>

            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <div>
                <label className="label-base">默认区域 (Region)</label>
                <input
                  type="text"
                  list="oci-account-regions"
                  value={region}
                  onChange={(e) => setRegion(e.target.value)}
                  placeholder="ap-tokyo-1"
                  className="input-base font-mono text-xs"
                />
                <datalist id="oci-account-regions">
                  {COMMON_OCI_REGIONS.map((r) => (
                    <option key={r.code} value={r.code}>
                      {r.label}
                    </option>
                  ))}
                </datalist>
              </div>

              <div>
                <label className="label-base">
                  Compartment OCID（可选，默认同 Tenancy）
                </label>
                <input
                  type="text"
                  value={compartmentId}
                  onChange={(e) => setCompartmentId(e.target.value)}
                  placeholder="留空则使用根区间 Tenancy OCID"
                  className="input-base font-mono text-xs"
                />
              </div>
            </div>

            <div className="glass-inset p-4">
              <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                <label className="text-xs font-medium text-slate-700 dark:text-slate-300">
                  私钥密码短语 Passphrase（仅加密私钥需要）
                </label>
                {hasPassphrase && !clearPassphrase && (
                  <div className="flex items-center gap-2">
                    <span className="inline-flex items-center rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                      已保存
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setClearPassphrase(true);
                        setPassphraseInput('');
                      }}
                      className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-50 hover:text-rose-700 dark:text-rose-400 dark:hover:bg-rose-500/15 dark:hover:text-rose-300"
                    >
                      <Trash2 className="h-3 w-3" />
                      清除
                    </button>
                  </div>
                )}
                {clearPassphrase && (
                  <button
                    type="button"
                    onClick={() => setClearPassphrase(false)}
                    className="rounded-full px-2 py-0.5 text-[11px] font-medium text-indigo-600 transition-colors hover:bg-indigo-50 hover:text-indigo-700 dark:text-indigo-400 dark:hover:bg-indigo-500/15 dark:hover:text-indigo-300"
                  >
                    撤销清除（保留原值）
                  </button>
                )}
              </div>
              <input
                type="password"
                value={passphraseInput}
                disabled={clearPassphrase}
                onChange={(e) => setPassphraseInput(e.target.value)}
                placeholder={
                  clearPassphrase
                    ? '保存时将清除已存储的 Passphrase'
                    : hasPassphrase
                      ? '已保存（留空则保持不变，输入新值可覆盖）'
                      : '若私钥未加密请留空'
                }
                className="input-base text-xs"
                autoComplete="new-password"
              />
            </div>
          </div>
        </div>

        {/* Private Key Upload Card */}
        <div className="glass-card flex flex-col justify-between p-5 xl:col-span-5">
          <div>
            <div className="mb-5 flex flex-wrap items-center justify-between gap-2 border-b border-slate-200/70 pb-4 dark:border-white/10">
              <div className="flex items-center gap-3">
                <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-violet-200/80 bg-violet-50/90 text-violet-600 dark:border-violet-400/20 dark:bg-violet-500/15 dark:text-violet-300">
                  <KeyRound className="h-4 w-4" />
                </div>
                <div>
                  <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                    API 私钥 (.pem)
                  </h2>
                  <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                    支持本地文件导入或直接粘贴
                  </p>
                </div>
              </div>

              {hasPrivateKey ? (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-1 text-xs font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                  <CheckCircle2 className="h-3.5 w-3.5" />
                  已配置私钥 (0600)
                </span>
              ) : (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-amber-200/90 bg-amber-50/90 px-2.5 py-1 text-xs font-medium text-amber-700 dark:border-amber-500/30 dark:bg-amber-500/15 dark:text-amber-300">
                  <AlertCircle className="h-3.5 w-3.5" />
                  未上传私钥
                </span>
              )}
            </div>

            <div className="glass-inset space-y-3 p-4">
              {config?.oci.key_file_path && (
                <div className="rounded-xl border border-slate-200/80 bg-white/75 px-3 py-2 font-mono text-[11px] text-slate-600 dark:border-white/10 dark:bg-slate-950/50 dark:text-slate-300">
                  <span className="text-slate-400 dark:text-slate-500">服务端路径：</span>
                  <span className="break-all">{config.oci.key_file_path}</span>
                </div>
              )}

              <div className="flex items-center gap-2">
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".pem,.key,.txt"
                  onChange={handleSelectPemFile}
                  className="hidden"
                />
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className="btn-secondary w-full py-2 text-xs"
                >
                  <Upload className="h-3.5 w-3.5" />
                  选择本地 .pem 私钥文件
                </button>
              </div>

              <textarea
                value={privateKeyPem}
                onChange={(e) => setPrivateKeyPem(e.target.value)}
                rows={7}
                placeholder={`-----BEGIN PRIVATE KEY-----\n在此粘贴 PEM 格式私钥内容，或点击上方按钮从本地文件加载...\n-----END PRIVATE KEY-----`}
                className="input-base font-mono text-xs leading-relaxed"
              />
            </div>
          </div>

          <div className="mt-4 flex flex-wrap items-center justify-between gap-2 pt-1">
            <span className="text-[11px] text-slate-500 dark:text-slate-400">
              私钥上传后将以 0600 权限落盘，不回显明文
            </span>
            <button
              type="button"
              onClick={handleUploadKey}
              disabled={uploadingKey || !privateKeyPem.trim()}
              className="btn-primary shrink-0 py-1.5 text-xs"
            >
              {uploadingKey ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <KeyRound className="h-3.5 w-3.5" />
              )}
              上传并保存私钥
            </button>
          </div>
        </div>
      </div>

      {/* Global OCI Rate Limit Protection Card */}
      <div className="glass-card p-5">
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3 border-b border-slate-200/70 pb-4 dark:border-white/10">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-indigo-200/80 bg-indigo-50/90 text-indigo-600 dark:border-indigo-400/20 dark:bg-indigo-500/15 dark:text-indigo-300">
              <Gauge className="h-4 w-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                全局 OCI 访问频率保护
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                统一约束所有 OCI 接口调用预算、请求错峰、资源缓存与 429 熔断冷却时长
              </p>
            </div>
          </div>

          <button
            type="button"
            onClick={handleSaveRateLimit}
            disabled={savingRateLimit}
            className="btn-primary py-1.5 text-xs"
          >
            {savingRateLimit ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Save className="h-3.5 w-3.5" />
            )}
            保存频率保护
          </button>
        </div>

        <div className="glass-inset grid grid-cols-1 gap-4 p-4 sm:grid-cols-2 lg:grid-cols-3">
          <div>
            <label className="label-base">每小时最大 OCI 请求数</label>
            <input
              type="number"
              min={0}
              max={1000}
              step={1}
              value={rateLimit.max_requests_per_hour}
              onChange={(e) =>
                setRateLimit((prev) => ({
                  ...prev,
                  max_requests_per_hour: Number(e.target.value),
                }))
              }
              className="input-base font-mono text-xs"
            />
            <p className="mt-1.5 text-[11px] leading-relaxed text-slate-500 dark:text-slate-400">
              覆盖下单、查实例、探测、预检等所有 OCI 接口；0 为不限
            </p>
          </div>

          <div>
            <label className="label-base">全局最小请求错峰间隔 (ms)</label>
            <input
              type="number"
              min={500}
              max={30000}
              step={100}
              value={rateLimit.min_request_gap_ms}
              onChange={(e) =>
                setRateLimit((prev) => ({
                  ...prev,
                  min_request_gap_ms: Number(e.target.value),
                }))
              }
              className="input-base font-mono text-xs"
            />
            <p className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
              范围 500~30000 ms，默认 1500 ms
            </p>
          </div>

          <div>
            <label className="label-base">云端资源缓存时长 (秒)</label>
            <input
              type="number"
              min={30}
              max={86400}
              step={30}
              value={rateLimit.discover_cache_sec}
              onChange={(e) =>
                setRateLimit((prev) => ({
                  ...prev,
                  discover_cache_sec: Number(e.target.value),
                }))
              }
              className="input-base font-mono text-xs"
            />
            <p className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
              范围 30~86400 秒，默认 600 秒（10 分钟）
            </p>
          </div>

          <div>
            <label className="label-base">测试/预检冷却 (秒)</label>
            <input
              type="number"
              min={5}
              max={600}
              step={5}
              value={rateLimit.action_cooldown_sec}
              onChange={(e) =>
                setRateLimit((prev) => ({
                  ...prev,
                  action_cooldown_sec: Number(e.target.value),
                }))
              }
              className="input-base font-mono text-xs"
            />
            <p className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
              范围 5~600 秒，默认 30 秒
            </p>
          </div>

          <div>
            <label className="label-base">手动探测冷却 (秒)</label>
            <input
              type="number"
              min={10}
              max={3600}
              step={10}
              value={rateLimit.probe_cooldown_sec}
              onChange={(e) =>
                setRateLimit((prev) => ({
                  ...prev,
                  probe_cooldown_sec: Number(e.target.value),
                }))
              }
              className="input-base font-mono text-xs"
            />
            <p className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
              范围 10~3600 秒，默认 60 秒
            </p>
          </div>

          <div>
            <label className="label-base">全局 429 熔断冷却 (秒)</label>
            <input
              type="number"
              min={60}
              max={14400}
              step={60}
              value={rateLimit.global_429_cooldown_sec}
              onChange={(e) =>
                setRateLimit((prev) => ({
                  ...prev,
                  global_429_cooldown_sec: Number(e.target.value),
                }))
              }
              className="input-base font-mono text-xs"
            />
            <p className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
              范围 60~14400 秒，默认 900 秒（15 分钟）
            </p>
          </div>
        </div>
      </div>

      {/* Test Connection & Existing Instances Table */}
      <div className="glass-card p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl border border-emerald-200/80 bg-emerald-50/90 text-emerald-600 dark:border-emerald-400/20 dark:bg-emerald-500/15 dark:text-emerald-300">
              <Server className="h-4 w-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                凭据连通性测试与现有实例列表
              </h2>
              <p className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
                验证当前已保存的 OCI 凭据与私钥是否能正常访问 Tenancy 并拉取实例列表
              </p>
            </div>
          </div>

          <button
            type="button"
            onClick={handleTestConnection}
            disabled={testing}
            className="btn-emerald"
          >
            {testing ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <PlugZap className="h-4 w-4" />
            )}
            测试连接
          </button>
        </div>

        {testResult && (
          <div className="mt-5 space-y-4">
            <div className="glass-inset flex flex-wrap items-center gap-x-5 gap-y-2.5 p-4 text-xs">
              <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-200/90 bg-emerald-50/90 px-2.5 py-1 font-medium text-emerald-700 dark:border-emerald-500/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                <CheckCircle2 className="h-3.5 w-3.5" />
                连接验证通过
              </span>

              <span className="text-slate-600 dark:text-slate-300">
                Tenancy 名称：
                <strong className="font-semibold text-slate-900 dark:text-slate-100">
                  {testResult.tenancy_name}
                </strong>
              </span>

              <span className="text-slate-600 dark:text-slate-300">
                Region：
                <code className="ml-1 rounded-md border border-indigo-200/70 bg-indigo-50/80 px-1.5 py-0.5 font-mono text-indigo-700 dark:border-indigo-400/20 dark:bg-indigo-500/15 dark:text-indigo-300">
                  {testResult.region}
                </code>
              </span>

              <span className="text-slate-600 dark:text-slate-300">
                实例数量：
                <strong className="font-mono font-semibold text-slate-900 dark:text-slate-100">
                  {testInstances.length}
                </strong>
              </span>
            </div>

            <div className="overflow-x-auto rounded-[18px] border border-slate-200/70 bg-white/60 backdrop-blur-md dark:border-white/10 dark:bg-slate-950/35">
              <table className="w-full text-left text-xs">
                <thead className="border-b border-slate-200/70 bg-slate-100/70 text-slate-500 dark:border-white/10 dark:bg-white/[0.04] dark:text-slate-400">
                  <tr>
                    <th className="px-4 py-3 font-medium">实例名称</th>
                    <th className="px-4 py-3 font-medium">状态</th>
                    <th className="px-4 py-3 font-medium">规格 (Shape)</th>
                    <th className="px-4 py-3 font-medium">可用域 (AD)</th>
                    <th className="px-4 py-3 font-medium">公网 IP</th>
                    <th className="px-4 py-3 font-medium">内网 IP</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-200/70 dark:divide-white/10">
                  {testInstances.length === 0 ? (
                    <tr>
                      <td
                        colSpan={6}
                        className="px-4 py-9 text-center text-slate-500 dark:text-slate-400"
                      >
                        当前区域下暂无已创建的计算实例
                      </td>
                    </tr>
                  ) : (
                    testInstances.map((inst) => (
                      <tr
                        key={inst.id}
                        className="transition-colors hover:bg-white/80 dark:hover:bg-white/[0.04]"
                      >
                        <td className="px-4 py-3 font-medium text-slate-900 dark:text-slate-100">
                          {inst.display_name}
                        </td>
                        <td className="px-4 py-3">
                          <span
                            className={`inline-flex rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${lifecycleBadge(inst.lifecycle_state)}`}
                          >
                            {inst.lifecycle_state}
                          </span>
                        </td>
                        <td className="px-4 py-3 font-mono text-slate-700 dark:text-slate-300">
                          {inst.shape}
                        </td>
                        <td className="px-4 py-3 font-mono text-slate-500 dark:text-slate-400">
                          {inst.availability_domain}
                        </td>
                        <td className="px-4 py-3 font-mono">
                          {inst.public_ip ? (
                            <span className="font-medium text-emerald-700 dark:text-emerald-300">
                              {inst.public_ip}
                            </span>
                          ) : (
                            <span className="text-slate-400 dark:text-slate-500">—</span>
                          )}
                        </td>
                        <td className="px-4 py-3 font-mono text-slate-600 dark:text-slate-400">
                          {inst.private_ip || '—'}
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
