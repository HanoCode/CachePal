import { useState } from "react";
import { ArrowLeft, FolderOpen } from "lucide-react";
import type { CacheItem, CacheSource } from "@/services/types";
import { useSelectionStore } from "@/stores/selectionStore";
import { SizeText } from "@/components/SizeText";
import {
  RegenerabilityPill,
  TypePill,
} from "@/components/pills";
import { TriStateCheckbox } from "@/components/TriStateCheckbox";
import { formatBytesExact, formatCount, formatDaysAgo } from "@/lib/format";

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
      className={`flex h-[var(--row-h-lg)] cursor-pointer items-center gap-3 rounded-md pl-10 pr-3 hover:bg-surface-2 ${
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

/** Right detail panel (§5.2) — the trust core: exact path + delete effect. */
function DetailPanel({ item }: { item: CacheItem | null }) {
  if (!item) return null;
  return (
    <aside className="w-80 shrink-0 overflow-auto border-l border-border bg-surface p-4">
      <h3 className="mb-2 text-sm font-semibold">{item.displayName}</h3>
      <div className="mb-4 flex gap-1.5">
        <TypePill value={item.kind} />
        <RegenerabilityPill value={item.regenerability} />
      </div>
      <dl className="mb-4 space-y-2 text-xs">
        <div>
          <dt className="text-text-muted">路径</dt>
          <dd className="break-all font-mono text-text">{item.path}</dd>
        </div>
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
      <div className="rounded-md border border-border bg-surface-2 p-3 text-xs leading-relaxed">
        <div className="mb-1 font-medium">清理后果</div>
        <p className="text-text-secondary">{item.deleteEffect}</p>
      </div>
    </aside>
  );
}

export function CategoryScan({
  source,
  onBack,
}: {
  source: CacheSource | undefined;
  onBack: () => void;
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
    <div className="flex flex-1 overflow-hidden">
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

        <div className="rounded-lg border border-border bg-surface p-1">
          {/* Source header row */}
          <div className="flex h-[var(--row-h-lg)] items-center gap-3 rounded-md px-3">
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
  );
}
