import type { SniperState } from '../types/api';

interface StateMeta {
  label: string;
  dotClass: string;
  badgeClass: string;
  pulse: boolean;
}

export const SNIPER_STATE_META: Record<SniperState, StateMeta> = {
  idle: {
    label: '待机空闲',
    dotClass: 'bg-slate-400',
    badgeClass: 'border-slate-700 bg-slate-800/80 text-slate-300',
    pulse: false,
  },
  running: {
    label: '正在抢机',
    dotClass: 'bg-indigo-400',
    badgeClass: 'border-indigo-500/40 bg-indigo-500/15 text-indigo-300',
    pulse: true,
  },
  cooling_429: {
    label: '429 限流冷却',
    dotClass: 'bg-amber-400',
    badgeClass: 'border-amber-500/40 bg-amber-500/15 text-amber-300',
    pulse: true,
  },
  succeeded: {
    label: '抢机成功',
    dotClass: 'bg-emerald-400',
    badgeClass: 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300',
    pulse: false,
  },
  stopped_error: {
    label: '异常止损',
    dotClass: 'bg-rose-400',
    badgeClass: 'border-rose-500/40 bg-rose-500/15 text-rose-300',
    pulse: false,
  },
  stopped_timeout: {
    label: '超时结束',
    dotClass: 'bg-orange-400',
    badgeClass: 'border-orange-500/40 bg-orange-500/15 text-orange-300',
    pulse: false,
  },
};

interface StatusBadgeProps {
  state: SniperState;
  size?: 'sm' | 'md';
}

export function StatusBadge({ state, size = 'md' }: StatusBadgeProps) {
  const meta = SNIPER_STATE_META[state] ?? SNIPER_STATE_META.idle;
  const sizeCls =
    size === 'sm' ? 'px-2 py-0.5 text-xs gap-1.5' : 'px-3 py-1 text-xs font-medium gap-2';

  return (
    <span
      className={`inline-flex items-center rounded-full border ${meta.badgeClass} ${sizeCls}`}
    >
      <span className="relative flex h-2 w-2">
        {meta.pulse && (
          <span
            className={`absolute inline-flex h-full w-full animate-ping rounded-full opacity-75 ${meta.dotClass}`}
          />
        )}
        <span
          className={`relative inline-flex h-2 w-2 rounded-full ${meta.dotClass}`}
        />
      </span>
      {meta.label}
    </span>
  );
}
