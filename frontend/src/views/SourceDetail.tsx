import { t } from "@/lib/i18n";
import { useState } from "react";
import { useScrollFade } from "@/lib/useScrollFade";
import type { ReactNode } from "react";
import { ArrowLeft, ChevronDown, ChevronRight, FileText, Folder, Lock } from "lucide-react";
import { Button } from "@/components/Button";
import type { CacheItem, CacheSource, Explanation } from "@/services/types";
import { listChildren } from "@/services/api";
import type { ChildEntry } from "@/services/api";
import { useSelectionStore } from "@/stores/selectionStore";
import { dirCacheKey, useChildStore } from "@/stores/childStore";
import { SizeText } from "@/components/SizeText";
import { showToast } from "@/stores/toastStore";
import { RegenerabilityPill, TypePill } from "@/components/pills";
import { TriStateCheckbox } from "@/components/TriStateCheckbox";
import { Drawer } from "@/components/Drawer";
import { Modal } from "@/components/Modal";
import { runElevatedGuide } from "@/services/api";
import { ruleCheckState, sourceBytes, sourceCheckState } from "@/components/SourceCard";
import { formatBytes, formatCount, formatDaysAgo } from "@/lib/format";
import { categoryLabel, vendorLabel } from "@/lib/vendors";

/** 右侧抽屉展示的对象：一个缓存项，或其下的某个文件/文件夹。 */
interface Target {
  item: CacheItem;
  child?: ChildEntry;
}

/** 不可选项点击时给出具体原因，避免按钮缺失导致用户困惑。 */
function lockedToast(item: CacheItem) {
  const reason = item.deleteEffect || t("这些项由引擎锁定，不提供清理；只列出大小供参考");
  showToast(t("不可选中：{reason}", { reason }), "info");
}

/**
 * 明细页：每个规则展开后，由后端只读列出路径下的一层文件和文件夹。
 * 文件夹可逐级点击展开直到具体文件；只有具体文件可勾选，文件夹仅导航。
 * 点击名称打开右侧详情抽屉，点击卡片展开/收起子项列表。
 */
export function SourceDetail({
  source,
  onBack,
}: {
  source: CacheSource;
  onBack: () => void;
}) {
  const scrollRef = useScrollFade<HTMLDivElement>();
  const selected = useSelectionStore((s) => s.selected);
  const setRuleChecked = useSelectionStore((s) => s.setRuleChecked);
  const setChildChecked = useSelectionStore((s) => s.setChildChecked);

  const [target, setTarget] = useState<Target | null>(null);
  const [infoOpen, setInfoOpen] = useState(false);
  // 展开/加载/错误都按「规则 ID + 目录路径」缓存键，支持逐级下钻。
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const dirLists = useChildStore((s) => s.dirLists);
  const setDirKids = useChildStore((s) => s.setDirKids);
  const [loading, setLoading] = useState<Set<string>>(new Set());
  const [errors, setErrors] = useState<Record<string, string>>({});

  const state = sourceCheckState(source, selected);

  // 卡片级勾选：未全选则全选，已全选则全部取消。全是锁定项时给出原因。
  const toggleSource = () => {
    const checked = state !== "all";
    let actionable = 0;
    for (const i of source.items) {
      if (i.selectable !== false) {
        setRuleChecked(i.id, checked);
        actionable++;
      }
    }
    if (actionable === 0 && source.items.length > 0) lockedToast(source.items[0]);
  };

  // 每次展开都重新列出，使列表反映磁盘当前状态，并刷新后端快照。
  const load = async (ruleId: string, dirPath: string) => {
    const key = dirCacheKey(ruleId, dirPath);
    if (loading.has(key)) return;
    setLoading((p) => new Set(p).add(key));
    try {
      const list = await listChildren(ruleId, dirPath);
      setDirKids(ruleId, dirPath, list);
      setErrors((p) => {
        const n = { ...p };
        delete n[key];
        return n;
      });
    } catch (e) {
      setErrors((p) => ({ ...p, [key]: e instanceof Error ? e.message : t("读取失败") }));
    } finally {
      setLoading((p) => {
        const n = new Set(p);
        n.delete(key);
        return n;
      });
    }
  };

  // 展开/收起某一层：dirPath 为空表示规则根，非空表示下钻到的子目录。
  const toggleDir = (item: CacheItem, dirPath: string) => {
    const key = dirCacheKey(item.id, dirPath);
    const open = expanded.has(key);
    setExpanded((p) => {
      const n = new Set(p);
      if (open) n.delete(key);
      else n.add(key);
      return n;
    });
    if (!open) void load(item.id, dirPath);
  };

  // 整条规则的勾选。不可选项（protected/unknown）不响应。
  const toggleItem = (item: CacheItem) => {
    if (item.selectable === false) return;
    setRuleChecked(item.id, ruleCheckState(item.id, selected) !== "all");
  };

  // 文件是否显示为选中：整条选中时其下文件也视为选中。
  const childOn = (item: CacheItem, c: ChildEntry) => selected.has(item.id) || selected.has(c.key);

  // 只勾选具体文件；siblingKeys 为同层全部文件，用于整条选中时的拆分。
  const toggleChild = (item: CacheItem, dirPath: string, c: ChildEntry) => {
    const list = dirLists[dirCacheKey(item.id, dirPath)] ?? [];
    const siblingKeys = list.filter((x) => !x.isDir).map((x) => x.key);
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

  const stateText = state === "all" ? t("已全选") : state === "partial" ? t("部分选中") : t("未选中");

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

  const rowProps = {
    dirLists,
    expanded,
    loading,
    errors,
    childOn,
    onDirExpand: toggleDir,
    onChildToggle: toggleChild,
    onChildOpen: openChild,
  };

  return (
    <div ref={scrollRef} className="scroll-fade flex-1 overflow-auto p-6 pb-24">
      <div className="mb-4 flex items-center gap-3">
        <button
          type="button"
          onClick={onBack}
          aria-label={t("返回汇总")}
          className="icon-tilt focus-ring interactive rounded-lg p-1.5 text-text-secondary hover:bg-surface-2"
        >
          <ArrowLeft size={16} />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-xl font-semibold">{source.name}</h1>
          <div className="text-xs text-text-muted">
            {categoryLabel(source.category)} · {vendorLabel(source.vendor)} · {t("{n} 项", { n: source.items.length })}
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
          label={t("选择 {n} 全部项", { n: source.name })}
        />
        <span className="text-sm text-text-secondary">
          {stateText}（{t("{n} 项", { n: source.items.length })}）
        </span>
      </div>

      {/* Purrge 式双分组：首要清理 = safe 可再生；需你决定 = 其余可选项。 */}
      {primary.length > 0 && (
        <Group
          title={t("首要清理")}
          tone="safe"
          hint={t("可以自动重建的缓存，删除不会丢数据，已默认勾选")}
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
              isOpen={expanded.has(dirCacheKey(item.id, ""))}
              onToggle={() => toggleItem(item)}
              onOpen={() => openItem(item)}
              {...rowProps}
            />
          ))}
        </Group>
      )}

      {review.length > 0 && (
        <Group
          title={t("需你决定")}
          tone="review"
          hint={t("删除后需要重新下载或可能丢失历史，逐项确认后再勾选")}
          count={review.length}
          bytes={review.reduce((a, i) => a + i.bytes, 0)}
        >
          {review.map((item) => (
            <ReviewRow
              key={item.id}
              item={item}
              checked={ruleCheckState(item.id, selected)}
              maxBytes={maxBytes}
              isOpen={expanded.has(dirCacheKey(item.id, ""))}
              onToggle={() => toggleItem(item)}
              onOpen={() => openItem(item)}
              {...rowProps}
            />
          ))}
        </Group>
      )}

      {/* 锁定项（protected/unknown）：只列大小，不给勾选。 */}
      {locked.length > 0 && (
        <Group
          title={t("仅测量")}
          tone="locked"
          hint={t("这些项由引擎锁定，不提供清理；只列出大小供参考")}
          count={locked.length}
          bytes={locked.reduce((a, i) => a + i.bytes, 0)}
        >
          {locked.map((item) => (
            <ReviewRow
              key={item.id}
              item={item}
              checked="none"
              maxBytes={maxBytes}
              isOpen={expanded.has(dirCacheKey(item.id, ""))}
              onToggle={() => {}}
              onOpen={() => openItem(item)}
              {...rowProps}
            />
          ))}
        </Group>
      )}

      <Drawer open={infoOpen} onClose={() => setInfoOpen(false)} title={target?.child ? t("文件详情") : t("项详情")}>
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
        <span className="tabular text-xs text-text-muted">{t("{n} 项", { n: count })}</span>
        <span className="truncate text-xs text-text-muted">{hint}</span>
        <span className="flex-1" />
        {onDeselectAll && (
          <button
            type="button"
            onClick={onDeselectAll}
            className="focus-ring interactive rounded px-1 text-2xs font-medium text-accent hover:underline"
          >
            {t("全不选")}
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
  dirLists,
  expanded,
  loading,
  errors,
  childOn,
  onToggle,
  onOpen,
  onDirExpand,
  onChildToggle,
  onChildOpen,
}: {
  item: CacheItem;
  checked: "all" | "partial" | "none";
  maxBytes: number;
  isOpen: boolean;
  dirLists: Record<string, ChildEntry[]>;
  expanded: Set<string>;
  loading: Set<string>;
  errors: Record<string, string>;
  childOn: (item: CacheItem, c: ChildEntry) => boolean;
  onToggle: () => void;
  onOpen: () => void;
  onDirExpand: (item: CacheItem, dirPath: string) => void;
  onChildToggle: (item: CacheItem, dirPath: string, c: ChildEntry) => void;
  onChildOpen: (item: CacheItem, c: ChildEntry) => void;
}) {
  const selectable = item.selectable !== false;
  const share = Math.max(0.04, item.bytes / maxBytes);
  return (
    <div className="border-b border-border last:border-b-0">
      {/* 点击卡片展开/收起子项列表；只有标题打开详情抽屉。复选框与箭头阻止冒泡，避免误触。 */}
      <div
        className="flex cursor-pointer items-center gap-3 px-4 py-3 hover:bg-surface-2"
        onClick={() => onDirExpand(item, "")}
      >
        {selectable ? (
          <span className="flex shrink-0" onClick={(e) => e.stopPropagation()}>
            <TriStateCheckbox
              checked={checked === "all"}
              indeterminate={checked === "partial"}
              onChange={onToggle}
              label={t("选择 {n}", { n: item.displayName })}
            />
          </span>
        ) : (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation();
              lockedToast(item);
            }}
            aria-label={t("该项不可选中，查看原因")}
            title={t("该项不可选中，查看原因")}
            className="focus-ring flex h-4 w-4 shrink-0 items-center justify-center rounded-[3px] border border-dashed opacity-50 hover:opacity-100"
            style={{ borderColor: "var(--border-strong)" }}
          >
            <Lock size={10} className="text-text-muted" aria-hidden="true" />
          </button>
        )}
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={(e) => {
                // 标题是详情的唯一入口；阻止冒泡，避免同时展开子项列表。
                e.stopPropagation();
                onOpen();
              }}
              className="focus-ring truncate text-md font-medium text-text hover:text-accent"
            >
              {item.displayName}
            </button>
            {item.regenerability === "regenerable" ? (
              <span className="inline-flex h-[18px] shrink-0 items-center rounded-full bg-regenerable-soft px-1.5 text-2xs font-medium text-regenerable">
                {t("可重建")}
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
          onClick={(e) => {
            // 展开按钮只展开列表，不打开详情抽屉。
            e.stopPropagation();
            onDirExpand(item, "");
          }}
          aria-expanded={isOpen}
          aria-label={t("展开或收起文件列表")}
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
          <ChildRows
            item={item}
            dirPath=""
            depth={0}
            dirLists={dirLists}
            expanded={expanded}
            loading={loading}
            errors={errors}
            childOn={childOn}
            onDirExpand={onDirExpand}
            onChildToggle={onChildToggle}
            onChildOpen={onChildOpen}
          />
        </div>
      )}
    </div>
  );
}

/** 一层子项：文件可勾选并可打开详情；文件夹仅用于逐级下钻展开。 */
function ChildRows({
  item,
  dirPath,
  depth,
  dirLists,
  expanded,
  loading,
  errors,
  childOn,
  onDirExpand,
  onChildToggle,
  onChildOpen,
}: {
  item: CacheItem;
  dirPath: string;
  depth: number;
  dirLists: Record<string, ChildEntry[]>;
  expanded: Set<string>;
  loading: Set<string>;
  errors: Record<string, string>;
  childOn: (item: CacheItem, c: ChildEntry) => boolean;
  onDirExpand: (item: CacheItem, dirPath: string) => void;
  onChildToggle: (item: CacheItem, dirPath: string, c: ChildEntry) => void;
  onChildOpen: (item: CacheItem, c: ChildEntry) => void;
}) {
  const key = dirCacheKey(item.id, dirPath);
  const list = dirLists[key] ?? [];
  const isLoading = loading.has(key);
  const error = errors[key];
  const selectable = item.selectable !== false;

  return (
    <div className={depth > 0 ? "ml-3 border-l border-border pl-2" : ""}>
      {isLoading && <div className="py-2 text-xs text-text-muted">{t("读取中…")}</div>}
      {!isLoading && error && <div className="py-2 text-xs text-destructive">{error}</div>}
      {!isLoading && !error && list.length === 0 && (
        <div className="py-2 text-xs text-text-muted">{t("没有可列出的文件")}</div>
      )}
      {list.map((c) => {
        const dirOpen = expanded.has(dirCacheKey(item.id, c.path));
        return (
          <div key={c.key}>
            <div className="flex h-9 items-center gap-3 rounded-lg px-2 hover:bg-surface-2">
              {!selectable ? (
                <button
                  type="button"
                  onClick={(e) => {
                    e.stopPropagation();
                    lockedToast(item);
                  }}
                  aria-label={t("该项不可选中，查看原因")}
                  title={t("该项不可选中，查看原因")}
                  className="focus-ring flex h-4 w-4 shrink-0 items-center justify-center rounded-[3px] border border-dashed opacity-50 hover:opacity-100"
                  style={{ borderColor: "var(--border-strong)" }}
                >
                  <Lock size={10} className="text-text-muted" aria-hidden="true" />
                </button>
              ) : c.isDir ? (
                <span className="h-4 w-4 shrink-0" aria-hidden="true" />
              ) : (
                <TriStateCheckbox
                  checked={childOn(item, c)}
                  onChange={() => onChildToggle(item, dirPath, c)}
                  label={t("选择 {n}", { n: c.name })}
                />
              )}
              {c.isDir ? (
                <button
                  type="button"
                  onClick={() => onDirExpand(item, c.path)}
                  aria-expanded={dirOpen}
                  className="focus-ring flex min-w-0 flex-1 items-center gap-2 text-left text-sm"
                >
                  <ChevronRight
                    size={12}
                    className={dirOpen ? "rotate-90 transition-transform" : "transition-transform"}
                  />
                  <Folder size={14} className="shrink-0 text-text-muted" />
                  <span className="truncate">{c.name}</span>
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => onChildOpen(item, c)}
                  className="focus-ring flex min-w-0 flex-1 items-center gap-2 text-left text-sm"
                >
                  <FileText size={14} className="shrink-0 text-text-muted" />
                  <span className="truncate">{c.name}</span>
                </button>
              )}
              <span className="text-xs text-text-muted">{t("{n} 项", { n: formatCount(c.itemCount) })}</span>
              <SizeText bytes={c.sizeBytes} className="w-24 text-right" />
            </div>
            {c.isDir && dirOpen && (
              <ChildRows
                item={item}
                dirPath={c.path}
                depth={depth + 1}
                dirLists={dirLists}
                expanded={expanded}
                loading={loading}
                errors={errors}
                childOn={childOn}
                onDirExpand={onDirExpand}
                onChildToggle={onChildToggle}
                onChildOpen={onChildOpen}
              />
            )}
          </div>
        );
      })}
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
function ExplanationPanel({ explanation }: { explanation?: Explanation }) {
  if (!explanation) return null;
  const rows: [string, string][] = [
    [t("是什么"), explanation.what],
    [t("用途"), explanation.purpose],
    [t("风险"), explanation.risk],
    [t("不删影响"), explanation.keepImpact],
  ];
  // Show AI source tag and status info
  const sourceTag = explanation.source === "ai" ? <span>{t("AI 生成")}</span> : <span>{t("规则")}</span>;
  // Render AI status/error if present (from extended Explanation type with aiStatus/aiError)
  const aiExtra = explanation.aiStatus || explanation.aiError
    ? <div key="ai-extra" className="mt-2 p-2 bg-surface-3 rounded text-2xs text-text-muted">
        {explanation.aiStatus && <div>{t("AI 状态")}: {explanation.aiStatus}</div>}
        {explanation.aiError && <div>{t("AI 错误")}: {explanation.aiError}</div>}
      </div>
    : null;
  return (
    <div className="mt-2 rounded-lg border border-border bg-surface-2 p-3">
      <div className="mb-1.5 flex items-center justify-between">
        <span className="text-2xs font-semibold text-text">{t("逐项说明")}</span>
        <span className="rounded bg-surface-3 px-1.5 py-0.5 text-3xs text-text-muted">
          {sourceTag}
        </span>
      </div>
      {rows.map(([label, value]) => (
        <div key={label} className="flex gap-2 py-0.5 text-2xs">
          <span className="w-14 shrink-0 text-text-muted">{label}</span>
          <span className="text-text-secondary">{value || "—"}</span>
        </div>
      ))}
      {aiExtra}
    </div>
  );
}

function TargetInfo({ target }: { target: Target }) {
  const { item, child } = target;
  const [copied, setCopied] = useState(false);
  const [elevateConfirm, setElevateConfirm] = useState(false);
  const [elevating, setElevating] = useState(false);
  const guide = item.guide ?? [];
  const cmdText = guide.map((a) => (/\s/.test(a) ? JSON.stringify(a) : a)).join(" ");
  // 与后端闸门一致：只有 system 类 measure_only + no_path_delete 项可提权。
  const canElevate = item.risk === "measure_only" && item.noPathDelete === true && guide.length > 0;

  const doElevate = async () => {
    setElevating(true);
    try {
      const r = await runElevatedGuide(item.id, true);
      showToast(r.message || "执行完成", r.ok ? "success" : "error");
      if (r.ok) setElevateConfirm(false);
    } catch (e) {
      showToast(`提权执行失败：${String(e)}`, "error");
    } finally {
      setElevating(false);
    }
  };
  if (child) {
    return (
      <div className="flex flex-col">
        <InfoRow label={t("名称")} value={child.name} />
        <InfoRow label={t("类型")} value={child.isDir ? t("文件夹") : t("文件")} />
        <InfoRow label={t("路径")} value={<span className="font-mono text-xs">{child.path}</span>} />
        <InfoRow label={t("大小")} value={formatBytes(child.sizeBytes)} />
        <InfoRow label={t("包含")} value={t("{n} 个文件/文件夹", { n: formatCount(child.itemCount) })} />
        <InfoRow label={t("所属项")} value={item.displayName} />
        <InfoRow label={t("数据类型")} value={<TypePill value={item.kind} />} />
        <InfoRow label={t("可再生性")} value={<RegenerabilityPill value={item.regenerability} />} />
        <InfoRow label={t("风险等级")} value={item.risk ?? "—"} />
        {item.impactWarning && (
          <InfoRow label={t("清理后果")} value={
            <span className="text-xs text-amber-600 dark:text-amber-400 font-medium">{item.impactWarning}</span>
          } />
        )}
        <InfoRow label={t("删除影响")} value={item.deleteEffect || "—"} />
        <ExplanationPanel explanation={item.explanation ? { ...item.explanation, aiStatus: item.aiStatus, aiError: item.aiError } : undefined} />
      </div>
    );
  }
  return (
    <>
      <div className="flex flex-col">
      <InfoRow label={t("项大小")} value={formatBytes(item.bytes)} />
      <InfoRow label={t("文件数")} value={t("{n} 个", { n: formatCount(item.fileCount) })} />
      <InfoRow label={t("最近使用")} value={formatDaysAgo(item.lastUsedDaysAgo)} />
      <InfoRow label={t("数据类型")} value={<TypePill value={item.kind} />} />
      <InfoRow label={t("可再生性")} value={<RegenerabilityPill value={item.regenerability} />} />
      <InfoRow label={t("风险等级")} value={item.risk ?? "—"} />
      {item.impactWarning && (
        <InfoRow label={t("清理后果")} value={
          <span className="text-xs text-amber-600 dark:text-amber-400 font-medium">{item.impactWarning}</span>
        } />
      )}
      <InfoRow label={t("删除影响")} value={item.deleteEffect || "—"} />
      <ExplanationPanel explanation={item.explanation} />
      {guide.length > 0 && (
        <InfoRow
          label={t("官方命令")}
          value={
            <div className="flex flex-col items-end gap-1">
              <code className="break-all font-mono text-xs">
                {guide.map((a) => (/\s/.test(a) ? JSON.stringify(a) : a)).join(" ")}
              </code>
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  void navigator.clipboard.writeText(cmdText).then(() => {
                    setCopied(true);
                    window.setTimeout(() => setCopied(false), 1500);
                  });
                }}
              >
                {copied ? t("已复制") : t("复制官方命令")}
              </Button>
              {canElevate && (
                <Button variant="danger" size="sm" onClick={() => setElevateConfirm(true)}>
                  以管理员权限执行
                </Button>
              )}
            </div>
          }
        />
      )}
      <InfoRow
        label={t("路径")}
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

      <Modal open={elevateConfirm} onClose={() => setElevateConfirm(false)} label="提权执行确认" width={460}>
        <h2 className="text-base font-semibold">以管理员权限执行官方命令？</h2>
        <p className="mt-3 text-sm text-text-secondary">
          将由操作系统弹出授权对话框，执行以下已审核的规则命令：
        </p>
        <code className="mt-2 block break-all rounded bg-surface-2 p-2 font-mono text-xs">{cmdText}</code>
        <p className="mt-2 text-xs text-text-muted">
          此操作不经过路径删除通道，也不影响你的勾选。系统级清理不可撤销，请先确认命令含义。
        </p>
        <div className="mt-5 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setElevateConfirm(false)} disabled={elevating}>
            取消
          </Button>
          <Button variant="danger" onClick={() => void doElevate()} disabled={elevating}>
            {elevating ? "执行中…" : "确认执行"}
          </Button>
        </div>
      </Modal>
    </>
  );
}
