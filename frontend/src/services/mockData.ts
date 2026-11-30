import type {
  AgentStats,
  CacheSource,
  CleanRecord,
  Regenerability,
  ScanSummary,
} from "./types";

/**
 * Mock scan data so the trunk (Dashboard → CategoryScan → bottom bar → confirm
 * drawer) is fully wired end-to-end before the Go TaskService exists. The real
 * service will replace `fetchScanSummary` behind the same interface (§8).
 */

function worst(items: { regenerability: Regenerability }[]): Regenerability {
  const rank: Record<Regenerability, number> = {
    regenerable: 0,
    redownload: 1,
    destructive: 2,
  };
  return items.reduce<Regenerability>(
    (worst, it) => (rank[it.regenerability] > rank[worst] ? it.regenerability : worst),
    "regenerable",
  );
}

type SourceDraft = Omit<CacheSource, "worstRegenerability">;

const drafts: SourceDraft[] = ([
  {
    id: "claude-code",
    name: "Claude Code",
    icon: "Bot",
    category: "agents",
    items: [
      {
        id: "claude-cache",
        path: "~/.claude/cache",
        displayName: "缓存",
        bytes: 1_287_000_000,
        fileCount: 342,
        lastUsedDaysAgo: 3,
        kind: "cache",
        regenerability: "regenerable",
        deleteEffect: "删除后下次启动会按需重建缓存，不影响会话历史。",
      },
      {
        id: "claude-projects",
        path: "~/.claude/projects/*.jsonl",
        displayName: "会话历史",
        bytes: 340_000_000,
        fileCount: 128,
        lastUsedDaysAgo: 12,
        kind: "session",
        regenerability: "destructive",
        deleteEffect: "永久删除本地会话记录，不可恢复。仅在你确认不再需要这些对话时勾选。",
      },
    ],
  },
  {
    id: "cursor",
    name: "Cursor",
    icon: "SquareTerminal",
    category: "agents",
    items: [
      {
        id: "cursor-cache",
        path: "~/Library/Application Support/Cursor/Cache",
        displayName: "缓存",
        bytes: 820_000_000,
        fileCount: 1104,
        lastUsedDaysAgo: 0,
        kind: "cache",
        regenerability: "regenerable",
        deleteEffect: "删除后 Cursor 会在下次使用时重建缓存。",
      },
      {
        id: "cursor-models",
        path: "~/Library/Application Support/Cursor/models",
        displayName: "本地模型",
        bytes: 2_000_000_000,
        fileCount: 6,
        lastUsedDaysAgo: 0,
        kind: "model",
        regenerability: "redownload",
        deleteEffect: "删除后需要重新下载模型文件，会消耗流量与时间。",
      },
    ],
  },
  {
    id: "codex-cli",
    name: "Codex CLI",
    icon: "Bot",
    category: "agents",
    items: [
      {
        id: "codex-models",
        path: "~/.codex/models",
        displayName: "模型缓存",
        bytes: 2_100_000_000,
        fileCount: 18,
        lastUsedDaysAgo: 12,
        kind: "model",
        regenerability: "redownload",
        deleteEffect: "删除后首次调用会重新下载模型，需要网络。",
      },
    ],
  },
  {
    id: "npm",
    name: "npm",
    icon: "Package",
    category: "devtools",
    items: [
      {
        id: "npm-cache",
        path: "~/.npm/_cacache",
        displayName: "包缓存",
        bytes: 1_450_000_000,
        fileCount: 8210,
        lastUsedDaysAgo: 1,
        kind: "cache",
        regenerability: "regenerable",
        deleteEffect: "执行 npm cache clean --force。之后首次安装会重新下载依赖。",
      },
    ],
  },
  {
    id: "go-build",
    name: "Go 构建缓存",
    icon: "Package",
    category: "devtools",
    items: [
      {
        id: "go-build-cache",
        path: "~/Library/Caches/go-build",
        displayName: "构建缓存",
        bytes: 3_900_000_000,
        fileCount: 15420,
        lastUsedDaysAgo: 0,
        kind: "cache",
        regenerability: "regenerable",
        deleteEffect: "执行 go clean -cache。下次构建会重新编译，首次变慢。",
      },
    ],
  },
  {
    id: "chromium",
    name: "Chromium 内核浏览器",
    icon: "Globe",
    category: "browser",
    items: [
      {
        id: "chromium-cache",
        path: "~/Library/Caches/Chromium",
        displayName: "页面缓存",
        bytes: 310_000_000,
        fileCount: 2231,
        lastUsedDaysAgo: 0,
        kind: "cache",
        regenerability: "regenerable",
        deleteEffect: "清理后首次访问网站会略慢，不影响密码与书签。",
      },
    ],
  },
]);

export const mockSources: CacheSource[] = drafts.map((s) => ({
  ...s,
  worstRegenerability: worst(s.items),
}));

const reclaimable = mockSources.reduce(
  (sum, s) =>
    sum +
    s.items
      .filter((i) => i.regenerability !== "destructive")
      .reduce((a, i) => a + i.bytes, 0),
  0,
);

/* ── Agents view mock (§5.2) — derived from sources so numbers stay consistent ── */

function sumKind(s: CacheSource, kind: string): number | null {
  const total = s.items.filter((i) => i.kind === kind).reduce((a, i) => a + i.bytes, 0);
  return total > 0 ? total : null;
}

export const mockAgents: AgentStats[] = mockSources
  .filter((s) => s.category === "agents")
  .map((s) => ({
    id: s.id,
    name: s.name,
    icon: s.icon,
    sessionBytes: sumKind(s, "session"),
    cacheBytes: sumKind(s, "cache"),
    modelBytes: sumKind(s, "model"),
    lastActiveDaysAgo: Math.min(
      ...s.items.map((i) => i.lastUsedDaysAgo ?? Number.MAX_SAFE_INTEGER),
    ),
    worstRegenerability: s.worstRegenerability,
  }));

/* ── History view mock (§5.2) ─────────────────────────────────────────────────── */

export const mockHistory: CleanRecord[] = [
  {
    id: "h1",
    startedAt: new Date(Date.now() - 26 * 3600_000).toISOString(),
    sources: ["npm", "Go 构建缓存"],
    reclaimedBytes: 5_350_000_000,
    deletedCount: 6,
    skippedCount: 1,
    failedCount: 0,
    method: "trash",
    results: [
      { label: "npm 包缓存", status: "deleted", note: "执行 npm cache clean --force" },
      { label: "Go 构建缓存", status: "deleted" },
      { label: "Cursor 本地模型", status: "skipped", note: "文件正在使用" },
    ],
  },
  {
    id: "h2",
    startedAt: new Date(Date.now() - 3 * 24 * 3600_000).toISOString(),
    sources: ["Chromium 内核浏览器"],
    reclaimedBytes: 310_000_000,
    deletedCount: 1,
    skippedCount: 0,
    failedCount: 1,
    method: "trash",
    results: [
      { label: "页面缓存", status: "deleted" },
      { label: "Service Worker 缓存", status: "failed", note: "权限不足" },
    ],
  },
  {
    id: "h3",
    startedAt: new Date(Date.now() - 9 * 24 * 3600_000).toISOString(),
    sources: ["Cursor"],
    reclaimedBytes: 820_000_000,
    deletedCount: 1,
    skippedCount: 0,
    failedCount: 0,
    method: "permanent",
    results: [{ label: "Cursor 缓存", status: "deleted" }],
  },
  {
    id: "h4",
    startedAt: new Date(Date.now() - 21 * 24 * 3600_000).toISOString(),
    sources: ["npm", "Cursor", "Go 构建缓存"],
    reclaimedBytes: 6_170_000_000,
    deletedCount: 8,
    skippedCount: 2,
    failedCount: 0,
    method: "trash",
    results: [
      { label: "npm 包缓存", status: "deleted" },
      { label: "Cursor 缓存", status: "deleted" },
      { label: "Go 构建缓存", status: "deleted" },
      { label: "Cursor 本地模型", status: "skipped", note: "需重新下载，已跳过" },
    ],
  },
];

/* ── Scan summary — depends on sources + history, so defined last ─────────────── */

export const mockSummary: ScanSummary = {
  disk: {
    label: "Macintosh HD",
    totalBytes: 1_000_000_000_000,
    freeBytes: 482_000_000_000,
    reclaimableBytes: reclaimable,
  },
  sources: mockSources,
  reclaimableBytes: reclaimable,
  scannedAt: new Date().toISOString(),
  history: mockHistory,
};
