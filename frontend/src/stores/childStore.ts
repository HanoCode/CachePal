import { create } from "zustand";
import type { ChildEntry } from "@/services/api";
import { CHILD_KEY_SEP } from "@/lib/selectionKeys";

/**
 * 子项列表缓存。
 * - dirLists：按「规则 ID + 分隔符 + 目录路径」保存每层列出的直接子项，
 *   明细页逐级下钻时读取；根目录的 dirPath 为空串。
 * - kids：按规则 ID 汇总所有已列出层的子项（扁平、按 key 去重），
 *   清单抽屉据此计算子项的名称与大小。
 * 新扫描后后端会作废子项快照，前端通过 clear 同步清空。
 */
interface ChildStore {
  dirLists: Record<string, ChildEntry[]>;
  kids: Record<string, ChildEntry[]>;
  setKids: (ruleId: string, list: ChildEntry[]) => void;
  setDirKids: (ruleId: string, dirPath: string, list: ChildEntry[]) => void;
  clear: () => void;
}

/** 每层列表的缓存键，与选择键共用分隔符但不冲突（根目录 dirPath 为空）。 */
export function dirCacheKey(ruleId: string, dirPath: string): string {
  return ruleId + CHILD_KEY_SEP + dirPath;
}

/** 由所有层列表重建某规则的扁平去重列表。 */
function flatten(dirLists: Record<string, ChildEntry[]>, ruleId: string): ChildEntry[] {
  const prefix = ruleId + CHILD_KEY_SEP;
  const byKey = new Map<string, ChildEntry>();
  for (const [cacheKey, list] of Object.entries(dirLists)) {
    if (!cacheKey.startsWith(prefix)) continue;
    for (const c of list) byKey.set(c.key, c);
  }
  return Array.from(byKey.values());
}

export const useChildStore = create<ChildStore>((set) => ({
  dirLists: {},
  kids: {},
  // 兼容旧调用（仅列出根目录）：同时写入根层列表。
  setKids: (ruleId, list) =>
    set((s) => {
      const dirLists = { ...s.dirLists, [dirCacheKey(ruleId, "")]: list };
      return { dirLists, kids: { ...s.kids, [ruleId]: flatten(dirLists, ruleId) } };
    }),
  setDirKids: (ruleId, dirPath, list) =>
    set((s) => {
      const dirLists = { ...s.dirLists, [dirCacheKey(ruleId, dirPath)]: list };
      return { dirLists, kids: { ...s.kids, [ruleId]: flatten(dirLists, ruleId) } };
    }),
  clear: () => set({ dirLists: {}, kids: {} }),
}));
