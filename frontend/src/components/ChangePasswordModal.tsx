import { useState, type FormEvent } from 'react';
import { KeyRound, X, Loader2 } from 'lucide-react';
import { api } from '../api/client';
import type { ToastKind } from './Toast';

interface ChangePasswordModalProps {
  open: boolean;
  onClose: () => void;
  onToast: (kind: ToastKind, title: string, detail?: string) => void;
}

export function ChangePasswordModal({
  open,
  onClose,
  onToast,
}: ChangePasswordModalProps) {
  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  if (!open) return null;

  const resetAndClose = () => {
    setCurrentPassword('');
    setNewPassword('');
    setConfirmPassword('');
    setError('');
    onClose();
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    if (!currentPassword) {
      setError('请输入当前密码');
      return;
    }
    if (newPassword.length < 6) {
      setError('新密码长度至少为 6 位');
      return;
    }
    if (newPassword !== confirmPassword) {
      setError('两次输入的新密码不一致');
      return;
    }

    setSubmitting(true);
    try {
      await api.changePassword(currentPassword, newPassword);
      onToast('success', '管理员密码已更新', '下次登录请使用新密码');
      resetAndClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '修改密码失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-900/35 p-4 backdrop-blur-md dark:bg-black/65">
      <div className="glass-card w-full max-w-md border-white/90 bg-white/90 p-6 shadow-dock dark:border-white/15 dark:bg-slate-900/85 dark:shadow-dock-dark">
        <div className="mb-5 flex items-center justify-between">
          <div className="flex items-center gap-3">
            <div className="flex h-10 w-10 items-center justify-center rounded-2xl bg-indigo-500/[0.12] text-indigo-600 dark:bg-indigo-400/15 dark:text-indigo-300">
              <KeyRound className="h-5 w-5" />
            </div>
            <div>
              <h3 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                修改管理员密码
              </h3>
              <p className="text-xs text-slate-500 dark:text-slate-400">
                更新控制台访问凭据（至少 6 位）
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={resetAndClose}
            className="rounded-xl p-1.5 text-slate-400 transition-colors hover:bg-slate-900/5 hover:text-slate-700 dark:text-slate-400 dark:hover:bg-white/10 dark:hover:text-slate-100"
            aria-label="关闭窗口"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label className="label-base">当前密码</label>
            <input
              type="password"
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
              className="input-base"
              placeholder="输入当前管理员密码"
              autoComplete="current-password"
            />
          </div>
          <div>
            <label className="label-base">新密码</label>
            <input
              type="password"
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              className="input-base"
              placeholder="至少 6 位字符"
              autoComplete="new-password"
            />
          </div>
          <div>
            <label className="label-base">确认新密码</label>
            <input
              type="password"
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              className="input-base"
              placeholder="再次输入新密码"
              autoComplete="new-password"
            />
          </div>

          {error && (
            <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-700 dark:border-rose-400/35 dark:bg-rose-500/15 dark:text-rose-200">
              {error}
            </div>
          )}

          <div className="flex justify-end gap-2.5 pt-2">
            <button
              type="button"
              onClick={resetAndClose}
              className="btn-secondary"
              disabled={submitting}
            >
              取消
            </button>
            <button
              type="submit"
              className="btn-primary"
              disabled={submitting}
            >
              {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
              确认修改
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
