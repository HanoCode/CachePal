import { create } from "zustand";
import type { ScanState, ScanSummary } from "@/services/types";
import { fetchScanSummary } from "@/services/api";

/**
 * Mirrors the backend task state machine (§6). The backend TaskService is the
 * single source of truth; this store only reflects it. `scanning | preview |
 * done` map to the backend lifecycle; `cleaning` lives in taskStore.
 */
interface ScanStore {
  state: ScanState;
  summary: ScanSummary | null;
  error: string | null;

  startScan: () => Promise<void>;
}

export const useScanStore = create<ScanStore>((set) => ({
  state: "idle",
  summary: null,
  error: null,

  startScan: async () => {
    set({ state: "scanning", error: null });
    try {
      const summary = await fetchScanSummary();
      set({ summary, state: "done" });
    } catch (e) {
      set({ error: e instanceof Error ? e.message : "扫描失败", state: "idle" });
    }
  },
}));
