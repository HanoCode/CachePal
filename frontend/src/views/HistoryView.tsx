import { useEffect, useState } from "react";
import { useScrollFade } from "@/lib/useScrollFade";
import {
  History as HistoryIcon,
  Search,
  Trash2,
  Check,
  SkipForward,
  XCircle,
  ChevronDown,
  ChevronRight,
  HardDriveDownload,
  Package,
  Timer,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { CleanRecord, ScanRecord } from "@/services/types";
import { useScanStore } from "@/stores/scanStore";
import { useSettingsStore } from "@/stores/settingsStore";
import { fetchScanHistory } from "@/services/api";
import { SizeText } from "@/components/SizeText";
import { formatBytes, formatCount, formatScanTime } from "@/lib/format";
import { t } from "@/lib/i18n";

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
          <span title={t("已删除")}><Check size={12} className="inline text-regenerable" /> {formatCount(record.deletedCount)}</span>
          <span title={t("跳过")}><SkipForward size={12} className="inline" /> {formatCount(record.skippedCount)}</span>
          {record.failedCount > 0 && (
            <span title={t("失败")}><XCircle size={12} className="inline text-destructive" /> {formatCount(record.failedCount)}</span>
          )}
        </div>
        <span className="inline-flex h-[var(--control-h-sm)] items-center gap-1 rounded-sm bg-surface-2 px-1.5 text-2xs text-text-secondary">
          <method.icon size={10} /> {t(method.label)}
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
                  <span className={`w-14 ${meta.cls}`}>{t(meta.label)}</span>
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

/** 把毫秒耗时格式化为简短时长，如「2.3 秒」「1 分 05 秒」。 */
function formatDuration(ms: number): string {
  if (ms < 60_000) return t("{n} 秒", { n: Math.max(0.1, ms / 1000).toFixed(1) });
  const s = Math.round(ms / 1000);
  return t("{m} 分 {s} 秒", { m: Math.floor(s / 60), s: String(s % 60).padStart(2, "0") });
}

/** 扫描历史的一行：时间、来源数、项数、可回收空间与耗时。 */
function ScanRow({ record, latest }: { record: ScanRecord; latest: boolean }) {
  return (
    <div className="flex items-center gap-3 border-b border-border px-4 py-3 last:border-b-0">
      <div className="w-40 shrink-0">
        <div className="flex items-center gap-1.5 text-sm">
          {formatScanTime(record.startedAt)}
          {latest && (
            <span className="rounded-sm bg-accent-soft px-1 text-2xs text-accent">{t("最近")}</span>
          )}
        </div>
        <div className="text-2xs text-text-muted">
          {new Date(record.startedAt).toLocaleDateString("zh-CN")}
        </div>
      </div>
      <div className="flex w-28 items-center gap-1.5 text-sm text-text-secondary">
        <Package size={12} className="text-text-muted" /> {formatCount(record.sourceCount)} {t("个来源")}
      </div>
      <div className="flex w-24 items-center gap-1.5 text-sm text-text-secondary">
        <Search size={12} className="text-text-muted" /> {formatCount(record.itemCount)} {t("项")}
      </div>
      <SizeText bytes={record.reclaimableBytes} className="w-28 text-right font-medium" />
      <div className="flex flex-1 items-center justify-end gap-1.5 text-2xs text-text-muted">
        <Timer size={12} /> {formatDuration(record.durationMs)}
      </div>
    </div>
  );
}

export function HistoryView() {
  const scrollRef = useScrollFade<HTMLDivElement>();
  const { summary } = useScanStore();
  const settings = useSettingsStore((s) => s.settings);
  const history: CleanRecord[] = summary ? summary.history ?? [] : [];
  const [scanHistory, setScanHistory] = useState<ScanRecord[]>([]);

  // 扫描历史由后端持久化，进入页面时拉取一次；扫描完成后刷新。
  useEffect(() => {
    let alive = true;
    fetchScanHistory().then((list) => {
      if (alive) setScanHistory(list);
    });
    return () => {
      alive = false;
    };
  }, [summary?.scannedAt]);

  const totalReclaimed = history.reduce((a, r) => a + r.reclaimedBytes, 0);
  const totalCount = history.reduce((a, r) => a + r.deletedCount, 0);

  return (
    <div ref={scrollRef} className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-semibold">{t("清理历史")}</h1>
      </div>

      {/* Summary cards */}
      <div className="mb-5 grid grid-cols-3 gap-3">
        <div className="card p-4">
          <div className="mb-1 flex items-center gap-1.5 text-xs text-text-muted">
            <HardDriveDownload size={12} /> {t("累计释放")}
          </div>
          <div className="stat-number tabular text-2xl tabular-nums">{formatBytes(totalReclaimed)}</div>
        </div>
        <div className="card p-4">
          <div className="mb-1 flex items-center gap-1.5 text-xs text-text-muted">
            <Check size={12} /> {t("累计清理项")}
          </div>
          <div className="stat-number tabular text-2xl tabular-nums">{formatCount(totalCount)}</div>
        </div>
        <div className="card p-4">
          <div className="mb-1 flex items-center gap-1.5 text-xs text-text-muted">
            <HistoryIcon size={12} /> {t("清理次数")}
          </div>
          <div className="stat-number tabular text-2xl tabular-nums">{formatCount(history.length)}</div>
        </div>
      </div>

      {/* Records */}
      {history.length > 0 ? (
        <div className="card overflow-hidden">
          {history.map((r) => (
            <HistoryRow key={r.id} record={r} />
          ))}
        </div>
      ) : (
        <div className="card flex h-40 items-center justify-center text-text-muted">
          {t("还没有清理记录")}
        </div>
      )}
      <p className="mt-3 text-xs text-text-muted">
        {t("点击记录展开逐项结果和失败原因。这是你第二次信任 CachePal 的依据。")}
      </p>

      {/* 扫描历史：每次成功扫描的记录，条数由设置控制 */}
      <div className="mb-3 mt-8 flex items-center justify-between">
        <h2 className="text-base font-semibold">{t("扫描历史")}</h2>
        <span className="text-2xs text-text-muted">{t("保留最近 {n} 条", { n: settings.scanHistoryCount })}</span>
      </div>
      {scanHistory.length > 0 ? (
        <div className="card overflow-hidden">
          {scanHistory.map((s, i) => (
            <ScanRow key={s.startedAt} record={s} latest={i === 0} />
          ))}
        </div>
      ) : (
        <div className="card flex h-28 items-center justify-center text-text-muted">
          {t("还没有扫描记录")}
        </div>
      )}
      <p className="mt-3 text-xs text-text-muted">
        {t("每次扫描都会记录耗时与发现，条数可在设置的「清理」中调整。")}
      </p>
    </div>
  );
}
