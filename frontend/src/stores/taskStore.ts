import { create } from "zustand";
import { Events } from "@wailsio/runtime";
import { cleanItems, undoClean } from "@/services/api";

/**
 * Cleaning task state (§6). Progress comes from REAL backend events:
 * task:clean:start / task:clean:item (a tick fires BEFORE each item executes,
 * with the item's name and done/total) / task:clean:done. On success the store
 * exposes the run's undo token so the UI can offer a post-hoc "撤销" (Apple
 * Agency/Forgiveness) — every cleaned path went to the OS trash, so undo is real.
 */

export type CleanItemState = "pending" | "cleaning" | "deleted" | "skipped" | "failed";

export interface CleanProgressItem {
  ruleId: string;
  name: string;
  state: CleanItemState;
}

interface TaskStore {
  phase: "idle" | "cleaning" | "done";
  /** Ordered items with their live per-item state for the progress panel. */
  items: CleanProgressItem[];
  currentLabel: string;
  processed: number;
  total: number;
  /** Result of the last clean: bytes freed + the undo token. */
  lastResult: { reclaimed: number; taskId: string | null } | null;
  undoing: boolean;

  /** Begin a clean run: build the pending item list, then call the backend. */
  runClean: (
    ids: { id: string; name: string }[],
    confirmMeasureOnly?: boolean,
  ) => Promise<number>;
  /** Mark an item's terminal state (called from event handler). */
  setItemState: (ruleId: string, state: CleanItemState) => void;
  undoLast: () => Promise<boolean>;
  reset: () => void;
}

let subscribed = false;

export const useTaskStore = create<TaskStore>((set, get) => ({
  phase: "idle",
  items: [],
  currentLabel: "",
  processed: 0,
  total: 0,
  lastResult: null,
  undoing: false,

  runClean: async (ids, confirmMeasureOnly = false) => {
    if (ids.length === 0) return 0;

    // Subscribe once — the backend emits ticks BEFORE each item runs.
    if (!subscribed) {
      subscribed = true;
      // Wails3 may deliver the payload as e.data or wrapped in a 1-element
      // array; unwrap defensively so labels/counters never go undefined.
      const unwrap = (e: any) => {
        const raw = e?.data ?? e;
        return Array.isArray(raw) ? raw[0] : raw;
      };
      Events.On("task:clean:start", (e: any) => {
        const d = unwrap(e);
        if (!d || typeof d.current !== "string") return;
        const st = get();
        set({
          currentLabel: d.current,
          processed: d.done ?? 0,
          // Seed pending states for items not yet terminal.
          items: st.items.map((it) =>
            it.state === "pending" && it.name === d.current ? { ...it, state: "cleaning" } : it,
          ),
        });
      });
      Events.On("task:clean:item", (e: any) => {
        const d = unwrap(e);
        if (!d || typeof d.current !== "string") return;
        const st = get();
        // A tick means the PREVIOUS item finished; mark the new one cleaning.
        set({
          currentLabel: d.current,
          processed: d.done ?? 0,
          items: st.items.map((it) => {
            if (it.name === d.current && it.state === "pending") return { ...it, state: "cleaning" };
            if (it.name === d.current && it.state === "cleaning") return it;
            return it;
          }),
        });
      });
    }

    set({
      phase: "cleaning",
      items: ids.map((x) => ({ ruleId: x.id, name: x.name, state: "pending" as const })),
      total: ids.length,
      processed: 0,
      currentLabel: ids[0]?.name ?? "",
      lastResult: null,
    });

    const res = await cleanItems(ids.map((x) => x.id), confirmMeasureOnly);
    const reclaimed = res?.reclaimed ?? 0;
    set({
      phase: "done",
      processed: ids.length,
      lastResult: { reclaimed, taskId: res?.taskId ?? null },
    });
    return reclaimed;
  },

  setItemState: (ruleId, state) =>
    set((s) => ({
      items: s.items.map((it) => (it.ruleId === ruleId ? { ...it, state } : it)),
    })),

  undoLast: async () => {
    const taskId = get().lastResult?.taskId;
    if (!taskId) return false;
    set({ undoing: true });
    const ok = await undoClean(taskId);
    set({ undoing: false, lastResult: ok ? null : get().lastResult, phase: "idle" });
    return ok;
  },

  reset: () =>
    set({
      phase: "idle",
      items: [],
      currentLabel: "",
      processed: 0,
      total: 0,
      lastResult: null,
      undoing: false,
    }),
}));
