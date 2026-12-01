import { useCallback, useEffect, useState } from "react";
import { CheckCircle2, ChevronDown, ChevronRight, Loader2, RefreshCw, Trash2, Undo2 } from "lucide-react";
import { Button } from "@/components/Button";
import { Drawer } from "@/components/Drawer";
import { EmptyState } from "@/components/EmptyState";
import { formatBytes } from "@/lib/format";
import { useT } from "@/lib/i18n";
import { useSettingsStore } from "@/stores/settingsStore";
import { useToastStore } from "@/stores/toastStore";
import {
  appSize,
  fetchInstalledApps,
  undoUninstall,
  uninstallApp,
  type InstalledApp,
  type UninstallResult,
} from "@/services/api";

/**
 * 应用卸载页（系统维护模块 M4，docs/sysmaint-design.md §3.4）。
 * 本体 + 残留列清单（可逐项取消勾选）→ 确认抽屉 → 回收站。
 * 运行中/受保护应用只展示不可卸载；后端对清单外路径拒绝（双保险）。
 */
export function UninstallView() {
  const settings = useSettingsStore((s) => s.settings);
  const tt = useT();
  const showToast = useToastStore((s) => s.show);

  const enabled = settings.sysmaintUninstall === true;
  const [apps, setApps] = useState<InstalledApp[]>([]);
  const [denied, setDenied] = useState(false);
  const [loading, setLoading] = useState(false);
  const [expanded, setExpanded] = useState<string | null>(null); // 展开残留列表的应用 path
  const [sizes, setSizes] = useState<Record<string, number>>({});
  // 卸载目标：app path + 勾选的残留路径
  const [target, setTarget] = useState<InstalledApp | null>(null);
  const [checked, setChecked] = useState<Set<string>>(new Set());
  const [running, setRunning] = useState(false);
  const [lastResult, setLastResult] = useState<UninstallResult | null>(null);
  const [undoing, setUndoing] = useState(false);
  const [justUninstalled, setJustUninstalled] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = await fetchInstalledApps();
      setDenied(list.denied);
      setApps(list.apps);
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setLoading(false);
    }
  }, [showToast]);

  useEffect(() => {
    if (enabled) void load();
  }, [enabled, load]);

  /** 惰性取大小：首次展开或点击统计时调用。 */
  const loadSize = useCallback(
    async (path: string) => {
      if (sizes[path] !== undefined) return;
      const v = await appSize(path);
      setSizes((prev) => ({ ...prev, [path]: v }));
    },
    [sizes],
  );

  const openConfirm = useCallback(
    (app: InstalledApp) => {
      setTarget(app);
      setChecked(new Set(app.leftovers.map((l) => l.path))); // 残留默认全选，可逐项取消
      void loadSize(app.path);
    },
    [loadSize],
  );

  const runUninstall = useCallback(async () => {
    if (!target) return;
    setRunning(true);
    try {
      const result = await uninstallApp(target.path, [...checked]);
      setLastResult(result);
      setTarget(null);
      if (result.deletedCount > 0) {
        setJustUninstalled(true);
        setTimeout(() => setJustUninstalled(false), 1300);
        showToast(tt("已卸载 {n} 项，可从回收站还原", { n: result.deletedCount }));
        void load();
      } else if (result.failedCount > 0) {
        showToast(tt("卸载失败，见逐项原因"), "error");
      } else {
        showToast(tt("没有项被移除"), "info");
      }
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setRunning(false);
    }
  }, [target, checked, load, showToast, tt]);

  const runUndo = useCallback(async () => {
    if (!lastResult?.taskId) return;
    setUndoing(true);
    try {
      const ok = await undoUninstall(lastResult.taskId);
      showToast(ok ? tt("已从回收站还原") : tt("还原失败：回收站可能已被清空"), ok ? "success" : "error");
      if (ok) void load();
    } finally {
      setUndoing(false);
    }
  }, [lastResult, load, showToast, tt]);

  if (!enabled) {
    return (
      <EmptyState
        title={tt("应用卸载未开启")}
        description={tt("开启后，这里会列出已安装应用与卸载残留。删除一律进回收站，可撤销。")}
        actionLabel={tt("启用应用卸载")}
        onAction={() => useSettingsStore.getState().update("sysmaintUninstall", true)}
      />
    );
  }

  if (denied) {
    return (
      <EmptyState
        title={tt("应用卸载未开启")}
        description={tt("请在设置的「系统维护」分区开启后重试。")}
        actionLabel={tt("启用应用卸载")}
        onAction={() => useSettingsStore.getState().update("sysmaintUninstall", true)}
      />
    );
  }

  return (
    <div className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold">{tt("应用卸载")}</h1>
          <p className="mt-0.5 text-xs text-text-muted">
            {loading
              ? tt("正在扫描应用…")
              : tt("{n} 个应用 · 运行中的应用不可卸载", { n: apps.length })}
          </p>
        </div>
        <div className="flex items-center gap-2">
          {lastResult?.undoable && (
            <Button variant="ghost" icon={Undo2} size="sm" spinning={undoing} disabled={undoing} onClick={() => void runUndo()}>
              {undoing ? tt("撤销中…") : tt("撤销上次卸载")}
            </Button>
          )}
          {justUninstalled && (
            <span className="inline-flex items-center gap-1 rounded-full bg-green-500/10 px-2 py-1 text-xs text-green-600 animate-in fade-in zoom-in-95">
              <CheckCircle2 size={13} />
              {tt("已卸载")}
            </span>
          )}
          <Button variant="secondary" icon={RefreshCw} size="sm" spinning={loading} disabled={loading} onClick={() => void load()}>
            {tt("重新扫描")}
          </Button>
        </div>
      </div>

      <div className="card divide-y divide-border/60 overflow-hidden">
        {apps.map((app) => {
          const open = expanded === app.path;
          const blocked = app.running || app.protected;
          return (
            <div key={app.path}>
              <div className="flex min-h-[var(--row-h-lg)] items-center justify-between gap-6 px-5 py-3.5">
                <button
                  type="button"
                  className="flex min-w-0 flex-1 items-center gap-2 text-left"
                  onClick={() => {
                    const next = open ? null : app.path;
                    setExpanded(next);
                    if (next) void loadSize(app.path);
                  }}
                >
                  {open ? <ChevronDown className="size-4 shrink-0 text-text-muted" /> : <ChevronRight className="size-4 shrink-0 text-text-muted" />}
                  <span className="min-w-0">
                    <span className="flex items-center gap-2">
                      <span className="truncate font-medium">{app.name}</span>
                      {app.running && (
                        <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-2xs text-amber-600 dark:text-amber-400">{tt("运行中")}</span>
                      )}
                      {app.protected && (
                        <span className="rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">{tt("受保护")}</span>
                      )}
                      {app.leftovers.length > 0 && (
                        <span className="rounded bg-accent/10 px-1.5 py-0.5 text-2xs text-accent">
                          {tt("{n} 项残留", { n: app.leftovers.length })}
                        </span>
                      )}
                    </span>
                    <span className="mt-0.5 block truncate text-2xs text-text-muted">
                      {app.bundleId}
                      {app.version ? ` · ${app.version}` : ""}
                      {sizes[app.path] !== undefined ? ` · ${formatBytes(sizes[app.path])}` : ""}
                    </span>
                  </span>
                </button>
                <div className="shrink-0">
                  {blocked ? (
                    <span className="text-2xs text-text-muted">
                      {app.running ? tt("请先退出应用") : tt("不可卸载")}
                    </span>
                  ) : (
                    <Button variant="ghost" icon={Trash2} size="sm" onClick={() => openConfirm(app)}>
                      {tt("卸载")}
                    </Button>
                  )}
                </div>
              </div>
              {/* 展开的残留列表：完整路径可下钻（信任模型：必须可下钻到路径）。 */}
              {open && app.leftovers.length > 0 && (
                <div className="border-t border-border/40 bg-surface-2/40 px-5 py-2">
                  {app.leftovers.map((l) => (
                    <div key={l.path} className="flex items-center justify-between gap-4 py-1 text-xs">
                      <code className="truncate font-mono text-2xs text-text-secondary" title={l.path}>
                        {l.path}
                      </code>
                      <span className="shrink-0 text-2xs text-text-muted">{l.location}</span>
                    </div>
                  ))}
                </div>
              )}
              {open && app.leftovers.length === 0 && (
                <div className="border-t border-border/40 bg-surface-2/40 px-5 py-3 text-xs text-text-muted">
                  {tt("未发现残留")}
                </div>
              )}
            </div>
          );
        })}
        {apps.length === 0 && !loading && (
          <div className="px-5 py-10 text-center text-sm text-text-muted">{tt("没有发现已安装应用")}</div>
        )}
      </div>

      {/* 确认抽屉：本体 + 勾选残留（与主清理清单同款交互；destructive 语义由文案承担）。 */}
      <Drawer open={target !== null} onClose={() => setTarget(null)} title={tt("确认卸载")}>
        {target && (
          <div className="flex min-h-0 flex-1 flex-col">
            <div className="min-h-0 flex-1 overflow-auto px-5 py-4">
              <div className="mb-3 rounded-lg bg-surface-2 px-3 py-2 text-xs text-text-secondary">
                {tt("全部经系统回收站删除，可撤销。卸载进行中的应用会被后端拒绝。")}
              </div>
              <label className="flex items-start gap-3 border-b border-border/60 py-3">
                <input
                  type="checkbox"
                  checked
                  disabled
                  className="mt-1"
                  aria-label={target.name}
                />
                <span className="min-w-0">
                  <span className="block font-medium">{target.name}</span>
                  <code className="block truncate text-2xs text-text-muted">{target.path}</code>
                </span>
              </label>
              {target.leftovers.map((l) => (
                <label key={l.path} className="flex items-start gap-3 border-b border-border/60 py-3">
                  <input
                    type="checkbox"
                    checked={checked.has(l.path)}
                    onChange={(e) =>
                      setChecked((prev) => {
                        const next = new Set(prev);
                        if (e.target.checked) next.add(l.path);
                        else next.delete(l.path);
                        return next;
                      })
                    }
                    className="mt-1"
                    aria-label={l.path}
                  />
                  <span className="min-w-0">
                    <span className="block text-sm">{l.location}</span>
                    <code className="block truncate text-2xs text-text-muted">{l.path}</code>
                  </span>
                </label>
              ))}
              {target.leftovers.length === 0 && (
                <div className="py-3 text-xs text-text-muted">{tt("未发现残留，仅移除应用本体")}</div>
              )}
            </div>
            <div className="flex justify-end gap-2 border-t border-border px-5 py-4">
              <Button variant="ghost" onClick={() => setTarget(null)}>
                {tt("取消")}
              </Button>
              <Button
                variant="primary"
                icon={running ? Loader2 : Trash2}
                spinning={running}
                disabled={running}
                onClick={() => void runUninstall()}
              >
                {running ? tt("卸载中…") : tt("卸载（{n} 项）", { n: 1 + checked.size })}
              </Button>
            </div>
          </div>
        )}
      </Drawer>
    </div>
  );
}
