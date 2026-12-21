import { useEffect, useMemo, useRef, useState } from 'react';
import {
  Terminal,
  Trash2,
  Download,
  ArrowDownToLine,
  Wifi,
  WifiOff,
  Search,
} from 'lucide-react';
import type { LogEntry, LogLevel } from '../types/api';
import { formatLogTime } from '../utils/format';

export type SseState = 'connected' | 'connecting' | 'disconnected';

export interface LogTerminalProps {
  logs: LogEntry[];
  sseState: SseState;
  onClear: () => Promise<void> | void;
  downloadUrl: string;
}

const LEVEL_FILTERS: Array<{ value: 'ALL' | LogLevel; label: string }> = [
  { value: 'ALL', label: '全部' },
  { value: 'INFO', label: 'INFO' },
  { value: 'WARN', label: 'WARN' },
  { value: 'ERROR', label: 'ERROR' },
  { value: 'SUCCESS', label: 'SUCCESS' },
];

const LEVEL_STYLES: Record<LogLevel, { badge: string; text: string }> = {
  INFO: {
    badge:
      'border-sky-500/25 bg-sky-500/[0.12] text-sky-700 dark:border-sky-400/30 dark:bg-sky-500/15 dark:text-sky-300',
    text: 'text-slate-700 dark:text-slate-200',
  },
  WARN: {
    badge:
      'border-amber-500/25 bg-amber-500/[0.12] text-amber-700 dark:border-amber-400/30 dark:bg-amber-500/15 dark:text-amber-300',
    text: 'text-amber-800 dark:text-amber-200/95',
  },
  ERROR: {
    badge:
      'border-rose-500/25 bg-rose-500/[0.12] text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-300',
    text: 'text-rose-700 dark:text-rose-200',
  },
  SUCCESS: {
    badge:
      'border-emerald-500/25 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300',
    text: 'font-medium text-emerald-700 dark:text-emerald-200',
  },
};

export function LogTerminal({
  logs,
  sseState,
  onClear,
  downloadUrl,
}: LogTerminalProps) {
  const [levelFilter, setLevelFilter] = useState<'ALL' | LogLevel>('ALL');
  const [keyword, setKeyword] = useState('');
  const [autoScroll, setAutoScroll] = useState(true);
  const [clearing, setClearing] = useState(false);
  const containerRef = useRef<HTMLDivElement | null>(null);

  const filteredLogs = useMemo(() => {
    const kw = keyword.trim().toLowerCase();
    return logs.filter((entry) => {
      if (levelFilter !== 'ALL' && entry.level !== levelFilter) return false;
      if (kw && !entry.message.toLowerCase().includes(kw)) return false;
      return true;
    });
  }, [logs, levelFilter, keyword]);

  useEffect(() => {
    if (!autoScroll || !containerRef.current) return;
    containerRef.current.scrollTop = containerRef.current.scrollHeight;
  }, [filteredLogs, autoScroll]);

  const handleClear = async () => {
    setClearing(true);
    try {
      await onClear();
    } finally {
      setClearing(false);
    }
  };

  return (
    <div className="glass-card flex flex-col overflow-hidden">
      {/* Header Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-200/75 bg-white/55 px-4 py-3.5 backdrop-blur-md dark:border-white/[0.08] dark:bg-white/[0.03]">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="flex items-center gap-2">
            <Terminal className="h-4 w-4 text-indigo-600 dark:text-indigo-400" />
            <h3 className="text-sm font-semibold text-slate-800 dark:text-slate-100">
              实时运行日志
            </h3>
            <span className="rounded-full bg-slate-200/75 px-2 py-0.5 font-mono text-[11px] font-medium text-slate-600 dark:bg-white/10 dark:text-slate-300">
              {filteredLogs.length} / {logs.length}
            </span>
          </div>

          {/* SSE Status Indicator */}
          <span
            className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
              sseState === 'connected'
                ? 'border-emerald-500/25 bg-emerald-500/[0.12] text-emerald-700 dark:border-emerald-400/30 dark:bg-emerald-500/15 dark:text-emerald-300'
                : sseState === 'connecting'
                  ? 'border-amber-500/25 bg-amber-500/[0.12] text-amber-700 dark:border-amber-400/30 dark:bg-amber-500/15 dark:text-amber-300'
                  : 'border-rose-500/25 bg-rose-500/[0.12] text-rose-700 dark:border-rose-400/30 dark:bg-rose-500/15 dark:text-rose-300'
            }`}
          >
            {sseState === 'connected' ? (
              <Wifi className="h-3 w-3" />
            ) : (
              <WifiOff className="h-3 w-3" />
            )}
            {sseState === 'connected'
              ? 'SSE 已连接'
              : sseState === 'connecting'
                ? 'SSE 重连中'
                : 'SSE 已断开'}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {/* Level Filters */}
          <div className="flex items-center rounded-xl border border-slate-200/80 bg-slate-100/80 p-0.5 dark:border-white/[0.09] dark:bg-slate-950/60">
            {LEVEL_FILTERS.map((item) => (
              <button
                key={item.value}
                type="button"
                onClick={() => setLevelFilter(item.value)}
                className={`rounded-lg px-2.5 py-1 text-xs font-medium transition-all ${
                  levelFilter === item.value
                    ? 'bg-white text-indigo-600 shadow-sm dark:bg-indigo-500/30 dark:text-indigo-200 dark:shadow-none'
                    : 'text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-100'
                }`}
              >
                {item.label}
              </button>
            ))}
          </div>

          {/* Search */}
          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400 dark:text-slate-500" />
            <input
              type="text"
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder="过滤关键词..."
              className="h-8 w-36 rounded-xl border border-slate-200/85 bg-white/85 pl-8 pr-2.5 text-xs text-slate-700 placeholder-slate-400 transition-all focus:border-indigo-400 focus:bg-white focus:outline-none focus:ring-2 focus:ring-indigo-500/15 sm:w-44 dark:border-white/[0.10] dark:bg-slate-950/55 dark:text-slate-200 dark:placeholder-slate-500 dark:focus:border-indigo-400/80 dark:focus:bg-slate-950/80"
            />
          </div>

          {/* Auto Scroll Toggle */}
          <button
            type="button"
            onClick={() => setAutoScroll((v) => !v)}
            className={`inline-flex h-8 items-center gap-1.5 rounded-xl border px-2.5 text-xs font-medium transition-all ${
              autoScroll
                ? 'border-indigo-500/30 bg-indigo-500/[0.12] text-indigo-700 dark:border-indigo-400/35 dark:bg-indigo-500/20 dark:text-indigo-200'
                : 'border-slate-200/85 bg-white/80 text-slate-500 hover:bg-white hover:text-slate-800 dark:border-white/[0.10] dark:bg-white/[0.06] dark:text-slate-400 dark:hover:text-slate-100'
            }`}
            title="自动滚动到底部"
          >
            <ArrowDownToLine className="h-3.5 w-3.5" />
            自动滚屏
          </button>

          {/* Download */}
          <a
            href={downloadUrl}
            download
            className="inline-flex h-8 items-center gap-1.5 rounded-xl border border-slate-200/85 bg-white/80 px-2.5 text-xs font-medium text-slate-600 transition-all hover:bg-white hover:text-slate-900 dark:border-white/[0.10] dark:bg-white/[0.06] dark:text-slate-300 dark:hover:bg-white/[0.12] dark:hover:text-white"
            title="下载完整日志文件"
          >
            <Download className="h-3.5 w-3.5" />
            下载
          </a>

          {/* Clear */}
          <button
            type="button"
            onClick={handleClear}
            disabled={clearing || logs.length === 0}
            className="inline-flex h-8 items-center gap-1.5 rounded-xl border border-slate-200/85 bg-white/80 px-2.5 text-xs font-medium text-slate-600 transition-all hover:border-rose-300 hover:bg-rose-50 hover:text-rose-600 disabled:opacity-40 dark:border-white/[0.10] dark:bg-white/[0.06] dark:text-slate-300 dark:hover:border-rose-400/35 dark:hover:bg-rose-500/15 dark:hover:text-rose-300"
            title="清空日志"
          >
            <Trash2 className="h-3.5 w-3.5" />
            清空
          </button>
        </div>
      </div>

      {/* Log Stream Body */}
      <div
        ref={containerRef}
        className="h-[380px] overflow-y-auto bg-slate-50/80 p-3 font-mono text-xs leading-relaxed sm:h-[420px] dark:bg-slate-950/75"
      >
        {filteredLogs.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 text-slate-400 dark:text-slate-500">
            <Terminal className="h-8 w-8 opacity-40" />
            <p>
              {logs.length === 0
                ? '暂无运行日志，点击「开始抢机」或「立即探测」查看实时输出'
                : '没有符合当前筛选条件的日志'}
            </p>
          </div>
        ) : (
          <div className="space-y-1">
            {filteredLogs.map((entry) => {
              const style = LEVEL_STYLES[entry.level] ?? LEVEL_STYLES.INFO;
              return (
                <div
                  key={entry.id}
                  className="group flex items-start gap-2.5 rounded-lg px-2 py-1 transition-colors hover:bg-slate-200/55 dark:hover:bg-white/[0.04]"
                >
                  <span className="shrink-0 select-none text-slate-400 dark:text-slate-500">
                    {formatLogTime(entry.timestamp)}
                  </span>
                  <span
                    className={`mt-0.5 inline-flex w-16 shrink-0 items-center justify-center rounded-md border px-1 py-0 text-[10px] font-semibold leading-4 ${style.badge}`}
                  >
                    {entry.level}
                  </span>
                  <span
                    className={`min-w-0 flex-1 whitespace-pre-wrap break-all ${style.text}`}
                  >
                    {entry.message}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
