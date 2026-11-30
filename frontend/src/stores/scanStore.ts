import { t } from "@/lib/i18n";
import { create } from "zustand";
import { Events } from "@wailsio/runtime";
import type { AgentStats, DiskInfo, ScanState, ScanSummary } from "@/services/types";
import { fetchAgents, fetchDisk, fetchLastScan, fetchScanSummary } from "@/services/api";

/**
 * Mirrors the backend task state machine (§6). The backend TaskService is the
 * single source of truth; this store only reflects it. Scan progress comes from
 * REAL per-rule events (task:scan:progress) emitted as each measurement
 * finishes — not a fake timer.
 */

export interface ScanProgress {
  current: string;
  done: number;
  total: number;
}

interface ScanStore {
  state: ScanState;
  summary: ScanSummary | null;
  /** 启动时独立拉取的磁盘容量，不依赖全量扫描。 */
  headerDisk: DiskInfo | null;
  agents: AgentStats[] | null;
  progress: ScanProgress | null;
  /** 本次扫描开始的时间戳（毫秒），用于计算已用时间与剩余时间。 */
  startedAt: number | null;
  /** True while the initial scan promise is in flight. */
  error: string | null;
  /** 用户收起进度面板后为 true：扫描继续，但结果页面保持可见。 */
  background: boolean;

  startScan: () => Promise<void>;
  /** 启动时读取持久化结果并回填；扫描中/已有结果时不覆盖。 */
  loadLastScan: () => Promise<void>;
  loadDisk: () => Promise<void>;
  loadAgents: () => Promise<void>;
  setBackground: (v: boolean) => void;
  clearError: () => void;
}

let subscribed = false;

export const useScanStore = create<ScanStore>((set, get) => ({
  state: "idle",
  summary: null,
  headerDisk: null,
  agents: null,
  progress: null,
  startedAt: null,
  error: null,
  background: false,

  /** 启动恢复上次结果；若扫描已开始或已有结果则跳过，避免覆盖新数据。 */
  loadLastScan: async () => {
    if (get().state !== "idle" || get().summary) return;
    try {
      const saved = await fetchLastScan();
      if (saved && get().state === "idle" && !get().summary) {
        set({ summary: saved, state: "done", progress: null });
      }
    } catch {
      // 文件缺失/损坏时保持空态，不影响本次启动。
    }
  },

  /** 启动即取系统卷容量；失败时保留 null，顶栏卡片显示占位。 */
  loadDisk: async () => {
    try {
      set({ headerDisk: await fetchDisk() });
    } catch {
      // leave null; the chip shows the placeholder state
    }
  },

  startScan: async () => {
    // Subscribe once to the backend's real streaming events.
    if (!subscribed) {
      subscribed = true;
      Events.On("task:scan:progress", (e: any) => {
        // Wails3 may deliver the payload as e.data, or wrapped in a 1-element
        // array depending on the channel; unwrap defensively.
        const raw = e?.data ?? e;
        const d = Array.isArray(raw) ? raw[0] : raw;
        if (!d || typeof d.current !== "string") return;
        set({ progress: { current: d.current, done: d.done ?? 0, total: d.total ?? 0 } });
      });
      // Backend emits task:error on failed scans (including background/protocol
      // scans with no awaiting promise). Surface the message instead of swallowing it.
      Events.On("task:error", (e: any) => {
        const raw = e?.data ?? e;
        const d = Array.isArray(raw) ? raw[0] : raw;
        const msg = typeof d === "string" ? d : d?.message;
        if (msg) set({ error: msg });
      });
    }

    set({ state: "scanning", error: null, background: false, startedAt: Date.now(), progress: { current: t("准备中…"), done: 0, total: 0 } });
    try {
      // The summary and the agents breakdown come from the SAME scan; fetch
      // them in parallel so a slow/failing agents call can't leave the UI
      // stuck at "100% scanned" with no data (the reported bug).
      const [summary, agents] = await Promise.all([
        fetchScanSummary(),
        fetchAgents().catch(() => null),
      ]);
      if (!summary || summary.sources.length === 0) {
        // A failed scan now rejects above, so reaching here means a real,
        // successful scan that simply found no cache — show the honest empty state.
        set({ summary, agents, error: null, background: false, state: "done", progress: null });
        return;
      }
      set({ summary, agents, error: null, background: false, state: "done", progress: null });
    } catch (e) {
      // Go Scan now returns an error on failure, so a rejected promise means the
      // scan did not complete. Clear summary so Dashboard renders the error state
      // (its error box lives in the `!summary` branch) instead of stale/empty results.
      set({
        error: e instanceof Error ? e.message : t("扫描失败"),
        state: "idle",
        summary: null,
        progress: null,
        background: false,
      });
    }
  },

  loadAgents: async () => {
    if (useScanStore.getState().agents) return;
    try {
      set({ agents: await fetchAgents() });
    } catch {
      // leave agents null; the view shows an empty state
    }
  },

  setBackground: (v) => set({ background: v }),
  clearError: () => set({ error: null }),
}));
