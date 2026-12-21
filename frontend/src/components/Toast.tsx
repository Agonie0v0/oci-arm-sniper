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
  { border: string; iconBg: string; icon: typeof CheckCircle2 }
> = {
  success: {
    border: 'border-emerald-500/40 bg-slate-900/95',
    iconBg: 'text-emerald-400',
    icon: CheckCircle2,
  },
  error: {
    border: 'border-rose-500/40 bg-slate-900/95',
    iconBg: 'text-rose-400',
    icon: XCircle,
  },
  warning: {
    border: 'border-amber-500/40 bg-slate-900/95',
    iconBg: 'text-amber-400',
    icon: AlertTriangle,
  },
  info: {
    border: 'border-indigo-500/40 bg-slate-900/95',
    iconBg: 'text-indigo-400',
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
            className={`pointer-events-auto flex items-start gap-3 rounded-xl border px-4 py-3 shadow-2xl shadow-black/50 backdrop-blur-md transition-all ${cfg.border}`}
          >
            <Icon className={`mt-0.5 h-5 w-5 shrink-0 ${cfg.iconBg}`} />
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium text-slate-100">{toast.title}</p>
              {toast.detail && (
                <p className="mt-0.5 break-words text-xs text-slate-400">
                  {toast.detail}
                </p>
              )}
            </div>
            <button
              type="button"
              onClick={() => onDismiss(toast.id)}
              className="rounded-md p-1 text-slate-500 transition-colors hover:bg-slate-800 hover:text-slate-200"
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
