/**
 * Domain types shared by the service layer, stores and views.
 *
 * These mirror the DTOs the Go TaskService will emit (DESIGN.md §8). Sizes are
 * computed on the backend and shipped pre-formatted + raw, so the frontend only
 * displays them (§1 — never re-stats in JS).
 */

/** Regenerability axis — the ONLY source of delete risk (§2.1). */
export type Regenerability = "regenerable" | "redownload" | "destructive";

/** Data-type axis — neutral, carries NO risk color (§2.2). */
export type ItemKind = "cache" | "session" | "model" | "log";

/** Scan lifecycle, mirrored from the backend task state machine (§6). */
export type ScanState =
  | "idle"
  | "scanning"
  | "preview"
  | "cleaning"
  | "done";

export interface DiskInfo {
  /** e.g. "Macintosh HD" */
  label: string;
  totalBytes: number;
  freeBytes: number;
  reclaimableBytes: number;
}

/** A leaf cache item at a concrete path — the checkbox unit. */
export interface CacheItem {
  id: string;
  /** Absolute path, shown in tooltip / detail panel. */
  path: string;
  /** All concrete paths measured for this item (may span multiple globs). */
  paths?: string[];
  displayName: string;
  bytes: number;
  fileCount: number;
  lastUsedDaysAgo: number | null;
  kind: ItemKind;
  regenerability: Regenerability;
  /** Human explanation of what deleting does — the trust builder (§5.2). */
  deleteEffect: string;
  /** The raw core 7-level risk label, shown in the detail panel. */
  risk?: string;
  /** Whether the user may toggle this item at all (core enforces). */
  selectable?: boolean;
  /** Core's derived default checkbox state (Risk.DefaultSelected). */
  defaultChecked?: boolean;
}

/** 汇总页分组的归属大类，由规则的 category 字段决定（见 internal/core/rule/rules）。 */
export type SourceCategory = "agent" | "devenv" | "devtool" | "browser" | "system" | "other";

/** A source row aggregates its child items. */
export interface CacheSource {
  id: string;
  name: string;
  icon: string; // lucide icon key; mapped in the view
  category: SourceCategory;
  /** 品牌标识（如 claude、codex、vscode），用于取 logo；无品牌时为空字符串。 */
  vendor: string;
  items: CacheItem[];
  /** Highest regenerability across items (drives the row badge). */
  worstRegenerability: Regenerability;
}

/** Per-agent breakdown for the Agents view (§5.2) — columns derived on backend. */
export interface AgentStats {
  id: string;
  name: string;
  icon: string;
  /** Byte totals per data class; null means "no data of this kind". */
  sessionBytes: number | null;
  cacheBytes: number | null;
  modelBytes: number | null;
  lastActiveDaysAgo: number;
  /** Highest regenerability across all the agent's items. */
  worstRegenerability: Regenerability;
}

/** One completed cleaning task, for the History view (§5.2). */
export interface CleanRecord {
  id: string;
  /** ISO timestamp. */
  startedAt: string;
  /** Source names touched, e.g. ["npm", "Go 构建缓存"]. */
  sources: string[];
  reclaimedBytes: number;
  deletedCount: number;
  skippedCount: number;
  failedCount: number;
  /** "trash" = recoverable via Trash; "permanent" = gone. */
  method: "trash" | "permanent";
  /** Per-item outcomes for the expandable detail. */
  results: { label: string; status: "deleted" | "skipped" | "failed"; note?: string }[];
  /** Whether this run can still be undone (files still in the OS trash). */
  undoable?: boolean;
}

/** Aggregated numbers shown on the dashboard. */
export interface ScanSummary {
  disk: DiskInfo;
  sources: CacheSource[];
  /** Reclaimable = sum of regenerable + redownload bytes (NOT sessions). */
  reclaimableBytes: number;
  scannedAt: string;
  /** Recent cleaning records for the History view (§5.2). */
  history: CleanRecord[];
}

/** How a completed clean disposes of files (§3.3). */
export type DeleteMethod = "trash" | "permanent";

/** Confirmation aggressiveness (§3.3). */
export type ConfirmPolicy = "always" | "non-regenerable" | "never";

/** User preferences persisted to the backend (Settings view, §5.2). */
export interface Settings {
  // General
  language: "zh-CN" | "en";
  theme: "light" | "dark" | "system";
  /** Close button behavior: minimize to tray vs quit. */
  closeAction: "tray" | "quit";

  // Cleaning
  defaultMethod: DeleteMethod;
  /** Auto-clean on a schedule. */
  autoClean: boolean;
  autoCleanSchedule: "daily" | "weekly" | "monthly";
  /** Skip items used within the last N days. */
  keepRecentDays: number;

  // Notifications
  notifyOnComplete: boolean;
  lowDiskThresholdGb: number;

  // Rules
  /** Where custom scan rules live. */
  customRulesDir: string;
  /** Auto-update the bundled scan rules. */
  autoUpdateRules: boolean;

  // Advanced
  /** Confirm policy for regenerable items (§3.3). */
  confirmPolicy: ConfirmPolicy;
  /** Scan system-level caches (needs elevation). */
  scanSystemCaches: boolean;

  // Updates
  /** 每天自动检查一次更新。 */
  autoCheckUpdates: boolean;
}
