import { Monitor, Moon, Sun } from 'lucide-react';
import type { ThemeMode } from '../hooks/useTheme';

export interface ThemeToggleProps {
  mode: ThemeMode;
  onChange: (mode: ThemeMode) => void;
}

const ITEMS: Array<{ value: ThemeMode; label: string; icon: typeof Sun }> = [
  { value: 'system', label: '跟随系统', icon: Monitor },
  { value: 'light', label: '浅色模式', icon: Sun },
  { value: 'dark', label: '暗色模式', icon: Moon },
];

export function ThemeToggle({ mode, onChange }: ThemeToggleProps) {
  return (
    <div
      role="radiogroup"
      aria-label="切换主题模式"
      className="glass-pill gap-0.5 p-1"
    >
      {ITEMS.map((item) => {
        const Icon = item.icon;
        const active = mode === item.value;
        return (
          <button
            key={item.value}
            type="button"
            role="radio"
            aria-checked={active}
            title={item.label}
            onClick={() => onChange(item.value)}
            className={`flex h-7 w-7 items-center justify-center rounded-full transition-all duration-200 ${
              active
                ? 'bg-white text-indigo-600 shadow-[0_2px_8px_rgba(30,41,82,0.14)] dark:bg-white/20 dark:text-white dark:shadow-none'
                : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-100'
            }`}
          >
            <Icon className="h-3.5 w-3.5" />
          </button>
        );
      })}
    </div>
  );
}
