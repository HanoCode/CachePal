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
/** 四要素说明：是什么 / 用途 / 风险 / 不删影响。仅供展示，不参与任何清理决策。 */
export interface Explanation {
  what: string;
  purpose: string;
  risk: string;
  keepImpact: string;
  source: "rule" | "ai";
  /** AI 解释状态：ok/rule_fallback/not_configured/timeout/quota/connection/invalid_response/empty_response/cancelled/unknown */
  aiStatus?: string;
  /** AI 解释错误信息（简短、安全可展示） */
  aiError?: string;
}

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
  /** Stronger warning shown before clean confirmation when present. */
  impactWarning?: string;
  /** The raw core 7-level risk label, shown in the detail panel. */
  risk?: string;
  /** Whether the user may toggle this item at all (core enforces). */
  selectable?: boolean;
  /** Core's derived default checkbox state (Risk.DefaultSelected). */
  defaultChecked?: boolean;
  /** 系统项的官方命令（argv 数组）；可复制，也可在二次确认后经后端提权执行。 */
  guide?: string[];
  /** 四要素说明（展示用，不影响风险/勾选）。 */
  explanation?: Explanation;
  /** AI 解释状态：ok/rule_fallback/not_configured/timeout/quota/connection/invalid_response/empty_response/cancelled/unknown */
  aiStatus?: string;
  /** AI 解释错误信息（简短、安全可展示） */
  aiError?: string;
  /** 24h 内有修改：默认不勾选，但仍可选。 */
  needsReview?: boolean;
  /** 结构化影响元数据（design-baseline §2.2）；全部可选，缺省回退 deleteEffect。 */
  rebuildCost?: string;
  rebuildCostNote?: string;
  requiresNetwork?: boolean;
  shared?: boolean;
  affectsLoginState?: boolean;
  postCleanHint?: string;
  /** 系统级禁删位置：只测量 + guide，禁止按路径删除。 */
  noPathDelete?: boolean;
}

/** 汇总页分组的归属大类，由规则的 category 字段决定（见 internal/core/rule/rules）。 */
export type SourceCategory =
  | "agent"
  | "devenv"
  | "devtool"
  | "browser"
  | "system"
  | "social"
  | "office"
  | "game"
  | "diagnostic"
  | "other";

/** 扫描分类全集与默认勾选集合；与后端 SettingsService 保持一致。 */
export const ALL_SCAN_CATEGORIES: SourceCategory[] = [
  "agent",
  "devtool",
  "devenv",
  "browser",
  "system",
  "social",
  "office",
  "game",
  "diagnostic",
  "other",
];
export const DEFAULT_SCAN_CATEGORIES: SourceCategory[] = ["agent", "devtool"];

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

/* ── 技能管理（SkillsService）：清单 + 问题标记 + 安全移除 ─────────────────── */

/** 技能问题标记，语义与后端 core/skills 对齐。 */
export type SkillIssue =
  | "broken_link" // 软链目标不存在
  | "no_meta" // 缺 SKILL.md
  | "duplicate" // 同名内容一致的实体副本
  | "diverged"; // 同名副本内容分叉

/** 一个技能条目（实体目录或软链）。 */
export interface SkillInfo {
  dir: string;
  name: string;
  dirName: string;
  description?: string;
  path: string;
  link: boolean;
  linkTarget?: string;
  linkValid: boolean;
  sizeBytes: number;
  fileCount: number;
  hash?: string;
  issues: SkillIssue[];
  modified?: string;
  installedAt?: string;
}

/** 技能清单扫描结果。 */
export interface SkillsList {
  dirs: string[];
  skills: SkillInfo[];
  totalBytes: number;
  scannedAt: string;
}

/** 逐项移除结果。 */
export interface SkillTrashItem {
  path: string;
  name: string;
  status: "deleted" | "skipped" | "failed";
  note?: string;
}

/** 一次移除运行的结果。 */
export interface SkillTrashResult {
  taskID: string;
  deletedCount: number;
  skippedCount: number;
  failedCount: number;
  reclaimed: number;
  undoable: boolean;
  items: SkillTrashItem[];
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

/** 扫描历史页的一条扫描记录：每次成功扫描都记录一条。 */
export interface ScanRecord {
  startedAt: string;
  /** 本次扫描耗时（毫秒）。 */
  durationMs: number;
  /** 扫描到的来源（规则）数。 */
  sourceCount: number;
  /** 扫描到的可清理项总数。 */
  itemCount: number;
  /** 本次扫描报告的可回收空间。 */
  reclaimableBytes: number;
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
  /** Start at login, showing only the tray icon. */
  autoStart: boolean;

  // Cleaning
  defaultMethod: DeleteMethod;
  /** Auto-clean on a schedule. */
  autoClean: boolean;
  autoCleanSchedule: "daily" | "weekly" | "monthly" | "every3days";
  /** Skip items used within the last N days. */
  keepRecentDays: number;

  // Notifications
  notifyOnComplete: boolean;
  lowDiskThresholdGb: number;

  // Rules
  /** Where custom scan rules live. */
  customRulesDir: string;
  /** Whether to show the mouse halo scroll effect. */
  mouseHaloEnabled: boolean;

  // Advanced
  /** Confirm policy for regenerable items (§3.3). */
  confirmPolicy: ConfirmPolicy;
  /** Scan system-level caches (needs elevation). */
  scanSystemCaches: boolean;
  /** 启动后是否在后台自动扫描一次。 */
  autoScanOnLaunch: boolean;
  /** 参与扫描的缓存分类；空数组视为不限制。 */
  scanCategories: SourceCategory[];
  /** 扫描范围：盘符或目录列表；空数组表示全盘。 */
  scanRoots: string[];

  // Updates
  /** 每天自动检查一次更新。 */
  autoCheckUpdates: boolean;

  // ── 2026-12-01 集成裁决新增字段 ──────────────────────────────────────────────
  // Cleaning
  minItemMB: number;
  maxItemMB: number;
  ignoredRuleIds: string[];
  historyRetentionDays: number;
  /** 扫描历史保留条数：每次扫描都记录；0 = 不记录。 */
  scanHistoryCount: number;
  /** 扫描快照差分（默认关）：只读增长榜，不自动删。 */
  scanTrendEnabled: boolean;
  showUnknownItems: boolean;
  timeBuckets: number[];
  /** 按目标空间勾选；0 = 不启用。 */
  targetFreeGB: number;

  // AI tools（默认关，只支持不开启）
  agentDeepClean: boolean;
  agentRetentionDays: number;
  agentKeepArchived: boolean;
  /** 会话归档：默认关；原件删除仍走回收站管线。 */
  sessionArchiveEnabled: boolean;
  sessionArchiveMaxAgeDays: number;
  sessionArchiveMaxInactivityDays: number;
  sessionArchiveMaxSessionsPerAgent: number;
  sessionArchivePerAgent: Record<string, number>;
  skillsManagement: boolean;
  skillDirs: string[];
  skillIdleWindowDays: number;

  // Space accounting
  sizeAccounting: "reclaimable" | "logical";
  spaceReconcile: boolean;
  largeFilesEnabled: boolean;
  largeFileMinMB: number;
  largeFilesRoots: string[];
  similarPhotosEnabled: boolean;
  photoSimilarity: number;
  photoScanLimit: number;
  appResidueEnabled: boolean;

  // 系统维护模块开关（docs/sysmaint-design.md）：全部默认关
  sysmaintMetrics: boolean;
  sysmaintProcess: boolean;
  sysmaintStartup: boolean;
  sysmaintUninstall: boolean;
  sysmaintRegistry: boolean;
  sysmaintSlim: boolean;

  // AI analysis（默认关；启用后 provider 默认 ollama，不是 rule）
  aiExplain: boolean;
  aiProvider: "ollama" | "openai-compatible";
  aiEndpoint: string;
  aiModel: string;
  aiAPIKey: string; // 用户提供的 API Key，仅发送到配置的 endpoint
  aiTemperature: number; // 0-2，默认 0.2
  aiMaxTokens: number; // 单次响应上限，默认 512
  aiTimeoutMs: number;
  aiBatchSize: number;

  // Safety
  refCheckEnabled: boolean;
  refCheckScope: "project" | "all";
  refCheckBudgetMs: number;
  productionGlobs: string[];
  backupLedgerPath: string;
  cloudSyncProtected: boolean;
  userDirsProtected: boolean;
  allowUserDirsCleanup: boolean;
  customProtectedNames: string[];
  customProtectedExts: string[];
  linuxTrashBackend: "auto" | "gio" | "trash-put";

  // Performance
  perfGate: boolean;
  gateMinFreeGBScan: number;
  gateMinFreeGBClean: number;
  gateMaxLoad: number;
  gateMinMemGB: number;
  gateBatchSize: number;
  gateCheckIntervalMs: number;

  // Auto clean（默认关，且只允许 RiskSafe）
  autoCleanTime: string;
  autoCleanRiskMax: "safe";
  autoCleanRequireIdle: boolean;

  // Policy budget（0 = 不限）
  policyMaxItems: number;
  policyMaxBytesMB: number;
  policyMaxSensitive: number;
}
