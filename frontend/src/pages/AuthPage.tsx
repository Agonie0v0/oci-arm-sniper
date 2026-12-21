import { useState, type FormEvent } from 'react';
import { ShieldCheck, Lock, Loader2, Cpu, ArrowRight } from 'lucide-react';
import { api } from '../api/client';

interface AuthPageProps {
  initialized: boolean;
  onAuthenticated: () => void;
}

export function AuthPage({ initialized, onAuthenticated }: AuthPageProps) {
  const [password, setPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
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
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden bg-slate-950 px-4 py-12">
      {/* Subtle Background Glow */}
      <div className="pointer-events-none absolute -top-40 left-1/2 h-[420px] w-[620px] -translate-x-1/2 rounded-full bg-indigo-600/15 blur-3xl" />
      <div className="pointer-events-none absolute bottom-0 right-0 h-[320px] w-[320px] rounded-full bg-sky-500/10 blur-3xl" />

      <div className="relative w-full max-w-md">
        <div className="mb-8 text-center">
          <div className="mx-auto mb-4 flex h-14 w-14 items-center justify-center rounded-2xl border border-indigo-500/30 bg-indigo-500/15 text-indigo-400 shadow-lg shadow-indigo-950/50">
            <Cpu className="h-7 w-7" />
          </div>
          <h1 className="text-2xl font-bold tracking-tight text-slate-100">
            OCI ARM Sniper
          </h1>
          <p className="mt-1.5 text-sm text-slate-400">
            Oracle Cloud ARM 实例自动化抢机控制台
          </p>
        </div>

        <div className="card border-slate-800/90 p-7 shadow-2xl">
          <div className="mb-6 flex items-center gap-3">
            <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-slate-800/90 text-indigo-400">
              {initialized ? (
                <Lock className="h-5 w-5" />
              ) : (
                <ShieldCheck className="h-5 w-5 text-emerald-400" />
              )}
            </div>
            <div>
              <h2 className="text-base font-semibold text-slate-100">
                {initialized ? '管理员登录' : '首次启动初始化'}
              </h2>
              <p className="text-xs text-slate-400">
                {initialized
                  ? '请输入控制台管理员密码以继续操作'
                  : '请为当前控制台设置管理员访问密码（至少 6 位）'}
              </p>
            </div>
          </div>

          <form onSubmit={handleSubmit} className="space-y-4">
            <div>
              <label className="label-base">
                {initialized ? '管理员密码' : '设置管理员密码'}
              </label>
              <input
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                className="input-base py-2.5"
                placeholder={initialized ? '输入管理员密码' : '至少 6 位字符'}
                autoFocus
                autoComplete={initialized ? 'current-password' : 'new-password'}
              />
            </div>

            {!initialized && (
              <div>
                <label className="label-base">确认密码</label>
                <input
                  type="password"
                  value={confirmPassword}
                  onChange={(e) => setConfirmPassword(e.target.value)}
                  className="input-base py-2.5"
                  placeholder="再次输入管理员密码"
                  autoComplete="new-password"
                />
              </div>
            )}

            {error && (
              <div className="rounded-lg border border-rose-500/40 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-300">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={submitting}
              className="btn-primary mt-2 w-full py-2.5"
            >
              {submitting ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <ArrowRight className="h-4 w-4" />
              )}
              {initialized ? '登录控制台' : '完成初始化并进入'}
            </button>
          </form>
        </div>

        <p className="mt-6 text-center text-xs text-slate-500">
          凭据与私钥均保存在本地服务端，所有请求通过会话 Cookie 鉴权
        </p>
      </div>
    </div>
  );
}
