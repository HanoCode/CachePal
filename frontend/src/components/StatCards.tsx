import { Clock, TrendingDown, Layers, FolderOpen } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { ScanSummary } from "@/services/types";
import { formatBytes, formatScanTime } from "@/lib/format";

/**
 * Purrge 式三联 KPI 卡：上次扫描 / 已帮你腾出 / 来源数。
 * 统一卡片高度与排版：小图标 + 灰标签 + 大数字（tabular）+ 副文案。
 */
export function StatCards({ summary }: { summary: ScanSummary }) {
  const totalSelected = summary.sources.reduce(
    (a, s) => a + s.items.filter((i) => i.defaultChecked).reduce((x, i) => x + i.bytes, 0),
    0,
  );

  return (
    <div className="grid grid-cols-3 gap-3">
      <Stat
        icon={Clock}
        label="上次扫描"
        value={formatScanTime(summary.scannedAt)}
        sub={`${summary.sources.length} 个来源 · 可清理 ${formatBytes(summary.reclaimableBytes)}`}
      />
      <Stat
        icon={TrendingDown}
        label="勾选后可腾出"
        value={formatBytes(totalSelected)}
        accent
        sub="勾选项将移入废纸篓，可撤销"
      />
      <Stat
        icon={Layers}
        label="扫描来源"
        value={`${summary.sources.length}`}
        sub="规则驱动的真实文件系统扫描"
      />
    </div>
  );
}

function Stat({
  icon: Icon,
  label,
  value,
  sub,
  accent,
}: {
  icon: LucideIcon;
  label: string;
  value: string;
  sub: string;
  accent?: boolean;
}) {
  return (
    <div className="card p-4">
      <div className="mb-2 flex items-center gap-1.5 text-xs text-text-muted">
        <Icon size={13} />
        {label}
      </div>
      <div
        className={`stat-number tabular text-2xl tabular-nums ${accent ? "text-accent" : ""}`}
      >
        {value}
      </div>
      <div className="mt-1 truncate text-2xs text-text-muted">{sub}</div>
    </div>
  );
}

/** 大头条目：徽章 + 名称 + 路径 + 比例条 + 大小。点击打开审查页。 */
export function TopSourceRow({
  name,
  path,
  badge,
  badgeTone,
  bytes,
  share,
  onOpen,
}: {
  name: string;
  path: string;
  badge: string;
  badgeTone: "safe" | "review";
  bytes: number;
  /** 占最大项的比例 0..1，用于 meter 条。 */
  share: number;
  onOpen: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onOpen}
      className="focus-ring interactive group flex w-full items-center gap-3 border-b border-border px-4 py-3 text-left last:border-b-0 hover:bg-surface-2/60"
    >
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-md font-medium">{name}</span>
          <span
            className={`inline-flex h-[18px] shrink-0 items-center rounded-full px-1.5 text-2xs font-medium ${
              badgeTone === "safe"
                ? "bg-regenerable-soft text-regenerable"
                : "bg-redownload-soft text-redownload"
            }`}
          >
            {badge}
          </span>
        </div>
        <div className="mt-0.5 flex items-center gap-1 truncate font-mono text-2xs text-text-muted">
          {path}
          <FolderOpen size={10} className="shrink-0 opacity-0 transition-opacity group-hover:opacity-100" />
        </div>
      </div>
      {/* meter 比例条：宽度即该项占最大项的比例。 */}
      <div className="hidden h-1 w-28 shrink-0 overflow-hidden rounded-full bg-surface-2 sm:block">
        <div
          className={`h-full rounded-full ${badgeTone === "safe" ? "bg-regenerable" : "bg-redownload"}`}
          style={{ width: `${Math.max(4, share * 100)}%` }}
        />
      </div>
      <span className="tabular w-20 shrink-0 text-right text-md font-medium tabular-nums">
        {formatBytes(bytes)}
      </span>
    </button>
  );
}
