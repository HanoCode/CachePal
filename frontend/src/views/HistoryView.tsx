import { useState } from "react";
import {
  History as HistoryIcon,
  Trash2,
  Check,
  SkipForward,
  XCircle,
  ChevronDown,
  ChevronRight,
  HardDriveDownload,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { CleanRecord } from "@/services/types";
import { useScanStore } from "@/stores/scanStore";
import { SizeText } from "@/components/SizeText";
import { formatBytes, formatCount, formatScanTime } from "@/lib/format";

const STATUS_META: Record<CleanRecord["results"][number]["status"], { icon: LucideIcon; cls: string; label: string }> = {
  deleted: { icon: Check, cls: "text-regenerable", label: "已删除" },
  skipped: { icon: SkipForward, cls: "text-text-muted", label: "跳过" },
  failed: { icon: XCircle, cls: "text-destructive", label: "失败" },
};

const METHOD_META: Record<CleanRecord["method"], { icon: LucideIcon; label: string }> = {
  trash: { icon: Trash2, label: "移到废纸篓" },
  permanent: { icon: HardDriveDownload, label: "永久删除" },
};

/** Expandable history row. */
function HistoryRow({ record }: { record: CleanRecord }) {
  const [open, setOpen] = useState(false);
  const method = METHOD_META[record.method];
  return (
    <div className="border-b border-border last:border-b-0">
      <button
        type="button"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        className="focus-ring flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-2"
      >
        {open ? <ChevronDown size={14} className="text-text-muted" /> : <ChevronRight size={14} className="text-text-muted" />}
        <div className="w-40 shrink-0">
          <div className="text-sm">{formatScanTime(record.startedAt)}</div>
          <div className="text-2xs text-text-muted">
            {new Date(record.startedAt).toLocaleDateString("zh-CN")}
          </div>
        </div>
        <div className="min-w-0 flex-1 truncate text-sm text-text-secondary">
          {record.sources.join(" · ")}
        </div>
        <SizeText bytes={record.reclaimedBytes} className="w-28 text-right font-medium" />
        <div className="flex w-40 items-center justify-end gap-3 text-2xs text-text-muted">
          <span title="已删除"><Check size={12} className="inline text-regenerable" /> {formatCount(record.deletedCount)}</span>
          <span title="跳过"><SkipForward size={12} className="inline" /> {formatCount(record.skippedCount)}</span>
          {record.failedCount > 0 && (
            <span title="失败"><XCircle size={12} className="inline text-destructive" /> {formatCount(record.failedCount)}</span>
          )}
        </div>
        <span className="inline-flex h-[var(--control-h-sm)] items-center gap-1 rounded-sm bg-surface-2 px-1.5 text-2xs text-text-secondary">
          <method.icon size={10} /> {method.label}
        </span>
      </button>

      {open && (
        <div className="bg-surface-2/50 px-4 pb-4 pt-2">
          <div className="ml-6 space-y-1.5">
            {record.results.map((r, i) => {
              const meta = STATUS_META[r.status];
              return (
                <div key={i} className="flex items-center gap-2 text-xs">
                  <meta.icon size={12} className={meta.cls} />
                  <span className="w-48 text-text">{r.label}</span>
                  <span className={`w-14 ${meta.cls}`}>{meta.label}</span>
                  {r.note && <span className="flex-1 text-text-muted">{r.note}</span>}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

export function HistoryView() {
  const { summary } = useScanStore();
  const history: CleanRecord[] = summary ? summary.history ?? [] : [];

  const totalReclaimed = history.reduce((a, r) => a + r.reclaimedBytes, 0);
  const totalCount = history.reduce((a, r) => a + r.deletedCount, 0);

  return (
    <div className="flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-semibold">清理历史</h1>
      </div>

      {/* Summary cards */}
      <div className="mb-5 grid grid-cols-3 gap-3">
        <div className="rounded-lg border border-border bg-surface p-4">
          <div className="mb-1 flex items-center gap-1.5 text-xs text-text-muted">
            <HardDriveDownload size={12} /> 累计释放
          </div>
          <div className="tabular text-2xl font-semibold tabular-nums">{formatBytes(totalReclaimed)}</div>
        </div>
        <div className="rounded-lg border border-border bg-surface p-4">
          <div className="mb-1 flex items-center gap-1.5 text-xs text-text-muted">
            <Check size={12} /> 累计清理项
          </div>
          <div className="tabular text-2xl font-semibold tabular-nums">{formatCount(totalCount)}</div>
        </div>
        <div className="rounded-lg border border-border bg-surface p-4">
          <div className="mb-1 flex items-center gap-1.5 text-xs text-text-muted">
            <HistoryIcon size={12} /> 清理次数
          </div>
          <div className="tabular text-2xl font-semibold tabular-nums">{formatCount(history.length)}</div>
        </div>
      </div>

      {/* Records */}
      {history.length > 0 ? (
        <div className="overflow-hidden rounded-lg border border-border">
          {history.map((r) => (
            <HistoryRow key={r.id} record={r} />
          ))}
        </div>
      ) : (
        <div className="flex h-40 items-center justify-center rounded-lg border border-border text-text-muted">
          还没有清理记录
        </div>
      )}
      <p className="mt-3 text-xs text-text-muted">
        点击记录展开逐项结果和失败原因。这是你第二次信任 CachePal 的依据。
      </p>
    </div>
  );
}
