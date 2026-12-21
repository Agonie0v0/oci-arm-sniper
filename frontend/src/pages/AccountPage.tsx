import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import {
  FileText,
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
} from 'lucide-react';
import { api } from '../api/client';
import type { OciTestResult, SanitizedConfig } from '../types/api';
import { COMMON_OCI_REGIONS } from '../constants/oci';
import type { ToastKind } from '../components/Toast';

interface AccountPageProps {
  config: SanitizedConfig | null;
  onRefreshConfig: () => Promise<void>;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
}

const KEEP_TOKEN = '__KEEP__';
const CLEAR_TOKEN = '__CLEAR__';

function lifecycleBadge(state: string): string {
  const upper = (state || '').toUpperCase();
  if (upper === 'RUNNING') {
    return 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300';
  }
  if (upper === 'PROVISIONING' || upper === 'STARTING') {
    return 'border-indigo-500/40 bg-indigo-500/15 text-indigo-300';
  }
  if (upper === 'STOPPED' || upper === 'STOPPING') {
    return 'border-amber-500/40 bg-amber-500/15 text-amber-300';
  }
  return 'border-slate-700 bg-slate-800 text-slate-300';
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

  const handleTestConnection = async () => {
    setTesting(true);
    try {
      const res = await api.testOci();
      setTestResult({
        ...res,
        instances: res.instances ?? [],
      });
      onToast(
        'success',
        `连接成功：${res.tenancy_name}`,
        `区域 ${res.region}，共检测到 ${res.instances.length} 台实例`
      );
    } catch (err) {
      onToast('error', 'OCI 连接测试失败', err instanceof Error ? err.message : undefined);
    } finally {
      setTesting(false);
    }
  };

  const hasPrivateKey = Boolean(config?.oci.has_private_key);
  const hasPassphrase = Boolean(config?.oci.has_passphrase);

  return (
    <div className="space-y-5">
      {/* Smart Paste Box */}
      <div className="card p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <FileText className="h-4 w-4 text-indigo-400" />
            <h2 className="text-sm font-semibold text-slate-100">
              智能解析 OCI 配置文件 (~/.oci/config)
            </h2>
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

        <textarea
          value={rawConfig}
          onChange={(e) => setRawConfig(e.target.value)}
          rows={5}
          placeholder={`将 OCI 控制台生成的配置文件预览直接粘贴到此处，例如：\n[DEFAULT]\nuser=ocid1.user.oc1..xxxx\nfingerprint=aa:bb:cc:...\ntenancy=ocid1.tenancy.oc1..xxxx\nregion=ap-tokyo-1\nkey_file=<path to your private keyfile>`}
          className="input-base font-mono text-xs"
        />
      </div>

      {/* Main Grid: Credentials Form + Private Key Upload */}
      <div className="grid grid-cols-1 gap-5 xl:grid-cols-12">
        {/* OCI Credentials Form */}
        <div className="card p-5 xl:col-span-7">
          <div className="mb-4 flex items-center justify-between">
            <h2 className="text-sm font-semibold text-slate-100">
              OCI API 凭据参数
            </h2>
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

            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label className="text-xs font-medium text-slate-300">
                  私钥密码短语 Passphrase（仅加密私钥需要）
                </label>
                {hasPassphrase && !clearPassphrase && (
                  <div className="flex items-center gap-2">
                    <span className="rounded bg-emerald-500/15 px-2 py-0.5 text-[11px] text-emerald-300">
                      已保存
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setClearPassphrase(true);
                        setPassphraseInput('');
                      }}
                      className="inline-flex items-center gap-1 text-[11px] text-rose-400 hover:text-rose-300"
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
                    className="text-[11px] text-indigo-400 hover:text-indigo-300"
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
        <div className="card flex flex-col justify-between p-5 xl:col-span-5">
          <div>
            <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <KeyRound className="h-4 w-4 text-indigo-400" />
                <h2 className="text-sm font-semibold text-slate-100">
                  API 私钥 (.pem)
                </h2>
              </div>
              {hasPrivateKey ? (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/40 bg-emerald-500/15 px-2.5 py-0.5 text-xs font-medium text-emerald-300">
                  <CheckCircle2 className="h-3.5 w-3.5" />
                  已配置私钥 (0600)
                </span>
              ) : (
                <span className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/40 bg-amber-500/15 px-2.5 py-0.5 text-xs font-medium text-amber-300">
                  <AlertCircle className="h-3.5 w-3.5" />
                  未上传私钥
                </span>
              )}
            </div>

            {config?.oci.key_file_path && (
              <div className="mb-3 rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 font-mono text-[11px] text-slate-400">
                服务端路径：{config.oci.key_file_path}
              </div>
            )}

            <div className="mb-3 flex items-center gap-2">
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
              className="input-base font-mono text-xs"
            />
          </div>

          <div className="mt-4 flex items-center justify-between gap-2">
            <span className="text-[11px] text-slate-500">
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

      {/* Test Connection & Existing Instances Table */}
      <div className="card p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 text-sm font-semibold text-slate-100">
              <Server className="h-4 w-4 text-indigo-400" />
              凭据连通性测试与现有实例列表
            </h2>
            <p className="mt-0.5 text-xs text-slate-400">
              验证当前已保存的 OCI 凭据与私钥是否能正常访问 Tenancy 并拉取实例列表
            </p>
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
          <div className="mt-4 space-y-4">
            <div className="flex flex-wrap items-center gap-4 rounded-lg border border-emerald-500/30 bg-emerald-950/20 px-4 py-3 text-xs">
              <div className="flex items-center gap-2 text-emerald-300">
                <CheckCircle2 className="h-4 w-4" />
                <span className="font-medium">连接验证通过</span>
              </div>
              <span className="text-slate-300">
                Tenancy 名称：
                <strong className="font-semibold text-slate-100">
                  {testResult.tenancy_name}
                </strong>
              </span>
              <span className="text-slate-300">
                Region：
                <code className="font-mono text-indigo-300">
                  {testResult.region}
                </code>
              </span>
              <span className="text-slate-300">
                实例数量：
                <strong className="font-mono text-slate-100">
                  {testResult.instances.length}
                </strong>
              </span>
            </div>

            <div className="overflow-x-auto rounded-lg border border-slate-800">
              <table className="w-full text-left text-xs">
                <thead className="border-b border-slate-800 bg-slate-950/80 text-slate-400">
                  <tr>
                    <th className="px-3.5 py-2.5 font-medium">实例名称</th>
                    <th className="px-3.5 py-2.5 font-medium">状态</th>
                    <th className="px-3.5 py-2.5 font-medium">规格 (Shape)</th>
                    <th className="px-3.5 py-2.5 font-medium">可用域 (AD)</th>
                    <th className="px-3.5 py-2.5 font-medium">公网 IP</th>
                    <th className="px-3.5 py-2.5 font-medium">内网 IP</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-800/80 bg-slate-900/40">
                  {testResult.instances.length === 0 ? (
                    <tr>
                      <td
                        colSpan={6}
                        className="px-4 py-8 text-center text-slate-500"
                      >
                        当前区域下暂无已创建的计算实例
                      </td>
                    </tr>
                  ) : (
                    testResult.instances.map((inst) => (
                      <tr
                        key={inst.id}
                        className="transition-colors hover:bg-slate-800/40"
                      >
                        <td className="px-3.5 py-2.5 font-medium text-slate-100">
                          {inst.display_name}
                        </td>
                        <td className="px-3.5 py-2.5">
                          <span
                            className={`inline-flex rounded-full border px-2 py-0.5 text-[11px] font-medium ${lifecycleBadge(inst.lifecycle_state)}`}
                          >
                            {inst.lifecycle_state}
                          </span>
                        </td>
                        <td className="px-3.5 py-2.5 font-mono text-slate-300">
                          {inst.shape}
                        </td>
                        <td className="px-3.5 py-2.5 font-mono text-slate-400">
                          {inst.availability_domain}
                        </td>
                        <td className="px-3.5 py-2.5 font-mono text-emerald-300">
                          {inst.public_ip || '—'}
                        </td>
                        <td className="px-3.5 py-2.5 font-mono text-slate-400">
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
