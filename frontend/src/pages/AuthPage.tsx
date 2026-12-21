import { useState, type FormEvent } from 'react';
import {
  ShieldCheck,
  Lock,
  Loader2,
  ArrowRight,
  Eye,
  EyeOff,
  AlertCircle,
} from 'lucide-react';
import { api } from '../api/client';
import { ThemeToggle } from '../components/ThemeToggle';
import type { ThemeMode } from '../hooks/useTheme';

export interface AuthPageProps {
  initialized: boolean;
  onAuthenticated: () => void;
  themeMode: ThemeMode;
  onThemeChange: (mode: ThemeMode) => void;
}

export function AuthPage({
  initialized,
  onAuthenticated,
  themeMode,
  onThemeChange,
}: AuthPageProps) {
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');

    if (!initialized) {
      if (password.length < 6) {
        setError('管理员密码长度至少为 6 位');
        return;
      }
      if (password !== confirmPassword) {
        setError('两次输入的密码不一致');
        return;
      }
    } else if (!password) {
      setError('请输入管理员密码');
      return;
    }

    setSubmitting(true);
    try {
      if (!initialized) {
        await api.setupPassword(password);
      } else {
        await api.login(password);
      }
      onAuthenticated();
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : initialized
            ? '登录失败，请检查密码'
            : '初始化密码失败'
      );
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="aurora-canvas relative flex min-h-screen flex-col items-center justify-center px-4 py-12">
      {/* Top-Right Theme Switcher */}
      <div className="fixed right-5 top-5 z-20 sm:right-7 sm:top-6">
        <ThemeToggle mode={themeMode} onChange={onThemeChange} />
      </div>

      <div className="relative z-10 w-full max-w-md">
        {/* Main Liquid Glass Card */}
        <div className="glass-card p-8">
          {/* Brand Header */}
          <div className="mb-7 flex flex-col items-center text-center">
            <div className="relative mb-4 flex h-16 w-16 items-center justify-center rounded-[20px] border border-white/85 bg-white/75 shadow-glass backdrop-blur-xl dark:border-white/[0.12] dark:bg-white/[0.06] dark:shadow-glass-dark">
              <img
                src="/favicon.svg"
                alt="OCI ARM Sniper"
                className="h-11 w-11 drop-shadow-[0_4px_10px_rgba(79,70,229,0.26)]"
              />
              <span
                className={`absolute -bottom-1 -right-1 flex h-6 w-6 items-center justify-center rounded-full border-2 border-white shadow-sm dark:border-slate-900 ${
                  initialized
                    ? 'bg-indigo-600 text-white'
                    : 'bg-emerald-500 text-white'
                }`}
              >
                {initialized ? (
                  <Lock className="h-3 w-3" />
                ) : (
                  <ShieldCheck className="h-3.5 w-3.5" />
                )}
              </span>
            </div>

            <div className="glass-pill mb-3 gap-1.5 px-3 py-1 text-[11px] font-medium text-slate-600 dark:text-slate-300">
              <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
              OCI ARM Sniper · 控制台
            </div>

            <h1 className="text-xl font-bold tracking-tight text-slate-900 dark:text-white">
              {initialized ? '登录 OCI Sniper' : '初始化管理员密码'}
            </h1>
            <p className="mt-1.5 text-xs leading-relaxed text-slate-500 dark:text-slate-400">
              {initialized
                ? '请输入控制台管理员密码以管理抢机任务与云端配置'
                : '首次启动请设置管理员访问密码（至少 6 位字符）'}
            </p>
          </div>

          {/* Auth Form */}
          <form onSubmit={handleSubmit} className="space-y-4">
            <div>
              <label htmlFor="auth-password" className="label-base">
                {initialized ? '管理员密码' : '设置管理员密码'}
              </label>
              <div className="relative">
                <input
                  id="auth-password"
                  type={showPassword ? 'text' : 'password'}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  className="input-base py-2.5 pr-10"
                  placeholder={initialized ? '请输入管理员密码' : '至少 6 位字符'}
                  autoFocus
                  autoComplete={initialized ? 'current-password' : 'new-password'}
                />
                <button
                  type="button"
                  onClick={() => setShowPassword((prev) => !prev)}
                  className="absolute right-2.5 top-1/2 -translate-y-1/2 rounded-lg p-1 text-slate-400 transition-colors hover:bg-slate-200/60 hover:text-slate-700 dark:text-slate-500 dark:hover:bg-white/10 dark:hover:text-slate-200"
                  aria-label={showPassword ? '隐藏密码' : '显示密码'}
                >
                  {showPassword ? (
                    <EyeOff className="h-4 w-4" />
                  ) : (
                    <Eye className="h-4 w-4" />
                  )}
                </button>
              </div>
            </div>

            {!initialized && (
              <div>
                <label htmlFor="auth-confirm-password" className="label-base">
                  确认管理员密码
                </label>
                <input
                  id="auth-confirm-password"
                  type={showPassword ? 'text' : 'password'}
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  className="input-base py-2.5"
                  placeholder="再次输入管理员密码"
                  autoComplete="new-password"
                />
              </div>
            )}

            {error && (
              <div
                role="alert"
                className="flex items-start gap-2 rounded-2xl border border-rose-300/80 bg-rose-50/90 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-200"
              >
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-rose-500 dark:text-rose-300" />
                <span className="leading-relaxed">{error}</span>
              </div>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="btn-primary mt-2 w-full py-2.5 text-sm font-semibold"
            >
              {submitting ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <ArrowRight className="h-4 w-4" />
              )}
              {initialized ? '登录控制台' : '完成初始化并进入'}
            </button>
          </form>

          {/* Security Footer Note */}
          <div className="mt-6 flex items-center justify-center gap-1.5 border-t border-slate-200/75 pt-4 text-center text-[11px] text-slate-500 dark:border-white/[0.08] dark:text-slate-400">
            <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-indigo-500 dark:text-indigo-400" />
            <span>凭据与私钥均本地加密保存，请求经由会话 Cookie 鉴权</span>
          </div>
        </div>
      </div>
    </div>
  );
}
