import { useMemo } from "react";
import { useScrollFade } from "@/lib/useScrollFade";
import { Sparkles, RefreshCw, HardDrive, ChevronRight } from "lucide-react";
import { BrandMark } from "@/components/BrandMark";
import { useSelectionStore } from "@/stores/selectionStore";
import { DiskMeterCard } from "@/components/DiskMeterCard";
import { StatCards, TopSourceRow } from "@/components/StatCards";
import { ScanBackgroundBar, ScanProgressPanel } from "@/components/TaskProgressPanel";
import { Button } from "@/components/Button";
import { formatBytes } from "@/lib/format";
import { formatSecondsAgo } from "@/lib/format";
import { CHILD_KEY_SEP } from "@/lib/selectionKeys";
import { useT } from "@/lib/i18n";
import { useChildStore } from "@/stores/childStore";
import { useScanStore } from "@/stores/scanStore";
import { useSettingsStore } from "@/stores/settingsStore";
import { ALL_SCAN_CATEGORIES } from "@/services/types";
import { TrendCard } from "@/components/TrendCard";
import { ProcessDiagnosticsCard } from "@/components/ProcessDiagnosticsCard";

/** 某项是否已被选中：整项键，或其任一子项键（子项键以“规则 ID + 分隔符”为前缀）。 */
function isPicked(id: string, selected: Set<string>): boolean {
  if (selected.has(id)) return true;
  const prefix = id + CHILD_KEY_SEP;
  for (const k of selected) {
    if (k.startsWith(prefix)) return true;
  }
  return false;
}

/**
 * 概览（Purrge 式）：磁盘状态卡 → 扫描 CTA 横幅 → 三联 KPI → 上次扫描的大头。
 * 全部数据来自后端 DTO；勾选语义仍由 core 决定，这里只展示与聚合。
 */
export function Dashboard({ onOpenSource }: { onOpenSource: (id: string) => void }) {
  const scrollRef = useScrollFade<HTMLDivElement>();
  const { summary, state, startScan, error, background } = useScanStore();
  const t = useT();
  const selected = useSelectionStore((s) => s.selected);
  const selectRegenerable = useSelectionStore((s) => s.selectRegenerable);
  const selectMany = useSelectionStore((s) => s.selectMany);
  const deselectMany = useSelectionStore((s) => s.deselectMany);
  const kids = useChildStore((s) => s.kids);
  const updateSetting = useSettingsStore((s) => s.update);

  // 当前选择实际占用的字节数：整项键取该项大小；子项键取扫描时登记的子项大小。
  // 顶部 KPI 据此显示，因此会随手动勾选变化。
  const pickedBytes = useMemo(() => {
    if (!summary) return 0;
    let total = 0;
    for (const s of summary.sources) {
      for (const item of s.items) {
        if (selected.has(item.id)) {
          total += item.bytes;
          continue;
        }
        const prefix = item.id + CHILD_KEY_SEP;
        for (const k of selected) {
          if (!k.startsWith(prefix)) continue;
          const c = (kids[item.id] ?? []).find((x) => x.key === k);
          total += c?.sizeBytes ?? 0;
        }
      }
    }
    return total;
  }, [summary, selected, kids]);

  // 大头列表：来源聚合，取前 6，按大小降序；meter 以最大项为基准。
  // 放在提前返回之前，保证每次渲染 hooks 的调用顺序一致。
  const top = useMemo(() => {
    if (!summary) return [];
    const rows = summary.sources
      .map((s) => {
        const bytes = s.items.reduce((a, i) => a + i.bytes, 0);
        const selectable = s.items.filter((i) => i.selectable !== false);
        const ids = selectable.map((i) => i.id);
        const pickedCount = selectable.filter((i) => isPicked(i.id, selected)).length;
        const allSafe =
          selectable.length > 0 && selectable.every((i) => i.regenerability === "regenerable");
        return {
          id: s.id,
          name: s.name,
          path: s.items[0]?.path ?? "",
          badge: allSafe ? t("可直接清理") : t("需你决定"),
          tone: (allSafe ? "safe" : "review") as "safe" | "review",
          bytes,
          ids,
          checked: ids.length > 0 && pickedCount === ids.length,
          indeterminate: pickedCount > 0 && pickedCount < ids.length,
          disabled: ids.length === 0,
        };
      })
      .sort((a, b) => b.bytes - a.bytes)
      .slice(0, 6);
    const max = rows[0]?.bytes ?? 1;
    return rows.map((r) => ({ ...r, share: r.bytes / max }));
  }, [summary, selected, t]);

  const startedAt = useScanStore((s) => s.startedAt);
  const elapsed = useMemo(() => {
    if (!startedAt) return 0;
    return Math.floor((Date.now() - startedAt) / 1000);
  }, [startedAt]);

if (!summary) {
    if (state === "scanning" && !background) {
      return (
        <div className="flex flex-1 items-center justify-center p-6">
          <div className="w-full max-w-md">
            <ScanProgressPanel />
            {elapsed > 0 && (
              <div className="mt-2 text-xs text-text-secondary">
                {t("已扫描")} {formatSecondsAgo(elapsed)} {t(" ago")}
              </div>
            )}
          </div>
        </div>
      );
    }
    return (
      <div className="flex flex-1 flex-col items-center justify-center p-6">
        {state === "scanning" && background && (
          <div className="mb-3 w-full max-w-lg">
            <ScanBackgroundBar />
          </div>
        )}
        <div className="card flex w-full max-w-lg flex-col items-center gap-4 p-8 text-center">
          <BrandMark variant="breathe" size={96} title={t("CachePal 吉祥物")} />
          {/* 吉祥物气泡话术（Purrge 式亲和力）。 */}
          <div className="relative -mt-2 rounded-xl border border-border bg-surface px-4 py-2 shadow-sm">
            <span className="text-sm text-text-secondary">
              {t("我在帮你盯着缓存空间，扫一下看看能腾出多少")}
            </span>
            <span className="absolute -top-1.5 left-1/2 h-3 w-3 -translate-x-1/2 rotate-45 border-l border-t border-border bg-surface" />
          </div>
          <div className="text-xs text-text-muted">
            {t("只清理可再生缓存，所有删除进废纸篓、可撤销")}
          </div>
          {error && (
            <div className="w-full rounded-lg border border-destructive/30 bg-destructive-soft px-3 py-2 text-xs text-destructive">
              {t("扫描失败")}：{error}
            </div>
          )}
          <Button variant="primary" icon={Sparkles} onClick={startScan}>
            {t("开始扫描")}
          </Button>
        </div>
      </div>
    );
  }

  /** 勾选整行：未全选时选中该来源全部可选项；已全选时整体取消。 */
  const toggleSource = (ids: string[], checked: boolean) => {
    if (checked) deselectMany(ids);
    else selectMany(ids);
  };

  /** 只勾选可选且可再生的项（会替换当前整体选择）。 */
  const pickRegenerable = () => {
    selectRegenerable(
      summary.sources
        .flatMap((s) => s.items)
        .filter((i) => i.selectable !== false && i.regenerability === "regenerable"),
    );
  };

  return (
    <div ref={scrollRef} className={`scroll-fade flex-1 overflow-auto p-6 ${selected.size > 0 ? "pb-24" : ""}`}>
      <h1 className="mb-1 text-xl font-semibold">{t("概览")}</h1>
      <p className="mb-4 text-xs text-text-muted">
        {summary.disk.label} · {t("共")} {formatBytes(summary.disk.totalBytes)}
      </p>

      {/* 磁盘状态卡：大数字 + 四段条 + 图例 */}
      <DiskMeterCard summary={summary} />

      {/* 扫描 CTA 横幅 */}
      <div className="card mt-4 flex items-center gap-4 p-4">
        <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-accent-soft">
          <HardDrive size={20} className="text-accent" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="text-md font-medium">{t("重新扫描，看看还能腾出多少")}</div>
          <div className="mt-0.5 text-xs text-text-muted">
            {t("扫描通常几秒钟。只有你勾选确认的才会清理，全部走系统废纸篓。")}
          </div>
        </div>
        <Button
          variant="secondary"
          icon={RefreshCw}
          onClick={startScan}
          disabled={state === "scanning"}
        >
          {t("上次结果")}
        </Button>
        <Button variant="primary" icon={Sparkles} onClick={startScan} disabled={state === "scanning"}>
          {t("扫描")}
        </Button>
      </div>

      {/* 已有结果时重新扫描：收起后仍保留结果页与一条紧凑进度。 */}
      {state === "scanning" && (
        <div className="mt-4">
          {background ? <ScanBackgroundBar /> : <ScanProgressPanel />}
        </div>
      )}

      {/* 三联 KPI */}
      <div className="mt-4">
        <StatCards summary={summary} selectedBytes={pickedBytes} />
      </div>

      {/* 扫描趋势（设置开启时显示，只读） */}
      <div className="mt-4">
        <TrendCard />
      </div>

      {/* 进程与端口诊断：僵尸只读，端口进程需二次确认才可终止 */}
      <div className="mt-4">
        <ProcessDiagnosticsCard />
      </div>

      {/* 上次扫描的大头 */}
      <div className="mb-2 mt-6 flex items-center justify-between gap-3">
        <div className="flex items-baseline gap-3">
          <h2 className="text-lg font-semibold">{t("上次扫描的大头")}</h2>
          <span className="text-2xs text-text-muted">{t("勾选整行选中该来源的可选项，点名称查看明细")}</span>
        </div>
        <Button variant="secondary" size="sm" icon={ChevronRight} onClick={pickRegenerable} disabled={top.length === 0}>
          {t("仅勾选可再生项")}
        </Button>
      </div>
      {summary.sources.length === 0 ? (
        <div className="card flex items-center justify-between gap-4 p-5 text-sm text-text-secondary">
          <span>{t("上次扫描没有可清理项：当前所选缓存分类下没有对应规则。")}</span>
          <Button variant="secondary" size="sm" onClick={() => void updateSetting("scanCategories", ALL_SCAN_CATEGORIES)}>
            {t("恢复全部分类")}
          </Button>
        </div>
      ) : (
      <div className="card overflow-hidden">
        {top.map((r) => (
          <TopSourceRow
            key={r.id}
            name={r.name}
            path={r.path}
            badge={r.badge}
            badgeTone={r.tone}
            bytes={r.bytes}
            share={r.share}
            checked={r.checked}
            indeterminate={r.indeterminate}
            disabled={r.disabled}
            onToggle={() => toggleSource(r.ids, r.checked)}
            onOpen={() => onOpenSource(r.id)}
          />
        ))}
      </div>
      )}
    </div>
  );
}
