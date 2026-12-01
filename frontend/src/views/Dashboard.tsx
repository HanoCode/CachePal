import { useState, useEffect } from "react";
import { Sparkles, ChevronRight, Search, Package, Clock } from "lucide-react";
import { BrandMark } from "@/components/BrandMark";
import { useSelectionStore } from "@/stores/selectionStore";
import { DiskMeterCard } from "@/components/DiskMeterCard";
import { ScanBackgroundBar, ScanProgressPanel } from "@/components/TaskProgressPanel";
import { Button } from "@/components/Button";
import { formatBytes, formatSecondsAgo, formatScanTime } from "@/lib/format";
import { t, useT } from "@/lib/i18n";
import { useScanStore } from "@/stores/scanStore";
import { useSettingsStore } from "@/stores/settingsStore";
import { selectFolder } from "@/services/api";
import { ScanModeButton, type FileScanMode } from "@/components/FileScanIntro";
import { VolumeScanDialog } from "@/components/FileScanModeDialogs";
import { ALL_SCAN_CATEGORIES, type CacheSource, type ScanRecord, type SourceCategory } from "@/services/types";
import { fetchScanHistory } from "@/services/api";
import { sourceBytes } from "@/components/SourceCard";
import { CATEGORY_META, categoryLabel, getVendorLogo, vendorLabel } from "@/lib/vendors";
import { SourceDetail } from "@/views/SourceDetail";

/** 扫描分类 chips 按设置的展示顺序排列。 */
const SCAN_CATEGORY_CHIPS = [...ALL_SCAN_CATEGORIES].sort(
  (a, b) => CATEGORY_META[a].order - CATEGORY_META[b].order,
);

/** 把毫秒耗时格式化为简短时长（与历史页同款）。 */
function formatDurationMs(ms: number): string {
  if (ms < 60_000) return t("{n} 秒", { n: Math.max(0.1, ms / 1000).toFixed(1) });
  const s = Math.round(ms / 1000);
  return t("{m} 分 {s} 秒", { m: Math.floor(s / 60), s: String(s % 60).padStart(2, "0") });
}

/**
 * 概览（Purrge 式）：磁盘状态卡 → 扫描 CTA 横幅 → 三联 KPI → 上次扫描的大头。
 * 全部数据来自后端 DTO；勾选语义仍由 core 决定，这里只展示与聚合。
 */
export function Dashboard({ onOpenSource: _onOpenSource }: { onOpenSource: (id: string) => void }) {
  const { summary, state, startScan, error, background } = useScanStore();
  const restoreLastScan = useScanStore((s) => s.restoreLastScan);
  const t = useT();
  const settings = useSettingsStore((s) => s.settings);
  const updateSetting = useSettingsStore((s) => s.update);
  const selectRegenerable = useSelectionStore((s) => s.selectRegenerable);
  const [activeSourceId, setActiveSourceId] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  // 头部「重新扫描」下拉的扫描范围模式；选择磁盘走卷选择对话框，自定义走目录选择器。
  const [scanMode, setScanMode] = useState<FileScanMode>("standard");
  const [volumeDialogOpen, setVolumeDialogOpen] = useState(false);
  // 待扫描页是默认视图：进入页面先看到它；点「开始扫描」或点历史记录才进入结果视图。
  const [entered, setEntered] = useState(false);
  // 上次扫描历史（后端聚合记录，最新在前）。
  const [scanHistory, setScanHistory] = useState<ScanRecord[]>([]);
  const clearSelection = useSelectionStore((s) => s.clear);

  useEffect(() => {
    void fetchScanHistory()
      .then(setScanHistory)
      .catch(() => undefined);
  }, []);

  // 待扫描页没有结果可勾选：清掉上次会话遗留的选择，避免「继续清理」悬浮条误显示。
  useEffect(() => {
    if (!entered) clearSelection();
  }, [entered, clearSelection]);

  // 扫描范围（对齐设置「扫描范围」卡）：缓存分类多选，默认取设置 scanCategories，
  // 点击即时同步回设置；至少保留一个分类（与设置页同规则）。
  const scanCategories = settings.scanCategories ?? [];
  const toggleScanCategory = (key: SourceCategory) => {
    const next = scanCategories.includes(key)
      ? scanCategories.filter((c) => c !== key)
      : [...scanCategories, key];
    if (next.length === 0) return;
    updateSetting("scanCategories", next);
  };
  // 目录范围（scanRoots）由头部扫描模式下拉维护；空数组 = 用户的磁盘。
  const scanRoots = settings.scanRoots ?? [];
  const clearScanRoots = () => updateSetting("scanRoots", []);

  // 下拉选择的扫描范围：标准=用户磁盘；选择磁盘=卷对话框；自定义=追加目录。
  // 范围写入 settings.scanRoots 后复用现有扫描管线（后端按 scanRoots 扫描）。
  const handleScanMode = (mode: FileScanMode) => {
    setScanMode(mode);
    if (mode === "standard") {
      clearScanRoots();
      setEntered(true);
      void startScan();
      return;
    }
    if (mode === "volumes") {
      setVolumeDialogOpen(true);
      return;
    }
    void (async () => {
      const dir = await selectFolder();
      if (!dir || scanRoots.includes(dir)) return;
      updateSetting("scanRoots", [...scanRoots, dir]);
      setEntered(true);
      void startScan();
    })();
  };

  // 点击最近一条历史：从持久化快照恢复上次扫描结果并进入结果视图。
  const openLastScan = async () => {
    const ok = await restoreLastScan();
    if (ok) setEntered(true);
  };

  const startedAt = useScanStore((s) => s.startedAt);
  const elapsed = (() => {
    if (!startedAt) return 0;
    return Math.floor((Date.now() - startedAt) / 1000);
  })();

  // 默认显示待扫描页（即使上次结果已回填）；扫描中仍显示实时进度。
  if (!summary || !entered) {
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
      <div className="flex flex-1 flex-col items-center justify-center overflow-y-auto p-6">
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
          {/* 扫描范围：缓存分类 chips，默认取设置 scanCategories，点击同步回设置。 */}
          <div className="flex flex-col items-center gap-2">
            <span className="text-xs text-text-secondary">{t("扫描范围")}</span>
            <div className="flex max-w-[380px] flex-wrap justify-center gap-1.5">
              {SCAN_CATEGORY_CHIPS.map((key) => {
                const active = scanCategories.includes(key);
                return (
                  <button
                    key={key}
                    type="button"
                    aria-pressed={active}
                    onClick={() => toggleScanCategory(key)}
                    className={`focus-ring interactive rounded-full border px-2.5 py-1 text-xs transition-colors ${
                      active
                        ? "border-accent/40 bg-accent-soft font-medium text-accent"
                        : "border-border text-text-secondary hover:bg-surface-2"
                    }`}
                  >
                    {CATEGORY_META[key].label}
                  </button>
                );
              })}
            </div>
          </div>
          {error && (
            <div className="w-full rounded-lg border border-destructive/30 bg-destructive-soft px-3 py-2 text-xs text-destructive">
              {t("扫描失败")}：{error}
            </div>
          )}
          <Button
            variant="primary"
            icon={Sparkles}
            onClick={() => {
              setEntered(true);
              void startScan();
            }}
          >
            {t("开始扫描")}
          </Button>
        </div>

        {/* 上次扫描：只显示最近一条，不点击则留在待扫描页，点击进入上次扫描结果。 */}
        <div className="mb-2 mt-6 w-full max-w-lg">
          <div className="mb-2 flex items-center gap-1.5 text-xs font-medium text-text-secondary">
            <Clock size={13} className="text-text-muted" />
            {t("上次扫描")}
          </div>
          <div className="card overflow-hidden">
            {scanHistory.length === 0 ? (
              <div className="px-4 py-4 text-center text-xs text-text-muted">{t("暂无扫描记录")}</div>
            ) : (
              <button
                type="button"
                onClick={() => void openLastScan()}
                className="focus-ring interactive flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-surface-2"
              >
                <div className="min-w-0 flex-1">
                  <div className="text-sm">{formatScanTime(scanHistory[0].startedAt)}</div>
                  <div className="mt-0.5 text-2xs text-text-muted">
                    {t("{n} 个来源", { n: scanHistory[0].sourceCount })} ·{" "}
                    {t("{n} 项", { n: scanHistory[0].itemCount })} · {formatDurationMs(scanHistory[0].durationMs)}
                  </div>
                </div>
                <span className="tabular shrink-0 text-sm font-medium">{formatBytes(scanHistory[0].reclaimableBytes)}</span>
                <ChevronRight size={14} className="shrink-0 text-text-muted" />
              </button>
            )}
          </div>
        </div>
      </div>
    );
  }

  const visibleSources = summary.sources
    .slice()
    .sort((a, b) => sourceBytes(b) - sourceBytes(a))
    .filter((source) => {
      const text = `${source.name} ${vendorLabel(source.vendor)} ${categoryLabel(source.category)}`.toLowerCase();
      return text.includes(query.trim().toLowerCase());
    });
  const activeSource = summary.sources.find((source) => source.id === activeSourceId) ?? visibleSources[0] ?? null;

  /** 只勾选可选且可再生的项（会替换当前整体选择）。 */
  const pickRegenerable = () => {
    selectRegenerable(
      summary.sources
        .flatMap((s) => s.items)
        .filter((i) => i.selectable !== false && i.regenerability === "regenerable"),
    );
  };

  return (
    <>
      <DeepCleanWorkspace summary={summary} sources={visibleSources} activeSource={activeSource} query={query} setQuery={setQuery} onSelect={setActiveSourceId} onScan={startScan} scanning={state === "scanning"} onPickRegenerable={pickRegenerable} scanMode={scanMode} onScanMode={handleScanMode} />
      <VolumeScanDialog
        open={volumeDialogOpen}
        onClose={() => setVolumeDialogOpen(false)}
        onConfirm={(roots) => {
          setVolumeDialogOpen(false);
          setScanMode("volumes");
          updateSetting("scanRoots", roots);
          setEntered(true);
          void startScan();
        }}
        t={t}
      />
    </>
  );
}

function DeepCleanWorkspace({ summary, sources, activeSource, query, setQuery, onSelect, onScan, scanning, onPickRegenerable, scanMode, onScanMode }: { summary: NonNullable<ReturnType<typeof useScanStore.getState>["summary"]>; sources: CacheSource[]; activeSource: CacheSource | null; query: string; setQuery: (value: string) => void; onSelect: (id: string) => void; onScan: () => Promise<void>; scanning: boolean; onPickRegenerable: () => void; scanMode: FileScanMode; onScanMode: (mode: FileScanMode) => void }) {
  const t = useT();
  const selected = useSelectionStore((s) => s.selected);
  const selectedBytes = summary.sources.flatMap((s) => s.items).filter((i) => selected.has(i.id)).reduce((sum, i) => sum + i.bytes, 0);
  return (
    <div className="deep-clean-page flex min-h-0 flex-1 flex-col overflow-hidden">
      <header className="deep-clean-header flex shrink-0 items-center gap-4 border-b border-border px-5 py-3">
        <div className="min-w-0 flex-1"><h1 className="text-lg font-semibold">{t("深度清理")}</h1><p className="mt-0.5 text-2xs text-text-muted">{summary.disk.label} · {t("扫描到 {n} 个来源", { n: summary.sources.length })}</p></div>
        <div className="deep-clean-disk-chip"><span className="text-sm font-medium">{summary.disk.label}</span><span className="tabular text-xs text-text-muted">{formatBytes(summary.disk.freeBytes)} {t("可用")}</span></div>
        {/* 重新扫描分裂按钮：主按钮按当前范围重扫，下拉可切标准/选择磁盘/自定义清理。 */}
        <ScanModeButton mode={scanMode} onSelect={onScanMode} onScan={() => void onScan()} t={t} primaryLabel={t("重新扫描")} variant="outline" disabled={scanning} />
      </header>
      <div className="deep-clean-body flex min-h-0 flex-1">
        <aside className="deep-clean-sidebar flex w-[280px] shrink-0 flex-col border-r border-border bg-surface-2/40">
          <div className="border-b border-border px-4 py-3"><div className="flex items-center justify-between"><span className="text-sm font-semibold">{t("清理分类")}</span><span className="tabular text-2xs text-text-muted">{formatBytes(summary.reclaimableBytes)}</span></div><div className="relative mt-3"><Search size={13} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-text-muted" /><input value={query} onChange={(e) => setQuery(e.target.value)} aria-label={t("搜索清理来源")} placeholder={t("搜索清理来源")} className="h-8 w-full rounded-md border border-border bg-surface pl-8 pr-2 text-xs outline-none focus:border-accent" /></div></div>
          <div className="min-h-0 flex-1 overflow-auto p-2">{sources.map((source) => <SourceNavRow key={source.id} source={source} active={source.id === activeSource?.id} onClick={() => onSelect(source.id)} />)}</div>
        </aside>
        <section className="deep-clean-list min-w-0 flex-1 overflow-auto">
          {activeSource ? <SourceDetailContent source={activeSource} onPickRegenerable={onPickRegenerable} /> : <div className="p-5"><DiskMeterCard summary={summary} /><div className="mt-4 grid grid-cols-3 gap-3"><div className="card p-4"><div className="text-2xs text-text-muted">{t("可清理空间")}</div><div className="stat-number mt-2 text-2xl text-accent">{formatBytes(summary.reclaimableBytes)}</div></div><div className="card p-4"><div className="text-2xs text-text-muted">{t("扫描来源")}</div><div className="stat-number mt-2 text-2xl">{summary.sources.length}</div></div><div className="card p-4"><div className="text-2xs text-text-muted">{t("当前已选")}</div><div className="stat-number mt-2 text-2xl">{formatBytes(selectedBytes)}</div></div></div></div>}
        </section>
      </div>
    </div>
  );
}

function SourceDetailContent({ source, onPickRegenerable }: { source: CacheSource; onPickRegenerable: () => void }) {
  return <SourceDetail source={source} onBack={() => undefined} embedded onPickRegenerable={onPickRegenerable} />;
}

function SourceNavRow({ source, active, onClick }: { source: CacheSource; active: boolean; onClick: () => void }) {
  const bytes = sourceBytes(source);
  const logo = getVendorLogo(source.vendor);
  return <button type="button" onClick={onClick} className={`deep-clean-category flex w-full items-center gap-3 rounded-lg px-3 py-3 text-left ${active ? "bg-accent-soft" : ""}`}><span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-surface text-accent">{logo ? <img src={logo} alt="" className="h-5 w-5 object-contain" /> : <Package size={17} />}</span><span className="min-w-0 flex-1"><span className="block truncate text-sm font-medium">{source.name}</span><span className="mt-0.5 block truncate text-2xs text-text-muted">{categoryLabel(source.category)} · {formatBytes(bytes)}</span></span><ChevronRight size={14} className="shrink-0 text-text-muted" /></button>;
}
