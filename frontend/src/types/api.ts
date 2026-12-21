export interface ApiEnvelope<T> {
  ok: boolean;
  data?: T;
  error?: string;
}

export interface AuthStatus {
  initialized: boolean;
  authenticated: boolean;
}

export interface RetryConfig {
  max_hours: number;
  min_interval_sec: number;
  max_interval_sec: number;
  max_429_streak: number;
  backoff_429_base_sec: number;
  max_network_error_streak: number;
}

export type PresetMode = 'launch' | 'upgrade';

export interface Preset {
  id: string;
  name: string;
  description: string;
  mode?: PresetMode;
  target_instance_id?: string;
  display_name: string;
  region: string;
  availability_domains: string[];
  fault_domain: string;
  shape: string;
  ocpus: number;
  memory_in_gbs: number;
  boot_volume_size_in_gbs: number;
  boot_volume_vpus_per_gb: number;
  subnet_id: string;
  image_id: string;
  assign_public_ip: boolean;
  assign_ipv6_ip: boolean;
  assign_private_dns_record: boolean;
  private_ip: string;
  hostname_label: string;
  nsg_ids: string[];
  is_pv_encryption_in_transit_enabled: boolean;
  disable_legacy_imds: boolean;
  cloud_init_script: string;
  ssh_public_key: string;
  retry: RetryConfig;
}

export interface SanitizedOciConfig {
  user_ocid: string;
  fingerprint: string;
  tenancy_ocid: string;
  region: string;
  compartment_id: string;
  key_file_path: string;
  has_private_key: boolean;
  passphrase: string;
  has_passphrase: boolean;
}

export interface SanitizedTelegramConfig {
  enabled: boolean;
  bot_token: string;
  has_bot_token: boolean;
  chat_id: string;
  api_base: string;
  proxy_url: string;
}

export interface SanitizedWecomConfig {
  enabled: boolean;
  mode: 'webhook' | 'app';
  webhook_url: string;
  has_webhook_url: boolean;
  corp_id: string;
  agent_id: number;
  corp_secret: string;
  has_corp_secret: boolean;
  to_user: string;
}

export interface SanitizedNotifyConfig {
  on_success: boolean;
  on_fatal_error: boolean;
  on_timeout: boolean;
  heartbeat_hours: number;
  telegram: SanitizedTelegramConfig;
  wecom: SanitizedWecomConfig;
}

export interface RateLimitConfig {
  max_requests_per_hour: number;
  min_request_gap_ms: number;
  discover_cache_sec: number;
  action_cooldown_sec: number;
  probe_cooldown_sec: number;
  global_429_cooldown_sec: number;
}

export interface OciRateStatus {
  requests_last_minute: number;
  requests_last_hour: number;
  requests_today: number;
  max_requests_per_hour: number;
  min_request_gap_ms: number;
  budget_remaining_hour: number;
  by_category: Record<string, number>;
  last_request_at?: string;
  global_429_until?: string;
  discover_cached_until?: string;
  cooldowns: Record<string, number>;
}

export interface SanitizedConfig {
  oci: SanitizedOciConfig;
  active_preset_id: string;
  presets: Preset[];
  notify: SanitizedNotifyConfig;
  rate_limit: RateLimitConfig;
}

export interface OciUpdatePayload {
  user_ocid: string;
  fingerprint: string;
  tenancy_ocid: string;
  region: string;
  compartment_id: string;
  passphrase: string;
}

export interface OciParseResult {
  user_ocid: string;
  fingerprint: string;
  tenancy_ocid: string;
  region: string;
}

export interface SshKeyPair {
  public_key: string;
  private_key_pem: string;
}

export interface NotifyUpdatePayload {
  on_success: boolean;
  on_fatal_error: boolean;
  on_timeout: boolean;
  heartbeat_hours: number;
  telegram: {
    enabled: boolean;
    bot_token: string;
    chat_id: string;
    api_base: string;
    proxy_url: string;
  };
  wecom: {
    enabled: boolean;
    mode: 'webhook' | 'app';
    webhook_url: string;
    corp_id: string;
    agent_id: number;
    corp_secret: string;
    to_user: string;
  };
}

export interface SubnetItem {
  id: string;
  display_name: string;
  cidr_block: string;
  vcn_id: string;
  prohibit_public_ip: boolean;
  ipv6_cidr_block?: string;
  supports_ipv6?: boolean;
}

export interface ImageItem {
  id: string;
  display_name: string;
  operating_system: string;
  operating_system_version: string;
  time_created: string;
}

export interface InstanceSummary {
  id: string;
  display_name: string;
  lifecycle_state: string;
  shape: string;
  ocpus?: number;
  memory_in_gbs?: number;
  availability_domain: string;
  public_ip: string;
  private_ip: string;
  ipv6_address?: string;
}

export interface OciTestResult {
  tenancy_name: string;
  region: string;
  instances: InstanceSummary[];
}

export interface OciDiscoverResult {
  region: string;
  availability_domains: string[];
  fault_domains: string[];
  subnets: SubnetItem[];
  images: ImageItem[];
  instances: InstanceSummary[];
  from_cache?: boolean;
  cached_until?: string;
}

export interface NotifyTestChannelResult {
  channel: string;
  enabled: boolean;
  success: boolean;
  error?: string;
  latency_ms: number;
}

export interface NotifyTestResult {
  results: NotifyTestChannelResult[];
}

export type SniperState =
  | 'idle'
  | 'running'
  | 'cooling_429'
  | 'succeeded'
  | 'stopped_error'
  | 'stopped_timeout';

export interface SniperResult {
  instance_id: string;
  display_name: string;
  lifecycle_state: string;
  region: string;
  availability_domain: string;
  shape: string;
  ocpus: number;
  memory_in_gbs: number;
  public_ip: string;
  private_ip: string;
  ipv6_address?: string;
}

export interface SniperStatus {
  state: SniperState;
  active_preset_id: string;
  active_preset_name: string;
  started_at?: string;
  deadline_at?: string;
  next_attempt_at?: string;
  attempts: number;
  capacity_errors: number;
  rate_limit_hits: number;
  network_errors: number;
  last_error?: string;
  last_attempt_at?: string;
  result?: SniperResult;
}

export interface PreflightCheck {
  name: string;
  passed: boolean;
  message: string;
}

export interface PreflightResult {
  passed: boolean;
  checks: PreflightCheck[];
}

export type LogLevel = 'INFO' | 'WARN' | 'ERROR' | 'SUCCESS';

export interface LogEntry {
  id: number;
  timestamp: string;
  level: LogLevel;
  message: string;
}
