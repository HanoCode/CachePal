import { create } from "zustand";
import { Events } from "@wailsio/runtime";
import type { AgentStats, ScanState, ScanSummary } from "@/services/types";
import { fetchAgents, fetchScanSummary } from "@/services/api";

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
  agents: AgentStats[] | null;
  progress: ScanProgress | null;
  /** True while the initial scan promise is in flight. */
  error: string | null;

  startScan: () => Promise<void>;
  loadAgents: () => Promise<void>;
}

let subscribed = false;

export const useScanStore = create<ScanStore>((set) => ({
  state: "idle",
  summary: null,
  agents: null,
  progress: null,
  error: null,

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
    }

    set({ state: "scanning", error: null, progress: { current: "准备中…", done: 0, total: 0 } });
    try {
      // The summary and the agents breakdown come from the SAME scan; fetch
      // them in parallel so a slow/failing agents call can't leave the UI
      // stuck at "100% scanned" with no data (the reported bug).
      const [summary, agents] = await Promise.all([
        fetchScanSummary(),
        fetchAgents().catch(() => null),
      ]);
      if (!summary || summary.sources.length === 0) {
        // Backend returned an empty plan — show the honest empty state.
        set({ summary, agents, state: "done", progress: null });
        return;
      }
      set({ summary, agents, state: "done", progress: null });
    } catch (e) {
      set({ error: e instanceof Error ? e.message : "扫描失败", state: "idle", progress: null });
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
}));
