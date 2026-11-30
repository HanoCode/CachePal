import {
  Bot,
  SquareTerminal,
  Package,
  Globe,
  Database,
  ChevronRight,
  RefreshCw,
  Sparkles,
  HardDrive,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { CacheSource } from "@/services/types";
import { useScanStore } from "@/stores/scanStore";
import { useSelectionStore } from "@/stores/selectionStore";
import { SizeText } from "@/components/SizeText";
import { RegenerabilityPill } from "@/components/pills";
import { ProgressBar } from "@/components/ProgressBar";
import { Button } from "@/components/Button";
import { formatBytes, formatScanTime } from "@/lib/format";

const ICONS: Record<string, LucideIcon> = {
  Bot,
  SquareTerminal,
  Package,
  Globe,
  Database,
};

/** Source aggregate row — click navigates to the category view. */
function SourceRow({ source, onOpen }: { source: CacheSource; onOpen: () => void }) {
  const total = source.items.reduce((a, i) => a + i.bytes, 0);
  const Icon = ICONS[source.icon] ?? Database;
  return (
    <button
      type="button"
      onClick={onOpen}
      className="focus-ring flex h-[var(--row-h-lg)] w-full items-center gap-3 rounded-md px-3 text-left hover:bg-surface-2"
    >
      <Icon size={16} className="text-text-secondary" />
      <span className="flex-1 text-md">{source.name}</span>
      <SizeText bytes={total} className="w-24 text-right" />
      <RegenerabilityPill value={source.worstRegenerability} />
      <ChevronRight size={14} className="text-text-muted" />
    </button>
  );
}

export function Dashboard({ onOpenSource }: { onOpenSource: (id: string) => void }) {
  const { summary, startScan } = useScanStore();
  const selectRegenerable = useSelectionStore((s) => s.selectRegenerable);

  if (!summary) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-4">
        <HardDrive size={40} className="text-text-muted" />
        <div className="text-text-secondary">扫描你的缓存空间</div>
        <Button variant="primary" icon={Sparkles} onClick={startScan}>
          开始扫描
        </Button>
      </div>
    );
  }

  const { disk } = summary;
  const allItems = summary.sources.flatMap((s) => s.items);

  return (
    <div className="flex-1 overflow-auto p-6">
      <h1 className="mb-4 text-xl font-semibold">概览</h1>

      {/* Disk meter */}
      <div className="mb-6 rounded-lg border border-border bg-surface p-4">
        <div className="mb-2 flex items-baseline justify-between text-sm">
          <span className="text-text-secondary">
            {disk.label} · {formatBytes(disk.freeBytes)} 可用 / {formatBytes(disk.totalBytes)}
          </span>
        </div>
        <ProgressBar value={disk.totalBytes - disk.freeBytes} max={disk.totalBytes} />
      </div>

      {/* Reclaimable headline */}
      <div className="mb-6">
        <div className="text-sm text-text-secondary">可回收空间</div>
        <div className="tabular text-3xl font-semibold leading-tight tabular-nums">
          {formatBytes(summary.reclaimableBytes)}
        </div>
        <div className="mt-1 text-xs text-text-muted">
          来自 {summary.sources.length} 个来源 · 上次扫描 {formatScanTime(summary.scannedAt)}
        </div>
        <div className="mt-4 flex gap-2">
          <Button variant="primary" icon={Sparkles} onClick={() => selectRegenerable(allItems)}>
            仅勾选可再生项
          </Button>
          <Button variant="secondary" icon={RefreshCw} onClick={startScan}>
            重新扫描
          </Button>
        </div>
      </div>

      {/* By source */}
      <h2 className="mb-2 text-lg font-semibold">按来源</h2>
      <div className="rounded-lg border border-border bg-surface p-1">
        {summary.sources.map((s) => (
          <SourceRow key={s.id} source={s} onOpen={() => onOpenSource(s.id)} />
        ))}
      </div>
    </div>
  );
}
