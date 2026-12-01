import {
  DEFAULT_SCAN_CATEGORIES,
  type AgentStats,
  type CleanRecord,
  type ItemKind,
  type Regenerability,
  type ScanRecord,
  type ScanSummary,
  type Settings,
  type SourceCategory,
} from "./types";
import {
  TaskService,
  SettingsService,
} from "../../bindings/github.com/HanoCode/CachePal/internal/services";
import type { SummaryDTO } from "../../bindings/github.com/HanoCode/CachePal/internal/services/models.js";

/**
 * Service boundary — backed by the real Go TaskService over Wails. The frontend
 * stores mirror task state and never re-stat the filesystem (DESIGN.md §1, §8).
 */

// Local type mirrors for the generated DTOs (keeps the import surface small).
type Source = NonNullable<SummaryDTO["sources"]>[number];

/** Map a Go SummaryDTO to the frontend ScanSummary shape. */
function toScanSummary(dto: SummaryDTO): ScanSummary {
  return {
    disk: {
      label: dto.disk?.label ?? "系统盘",
      totalBytes: dto.disk?.totalBytes ?? 0,
      freeBytes: dto.disk?.freeBytes ?? 0,
      reclaimableBytes: dto.disk?.reclaimableBytes ?? dto.reclaimableBytes,
    },
    sources: (dto.sources ?? []).map((s: Source) => ({
      id: s.id,
      name: s.name,
      icon: "Package", // icon resolved per-category in the view
      category: (s.category as SourceCategory) || "other",
      vendor: s.vendor ?? "",
      items: (s.items ?? []).map((it) => ({
        id: it.id,
        path: (it.paths ?? [])[0] ?? "",
        paths: it.paths ?? [],
        displayName: it.name,
        bytes: it.sizeBytes,
        fileCount: it.itemCount,
        // Recency + kind + regenerability come pre-computed from the backend —
        // the frontend never re-derives risk or re-stats the filesystem (§1).
        lastUsedDaysAgo: it.lastUsedDaysAgo >= 0 ? it.lastUsedDaysAgo : null,
        kind: (it.kind as ItemKind) ?? "cache",
        regenerability: (it.regenerability as Regenerability) ?? riskToRegenerability(it.risk),
        deleteEffect: it.impact,
        selectable: it.selectable,
        defaultChecked: it.defaultChecked,
        risk: it.risk,
        guide: it.guide ?? [],
        needsReview: it.needsReview ?? false,
        rebuildCost: it.rebuildCost ?? undefined,
        rebuildCostNote: it.rebuildCostNote ?? undefined,
        requiresNetwork: it.requiresNetwork ?? false,
        shared: it.shared ?? false,
        affectsLoginState: it.affectsLoginState ?? false,
        postCleanHint: it.postCleanHint ?? undefined,
        noPathDelete: it.noPathDelete ?? false,
        // Go binding types `source` as string; narrow to the local union.
        explanation: it.explanation
          ? {
              ...it.explanation,
              source: it.explanation.source === "ai" ? "ai" : "rule",
            }
          : undefined,
      })),
      worstRegenerability: worstOf(
        (s.items ?? []).map((i) => (i.regenerability as Regenerability) ?? riskToRegenerability(i.risk)),
      ),
    })),
    reclaimableBytes: dto.reclaimableBytes,
    scannedAt: dto.scannedAt,
    history: [],
  };
}

/**
 * Map a core 7-level Risk to the 3-value regenerability the UI colors by.
 * MUST stay identical to Go's regenerabilityFor (internal/services/task_dto.go):
 * safe → regenerable; sensitive/regret → redownload; the rest → destructive.
 * The backend pre-computes `regenerability` per item; this is the fallback
 * for agents DTOs and malformed payloads only.
 */
function riskToRegenerability(risk: string): "regenerable" | "redownload" | "destructive" {
  switch (risk) {
    case "safe":
      return "regenerable";
    case "sensitive":
    case "regret":
      return "redownload";
    default:
      // confirm/unknown/measure_only/protected → destructive for color
      return "destructive";
  }
}

function worstOf(vals: ("regenerable" | "redownload" | "destructive")[]) {
  const rank = { regenerable: 0, redownload: 1, destructive: 2 } as const;
  return vals.reduce((w, v) => (rank[v] > rank[w] ? v : w), "regenerable" as const);
}

export async function fetchScanSummary(): Promise<ScanSummary> {
  const dto = await TaskService.Scan();
  return toScanSummary(dto);
}

/** 上次成功扫描的结果（后端持久化文件）；null = 尚未扫描或文件不可用。 */
export async function fetchLastScan(): Promise<ScanSummary | null> {
  const dto = await TaskService.LastScan();
  if (!dto?.scannedAt) return null;
  return toScanSummary(dto);
}

/** Per-agent breakdown for the Agents view. Returns null when nothing scanned yet. */
export async function fetchAgents(): Promise<AgentStats[] | null> {
  const agents = await TaskService.Agents();
  if (!agents || agents.length === 0) return null;
  return agents.map((a) => ({
    id: a.id,
    name: a.name,
    icon: a.icon,
    sessionBytes: a.sessionBytes > 0 ? a.sessionBytes : null,
    cacheBytes: a.cacheBytes > 0 ? a.cacheBytes : null,
    modelBytes: a.modelBytes > 0 ? a.modelBytes : null,
    lastActiveDaysAgo: 0,
    worstRegenerability: riskToRegenerability(a.worstRegenerability),
  }));
}

/** 规则明细页的一条规则摘要。 */
export interface RuleInfo {
  id: string;
  name: string;
  category: string;
  impact: string;
  paths: string[];
}

/** 当前生效的全部规则（内置 + 自定义目录），只读。 */
export async function fetchRules(): Promise<RuleInfo[]> {
  const list = (await TaskService.ListRules()) ?? [];
  return list.map((r) => ({
    id: r.id,
    name: r.name,
    category: r.category,
    impact: r.impact,
    paths: r.paths ?? [],
  }));
}

export async function fetchHistory(): Promise<CleanRecord[]> {
  const hist = (await TaskService.GetHistory()) ?? [];
  return hist.map((h) => ({
    id: h.id,
    startedAt: h.startedAt,
    sources: [],
    reclaimedBytes: h.reclaimedBytes,
    deletedCount: h.deletedCount,
    skippedCount: h.skippedCount,
    failedCount: h.failedCount,
    method: (h.method === "permanent" ? "permanent" : "trash") as "trash" | "permanent",
    results: (h.results ?? []).map((r) => ({
      label: r.ruleId,
      status: (r.status === "failed" ? "failed" : r.status === "skipped" ? "skipped" : "deleted") as
        | "deleted"
        | "skipped"
        | "failed",
      note: r.note,
    })),
    undoable: h.undoable,
  }));
}

/** 扫描历史：每次成功扫描的记录（最新在前），条数由设置 scanHistoryCount 控制。 */
export async function fetchScanHistory(): Promise<ScanRecord[]> {
  const list = (await TaskService.GetScanHistory()) ?? [];
  return list.map((s) => ({
    startedAt: s.startedAt,
    durationMs: s.durationMs,
    sourceCount: s.sourceCount,
    itemCount: s.itemCount,
    reclaimableBytes: s.reclaimableBytes,
  }));
}

/** Clean the given rule IDs; every moved path lands in the OS trash (reversible). */
export async function cleanItems(
  itemIds: string[],
  confirmMeasureOnly = false,
): Promise<{ taskId: string; reclaimed: number } | null> {
  const res = await TaskService.Clean(itemIds, confirmMeasureOnly);
  return { taskId: res.taskId, reclaimed: res.reclaimed };
}

/** 明细页的一层子项（文件或文件夹），由后端按需只读列出。 */
export interface ChildEntry {
  /** 选择键：规则 ID + 分隔符 + 绝对路径。 */
  key: string;
  ruleId: string;
  path: string;
  name: string;
  isDir: boolean;
  sizeBytes: number;
  itemCount: number;
}

/**
 * 列出某规则下每个路径的直接子项。dirPath 为空时列出规则根下的一层；
 * 传入已列出的子目录路径可逐级下钻。后端会把结果登记为快照，
 * 之后清理子项键时只接受这些已登记的路径。
 */
export async function listChildren(ruleId: string, dirPath = ""): Promise<ChildEntry[]> {
  const list = (await TaskService.ListChildren(ruleId, dirPath)) ?? [];
  return list.map((c) => ({
    key: c.key,
    ruleId: c.ruleId,
    path: c.path,
    name: c.name,
    isDir: c.isDir,
    sizeBytes: c.sizeBytes,
    itemCount: c.itemCount,
  }));
}

/** Undo one clean run, restoring its files from the OS trash. */
export async function undoClean(taskId: string): Promise<boolean> {
  return TaskService.Undo(taskId);
}

/* ── Settings ─────────────────────────────────────────────────────────────────── */

// Kept for the store's initial value; the backend owns persistence.
export const defaultSettings: Settings = {
  language: "zh-CN",
  theme: "light",
  closeAction: "tray",
  autoStart: false,

  defaultMethod: "trash",
  autoClean: false,
  autoCleanSchedule: "weekly",
  keepRecentDays: 30,

  notifyOnComplete: true,
  lowDiskThresholdGb: 20,

  customRulesDir: "~/.cachepal/rules",

  confirmPolicy: "non-regenerable",
  mouseHaloEnabled: true,
  scanSystemCaches: false,

  autoScanOnLaunch: false,
  scanCategories: [...DEFAULT_SCAN_CATEGORIES],
  scanRoots: [],

  autoCheckUpdates: true,

  minItemMB: 0,
  maxItemMB: 0,
  ignoredRuleIds: [],
  historyRetentionDays: 90,
  scanHistoryCount: 5,
  scanTrendEnabled: false,
  showUnknownItems: true,
  timeBuckets: [0, 1, 3, 7, 14, 30, 90, 180, 365],
  targetFreeGB: 0,

  agentDeepClean: false,
  agentRetentionDays: 30,
  agentKeepArchived: true,
  sessionArchiveEnabled: false,
  sessionArchiveMaxAgeDays: 30,
  sessionArchiveMaxInactivityDays: 7,
  sessionArchiveMaxSessionsPerAgent: 10,
  sessionArchivePerAgent: { codex: 14, claude: 30 },
  skillsManagement: true,
  skillDirs: [
    "~/.agents/skills",
    "~/.claude/skills",
    "~/.codex/skills",
    "~/.config/opencode/skills",
    "~/.workbuddy/skills",
  ],
  skillIdleWindowDays: 14,

  sizeAccounting: "reclaimable",
  spaceReconcile: true,
  largeFilesEnabled: false,
  largeFileMinMB: 100,
  largeFilesRoots: [],
  similarPhotosEnabled: false,
  photoSimilarity: 0.92,
  photoScanLimit: 5000,
  appResidueEnabled: false,

  // 系统维护模块：仪表盘纯展示默认开；其余默认关（docs/sysmaint-design.md 硬约束 2）
  sysmaintMetrics: true,
  sysmaintProcess: false,
  sysmaintStartup: false,
  sysmaintUninstall: false,
  sysmaintRegistry: false,
  sysmaintSlim: false,

  aiExplain: false,
  aiProvider: "ollama",
  aiEndpoint: "http://127.0.0.1:11434",
  aiModel: "",
  aiTimeoutMs: 5000,
  aiBatchSize: 20,

  refCheckEnabled: true,
  refCheckScope: "project",
  refCheckBudgetMs: 2000,
  productionGlobs: [],
  backupLedgerPath: "~/.cachepal/backup-ledger.json",
  cloudSyncProtected: true,
  userDirsProtected: true,
  allowUserDirsCleanup: false,
  customProtectedNames: [],
  customProtectedExts: [],
  linuxTrashBackend: "auto",

  perfGate: true,
  gateMinFreeGBScan: 5,
  gateMinFreeGBClean: 2,
  gateMaxLoad: 4.0,
  gateMinMemGB: 1.0,
  gateBatchSize: 50,
  gateCheckIntervalMs: 1000,

  autoCleanTime: "03:00",
  autoCleanRiskMax: "safe",
  autoCleanRequireIdle: true,

  policyMaxItems: 0,
  policyMaxBytesMB: 0,
  policyMaxSensitive: 0,
};

/** 启动时读取磁盘容量：不触发扫描，只取系统卷 total/free。 */
export async function fetchDisk(): Promise<{ label: string; totalBytes: number; freeBytes: number; reclaimableBytes: number }> {
  return (await TaskService.Disk()) as unknown as {
    label: string;
    totalBytes: number;
    freeBytes: number;
    reclaimableBytes: number;
  };
}

/** Load settings from the Go SettingsService (falls back to defaults). */
export async function loadSettings(): Promise<Settings> {
  return (await SettingsService.LoadSettings()) as unknown as Settings;
}

/** Persist settings via the Go SettingsService. */
export async function saveSettings(settings: Settings): Promise<void> {
  await SettingsService.SaveSettings(settings as never);
}

/** 用系统文件管理器打开目录；返回空串表示成功，否则为错误信息。 */
export async function openPath(path: string): Promise<string> {
  return (await SettingsService.OpenPath(path)) as unknown as string;
}

/* ── 技能管理（SkillsService）───────────────────────────────────────────────── */

import {
  SkillsService,
} from "../../bindings/github.com/HanoCode/CachePal/internal/services";
import type {
  SkillsList,
  SkillTrashResult,
} from "./types";

/** 扫描技能目录，返回清单（skillsManagement 关闭时为空清单）。 */
export async function fetchSkills(): Promise<SkillsList> {
  const dto = (await SkillsService.List()) as unknown as SkillsList;
  // Go omits empty slices (omitempty), so `issues` may be absent on most skills.
  // Normalize here: SkillRow iterates it directly and a null would white-screen.
  return {
    ...dto,
    dirs: dto.dirs ?? [],
    skills: (dto.skills ?? []).map((s) => ({ ...s, issues: s.issues ?? [] })),
  };
}

/** 把勾选的技能移入系统回收站；只接受已识别条目的绝对路径。 */
export async function trashSkills(paths: string[]): Promise<SkillTrashResult> {
  const dto = (await SkillsService.Trash(paths)) as unknown as SkillTrashResult;
  return { ...dto, items: dto.items ?? [] };
}

/** 从回收站还原一次技能移除。 */
export async function undoSkillTrash(taskId: string): Promise<boolean> {
  return SkillsService.Undo(taskId) as unknown as Promise<boolean>;
}

/** macOS 完全磁盘访问权限状态（其他平台恒为 granted）。 */
export interface FdaStatus {
  status: number;
  granted: boolean;
  detail: string;
  isMacOS: boolean;
  categories: { id: string; needsFDA: boolean; available: boolean; reason: string }[];
}

export async function fetchFdaStatus(): Promise<FdaStatus> {
  const dto = (await SettingsService.FDAStatus()) as unknown as FdaStatus;
  return { ...dto, categories: dto.categories ?? [] };
}

/** 打开 macOS 设置 → 隐私 → 完全磁盘访问。 */
export async function openPrivacySettings(): Promise<string> {
  return (await SettingsService.OpenPrivacySettings()) as unknown as string;
}

/** 会话归档预览（只读）：列出保留策略判定将归档的会话。 */
export async function fetchArchivePreview() {
  return TaskService.ArchivePreview();
}

/** 归档指定会话到冷目录（只复制+校验，原件删除仍走 Clean 管线）。 */
export async function archiveSessions(paths: string[]) {
  return TaskService.ArchiveSessions(paths);
}

/** 扫描趋势：7/30 天增长榜 + APFS 本地快照提示（只读，默认关）。 */
export async function fetchScanTrend() {
  return TaskService.ScanTrend();
}

/** 卸载残留清单（默认关、只列不清、全部默认不勾）。 */
export async function fetchResidues() {
  return TaskService.ListResidues();
}

/** 清理前复查残留项是否已被重装；true 表示必须中止。 */
export async function residueReinstallGuard(paths: string[]) {
  return TaskService.ResidueReinstallGuard(paths) as unknown as Promise<boolean>;
}

/** 崩溃恢复：列出上次中断、尚未确认恢复的清理（只读）。 */
export async function fetchPendingCleans() {
  return (await TaskService.PendingCleans()) ?? [];
}

/** 崩溃恢复：撤销中断清理中已移入回收站的项，返回恢复汇总。 */
export async function recoverPendingCleans() {
  return TaskService.RecoverPending();
}

/** 进程与端口诊断（只读）：僵尸进程 + 开发端口占用。 */
export async function fetchProcessDiagnostics() {
  return TaskService.ProcessDiagnostics();
}

/** 终止占用白名单端口的进程；confirm 必须为 true（前端二次确认）。 */
export async function terminatePortProcess(pid: number, port: number, confirm: boolean) {
  return TaskService.TerminatePortProcess(pid, port, confirm);
}

/** 系统项提权执行：只传 ruleID，后端查规则库白名单；confirm 必须为 true。 */
export async function runElevatedGuide(ruleId: string, confirm: boolean) {
  return TaskService.RunElevatedGuide(ruleId, confirm);
}
