import { Check, X, SkipForward, Loader2 } from "lucide-react";
import { useScanStore } from "@/stores/scanStore";
import { useTaskStore, type CleanItemState } from "@/stores/taskStore";

/**
 * Full-panel progress UI for scan and clean runs (§6). Rendered over the main
 * content as a card; driven entirely by real backend events.
 *
 * Scan: indeterminate shimmer bar + live rule name + done/total.
 * Clean: per-item rows with state icons (spinner → check/skip/x) and a
 * determinate bar; freed bytes count up as the backend reports them.
 */

/** Animated indeterminate shimmer bar (scan). */
function ShimmerBar() {
  return (
    <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-2">
      <div className="shimmer h-full w-full rounded-full" />
    </div>
  );
}

function StateIcon({ state }: { state: CleanItemState }) {
  if (state === "cleaning")
    return <Loader2 size={14} className="animate-spin text-accent" />;
  if (state === "deleted") return <Check size={14} className="text-regenerable" />;
  if (state === "skipped") return <SkipForward size={14} className="text-text-muted" />;
  if (state === "failed") return <X size={14} className="text-destructive" />;
  // pending: hollow ring
  return <span className="h-3.5 w-3.5 rounded-full border border-border-strong" />;
}

export function ScanProgressPanel() {
  const progress = useScanStore((s) => s.progress);
  if (!progress) return null;
  const pct =
    progress.total > 0 ? Math.round((progress.done / progress.total) * 100) : 0;

  return (
    <div className="card p-5">
      <div className="mb-1 flex items-center justify-between">
        <span className="flex items-center gap-2 text-md font-medium">
          <Loader2 size={15} className="animate-spin text-accent" />
          正在扫描缓存…
        </span>
        <span className="tabular text-xs text-text-muted">
          {progress.done}/{progress.total || "…"}
        </span>
      </div>
      <div className="mb-3 truncate text-sm text-text-secondary">{progress.current}</div>
      {progress.total > 0 ? (
        <>
          <div
            role="progressbar"
            aria-valuenow={pct}
            aria-valuemin={0}
            aria-valuemax={100}
            className="h-1.5 w-full overflow-hidden rounded-full bg-surface-2"
          >
            <div
              className="h-full rounded-full bg-accent transition-[width] duration-200 ease-out"
              style={{ width: `${pct}%` }}
            />
          </div>
          <div className="mt-1.5 text-right text-2xs text-text-muted tabular">{pct}%</div>
        </>
      ) : (
        <ShimmerBar />
      )}
    </div>
  );
}

export function CleanProgressPanel() {
  const { items, processed, total, currentLabel, phase } = useTaskStore();
  if (phase !== "cleaning") return null;
  const pct = total > 0 ? Math.round((processed / total) * 100) : 0;
  const doneCount = items.filter((i) => i.state !== "pending" && i.state !== "cleaning").length;

  return (
    <div className="card p-5">
      <div className="mb-3 flex items-center justify-between">
        <span className="flex items-center gap-2 text-md font-medium">
          <Loader2 size={15} className="animate-spin text-accent" />
          正在清理… <span className="text-text-secondary">{currentLabel}</span>
        </span>
        <span className="tabular text-xs text-text-muted">
          {doneCount}/{total}
        </span>
      </div>

      <div
        role="progressbar"
        aria-valuenow={processed}
        aria-valuemin={0}
        aria-valuemax={total}
        className="mb-4 h-1.5 w-full overflow-hidden rounded-full bg-surface-2"
      >
        <div
          className="h-full rounded-full bg-accent transition-[width] duration-300 ease-out"
          style={{ width: `${pct}%` }}
        />
      </div>

      {/* Per-item live list — max height + scroll for long selections */}
      <div className="max-h-56 space-y-1 overflow-auto pr-1">
        {items.map((it) => (
          <div
            key={it.ruleId}
            className="flex items-center gap-2.5 rounded-md px-2 py-1.5 text-sm hover:bg-surface-2/60"
          >
            <StateIcon state={it.state} />
            <span
              className={`flex-1 truncate ${
                it.state === "pending"
                  ? "text-text-muted"
                  : it.state === "cleaning"
                    ? "text-text font-medium"
                    : "text-text-secondary"
              }`}
            >
              {it.name}
            </span>
            {it.state === "deleted" && (
              <span className="text-2xs text-regenerable">已删除</span>
            )}
            {it.state === "skipped" && (
              <span className="text-2xs text-text-muted">已跳过</span>
            )}
            {it.state === "failed" && (
              <span className="text-2xs text-destructive">失败</span>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}
