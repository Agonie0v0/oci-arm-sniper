import { CheckCircle2, AlertTriangle, XCircle, Info, X } from 'lucide-react';

export type ToastKind = 'success' | 'error' | 'warning' | 'info';

export interface ToastItem {
  id: string;
  kind: ToastKind;
  title: string;
  detail?: string;
}

interface ToastContainerProps {
  toasts: ToastItem[];
  onDismiss: (id: string) => void;
}

const KIND_STYLES: Record<
  ToastKind,
  { border: string; iconWrap: string; icon: typeof CheckCircle2 }
> = {
  success: {
    border:
      'border-emerald-500/30 bg-white/[0.88] dark:border-emerald-400/30 dark:bg-slate-900/[0.84]',
    iconWrap:
      'bg-emerald-500/[0.12] text-emerald-600 dark:bg-emerald-400/15 dark:text-emerald-300',
    icon: CheckCircle2,
  },
  error: {
    border:
      'border-rose-500/30 bg-white/[0.88] dark:border-rose-400/30 dark:bg-slate-900/[0.84]',
    iconWrap:
      'bg-rose-500/[0.12] text-rose-600 dark:bg-rose-400/15 dark:text-rose-300',
    icon: XCircle,
  },
  warning: {
    border:
      'border-amber-500/30 bg-white/[0.88] dark:border-amber-400/30 dark:bg-slate-900/[0.84]',
    iconWrap:
      'bg-amber-500/[0.12] text-amber-600 dark:bg-amber-400/15 dark:text-amber-300',
    icon: AlertTriangle,
  },
  info: {
    border:
      'border-indigo-500/30 bg-white/[0.88] dark:border-indigo-400/30 dark:bg-slate-900/[0.84]',
    iconWrap:
      'bg-indigo-500/[0.12] text-indigo-600 dark:bg-indigo-400/15 dark:text-indigo-300',
    icon: Info,
  },
};

export function ToastContainer({ toasts, onDismiss }: ToastContainerProps) {
  if (toasts.length === 0) return null;

  return (
    <div className="pointer-events-none fixed right-4 top-4 z-50 flex w-full max-w-sm flex-col gap-2.5">
      {toasts.map((toast) => {
        const cfg = KIND_STYLES[toast.kind];
        const Icon = cfg.icon;
        return (
          <div
            key={toast.id}
            className={`pointer-events-auto flex items-start gap-3 rounded-2xl border px-4 py-3 shadow-glass backdrop-blur-2xl transition-all dark:shadow-glass-dark ${cfg.border}`}
          >
            <span
              className={`mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-xl ${cfg.iconWrap}`}
            >
              <Icon className="h-4 w-4" />
            </span>
            <div className="min-w-0 flex-1">
              <p className="text-sm font-semibold text-slate-800 dark:text-slate-100">
                {toast.title}
              </p>
              {toast.detail && (
                <p className="mt-0.5 break-words text-xs text-slate-500 dark:text-slate-400">
                  {toast.detail}
                </p>
              )}
            </div>
            <button
              type="button"
              onClick={() => onDismiss(toast.id)}
              className="rounded-lg p-1 text-slate-400 transition-colors hover:bg-slate-900/5 hover:text-slate-700 dark:text-slate-500 dark:hover:bg-white/10 dark:hover:text-slate-200"
              aria-label="关闭提示"
            >
              <X className="h-4 w-4" />
            </button>
          </div>
        );
      })}
    </div>
  );
}
