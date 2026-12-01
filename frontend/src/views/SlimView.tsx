import { useCallback, useEffect, useState } from "react";
import { CheckCircle2, Copy, Loader2, RefreshCw } from "lucide-react";
import { Button } from "@/components/Button";
import { EmptyState } from "@/components/EmptyState";
import { formatBytes } from "@/lib/format";
import { useT } from "@/lib/i18n";
import { useSettingsStore } from "@/stores/settingsStore";
import { useToastStore } from "@/stores/toastStore";
import { Events } from "@wailsio/runtime";
import { fetchSlimItems, type SlimItem, type SlimWinSxS } from "@/services/api";

/**
 * 系统瘦身页（系统维护模块 M5，仅 Windows；docs/sysmaint-design.md §3.6）。
 * 全部条目为「测量 + 官方命令引导」：CachePal 不代跑任何开关/清理命令，
 * Guide 字段只供复制。WinSxS 分析后台跑，完成经 sysmaint:winsxs-ready 事件补推。
 */
export function SlimView() {
  const settings = useSettingsStore((s) => s.settings);
  const tt = useT();
  const showToast = useToastStore((s) => s.show);

  const enabled = settings.sysmaintSlim === true;
  const [items, setItems] = useState<SlimItem[]>([]);
  const [denied, setDenied] = useState(false);
  const [loading, setLoading] = useState(false);
  const [analysisDone, setAnalysisDone] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const list = await fetchSlimItems();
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

  // WinSxS 分析完成事件：更新对应条目状态并清 analyzing。
  // Wails3 载荷可能经 e.data 或包一层数组送达（同 scanStore 防御性解包）。
  useEffect(() => {
    if (!enabled) return;
    const off = Events.On("sysmaint:winsxs-ready", (e: any) => {
      const raw = e?.data ?? e;
      const res = (Array.isArray(raw) ? raw[0] : raw) as SlimWinSxS | undefined;
      if (!res) return;
      setItems((prev) =>
        prev.map((it) =>
          it.id === "winsxs"
            ? { ...it, analyzing: false, statusText: res.statusText, sizeBytes: res.sizeBytes }
            : it,
        ),
      );
      setAnalysisDone(true);
      setTimeout(() => setAnalysisDone(false), 1600);
    });
    return () => { try { off(); } catch { /* ignore */ } };
  }, [enabled]);

  const copyGuide = useCallback(
    (item: SlimItem) => {
      void navigator.clipboard.writeText(item.guide);
      showToast(tt("已复制官方命令，请在终端自行执行"), "success");
    },
    [showToast, tt],
  );

  if (!enabled) {
    return (
      <EmptyState
        title={tt("系统瘦身未开启")}
        description={tt("开启后，这里会测量休眠文件 / 页面文件 / WinSxS 组件存储的占用。CachePal 只提供官方命令，不会代为执行。")}
        actionLabel={tt("启用系统瘦身")}
        onAction={() => useSettingsStore.getState().update("sysmaintSlim", true)}
      />
    );
  }

  if (denied) {
    return (
      <EmptyState
        title={tt("系统瘦身未开启")}
        description={tt("请在设置的「系统维护」分区开启后重试。")}
        actionLabel={tt("启用系统瘦身")}
        onAction={() => useSettingsStore.getState().update("sysmaintSlim", true)}
      />
    );
  }

  return (
    <div className="scroll-fade flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <div>
          <h1 className="text-xl font-semibold">{tt("系统瘦身")}</h1>
          <p className="mt-0.5 text-xs text-text-muted">
            {loading ? tt("正在测量…") : tt("只测量与引导 · 官方命令由你自行执行")}
          </p>
        </div>
        <div className="flex items-center gap-2">
          {loading && (
            <div className="flex items-center gap-1.5 text-xs text-text-muted" aria-hidden="true">
              <span className="loading-dot">.</span>
              <span className="loading-dot">.</span>
              <span className="loading-dot">.</span>
            </div>
          )}
          <Button variant="secondary" icon={RefreshCw} size="sm" spinning={loading} disabled={loading} onClick={() => void load()}>
            {tt("重新测量")}
          </Button>
        </div>
      </div>

      <div className="space-y-3">
        {items.map((item) => (
          <div key={item.id} className="card px-5 py-4">
            <div className="flex items-center justify-between gap-4">
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <span className="font-medium">{item.name}</span>
                  {item.sizeBytes !== undefined && item.sizeBytes > 0 && (
                    <span className="font-mono text-xs text-text-secondary">{formatBytes(item.sizeBytes)}</span>
                  )}
                  {item.analyzing && (
                    <span className="inline-flex items-center gap-1 rounded bg-accent/10 px-1.5 py-0.5 text-2xs text-accent">
                      <Loader2 size={11} className="animate-spin" />
                      {tt("分析中…")}
                    </span>
                  )}
                  {analysisDone && item.id === "winsxs" && !item.analyzing && (
                    <span className="inline-flex items-center gap-1 rounded bg-green-500/10 px-1.5 py-0.5 text-2xs text-green-600">
                      <CheckCircle2 size={11} />
                      {tt("已完成")}
                    </span>
                  )}
                </div>
                <div className="mt-0.5 text-xs text-text-muted">{item.description}</div>
                <div className="mt-1 text-xs text-text-secondary">{item.statusText}</div>
                {item.warning && (
                  <div className="mt-1 text-2xs text-amber-600 dark:text-amber-400">{tt("注意：{w}", { w: item.warning })}</div>
                )}
              </div>
              {item.guide && (
                <Button variant="ghost" icon={Copy} size="sm" onClick={() => copyGuide(item)}>
                  {tt("复制命令")}
                </Button>
              )}
            </div>
          </div>
        ))}
        {items.length === 0 && !loading && (
          <div className="card px-5 py-10 text-center text-sm text-text-muted">
            {tt("系统瘦身仅支持 Windows")}
          </div>
        )}
      </div>
    </div>
  );
}
