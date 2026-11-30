import { create } from "zustand";
import { cleanItems } from "@/services/api";

/**
 * Cleaning task state (§6). During `cleaning` the bottom bar becomes a progress
 * bar + current item + cancel, and the window must not close.
 */
interface TaskStore {
  phase: "idle" | "cleaning" | "done";
  currentLabel: string;
  processed: number;
  total: number;

  runClean: (itemIds: string[], labelFor: (id: string) => string) => Promise<void>;
  reset: () => void;
}

export const useTaskStore = create<TaskStore>((set) => ({
  phase: "idle",
  currentLabel: "",
  processed: 0,
  total: 0,

  runClean: async (itemIds, labelFor) => {
    if (itemIds.length === 0) return;
    set({ phase: "cleaning", total: itemIds.length, processed: 0, currentLabel: labelFor(itemIds[0]) });
    // Mock progressive progress; the real impl subscribes to per-task events.
    for (let i = 0; i < itemIds.length; i++) {
      set({ processed: i, currentLabel: labelFor(itemIds[i]) });
      await cleanItems([itemIds[i]]);
    }
    set({ phase: "done", processed: itemIds.length });
  },

  reset: () => set({ phase: "idle", currentLabel: "", processed: 0, total: 0 }),
}));
