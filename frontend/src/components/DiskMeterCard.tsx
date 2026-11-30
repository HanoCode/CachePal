import { useMemo } from "react";
import type { ScanSummary } from "@/services/types";
import { formatBytes } from "@/lib/format";

/**
 * Purrge 式磁盘状态卡：大数字「可用」+ 四段式比例条 + 分段图例。
 * 四段 = 可直接清理（safe，默认勾选）/ 需你决定（其余可选）/ 其他已用 / 可用。
 * 比例条圆角连续，段与段之间不留缝；数据全部来自后端 DTO，不重复 stat。
 */
export function DiskMeterCard({ summary }: { summary: ScanSummary }) {
  const { disk, sources } = summary;

  // 分段口径与勾选语义一致：safe = 可直接清理；其余可选 = 需你决定。
  const { safeBytes, reviewBytes } = useMemo(() => {
    let safe = 0;
    let review = 0;
    for (const s of sources) {
      for (const it of s.items) {
        if (it.selectable === false) continue;
        if (it.regenerability === "regenerable") safe += it.bytes;
        else review += it.bytes;
      }
    }
    return { safeBytes: safe, reviewBytes: review };
  }, [sources]);

  const usedBytes = Math.max(0, disk.totalBytes - disk.freeBytes);
  const otherBytes = Math.max(0, usedBytes - safeBytes - reviewBytes);
  const total = disk.totalBytes || 1;

  const seg = (n: number) => `${Math.max(0, (n / total) * 100)}%`;
  const pctFree = ((disk.freeBytes / total) * 100).toFixed(1);
  const low = disk.freeBytes < 10 * 1024 * 1024 * 1024; // 10 GB 提醒线，与设置低阈值对齐

  return (
    <div className="card p-5">
      {/* 头部：大数字 + 状态点 */}
      <div className="mb-1 flex items-baseline justify-between">
        <div className="flex items-baseline gap-2">
          <span className="stat-number tabular text-3xl tabular-nums">
            {formatBytes(disk.freeBytes)}
          </span>
          <span className="text-md text-text-secondary">可用</span>
        </div>
        <div className="flex items-center gap-1.5 text-xs">
          <span
            className={`inline-block h-1.5 w-1.5 rounded-full ${low ? "bg-destructive" : "bg-regenerable"}`}
          />
          <span className={low ? "font-medium text-destructive" : "text-text-muted"}>
            {low ? "低于提醒线 10 GB" : "空间充足"}
          </span>
        </div>
      </div>
      <div className="mb-4 text-xs text-text-muted">
        {disk.label} · 共 {formatBytes(disk.totalBytes)}，已用{" "}
        {(100 - Number(pctFree)).toFixed(1)}%
      </div>

      {/* 四段比例条：段宽即数据，圆角连续。 */}
      <div className="flex h-3 w-full overflow-hidden rounded-full bg-surface-2">
        <div className="h-full bg-accent" style={{ width: seg(safeBytes) }} />
        <div className="h-full bg-redownload" style={{ width: seg(reviewBytes) }} />
        <div className="h-full bg-border-strong" style={{ width: seg(otherBytes) }} />
        <div className="h-full bg-transparent" style={{ width: seg(disk.freeBytes) }} />
      </div>

      {/* 图例：色块 + 名称 + 数值。 */}
      <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs">
        <Legend color="bg-accent" label="可直接清理" value={safeBytes} />
        <Legend color="bg-redownload" label="需你决定" value={reviewBytes} />
        <Legend color="bg-border-strong" label="其他已用" value={otherBytes} />
        <Legend color="bg-surface-2 border border-border" label="可用" value={disk.freeBytes} />
        <span className="ml-auto text-text-muted">按今天的扫描估算</span>
      </div>
    </div>
  );
}

function Legend({
  color,
  label,
  value,
}: {
  color: string;
  label: string;
  value: number;
}) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className={`inline-block h-2 w-2 rounded-[3px] ${color}`} />
      <span className="text-text-secondary">{label}</span>
      <span className="tabular font-medium text-text">{formatBytes(value)}</span>
    </span>
  );
}
