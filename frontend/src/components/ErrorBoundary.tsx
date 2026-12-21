import { Component, type ErrorInfo, type ReactNode } from 'react';
import { AlertTriangle, RefreshCw } from 'lucide-react';

interface ErrorBoundaryProps {
  children: ReactNode;
}

interface ErrorBoundaryState {
  hasError: boolean;
  errorMessage: string;
}

export class ErrorBoundary extends Component<
  ErrorBoundaryProps,
  ErrorBoundaryState
> {
  state: ErrorBoundaryState = {
    hasError: false,
    errorMessage: '',
  };

  static getDerivedStateFromError(error: Error): ErrorBoundaryState {
    return {
      hasError: true,
      errorMessage: error?.message || String(error),
    };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('[OCI ARM Sniper UI Error]', error, info.componentStack);
  }

  render() {
    if (this.state.hasError) {
      return (
        <div className="aurora-canvas flex items-center justify-center p-6 text-slate-800 dark:text-slate-100">
          <div className="glass-card w-full max-w-lg border-rose-500/30 p-6 dark:border-rose-400/30">
            <div className="flex items-center gap-3">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-2xl bg-rose-500/[0.12] text-rose-600 dark:bg-rose-400/15 dark:text-rose-300">
                <AlertTriangle className="h-5 w-5" />
              </div>
              <div>
                <h1 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                  页面渲染出现异常
                </h1>
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  控制台前端遇到未捕获错误，请尝试刷新恢复
                </p>
              </div>
            </div>
            <p className="glass-inset mt-4 break-all p-3.5 font-mono text-xs text-rose-700 dark:text-rose-200">
              {this.state.errorMessage || '未知前端渲染错误'}
            </p>
            <div className="mt-5 flex justify-end">
              <button
                type="button"
                onClick={() => window.location.reload()}
                className="btn-primary !text-xs"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                刷新页面
              </button>
            </div>
          </div>
        </div>
      );
    }

    return this.props.children;
  }
}
