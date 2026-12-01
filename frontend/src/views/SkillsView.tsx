import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useScrollFade } from "@/lib/useScrollFade";
import {
  Blocks,
  RefreshCw,
  Trash2,
  Link2,
  Link2Off,
  Copy,
  GitCompareArrows,
  FileWarning,
  Check,
  AlertTriangle,
  ChevronLeft,
  ChevronRight,
  Undo2,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { SkillInfo, SkillIssue, SkillTrashResult } from "@/services/types";
import { useSkillsStore } from "@/stores/skillsStore";
import { useSettingsStore } from "@/stores/settingsStore";
import { trashSkills, undoSkillTrash, openPath } from "@/services/api";
import { useToastStore } from "@/stores/toastStore";
import { SizeText } from "@/components/SizeText";
import { Button } from "@/components/Button";
import { Drawer } from "@/components/Drawer";
import { Modal } from "@/components/Modal";
import { EmptyState } from "@/components/EmptyState";
import { formatBytes } from "@/lib/format";
import { useT } from "@/lib/i18n";

/** 问题标记的图标与文案。 */
const ISSUE_META: Record<SkillIssue, { icon: LucideIcon; label: string; tone: string }> = {
  broken_link: { icon: Link2Off, label: "失效软链", tone: "text-destructive" },
  no_meta: { icon: FileWarning, label: "缺 SKILL.md", tone: "text-destructive" },
  duplicate: { icon: Copy, label: "重复副本", tone: "text-accent" },
  diverged: { icon: GitCompareArrows, label: "内容分叉", tone: "text-destructive" },
};

/** 目录名 → 展示名（取路径最后一段，~/.claude/skills → Claude）。 */
function dirLabel(dir: string): string {
  const seg = dir.split("/").filter(Boolean);
  const home = seg.indexOf("skills");
  return home > 0 ? seg[home - 1] : dir;
}

/** 单个技能行：勾选框 + 名称 + 元信息 + 问题标记 + 打开目录。 */
function SkillRow({
  skill,
  checked,
  onToggle,
  onOpen,
  onOpenDetail,
}: {
  skill: SkillInfo;
  checked: boolean;
  onToggle: (v: boolean) => void;
  onOpen: () => void;
  onOpenDetail: () => void;
}) {
  const tt = useT();
  return (
    <div className="flex items-center gap-3 border-b border-border px-4 py-3 last:border-b-0">
      <input
        type="checkbox"
        checked={checked}
        onChange={(e) => onToggle(e.target.checked)}
        aria-label={tt("选择技能 {name}", { name: skill.name })}
        className="focus-ring h-4 w-4 shrink-0 cursor-pointer accent-accent"
      />
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          {skill.link ? (
            skill.linkValid ? (
              <Link2 size={14} className="shrink-0 text-text-muted" />
            ) : (
              <Link2Off size={14} className="shrink-0 text-destructive" />
            )
          ) : (
            <Blocks size={14} className="shrink-0 text-text-muted" />
          )}
          <button
            type="button"
            onClick={onOpenDetail}
            title={tt("查看详情")}
            className="focus-ring interactive truncate text-sm font-medium hover:text-accent"
          >
            {skill.name}
          </button>
          <span className="shrink-0 rounded-full bg-surface-2 px-2 py-0.5 text-2xs text-text-muted">
            {dirLabel(skill.dir)}
          </span>
          {skill.link && (
            <span className="shrink-0 truncate font-mono text-2xs text-text-muted" title={skill.linkTarget}>
              → {skill.linkTarget}
            </span>
          )}
        </div>
        {skill.description && (
          <div className="mt-0.5 truncate text-xs text-text-secondary" title={skill.description}>
            {skill.description}
          </div>
        )}
        <div className="mt-1 flex flex-wrap items-center gap-1.5">
          {skill.issues.map((iss) => {
            const meta = ISSUE_META[iss];
            if (!meta) return null;
            const Icon = meta.icon;
            return (
              <span key={iss} className={`inline-flex items-center gap-1 text-2xs ${meta.tone}`}>
                <Icon size={11} /> {tt(meta.label)}
              </span>
            );
          })}
          {!skill.link && skill.sizeBytes > 0 && (
            <span className="text-2xs text-text-muted">
              {formatBytes(skill.sizeBytes)} · {skill.fileCount} {tt("个文件")}
            </span>
          )}
          {skill.link && !skill.linkValid && (
            <span className="text-2xs text-destructive">{tt("目标不存在")}</span>
          )}
        </div>
      </div>
      <button
        type="button"
        onClick={onOpen}
        className="focus-ring interactive shrink-0 rounded-lg px-2 py-1 text-2xs text-text-muted hover:bg-surface-2 hover:text-text"
        title={skill.path}
      >
        {tt("打开目录")}
      </button>
    </div>
  );
}

/** 技能详情弹窗：只读元信息。宽度适中，长路径在弹窗内换行，超高时由 Modal 滚动。 */
function SkillDetailModal({ skill, onClose }: { skill: SkillInfo | null; onClose: () => void }) {
  const tt = useT();
  const rows: { label: string; value: ReactNode }[] = [];
  if (skill) {
    rows.push(
      { label: tt("路径"), value: <span className="break-all font-mono text-2xs">{skill.path}</span> },
      { label: tt("所在目录"), value: <span className="break-all font-mono text-2xs">{skill.dir}</span> },
      { label: tt("类型"), value: skill.link ? tt("软链") : tt("实体目录") },
    );
    if (skill.link) {
      rows.push(
        { label: tt("链接目标"), value: <span className="break-all font-mono text-2xs">{skill.linkTarget || "-"}</span> },
        {
          label: tt("链接状态"),
          value: skill.linkValid ? tt("有效") : <span className="text-destructive">{tt("目标不存在")}</span>,
        },
      );
    } else {
      rows.push({ label: tt("大小"), value: formatBytes(skill.sizeBytes) });
      rows.push({ label: tt("文件数"), value: String(skill.fileCount) });
    }
    if (skill.hash) {
      rows.push({ label: tt("哈希"), value: <span className="break-all font-mono text-2xs">{skill.hash}</span> });
    }
    if (skill.modified) rows.push({ label: tt("修改时间"), value: skill.modified });
    if (skill.installedAt) rows.push({ label: tt("安装时间"), value: skill.installedAt });
  }

  return (
    <Modal open={!!skill} onClose={onClose} label={tt("技能详情")} width={640}>
      {skill && (
        <div className="flex flex-col gap-4">
          <div className="pr-8">
            <h2 className="text-lg font-semibold">{skill.name}</h2>
            <p className="mt-0.5 text-xs text-text-muted">{dirLabel(skill.dir)}</p>
          </div>
          {skill.description && (
            <p className="rounded-lg bg-surface-2 p-3 text-xs leading-normal text-text-secondary">
              {skill.description}
            </p>
          )}
          {(skill.issues ?? []).length > 0 && (
            <div className="flex flex-wrap gap-2">
              {(skill.issues ?? []).map((iss) => {
                const meta = ISSUE_META[iss];
                if (!meta) return null;
                const Icon = meta.icon;
                return (
                  <span key={iss} className={`inline-flex items-center gap-1 text-2xs ${meta.tone}`}>
                    <Icon size={12} /> {tt(meta.label)}
                  </span>
                );
              })}
            </div>
          )}
          <dl className="grid grid-cols-[76px_minmax(0,1fr)] gap-x-3 gap-y-2 text-xs">
            {rows.map((r) => (
              <div key={r.label} className="contents">
                <dt className="text-text-muted">{r.label}</dt>
                <dd className="min-w-0 text-text">{r.value}</dd>
              </div>
            ))}
          </dl>
          <div className="flex justify-end">
            <Button variant="secondary" size="sm" icon={Blocks} onClick={() => void openPath(skill.dir)}>
              {tt("打开目录")}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  );
}

/**
 * 技能页：清单 + 问题标记 + 安全移除。
 * 只做清理器的裁剪版：不安装、不升级、不分发（那是 skills-manager 的领域）。
 * 移除一律经系统回收站，可从「本次移除结果」撤销。
 */
export function SkillsView() {
  const scrollRef = useScrollFade<HTMLDivElement>();
  const tt = useT();
  const { list, loading, error, load } = useSkillsStore();
  const settings = useSettingsStore((s) => s.settings);
  const showToast = useToastStore((s) => s.show);

  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [cleaning, setCleaning] = useState(false);
  const [lastResult, setLastResult] = useState<SkillTrashResult | null>(null);
  const [undoing, setUndoing] = useState(false);
  const [pageSize, setPageSize] = useState(20);
  const [page, setPage] = useState(1);
  const [detailSkill, setDetailSkill] = useState<SkillInfo | null>(null);

  // 功能开关关闭时不请求清单（后端同样会返回空清单，双保险）。
  const enabled = settings.skillsManagement !== false;

  useEffect(() => {
    if (enabled) void load();
  }, [enabled, load]);

  const skills = list?.skills ?? [];
  const totalBytes = list?.totalBytes ?? 0;
  const totalPages = Math.max(1, Math.ceil(skills.length / pageSize));
  const currentPage = Math.min(page, totalPages);
  const pageSkills = skills.slice((currentPage - 1) * pageSize, currentPage * pageSize);
  const selectedPaths = useMemo(() => skills.filter((s) => selected.has(s.path)), [skills, selected]);
  const selectedBytes = selectedPaths.reduce((a, s) => a + (s.link ? 0 : s.sizeBytes), 0);

  const toggle = (path: string, v: boolean) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (v) next.add(path);
      else next.delete(path);
      return next;
    });
  };
  const toggleAll = (v: boolean) => {
    setSelected(v ? new Set(skills.map((s) => s.path)) : new Set());
  };
  const allChecked = skills.length > 0 && selected.size === skills.length;

  const runTrash = async () => {
    setCleaning(true);
    try {
      const result = await trashSkills([...selected]);
      setLastResult(result);
      setConfirmOpen(false);
      setSelected(new Set());
      if (result.deletedCount > 0) {
        showToast(tt("已移除 {n} 项，可从回收站还原", { n: result.deletedCount }));
      } else if (result.failedCount > 0) {
        showToast(tt("移除失败，见逐项原因"), "error");
      } else {
        showToast(tt("没有项被移除"), "info");
      }
      await load();
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setCleaning(false);
    }
  };

  const runUndo = async () => {
    if (!lastResult?.taskID) return;
    setUndoing(true);
    try {
      const ok = await undoSkillTrash(lastResult.taskID);
      showToast(ok ? tt("已从回收站还原") : tt("还原失败：回收站可能已被清空"), ok ? "success" : "error");
      if (ok) {
        setLastResult(null);
        await load();
      }
    } finally {
      setUndoing(false);
    }
  };

  if (!enabled) {
    return (
      <EmptyState
        title={tt("技能管理未开启")}
        description={tt("开启后，这里会列出各 AI 工具技能目录中的技能。也可在设置的「AI 工具」分区调整扫描目录。")}
        actionLabel={tt("启用技能管理")}
        onAction={() => useSettingsStore.getState().update("skillsManagement", true)}
      />
    );
  }

  if (error) {
    return (
      <div className="flex flex-1 items-center justify-center">
        <div className="card max-w-md p-6 text-center text-sm text-destructive">{error}</div>
      </div>
    );
  }

  return (
    <div ref={scrollRef} className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold">{tt("技能")}</h1>
          <p className="mt-0.5 text-xs text-text-muted">
            {loading
              ? tt("正在扫描技能目录…")
              : tt("{n} 个技能 · 共 {size}（软链不计入）", { n: skills.length, size: formatBytes(totalBytes) })}
          </p>
        </div>
        <div className="flex items-center gap-2">
          {lastResult?.undoable && (
            <Button variant="ghost" icon={Undo2} size="sm" disabled={undoing} onClick={runUndo}>
              {tt("撤销上次移除")}
            </Button>
          )}
          <Button variant="secondary" icon={RefreshCw} size="sm" disabled={loading} onClick={() => void load()}>
            {tt("重新扫描")}
          </Button>
          <Button
            variant="primary"
            icon={Trash2}
            size="sm"
            disabled={selected.size === 0 || cleaning}
            onClick={() => setConfirmOpen(true)}
          >
            {tt("移到回收站")}
            {selected.size > 0 && ` (${selected.size})`}
          </Button>
        </div>
      </div>

      {loading && !list ? (
        <div className="card flex h-40 items-center justify-center text-sm text-text-muted">
          {tt("正在扫描技能目录…")}
        </div>
      ) : skills.length === 0 ? (
        <div className="card flex h-40 flex-col items-center justify-center gap-2 text-center">
          <Blocks size={20} className="text-text-muted" />
          <div className="text-sm text-text-muted">{tt("没有找到技能")}</div>
          <div className="text-xs text-text-muted">
            {tt("扫描目录可在设置的「AI 工具」分区调整")}
          </div>
        </div>
      ) : (
        <>
          <label className="mb-2 flex w-fit cursor-pointer items-center gap-2 text-xs text-text-secondary">
            <input
              type="checkbox"
              checked={allChecked}
              onChange={(e) => toggleAll(e.target.checked)}
              className="focus-ring h-4 w-4 cursor-pointer accent-accent"
            />
            {tt("全选")}
          </label>
          <div className="card overflow-hidden">
            {pageSkills.map((s) => (
              <SkillRow
                key={s.path}
                skill={s}
                checked={selected.has(s.path)}
                onToggle={(v) => toggle(s.path, v)}
                onOpen={() => void openPath(s.dir)}
                onOpenDetail={() => setDetailSkill(s)}
              />
            ))}
          </div>
          <div className="mt-3 flex flex-wrap items-center justify-between gap-3 text-xs text-text-muted">
            <label className="flex items-center gap-2">
              {tt("每页")}
              <select
                value={pageSize}
                onChange={(e) => {
                  setPageSize(Number(e.target.value));
                  setPage(1);
                }}
                className="focus-ring h-[var(--control-h)] rounded-lg border border-border bg-surface-2 px-2 text-xs text-text"
                aria-label={tt("每页显示数量")}
              >
                {[10, 20, 50, 100].map((n) => (
                  <option key={n} value={n}>
                    {n}
                  </option>
                ))}
              </select>
              {tt("条")}
            </label>
            <div className="flex items-center gap-2">
              <span>
                {skills.length === 0 ? 0 : (currentPage - 1) * pageSize + 1}-
                {Math.min(currentPage * pageSize, skills.length)} / {skills.length}
              </span>
              <Button
                variant="ghost"
                size="sm"
                icon={ChevronLeft}
                disabled={currentPage <= 1}
                onClick={() => setPage(currentPage - 1)}
                aria-label={tt("上一页")}
              />
              <span>
                {currentPage} / {totalPages}
              </span>
              <Button
                variant="ghost"
                size="sm"
                icon={ChevronRight}
                disabled={currentPage >= totalPages}
                onClick={() => setPage(currentPage + 1)}
                aria-label={tt("下一页")}
              />
            </div>
          </div>
          <p className="mt-3 text-xs text-text-muted">
            {tt("软链只移除链接本身，不动目标；实体目录若被其他技能目录引用，建议先处理引用再移除。所有移除进系统回收站，可撤销。")}
          </p>
        </>
      )}

      {/* 确认抽屉：列出将移除的技能（与主清理清单同款交互）。 */}
      <Drawer
        open={confirmOpen}
        onClose={() => setConfirmOpen(false)}
        title={tt("确认移除技能")}
      >
        <div className="flex h-full flex-col">
          <div className="border-b border-border px-5 py-4 text-sm text-text-secondary">
            {tt("以下 {n} 项将移入系统回收站（可撤销）：", { n: selectedPaths.length })}
          </div>
          <div className="min-h-0 flex-1 overflow-auto px-2">
            {selectedPaths.map((s) => (
              <div key={s.path} className="flex items-center justify-between gap-3 border-b border-border px-3 py-2.5 last:border-b-0">
                <div className="min-w-0">
                  <div className="truncate text-sm">{s.name}</div>
                  <div className="truncate text-2xs text-text-muted" title={s.path}>
                    {s.path}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-2 text-2xs text-text-muted">
                  {s.link && <span>{tt("软链")}</span>}
                  {!s.link && s.sizeBytes > 0 && <SizeText bytes={s.sizeBytes} />}
                </div>
              </div>
            ))}
          </div>
          <div className="flex items-center justify-between gap-3 border-t border-border p-4">
            <div className="flex items-center gap-1.5 text-2xs text-text-muted">
              <AlertTriangle size={12} />
              {tt("移除后相应工具不再加载这些技能")}
            </div>
            <div className="flex items-center gap-2">
              <Button variant="ghost" onClick={() => setConfirmOpen(false)}>
                {tt("取消")}
              </Button>
              <Button variant="primary" icon={Trash2} disabled={cleaning} onClick={() => void runTrash()}>
                {cleaning ? tt("移除中…") : tt("移到回收站")}
                {selectedBytes > 0 && ` · ${formatBytes(selectedBytes)}`}
              </Button>
            </div>
          </div>
        </div>
      </Drawer>

      {/* 移除完成后的逐项结果摘要（轻量，常驻底部）。 */}
      {lastResult && (lastResult.failedCount > 0 || lastResult.skippedCount > 0) && (
        <div className="card mt-4 p-4">
          <div className="mb-2 flex items-center gap-1.5 text-sm">
            <AlertTriangle size={14} className="text-destructive" />
            {tt("移除结果：{d} 项成功，{s} 项跳过，{f} 项失败", {
              d: lastResult.deletedCount,
              s: lastResult.skippedCount,
              f: lastResult.failedCount,
            })}
          </div>
          <div className="space-y-1">
            {lastResult.items
              .filter((i) => i.status !== "deleted")
              .slice(0, 8)
              .map((i, idx) => (
                <div key={`${i.path}-${idx}`} className="flex items-center gap-2 text-xs">
                  {i.status === "skipped" ? (
                    <ChevronRight size={12} className="text-text-muted" />
                  ) : (
                    <Check size={12} className={i.status === "failed" ? "text-destructive" : "text-regenerable"} />
                  )}
                  <span className="truncate font-mono text-2xs" title={i.path}>
                    {i.path}
                  </span>
                  <span className="shrink-0 text-2xs text-text-muted">{i.note}</span>
                </div>
              ))}
          </div>
        </div>
      )}

      <SkillDetailModal skill={detailSkill} onClose={() => setDetailSkill(null)} />
    </div>
  );
}
