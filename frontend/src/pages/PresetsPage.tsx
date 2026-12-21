import { useEffect, useMemo, useState } from 'react';
import {
  Plus,
  Copy,
  Trash2,
  CheckCircle2,
  Radar,
  Cpu,
  Globe,
  KeyRound,
  Download,
  Timer,
  Save,
  RotateCcw,
  Loader2,
  Edit3,
  List,
  Sparkles,
  Check,
  AlertTriangle,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  OciDiscoverResult,
  Preset,
  SanitizedConfig,
  SshKeyPair,
} from '../types/api';
import {
  COMMON_OCI_REGIONS,
  DEFAULT_FAULT_DOMAINS,
  RETRY_TEMPLATES,
  SPEC_TEMPLATES,
  createEmptyPreset,
} from '../constants/oci';
import type { ToastKind } from '../components/Toast';
import {
  copyToClipboard,
  downloadTextFile,
  formatShortDate,
} from '../utils/format';

interface PresetsPageProps {
  config: SanitizedConfig | null;
  onRefreshConfig: () => Promise<void>;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
}

type OsFilter = 'ALL' | 'Ubuntu' | 'Oracle Linux' | 'Debian';

const OS_FILTERS: Array<{ value: OsFilter; label: string }> = [
  { value: 'ALL', label: '全部' },
  { value: 'Ubuntu', label: 'Ubuntu' },
  { value: 'Oracle Linux', label: 'Oracle Linux' },
  { value: 'Debian', label: 'Debian' },
];

function clonePreset(p: Preset): Preset {
  return {
    ...p,
    availability_domains: [...(p.availability_domains || [])],
    retry: { ...p.retry },
  };
}

export function PresetsPage({
  config,
  onRefreshConfig,
  onToast,
}: PresetsPageProps) {
  const presets = config?.presets ?? [];
  const activePresetId = config?.active_preset_id ?? '';
  const defaultRegion = config?.oci.region || 'ap-tokyo-1';

  const [selectedId, setSelectedId] = useState<string>('');
  const [isCreatingNew, setIsCreatingNew] = useState(false);
  const [draft, setDraft] = useState<Preset>(() =>
    createEmptyPreset(defaultRegion)
  );

  // Cloud resource discovery state
  const [discovering, setDiscovering] = useState(false);
  const [discovered, setDiscovered] = useState<OciDiscoverResult | null>(null);
  const [customRegionMode, setCustomRegionMode] = useState(false);
  const [manualSubnetMode, setManualSubnetMode] = useState(false);
  const [manualImageMode, setManualImageMode] = useState(false);
  const [manualAdInput, setManualAdInput] = useState('');
  const [osFilter, setOsFilter] = useState<OsFilter>('ALL');

  // SSH Key generation state
  const [generatingSsh, setGeneratingSsh] = useState(false);
  const [generatedKeyPair, setGeneratedKeyPair] = useState<SshKeyPair | null>(
    null
  );
  const [copiedPrivKey, setCopiedPrivKey] = useState(false);

  // Actions busy flags
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);

  // Sync initial selection when config loads
  useEffect(() => {
    if (!config) return;
    if (isCreatingNew) return;
    if (selectedId && presets.some((p) => p.id === selectedId)) {
      return;
    }
    const target =
      presets.find((p) => p.id === activePresetId) ?? presets[0] ?? null;
    if (target) {
      setSelectedId(target.id);
      setDraft(clonePreset(target));
      setCustomRegionMode(
        !COMMON_OCI_REGIONS.some((r) => r.code === target.region)
      );
    } else {
      setIsCreatingNew(true);
      setSelectedId('');
      setDraft(createEmptyPreset(defaultRegion));
    }
  }, [config, presets, activePresetId, selectedId, isCreatingNew, defaultRegion]);

  const selectPreset = (preset: Preset) => {
    setIsCreatingNew(false);
    setSelectedId(preset.id);
    setDraft(clonePreset(preset));
    setGeneratedKeyPair(null);
    setCustomRegionMode(
      Boolean(preset.region) &&
        !COMMON_OCI_REGIONS.some((r) => r.code === preset.region)
    );
  };

  const handleStartNew = () => {
    setIsCreatingNew(true);
    setSelectedId('');
    const empty = createEmptyPreset(defaultRegion);
    setDraft(empty);
    setGeneratedKeyPair(null);
    setCustomRegionMode(
      !COMMON_OCI_REGIONS.some((r) => r.code === empty.region)
    );
  };

  const handleDuplicate = (preset: Preset) => {
    setIsCreatingNew(true);
    setSelectedId('');
    const copy = clonePreset(preset);
    copy.id = '';
    copy.name = `${preset.name} (副本)`;
    setDraft(copy);
    setGeneratedKeyPair(null);
    onToast('info', '已复制方案到编辑器', '修改参数后点击「保存方案」创建');
  };

  const handleDelete = async (preset: Preset) => {
    if (!window.confirm(`确定要删除方案「${preset.name}」吗？此操作不可撤销。`)) {
      return;
    }
    setBusyId(preset.id);
    try {
      await api.deletePreset(preset.id);
      if (selectedId === preset.id) {
        setSelectedId('');
        setIsCreatingNew(false);
      }
      await onRefreshConfig();
      onToast('success', `已删除方案「${preset.name}」`);
    } catch (err) {
      onToast('error', '删除方案失败', err instanceof Error ? err.message : undefined);
    } finally {
      setBusyId(null);
    }
  };

  const handleActivate = async (preset: Preset) => {
    if (preset.id === activePresetId) return;
    setBusyId(preset.id);
    try {
      const res = await api.activatePreset(preset.id);
      await onRefreshConfig();
      onToast(
        'success',
        `已设为激活方案：${preset.name}`,
        res.restarted ? '运行中的抢机任务已热重启应用新方案' : undefined
      );
    } catch (err) {
      onToast('error', '切换激活方案失败', err instanceof Error ? err.message : undefined);
    } finally {
      setBusyId(null);
    }
  };

  const handleDiscover = async () => {
    setDiscovering(true);
    try {
      const res = await api.discoverOci({
        region: draft.region.trim() || undefined,
        shape: draft.shape.trim() || undefined,
      });
      const ads = res.availability_domains ?? [];
      const subnets = res.subnets ?? [];
      const images = res.images ?? [];
      setDiscovered({
        ...res,
        availability_domains: ads,
        fault_domains: res.fault_domains ?? [],
        subnets,
        images,
        instances: res.instances ?? [],
      });
      setManualSubnetMode(false);
      setManualImageMode(false);

      // Auto-populate empty fields gracefully
      setDraft((prev) => {
        const next = {
          ...prev,
          availability_domains: [...(prev.availability_domains ?? [])],
        };
        if (next.availability_domains.length === 0 && ads.length > 0) {
          next.availability_domains = [...ads];
        }
        if (!next.subnet_id && subnets.length > 0) {
          const pub = subnets.find((s) => !s.prohibit_public_ip);
          next.subnet_id = (pub ?? subnets[0]).id;
        }
        if (!next.image_id && images.length > 0) {
          const sorted = [...images].sort((a, b) =>
            (b.time_created || '').localeCompare(a.time_created || '')
          );
          const ubuntu = sorted.find((img) =>
            img.operating_system.toLowerCase().includes('ubuntu')
          );
          next.image_id = (ubuntu ?? sorted[0]).id;
        }
        return next;
      });

      onToast(
        'success',
        `云端资源探测完成 (${res.region})`,
        `发现 ${ads.length} 个 AD、${subnets.length} 个 Subnet、${images.length} 个镜像`
      );
    } catch (err) {
      onToast('error', '云端资源探测失败', err instanceof Error ? err.message : undefined);
    } finally {
      setDiscovering(false);
    }
  };

  const handleGenerateSsh = async () => {
    setGeneratingSsh(true);
    try {
      const pair = await api.generateSshKey();
      setGeneratedKeyPair(pair);
      setDraft((prev) => ({ ...prev, ssh_public_key: pair.public_key }));
      onToast(
        'success',
        '已生成 Ed25519 密钥对',
        '公钥已自动填入，请立即下载并妥善保存私钥 .pem 文件'
      );
    } catch (err) {
      onToast('error', '生成 SSH 密钥对失败', err instanceof Error ? err.message : undefined);
    } finally {
      setGeneratingSsh(false);
    }
  };

  const handleSave = async () => {
    if (!draft.name.trim()) {
      onToast('warning', '请填写方案名称');
      return;
    }
    if (!draft.region.trim()) {
      onToast('warning', '请指定目标区域 (Region)');
      return;
    }

    setSaving(true);
    try {
      const payload: Preset = {
        ...draft,
        name: draft.name.trim(),
        description: draft.description.trim(),
        display_name: draft.display_name.trim() || 'oci-arm-node',
        region: draft.region.trim(),
        shape: draft.shape.trim() || 'VM.Standard.A1.Flex',
        ocpus: Number(draft.ocpus) || 1,
        memory_in_gbs: Number(draft.memory_in_gbs) || 1,
        boot_volume_size_in_gbs: Number(draft.boot_volume_size_in_gbs) || 50,
        subnet_id: draft.subnet_id.trim(),
        image_id: draft.image_id.trim(),
        ssh_public_key: draft.ssh_public_key.trim(),
        retry: {
          max_hours: Number(draft.retry.max_hours) || 72,
          min_interval_sec: Number(draft.retry.min_interval_sec) || 60,
          max_interval_sec: Number(draft.retry.max_interval_sec) || 120,
          max_429_streak: Number(draft.retry.max_429_streak) || 6,
          backoff_429_base_sec: Number(draft.retry.backoff_429_base_sec) || 300,
          max_network_error_streak:
            Number(draft.retry.max_network_error_streak) || 10,
        },
      };

      if (isCreatingNew || !draft.id) {
        const res = await api.createPreset(payload);
        setIsCreatingNew(false);
        setSelectedId(res.preset.id);
        setDraft(clonePreset(res.preset));
        await onRefreshConfig();
        onToast('success', `新方案「${res.preset.name}」已创建`);
      } else {
        const res = await api.updatePreset(draft.id, payload);
        setDraft(clonePreset(res.preset));
        await onRefreshConfig();
        onToast(
          'success',
          `方案「${res.preset.name}」已保存`,
          res.restarted ? '当前正在运行的抢机任务已热重启应用最新配置' : undefined
        );
      }
    } catch (err) {
      onToast('error', '保存方案失败', err instanceof Error ? err.message : undefined);
    } finally {
      setSaving(false);
    }
  };

  const handleReset = () => {
    if (isCreatingNew) {
      setDraft(createEmptyPreset(defaultRegion));
      return;
    }
    const orig = presets.find((p) => p.id === selectedId);
    if (orig) {
      setDraft(clonePreset(orig));
      onToast('info', '已还原未保存的修改');
    }
  };

  // Merged AD options (discovered + already chosen)
  const allAdOptions = useMemo(() => {
    const set = new Set<string>();
    discovered?.availability_domains.forEach((ad) => set.add(ad));
    draft.availability_domains.forEach((ad) => set.add(ad));
    return Array.from(set);
  }, [discovered, draft.availability_domains]);

  const faultDomainOptions = useMemo(() => {
    if (discovered && discovered.fault_domains.length > 0) {
      return discovered.fault_domains;
    }
    return DEFAULT_FAULT_DOMAINS;
  }, [discovered]);

  // Filtered & sorted images (newest first)
  const filteredImages = useMemo(() => {
    const raw = discovered?.images ?? [];
    const sorted = [...raw].sort((a, b) =>
      (b.time_created || '').localeCompare(a.time_created || '')
    );
    if (osFilter === 'ALL') return sorted;
    const kw = osFilter.toLowerCase();
    return sorted.filter(
      (img) =>
        img.operating_system.toLowerCase().includes(kw) ||
        img.display_name.toLowerCase().includes(kw)
    );
  }, [discovered, osFilter]);

  const toggleAd = (ad: string) => {
    setDraft((prev) => {
      const exists = prev.availability_domains.includes(ad);
      return {
        ...prev,
        availability_domains: exists
          ? prev.availability_domains.filter((item) => item !== ad)
          : [...prev.availability_domains, ad],
      };
    });
  };

  const addManualAd = () => {
    const val = manualAdInput.trim();
    if (!val) return;
    if (!draft.availability_domains.includes(val)) {
      setDraft((prev) => ({
        ...prev,
        availability_domains: [...prev.availability_domains, val],
      }));
    }
    setManualAdInput('');
  };

  const hasSubnets = Boolean(discovered && discovered.subnets.length > 0);
  const hasImages = Boolean(discovered && discovered.images.length > 0);
  const showSubnetDropdown = hasSubnets && !manualSubnetMode;
  const showImageDropdown = hasImages && !manualImageMode;

  return (
    <div className="grid grid-cols-1 gap-5 xl:grid-cols-12">
      {/* Left Column: Saved Presets List */}
      <div className="xl:col-span-4">
        <div className="card p-4">
          <div className="mb-3.5 flex items-center justify-between">
            <div>
              <h2 className="text-sm font-semibold text-slate-100">
                已保存配置方案
              </h2>
              <p className="text-xs text-slate-400">
                共 {presets.length} 个方案，可一键切换激活
              </p>
            </div>
            <button
              type="button"
              onClick={handleStartNew}
              className="btn-primary px-3 py-1.5 text-xs"
            >
              <Plus className="h-3.5 w-3.5" />
              新建方案
            </button>
          </div>

          <div className="space-y-2.5">
            {isCreatingNew && (
              <div className="rounded-xl border border-indigo-500/60 bg-indigo-500/10 p-3">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-semibold text-indigo-300">
                    正在创建新方案...
                  </span>
                  <span className="rounded bg-indigo-500/20 px-1.5 py-0.5 text-[10px] text-indigo-200">
                    未保存
                  </span>
                </div>
                <p className="mt-1 truncate text-xs text-slate-400">
                  {draft.name || '未命名方案'} · {draft.region}
                </p>
              </div>
            )}

            {presets.length === 0 && !isCreatingNew && (
              <div className="rounded-xl border border-dashed border-slate-700 py-8 text-center text-xs text-slate-500">
                暂无配置方案，点击右上角「新建方案」开始配置
              </div>
            )}

            {presets.map((preset) => {
              const isSelected = !isCreatingNew && selectedId === preset.id;
              const isActive = preset.id === activePresetId;
              const isBusy = busyId === preset.id;
              return (
                <div
                  key={preset.id}
                  onClick={() => selectPreset(preset)}
                  className={`cursor-pointer rounded-xl border p-3.5 transition-all ${
                    isSelected
                      ? 'border-indigo-500/70 bg-indigo-500/10 shadow-md shadow-indigo-950/30'
                      : 'border-slate-800 bg-slate-950/50 hover:border-slate-700 hover:bg-slate-900/80'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="truncate text-sm font-semibold text-slate-100">
                          {preset.name}
                        </span>
                        {isActive && (
                          <span className="inline-flex shrink-0 items-center gap-1 rounded-full border border-emerald-500/40 bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-300">
                            <CheckCircle2 className="h-3 w-3" />
                            当前激活
                          </span>
                        )}
                      </div>
                      {preset.description && (
                        <p className="mt-0.5 truncate text-xs text-slate-400">
                          {preset.description}
                        </p>
                      )}
                    </div>
                  </div>

                  <div className="mt-2.5 flex flex-wrap items-center gap-1.5 font-mono text-[11px] text-slate-400">
                    <span className="rounded bg-slate-800/90 px-1.5 py-0.5 text-slate-300">
                      {preset.region}
                    </span>
                    <span className="rounded bg-slate-800/90 px-1.5 py-0.5 text-indigo-300">
                      {preset.ocpus}C / {preset.memory_in_gbs}G /{' '}
                      {preset.boot_volume_size_in_gbs}G
                    </span>
                    <span className="rounded bg-slate-800/90 px-1.5 py-0.5">
                      {preset.retry.min_interval_sec}-{preset.retry.max_interval_sec}s
                    </span>
                  </div>

                  {/* Quick Actions */}
                  <div
                    className="mt-3 flex flex-wrap items-center gap-1.5 border-t border-slate-800/80 pt-2.5"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {!isActive && (
                      <button
                        type="button"
                        disabled={isBusy}
                        onClick={() => handleActivate(preset)}
                        className="inline-flex items-center gap-1 rounded-md border border-emerald-500/35 bg-emerald-500/10 px-2 py-1 text-[11px] font-medium text-emerald-300 transition-colors hover:bg-emerald-500/20 disabled:opacity-50"
                      >
                        {isBusy ? (
                          <Loader2 className="h-3 w-3 animate-spin" />
                        ) : (
                          <CheckCircle2 className="h-3 w-3" />
                        )}
                        设为激活
                      </button>
                    )}

                    <button
                      type="button"
                      onClick={() => handleDuplicate(preset)}
                      className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800/80 px-2 py-1 text-[11px] text-slate-300 transition-colors hover:bg-slate-700 hover:text-white"
                    >
                      <Copy className="h-3 w-3" />
                      复制
                    </button>

                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => handleDelete(preset)}
                      className="ml-auto inline-flex items-center gap-1 rounded-md border border-slate-800 bg-slate-900 px-2 py-1 text-[11px] text-slate-400 transition-colors hover:border-rose-500/40 hover:bg-rose-500/15 hover:text-rose-300 disabled:opacity-50"
                    >
                      <Trash2 className="h-3 w-3" />
                      删除
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      </div>

      {/* Right Column: Rich Preset Editor */}
      <div className="space-y-5 xl:col-span-8">
        {/* Top Editor Action Bar */}
        <div className="card flex flex-wrap items-center justify-between gap-3 p-4">
          <div>
            <h2 className="text-base font-semibold text-slate-100">
              {isCreatingNew ? '新建配置方案' : `编辑方案：${draft.name || '未命名'}`}
            </h2>
            <p className="text-xs text-slate-400">
              配置实例规格、云端网络镜像资源、SSH 密钥与抢机重试策略
            </p>
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={handleReset}
              disabled={saving}
              className="btn-secondary py-1.5 text-xs"
            >
              <RotateCcw className="h-3.5 w-3.5" />
              重置
            </button>
            <button
              type="button"
              onClick={handleSave}
              disabled={saving}
              className="btn-primary py-1.5 text-xs"
            >
              {saving ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Save className="h-3.5 w-3.5" />
              )}
              {isCreatingNew ? '创建并保存方案' : '保存方案修改'}
            </button>
          </div>
        </div>

        {/* Section 1: Basic Info */}
        <div className="card p-5">
          <h3 className="mb-4 text-sm font-semibold text-slate-100">基本信息</h3>
          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <div>
              <label className="label-base">方案名称 *</label>
              <input
                type="text"
                value={draft.name}
                onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                placeholder="例如：东京 ARM 2C12G 主力"
                className="input-base"
              />
            </div>
            <div>
              <label className="label-base">OCI 实例显示名称</label>
              <input
                type="text"
                value={draft.display_name}
                onChange={(e) =>
                  setDraft({ ...draft, display_name: e.target.value })
                }
                placeholder="oci-arm-node"
                className="input-base font-mono text-xs"
              />
            </div>
            <div>
              <label className="label-base">备注描述（可选）</label>
              <input
                type="text"
                value={draft.description}
                onChange={(e) =>
                  setDraft({ ...draft, description: e.target.value })
                }
                placeholder="用途说明或配置备注"
                className="input-base"
              />
            </div>
          </div>
        </div>

        {/* Section 2: Hardware Spec Presets + Overrides */}
        <div className="card p-5">
          <div className="mb-3.5 flex items-center gap-2">
            <Cpu className="h-4 w-4 text-indigo-400" />
            <h3 className="text-sm font-semibold text-slate-100">
              计算规格预设（一键套用 / 自定义微调）
            </h3>
          </div>

          <div className="mb-4 grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
            {SPEC_TEMPLATES.map((tpl) => {
              const matched =
                draft.shape === tpl.shape &&
                draft.ocpus === tpl.ocpus &&
                draft.memory_in_gbs === tpl.memory_in_gbs;
              return (
                <button
                  key={tpl.key}
                  type="button"
                  onClick={() =>
                    setDraft((prev) => ({
                      ...prev,
                      shape: tpl.shape,
                      ocpus: tpl.ocpus,
                      memory_in_gbs: tpl.memory_in_gbs,
                      boot_volume_size_in_gbs: tpl.boot_volume_size_in_gbs,
                    }))
                  }
                  className={`flex flex-col items-start rounded-xl border p-3 text-left transition-all ${
                    matched
                      ? 'border-indigo-500 bg-indigo-500/15 shadow-sm shadow-indigo-950/40'
                      : 'border-slate-800 bg-slate-950/60 hover:border-slate-700 hover:bg-slate-900'
                  }`}
                >
                  <span
                    className={`text-xs font-semibold ${
                      matched ? 'text-indigo-200' : 'text-slate-100'
                    }`}
                  >
                    {tpl.label}
                  </span>
                  <span className="mt-1 text-[11px] text-slate-400">
                    {tpl.badge}
                  </span>
                </button>
              );
            })}
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
            <div className="sm:col-span-2">
              <label className="label-base">实例 Shape</label>
              <input
                type="text"
                value={draft.shape}
                onChange={(e) => setDraft({ ...draft, shape: e.target.value })}
                placeholder="VM.Standard.A1.Flex"
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">OCPU 核心数</label>
              <input
                type="number"
                min={1}
                max={64}
                step={1}
                value={draft.ocpus}
                onChange={(e) =>
                  setDraft({ ...draft, ocpus: Number(e.target.value) })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">内存 (GB)</label>
              <input
                type="number"
                min={1}
                max={512}
                step={1}
                value={draft.memory_in_gbs}
                onChange={(e) =>
                  setDraft({ ...draft, memory_in_gbs: Number(e.target.value) })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">引导卷 (GB)</label>
              <input
                type="number"
                min={47}
                max={2048}
                step={1}
                value={draft.boot_volume_size_in_gbs}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    boot_volume_size_in_gbs: Number(e.target.value),
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>
          </div>

          <div className="mt-4 flex items-center justify-between rounded-lg border border-slate-800/80 bg-slate-950/50 px-3.5 py-2.5">
            <div>
              <div className="text-xs font-medium text-slate-200">
                自动分配公网 IPv4 (Assign Public IP)
              </div>
              <div className="text-[11px] text-slate-500">
                仅在公有 Subnet 下生效；若选择私有子网请关闭此项
              </div>
            </div>
            <input
              type="checkbox"
              checked={draft.assign_public_ip}
              onChange={(e) =>
                setDraft({ ...draft, assign_public_ip: e.target.checked })
              }
              className="h-4 w-4 rounded accent-indigo-500"
            />
          </div>
        </div>

        {/* Section 3: Cloud Resource Discovery (Region / AD / FD / Subnet / Image) */}
        <div className="card p-5">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2">
              <Globe className="h-4 w-4 text-indigo-400" />
              <div>
                <h3 className="text-sm font-semibold text-slate-100">
                  云端区域、网络与镜像资源
                </h3>
                <p className="text-xs text-slate-400">
                  点击右侧按钮自动拉取当前 Region 下的 AD、FD、Subnet 与最新 ARM64 镜像
                </p>
              </div>
            </div>

            <button
              type="button"
              onClick={handleDiscover}
              disabled={discovering}
              className="btn-emerald"
            >
              {discovering ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Radar className="h-4 w-4" />
              )}
              云端资源一键探测
            </button>
          </div>

          <div className="space-y-4">
            {/* Region & Fault Domain */}
            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div>
                <div className="mb-1.5 flex items-center justify-between">
                  <label className="text-xs font-medium text-slate-300">
                    目标区域 (Region)
                  </label>
                  <button
                    type="button"
                    onClick={() => setCustomRegionMode((v) => !v)}
                    className="text-[11px] text-indigo-400 hover:text-indigo-300"
                  >
                    {customRegionMode ? '切换常用列表' : '自定义输入'}
                  </button>
                </div>
                {customRegionMode ? (
                  <input
                    type="text"
                    value={draft.region}
                    onChange={(e) =>
                      setDraft({ ...draft, region: e.target.value })
                    }
                    placeholder="例如：ap-tokyo-1"
                    className="input-base font-mono text-xs"
                  />
                ) : (
                  <select
                    value={
                      COMMON_OCI_REGIONS.some((r) => r.code === draft.region)
                        ? draft.region
                        : ''
                    }
                    onChange={(e) =>
                      setDraft({ ...draft, region: e.target.value })
                    }
                    className="input-base text-xs"
                  >
                    {!COMMON_OCI_REGIONS.some(
                      (r) => r.code === draft.region
                    ) && (
                      <option value="">
                        {draft.region || '请选择区域...'}
                      </option>
                    )}
                    {COMMON_OCI_REGIONS.map((r) => (
                      <option key={r.code} value={r.code}>
                        {r.label}
                      </option>
                    ))}
                  </select>
                )}
              </div>

              <div>
                <label className="label-base">容错域 (Fault Domain / FD)</label>
                <select
                  value={draft.fault_domain}
                  onChange={(e) =>
                    setDraft({ ...draft, fault_domain: e.target.value })
                  }
                  className="input-base text-xs"
                >
                  <option value="">自动推荐（不指定 FD，推荐）</option>
                  {faultDomainOptions.map((fd) => (
                    <option key={fd} value={fd}>
                      {fd}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            {/* Availability Domains Multi-select + Manual Fallback */}
            <div>
              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                <label className="text-xs font-medium text-slate-300">
                  可用域 (Availability Domains / AD，多选自动轮询)
                </label>
                {allAdOptions.length > 0 && (
                  <div className="flex items-center gap-2 text-[11px]">
                    <button
                      type="button"
                      onClick={() =>
                        setDraft((prev) => ({
                          ...prev,
                          availability_domains: [...allAdOptions],
                        }))
                      }
                      className="text-indigo-400 hover:text-indigo-300"
                    >
                      全选
                    </button>
                    <span className="text-slate-600">|</span>
                    <button
                      type="button"
                      onClick={() =>
                        setDraft((prev) => ({
                          ...prev,
                          availability_domains: [],
                        }))
                      }
                      className="text-slate-400 hover:text-slate-200"
                    >
                      清空
                    </button>
                  </div>
                )}
              </div>

              {allAdOptions.length > 0 ? (
                <div className="mb-2.5 grid grid-cols-1 gap-2 sm:grid-cols-3">
                  {allAdOptions.map((ad) => {
                    const checked = draft.availability_domains.includes(ad);
                    return (
                      <label
                        key={ad}
                        className={`flex cursor-pointer items-center gap-2 rounded-lg border px-3 py-2 font-mono text-xs transition-colors ${
                          checked
                            ? 'border-indigo-500/60 bg-indigo-500/15 text-indigo-200'
                            : 'border-slate-800 bg-slate-950/60 text-slate-400 hover:border-slate-700'
                        }`}
                      >
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={() => toggleAd(ad)}
                          className="h-3.5 w-3.5 rounded accent-indigo-500"
                        />
                        <span className="truncate" title={ad}>
                          {ad}
                        </span>
                      </label>
                    );
                  })}
                </div>
              ) : (
                <div className="mb-2.5 rounded-lg border border-dashed border-slate-800 bg-slate-950/40 px-3 py-2.5 text-xs text-slate-500">
                  尚未探测到 AD，可点击上方「云端资源一键探测」自动获取，或在下方手动添加 AD 名称
                </div>
              )}

              <div className="flex items-center gap-2">
                <input
                  type="text"
                  value={manualAdInput}
                  onChange={(e) => setManualAdInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      addManualAd();
                    }
                  }}
                  placeholder="手动添加 AD，例如：aBcD:AP-TOKYO-1-AD-1"
                  className="input-base font-mono text-xs"
                />
                <button
                  type="button"
                  onClick={addManualAd}
                  className="btn-secondary shrink-0 py-2 text-xs"
                >
                  添加 AD
                </button>
              </div>
            </div>

            {/* Subnet Selector + Manual OCID Toggle */}
            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label className="text-xs font-medium text-slate-300">
                  子网 (Subnet)
                </label>
                {hasSubnets && (
                  <button
                    type="button"
                    onClick={() => setManualSubnetMode((v) => !v)}
                    className="inline-flex items-center gap-1 text-[11px] text-indigo-400 hover:text-indigo-300"
                  >
                    {manualSubnetMode ? (
                      <>
                        <List className="h-3 w-3" />
                        切换下拉列表
                      </>
                    ) : (
                      <>
                        <Edit3 className="h-3 w-3" />
                        手动输入 OCID
                      </>
                    )}
                  </button>
                )}
              </div>

              {showSubnetDropdown ? (
                <select
                  value={draft.subnet_id}
                  onChange={(e) =>
                    setDraft({ ...draft, subnet_id: e.target.value })
                  }
                  className="input-base text-xs"
                >
                  <option value="">请选择子网...</option>
                  {discovered!.subnets.map((subnet) => (
                    <option key={subnet.id} value={subnet.id}>
                      {subnet.display_name} ({subnet.cidr_block}) —{' '}
                      {subnet.prohibit_public_ip ? '[仅内网]' : '[公网可用]'}
                    </option>
                  ))}
                  {draft.subnet_id &&
                    !discovered!.subnets.some(
                      (s) => s.id === draft.subnet_id
                    ) && (
                      <option value={draft.subnet_id}>
                        当前自定义 OCID: {draft.subnet_id}
                      </option>
                    )}
                </select>
              ) : (
                <input
                  type="text"
                  value={draft.subnet_id}
                  onChange={(e) =>
                    setDraft({ ...draft, subnet_id: e.target.value })
                  }
                  placeholder="ocid1.subnet.oc1.ap-tokyo-1.aaaa...（或点击上方一键探测）"
                  className="input-base font-mono text-xs"
                />
              )}
            </div>

            {/* Image Selector + OS Filter Pills + Manual OCID Toggle */}
            <div>
              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                <label className="text-xs font-medium text-slate-300">
                  系统镜像 (Image)
                </label>

                <div className="flex flex-wrap items-center gap-2">
                  {showImageDropdown && (
                    <div className="flex items-center rounded-lg border border-slate-800 bg-slate-950/80 p-0.5">
                      {OS_FILTERS.map((f) => (
                        <button
                          key={f.value}
                          type="button"
                          onClick={() => setOsFilter(f.value)}
                          className={`rounded-md px-2 py-0.5 text-[11px] font-medium transition-colors ${
                            osFilter === f.value
                              ? 'bg-indigo-600 text-white'
                              : 'text-slate-400 hover:text-slate-200'
                          }`}
                        >
                          {f.label}
                        </button>
                      ))}
                    </div>
                  )}

                  {hasImages && (
                    <button
                      type="button"
                      onClick={() => setManualImageMode((v) => !v)}
                      className="inline-flex items-center gap-1 text-[11px] text-indigo-400 hover:text-indigo-300"
                    >
                      {manualImageMode ? (
                        <>
                          <List className="h-3 w-3" />
                          切换下拉列表
                        </>
                      ) : (
                        <>
                          <Edit3 className="h-3 w-3" />
                          手动输入 OCID
                        </>
                      )}
                    </button>
                  )}
                </div>
              </div>

              {showImageDropdown ? (
                <select
                  value={draft.image_id}
                  onChange={(e) =>
                    setDraft({ ...draft, image_id: e.target.value })
                  }
                  className="input-base text-xs"
                >
                  <option value="">
                    请选择镜像（已按发布时间从新到旧排序，共 {filteredImages.length} 个）
                  </option>
                  {filteredImages.map((img) => (
                    <option key={img.id} value={img.id}>
                      {img.display_name} · {img.operating_system}{' '}
                      {img.operating_system_version} ({formatShortDate(img.time_created)})
                    </option>
                  ))}
                  {draft.image_id &&
                    !filteredImages.some((i) => i.id === draft.image_id) && (
                      <option value={draft.image_id}>
                        当前已选 OCID: {draft.image_id}
                      </option>
                    )}
                </select>
              ) : (
                <input
                  type="text"
                  value={draft.image_id}
                  onChange={(e) =>
                    setDraft({ ...draft, image_id: e.target.value })
                  }
                  placeholder="ocid1.image.oc1.ap-tokyo-1.aaaa...（或点击上方一键探测）"
                  className="input-base font-mono text-xs"
                />
              )}
            </div>
          </div>
        </div>

        {/* Section 4: SSH Public Key + Ed25519 Generator */}
        <div className="card p-5">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-indigo-400" />
              <h3 className="text-sm font-semibold text-slate-100">
                SSH 登录公钥
              </h3>
            </div>
            <button
              type="button"
              onClick={handleGenerateSsh}
              disabled={generatingSsh}
              className="btn-secondary py-1.5 text-xs"
            >
              {generatingSsh ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Sparkles className="h-3.5 w-3.5 text-indigo-400" />
              )}
              一键生成 Ed25519 密钥对
            </button>
          </div>

          <textarea
            value={draft.ssh_public_key}
            onChange={(e) =>
              setDraft({ ...draft, ssh_public_key: e.target.value })
            }
            rows={3}
            placeholder="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... user@host"
            className="input-base font-mono text-xs"
          />

          {generatedKeyPair && (
            <div className="mt-3 rounded-xl border border-amber-500/40 bg-amber-950/20 p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-xs font-medium text-amber-300">
                  <AlertTriangle className="h-4 w-4 shrink-0" />
                  <span>
                    Ed25519 私钥仅在本次生成时显示，服务端不会保存，请立即下载！
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => setGeneratedKeyPair(null)}
                  className="rounded p-1 text-slate-400 hover:bg-slate-800 hover:text-slate-200"
                  aria-label="关闭私钥提示"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
              <div className="mt-2.5 flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  onClick={() => {
                    const filename = `${(draft.display_name || 'oci-arm').replace(/[^a-zA-Z0-9_-]/g, '_')}_ed25519.pem`;
                    downloadTextFile(filename, generatedKeyPair.private_key_pem);
                    onToast('success', `已开始下载私钥文件：${filename}`);
                  }}
                  className="btn-emerald py-1.5 text-xs"
                >
                  <Download className="h-3.5 w-3.5" />
                  下载私钥 (.pem)
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    const ok = await copyToClipboard(
                      generatedKeyPair.private_key_pem
                    );
                    if (ok) {
                      setCopiedPrivKey(true);
                      onToast('success', '私钥已复制到剪贴板');
                      window.setTimeout(() => setCopiedPrivKey(false), 2000);
                    }
                  }}
                  className="btn-secondary py-1.5 text-xs"
                >
                  {copiedPrivKey ? (
                    <Check className="h-3.5 w-3.5 text-emerald-400" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  {copiedPrivKey ? '已复制私钥' : '复制私钥内容'}
                </button>
              </div>
            </div>
          )}
        </div>

        {/* Section 5: Retry Strategy Presets + Detailed Inputs */}
        <div className="card p-5">
          <div className="mb-3.5 flex items-center gap-2">
            <Timer className="h-4 w-4 text-indigo-400" />
            <h3 className="text-sm font-semibold text-slate-100">
              重试节奏与限流保护策略
            </h3>
          </div>

          <div className="mb-4 grid grid-cols-1 gap-2.5 sm:grid-cols-3">
            {RETRY_TEMPLATES.map((tpl) => {
              const matched =
                draft.retry.min_interval_sec === tpl.retry.min_interval_sec &&
                draft.retry.max_interval_sec === tpl.retry.max_interval_sec;
              return (
                <button
                  key={tpl.key}
                  type="button"
                  onClick={() =>
                    setDraft((prev) => ({
                      ...prev,
                      retry: { ...tpl.retry },
                    }))
                  }
                  className={`flex flex-col items-start rounded-xl border p-3 text-left transition-all ${
                    matched
                      ? 'border-indigo-500 bg-indigo-500/15'
                      : 'border-slate-800 bg-slate-950/60 hover:border-slate-700 hover:bg-slate-900'
                  }`}
                >
                  <span
                    className={`text-xs font-semibold ${
                      matched ? 'text-indigo-200' : 'text-slate-100'
                    }`}
                  >
                    {tpl.label}
                  </span>
                  <span className="mt-1 text-[11px] text-slate-400">
                    {tpl.hint}
                  </span>
                </button>
              );
            })}
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <div>
              <label className="label-base">最大持续时长（小时）</label>
              <input
                type="number"
                min={1}
                max={720}
                value={draft.retry.max_hours}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    retry: {
                      ...draft.retry,
                      max_hours: Number(e.target.value),
                    },
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">最小探测间隔（秒）</label>
              <input
                type="number"
                min={5}
                max={3600}
                value={draft.retry.min_interval_sec}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    retry: {
                      ...draft.retry,
                      min_interval_sec: Number(e.target.value),
                    },
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">最大探测间隔（秒）</label>
              <input
                type="number"
                min={5}
                max={7200}
                value={draft.retry.max_interval_sec}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    retry: {
                      ...draft.retry,
                      max_interval_sec: Number(e.target.value),
                    },
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">连续 429 止损阈值（次）</label>
              <input
                type="number"
                min={1}
                max={100}
                value={draft.retry.max_429_streak}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    retry: {
                      ...draft.retry,
                      max_429_streak: Number(e.target.value),
                    },
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">429 冷却基准时长（秒）</label>
              <input
                type="number"
                min={30}
                max={3600}
                value={draft.retry.backoff_429_base_sec}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    retry: {
                      ...draft.retry,
                      backoff_429_base_sec: Number(e.target.value),
                    },
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>

            <div>
              <label className="label-base">连续网络异常止损阈值（次）</label>
              <input
                type="number"
                min={1}
                max={100}
                value={draft.retry.max_network_error_streak}
                onChange={(e) =>
                  setDraft({
                    ...draft,
                    retry: {
                      ...draft.retry,
                      max_network_error_streak: Number(e.target.value),
                    },
                  })
                }
                className="input-base font-mono text-xs"
              />
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
