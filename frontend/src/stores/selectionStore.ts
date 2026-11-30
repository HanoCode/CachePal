import { create } from "zustand";
import type { Regenerability } from "@/services/types";
import { CHILD_KEY_SEP } from "@/lib/selectionKeys";

/**
 * 选择状态。键有两种：
 * - 规则 ID：整条规则一起清理；
 * - 子项键（规则 ID + 分隔符 + 路径）：只清理该路径下的一层子项。
 *
 * 整条规则与其子项键互斥：整条选中时不保留子项键；子项全部选中时自动合并为整条。
 * 选择会持久化到 localStorage，下次打开保留。
 */

const STORAGE_KEY = "cachepal.selection.v1";

/** 从 localStorage 读取上次的选择；数据损坏时回退为空。 */
function loadSelected(): Set<string> {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return new Set<string>();
    const arr: unknown = JSON.parse(raw);
    if (!Array.isArray(arr)) return new Set<string>();
    return new Set(arr.filter((x): x is string => typeof x === "string"));
  } catch {
    return new Set<string>();
  }
}

/** 写入 localStorage；存储不可用时忽略，选择仍在内存中生效。 */
function persist(selected: Set<string>) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(Array.from(selected)));
  } catch {
    // 忽略写入失败
  }
}

interface SelectionStore {
  selected: Set<string>;
  toggle: (id: string) => void;
  selectMany: (ids: string[]) => void;
  deselectMany: (ids: string[]) => void;
  selectRegenerable: (items: { id: string; regenerability: Regenerability }[]) => void;
  /** 设置整条规则的勾选，并清除它的子项键。 */
  setRuleChecked: (ruleId: string, checked: boolean) => void;
  /**
   * 设置一个子项的勾选。siblingKeys 为该规则下当前列出的全部子项键。
   * - 若整条规则已选中，取消其中一个子项时，先把其余子项展开为子项键；
   * - 若所有子项都被选中，则自动合并为整条规则。
   */
  setChildChecked: (ruleId: string, siblingKeys: string[], key: string, checked: boolean) => void;
  clear: () => void;
}

/** 删除某规则下所有子项键。 */
function dropChildKeys(set: Set<string>, ruleId: string) {
  const prefix = ruleId + CHILD_KEY_SEP;
  for (const k of Array.from(set)) {
    if (k.startsWith(prefix)) set.delete(k);
  }
}

export const useSelectionStore = create<SelectionStore>((set) => ({
  selected: loadSelected(),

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
      ids.forEach((id) => {
        dropChildKeys(next, id);
        next.add(id);
      });
      return { selected: next };
    }),

  deselectMany: (ids) =>
    set((s) => {
      const next = new Set(s.selected);
      ids.forEach((id) => {
        next.delete(id);
        dropChildKeys(next, id);
      });
      return { selected: next };
    }),

  selectRegenerable: (items) =>
    set(() => {
      const next = new Set<string>();
      items
        .filter((i) => i.regenerability === "regenerable")
        .forEach((i) => next.add(i.id));
      return { selected: next };
    }),

  setRuleChecked: (ruleId, checked) =>
    set((s) => {
      const next = new Set(s.selected);
      dropChildKeys(next, ruleId);
      if (checked) next.add(ruleId);
      else next.delete(ruleId);
      return { selected: next };
    }),

  setChildChecked: (ruleId, siblingKeys, key, checked) =>
    set((s) => {
      const next = new Set(s.selected);
      if (next.has(ruleId)) {
        // 整条已选：只有取消子项时才需要拆开，其余子项保持选中。
        if (checked) return { selected: next };
        next.delete(ruleId);
        siblingKeys.forEach((k) => next.add(k));
      }
      if (checked) next.add(key);
      else next.delete(key);
      // 子项全部选中 -> 合并为整条规则，与整条互斥的约定保持一致。
      if (siblingKeys.length > 0 && siblingKeys.every((k) => next.has(k))) {
        dropChildKeys(next, ruleId);
        next.add(ruleId);
      }
      return { selected: next };
    }),

  clear: () => set({ selected: new Set<string>() }),
}));

// 每次选择变化都写入 localStorage，使选择跨启动保留。
useSelectionStore.subscribe((s) => persist(s.selected));
