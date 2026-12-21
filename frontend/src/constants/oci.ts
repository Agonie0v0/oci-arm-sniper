import type { Preset, RetryConfig } from '../types/api';

export interface RegionOption {
  code: string;
  label: string;
}

export const COMMON_OCI_REGIONS: RegionOption[] = [
  { code: 'ap-tokyo-1', label: '日本东京 (ap-tokyo-1)' },
  { code: 'ap-osaka-1', label: '日本大阪 (ap-osaka-1)' },
  { code: 'ap-seoul-1', label: '韩国首尔 (ap-seoul-1)' },
  { code: 'ap-chuncheon-1', label: '韩国春川 (ap-chuncheon-1)' },
  { code: 'ap-singapore-1', label: '新加坡 (ap-singapore-1)' },
  { code: 'us-sanjose-1', label: '美国圣何塞 (us-sanjose-1)' },
  { code: 'us-phoenix-1', label: '美国凤凰城 (us-phoenix-1)' },
  { code: 'us-ashburn-1', label: '美国阿什本 (us-ashburn-1)' },
  { code: 'eu-frankfurt-1', label: '德国法兰克福 (eu-frankfurt-1)' },
  { code: 'uk-london-1', label: '英国伦敦 (uk-london-1)' },
  { code: 'eu-amsterdam-1', label: '荷兰阿姆斯特丹 (eu-amsterdam-1)' },
  { code: 'eu-marseille-1', label: '法国马赛 (eu-marseille-1)' },
  { code: 'ap-sydney-1', label: '澳大利亚悉尼 (ap-sydney-1)' },
  { code: 'ca-toronto-1', label: '加拿大多伦多 (ca-toronto-1)' },
  { code: 'sa-saopaulo-1', label: '巴西圣保罗 (sa-saopaulo-1)' },
];

export interface SpecPresetTemplate {
  key: string;
  label: string;
  badge: string;
  shape: string;
  ocpus: number;
  memory_in_gbs: number;
  boot_volume_size_in_gbs: number;
}

export const SPEC_TEMPLATES: SpecPresetTemplate[] = [
  {
    key: 'arm-2c12g',
    label: 'ARM 2C 12G (推荐)',
    badge: '免费额度黄金配比',
    shape: 'VM.Standard.A1.Flex',
    ocpus: 2,
    memory_in_gbs: 12,
    boot_volume_size_in_gbs: 50,
  },
  {
    key: 'arm-3c18g',
    label: 'ARM 3C 18G (分步升配)',
    badge: '适合 2C→3C→4C 阶梯升配',
    shape: 'VM.Standard.A1.Flex',
    ocpus: 3,
    memory_in_gbs: 18,
    boot_volume_size_in_gbs: 100,
  },
  {
    key: 'arm-4c24g',
    label: 'ARM 4C 24G (满血)',
    badge: '单机顶配免费额度',
    shape: 'VM.Standard.A1.Flex',
    ocpus: 4,
    memory_in_gbs: 24,
    boot_volume_size_in_gbs: 100,
  },
  {
    key: 'arm-1c6g',
    label: 'ARM 1C 6G (轻量)',
    badge: '高成功率试探',
    shape: 'VM.Standard.A1.Flex',
    ocpus: 1,
    memory_in_gbs: 6,
    boot_volume_size_in_gbs: 50,
  },
  {
    key: 'amd-micro',
    label: 'AMD 1C 1G (Micro)',
    badge: '永久免费 x86',
    shape: 'VM.Standard.E2.1.Micro',
    ocpus: 1,
    memory_in_gbs: 1,
    boot_volume_size_in_gbs: 50,
  },
];

export interface RetryPresetTemplate {
  key: string;
  label: string;
  hint: string;
  retry: RetryConfig;
}

export const RETRY_TEMPLATES: RetryPresetTemplate[] = [
  {
    key: 'ultra-conservative',
    label: '极度保守 (10-20 分钟)',
    hint: '最低 OCI API 消耗，适合长期静默挂机',
    retry: {
      max_hours: 72,
      min_interval_sec: 600,
      max_interval_sec: 1200,
      max_429_streak: 3,
      backoff_429_base_sec: 900,
      max_network_error_streak: 5,
    },
  },
  {
    key: 'steady',
    label: '稳健推荐 (3-6 分钟)',
    hint: '兼顾探测效率与 429 安全边界（推荐）',
    retry: {
      max_hours: 48,
      min_interval_sec: 180,
      max_interval_sec: 360,
      max_429_streak: 3,
      backoff_429_base_sec: 900,
      max_network_error_streak: 5,
    },
  },
  {
    key: 'balanced',
    label: '标准均衡 (60-120 秒)',
    hint: '较高探测频率，仍遵守 60 秒安全下限',
    retry: {
      max_hours: 48,
      min_interval_sec: 60,
      max_interval_sec: 120,
      max_429_streak: 3,
      backoff_429_base_sec: 900,
      max_network_error_streak: 5,
    },
  },
];

export const DEFAULT_FAULT_DOMAINS = [
  'FAULT-DOMAIN-1',
  'FAULT-DOMAIN-2',
  'FAULT-DOMAIN-3',
];

export function createEmptyPreset(defaultRegion = 'ap-tokyo-1'): Preset {
  return {
    id: '',
    name: '新建 ARM 方案',
    description: '',
    mode: 'launch',
    target_instance_id: '',
    display_name: 'oci-arm-node',
    region: defaultRegion || 'ap-tokyo-1',
    availability_domains: [],
    fault_domain: '',
    shape: 'VM.Standard.A1.Flex',
    ocpus: 2,
    memory_in_gbs: 12,
    boot_volume_size_in_gbs: 50,
    boot_volume_vpus_per_gb: 10,
    subnet_id: '',
    image_id: '',
    assign_public_ip: true,
    assign_ipv6_ip: false,
    assign_private_dns_record: true,
    private_ip: '',
    hostname_label: '',
    nsg_ids: [],
    is_pv_encryption_in_transit_enabled: false,
    disable_legacy_imds: false,
    cloud_init_script: '',
    ssh_public_key: '',
    retry: {
      max_hours: 48,
      min_interval_sec: 180,
      max_interval_sec: 360,
      max_429_streak: 3,
      backoff_429_base_sec: 900,
      max_network_error_streak: 5,
    },
  };
}
