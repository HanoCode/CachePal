import { useMemo, useState } from "react";
import { ChevronDown, ChevronRight, Filter, LayoutGrid, Settings2, Sparkles } from "lucide-react";
import type { CacheSource, SourceCategory } from "@/services/types";
import { useScanStore } from "@/stores/scanStore";
import { useSelectionStore } from "@/stores/selectionStore";
import { SizeText } from "@/components/SizeText";
import { SourceCard, sourceBytes, sourceCheckState } from "@/components/SourceCard";
import { CATEGORY_META, categoryLabel, vendorLabel } from "@/lib/vendors";
import { ItemKind } from "@/services/types";
import { EmptyState } from "@/components/EmptyState";
import { HubScanningState } from "@/components/HubScanningState";
import { useT } from "@/lib/i18n";

/** 排序方式。 */
type SortKey = "size" | "name" | "regen";

const SORTS: { key: SortKey; label: string }[] = [
  { key: "size", label: "按大小" },
  { key: "name", label: "按名称" },
  { key: "regen", label: "按风险" },
];

/** 风险排序权重：可再生在前，不可恢复在后。 */
const REGEN_RANK: Record<string, number> = { regenerable: 0, redownload: 1, destructive: 2 };

const ALL_FILTER = "all";
type CategoryFilter = SourceCategory | typeof ALL_FILTER;

/** 分类按 order 排序，保证汇总页的分组顺序稳定。 */
const CATEGORIES = (Object.keys(CATEGORY_META) as SourceCategory[]).sort(
  (a, b) => CATEGORY_META[a].order - CATEGORY_META[b].order,
);

/** Kind 显示名称映射。 */
const kindLabelMap: Record<ItemKind, string> = {
  cache: "缓存",
  session: "会话",
  model: "模型",
  log: "日志",
};

/** 返回 Kind 的中文显示名称。 */
function kindLabel(kind: ItemKind): string {
  return kindLabelMap[kind] ?? kind;
}

interface VendorGroup {
  vendor: string;
  label: string;
  sources: CacheSource[];
}

/** 按 Kind 主分层，Category 次分层的汇总组。 */
interface GroupType {
  kind: ItemKind;
  category: SourceCategory;
  label: string; // combined label like "Cache (browser)"
  count: number;
  total: number;
  selectedCount: number;
  vendors: VendorGroup[];
}

/** 汇总页：按 Kind（数据内在类型，agent 无关）作为主分层，
 * Category（来自规则的 category 字段）作为次分层，
 * Vendor（品牌）在 Kind 内部再分组。
 * 这样实现：同一 Agent 的不同数据类型会被自然分开，
 * 同一数据类型的不同 Agent 会被归在同一组。
 */
export function CacheHub({
  onOpenSource,
  onOpenSettings,
}: {
  onOpenSource: (id: string) => void;
  onOpenSettings: () => void;
}) {
  const { summary, startScan } = useScanStore();
  const scanning = useScanStore((s) => s.state === "scanning");
  const t = useT();
  const { selected, setRuleChecked } = useSelectionStore();
  const [filter, setFilter] = useState<CategoryFilter>(ALL_FILTER);
  const [sort, setSort] = useState<SortKey>("size");
  // 展开的 Kind 集合；默认为空，即全部折叠。
  const [expanded, setExpanded] = useState<Set<ItemKind>>(new Set());

  const groups = useMemo<GroupType[]>(() => {
    if (!summary) return [];
    const cmp = (a: CacheSource, b: CacheSource): number => {
      switch (sort) {
        case "name":
          return a.name.localeCompare(b.name);
        case "regen":
          return (REGEN_RANK[b.worstRegenerability] ?? 0) - (REGEN_RANK[a.worstRegenerability] ?? 0);
        case "size":
          return sourceBytes(b) - sourceBytes(a);
      }
    };

    // 第一步：按 Kind 分组 - 使用 Kind 作为主要分层
    // CacheSource 有 items 数组，从第一个 item 获取 kind
    const byKind = new Map<ItemKind, CacheSource[]>();
    // 第二步：在每个 Kind 内部，按 Category 分组
    const byKindKindCat = new Map<ItemKind, Map<SourceCategory, CacheSource[]>>();

    for (const s of summary.sources) {
      if (filter !== ALL_FILTER && s.category !== filter) continue;
      // 从 items 中获取 kind（假设每个 CacheSource 有至少一个 item）
      const itemKind = s.items?.[0]?.kind ?? "cache" as ItemKind;
      // 按 Kind 分组
      const kindList = byKind.get(itemKind) ?? [];
      kindList.push(s);
      byKind.set(itemKind, kindList);

      // 在 Kind 内部按 Category 分组
      const catMap = byKindKindCat.get(itemKind) ?? new Map<SourceCategory, CacheSource[]>();
      const existing = catMap.get(s.category) ?? [];
      existing.push(s);
      catMap.set(s.category, existing);
      byKindKindCat.set(itemKind, catMap);
    }

    // 按 Kind order 排序（缓存 > session > model > log 的优先级）
    const kindOrder: Record<ItemKind, number> = {
      cache: 0,
      session: 1,
      model: 2,
      log: 3,
    };

    // 为每个 Kind 构建分组
    const resultGroups: GroupType[] = [];
    const sortedKinds = Object.entries(byKind).sort(([a], [b]) => (kindOrder[a as ItemKind] ?? 5) - (kindOrder[b as ItemKind] ?? 5));

    for (const [kindRaw] of sortedKinds) {
      const kindItem = kindRaw as ItemKind;
      const catMap = byKindKindCat.get(kindItem)!;
      // 按 Category order 排序
      const catEntries = Array.from(catMap.entries());
      catEntries.sort((a, b) => {
        const catA = CATEGORY_META[a[0] as SourceCategory]?.order ?? 99;
        const catB = CATEGORY_META[b[0] as SourceCategory]?.order ?? 99;
        return catA - catB;
      });

      // 在每个 Kind 内部，按 Category 分组，Category 内按 Vendor 分组
      const categoryVendorGroups: Map<SourceCategory, VendorGroup[]> = new Map();
      for (const [category, catSources] of catEntries) {
        const vendorMap = new Map<string, CacheSource[]>();
        for (const s of catSources) {
          const key = s.vendor || "";
          const list = vendorMap.get(key) ?? [];
          list.push(s);
          vendorMap.set(key, list);
        }
        const vendorGroups: VendorGroup[] = Array.from(vendorMap, ([vendor, list]) => ({
          vendor,
          label: vendorLabel(vendor),
          sources: list.sort(cmp),
        }));
        categoryVendorGroups.set(category, vendorGroups);
      }

      // 为每个 Category 构建一个 Group
      for (const [category, vendorGroups] of categoryVendorGroups) {
        const allSources = catEntries.find(([cat]) => cat === category)?.[1] ?? [];
        resultGroups.push({
          kind: kindItem,
          category,
          label: `${categoryLabel(category)} (${kindLabel(kindItem)})`,
          count: allSources.length,
          total: allSources.reduce((acc, s) => acc + sourceBytes(s), 0),
          selectedCount: allSources.filter((s) => sourceCheckState(s, selected) !== "none").length,
          vendors: vendorGroups,
        });
      }
    }

    return resultGroups;
  }, [summary, filter, sort, selected]);

  // 扫描中整页接管：即使已有上次结果（重新扫描）也显示专属扫描态。
  // 放在所有 hooks 之后、!summary 分支之前。
  if (scanning) return <HubScanningState />;

  if (!summary) {
    return (
      <EmptyState
        variant="scanning"
        title={t("还没有扫描结果")}
        description={t("扫描后这里会显示可清理的缓存来源")}
        actionLabel={t("开始扫描")}
        actionIcon={Sparkles}
        onAction={() => void startScan()}
      />
    );
  }
  if (summary.sources.length === 0) {
    return (
      <EmptyState
        title={t("没有可清理的缓存")}
        description={t("当前所选分类下没有匹配项，可以放宽范围")}
        actionLabel={t("调整扫描分类")}
        actionIcon={Settings2}
        onAction={onOpenSettings}
      />
    );
  }

  const filterOptions: { key: CategoryFilter; label: string }[] = [
    { key: ALL_FILTER, label: "全部" },
    ...CATEGORIES.map((c) => ({ key: c as CategoryFilter, label: categoryLabel(c) })),
  ];

  // 卡片勾选：未全选则全选，已全选则全部取消。
  const toggleSource = (s: CacheSource) => {
    const checked = sourceCheckState(s, selected) !== "all";
    for (const i of s.items) {
      if (i.selectable !== false) setRuleChecked(i.id, checked);
    }
  };

  const toggleCategory = (g: GroupType) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(g.kind)) next.delete(g.kind);
      else next.add(g.kind);
      return next;
    });
  };

  return (
    <div className="flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between gap-4">
        <h1 className="text-xl font-semibold">缓存汇总</h1>
        <div className="flex gap-1">
          {SORTS.map((s) => (
            <button
              key={s.key}
              type="button"
              onClick={() => setSort(s.key)}
              className={`focus-ring interactive h-[var(--control-h)] rounded-lg px-2.5 text-2xs font-medium ${
                sort === s.key ? "bg-accent-soft text-accent" : "text-text-secondary hover:bg-surface-2"
              }`}
            >
              {s.label}
            </button>
          ))}
        </div>
      </div>

      <div className="mb-5 flex flex-wrap gap-1">
        {filterOptions.map((f) => (
          <button
            key={f.key}
            type="button"
            onClick={() => setFilter(f.key)}
            className={`focus-ring interactive h-[var(--control-h)] rounded-lg px-2.5 text-2xs font-medium ${
              filter === f.key ? "bg-accent-soft text-accent" : "text-text-secondary hover:bg-surface-2"
            }`}
          >
            {f.label}
          </button>
        ))}
      </div>

      {groups.length === 0 ? (
        <EmptyState
          variant="filtered"
          icon={Filter}
          title={t("该分类下没有缓存")}
          description={t("换个分类看看，或恢复显示全部")}
          actionLabel={t("查看全部")}
          actionIcon={LayoutGrid}
          onAction={() => setFilter(ALL_FILTER)}
        />
      ) : (
        <div className="flex flex-col gap-3">
          {groups.map((g) => {
            const open = expanded.has(g.kind);
            return (
              <section key={g.kind.toString() + g.category} className="card p-2">
                <button
                  type="button"
                  onClick={() => toggleCategory(g)}
                  aria-expanded={open}
                  className="focus-ring interactive flex w-full items-center gap-3 rounded-lg px-3 py-2 text-left"
                >
                  {open ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                  <span className="flex-1 text-md font-semibold">{g.label}</span>
                  <span className="text-xs text-text-muted">
                    {g.count} 个来源 · 已选 {g.selectedCount}
                  </span>
                  <SizeText bytes={g.total} className="w-24 text-right" />
                </button>

                {open && (
                  <div className="flex flex-col gap-4 p-3">
                    {g.vendors.map((v) => (
                      <div key={v.vendor || "_none"}>
                        <div className="mb-2 text-xs font-medium text-text-secondary">{v.label}</div>
                        <div
                          className="grid gap-3"
                          style={{ gridTemplateColumns: "repeat(auto-fill, minmax(180px, 1fr))" }}
                        >
                          {v.sources.map((s) => (
                            <SourceCard
                              key={s.id}
                              source={s}
                              state={sourceCheckState(s, selected)}
                              onToggle={() => toggleSource(s)}
                              onOpen={() => onOpenSource(s.id)}
                            />
                          ))}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </section>
            );
          })}
        </div>
      )}
    </div>
  );
};