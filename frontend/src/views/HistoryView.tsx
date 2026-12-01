import { useEffect, useState } from "react";
import { useScrollFade } from "@/lib/useScrollFade";
import {
  History as HistoryIcon,
  LayoutDashboard,
  PackageOpen,
  FileSearch,
  Copy,
  PieChart,
  Search,
  Trash2,
  SkipForward,
  XCircle,
  ChevronDown,
  ChevronRight,
  HardDriveDownload,
  Package,
  Timer,
  Check,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { CleanRecord, ScanRecord } from "@/services/types";
import { useScanStore } from "@/stores/scanStore";
import { useTaskStore } from "@/stores/taskStore";
import { useSettingsStore } from "@/stores/settingsStore";
import { fetchScanHistory, fetchHistory, clearSpaceHistory } from "@/services/api";
import { showToast } from "@/stores/toastStore";
import { SizeText } from "@/components/SizeText";
import { formatBytes, formatCount, formatScanTime } from "@/lib/format";
import { t } from "@/lib/i18n";
import { OperationResultDetails } from "@/components/OperationResultDetails";
import { ToolPageShell } from "@/components/ToolPageShell";
import { Button } from "@/components/Button";
import { Modal } from "@/components/Modal";

/** 记录来源模块的图标与名称，对应后端 HistoryDTO.Source。 */
const SOURCE_META: Record<NonNullable<CleanRecord["source"]>, { icon: LucideIcon; label: string }> = {
  clean: { icon: LayoutDashboard, label: "深度清理" },
  uninstall: { icon: PackageOpen, label: "应用卸载" },
  largefiles: { icon: FileSearch, label: "大文件清理" },
  duplicates: { icon: Copy, label: "重复文件清理" },
  diskanalysis: { icon: PieChart, label: "磁盘空间分析" },
};

const METHOD_META: Record<CleanRecord["method"], { icon: LucideIcon; label: string }> = {
  trash: { icon: Trash2, label: "移到废纸篓" },
  permanent: { icon: HardDriveDownload, label: "永久删除" },
};

/** Expandable history row. */
function HistoryRow({ record }: { record: CleanRecord }) {
  const [open, setOpen] = useState(false);
  const method = METHOD_META[record.method];
  const source = SOURCE_META[record.source ?? "clean"];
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
          <span className="mr-2 inline-flex translate-y-px items-center gap-1 rounded-sm bg-surface-2 px-1.5 py-0.5 text-2xs text-text-secondary">
            <source.icon size={10} /> {t(source.label)}
          </span>
          {record.sources.length > 0 ? record.sources.join(" · ") : t(source.label)}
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
          <div className="ml-6">
            <OperationResultDetails entries={record.results} />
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
  const task = useTaskStore();
  // 统一「空间变化历史」：深度清理 + 应用卸载 + 大文件/重复文件/磁盘分析（后端聚合，最新在前）。
  const [history, setHistory] = useState<CleanRecord[]>([]);
  const [scanHistory, setScanHistory] = useState<ScanRecord[]>([]);
  const [clearOpen, setClearOpen] = useState(false);
  const [clearing, setClearing] = useState(false);

  const reload = () => {
    void fetchHistory().then(setHistory);
    void fetchScanHistory().then(setScanHistory);
  };

  // 历史由后端持久化：进入页面拉取一次；清理完成（lastResult 变化）或扫描完成后刷新。
  useEffect(reload, [task.lastResult?.taskId, summary?.scannedAt]);

  const totalReclaimed = history.reduce((a, r) => a + r.reclaimedBytes, 0);
  const totalCount = history.reduce((a, r) => a + r.deletedCount, 0);

  const confirmClear = async () => {
    setClearing(true);
    try {
      await clearSpaceHistory();
      setHistory([]);
      setClearOpen(false);
      showToast(t("已清空空间变化历史"), "success");
    } finally {
      setClearing(false);
    }
  };

  return (
    <>
      <ToolPageShell
        title={t("空间变化历史")}
        subtitle={t("累计 {n} 次清理 · 可展开查看逐项结果", { n: history.length })}
        divided={false}
        bodyRef={scrollRef}
        actions={
          history.length > 0 && (
            <Button variant="ghost" size="sm" icon={Trash2} disabled={clearing} onClick={() => setClearOpen(true)}>
              {t("清空历史")}
            </Button>
          )
        }
        footer={<>
          <span className="text-xs text-text-muted">{t("累计释放")} {formatBytes(totalReclaimed)} · {t("累计清理")} {formatCount(totalCount)} {t("项")}</span>
          <span className="hidden text-xs text-text-muted sm:inline">{t("点击记录展开逐项结果和失败原因")}</span>
        </>}
      >
        <div className="p-5">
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

        {/* Records：深度清理 / 应用卸载 / 大文件 / 重复文件 / 磁盘分析 */}
        {history.length > 0 ? (
          <div className="card overflow-hidden">
            {history.map((r) => (
              <HistoryRow key={`${r.id}-${r.startedAt}`} record={r} />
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
          <h2 className="text-md font-semibold">{t("扫描历史")}</h2>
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
      </ToolPageShell>

      {/* 清空确认：只删记录，不动文件。 */}
      <Modal open={clearOpen} onClose={() => setClearOpen(false)} label={t("确认清空全部空间变化历史？")} width={440}>
        <h2 className="text-lg font-semibold">{t("确认清空全部空间变化历史？")}</h2>
        <p className="mt-3 text-sm text-text-secondary">{t("此操作只删除历史记录，不影响已清理的文件，且不可恢复。")}</p>
        <p className="mt-1 text-sm text-text-muted">{t("共 {n} 条记录", { n: history.length })}</p>
        <div className="mt-5 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setClearOpen(false)}>{t("取消")}</Button>
          <Button variant="danger" disabled={clearing} onClick={() => void confirmClear()}>{t("清空历史")}</Button>
        </div>
      </Modal>
    </>
  );
}
