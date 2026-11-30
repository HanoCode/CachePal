import { create } from "zustand";
import type { ChildEntry } from "@/services/api";

/**
 * 子项列表缓存：按规则 ID 保存最近一次列出的文件/文件夹。
 * 明细页展开时写入；清单抽屉据此计算子项的名称与大小。
 * 新扫描后后端会作废子项快照，前端通过 clear 同步清空。
 */
interface ChildStore {
  kids: Record<string, ChildEntry[]>;
  setKids: (ruleId: string, list: ChildEntry[]) => void;
  clear: () => void;
}

export const useChildStore = create<ChildStore>((set) => ({
  kids: {},
  setKids: (ruleId, list) => set((s) => ({ kids: { ...s.kids, [ruleId]: list } })),
  clear: () => set({ kids: {} }),
}));
