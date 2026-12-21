export function formatDurationSeconds(totalSeconds: number): string {
  const sec = Math.max(0, Math.floor(totalSeconds));
  const days = Math.floor(sec / 86400);
  const hours = Math.floor((sec % 86400) / 3600);
  const minutes = Math.floor((sec % 3600) / 60);
  const seconds = sec % 60;

  const pad = (n: number) => String(n).padStart(2, '0');
  if (days > 0) {
    return `${days}天 ${pad(hours)}:${pad(minutes)}:${pad(seconds)}`;
  }
  return `${pad(hours)}:${pad(minutes)}:${pad(seconds)}`;
}

export function formatCountdownMs(targetIso?: string, nowMs = Date.now()): string {
  if (!targetIso) return '--:--';
  const target = Date.parse(targetIso);
  if (Number.isNaN(target)) return '--:--';
  const diffSec = Math.max(0, Math.ceil((target - nowMs) / 1000));
  const hours = Math.floor(diffSec / 3600);
  const minutes = Math.floor((diffSec % 3600) / 60);
  const seconds = diffSec % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  if (hours > 0) {
    return `${pad(hours)}:${pad(minutes)}:${pad(seconds)}`;
  }
  return `${pad(minutes)}:${pad(seconds)}`;
}

export function formatElapsedFromIso(startIso?: string, nowMs = Date.now()): string {
  if (!startIso) return '00:00:00';
  const start = Date.parse(startIso);
  if (Number.isNaN(start)) return '00:00:00';
  return formatDurationSeconds((nowMs - start) / 1000);
}

export function formatDateTime(iso?: string): string {
  if (!iso) return '—';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toLocaleString('zh-CN', {
    hour12: false,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

export function formatLogTime(iso?: string): string {
  if (!iso) return '--:--:--';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toLocaleTimeString('zh-CN', {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });
}

export function formatShortDate(iso?: string): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso.slice(0, 10);
  return date.toISOString().slice(0, 10);
}

/**
 * Translates any raw OCI/network technical message into simple Chinese as a UI fallback.
 */
export function formatFriendlyNotice(raw?: string): string {
  if (!raw) return '';
  const text = raw.trim();
  if (!text) return '';

  const stripped = text.replace(/\s*\(opc-request-id:[^)]*\)/gi, '').trim();
  const lower = stripped.toLowerCase();

  if (
    lower.includes('out of host capacity') ||
    lower.includes('out of capacity') ||
    lower.startsWith('capacity |')
  ) {
    return '当前可用区暂时缺货（暂无可用实例容量），将继续自动重试';
  }
  if (
    lower.includes('too many requests') ||
    lower.includes('toomanyrequests') ||
    lower.startsWith('rate_limit |')
  ) {
    return '触发甲骨文接口限流（请求过于频繁），已自动进入冷静期等待';
  }
  if (lower.includes('notauthenticated') || lower.includes('http 401')) {
    return '甲骨文身份认证失败（401），请检查 User OCID、指纹、私钥或私钥密码';
  }
  if (lower.includes('notauthorizedornotfound') || lower.includes('http 404')) {
    return '找不到目标资源或无权访问（404），请重新拉取并检查区域、子网或系统镜像';
  }
  if (lower.includes('notauthorized') || lower.includes('http 403')) {
    return '无权访问目标资源（403），请检查账号权限或所在区域';
  }
  if (lower.includes('limitexceeded') || lower.includes('limit exceeded')) {
    return '账号资源配额已满，请检查免费额度或清理已有实例和引导卷';
  }
  if (lower.includes('deadline exceeded') || lower.includes('timeout')) {
    return '连接甲骨文服务器超时，请检查网络，稍后自动重试';
  }
  if (
    lower.includes('http 500') ||
    lower.includes('http 502') ||
    lower.includes('http 503') ||
    lower.includes('http 504')
  ) {
    return '甲骨文服务器暂时繁忙，稍后自动重试';
  }
  return stripped;
}

export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export function downloadTextFile(filename: string, content: string): void {
  const blob = new Blob([content], { type: 'text/plain;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  URL.revokeObjectURL(url);
}
