import { Package } from "lucide-react";
import type { CacheSource } from "@/services/types";
import { TriStateCheckbox } from "@/components/TriStateCheckbox";
import { SizeText } from "@/components/SizeText";
import { RegenerabilityPill } from "@/components/pills";
import { getVendorLogo } from "@/lib/vendors";
import { isChildKey, ruleIdOfKey } from "@/lib/selectionKeys";

/** 勾选三态：全部选中、部分选中、未选中。 */
export type CheckState = "all" | "partial" | "none";

/**
 * 单条规则的勾选态。
 * - 整条规则在选择集合中 -> all；
 * - 只有其下的子项键 -> partial；
 * - 否则 -> none。
 */
export function ruleCheckState(ruleId: string, selected: Set<string>): CheckState {
  if (selected.has(ruleId)) return "all";
  const touched = Array.from(selected).some((k) => isChildKey(k) && ruleIdOfKey(k) === ruleId);
  return touched ? "partial" : "none";
}

/** 卡片勾选态：只统计可选项，全部可选项都是 all 才是 all。 */
export function sourceCheckState(source: CacheSource, selected: Set<string>): CheckState {
  const ids = source.items.filter((i) => i.selectable !== false).map((i) => i.id);
  if (ids.length === 0) return "none";
  const states = ids.map((id) => ruleCheckState(id, selected));
  if (states.every((s) => s === "all")) return "all";
  return states.some((s) => s !== "none") ? "partial" : "none";
}

/** 卡片下所有项的合计大小。 */
export function sourceBytes(source: CacheSource): number {
  return source.items.reduce((a, i) => a + i.bytes, 0);
}

/** 汇总页上的一张来源卡片：logo、名称、大小与三态勾选。 */
export function SourceCard({
  source,
  state,
  onToggle,
  onOpen,
  defaultChecked,
}: {
  source: CacheSource;
  state: CheckState;
  onToggle: () => void;
  onOpen: () => void;
  defaultChecked?: boolean;
}) {
  const logo = getVendorLogo(source.vendor);
  // 使用 defaultChecked 覆盖原始的 DefaultSelected，但受 selectable 限制
  const effectiveDefault = defaultChecked !== undefined ? defaultChecked : state === "all";
  return (
    <div className="card flex flex-col gap-3 p-4">
      <div className="flex items-start justify-between gap-2">
        <TriStateCheckbox
          checked={effectiveDefault}
          indeterminate={state === "partial"}
          onChange={onToggle}
          label={`选择 ${source.name}`}
        />
        <RegenerabilityPill value={source.worstRegenerability} />
      </div>
      <button type="button" onClick={onOpen} className="focus-ring flex min-w-0 flex-col items-start gap-3 text-left">
        <span className="flex h-10 w-10 items-center justify-center rounded-xl bg-surface-2">
          {logo ? (
            <img src={logo} alt="" className="h-6 w-6 object-contain" />
          ) : (
            <Package size={20} className="text-text-secondary" />
          )}
        </span>
        <span className="w-full truncate text-md font-semibold">{source.name}</span>
      </button>
      <div className="flex items-center justify-between text-xs text-text-muted">
        <span>{source.items.length} 项</span>
        <SizeText bytes={sourceBytes(source)} />
      </div>
    </div>
  );
}
