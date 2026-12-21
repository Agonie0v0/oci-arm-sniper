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
    dotClass: 'bg-slate-400 dark:bg-slate-400',
    badgeClass:
      'border-slate-300/70 bg-slate-500/10 text-slate-600 dark:border-white/15 dark:bg-white/[0.07] dark:text-slate-300',
    pulse: false,
  },
  running: {
    label: '正在抢机',
    dotClass: 'bg-indigo-500 dark:bg-indigo-400',
    badgeClass:
      'border-indigo-500/25 bg-indigo-500/[0.12] text-indigo-700 dark:border-indigo-400/30 dark:bg-indigo-500/15 dark:text-indigo-300',
    pulse: true,
  },
  cooling_429: {
    label: '429 限流冷却',
    dotClass: 'bg-amber-500 dark:bg-amber-400',
    badgeClass:
      'border-amber-500/25 bg-amber-500/[0.12] text-amber-700 dark:border-amber-400/30 dark:bg-amber-500/15 dark:text-amber-300',
    pulse: true,
  },
  succeeded: {
    label: '抢机成功',
    dotClass: 'bg-emerald-500 dark:bg-emerald-400',
    badgeClass:
      'border-emerald-500/25 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300',
    pulse: false,
  },
  stopped_error: {
    label: '异常止损',
    dotClass: 'bg-rose-500 dark:bg-rose-400',
    badgeClass:
      'border-rose-500/25 bg-rose-500/[0.12] text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-300',
    pulse: false,
  },
  stopped_timeout: {
    label: '超时结束',
    dotClass: 'bg-orange-500 dark:bg-orange-400',
    badgeClass:
      'border-orange-500/25 bg-orange-500/[0.12] text-orange-700 dark:border-orange-400/30 dark:bg-orange-500/15 dark:text-orange-300',
    pulse: false,
  },
};

export interface StatusBadgeProps {
  state: SniperState;
  size?: 'sm' | 'md';
}

export function StatusBadge({ state, size = 'md' }: StatusBadgeProps) {
  const meta = SNIPER_STATE_META[state] ?? SNIPER_STATE_META.idle;
  const sizeCls =
    size === 'sm'
      ? 'px-2.5 py-0.5 text-xs font-medium gap-1.5'
      : 'px-3 py-1 text-xs font-medium gap-2';

  return (
    <span
      className={`inline-flex items-center rounded-full border backdrop-blur-md transition-colors ${meta.badgeClass} ${sizeCls}`}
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
