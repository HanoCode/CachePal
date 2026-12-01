import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Trash2 } from "lucide-react";
import { Button } from "@/components/Button";
import { Drawer } from "@/components/Drawer";
import { EmptyState } from "@/components/EmptyState";
import { useT } from "@/lib/i18n";
import { useSettingsStore } from "@/stores/settingsStore";
import { useToastStore } from "@/stores/toastStore";
import { deleteRegistryEntries, scanRegistry, type RegistryScan } from "@/services/api";
import { BrandMark } from "@/components/BrandMark";

/**
 * 注册表清理页（系统维护模块 M6，仅 Windows；docs/sysmaint-design.md §3.5）。
 * 只扫 HKCR\Applications 文件关联残留（铁证四条件全过才列出）；删除前自动
 * reg.exe export 备份，备份失败整批拒绝；.reg 双击可导入恢复。
 */
export function RegistryView() {
  const settings = useSettingsStore((s) => s.settings);
  const tt = useT();
  const showToast = useToastStore((s) => s.show);

  const enabled = settings.sysmaintRegistry === true;
  const [scan, setScan] = useState<RegistryScan | null>(null);
  const [loading, setLoading] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [deleting, setDeleting] = useState(false);
  // 删除完成后的短暂终态反馈（按钮/icon 过渡）
  const [, setJustDeleted] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await scanRegistry();
      setScan(res);
      setSelected(new Set()); // 重扫后清空勾选（清单可能已变化）
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setLoading(false);
    }
  }, [showToast]);

  useEffect(() => {
    if (enabled) void load();
  }, [enabled, load]);

  const entries = scan?.entries ?? [];
  const selectedEntries = entries.filter((e) => selected.has(e.name));

  const runDelete = useCallback(async () => {
    setDeleting(true);
    try {
      const res = await deleteRegistryEntries([...selected]);
      setConfirmOpen(false);
      if (res.ok) {
        setJustDeleted(true);
        showToast(tt("已删除 {n} 个条目；备份 .reg 可双击导入恢复", { n: selected.size }));
        setTimeout(() => setJustDeleted(false), 1400);
        void load();
      } else {
        showToast(res.message ?? tt("删除失败"), "error");
      }
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setDeleting(false);
    }
  }, [selected, load, showToast, tt]);

  if (!enabled) {
    return (
      <EmptyState
        title={tt("注册表清理未开启")}
        description={tt("开启后，这里会扫描 Windows 文件关联残留。删除前自动导出 .reg 备份，备份失败不会删除任何键。")}
        actionLabel={tt("启用注册表清理")}
        onAction={() => useSettingsStore.getState().update("sysmaintRegistry", true)}
      />
    );
  }

  return (
    <div className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold">{tt("注册表清理")}</h1>
          <p className="mt-0.5 text-xs text-text-muted">
            {loading
              ? tt("正在扫描…")
              : tt("{n} 条残留 · 只扫文件关联，不碰系统关键区域", { n: entries.length })}
          </p>
        </div>
                {/* 扫描过程态：扫描中显示点阵 + BrandMark 装饰 */}
        {loading && (
          <div className="flex items-center gap-1.5 mb-2 text-xs text-text-muted">
            <BrandMark variant="sweep" size={14} />
            <span className="loading-dot">.</span>
            <span className="loading-dot">.</span>
            <span className="loading-dot">.</span>
          </div>
        )}

        <div className="flex items-center gap-2">
          <Button variant="secondary" icon={RefreshCw} size="sm" spinning={loading} disabled={loading} onClick={() => void load()}>
            {tt("重新扫描")}
          </Button>
          <Button
            variant="primary"
            icon={Trash2}
            size="sm"
            disabled={selected.size === 0 || deleting}
            onClick={() => setConfirmOpen(true)}
          >
            {tt("清理（{n}）", { n: selected.size })}
          </Button>
        </div>
      </div>

      {scan?.truncated && (
        <div className="mb-3 rounded-lg bg-surface-2 px-4 py-2.5 text-xs text-text-secondary">
          {tt("残留条目较多，清理后重新扫描可继续发现")}
        </div>
      )}

      <div className="card divide-y divide-border/60 overflow-hidden">
        {entries.map((e) => (
          <label key={e.name} className="flex min-h-[var(--row-h-lg)] cursor-pointer items-center gap-4 px-5 py-3.5">
            <input
              type="checkbox"
              checked={selected.has(e.name)}
              onChange={(ev) =>
                setSelected((prev) => {
                  const next = new Set(prev);
                  if (ev.target.checked) next.add(e.name);
                  else next.delete(e.name);
                  return next;
                })
              }
              className="shrink-0"
              aria-label={e.name}
            />
            <span className="min-w-0 flex-1">
              <span className="block truncate font-medium">{e.name}</span>
              <span className="mt-0.5 block truncate text-2xs text-text-muted">{e.issue}</span>
              <code className="mt-0.5 block truncate font-mono text-2xs text-text-secondary">{e.path}</code>
            </span>
            {(e.relatedPaths?.length ?? 0) > 0 && (
              <span className="shrink-0 text-2xs text-text-muted">
                {tt("关联 {n} 键", { n: e.relatedPaths!.length + 1 })}
              </span>
            )}
          </label>
        ))}
        {entries.length === 0 && !loading && (
          <div className="px-5 py-10 text-center text-sm text-text-muted">
            {tt("未发现文件关联残留")}
          </div>
        )}
      </div>

      {/* 确认抽屉：备份先行说明 + 勾选清单（destructive 语义由文案与描边按钮承担）。 */}
      <Drawer open={confirmOpen} onClose={() => setConfirmOpen(false)} title={tt("确认清理注册表条目")}>
        <div className="flex min-h-0 flex-1 flex-col">
          <div className="min-h-0 flex-1 overflow-auto px-5 py-4">
            <div className="mb-3 rounded-lg bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-400">
              {tt(
                "注册表键无法进回收站：删除前会先导出 .reg 备份，备份失败将拒绝删除。如需恢复，双击备份文件即可。",
              )}
            </div>
            {selectedEntries.map((e) => (
              <div key={e.name} className="border-b border-border/60 py-3">
                <div className="text-sm font-medium">{e.name}</div>
                <code className="mt-0.5 block truncate font-mono text-2xs text-text-muted">{e.path}</code>
                <div className="mt-0.5 truncate text-2xs text-text-muted">{e.issue}</div>
              </div>
            ))}
          </div>
          <div className="flex justify-end gap-2 border-t border-border px-5 py-4">
            <Button variant="ghost" onClick={() => setConfirmOpen(false)}>
              {tt("取消")}
            </Button>
            <Button variant="primary" icon={Trash2} disabled={deleting} onClick={() => void runDelete()}>
              {tt("备份并删除（{n}）", { n: selectedEntries.length })}
            </Button>
          </div>
        </div>
      </Drawer>
    </div>
  );
}
