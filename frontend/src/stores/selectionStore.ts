import { create } from "zustand";
import type { Regenerability } from "@/services/types";

/**
 * Selection is a plain Set<itemId>. DESIGN.md §3.1: NOTHING is pre-selected —
 * the user (or the explicit "select regenerable" action) opts in.
 */
interface SelectionStore {
  selected: Set<string>;
  toggle: (id: string) => void;
  selectMany: (ids: string[]) => void;
  deselectMany: (ids: string[]) => void;
  selectRegenerable: (
    items: { id: string; regenerability: Regenerability }[],
  ) => void;
  clear: () => void;
}

export const useSelectionStore = create<SelectionStore>((set) => ({
  selected: new Set<string>(),

  toggle: (id) =>
    set((s) => {
      const next = new Set(s.selected);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return { selected: next };
    }),

  selectMany: (ids) =>
    set((s) => {
      const next = new Set(s.selected);
      ids.forEach((id) => next.add(id));
      return { selected: next };
    }),

  deselectMany: (ids) =>
    set((s) => {
      const next = new Set(s.selected);
      ids.forEach((id) => next.delete(id));
      return { selected: next };
    }),

  selectRegenerable: (items) =>
    set(() => ({
      selected: new Set(
        items.filter((i) => i.regenerability === "regenerable").map((i) => i.id),
      ),
    })),

  clear: () => set({ selected: new Set() }),
}));
