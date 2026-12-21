import type {
  ApiEnvelope,
  AuthStatus,
  LogEntry,
  NotifyTestResult,
  NotifyUpdatePayload,
  OciDiscoverResult,
  OciParseResult,
  OciRateStatus,
  OciTestResult,
  OciUpdatePayload,
  PreflightResult,
  Preset,
  RateLimitConfig,
  SanitizedConfig,
  SniperStatus,
  SshKeyPair,
} from '../types/api';

export class ApiError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(handler: (() => void) | null) {
  unauthorizedHandler = handler;
}

async function request<T>(
  path: string,
  options: RequestInit = {},
  suppressAuthRedirect = false
): Promise<T> {
  const headers = new Headers(options.headers);
  if (options.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }

  const res = await fetch(path, {
    credentials: 'same-origin',
    ...options,
    headers,
  });

  if (res.status === 401 && !suppressAuthRedirect) {
    unauthorizedHandler?.();
  }

  let payload: ApiEnvelope<T> | null = null;
  try {
    payload = (await res.json()) as ApiEnvelope<T>;
  } catch {
    if (!res.ok) {
      throw new ApiError(`请求失败 (HTTP ${res.status})`, res.status);
    }
    return undefined as T;
  }

  if (!res.ok || !payload.ok) {
    throw new ApiError(
      payload.error || `请求失败 (HTTP ${res.status})`,
      res.status
    );
  }

  return payload.data as T;
}

export const api = {
  // Auth
  getAuthStatus: () => request<AuthStatus>('/api/auth/status', {}, true),
  setupPassword: (password: string) =>
    request<void>(
      '/api/auth/setup',
      { method: 'POST', body: JSON.stringify({ password }) },
      true
    ),
  login: (password: string) =>
    request<void>(
      '/api/auth/login',
      { method: 'POST', body: JSON.stringify({ password }) },
      true
    ),
  logout: () => request<void>('/api/auth/logout', { method: 'POST' }),
  changePassword: (current_password: string, new_password: string) =>
    request<void>('/api/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    }),

  // Config & Presets
  getConfig: () => request<SanitizedConfig>('/api/config'),
  updateOciConfig: (payload: OciUpdatePayload) =>
    request<void>('/api/config/oci', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
  parseOciConfig: (raw_config: string) =>
    request<OciParseResult>('/api/config/oci/parse', {
      method: 'POST',
      body: JSON.stringify({ raw_config }),
    }),
  uploadOciKey: (private_key_pem: string) =>
    request<void>('/api/config/oci/key', {
      method: 'POST',
      body: JSON.stringify({ private_key_pem }),
    }),
  generateSshKey: () =>
    request<SshKeyPair>('/api/config/ssh/generate', { method: 'POST' }),

  createPreset: (preset: Preset) =>
    request<{ preset: Preset }>('/api/presets', {
      method: 'POST',
      body: JSON.stringify(preset),
    }),
  updatePreset: (id: string, preset: Preset) =>
    request<{ preset: Preset; restarted: boolean; affects_running?: boolean }>(
      `/api/presets/${encodeURIComponent(id)}`,
      {
        method: 'PUT',
        body: JSON.stringify(preset),
      }
    ),
  deletePreset: (id: string) =>
    request<{ active_preset_id: string }>(
      `/api/presets/${encodeURIComponent(id)}`,
      { method: 'DELETE' }
    ),
  activatePreset: (id: string) =>
    request<{ active_preset_id: string; restarted: boolean }>(
      `/api/presets/${encodeURIComponent(id)}/activate`,
      { method: 'POST' }
    ),

  updateNotifyConfig: (payload: NotifyUpdatePayload) =>
    request<void>('/api/config/notify', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  updateRateLimit: (payload: RateLimitConfig) =>
    request<RateLimitConfig>('/api/config/rate-limit', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  // OCI Discovery & Rate Governance
  getRateStatus: () => request<OciRateStatus>('/api/oci/rate-status'),
  testOci: () => request<OciTestResult>('/api/oci/test', { method: 'POST' }),
  discoverOci: (params: {
    region?: string;
    shape?: string;
    compartment_id?: string;
    force_refresh?: boolean;
  }) =>
    request<OciDiscoverResult>('/api/oci/discover', {
      method: 'POST',
      body: JSON.stringify(params),
    }),

  // Notify Test
  testNotify: (body: { use_unsaved?: boolean; notify?: NotifyUpdatePayload }) =>
    request<NotifyTestResult>('/api/notify/test', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  // Sniper Control & Logs
  getSniperStatus: () => request<SniperStatus>('/api/sniper/status'),
  preflight: () =>
    request<PreflightResult>('/api/sniper/preflight', { method: 'POST' }),
  startSniper: () =>
    request<SniperStatus>('/api/sniper/start', { method: 'POST' }),
  restartSniper: () =>
    request<SniperStatus>('/api/sniper/restart', { method: 'POST' }),
  stopSniper: () =>
    request<SniperStatus>('/api/sniper/stop', { method: 'POST' }),
  probeSniper: () =>
    request<SniperStatus>('/api/sniper/probe', { method: 'POST' }),

  getRecentLogs: (limit = 200) =>
    request<{ entries: LogEntry[] }>(`/api/logs/recent?limit=${limit}`),
  clearLogs: () => request<void>('/api/logs', { method: 'DELETE' }),
  getLogsDownloadUrl: () => '/api/logs/download',
};
