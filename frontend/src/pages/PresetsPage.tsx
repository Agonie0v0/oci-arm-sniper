import { useEffect, useMemo, useRef, useState } from 'react';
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
  RefreshCw,
  Loader2,
  Edit3,
  List,
  Sparkles,
  Check,
  AlertTriangle,
  X,
  SlidersHorizontal,
  Layers,
  Network,
  Disc3,
  ChevronDown,
  Settings2,
  ArrowUpCircle,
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

export interface PresetsPageProps {
  config: SanitizedConfig | null;
  createNewSignal?: number;
  runningPresetId?: string;
  runningPresetDirty?: boolean;
  restartingSniper?: boolean;
  onPresetSavedAffectsRunning?: () => void;
  onRestartSniper?: () => Promise<void>;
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

const OPTION_CLASS =
  'bg-white text-slate-800 dark:bg-slate-900 dark:text-slate-100';

const VPU_OPTIONS: Array<{ value: number; label: string }> = [
  { value: 10, label: '10 · 平衡 (默认)' },
  { value: 20, label: '20 · 更高性能' },
  { value: 30, label: '30 · 超高性能' },
  { value: 60, label: '60' },
  { value: 120, label: '120' },
];

function parseNsgIds(raw: string): string[] {
  return raw
    .split(/[,，]/)
    .map((item) => item.trim())
    .filter(Boolean);
}

function clonePreset(p: Preset): Preset {
  return {
    ...p,
    mode: p.mode === 'upgrade' ? 'upgrade' : 'launch',
    target_instance_id: p.target_instance_id ?? '',
    availability_domains: [...(p.availability_domains ?? [])],
    boot_volume_vpus_per_gb: p.boot_volume_vpus_per_gb || 10,
    assign_ipv6_ip: Boolean(p.assign_ipv6_ip),
    assign_private_dns_record: p.assign_private_dns_record ?? true,
    private_ip: p.private_ip ?? '',
    hostname_label: p.hostname_label ?? '',
    nsg_ids: [...(p.nsg_ids || [])],
    is_pv_encryption_in_transit_enabled: Boolean(
      p.is_pv_encryption_in_transit_enabled
    ),
    disable_legacy_imds: Boolean(p.disable_legacy_imds),
    cloud_init_script: p.cloud_init_script ?? '',
    retry: {
      max_hours: p.retry?.max_hours ?? 48,
      min_interval_sec: p.retry?.min_interval_sec ?? 180,
      max_interval_sec: p.retry?.max_interval_sec ?? 360,
      max_429_streak: p.retry?.max_429_streak ?? 3,
      backoff_429_base_sec: p.retry?.backoff_429_base_sec ?? 900,
      max_network_error_streak: p.retry?.max_network_error_streak ?? 5,
    },
  };
}

function serializePreset(p: Preset): string {
  return JSON.stringify({
    name: p.name,
    description: p.description,
    mode: p.mode === 'upgrade' ? 'upgrade' : 'launch',
    target_instance_id: p.target_instance_id ?? '',
    display_name: p.display_name,
    region: p.region,
    availability_domains: p.availability_domains ?? [],
    fault_domain: p.fault_domain,
    shape: p.shape,
    ocpus: p.ocpus,
    memory_in_gbs: p.memory_in_gbs,
    boot_volume_size_in_gbs: p.boot_volume_size_in_gbs,
    boot_volume_vpus_per_gb: p.boot_volume_vpus_per_gb || 10,
    subnet_id: p.subnet_id,
    image_id: p.image_id,
    assign_public_ip: p.assign_public_ip,
    assign_ipv6_ip: Boolean(p.assign_ipv6_ip),
    assign_private_dns_record: p.assign_private_dns_record ?? true,
    private_ip: p.private_ip ?? '',
    hostname_label: p.hostname_label ?? '',
    nsg_ids: p.nsg_ids ?? [],
    is_pv_encryption_in_transit_enabled: Boolean(
      p.is_pv_encryption_in_transit_enabled
    ),
    disable_legacy_imds: Boolean(p.disable_legacy_imds),
    cloud_init_script: p.cloud_init_script ?? '',
    ssh_public_key: p.ssh_public_key,
    retry: p.retry,
  });
}

export function PresetsPage({
  config,
  createNewSignal,
  runningPresetId = '',
  runningPresetDirty = false,
  restartingSniper = false,
  onPresetSavedAffectsRunning,
  onRestartSniper,
  onRefreshConfig,
  onToast,
}: PresetsPageProps) {
  const presets = useMemo(() => config?.presets ?? [], [config?.presets]);
  const activePresetId = config?.active_preset_id ?? '';
  const defaultRegion = config?.oci?.region || 'ap-tokyo-1';
  const defaultRegionRef = useRef(defaultRegion);
  defaultRegionRef.current = defaultRegion;

  const [selectedId, setSelectedId] = useState<string>('');
  const [isCreatingNew, setIsCreatingNew] = useState<boolean>(() =>
    Boolean(createNewSignal && createNewSignal > 0)
  );
  const [draft, setDraft] = useState<Preset>(() =>
    createEmptyPreset(defaultRegion)
  );

  // Cloud resource discovery state
  const [discovering, setDiscovering] = useState(false);
  const [discoveringForce, setDiscoveringForce] = useState(false);
  const [discovered, setDiscovered] = useState<OciDiscoverResult | null>(null);
  const [customRegionMode, setCustomRegionMode] = useState(false);
  const [manualSubnetMode, setManualSubnetMode] = useState(false);
  const [manualImageMode, setManualImageMode] = useState(false);
  const [manualInstanceMode, setManualInstanceMode] = useState(false);
  const [manualAdInput, setManualAdInput] = useState('');
  const [osFilter, setOsFilter] = useState<OsFilter>('ALL');
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [nsgInput, setNsgInput] = useState('');

  // SSH Key generation state
  const [generatingSsh, setGeneratingSsh] = useState(false);
  const [generatedKeyPair, setGeneratedKeyPair] = useState<SshKeyPair | null>(
    null
  );
  const [copiedPrivKey, setCopiedPrivKey] = useState(false);

  // Actions busy flags
  const [saving, setSaving] = useState(false);
  const [busyId, setBusyId] = useState<string | null>(null);

  const selectedPreset = useMemo(
    () => presets.find((p) => p.id === selectedId) ?? null,
    [presets, selectedId]
  );

  const isDirty = useMemo(() => {
    if (isCreatingNew) return true;
    if (!selectedPreset) return false;
    return serializePreset(draft) !== serializePreset(selectedPreset);
  }, [draft, isCreatingNew, selectedPreset]);

  // Respond to external "+ 添加方案" signal from sidebar
  useEffect(() => {
    if (createNewSignal && createNewSignal > 0) {
      setIsCreatingNew(true);
      setSelectedId('');
      const empty = createEmptyPreset(defaultRegionRef.current);
      setDraft(empty);
      setNsgInput('');
      setGeneratedKeyPair(null);
      setCustomRegionMode(
        !COMMON_OCI_REGIONS.some((r) => r.code === empty.region)
      );
    }
  }, [createNewSignal]);

  // Sync initial selection when config loads or selected preset was removed
  useEffect(() => {
    if (!config) return;
    if (isCreatingNew) return;
    if (selectedId && presets.some((p) => p.id === selectedId)) {
      return;
    }
    const target =
      presets.find((p) => p.id === activePresetId) ?? presets[0] ?? null;
    if (target) {
      const cloned = clonePreset(target);
      setSelectedId(target.id);
      setDraft(cloned);
      setNsgInput(cloned.nsg_ids.join(', '));
      setCustomRegionMode(
        Boolean(target.region) &&
          !COMMON_OCI_REGIONS.some((r) => r.code === target.region)
      );
    } else {
      setIsCreatingNew(true);
      setSelectedId('');
      const empty = createEmptyPreset(defaultRegion);
      setDraft(empty);
      setNsgInput('');
      setCustomRegionMode(
        !COMMON_OCI_REGIONS.some((r) => r.code === empty.region)
      );
    }
  }, [
    config,
    presets,
    activePresetId,
    selectedId,
    isCreatingNew,
    defaultRegion,
  ]);

  // Follow external active preset change (e.g. sidebar click) when editor has no unsaved changes
  const prevActiveIdRef = useRef<string>(activePresetId);
  useEffect(() => {
    if (
      activePresetId &&
      prevActiveIdRef.current &&
      activePresetId !== prevActiveIdRef.current &&
      !isCreatingNew &&
      !isDirty
    ) {
      const nextPreset = presets.find((p) => p.id === activePresetId);
      if (nextPreset) {
        const cloned = clonePreset(nextPreset);
        setSelectedId(nextPreset.id);
        setDraft(cloned);
        setNsgInput(cloned.nsg_ids.join(', '));
        setGeneratedKeyPair(null);
        setCustomRegionMode(
          Boolean(nextPreset.region) &&
            !COMMON_OCI_REGIONS.some((r) => r.code === nextPreset.region)
        );
      }
    }
    prevActiveIdRef.current = activePresetId;
  }, [activePresetId, presets, isCreatingNew, isDirty]);

  const selectPreset = (preset: Preset) => {
    const cloned = clonePreset(preset);
    setIsCreatingNew(false);
    setSelectedId(preset.id);
    setDraft(cloned);
    setNsgInput(cloned.nsg_ids.join(', '));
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
    setNsgInput('');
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
    setNsgInput(copy.nsg_ids.join(', '));
    setGeneratedKeyPair(null);
    setCustomRegionMode(
      Boolean(copy.region) &&
        !COMMON_OCI_REGIONS.some((r) => r.code === copy.region)
    );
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
      onToast(
        'error',
        '删除方案失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleActivate = async (preset: Preset) => {
    if (preset.id === activePresetId) return;
    setBusyId(preset.id);
    try {
      await api.activatePreset(preset.id);
      await onRefreshConfig();
      onToast(
        'success',
        `已设为默认方案：${preset.name}`,
        runningPresetId && runningPresetId !== preset.id
          ? '后台原抢机任务不受影响，如需切换请点顶部「改抢此方案」'
          : undefined
      );
    } catch (err) {
      onToast(
        'error',
        '切换默认方案失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setBusyId(null);
    }
  };

  const handleDiscover = async (forceRefresh = false) => {
    setDiscovering(true);
    setDiscoveringForce(forceRefresh);
    try {
      const res = await api.discoverOci({
        region: draft.region.trim() || undefined,
        shape: draft.shape.trim() || undefined,
        force_refresh: forceRefresh,
      });
      const ads = res.availability_domains ?? [];
      const fds = res.fault_domains ?? [];
      const subnets = res.subnets ?? [];
      const images = res.images ?? [];
      setDiscovered({
        ...res,
        availability_domains: ads,
        fault_domains: fds,
        subnets,
        images,
        instances: res.instances ?? [],
      });
      setManualSubnetMode(false);
      setManualImageMode(false);
      setManualInstanceMode(false);

      // Auto-populate empty fields gracefully
      setDraft((prev) => {
        const next = {
          ...prev,
          availability_domains: [...(prev.availability_domains ?? [])],
        };
        if (next.mode === 'upgrade') {
          const insts = res.instances ?? [];
          if (!next.target_instance_id && insts.length > 0) {
            const armInst =
              insts.find((i) =>
                (i.shape || '').toLowerCase().includes('a1.flex')
              ) ?? insts[0];
            next.target_instance_id = armInst.id;
            if (!next.display_name || next.display_name === 'oci-arm-node') {
              next.display_name = armInst.display_name;
            }
          }
          return next;
        }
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
            (img.operating_system || '').toLowerCase().includes('ubuntu')
          );
          next.image_id = (ubuntu ?? sorted[0]).id;
        }
        return next;
      });

      const instCount = (res.instances ?? []).length;
      onToast(
        'success',
        res.from_cache
          ? `已从本地缓存加载云端资源 (${res.region})`
          : `云端资源拉取完成 (${res.region})`,
        draft.mode === 'upgrade'
          ? `发现 ${instCount} 台存活实例`
          : `发现 ${ads.length} 个 AD、${subnets.length} 个 Subnet、${images.length} 个镜像、${instCount} 台实例`
      );
    } catch (err) {
      onToast(
        'error',
        '拉取云端资源失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setDiscovering(false);
      setDiscoveringForce(false);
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
      onToast(
        'error',
        '生成 SSH 密钥对失败',
        err instanceof Error ? err.message : undefined
      );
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
    if (Number(draft.retry.min_interval_sec) < 60) {
      onToast('warning', '最小探测间隔不能低于 60 秒', '安全下限 60 秒，防止触发 OCI 限流');
      return;
    }

    setSaving(true);
    try {
      const isUpgrade = draft.mode === 'upgrade';
      const payload: Preset = {
        ...draft,
        name: draft.name.trim(),
        description: draft.description.trim(),
        mode: isUpgrade ? 'upgrade' : 'launch',
        target_instance_id: (draft.target_instance_id ?? '').trim(),
        display_name: draft.display_name.trim() || (isUpgrade ? draft.name.trim() : 'oci-arm-node'),
        region: draft.region.trim(),
        availability_domains: [...(draft.availability_domains ?? [])],
        shape: draft.shape.trim() || 'VM.Standard.A1.Flex',
        ocpus: Number(draft.ocpus) || 1,
        memory_in_gbs: Number(draft.memory_in_gbs) || 1,
        boot_volume_size_in_gbs: Number(draft.boot_volume_size_in_gbs) || 50,
        boot_volume_vpus_per_gb: Number(draft.boot_volume_vpus_per_gb) || 10,
        subnet_id: draft.subnet_id.trim(),
        image_id: draft.image_id.trim(),
        assign_public_ip: Boolean(draft.assign_public_ip),
        assign_ipv6_ip: Boolean(draft.assign_ipv6_ip),
        assign_private_dns_record: draft.assign_private_dns_record ?? true,
        private_ip: draft.private_ip.trim(),
        hostname_label: draft.hostname_label.trim(),
        nsg_ids: parseNsgIds(nsgInput),
        is_pv_encryption_in_transit_enabled: Boolean(
          draft.is_pv_encryption_in_transit_enabled
        ),
        disable_legacy_imds: Boolean(draft.disable_legacy_imds),
        cloud_init_script: draft.cloud_init_script,
        ssh_public_key: draft.ssh_public_key.trim(),
        retry: {
          max_hours: Number(draft.retry.max_hours) || 48,
          min_interval_sec: Math.max(60, Number(draft.retry.min_interval_sec) || 180),
          max_interval_sec: Math.max(60, Number(draft.retry.max_interval_sec) || 360),
          max_429_streak: Number(draft.retry.max_429_streak) || 3,
          backoff_429_base_sec: Number(draft.retry.backoff_429_base_sec) || 900,
          max_network_error_streak:
            Number(draft.retry.max_network_error_streak) || 5,
        },
      };

      if (isCreatingNew || !draft.id) {
        const res = await api.createPreset(payload);
        const cloned = clonePreset(res.preset);
        setIsCreatingNew(false);
        setSelectedId(res.preset.id);
        setDraft(cloned);
        setNsgInput(cloned.nsg_ids.join(', '));
        await onRefreshConfig();
        onToast('success', `新方案「${res.preset.name}」已创建`);
      } else {
        const res = await api.updatePreset(draft.id, payload);
        const cloned = clonePreset(res.preset);
        setDraft(cloned);
        setNsgInput(cloned.nsg_ids.join(', '));
        await onRefreshConfig();
        if (res.affects_running) {
          onPresetSavedAffectsRunning?.();
          onToast(
            'success',
            `方案「${res.preset.name}」已保存`,
            '未打断当前任务，如需应用新参数请点「应用新配置并重启」'
          );
        } else {
          onToast('success', `方案「${res.preset.name}」已保存`);
        }
      }
    } catch (err) {
      onToast(
        'error',
        '保存方案失败',
        err instanceof Error ? err.message : undefined
      );
    } finally {
      setSaving(false);
    }
  };

  const handleReset = () => {
    if (isCreatingNew) {
      const empty = createEmptyPreset(defaultRegion);
      setDraft(empty);
      setNsgInput('');
      setCustomRegionMode(
        !COMMON_OCI_REGIONS.some((r) => r.code === empty.region)
      );
      onToast('info', '已重置新建表单');
      return;
    }
    const orig = presets.find((p) => p.id === selectedId);
    if (orig) {
      const cloned = clonePreset(orig);
      setDraft(cloned);
      setNsgInput(cloned.nsg_ids.join(', '));
      setCustomRegionMode(
        Boolean(orig.region) &&
          !COMMON_OCI_REGIONS.some((r) => r.code === orig.region)
      );
      onToast('info', '已还原未保存的修改');
    }
  };

  // Safe array derivations
  const draftAds = useMemo(
    () => draft.availability_domains ?? [],
    [draft.availability_domains]
  );
  const discoveredAds = useMemo(
    () => discovered?.availability_domains ?? [],
    [discovered]
  );
  const discoveredSubnets = useMemo(
    () => discovered?.subnets ?? [],
    [discovered]
  );
  const discoveredImages = useMemo(
    () => discovered?.images ?? [],
    [discovered]
  );
  const discoveredInstances = useMemo(
    () => discovered?.instances ?? [],
    [discovered]
  );
  const isUpgradeMode = draft.mode === 'upgrade';
  const hasInstances = discoveredInstances.length > 0;
  const showInstanceDropdown = hasInstances && !manualInstanceMode;
  const selectedInstanceObj = useMemo(
    () =>
      discoveredInstances.find(
        (inst) => inst.id === (draft.target_instance_id ?? '')
      ) ?? null,
    [discoveredInstances, draft.target_instance_id]
  );

  // Merged AD options (discovered + already chosen)
  const allAdOptions = useMemo(() => {
    const set = new Set<string>();
    discoveredAds.forEach((ad) => set.add(ad));
    draftAds.forEach((ad) => set.add(ad));
    return Array.from(set);
  }, [discoveredAds, draftAds]);

  const faultDomainOptions = useMemo(() => {
    const fds = discovered?.fault_domains ?? [];
    return fds.length > 0 ? fds : DEFAULT_FAULT_DOMAINS;
  }, [discovered]);

  // Filtered & sorted images (newest first)
  const filteredImages = useMemo(() => {
    const sorted = [...discoveredImages].sort((a, b) =>
      (b.time_created || '').localeCompare(a.time_created || '')
    );
    if (osFilter === 'ALL') return sorted;
    const kw = osFilter.toLowerCase();
    return sorted.filter(
      (img) =>
        (img.operating_system || '').toLowerCase().includes(kw) ||
        (img.display_name || '').toLowerCase().includes(kw)
    );
  }, [discoveredImages, osFilter]);

  const selectedSubnetObj = useMemo(
    () => discoveredSubnets.find((s) => s.id === draft.subnet_id) ?? null,
    [discoveredSubnets, draft.subnet_id]
  );

  const selectedImageObj = useMemo(
    () => discoveredImages.find((img) => img.id === draft.image_id) ?? null,
    [discoveredImages, draft.image_id]
  );

  const toggleAd = (ad: string) => {
    setDraft((prev) => {
      const current = prev.availability_domains ?? [];
      const exists = current.includes(ad);
      return {
        ...prev,
        availability_domains: exists
          ? current.filter((item) => item !== ad)
          : [...current, ad],
      };
    });
  };

  const addManualAd = () => {
    const val = manualAdInput.trim();
    if (!val) return;
    if (!draftAds.includes(val)) {
      setDraft((prev) => ({
        ...prev,
        availability_domains: [...(prev.availability_domains ?? []), val],
      }));
    }
    setManualAdInput('');
  };

  const hasSubnets = discoveredSubnets.length > 0;
  const hasImages = discoveredImages.length > 0;
  const showSubnetDropdown = hasSubnets && !manualSubnetMode;
  const showImageDropdown = hasImages && !manualImageMode;

  const isEditingActive =
    !isCreatingNew && Boolean(selectedPreset && selectedPreset.id === activePresetId);
  const isEditingRunning =
    !isCreatingNew && Boolean(selectedPreset && runningPresetId && selectedPreset.id === runningPresetId);
  const isCurrentBusy = Boolean(selectedPreset && busyId === selectedPreset.id);

  const activeAdvancedCount = useMemo(() => {
    let count = 0;
    if (draft.cloud_init_script.trim()) count += 1;
    if (draft.private_ip.trim()) count += 1;
    if (draft.hostname_label.trim()) count += 1;
    if ((draft.nsg_ids ?? []).length > 0) count += 1;
    if (draft.is_pv_encryption_in_transit_enabled) count += 1;
    if (draft.disable_legacy_imds) count += 1;
    return count;
  }, [
    draft.cloud_init_script,
    draft.private_ip,
    draft.hostname_label,
    draft.nsg_ids,
    draft.is_pv_encryption_in_transit_enabled,
    draft.disable_legacy_imds,
  ]);

  return (
    <div className="space-y-5">
      {/* Top Preset Switcher & Manager Bar */}
      <section className="glass-card p-5">
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="flex min-w-0 items-start gap-3.5">
            <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl border border-indigo-200/80 bg-indigo-50/90 text-indigo-600 shadow-sm dark:border-indigo-400/25 dark:bg-indigo-500/15 dark:text-indigo-300">
              <Layers className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="truncate text-lg font-semibold tracking-tight text-slate-800 dark:text-slate-100">
                  {isCreatingNew
                    ? '新建配置方案'
                    : draft.name || selectedPreset?.name || '未命名方案'}
                </h2>

                {isUpgradeMode && (
                  <span className="inline-flex items-center gap-1 rounded-full border border-sky-400/40 bg-sky-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-sky-700 dark:border-sky-400/35 dark:bg-sky-500/20 dark:text-sky-200">
                    <ArrowUpCircle className="h-3 w-3" />
                    原地升配
                  </span>
                )}

                {isEditingRunning && (
                  <span className="inline-flex items-center gap-1.5 rounded-full border border-emerald-500/30 bg-emerald-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300">
                    <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500 dark:bg-emerald-400" />
                    抢机中
                  </span>
                )}

                {isEditingActive && !isEditingRunning && (
                  <span className="inline-flex items-center gap-1.5 rounded-full border border-indigo-400/35 bg-indigo-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-indigo-700 dark:border-indigo-400/30 dark:bg-indigo-500/15 dark:text-indigo-300">
                    <span className="h-1.5 w-1.5 rounded-full bg-indigo-500 dark:bg-indigo-400" />
                    默认方案
                  </span>
                )}

                {isCreatingNew && (
                  <span className="inline-flex items-center gap-1 rounded-full border border-indigo-400/40 bg-indigo-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-indigo-700 dark:border-indigo-400/35 dark:bg-indigo-500/20 dark:text-indigo-200">
                    新建草稿
                  </span>
                )}

                {!isCreatingNew && isDirty && (
                  <span className="inline-flex items-center gap-1 rounded-full border border-amber-400/50 bg-amber-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-amber-700 dark:border-amber-400/35 dark:bg-amber-500/15 dark:text-amber-300">
                    未保存修改
                  </span>
                )}
              </div>

              <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-slate-500 dark:text-slate-400">
                <span className="font-mono text-slate-600 dark:text-slate-300">
                  {draft.region || '未选区域'}
                </span>
                <span>·</span>
                <span className="font-mono">
                  {draft.ocpus}C / {draft.memory_in_gbs}G / {draft.boot_volume_size_in_gbs}G
                </span>
                <span>·</span>
                <span className="font-mono">
                  {draft.retry.min_interval_sec}-{draft.retry.max_interval_sec}s 重试
                </span>
              </p>
            </div>
          </div>

          {/* Manager Action Controls */}
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={handleStartNew}
              className="btn-primary px-3.5 py-2 text-xs"
            >
              <Plus className="h-3.5 w-3.5" />
              新建方案
            </button>

            {selectedPreset && !isCreatingNew && !isEditingActive && (
              <button
                type="button"
                disabled={isCurrentBusy}
                onClick={() => handleActivate(selectedPreset)}
                className="inline-flex items-center justify-center gap-1.5 rounded-xl border border-emerald-500/35 bg-emerald-500/[0.12] px-3.5 py-2 text-xs font-medium text-emerald-700 transition-all hover:bg-emerald-500/20 active:scale-[0.98] disabled:opacity-50 dark:border-emerald-400/35 dark:bg-emerald-500/15 dark:text-emerald-300 dark:hover:bg-emerald-500/25"
              >
                {isCurrentBusy ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <CheckCircle2 className="h-3.5 w-3.5" />
                )}
                设为默认
              </button>
            )}

            {selectedPreset && !isCreatingNew && (
              <button
                type="button"
                onClick={() => handleDuplicate(selectedPreset)}
                className="btn-secondary px-3 py-2 text-xs"
              >
                <Copy className="h-3.5 w-3.5" />
                复制方案
              </button>
            )}

            {selectedPreset && !isCreatingNew && (
              <button
                type="button"
                disabled={isCurrentBusy}
                onClick={() => handleDelete(selectedPreset)}
                className="inline-flex items-center justify-center gap-1.5 rounded-xl border border-slate-200/90 bg-white/80 px-3 py-2 text-xs font-medium text-slate-600 shadow-sm transition-all hover:border-rose-300 hover:bg-rose-50 hover:text-rose-600 active:scale-[0.98] disabled:opacity-50 dark:border-white/[0.11] dark:bg-white/[0.06] dark:text-slate-300 dark:hover:border-rose-400/40 dark:hover:bg-rose-500/15 dark:hover:text-rose-300"
              >
                {isCurrentBusy ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Trash2 className="h-3.5 w-3.5" />
                )}
                删除方案
              </button>
            )}
          </div>
        </div>

        {/* Horizontal Frosted Preset Selector Strip */}
        <div className="glass-inset mt-4 p-3">
          <div className="mb-2 flex items-center justify-between px-1">
            <span className="text-[11px] font-medium text-slate-500 dark:text-slate-400">
              方案快速切换（共 {presets.length} 个已保存方案）
            </span>
            {presets.length > 0 && (
              <span className="text-[11px] text-slate-400 dark:text-slate-500">
                点击胶囊切换编辑目标
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {isCreatingNew && (
              <div className="inline-flex items-center gap-2 rounded-2xl border border-indigo-400/70 bg-white px-3.5 py-2 text-xs font-medium text-indigo-700 shadow-sm dark:border-indigo-400/50 dark:bg-indigo-500/20 dark:text-indigo-200">
                <Sparkles className="h-3.5 w-3.5 shrink-0" />
                <span className="max-w-[160px] truncate">
                  {draft.name || '新建 ARM 方案'}
                </span>
                <span className="rounded-full bg-indigo-500/[0.12] px-1.5 py-0.5 font-mono text-[10px] text-indigo-600 dark:bg-indigo-400/20 dark:text-indigo-200">
                  新建
                </span>
              </div>
            )}

            {presets.length === 0 && !isCreatingNew && (
              <div className="w-full rounded-xl border border-dashed border-slate-300/80 py-4 text-center text-xs text-slate-500 dark:border-white/[0.12] dark:text-slate-400">
                暂无已保存方案，点击右上角「新建方案」开始配置
              </div>
            )}

            {presets.map((preset) => {
              const isSelected = !isCreatingNew && selectedId === preset.id;
              const isActive = preset.id === activePresetId;
              const isPresetRunning = Boolean(
                runningPresetId && preset.id === runningPresetId
              );
              return (
                <button
                  key={preset.id}
                  type="button"
                  onClick={() => selectPreset(preset)}
                  className={`group inline-flex items-center gap-2 rounded-2xl border px-3.5 py-2 text-left text-xs transition-all ${
                    isSelected
                      ? 'border-indigo-400/70 bg-white text-slate-900 shadow-[0_6px_18px_-8px_rgba(79,70,229,0.28),inset_0_1px_0_rgba(255,255,255,0.95)] dark:border-indigo-400/55 dark:bg-white/[0.14] dark:text-white dark:shadow-[0_6px_18px_-8px_rgba(0,0,0,0.5)]'
                      : 'border-slate-200/70 bg-white/55 text-slate-600 hover:border-slate-300 hover:bg-white/90 hover:text-slate-900 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-slate-300 dark:hover:border-white/20 dark:hover:bg-white/[0.09] dark:hover:text-white'
                  }`}
                >
                  <span
                    className={`h-2 w-2 shrink-0 rounded-full ${
                      isPresetRunning
                        ? 'animate-pulse bg-emerald-500 shadow-[0_0_8px_rgba(16,185,129,0.65)] dark:bg-emerald-400'
                        : isActive || isSelected
                          ? 'bg-indigo-500 dark:bg-indigo-400'
                          : 'bg-slate-300 dark:bg-slate-600'
                    }`}
                  />
                  <span className="max-w-[150px] truncate font-medium">
                    {preset.name}
                  </span>
                  <span className="rounded-md bg-slate-100/90 px-1.5 py-0.5 font-mono text-[10px] text-slate-500 dark:bg-white/[0.08] dark:text-slate-400">
                    {preset.mode === 'upgrade' ? '升配 · ' : ''}
                    {preset.region} · {preset.ocpus}C/{preset.memory_in_gbs}G
                  </span>
                </button>
              );
            })}
          </div>
        </div>
      </section>

      {/* Section 1: Basic Info & Mode */}
      <section className="glass-card p-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-indigo-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-indigo-300">
              <SlidersHorizontal className="h-4 w-4" />
            </div>
            <div>
              <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                基本信息与模式
              </h3>
            </div>
          </div>

          {/* Preset Mode Switcher */}
          <div className="glass-segment-track !w-auto !grid-cols-2">
            <button
              type="button"
              onClick={() => setDraft((prev) => ({ ...prev, mode: 'launch' }))}
              className={`glass-segment-btn !px-3.5 !py-1.5 !text-xs ${
                !isUpgradeMode ? 'glass-segment-btn-active' : ''
              }`}
            >
              新建实例
            </button>
            <button
              type="button"
              onClick={() =>
                setDraft((prev) => ({
                  ...prev,
                  mode: 'upgrade',
                  ocpus: prev.ocpus < 4 ? 4 : prev.ocpus,
                  memory_in_gbs: prev.memory_in_gbs < 24 ? 24 : prev.memory_in_gbs,
                }))
              }
              className={`glass-segment-btn inline-flex items-center justify-center gap-1 !px-3.5 !py-1.5 !text-xs ${
                isUpgradeMode ? 'glass-segment-btn-active' : ''
              }`}
            >
              <ArrowUpCircle className="h-3.5 w-3.5" />
              原地升级已有实例
            </button>
          </div>
        </div>

        <div
          className={`glass-inset grid grid-cols-1 gap-4 p-4 ${
            isUpgradeMode ? 'md:grid-cols-2' : 'md:grid-cols-3'
          }`}
        >
          <div>
            <label className="label-base">方案名称 *</label>
            <input
              type="text"
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
              placeholder={
                isUpgradeMode
                  ? '例如：东京 ARM 原地升级 4C24G'
                  : '例如：东京 ARM 2C12G 主力'
              }
              className="input-base"
            />
          </div>
          {!isUpgradeMode && (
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
          )}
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
      </section>

      {/* Section 2: Hardware Spec Presets + Overrides */}
      <section className="glass-card p-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-indigo-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-indigo-300">
              <Cpu className="h-4 w-4" />
            </div>
            <div>
              <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                {isUpgradeMode ? '目标升级规格' : '计算规格'}
              </h3>
            </div>
          </div>

          <span className="glass-pill px-3 py-1 font-mono text-[11px] font-medium text-slate-600 dark:text-slate-300">
            {draft.shape || 'VM.Standard.A1.Flex'}
          </span>
        </div>

        {/* Quick Hardware Spec Selectable Tiles */}
        <div
          className={`mb-4 grid grid-cols-1 gap-3 sm:grid-cols-2 ${
            isUpgradeMode ? 'lg:grid-cols-3' : 'lg:grid-cols-4'
          }`}
        >
          {SPEC_TEMPLATES.filter((tpl) =>
            isUpgradeMode
              ? tpl.shape === 'VM.Standard.A1.Flex' && tpl.ocpus >= 2
              : tpl.key !== 'arm-3c18g'
          ).map((tpl) => {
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
                    boot_volume_size_in_gbs: isUpgradeMode
                      ? prev.boot_volume_size_in_gbs
                      : tpl.boot_volume_size_in_gbs,
                  }))
                }
                className={`group flex flex-col items-start justify-between rounded-[18px] border p-3.5 text-left transition-all duration-200 ${
                  matched
                    ? 'border-indigo-400/80 bg-indigo-50/90 shadow-[0_8px_22px_-10px_rgba(79,70,229,0.35),inset_0_1px_0_rgba(255,255,255,0.95)] dark:border-indigo-400/60 dark:bg-indigo-500/20 dark:shadow-[0_8px_22px_-10px_rgba(99,102,241,0.45)]'
                    : 'border-slate-200/80 bg-white/65 hover:border-indigo-300/70 hover:bg-white/95 dark:border-white/[0.09] dark:bg-white/[0.04] dark:hover:border-white/20 dark:hover:bg-white/[0.08]'
                }`}
              >
                <div className="flex w-full items-center justify-between gap-2">
                  <span
                    className={`text-xs font-semibold ${
                      matched
                        ? 'text-indigo-700 dark:text-indigo-200'
                        : 'text-slate-800 dark:text-slate-100'
                    }`}
                  >
                    {tpl.label}
                  </span>
                  {matched && (
                    <span className="flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-indigo-500 text-white shadow-sm">
                      <Check className="h-2.5 w-2.5" />
                    </span>
                  )}
                </div>
                <span className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
                  {tpl.badge}
                </span>
                <div className="mt-2.5 inline-flex items-center gap-1 rounded-lg bg-slate-100/90 px-2 py-0.5 font-mono text-[10px] text-slate-600 dark:bg-white/[0.07] dark:text-slate-300">
                  {isUpgradeMode
                    ? `${tpl.ocpus}C · ${tpl.memory_in_gbs}G`
                    : `${tpl.ocpus}C · ${tpl.memory_in_gbs}G · ${tpl.boot_volume_size_in_gbs}G`}
                </div>
              </button>
            );
          })}
        </div>

        {/* Fine-grained Spec Inputs */}
        <div className="glass-inset grid grid-cols-1 gap-4 p-4 sm:grid-cols-2 lg:grid-cols-4">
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
            <label className="label-base">
              {isUpgradeMode ? '目标 OCPU 核心数' : 'OCPU 核心数'}
            </label>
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
            <label className="label-base">
              {isUpgradeMode ? '目标内存 (GB)' : '内存 (GB)'}
            </label>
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

          {!isUpgradeMode && (
            <>
              <div className="lg:col-span-2">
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

              <div className="lg:col-span-2">
                <label className="label-base">引导卷性能 (VPU/GB)</label>
                <select
                  value={draft.boot_volume_vpus_per_gb || 10}
                  onChange={(e) =>
                    setDraft({
                      ...draft,
                      boot_volume_vpus_per_gb: Number(e.target.value),
                    })
                  }
                  className="input-base text-xs"
                >
                  {VPU_OPTIONS.map((opt) => (
                    <option
                      key={opt.value}
                      value={opt.value}
                      className={OPTION_CLASS}
                    >
                      {opt.label}
                    </option>
                  ))}
                </select>
              </div>
            </>
          )}
        </div>

        {/* Assign Public IPv4 & IPv6 Switches (Launch mode only) */}
        {!isUpgradeMode && (
          <div className="mt-3.5 grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="glass-inset flex items-center justify-between gap-4 px-4 py-3">
              <div className="text-xs font-medium text-slate-800 dark:text-slate-100">
                自动分配公网 IPv4
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={draft.assign_public_ip}
                onClick={() =>
                  setDraft({ ...draft, assign_public_ip: !draft.assign_public_ip })
                }
                className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/30 ${
                  draft.assign_public_ip
                    ? 'border-indigo-500 bg-indigo-500'
                    : 'border-slate-300 bg-slate-200 dark:border-white/15 dark:bg-white/10'
                }`}
              >
                <span
                  className={`inline-block h-4 w-4 transform rounded-full bg-white shadow-sm transition-transform duration-200 ${
                    draft.assign_public_ip ? 'translate-x-5' : 'translate-x-1'
                  }`}
                />
              </button>
            </div>

            <div className="glass-inset flex items-center justify-between gap-4 px-4 py-3">
              <div className="text-xs font-medium text-slate-800 dark:text-slate-100">
                自动分配 IPv6
              </div>
              <button
                type="button"
                role="switch"
                aria-checked={draft.assign_ipv6_ip}
                onClick={() =>
                  setDraft({ ...draft, assign_ipv6_ip: !draft.assign_ipv6_ip })
                }
                className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/30 ${
                  draft.assign_ipv6_ip
                    ? 'border-indigo-500 bg-indigo-500'
                    : 'border-slate-300 bg-slate-200 dark:border-white/15 dark:bg-white/10'
                }`}
              >
                <span
                  className={`inline-block h-4 w-4 transform rounded-full bg-white shadow-sm transition-transform duration-200 ${
                    draft.assign_ipv6_ip ? 'translate-x-5' : 'translate-x-1'
                  }`}
                />
              </button>
            </div>
          </div>
        )}
      </section>

      {/* Section 3 (Upgrade Mode): Target Region & Instance Picker */}
      {isUpgradeMode && (
        <section className="glass-card p-5">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-emerald-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-emerald-300">
                <ArrowUpCircle className="h-4 w-4" />
              </div>
              <div>
                <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                  选择要原地升级的目标实例
                </h3>
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  保留系统、数据与 IPv4/IPv6；升配成功时实例将自动重启约 1~2 分钟
                </p>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => void handleDiscover(false)}
                disabled={discovering}
                className="btn-emerald"
              >
                {discovering && !discoveringForce ? (
                  <Loader2 className="h-4 w-4 animate-spin" />
                ) : (
                  <Radar className="h-4 w-4" />
                )}
                拉取云端实例
              </button>
              {discovered && (
                <button
                  type="button"
                  onClick={() => void handleDiscover(true)}
                  disabled={discovering}
                  className="btn-secondary !px-3 !py-2 !text-xs"
                >
                  {discovering && discoveringForce ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <RefreshCw className="h-3.5 w-3.5" />
                  )}
                  强制刷新
                </button>
              )}
            </div>
          </div>

          <div className="glass-inset grid grid-cols-1 gap-4 p-4 md:grid-cols-2">
            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                  实例所在区域 (Region)
                </label>
                <button
                  type="button"
                  onClick={() => setCustomRegionMode((v) => !v)}
                  className="text-[11px] font-medium text-indigo-600 transition-colors hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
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
                    <option value="" className={OPTION_CLASS}>
                      {draft.region || '请选择区域...'}
                    </option>
                  )}
                  {COMMON_OCI_REGIONS.map((r) => (
                    <option
                      key={r.code}
                      value={r.code}
                      className={OPTION_CLASS}
                    >
                      {r.label}
                    </option>
                  ))}
                </select>
              )}
            </div>

            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                  目标实例 *
                </label>
                {hasInstances && (
                  <button
                    type="button"
                    onClick={() => setManualInstanceMode((v) => !v)}
                    className="inline-flex items-center gap-1 text-[11px] font-medium text-indigo-600 transition-colors hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
                  >
                    {showInstanceDropdown ? (
                      <>
                        <Edit3 className="h-3 w-3" />
                        手动填 OCID
                      </>
                    ) : (
                      <>
                        <List className="h-3 w-3" />
                        从列表选择
                      </>
                    )}
                  </button>
                )}
              </div>

              {showInstanceDropdown ? (
                <select
                  value={draft.target_instance_id ?? ''}
                  onChange={(e) => {
                    const id = e.target.value;
                    const picked = discoveredInstances.find((i) => i.id === id);
                    setDraft((prev) => ({
                      ...prev,
                      target_instance_id: id,
                      display_name: picked?.display_name || prev.display_name,
                      shape: picked?.shape || prev.shape,
                    }));
                  }}
                  className="input-base text-xs"
                >
                  <option value="" className={OPTION_CLASS}>
                    请选择要原地升级的实例（共 {discoveredInstances.length} 台）
                  </option>
                  {discoveredInstances.map((inst) => (
                    <option
                      key={inst.id}
                      value={inst.id}
                      className={OPTION_CLASS}
                    >
                      {inst.display_name} ·{' '}
                      {inst.ocpus && inst.memory_in_gbs
                        ? `${inst.ocpus}C/${inst.memory_in_gbs}G`
                        : inst.shape}{' '}
                      · {inst.lifecycle_state}
                    </option>
                  ))}
                  {draft.target_instance_id &&
                    !discoveredInstances.some(
                      (i) => i.id === draft.target_instance_id
                    ) && (
                      <option
                        value={draft.target_instance_id}
                        className={OPTION_CLASS}
                      >
                        当前已填 OCID: {draft.target_instance_id}
                      </option>
                    )}
                </select>
              ) : (
                <input
                  type="text"
                  value={draft.target_instance_id ?? ''}
                  onChange={(e) =>
                    setDraft({ ...draft, target_instance_id: e.target.value })
                  }
                  placeholder="ocid1.instance.oc1...（或点击右上角「拉取云端实例」）"
                  className="input-base font-mono text-xs"
                />
              )}
            </div>
          </div>

          {selectedInstanceObj && (
            <div className="mt-3 flex flex-wrap items-center gap-2 rounded-2xl border border-indigo-200/80 bg-indigo-50/65 px-3.5 py-2.5 text-xs text-slate-700 dark:border-indigo-400/25 dark:bg-indigo-500/[0.1] dark:text-slate-200">
              <span className="font-semibold">
                {selectedInstanceObj.display_name}
              </span>
              <span className="font-mono text-[11px] text-slate-500 dark:text-slate-400">
                {selectedInstanceObj.shape}
              </span>
              {selectedInstanceObj.ocpus && selectedInstanceObj.memory_in_gbs && (
                <span className="rounded-full border border-indigo-300/75 bg-white/80 px-2 py-0.5 font-mono text-[11px] font-medium text-indigo-700 dark:border-indigo-400/30 dark:bg-white/10 dark:text-indigo-200">
                  当前 {selectedInstanceObj.ocpus}C /{' '}
                  {selectedInstanceObj.memory_in_gbs}G → 目标 {draft.ocpus}C /{' '}
                  {draft.memory_in_gbs}G
                </span>
              )}
              <span className="rounded-full border border-emerald-300/75 bg-emerald-500/10 px-2 py-0.5 font-mono text-[11px] text-emerald-700 dark:border-emerald-400/25 dark:text-emerald-300">
                {selectedInstanceObj.lifecycle_state}
              </span>
            </div>
          )}
        </section>
      )}

      {/* Section 3, 4 & 4.5 (Launch Mode only) */}
      {!isUpgradeMode && (
      <>
      <section className="glass-card p-5">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-emerald-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-emerald-300">
              <Globe className="h-4 w-4" />
            </div>
            <div>
              <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                区域、网络与镜像
              </h3>
            </div>
          </div>

          <button
            type="button"
            onClick={() => void handleDiscover(false)}
            disabled={discovering}
            className="btn-emerald"
          >
            {discovering && !discoveringForce ? (
              <Loader2 className="h-4 w-4 animate-spin" />
            ) : (
              <Radar className="h-4 w-4" />
            )}
            拉取云端资源
          </button>
        </div>

        {discovered && (
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2.5 rounded-2xl border border-emerald-500/25 bg-emerald-500/[0.08] px-3.5 py-2 text-xs text-emerald-700 dark:border-emerald-400/25 dark:bg-emerald-500/[0.12] dark:text-emerald-300">
            <div className="flex flex-wrap items-center gap-2">
              <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />
              <span className="font-medium">
                已同步区域 <span className="font-mono">{discovered.region}</span>
              </span>
              <span className="text-emerald-600/70 dark:text-emerald-400/60">·</span>
              <span>{discoveredAds.length} 个可用域</span>
              <span className="text-emerald-600/70 dark:text-emerald-400/60">·</span>
              <span>{discoveredSubnets.length} 个子网</span>
              <span className="text-emerald-600/70 dark:text-emerald-400/60">·</span>
              <span>{discoveredImages.length} 个镜像</span>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {discovered.from_cache ? (
                <span className="inline-flex items-center gap-1 rounded-full border border-indigo-400/35 bg-indigo-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-indigo-700 dark:border-indigo-400/35 dark:bg-indigo-500/20 dark:text-indigo-200">
                  命中本地缓存 · 0 次 OCI 请求
                </span>
              ) : (
                <span className="inline-flex items-center gap-1 rounded-full border border-emerald-500/35 bg-emerald-500/[0.12] px-2.5 py-0.5 text-[11px] font-medium text-emerald-700 dark:border-emerald-400/35 dark:bg-emerald-500/20 dark:text-emerald-200">
                  已从 OCI 实时拉取
                </span>
              )}

              <button
                type="button"
                onClick={() => void handleDiscover(true)}
                disabled={discovering}
                className="btn-secondary !rounded-xl !px-2.5 !py-1 !text-[11px]"
                title="绕过后端缓存直接向 OCI 实时请求"
              >
                {discovering && discoveringForce ? (
                  <Loader2 className="h-3 w-3 animate-spin" />
                ) : (
                  <RefreshCw className="h-3 w-3" />
                )}
                强制刷新
              </button>
            </div>
          </div>
        )}

        <div className="space-y-4">
          {/* Region & Fault Domain */}
          <div className="glass-inset grid grid-cols-1 gap-4 p-4 md:grid-cols-2">
            <div>
              <div className="mb-1.5 flex items-center justify-between">
                <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
                  目标区域 (Region)
                </label>
                <button
                  type="button"
                  onClick={() => setCustomRegionMode((v) => !v)}
                  className="text-[11px] font-medium text-indigo-600 transition-colors hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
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
                    <option value="" className={OPTION_CLASS}>
                      {draft.region || '请选择区域...'}
                    </option>
                  )}
                  {COMMON_OCI_REGIONS.map((r) => (
                    <option
                      key={r.code}
                      value={r.code}
                      className={OPTION_CLASS}
                    >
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
                <option value="" className={OPTION_CLASS}>
                  自动推荐（不指定 FD，推荐）
                </option>
                {faultDomainOptions.map((fd) => (
                  <option key={fd} value={fd} className={OPTION_CLASS}>
                    {fd}
                  </option>
                ))}
              </select>
            </div>
          </div>

          {/* Availability Domains Multi-select Pill Checkboxes + Manual Add */}
          <div className="glass-inset p-4">
            <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
              <label className="text-xs font-medium text-slate-600 dark:text-slate-300">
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
                    className="font-medium text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
                  >
                    全选
                  </button>
                  <span className="text-slate-300 dark:text-slate-600">|</span>
                  <button
                    type="button"
                    onClick={() =>
                      setDraft((prev) => ({
                        ...prev,
                        availability_domains: [],
                      }))
                    }
                    className="text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200"
                  >
                    清空
                  </button>
                </div>
              )}
            </div>

            {allAdOptions.length > 0 ? (
              <div className="mb-3 flex flex-wrap gap-2">
                {allAdOptions.map((ad) => {
                  const checked = draftAds.includes(ad);
                  return (
                    <label
                      key={ad}
                      className={`inline-flex cursor-pointer items-center gap-2 rounded-full border px-3 py-1.5 font-mono text-xs transition-all ${
                        checked
                          ? 'border-indigo-400/75 bg-indigo-50/95 text-indigo-700 shadow-sm dark:border-indigo-400/55 dark:bg-indigo-500/20 dark:text-indigo-200'
                          : 'border-slate-200/90 bg-white/70 text-slate-600 hover:border-slate-300 hover:bg-white dark:border-white/[0.1] dark:bg-white/[0.04] dark:text-slate-300 dark:hover:border-white/20 dark:hover:bg-white/[0.08]'
                      }`}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleAd(ad)}
                        className="sr-only"
                      />
                      <span
                        className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-full border transition-colors ${
                          checked
                            ? 'border-indigo-500 bg-indigo-500 text-white'
                            : 'border-slate-300 bg-white dark:border-white/20 dark:bg-slate-900/60'
                        }`}
                      >
                        {checked && <Check className="h-2.5 w-2.5" />}
                      </span>
                      <span className="max-w-[260px] truncate" title={ad}>
                        {ad}
                      </span>
                    </label>
                  );
                })}
              </div>
            ) : (
              <div className="mb-3 rounded-xl border border-dashed border-slate-300/80 bg-white/50 px-3.5 py-2.5 text-xs text-slate-500 dark:border-white/[0.12] dark:bg-white/[0.02] dark:text-slate-400">
                尚未拉取到可用域，可点击右上角「拉取云端资源」自动获取，或在下方手动添加 AD 名称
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

          {/* Subnet & Image 2-Column Responsive Row */}
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            {/* Subnet Selector + Public/Private Pastel Badge + Manual OCID Toggle */}
            <div className="glass-inset flex flex-col justify-between p-4">
              <div>
                <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Network className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                    <label className="text-xs font-medium text-slate-700 dark:text-slate-200">
                      子网 (Subnet)
                    </label>
                    {selectedSubnetObj && (
                      <span
                        className={`inline-flex items-center rounded-full border px-2 py-0.5 text-[10px] font-medium ${
                          selectedSubnetObj.prohibit_public_ip
                            ? 'border-amber-400/40 bg-amber-500/[0.12] text-amber-700 dark:border-amber-400/35 dark:bg-amber-500/15 dark:text-amber-300'
                            : 'border-emerald-500/35 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300'
                        }`}
                      >
                        {selectedSubnetObj.prohibit_public_ip
                          ? '私有子网 · 仅内网'
                          : '公有子网 · 公网可用'}
                      </span>
                    )}
                    {selectedSubnetObj?.supports_ipv6 && (
                      <span className="inline-flex items-center rounded-full border border-indigo-400/40 bg-indigo-500/[0.12] px-2 py-0.5 text-[10px] font-medium text-indigo-700 dark:border-indigo-400/35 dark:bg-indigo-500/15 dark:text-indigo-300">
                        支持 IPv6
                      </span>
                    )}
                    {draft.assign_ipv6_ip &&
                      selectedSubnetObj &&
                      !selectedSubnetObj.supports_ipv6 && (
                        <span className="inline-flex items-center gap-1 rounded-full border border-amber-400/50 bg-amber-500/[0.12] px-2 py-0.5 text-[10px] font-medium text-amber-700 dark:border-amber-400/35 dark:bg-amber-500/15 dark:text-amber-300">
                          <AlertTriangle className="h-2.5 w-2.5" />
                          子网未启用 IPv6
                        </span>
                      )}
                  </div>

                  {hasSubnets && (
                    <button
                      type="button"
                      onClick={() => setManualSubnetMode((v) => !v)}
                      className="inline-flex items-center gap-1 text-[11px] font-medium text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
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
                    <option value="" className={OPTION_CLASS}>
                      请选择子网...
                    </option>
                    {discoveredSubnets.map((subnet) => (
                      <option
                        key={subnet.id}
                        value={subnet.id}
                        className={OPTION_CLASS}
                      >
                        {subnet.display_name} ({subnet.cidr_block}) —{' '}
                        {subnet.prohibit_public_ip ? '[仅内网]' : '[公网可用]'}
                        {subnet.supports_ipv6 ? ' [IPv6]' : ''}
                      </option>
                    ))}
                    {draft.subnet_id &&
                      !discoveredSubnets.some(
                        (s) => s.id === draft.subnet_id
                      ) && (
                        <option
                          value={draft.subnet_id}
                          className={OPTION_CLASS}
                        >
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
                    placeholder="ocid1.subnet.oc1.ap-tokyo-1.aaaa...（或点击上方拉取云端资源）"
                    className="input-base font-mono text-xs"
                  />
                )}
              </div>

              {selectedSubnetObj && (
                <div className="mt-2.5 flex flex-wrap items-center gap-2 text-[11px] text-slate-500 dark:text-slate-400">
                  <span className="rounded-md bg-white/80 px-2 py-0.5 font-mono text-slate-600 dark:bg-white/[0.06] dark:text-slate-300">
                    CIDR: {selectedSubnetObj.cidr_block}
                  </span>
                  <span className="truncate font-mono text-[10px] text-slate-400 dark:text-slate-500">
                    {selectedSubnetObj.id}
                  </span>
                </div>
              )}
            </div>

            {/* Image Selector + OS Filter Segmented Pills + Manual OCID Toggle */}
            <div className="glass-inset flex flex-col justify-between p-4">
              <div>
                <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <Disc3 className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
                    <label className="text-xs font-medium text-slate-700 dark:text-slate-200">
                      系统镜像 (Image)
                    </label>
                  </div>

                  {hasImages && (
                    <button
                      type="button"
                      onClick={() => setManualImageMode((v) => !v)}
                      className="inline-flex items-center gap-1 text-[11px] font-medium text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300"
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

                {showImageDropdown && (
                  <div className="glass-segment-track mb-2.5 rounded-xl p-0.5">
                    {OS_FILTERS.map((f) => {
                      const active = osFilter === f.value;
                      return (
                        <button
                          key={f.value}
                          type="button"
                          onClick={() => setOsFilter(f.value)}
                          className={`flex-1 rounded-[10px] px-2 py-1 text-center text-[11px] font-medium transition-all ${
                            active
                              ? 'glass-segment-btn-active'
                              : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-100'
                          }`}
                        >
                          {f.label}
                        </button>
                      );
                    })}
                  </div>
                )}

                {showImageDropdown ? (
                  <select
                    value={draft.image_id}
                    onChange={(e) =>
                      setDraft({ ...draft, image_id: e.target.value })
                    }
                    className="input-base text-xs"
                  >
                    <option value="" className={OPTION_CLASS}>
                      请选择镜像（按发布时间由新到旧，共 {filteredImages.length} 个）
                    </option>
                    {filteredImages.map((img) => (
                      <option
                        key={img.id}
                        value={img.id}
                        className={OPTION_CLASS}
                      >
                        {img.display_name} · {img.operating_system}{' '}
                        {img.operating_system_version} (
                        {formatShortDate(img.time_created)})
                      </option>
                    ))}
                    {draft.image_id &&
                      !filteredImages.some((i) => i.id === draft.image_id) && (
                        <option
                          value={draft.image_id}
                          className={OPTION_CLASS}
                        >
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
                    placeholder="ocid1.image.oc1.ap-tokyo-1.aaaa...（或点击上方拉取云端资源）"
                    className="input-base font-mono text-xs"
                  />
                )}
              </div>

              {selectedImageObj && (
                <div className="mt-2.5 flex flex-wrap items-center gap-2 text-[11px] text-slate-500 dark:text-slate-400">
                  <span className="rounded-md bg-white/80 px-2 py-0.5 font-medium text-slate-600 dark:bg-white/[0.06] dark:text-slate-300">
                    {selectedImageObj.operating_system}{' '}
                    {selectedImageObj.operating_system_version}
                  </span>
                  <span>
                    发布于 {formatShortDate(selectedImageObj.time_created)}
                  </span>
                </div>
              )}
            </div>
          </div>
        </div>
      </section>

      {/* Section 4: SSH Public Key + Ed25519 Generator */}
      <section className="glass-card p-5">
        <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-indigo-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-indigo-300">
              <KeyRound className="h-4 w-4" />
            </div>
            <div>
              <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                SSH 登录公钥
              </h3>
            </div>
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
              <Sparkles className="h-3.5 w-3.5 text-indigo-500 dark:text-indigo-400" />
            )}
            一键生成 Ed25519 密钥对
          </button>
        </div>

        <div className="glass-inset p-4">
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
            <div className="mt-3.5 rounded-[16px] border border-amber-300/80 bg-amber-50/90 p-3.5 dark:border-amber-400/35 dark:bg-amber-500/[0.12]">
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-start gap-2 text-xs font-medium text-amber-800 dark:text-amber-200">
                  <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
                  <span>
                    私钥仅本次显示、服务端不保存，请立即下载
                  </span>
                </div>
                <button
                  type="button"
                  onClick={() => setGeneratedKeyPair(null)}
                  className="rounded-lg p-1 text-amber-700/70 transition-colors hover:bg-amber-200/50 hover:text-amber-900 dark:text-amber-300/70 dark:hover:bg-amber-400/20 dark:hover:text-amber-100"
                  aria-label="关闭私钥提示"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
              <div className="mt-3 flex flex-wrap items-center gap-2">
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
                    <Check className="h-3.5 w-3.5 text-emerald-500 dark:text-emerald-400" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  {copiedPrivKey ? '已复制私钥' : '复制私钥内容'}
                </button>
              </div>
            </div>
          )}
        </div>
      </section>

      {/* Section 4.5: Collapsible Advanced Boot Options */}
      <section className="glass-card p-5">
        <button
          type="button"
          onClick={() => setAdvancedOpen((v) => !v)}
          aria-expanded={advancedOpen}
          className="flex w-full items-center justify-between gap-3 text-left focus:outline-none"
        >
          <div className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-indigo-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-indigo-300">
              <Settings2 className="h-4 w-4" />
            </div>
            <div className="flex items-center gap-2">
              <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                高级开机选项
              </h3>
              {activeAdvancedCount > 0 && (
                <span className="inline-flex items-center rounded-full border border-indigo-400/40 bg-indigo-500/[0.12] px-2 py-0.5 font-mono text-[10px] font-medium text-indigo-700 dark:border-indigo-400/35 dark:bg-indigo-500/20 dark:text-indigo-200">
                  {activeAdvancedCount} 项已启用
                </span>
              )}
            </div>
          </div>

          <ChevronDown
            className={`h-4 w-4 shrink-0 text-slate-400 transition-transform duration-200 dark:text-slate-500 ${
              advancedOpen ? 'rotate-180' : ''
            }`}
          />
        </button>

        {advancedOpen && (
          <div className="mt-4 space-y-4">
            <div className="glass-inset p-4">
              <label className="label-base">Cloud-Init 初始化脚本</label>
              <textarea
                value={draft.cloud_init_script}
                onChange={(e) =>
                  setDraft({ ...draft, cloud_init_script: e.target.value })
                }
                rows={4}
                placeholder="#!/bin/bash 或 #cloud-config（自动 Base64 编码）"
                className="input-base font-mono text-xs"
              />
            </div>

            <div className="glass-inset grid grid-cols-1 gap-4 p-4 sm:grid-cols-2">
              <div>
                <label className="label-base">自定义内网 IPv4</label>
                <input
                  type="text"
                  value={draft.private_ip}
                  onChange={(e) =>
                    setDraft({ ...draft, private_ip: e.target.value })
                  }
                  placeholder="留空自动分配"
                  className="input-base font-mono text-xs"
                />
              </div>

              <div>
                <label className="label-base">主机名标签 (Hostname)</label>
                <input
                  type="text"
                  value={draft.hostname_label}
                  onChange={(e) =>
                    setDraft({ ...draft, hostname_label: e.target.value })
                  }
                  placeholder="留空自动生成"
                  className="input-base font-mono text-xs"
                />
              </div>

              <div className="sm:col-span-2">
                <label className="label-base">网络安全组 NSG OCID</label>
                <input
                  type="text"
                  value={nsgInput}
                  onChange={(e) => {
                    const raw = e.target.value;
                    setNsgInput(raw);
                    setDraft((prev) => ({
                      ...prev,
                      nsg_ids: parseNsgIds(raw),
                    }));
                  }}
                  placeholder="ocid1.networksecuritygroup...（多个逗号分隔，可选）"
                  className="input-base font-mono text-xs"
                />
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="glass-inset flex items-center justify-between gap-4 px-4 py-3">
                <div className="text-xs font-medium text-slate-800 dark:text-slate-100">
                  引导卷传输中加密
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={draft.is_pv_encryption_in_transit_enabled}
                  onClick={() =>
                    setDraft({
                      ...draft,
                      is_pv_encryption_in_transit_enabled:
                        !draft.is_pv_encryption_in_transit_enabled,
                    })
                  }
                  className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/30 ${
                    draft.is_pv_encryption_in_transit_enabled
                      ? 'border-indigo-500 bg-indigo-500'
                      : 'border-slate-300 bg-slate-200 dark:border-white/15 dark:bg-white/10'
                  }`}
                >
                  <span
                    className={`inline-block h-4 w-4 transform rounded-full bg-white shadow-sm transition-transform duration-200 ${
                      draft.is_pv_encryption_in_transit_enabled
                        ? 'translate-x-5'
                        : 'translate-x-1'
                    }`}
                  />
                </button>
              </div>

              <div className="glass-inset flex items-center justify-between gap-4 px-4 py-3">
                <div className="text-xs font-medium text-slate-800 dark:text-slate-100">
                  仅启用 IMDSv2
                </div>
                <button
                  type="button"
                  role="switch"
                  aria-checked={draft.disable_legacy_imds}
                  onClick={() =>
                    setDraft({
                      ...draft,
                      disable_legacy_imds: !draft.disable_legacy_imds,
                    })
                  }
                  className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-indigo-500/30 ${
                    draft.disable_legacy_imds
                      ? 'border-indigo-500 bg-indigo-500'
                      : 'border-slate-300 bg-slate-200 dark:border-white/15 dark:bg-white/10'
                  }`}
                >
                  <span
                    className={`inline-block h-4 w-4 transform rounded-full bg-white shadow-sm transition-transform duration-200 ${
                      draft.disable_legacy_imds
                        ? 'translate-x-5'
                        : 'translate-x-1'
                    }`}
                  />
                </button>
              </div>
            </div>
          </div>
        )}
      </section>

      </>
      )}

      {/* Section 5: Retry Strategy Presets + Detailed Numeric Inputs */}
      <section className="glass-card p-5">
        <div className="mb-4 flex items-center gap-2.5">
          <div className="flex h-8 w-8 items-center justify-center rounded-xl border border-slate-200/80 bg-white/80 text-indigo-600 shadow-sm dark:border-white/[0.1] dark:bg-white/[0.07] dark:text-indigo-300">
            <Timer className="h-4 w-4" />
          </div>
          <div>
            <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
              重试节奏
            </h3>
          </div>
        </div>

        {/* Quick Retry Rhythm Preset Tiles */}
        <div className="mb-4 grid grid-cols-1 gap-3 sm:grid-cols-3">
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
                className={`flex flex-col items-start rounded-[18px] border p-3.5 text-left transition-all duration-200 ${
                  matched
                    ? 'border-indigo-400/80 bg-indigo-50/90 shadow-[0_8px_22px_-10px_rgba(79,70,229,0.35),inset_0_1px_0_rgba(255,255,255,0.95)] dark:border-indigo-400/60 dark:bg-indigo-500/20 dark:shadow-[0_8px_22px_-10px_rgba(99,102,241,0.45)]'
                    : 'border-slate-200/80 bg-white/65 hover:border-indigo-300/70 hover:bg-white/95 dark:border-white/[0.09] dark:bg-white/[0.04] dark:hover:border-white/20 dark:hover:bg-white/[0.08]'
                }`}
              >
                <div className="flex w-full items-center justify-between gap-2">
                  <span
                    className={`text-xs font-semibold ${
                      matched
                        ? 'text-indigo-700 dark:text-indigo-200'
                        : 'text-slate-800 dark:text-slate-100'
                    }`}
                  >
                    {tpl.label}
                  </span>
                  {matched && (
                    <span className="flex h-4 w-4 shrink-0 items-center justify-center rounded-full bg-indigo-500 text-white shadow-sm">
                      <Check className="h-2.5 w-2.5" />
                    </span>
                  )}
                </div>
                <span className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
                  {tpl.hint}
                </span>
              </button>
            );
          })}
        </div>

        {/* Detailed Numeric Inputs */}
        <div className="glass-inset grid grid-cols-1 gap-4 p-4 sm:grid-cols-2 lg:grid-cols-3">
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
              min={60}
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
            <p className="mt-1.5 text-[11px] text-slate-500 dark:text-slate-400">
              安全下限 60 秒，防止触发 OCI 限流
            </p>
          </div>

          <div>
            <label className="label-base">最大探测间隔（秒）</label>
            <input
              type="number"
              min={60}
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
      </section>

      {/* Clean Bottom Action Bar */}
      <div className="glass-card flex flex-wrap items-center justify-between gap-3 p-4">
        <div className="flex items-center gap-2.5 text-xs">
          <span
            className={`h-2 w-2 shrink-0 rounded-full ${
              isCreatingNew
                ? 'bg-indigo-500 dark:bg-indigo-400'
                : isDirty
                  ? 'bg-amber-500 dark:bg-amber-400'
                  : 'bg-emerald-500 dark:bg-emerald-400'
            }`}
          />
          <span className="font-medium text-slate-700 dark:text-slate-200">
            {isCreatingNew
              ? '新建草稿'
              : isDirty
                ? '有未保存改动'
                : '已保存'}
          </span>
        </div>

        <div className="flex items-center gap-2.5">
          {isEditingRunning && runningPresetDirty && !isDirty && onRestartSniper && (
            <button
              type="button"
              onClick={async () => {
                if (selectedPreset && selectedPreset.id !== activePresetId) {
                  await api.activatePreset(selectedPreset.id);
                  await onRefreshConfig();
                }
                await onRestartSniper();
              }}
              disabled={restartingSniper}
              className="btn-emerald py-2 text-xs"
            >
              {restartingSniper ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <RefreshCw className="h-3.5 w-3.5" />
              )}
              应用新配置并重启
            </button>
          )}
          <button
            type="button"
            onClick={handleReset}
            disabled={saving || (!isCreatingNew && !isDirty)}
            className="btn-secondary py-2 text-xs"
          >
            <RotateCcw className="h-3.5 w-3.5" />
            还原修改
          </button>
          <button
            type="button"
            onClick={handleSave}
            disabled={saving}
            className="btn-primary px-5 py-2 text-xs"
          >
            {saving ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Save className="h-3.5 w-3.5" />
            )}
            保存方案
          </button>
        </div>
      </div>
    </div>
  );
}
