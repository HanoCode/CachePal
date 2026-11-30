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
import { TriStateCheckbox } from "@/components/TriStateCheckbox";
import { RegenerabilityPill } from "@/components/pills";
import { ProgressBar } from "@/components/ProgressBar";
import { Button } from "@/components/Button";
import { ScanProgressPanel } from "@/components/TaskProgressPanel";
import { formatBytes, formatScanTime } from "@/lib/format";

const ICONS: Record<string, LucideIcon> = {
  Bot,
  SquareTerminal,
  Package,
  Globe,
  Database,
};

/** Source aggregate row — checkbox selects all selectable items of the source;
    clicking the rest of the row navigates to the category view. */
function SourceRow({ source, onOpen }: { source: CacheSource; onOpen: () => void }) {
  const total = source.items.reduce((a, i) => a + i.bytes, 0);
  const Icon = ICONS[source.icon] ?? Database;
  const { selected, selectMany, deselectMany } = useSelectionStore();

  // Only core-selectable items participate in the source checkbox.
  const selectableIds = source.items.filter((i) => i.selectable !== false).map((i) => i.id);
  const allChecked = selectableIds.length > 0 && selectableIds.every((id) => selected.has(id));
  const someChecked = selectableIds.some((id) => selected.has(id));

  return (
    <div className="focus-ring interactive flex h-[var(--row-h-lg)] w-full items-center gap-3 rounded-lg px-3 hover:bg-surface-2">
      <TriStateCheckbox
        checked={allChecked}
        indeterminate={!allChecked && someChecked}
        onChange={() =>
          allChecked ? deselectMany(selectableIds) : selectMany(selectableIds)
        }
        label={`选择 ${source.name}`}
      />
      <button
        type="button"
        onClick={onOpen}
        aria-label={`打开 ${source.name} 详情`}
        className="focus-ring flex min-w-0 flex-1 items-center gap-3 text-left"
      >
        <Icon size={16} className="shrink-0 text-text-secondary" />
        <span className="flex-1 truncate text-md">{source.name}</span>
        <SizeText bytes={total} className="w-24 text-right" />
        <RegenerabilityPill value={source.worstRegenerability} />
        <ChevronRight size={14} className="shrink-0 text-text-muted" />
      </button>
    </div>
  );
}

export function Dashboard({ onOpenSource }: { onOpenSource: (id: string) => void }) {
  const { summary, state, startScan } = useScanStore();
  const selectRegenerable = useSelectionStore((s) => s.selectRegenerable);

  if (!summary) {
    // Scanning shows the real progress panel (live rule name + counter);
    // idle shows the empty state with the start action.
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
      <div className="flex flex-1 flex-col items-center justify-center gap-4">
        <div className="flex h-16 w-16 items-center justify-center rounded-2xl bg-accent-soft">
          <HardDrive size={28} className="text-accent" />
        </div>
        <div className="text-md text-text-secondary">扫描你的缓存空间</div>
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
      <div className="card mb-6 p-5">
        <div className="mb-3 flex items-baseline justify-between text-sm">
          <span className="text-text-secondary">
            {disk.label} · {formatBytes(disk.freeBytes)} 可用 / {formatBytes(disk.totalBytes)}
          </span>
        </div>
        <ProgressBar value={disk.totalBytes - disk.freeBytes} max={disk.totalBytes} />
      </div>

      {/* Reclaimable headline — hero card */}
      <div className="card mb-6 p-5">
        <div className="text-sm text-text-secondary">可回收空间</div>
        <div className="stat-number tabular mt-1 text-3xl tabular-nums text-accent">
          {formatBytes(summary.reclaimableBytes)}
        </div>
        <div className="mt-1 text-xs text-text-muted">
          来自 {summary.sources.length} 个来源 · 上次扫描 {formatScanTime(summary.scannedAt)}
        </div>
        <div className="mt-4 flex gap-2">
          <Button
            variant="primary"
            icon={Sparkles}
            onClick={() => selectRegenerable(allItems)}
            disabled={state === "scanning"}
          >
            仅勾选可再生项
          </Button>
          <Button
            variant="secondary"
            icon={RefreshCw}
            onClick={startScan}
            disabled={state === "scanning"}
          >
            重新扫描
          </Button>
        </div>
      </div>

      {/* By source */}
      <h2 className="mb-2 text-lg font-semibold">按来源</h2>
      <div className="card p-1.5">
        {summary.sources.map((s) => (
          <SourceRow key={s.id} source={s} onOpen={() => onOpenSource(s.id)} />
        ))}
      </div>
    </div>
  );
}
