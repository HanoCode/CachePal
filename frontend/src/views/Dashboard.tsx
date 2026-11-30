import { useMemo } from "react";
import { Sparkles, RefreshCw, HardDrive, ChevronRight } from "lucide-react";
import mascotUrl from "@/assets/mascot.png";
import { useScanStore } from "@/stores/scanStore";
import { useSelectionStore } from "@/stores/selectionStore";
import { DiskMeterCard } from "@/components/DiskMeterCard";
import { StatCards, TopSourceRow } from "@/components/StatCards";
import { ScanProgressPanel } from "@/components/TaskProgressPanel";
import { Button } from "@/components/Button";
import { formatBytes } from "@/lib/format";

/**
 * 概览（Purrge 式）：磁盘状态卡 → 扫描 CTA 横幅 → 三联 KPI → 上次扫描的大头。
 * 全部数据来自后端 DTO；勾选语义仍由 core 决定，这里只展示与聚合。
 */
export function Dashboard({ onOpenSource }: { onOpenSource: (id: string) => void }) {
  const { summary, state, startScan } = useScanStore();
  const selectRegenerable = useSelectionStore((s) => s.selectRegenerable);

  if (!summary) {
    if (state === "scanning") {
      return (
        <div className="flex flex-1 items-center justify-center p-6">
          <div className="w-full max-w-md">
            <ScanProgressPanel />
          </div>
        </div>
      );
    }
    return (
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="card flex w-full max-w-lg flex-col items-center gap-4 p-8 text-center">
          <img
            src={mascotUrl}
            alt="CachePal 吉祥物"
            className="h-24 w-24 rounded-2xl shadow-card"
          />
          {/* 吉祥物气泡话术（Purrge 式亲和力）。 */}
          <div className="relative -mt-2 rounded-xl border border-border bg-surface px-4 py-2 shadow-sm">
            <span className="text-sm text-text-secondary">
              我在帮你盯着缓存空间，扫一下看看能腾出多少
            </span>
            <span className="absolute -top-1.5 left-1/2 h-3 w-3 -translate-x-1/2 rotate-45 border-l border-t border-border bg-surface" />
          </div>
          <div className="text-xs text-text-muted">
            只清理可再生缓存，所有删除进废纸篓、可撤销
          </div>
          <Button variant="primary" icon={Sparkles} onClick={startScan}>
            开始扫描
          </Button>
        </div>
      </div>
    );
  }

  const allItems = summary.sources.flatMap((s) => s.items);

  // 大头列表：来源聚合，取前 6，按大小降序；meter 以最大项为基准。
  const top = useMemo(() => {
    const rows = summary.sources
      .map((s) => {
        const bytes = s.items.reduce((a, i) => a + i.bytes, 0);
        const selectable = s.items.filter((i) => i.selectable !== false);
        const allSafe =
          selectable.length > 0 && selectable.every((i) => i.regenerability === "regenerable");
        return {
          id: s.id,
          name: s.name,
          path: s.items[0]?.path ?? "",
          badge: allSafe ? "可直接清理" : "需你决定",
          tone: (allSafe ? "safe" : "review") as "safe" | "review",
          bytes,
        };
      })
      .sort((a, b) => b.bytes - a.bytes)
      .slice(0, 6);
    const max = rows[0]?.bytes ?? 1;
    return rows.map((r) => ({ ...r, share: r.bytes / max }));
  }, [summary]);

  return (
    <div className="flex-1 overflow-auto p-6">
      <h1 className="mb-1 text-xl font-semibold">概览</h1>
      <p className="mb-4 text-xs text-text-muted">
        {summary.disk.label} · 共 {formatBytes(summary.disk.totalBytes)}
      </p>

      {/* 磁盘状态卡：大数字 + 四段条 + 图例 */}
      <DiskMeterCard summary={summary} />

      {/* 扫描 CTA 横幅 */}
      <div className="card mt-4 flex items-center gap-4 p-4">
        <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-accent-soft">
          <HardDrive size={20} className="text-accent" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="text-md font-medium">重新扫描，看看还能腾出多少</div>
          <div className="mt-0.5 text-xs text-text-muted">
            扫描通常几秒钟。只有你勾选确认的才会清理，全部走系统废纸篓。
          </div>
        </div>
        <Button
          variant="secondary"
          icon={RefreshCw}
          onClick={startScan}
          disabled={state === "scanning"}
        >
          上次结果
        </Button>
        <Button
          variant="primary"
          icon={Sparkles}
          onClick={startScan}
          disabled={state === "scanning"}
        >
          扫描
        </Button>
      </div>

      {/* 三联 KPI */}
      <div className="mt-4">
        <StatCards summary={summary} />
      </div>

      {/* 上次扫描的大头 */}
      <div className="mb-2 mt-6 flex items-baseline justify-between">
        <h2 className="text-lg font-semibold">上次扫描的大头</h2>
        <span className="text-2xs text-text-muted">点一项打开审查页，勾选后才会清理</span>
      </div>
      <div className="card overflow-hidden">
        {top.map((r) => (
          <TopSourceRow
            key={r.id}
            name={r.name}
            path={r.path}
            badge={r.badge}
            badgeTone={r.tone}
            bytes={r.bytes}
            share={r.share}
            onOpen={() => onOpenSource(r.id)}
          />
        ))}
      </div>

      {/* 快捷操作：勾选全部可再生项 */}
      <div className="mt-4 flex justify-end">
        <Button
          variant="secondary"
          icon={ChevronRight}
          onClick={() => selectRegenerable(allItems)}
        >
          仅勾选可再生项
        </Button>
      </div>
    </div>
  );
}
