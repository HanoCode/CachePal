import { useState } from "react";
import { ArrowLeft, FolderOpen, ListChecks } from "lucide-react";
import { AnimatePresence, motion } from "motion/react";
import type { CacheItem, CacheSource } from "@/services/types";
import { useSelectionStore } from "@/stores/selectionStore";
import { SizeText } from "@/components/SizeText";
import {
  RegenerabilityPill,
  TypePill,
} from "@/components/pills";
import { TriStateCheckbox } from "@/components/TriStateCheckbox";
import { Button } from "@/components/Button";
import { formatBytes, formatBytesExact, formatCount, formatDaysAgo } from "@/lib/format";

/** Child cache-item row — the checkbox unit. */
function ItemRow({
  item,
  checked,
  onToggle,
  selected, // whether shown in detail panel
  onSelect,
}: {
  item: CacheItem;
  checked: boolean;
  onToggle: () => void;
  selected: boolean;
  onSelect: () => void;
}) {
  return (
    <div
      onClick={onSelect}
      className={`flex h-[var(--row-h-lg)] cursor-pointer items-center gap-3 rounded-lg pl-10 pr-3 hover:bg-surface-2 ${
        selected ? "bg-accent-soft" : ""
      }`}
    >
      <TriStateCheckbox
        checked={checked}
        onChange={onToggle}
        label={`选择 ${item.displayName}`}
      />
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm">{item.displayName}</span>
        <span className="truncate font-mono text-xs text-text-muted" title={item.path}>
          {item.path}
        </span>
      </div>
      <span className="text-xs text-text-muted">
        {formatCount(item.fileCount)} 文件 · {formatDaysAgo(item.lastUsedDaysAgo)}
      </span>
      <SizeText bytes={item.bytes} className="w-24 text-right" />
      <div className="flex w-28 justify-end gap-1.5">
        <TypePill value={item.kind} />
        <RegenerabilityPill value={item.regenerability} />
      </div>
    </div>
  );
}

/** Right detail panel (§5.2) — the trust core: exact path + delete effect.
    The aside stays MOUNTED (fixed width, no layout jump); only its content
    cross-fades when the selection changes. First open springs in from the
    right; close fades out in place. This kills the "jumps several times"
    artifact from overlapping exit/enter of differently-sized panels. */
function DetailPanel({ item }: { item: CacheItem | null }) {
  return (
    <AnimatePresence initial={false} mode="sync">
      {item && (
        <motion.aside
          key="detail-panel"
          className="w-80 shrink-0 overflow-auto border-l border-border bg-surface p-4"
          initial={{ x: 24, opacity: 0 }}
          animate={{ x: 0, opacity: 1 }}
          exit={{ x: 24, opacity: 0 }}
          transition={{ type: "spring", damping: 1.0, duration: 0.28 }}
        >
      {/* Content keyed by item id: switching rows cross-fades in place. */}
      <motion.div
        key={item.id}
        initial={{ opacity: 0 }}
        animate={{ opacity: 1 }}
        transition={{ duration: 0.12 }}
      >
      <h3 className="mb-2 text-sm font-semibold">{item.displayName}</h3>
      <div className="mb-4 flex flex-wrap gap-1.5">
        <TypePill value={item.kind} />
        <RegenerabilityPill value={item.regenerability} />
        {item.risk && (
          <span
            title="core 引擎的原始风险分级"
            className="inline-flex h-[var(--control-h-sm)] items-center rounded-sm bg-surface-2 px-1.5 font-mono text-2xs text-text-muted"
          >
            {item.risk}
          </span>
        )}
      </div>
      <dl className="mb-4 space-y-2 text-xs">
        <div>
          <dt className="text-text-muted">大小</dt>
          <dd className="tabular text-text">
            {formatBytesExact(item.bytes)} · {formatCount(item.fileCount)} 文件
          </dd>
        </div>
        <div>
          <dt className="text-text-muted">最近使用</dt>
          <dd className="text-text">{formatDaysAgo(item.lastUsedDaysAgo)}</dd>
        </div>
      </dl>

      {/* All measured paths — a candidate may span several globs. */}
      <div className="mb-4">
        <div className="mb-1.5 text-xs text-text-muted">
          路径{(item.paths?.length ?? 0) > 1 ? `（${item.paths!.length} 个）` : ""}
        </div>
        <div className="max-h-40 space-y-1 overflow-auto rounded-md bg-surface-2/60 p-2">
          {(item.paths?.length ? item.paths : [item.path]).map((p) => (
            <div
              key={p}
              className="select-text break-all font-mono text-2xs leading-relaxed text-text-secondary"
            >
              {p}
            </div>
          ))}
        </div>
      </div>
      <div className="rounded-md border border-border bg-surface-2 p-3 text-xs leading-relaxed">
        <div className="mb-1 font-medium">清理后果</div>
        <p className="text-text-secondary">{item.deleteEffect}</p>
      </div>
      </motion.div>
        </motion.aside>
      )}
    </AnimatePresence>
  );
}

export function CategoryScan({
  source,
  onBack,
  selectedCount,
  selectedBytes,
  canClean,
  onOpenList,
}: {
  source: CacheSource | undefined;
  onBack: () => void;
  selectedCount: number;
  selectedBytes: number;
  canClean: boolean;
  onOpenList: () => void;
}) {
  const [open, setOpen] = useState(true);
  const [detail, setDetail] = useState<string | null>(null);
  const { selected, selectMany, deselectMany, toggle } = useSelectionStore();

  if (!source) {
    return (
      <div className="flex flex-1 items-center justify-center text-text-muted">
        来源不存在
      </div>
    );
  }

  const ids = source.items.map((i) => i.id);
  const allChecked = ids.every((id) => selected.has(id));
  const someChecked = ids.some((id) => selected.has(id));
  const detailItem = source.items.find((i) => i.id === detail) ?? null;

  return (
    <div className="flex min-h-0 flex-1 flex-col">
    <div className="flex min-h-0 flex-1 overflow-hidden">
      <div className="flex-1 overflow-auto p-6">
        <div className="mb-4 flex items-center gap-2">
          <button
            type="button"
            onClick={onBack}
            className="focus-ring flex items-center gap-1 text-sm text-text-secondary hover:text-text"
          >
            <ArrowLeft size={14} /> 概览
          </button>
          <span className="text-text-muted">/</span>
          <h1 className="text-xl font-semibold">{source.name}</h1>
        </div>

        <div className="mb-3 flex items-center gap-2">
          <TriStateCheckbox
            checked={allChecked}
            indeterminate={!allChecked && someChecked}
            onChange={() => (allChecked ? deselectMany(ids) : selectMany(ids))}
            label={`全选 ${source.name}`}
          />
          <span className="text-sm text-text-secondary">
            全选（{ids.length} 项）
          </span>
        </div>

        <div className="card p-1.5">
          {/* Source header row */}
          <div className="flex h-[var(--row-h-lg)] items-center gap-3 rounded-lg px-3">
            <button
              type="button"
              onClick={() => setOpen(!open)}
              aria-expanded={open}
              className="focus-ring flex flex-1 items-center gap-3 text-left"
            >
              <FolderOpen size={16} className="text-text-secondary" />
              <span className="flex-1 text-sm font-medium">{source.name}</span>
              <SizeText
                bytes={source.items.reduce((a, i) => a + i.bytes, 0)}
                className="w-24 text-right"
              />
              <RegenerabilityPill value={source.worstRegenerability} />
            </button>
          </div>

          {open &&
            source.items.map((item) => (
              <ItemRow
                key={item.id}
                item={item}
                checked={selected.has(item.id)}
                onToggle={() => toggle(item.id)}
                selected={detail === item.id}
                onSelect={() => setDetail(item.id)}
              />
            ))}
        </div>
      </div>

      <DetailPanel item={detailItem} />
    </div>

      {/* 清理选中栏：只在清理分类页底部显示，不做全局 footer。 */}
      <div className="material flex h-14 shrink-0 items-center gap-4 border-t border-border px-6">
        <div className="flex-1 text-sm">
          {selectedCount > 0 ? (
            <span>
              已选 <span className="tabular">{selectedCount}</span> 项 · 预计释放{" "}
              <span className="tabular font-medium text-text">{formatBytes(selectedBytes)}</span>
            </span>
          ) : (
            <span className="text-text-muted">未选择任何项</span>
          )}
        </div>
        <Button
          variant="secondary"
          icon={ListChecks}
          disabled={selectedCount === 0}
          onClick={onOpenList}
        >
          查看清单
        </Button>
        <Button variant="primary" disabled={!canClean} onClick={onOpenList}>
          清理
        </Button>
      </div>
    </div>
  );
}
