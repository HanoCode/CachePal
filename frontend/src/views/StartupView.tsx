import { useCallback, useEffect, useState } from "react";
import { Power, RefreshCw, ShieldAlert } from "lucide-react";
import { Button } from "@/components/Button";
import { EmptyState } from "@/components/EmptyState";
import { useT } from "@/lib/i18n";
import { useSettingsStore } from "@/stores/settingsStore";
import { useToastStore } from "@/stores/toastStore";
import { fetchStartupItems, toggleStartupItem, type StartupItem } from "@/services/api";

/**
 * 开机启动项页（系统维护模块 M3，docs/sysmaint-design.md §3.3）。
 * macOS：用户级 LaunchAgents 可禁用/启用（launchctl disable 持久化）；
 * 系统级与 com.apple.* 只读。Windows：只读三处来源。
 */
export function StartupView() {
  const settings = useSettingsStore((s) => s.settings);
  const tt = useT();
  const showToast = useToastStore((s) => s.show);

  const enabled = settings.sysmaintStartup === true;
  const [items, setItems] = useState<StartupItem[]>([]);
  const [denied, setDenied] = useState(false);
  const [loading, setLoading] = useState(false);
  const [busyLabel, setBusyLabel] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = await fetchStartupItems();
      setDenied(list.denied);
      setItems(list.items);
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setLoading(false);
    }
  }, [showToast]);

  useEffect(() => {
    if (enabled) void load();
  }, [enabled, load]);

  const toggle = useCallback(
    async (item: StartupItem, enable: boolean) => {
      setBusyLabel(item.label);
      try {
        const res = await toggleStartupItem(item.label, enable);
        if (res.outcome === "ok") {
          showToast(res.message, "success");
          void load(); // 状态即时失效
        } else {
          showToast(res.message, "error");
        }
      } catch (e) {
        showToast(e instanceof Error ? e.message : String(e), "error");
      } finally {
        setBusyLabel(null);
      }
    },
    [load, showToast],
  );

  if (!enabled) {
    return (
      <EmptyState
        title={tt("启动项管理未开启")}
        description={tt("开启后，这里会列出开机启动项。用户级项可禁用/启用（重启后保持），系统级项只读。")}
        actionLabel={tt("启用启动项管理")}
        onAction={() => useSettingsStore.getState().update("sysmaintStartup", true)}
      />
    );
  }

  if (denied) {
    return (
      <EmptyState
        title={tt("启动项管理未开启")}
        description={tt("请在设置的「系统维护」分区开启后重试。")}
        actionLabel={tt("启用启动项管理")}
        onAction={() => useSettingsStore.getState().update("sysmaintStartup", true)}
      />
    );
  }

  return (
    <div className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold">{tt("开机启动项")}</h1>
          <p className="mt-0.5 text-xs text-text-muted">
            {loading
              ? tt("正在读取启动项…")
              : tt("{n} 项 · 禁用只改变是否开机运行，不删除任何文件", { n: items.length })}
          </p>
        </div>
        <Button variant="secondary" icon={RefreshCw} size="sm" disabled={loading} onClick={() => void load()}>
          {tt("刷新")}
        </Button>
      </div>

      <div className="card divide-y divide-border/60 overflow-hidden">
        {items.map((item) => (
          <div key={item.label} className="flex min-h-[var(--row-h-lg)] items-center justify-between gap-6 px-5 py-3.5">
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2">
                <span className="truncate font-medium">{item.label}</span>
                {item.source === "system" && (
                  <span className="rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">{tt("系统级")}</span>
                )}
                {item.appleSystem && (
                  <span className="inline-flex items-center gap-1 rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">
                    <ShieldAlert className="size-3" />
                    {tt("系统组件")}
                  </span>
                )}
                {item.unknown && (
                  <span className="rounded bg-amber-500/10 px-1.5 py-0.5 text-2xs text-amber-600 dark:text-amber-400">
                    {tt("状态未知")}
                  </span>
                )}
                {!item.unknown && (
                  <span
                    className={
                      item.disabled
                        ? "rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted"
                        : "rounded bg-emerald-500/10 px-1.5 py-0.5 text-2xs text-emerald-600 dark:text-emerald-400"
                    }
                  >
                    {item.disabled ? tt("已禁用") : tt("已启用")}
                  </span>
                )}
              </div>
              <div className="mt-0.5 truncate text-2xs text-text-muted" title={item.program || item.path}>
                {item.program || item.path}
              </div>
            </div>
            <div className="shrink-0">
              {item.canToggle && !item.unknown ? (
                <Button
                  variant="ghost"
                  icon={Power}
                  size="sm"
                  disabled={busyLabel === item.label}
                  onClick={() => void toggle(item, item.disabled)}
                >
                  {item.disabled ? tt("启用") : tt("禁用")}
                </Button>
              ) : (
                <span className="text-2xs text-text-muted">
                  {item.source === "system" ? tt("系统级，仅查看") : tt("不可操作")}
                </span>
              )}
            </div>
          </div>
        ))}
        {items.length === 0 && !loading && (
          <div className="px-5 py-10 text-center text-sm text-text-muted">{tt("没有发现启动项")}</div>
        )}
      </div>
    </div>
  );
}
