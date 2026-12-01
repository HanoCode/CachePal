import { useCallback, useEffect, useMemo, useState } from "react";
import { RefreshCw, Search, XCircle } from "lucide-react";
import { Button } from "@/components/Button";
import { EmptyState } from "@/components/EmptyState";
import { Modal } from "@/components/Modal";
import { formatBytes } from "@/lib/format";
import { useT } from "@/lib/i18n";
import { useSettingsStore } from "@/stores/settingsStore";
import { useToastStore } from "@/stores/toastStore";
import { fetchProcesses, killProcess, type KillOutcome, type ProcessInfo } from "@/services/api";

/**
 * 进程管理页（系统维护模块 M2，docs/sysmaint-design.md §3.2）。
 * 只读清单 + 结束当前用户进程；AI agent 进程结束前强制二次确认（guard 名单联动）。
 * 列表按 CPU 降序；他人进程只展示不提供操作。
 */
export function ProcessView() {
  const settings = useSettingsStore((s) => s.settings);
  const tt = useT();
  const showToast = useToastStore((s) => s.show);

  const enabled = settings.sysmaintProcess === true;
  const [items, setItems] = useState<ProcessInfo[]>([]);
  const [current, setCurrent] = useState("");
  const [denied, setDenied] = useState(false);
  const [loading, setLoading] = useState(false);
  const [query, setQuery] = useState("");
  // 待确认的 agent 进程：确认弹层目标；null 表示无待确认。
  const [pending, setPending] = useState<ProcessInfo | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = await fetchProcesses();
      setDenied(list.denied);
      setItems(list.items);
      setCurrent(list.current);
    } catch (e) {
      showToast(e instanceof Error ? e.message : String(e), "error");
    } finally {
      setLoading(false);
    }
  }, [showToast]);

  useEffect(() => {
    if (enabled) void load();
  }, [enabled, load]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    // 支持名称 / PID / 端口语义中最常用的两种：名称与 PID（端口清单后端未提供）。
    return items.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        p.command.toLowerCase().includes(q) ||
        String(p.pid).includes(q),
    );
  }, [items, query]);

  /** 执行结束：先无 force 调用，NeedsConfirm 时弹层；确认后 force 重试。 */
  const runKill = useCallback(
    async (p: ProcessInfo, force: boolean) => {
      try {
        const res: KillOutcome = await killProcess(p.pid, force);
        if (res.needsConfirm) {
          setPending(p);
          return;
        }
        if (res.outcome === "ok") {
          showToast(tt("已结束 {name}（PID {pid}）", { name: p.name, pid: p.pid }), "success");
          void load(); // 清单即时失效
        } else {
          showToast(res.message, "error");
        }
      } catch (e) {
        showToast(e instanceof Error ? e.message : String(e), "error");
      }
    },
    [load, showToast, tt],
  );

  if (!enabled) {
    return (
      <EmptyState
        title={tt("进程管理未开启")}
        description={tt("开启后，这里会列出正在运行的进程，可结束当前用户的进程。AI agent 进程结束前会额外确认。")}
        actionLabel={tt("启用进程管理")}
        onAction={() => useSettingsStore.getState().update("sysmaintProcess", true)}
      />
    );
  }

  if (denied) {
    return (
      <EmptyState
        title={tt("进程管理未开启")}
        description={tt("请在设置的「系统维护」分区开启后重试。")}
        actionLabel={tt("启用进程管理")}
        onAction={() => useSettingsStore.getState().update("sysmaintProcess", true)}
      />
    );
  }

  return (
    <div className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold">{tt("进程")}</h1>
          <p className="mt-0.5 text-xs text-text-muted">
            {loading
              ? tt("正在读取进程清单…")
              : tt("{n} 个进程 · 仅可结束当前用户的进程", { n: filtered.length })}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-text-muted" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder={tt("按名称或 PID 过滤")}
              className="h-8 w-56 rounded-md border border-border bg-surface-2 pl-8 pr-3 text-sm outline-none
                focus:border-accent focus:ring-1 focus:ring-accent/40"
            />
          </div>
          <Button variant="secondary" icon={RefreshCw} size="sm" disabled={loading} onClick={() => void load()}>
            {tt("刷新")}
          </Button>
        </div>
      </div>

      <div className="card overflow-hidden">
        <table className="w-full text-sm">
          <thead>
            <tr className="border-b border-border text-left text-xs text-text-muted">
              <th className="px-4 py-2.5 font-medium">{tt("进程")}</th>
              <th className="px-4 py-2.5 font-medium">{tt("PID")}</th>
              <th className="px-4 py-2.5 text-right font-medium">{tt("CPU")}</th>
              <th className="px-4 py-2.5 text-right font-medium">{tt("内存")}</th>
              <th className="px-4 py-2.5 font-medium">{tt("启动时长")}</th>
              <th className="px-4 py-2.5 font-medium">{tt("用户")}</th>
              <th className="px-4 py-2.5" />
            </tr>
          </thead>
          <tbody>
            {filtered.map((p) => {
              const mine = !p.user || p.user === current;
              return (
                <tr key={p.pid} className="border-b border-border/60 last:border-0 hover:bg-surface-2/60">
                  <td className="max-w-[280px] px-4 py-2.5">
                    <div className="flex items-center gap-2">
                      <span className="truncate font-medium">{p.name}</span>
                      {p.agentId && (
                        <span className="rounded bg-accent/10 px-1.5 py-0.5 text-2xs text-accent">{p.agent}</span>
                      )}
                    </div>
                    <div className="truncate text-2xs text-text-muted" title={p.command}>
                      {p.command}
                    </div>
                  </td>
                  <td className="px-4 py-2.5 font-mono text-xs">{p.pid}</td>
                  <td className="px-4 py-2.5 text-right font-mono text-xs">{p.cpu.toFixed(1)}%</td>
                  <td className="px-4 py-2.5 text-right font-mono text-xs">{formatBytes(p.rssBytes)}</td>
                  <td className="px-4 py-2.5 text-xs text-text-muted">{p.startTime || "—"}</td>
                  <td className="px-4 py-2.5 text-xs">
                    {mine ? <span className="text-text-muted">{tt("当前用户")}</span> : p.user}
                  </td>
                  <td className="px-4 py-2.5 text-right">
                    {mine && (
                      <Button variant="ghost" icon={XCircle} size="sm" onClick={() => void runKill(p, false)}>
                        {tt("结束")}
                      </Button>
                    )}
                  </td>
                </tr>
              );
            })}
            {filtered.length === 0 && !loading && (
              <tr>
                <td colSpan={7} className="px-4 py-10 text-center text-sm text-text-muted">
                  {query ? tt("没有匹配的进程") : tt("没有正在运行的进程")}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {/* agent 进程二次确认：guard 名单命中的进程在真实结束前必须过这一层。 */}
      <Modal open={pending !== null} onClose={() => setPending(null)} label={tt("确认结束进程")}>
        {pending && (
          <div className="p-5">
            <h2 className="text-md font-semibold">{tt("确认结束 AI agent 进程")}</h2>
            <p className="mt-2 text-sm text-text-secondary">
              {tt(
                "{name} 正在运行。CachePal 的进程占用检测会否决对它缓存的清理；结束它之后，相关缓存才能被清理，但进行中的会话会中断。",
                { name: pending.name },
              )}
            </p>
            <div className="mt-4 flex justify-end gap-2">
              <Button variant="ghost" onClick={() => setPending(null)}>
                {tt("取消")}
              </Button>
              <Button
                variant="primary"
                onClick={() => {
                  const target = pending;
                  setPending(null);
                  void runKill(target, true);
                }}
              >
                {tt("结束 {pid}", { pid: pending.pid })}
              </Button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  );
}
