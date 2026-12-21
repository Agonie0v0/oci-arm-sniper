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

interface LogTerminalProps {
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
    badge: 'bg-sky-500/15 text-sky-300 border-sky-500/30',
    text: 'text-slate-200',
  },
  WARN: {
    badge: 'bg-amber-500/15 text-amber-300 border-amber-500/30',
    text: 'text-amber-200/95',
  },
  ERROR: {
    badge: 'bg-rose-500/15 text-rose-300 border-rose-500/30',
    text: 'text-rose-200',
  },
  SUCCESS: {
    badge: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30',
    text: 'text-emerald-200 font-medium',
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
    <div className="card flex flex-col overflow-hidden">
      {/* Header Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-800 bg-slate-900/90 px-4 py-3">
        <div className="flex items-center gap-3">
          <div className="flex items-center gap-2">
            <Terminal className="h-4 w-4 text-indigo-400" />
            <h3 className="text-sm font-semibold text-slate-100">
              实时运行日志
            </h3>
            <span className="rounded-md bg-slate-800 px-2 py-0.5 font-mono text-xs text-slate-400">
              {filteredLogs.length} / {logs.length}
            </span>
          </div>

          {/* SSE Status Indicator */}
          <span
            className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs ${
              sseState === 'connected'
                ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
                : sseState === 'connecting'
                  ? 'border-amber-500/30 bg-amber-500/10 text-amber-300'
                  : 'border-rose-500/30 bg-rose-500/10 text-rose-300'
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
          <div className="flex items-center rounded-lg border border-slate-800 bg-slate-950/80 p-0.5">
            {LEVEL_FILTERS.map((item) => (
              <button
                key={item.value}
                type="button"
                onClick={() => setLevelFilter(item.value)}
                className={`rounded-md px-2.5 py-1 text-xs font-medium transition-colors ${
                  levelFilter === item.value
                    ? 'bg-indigo-600 text-white'
                    : 'text-slate-400 hover:text-slate-200'
                }`}
              >
                {item.label}
              </button>
            ))}
          </div>

          {/* Search */}
          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-500" />
            <input
              type="text"
              value={keyword}
              onChange={(e) => setKeyword(e.target.value)}
              placeholder="过滤关键词..."
              className="h-8 w-36 rounded-lg border border-slate-700/80 bg-slate-950/80 pl-8 pr-2.5 text-xs text-slate-200 placeholder-slate-500 focus:border-indigo-500 focus:outline-none sm:w-44"
            />
          </div>

          {/* Auto Scroll Toggle */}
          <button
            type="button"
            onClick={() => setAutoScroll((v) => !v)}
            className={`inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-xs font-medium transition-colors ${
              autoScroll
                ? 'border-indigo-500/40 bg-indigo-500/15 text-indigo-300'
                : 'border-slate-700 bg-slate-800/80 text-slate-400 hover:text-slate-200'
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
            className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800/80 px-2.5 text-xs font-medium text-slate-300 transition-colors hover:bg-slate-700 hover:text-white"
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
            className="inline-flex h-8 items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800/80 px-2.5 text-xs font-medium text-slate-300 transition-colors hover:border-rose-500/40 hover:bg-rose-500/15 hover:text-rose-300 disabled:opacity-40"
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
        className="h-[380px] overflow-y-auto bg-[#060a14] p-3 font-mono text-xs leading-relaxed sm:h-[420px]"
      >
        {filteredLogs.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 text-slate-500">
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
                  className="group flex items-start gap-2.5 rounded px-2 py-0.5 transition-colors hover:bg-slate-900/70"
                >
                  <span className="shrink-0 select-none text-slate-500">
                    {formatLogTime(entry.timestamp)}
                  </span>
                  <span
                    className={`mt-0.5 inline-flex w-16 shrink-0 items-center justify-center rounded border px-1 py-0 text-[10px] font-semibold leading-4 ${style.badge}`}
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
