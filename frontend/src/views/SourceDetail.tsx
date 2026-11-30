import { useState } from "react";
import type { ReactNode } from "react";
import { ArrowLeft, ChevronDown, ChevronRight, FileText, Folder } from "lucide-react";
import { Button } from "@/components/Button";
import type { CacheItem, CacheSource } from "@/services/types";
import { listChildren } from "@/services/api";
import type { ChildEntry } from "@/services/api";
import { useSelectionStore } from "@/stores/selectionStore";
import { useChildStore } from "@/stores/childStore";
import { SizeText } from "@/components/SizeText";
import { RegenerabilityPill, TypePill } from "@/components/pills";
import { TriStateCheckbox } from "@/components/TriStateCheckbox";
import { Drawer } from "@/components/Drawer";
import { ruleCheckState, sourceBytes, sourceCheckState } from "@/components/SourceCard";
import { formatBytes, formatCount, formatDaysAgo } from "@/lib/format";
import { categoryLabel, vendorLabel } from "@/lib/vendors";

/** 右侧抽屉展示的对象：一个缓存项，或其下的某个文件/文件夹。 */
interface Target {
  item: CacheItem;
  child?: ChildEntry;
}

/**
 * 明细页：每个规则展开后，由后端只读列出路径下的一层文件和文件夹。
 * 勾选可以到单个子项；点击名称在右侧抽屉查看详情。
 */
export function SourceDetail({
  source,
  onBack,
  onOpenList,
}: {
  source: CacheSource;
  onBack: () => void;
  /** 打开全局清理清单抽屉（底部浮动栏的「继续清理」）。 */
  onOpenList?: () => void;
}) {
  const selected = useSelectionStore((s) => s.selected);
  const setRuleChecked = useSelectionStore((s) => s.setRuleChecked);
  const setChildChecked = useSelectionStore((s) => s.setChildChecked);

  const [target, setTarget] = useState<Target | null>(null);
  const [infoOpen, setInfoOpen] = useState(false);
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  // 每条规则最近一次列出的子项，键为规则 ID。
  const kids = useChildStore((s) => s.kids);
  const setKids = useChildStore((s) => s.setKids);
  const [loading, setLoading] = useState<Set<string>>(new Set());
  const [errors, setErrors] = useState<Record<string, string>>({});

  const state = sourceCheckState(source, selected);

  // 卡片级勾选：未全选则全选，已全选则全部取消。
  const toggleSource = () => {
    const checked = state !== "all";
    for (const i of source.items) {
      if (i.selectable !== false) setRuleChecked(i.id, checked);
    }
  };

  // 每次展开都重新列出，使列表反映磁盘当前状态，并刷新后端快照。
  const load = async (ruleId: string) => {
    if (loading.has(ruleId)) return;
    setLoading((p) => new Set(p).add(ruleId));
    try {
      const list = await listChildren(ruleId);
      setKids(ruleId, list);
      setErrors((p) => {
        const n = { ...p };
        delete n[ruleId];
        return n;
      });
    } catch (e) {
      setErrors((p) => ({ ...p, [ruleId]: e instanceof Error ? e.message : "读取失败" }));
    } finally {
      setLoading((p) => {
        const n = new Set(p);
        n.delete(ruleId);
        return n;
      });
    }
  };

  const toggleExpand = (item: CacheItem) => {
    const open = expanded.has(item.id);
    setExpanded((p) => {
      const n = new Set(p);
      if (open) n.delete(item.id);
      else n.add(item.id);
      return n;
    });
    if (!open) void load(item.id);
  };

  // 整条规则的勾选。不可选项（protected/unknown/measure_only）不响应。
  const toggleItem = (item: CacheItem) => {
    if (item.selectable === false) return;
    setRuleChecked(item.id, ruleCheckState(item.id, selected) !== "all");
  };

  // 子项是否显示为选中：整条选中时其下子项也视为选中。
  const childOn = (item: CacheItem, c: ChildEntry) => selected.has(item.id) || selected.has(c.key);

  const toggleChild = (item: CacheItem, c: ChildEntry) => {
    const siblingKeys = (kids[item.id] ?? []).map((x) => x.key);
    setChildChecked(item.id, siblingKeys, c.key, !childOn(item, c));
  };

  const openItem = (item: CacheItem) => {
    setTarget({ item });
    setInfoOpen(true);
  };
  const openChild = (item: CacheItem, child: ChildEntry) => {
    setTarget({ item, child });
    setInfoOpen(true);
  };

  const stateText = state === "all" ? "已全选" : state === "partial" ? "部分选中" : "未选中";

  // Purrge 式分组：safe → 首要清理；其余可选项 → 需你决定；不可选 → 仅测量。
  const primary = source.items.filter(
    (i) => i.selectable !== false && i.regenerability === "regenerable",
  );
  const review = source.items.filter(
    (i) => i.selectable !== false && i.regenerability !== "regenerable",
  );
  const locked = source.items.filter((i) => i.selectable === false);
  const primaryBytes = primary.reduce((a, i) => a + i.bytes, 0);
  const maxBytes = Math.max(1, ...source.items.map((i) => i.bytes));
  // 已勾选计数：整条规则或其任一子项出现在选择集里都算。
  const checkedCount = source.items.filter(
    (i) =>
      selected.has(i.id) ||
      (kids[i.id] ?? []).some((c) => selected.has(c.key)),
  ).length;

  return (
    <div className="flex-1 overflow-auto p-6 pb-24">
      <div className="mb-4 flex items-center gap-3">
        <button
          type="button"
          onClick={onBack}
          aria-label="返回汇总"
          className="focus-ring interactive rounded-lg p-1.5 text-text-secondary hover:bg-surface-2"
        >
          <ArrowLeft size={16} />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-xl font-semibold">{source.name}</h1>
          <div className="text-xs text-text-muted">
            {categoryLabel(source.category)} · {vendorLabel(source.vendor)} · {source.items.length} 项
          </div>
        </div>
        <SizeText bytes={sourceBytes(source)} />
      </div>

      {/* 顶部汇总条：全选 + 状态。 */}
      <div className="card mb-4 flex items-center gap-3 px-4 py-3">
        <TriStateCheckbox
          checked={state === "all"}
          indeterminate={state === "partial"}
          onChange={toggleSource}
          label={`选择 ${source.name} 全部项`}
        />
        <span className="text-sm text-text-secondary">
          {stateText}（{source.items.length} 项）
        </span>
      </div>

      {/* Purrge 式双分组：首要清理 = safe 可再生；需你决定 = 其余可选项。 */}
      {primary.length > 0 && (
        <Group
          title="首要清理"
          tone="safe"
          hint="可以自动重建的缓存，删除不会丢数据，已默认勾选"
          count={primary.length}
          bytes={primaryBytes}
          onDeselectAll={() => primary.forEach((i) => setRuleChecked(i.id, false))}
        >
          {primary.map((item) => (
            <ReviewRow
              key={item.id}
              item={item}
              checked={ruleCheckState(item.id, selected)}
              maxBytes={maxBytes}
              isOpen={expanded.has(item.id)}
              list={kids[item.id] ?? []}
              isLoading={loading.has(item.id)}
              error={errors[item.id]}
              childOn={childOn}
              onToggle={() => toggleItem(item)}
              onOpen={() => openItem(item)}
              onExpand={() => toggleExpand(item)}
              onChildToggle={toggleChild}
              onChildOpen={openChild}
            />
          ))}
        </Group>
      )}

      {review.length > 0 && (
        <Group
          title="需你决定"
          tone="review"
          hint="删除后需要重新下载或可能丢失历史，逐项确认后再勾选"
          count={review.length}
          bytes={review.reduce((a, i) => a + i.bytes, 0)}
        >
          {review.map((item) => (
            <ReviewRow
              key={item.id}
              item={item}
              checked={ruleCheckState(item.id, selected)}
              maxBytes={maxBytes}
              isOpen={expanded.has(item.id)}
              list={kids[item.id] ?? []}
              isLoading={loading.has(item.id)}
              error={errors[item.id]}
              childOn={childOn}
              onToggle={() => toggleItem(item)}
              onOpen={() => openItem(item)}
              onExpand={() => toggleExpand(item)}
              onChildToggle={toggleChild}
              onChildOpen={openChild}
            />
          ))}
        </Group>
      )}

      {/* 锁定项（protected/unknown/measure_only）：只列大小，不给勾选。 */}
      {locked.length > 0 && (
        <Group
          title="仅测量"
          tone="locked"
          hint="这些项由引擎锁定，不提供清理；只列出大小供参考"
          count={locked.length}
          bytes={locked.reduce((a, i) => a + i.bytes, 0)}
        >
          {locked.map((item) => (
            <ReviewRow
              key={item.id}
              item={item}
              checked="none"
              maxBytes={maxBytes}
              isOpen={expanded.has(item.id)}
              list={kids[item.id] ?? []}
              isLoading={loading.has(item.id)}
              error={errors[item.id]}
              childOn={childOn}
              onToggle={() => {}}
              onOpen={() => openItem(item)}
              onExpand={() => toggleExpand(item)}
              onChildToggle={toggleChild}
              onChildOpen={openChild}
            />
          ))}
        </Group>
      )}

      {/* 浮动操作栏（Purrge 式）：随选择出现的玻璃拟态底栏。 */}
      {checkedCount > 0 && (
        <div className="fixed bottom-6 left-1/2 z-30 flex -translate-x-1/2 items-center gap-6 rounded-2xl border border-border bg-surface/90 py-3 pl-5 pr-3 shadow-pop backdrop-blur-md">
          <div>
            <div className="text-md font-medium">
              已选 <span className="tabular">{checkedCount}</span> 项
            </div>
            <div className="text-2xs text-text-muted">首要清理进废纸篓，可撤销</div>
          </div>
          <Button variant="primary" onClick={() => onOpenList?.()}>
            继续清理
          </Button>
        </div>
      )}

      <Drawer open={infoOpen} onClose={() => setInfoOpen(false)} title={target?.child ? "文件详情" : "项详情"}>
        {target && <TargetInfo target={target} />}
      </Drawer>
    </div>
  );
}

/** 分组头：色点 + 标题 + 数量 + 提示 + 右侧合计（Purrge 式）。 */
function Group({
  title,
  tone,
  hint,
  count,
  bytes,
  onDeselectAll,
  children,
}: {
  title: string;
  tone: "safe" | "review" | "locked";
  hint: string;
  count: number;
  bytes: number;
  onDeselectAll?: () => void;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(true);
  const dot =
    tone === "safe" ? "bg-regenerable" : tone === "review" ? "bg-redownload" : "bg-border-strong";
  return (
    <section className="mb-5">
      <div className="mb-2 flex items-center gap-2">
        <button
          type="button"
          onClick={() => setOpen(!open)}
          aria-expanded={open}
          className="focus-ring rounded-sm p-0.5 text-text-muted hover:text-text"
        >
          <ChevronDown
            size={14}
            className={open ? "transition-transform" : "-rotate-90 transition-transform"}
          />
        </button>
        <span className={`h-2 w-2 rounded-full ${dot}`} />
        <span className="text-md font-semibold">{title}</span>
        <span className="tabular text-xs text-text-muted">{count} 项</span>
        <span className="truncate text-xs text-text-muted">{hint}</span>
        <span className="flex-1" />
        {onDeselectAll && (
          <button
            type="button"
            onClick={onDeselectAll}
            className="focus-ring interactive rounded px-1 text-2xs font-medium text-accent hover:underline"
          >
            全不选
          </button>
        )}
        <span className="tabular text-sm font-semibold tabular-nums">{formatBytes(bytes)}</span>
      </div>
      {open && <div className="card overflow-hidden">{children}</div>}
    </section>
  );
}

/** 审查行：勾选 + 名称/路径 + meter 比例条 + 大小 + 展开。 */
function ReviewRow({
  item,
  checked,
  maxBytes,
  isOpen,
  list,
  isLoading,
  error,
  childOn,
  onToggle,
  onOpen,
  onExpand,
  onChildToggle,
  onChildOpen,
}: {
  item: CacheItem;
  checked: "all" | "partial" | "none";
  maxBytes: number;
  isOpen: boolean;
  list: ChildEntry[];
  isLoading: boolean;
  error?: string;
  childOn: (item: CacheItem, c: ChildEntry) => boolean;
  onToggle: () => void;
  onOpen: () => void;
  onExpand: () => void;
  onChildToggle: (item: CacheItem, c: ChildEntry) => void;
  onChildOpen: (item: CacheItem, c: ChildEntry) => void;
}) {
  const selectable = item.selectable !== false;
  const share = Math.max(0.04, item.bytes / maxBytes);
  return (
    <div className="border-b border-border last:border-b-0">
      <div className="flex items-center gap-3 px-4 py-3">
        {selectable ? (
          <TriStateCheckbox
            checked={checked === "all"}
            indeterminate={checked === "partial"}
            onChange={onToggle}
            label={`选择 ${item.displayName}`}
          />
        ) : (
          <span className="h-4 w-4 shrink-0" aria-hidden="true" />
        )}
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onOpen}
              className="focus-ring truncate text-md font-medium text-text hover:text-accent"
            >
              {item.displayName}
            </button>
            {item.regenerability === "regenerable" ? (
              <span className="inline-flex h-[18px] shrink-0 items-center rounded-full bg-regenerable-soft px-1.5 text-2xs font-medium text-regenerable">
                可重建
              </span>
            ) : (
              <RegenerabilityPill value={item.regenerability} />
            )}
          </div>
          <div className="mt-0.5 truncate font-mono text-2xs text-text-muted">{item.path}</div>
        </div>
        <div className="hidden h-1 w-28 shrink-0 overflow-hidden rounded-full bg-surface-2 sm:block">
          <div
            className={`h-full rounded-full ${
              item.regenerability === "regenerable" ? "bg-regenerable" : "bg-redownload"
            }`}
            style={{ width: `${share * 100}%` }}
          />
        </div>
        <SizeText bytes={item.bytes} className="w-20 shrink-0 text-right font-medium" />
        <button
          type="button"
          onClick={onExpand}
          aria-expanded={isOpen}
          aria-label="展开或收起文件列表"
          className="focus-ring rounded-sm p-1 text-text-muted hover:text-text"
        >
          <ChevronRight
            size={14}
            className={isOpen ? "rotate-90 transition-transform" : "transition-transform"}
          />
        </button>
      </div>

      {isOpen && (
        <div className="pb-3 pl-12 pr-4">
          {isLoading && <div className="py-2 text-xs text-text-muted">读取中…</div>}
          {!isLoading && error && <div className="py-2 text-xs text-destructive">{error}</div>}
          {!isLoading && !error && list.length === 0 && (
            <div className="py-2 text-xs text-text-muted">没有可列出的文件</div>
          )}
          {list.map((c) => (
            <div
              key={c.key}
              className="flex h-9 items-center gap-3 rounded-lg px-2 hover:bg-surface-2"
            >
              {selectable ? (
                <TriStateCheckbox
                  checked={childOn(item, c)}
                  onChange={() => onChildToggle(item, c)}
                  label={`选择 ${c.name}`}
                />
              ) : (
                <span className="h-4 w-4 shrink-0" aria-hidden="true" />
              )}
              <button
                type="button"
                onClick={() => onChildOpen(item, c)}
                className="focus-ring flex min-w-0 flex-1 items-center gap-2 text-left text-sm"
              >
                {c.isDir ? (
                  <Folder size={14} className="shrink-0 text-text-muted" />
                ) : (
                  <FileText size={14} className="shrink-0 text-text-muted" />
                )}
                <span className="truncate">{c.name}</span>
              </button>
              <span className="text-xs text-text-muted">{formatCount(c.itemCount)} 项</span>
              <SizeText bytes={c.sizeBytes} className="w-24 text-right" />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function InfoRow({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-3 border-b border-border py-2 text-sm">
      <span className="shrink-0 text-text-muted">{label}</span>
      <span className="min-w-0 break-all text-right">{value}</span>
    </div>
  );
}

/** 抽屉内容：子项显示该文件/文件夹的详情；规则项显示整条规则的详情与路径。 */
function TargetInfo({ target }: { target: Target }) {
  const { item, child } = target;
  if (child) {
    return (
      <div className="flex flex-col">
        <InfoRow label="名称" value={child.name} />
        <InfoRow label="类型" value={child.isDir ? "文件夹" : "文件"} />
        <InfoRow label="路径" value={<span className="font-mono text-xs">{child.path}</span>} />
        <InfoRow label="大小" value={formatBytes(child.sizeBytes)} />
        <InfoRow label="包含" value={`${formatCount(child.itemCount)} 个文件/文件夹`} />
        <InfoRow label="所属项" value={item.displayName} />
        <InfoRow label="数据类型" value={<TypePill value={item.kind} />} />
        <InfoRow label="可再生性" value={<RegenerabilityPill value={item.regenerability} />} />
        <InfoRow label="风险等级" value={item.risk ?? "—"} />
        <InfoRow label="删除影响" value={item.deleteEffect || "—"} />
      </div>
    );
  }
  return (
    <div className="flex flex-col">
      <InfoRow label="项大小" value={formatBytes(item.bytes)} />
      <InfoRow label="文件数" value={`${formatCount(item.fileCount)} 个`} />
      <InfoRow label="最近使用" value={formatDaysAgo(item.lastUsedDaysAgo)} />
      <InfoRow label="数据类型" value={<TypePill value={item.kind} />} />
      <InfoRow label="可再生性" value={<RegenerabilityPill value={item.regenerability} />} />
      <InfoRow label="风险等级" value={item.risk ?? "—"} />
      <InfoRow label="删除影响" value={item.deleteEffect || "—"} />
      <InfoRow
        label="路径"
        value={
          <div className="flex flex-col gap-1">
            {(item.paths ?? []).map((p) => (
              <span key={p} className="font-mono text-xs">
                {p}
              </span>
            ))}
          </div>
        }
      />
    </div>
  );
}
