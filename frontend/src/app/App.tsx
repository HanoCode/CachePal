import { useEffect, useMemo, useState, type ReactNode } from "react";
import {
  LayoutDashboard,
  LayoutGrid,
  History,
  Settings as SettingsIcon,
  Sun,
  Moon,
  X,
  Check,
  SkipForward,
  Loader2,
  ChevronDown,
  ChevronRight,
  PanelLeftClose,
  PanelLeft,
  Globe,
  RefreshCw,
  Languages,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { useScanStore } from "@/stores/scanStore";
import { useSelectionStore } from "@/stores/selectionStore";
import { useTaskStore } from "@/stores/taskStore";
import { useTheme } from "@/lib/theme";
import { useUpdateStore } from "@/stores/updateStore";
import { UpdateDialog } from "@/components/UpdateDialog";
import { OFFICIAL_SITE_URL, openExternal } from "@/lib/links";
import type { CacheItem } from "@/services/types";
import { Dashboard } from "@/views/Dashboard";
import { CacheHub } from "@/views/CacheHub";
import { SourceDetail } from "@/views/SourceDetail";
import { useChildStore } from "@/stores/childStore";
import { CHILD_KEY_SEP, isChildKey, ruleIdOfKey } from "@/lib/selectionKeys";
import { HistoryView } from "@/views/HistoryView";
import { SettingsView } from "@/views/SettingsView";
import { Drawer } from "@/components/Drawer";
import { SettingsModal } from "@/components/SettingsModal";
import { CleanProgressPanel } from "@/components/TaskProgressPanel";
import { Button } from "@/components/Button";
import { RegenerabilityPill, TypePill } from "@/components/pills";
import { SizeText } from "@/components/SizeText";
import { formatBytes } from "@/lib/format";

type View =
  | { name: "dashboard" }
  | { name: "hub" }
  | { name: "history" }
  | { name: "source"; id: string; from?: "hub" | "dashboard" };

// 吉祥物 logo（借鉴 Purrge 的亲和力品牌语言）。
import mascotUrl from "@/assets/mascot.png";

/** 侧边栏主导航（设置与官网放在底部，不在此列）。 */
const NAV: { key: string; label: string; icon: LucideIcon; view: View }[] = [
  { key: "dashboard", label: "概览", icon: LayoutDashboard, view: { name: "dashboard" } },
  { key: "hub", label: "缓存汇总", icon: LayoutGrid, view: { name: "hub" } },
  { key: "history", label: "清理历史", icon: History, view: { name: "history" } },
];

/** 侧边栏 / 顶栏通用的导航按钮：统一的 hover、按压反馈，且不参与窗口拖拽。 */
function SidebarAction({
  icon: Icon,
  label,
  onClick,
  active = false,
  disabled = false,
}: {
  icon: LucideIcon;
  label: string;
  onClick: () => void;
  active?: boolean;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      className={`focus-ring interactive flex h-[var(--control-h-lg)] items-center gap-2.5 rounded-lg px-3 text-sm disabled:cursor-not-allowed disabled:opacity-40 ${
        active
          ? "bg-accent-soft font-medium text-accent"
          : "text-text-secondary hover:bg-surface-2 hover:text-text"
      }`}
    >
      <Icon size={16} />
      {label}
    </button>
  );
}

/** 顶栏 / 标题栏里的图标按钮，不参与窗口拖拽（否则点击会被当成拖动）。 */
function ChromeButton({
  label,
  onClick,
  children,
}: {
  label: string;
  onClick: () => void;
  children: ReactNode;
}) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      onClick={onClick}
      style={{ ["--wails-draggable" as string]: "no-drag" }}
      className="focus-ring interactive flex h-[var(--control-h)] min-w-[var(--control-h)] items-center justify-center gap-1 rounded-lg px-1.5 text-text-secondary hover:bg-surface-2 hover:text-text"
    >
      {children}
    </button>
  );
}

function Sidebar({
  view,
  onNavigate,
  onCollapse,
  onOpenSettings,
  settingsOpen,
}: {
  view: View;
  onNavigate: (v: View) => void;
  onCollapse: () => void;
  onOpenSettings: () => void;
  settingsOpen: boolean;
}) {
  return (
    <nav className="material flex w-56 shrink-0 flex-col border-r border-border">
      {/* 顶部：左侧 72px 留给 macOS 红绿灯，其后是 Logo + 名称，右端是收起按钮。整行可拖动窗口。 */}
      <div
        className="flex h-[var(--titlebar-h)] shrink-0 items-center pr-2"
        style={{ ["--wails-draggable" as string]: "drag" }}
      >
        <span className="w-[72px] shrink-0" aria-hidden="true" />
        <div className="flex min-w-0 flex-1 items-center gap-2.5">
          <img
            src={mascotUrl}
            alt="CachePal 吉祥物"
            className="h-8 w-8 shrink-0 rounded-lg shadow-sm shadow-accent/20"
          />
          <div className="min-w-0 leading-tight">
            <div className="truncate text-md font-semibold">CachePal</div>
            <div className="truncate text-2xs text-text-muted">AI 缓存管家</div>
          </div>
        </div>
        <ChromeButton label="收起侧边栏 (⌘\)" onClick={onCollapse}>
          <PanelLeftClose size={16} />
        </ChromeButton>
      </div>

      {/* 主导航 */}
      <div className="flex flex-col gap-0.5 p-3 pt-2">
        {NAV.map(({ key, label, icon, view: target }) => {
          // “概览”在钻取到来源详情时保持高亮。
          // 钻取到来源详情时，高亮回到它来自的入口（概览或缓存汇总）。
          const fromHub = view.name === "source" && view.from === "hub";
          const isActive =
            key === "dashboard"
              ? view.name === "dashboard" || (view.name === "source" && !fromHub)
              : key === "hub"
                ? view.name === "hub" || fromHub
                : view.name === key;
          return (
            <SidebarAction
              key={key}
              icon={icon}
              label={label}
              active={isActive}
              onClick={() => onNavigate(target)}
            />
          );
        })}
      </div>

      <div className="flex-1" />

      {/* 底部：磁盘余量 + 官网/设置。Purrge 式的常驻磁盘状态。 */}
      <div className="flex flex-col gap-3 border-t border-border p-3">
        <DiskSummary />
        <SidebarAction
          icon={Globe}
          label="官网"
          disabled={!OFFICIAL_SITE_URL}
          onClick={() => openExternal(OFFICIAL_SITE_URL)}
        />
        <SidebarAction
          icon={SettingsIcon}
          label="设置"
          active={settingsOpen}
          onClick={onOpenSettings}
        />
      </div>
    </nav>
  );
}

/** 侧栏左下角的磁盘余量：标签 + 数字 + 细进度条。数据来自最近一次扫描。 */
function DiskSummary() {
  const disk = useScanStore((s) => s.summary?.disk);
  if (!disk) {
    return (
      <div className="rounded-lg bg-surface-2/60 px-3 py-2.5 text-2xs text-text-muted">
        扫描后显示磁盘余量
      </div>
    );
  }
  const used = Math.max(0, disk.totalBytes - disk.freeBytes);
  const pct = disk.totalBytes > 0 ? (used / disk.totalBytes) * 100 : 0;
  const low = disk.freeBytes < 10 * 1024 * 1024 * 1024;
  return (
    <div className="rounded-lg bg-surface-2/60 px-3 py-2.5">
      <div className="flex items-baseline justify-between">
        <span className="truncate text-2xs text-text-secondary">{disk.label}</span>
        <span className="tabular shrink-0 text-2xs font-medium tabular-nums">
          {formatBytes(disk.freeBytes)} 可用
        </span>
      </div>
      <div className="mt-1.5 h-1 w-full overflow-hidden rounded-full bg-border">
        <div
          className={`h-full rounded-full transition-[width] duration-300 ease-out ${
            low ? "bg-destructive" : "bg-accent"
          }`}
          style={{ width: `${pct}%` }}
        />
      </div>
    </div>
  );
}

/** 主区域顶栏：收起侧边栏时在左侧露出红绿灯位与展开按钮；右侧为更新 / 主题 / 语言。 */
function TopBar({
  sidebarOpen,
  onExpandSidebar,
  theme,
  onToggleTheme,
  lang,
  onToggleLang,
  onCheckUpdate,
  updateAvailable,
}: {
  sidebarOpen: boolean;
  onExpandSidebar: () => void;
  theme: "light" | "dark";
  onToggleTheme: () => void;
  lang: "zh" | "en";
  onToggleLang: () => void;
  onCheckUpdate: () => void;
  updateAvailable: boolean;
}) {
  return (
    <div
      className="material flex h-[var(--titlebar-h)] shrink-0 items-center gap-1 border-b border-border pr-3"
      style={{ ["--wails-draggable" as string]: "drag" }}
    >
      {!sidebarOpen && (
        <>
          <span className="w-[72px] shrink-0" aria-hidden="true" />
          <ChromeButton label="展开侧边栏 (⌘\)" onClick={onExpandSidebar}>
            <PanelLeft size={16} />
          </ChromeButton>
        </>
      )}
      {/* 占位，把右侧按钮推到最右 */}
      <div className="flex-1" />
      <ChromeButton label={updateAvailable ? "有新版本可用" : "检查更新"} onClick={onCheckUpdate}>
        {/* 有新版本（已发现、下载中或已下载）时，图标右上角显示角标。 */}
        <span className="relative flex items-center justify-center">
          <RefreshCw size={16} />
          {updateAvailable && (
            <span className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full bg-accent ring-2 ring-surface" />
          )}
        </span>
      </ChromeButton>
      <ChromeButton
        label={theme === "light" ? "切换到深色模式" : "切换到浅色模式"}
        onClick={onToggleTheme}
      >
        {/* 图标交叉淡入并旋转，避免硬切换。 */}
        <span
          className="relative flex h-4 w-4 items-center justify-center"
          style={{
            transform: `rotate(${theme === "light" ? 0 : 180}deg)`,
            transition: "transform 200ms ease-out",
          }}
        >
          <span className="absolute transition-opacity duration-200" style={{ opacity: theme === "light" ? 1 : 0 }}>
            <Moon size={16} />
          </span>
          <span className="absolute transition-opacity duration-200" style={{ opacity: theme === "light" ? 0 : 1 }}>
            <Sun size={16} />
          </span>
        </span>
      </ChromeButton>
      <ChromeButton
        label={lang === "zh" ? "Switch to English" : "切换到中文"}
        onClick={onToggleLang}
      >
        <Languages size={16} />
        <span className="text-2xs font-medium">{lang === "zh" ? "中" : "EN"}</span>
      </ChromeButton>
    </div>
  );
}

export function App() {
  const [view, setView] = useState<View>({ name: "dashboard" });
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [undoToast, setUndoToast] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  // 设置改为居中模态弹窗（背景虚化），不再是主区路由页。
  const [settingsOpen, setSettingsOpen] = useState(false);
  // 语言切换目前只改变按钮状态，界面文案尚未国际化。
  const [lang, setLang] = useState<"zh" | "en">("zh");
  const { theme, toggle } = useTheme();

  const { summary } = useScanStore();
  const { selected, clear } = useSelectionStore();
  const task = useTaskStore();

  // 更新：启动后开始轮询后端状态（自动检查由后端每天完成）；顶栏按钮打开弹窗。
  const openUpdate = useUpdateStore((s) => s.openDialog);
  const initUpdate = useUpdateStore((s) => s.init);
  const updateAvailable = useUpdateStore((s) => {
    const st = s.status?.state;
    return st === "found" || st === "downloading" || st === "ready";
  });
  useEffect(() => {
    void initUpdate();
  }, [initUpdate]);

  // ⌘\ 切换侧边栏，与 SkillHub 快捷键一致。
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === "\\") {
        e.preventDefault();
        setSidebarOpen((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const source =
    view.name === "source" ? summary?.sources.find((s) => s.id === view.id) : undefined;

  const itemById = useMemo(() => {
    const m = new Map<string, CacheItem>();
    summary?.sources.forEach((s) => s.items.forEach((i) => m.set(i.id, i)));
    return m;
  }, [summary]);

  const kids = useChildStore((s) => s.kids);
  const clearKids = useChildStore((s) => s.clear);
  useEffect(() => {
    // 新扫描会作废后端的子项快照，前端列表同步清空。
    clearKids();
  }, [summary, clearKids]);

  // 清单行：规则键取规则名与大小；子项键取子项名与大小（来自 childStore）。
  const selectedItems = useMemo(() => {
    const rows: {
      id: string;
      displayName: string;
      bytes: number;
      kind: CacheItem["kind"];
      regenerability: CacheItem["regenerability"];
    }[] = [];
    for (const key of selected) {
      if (isChildKey(key)) {
        const ruleId = ruleIdOfKey(key);
        const parent = itemById.get(ruleId);
        if (!parent) continue;
        const c = (kids[ruleId] ?? []).find((x) => x.key === key);
        const fallback = key.slice(key.indexOf(CHILD_KEY_SEP) + 1).split(/[\\/]/).pop() ?? key;
        rows.push({
          id: key,
          displayName: `${parent.displayName} · ${c?.name ?? fallback}`,
          bytes: c?.sizeBytes ?? 0,
          kind: parent.kind,
          regenerability: parent.regenerability,
        });
      } else {
        const item = itemById.get(key);
        if (!item) continue;
        rows.push({
          id: key,
          displayName: item.displayName,
          bytes: item.bytes,
          kind: item.kind,
          regenerability: item.regenerability,
        });
      }
    }
    return rows;
  }, [selected, itemById, kids]);
  const selectedBytes = selectedItems.reduce((a, i) => a + i.bytes, 0);

  return (
    <div className="flex h-full">
      {sidebarOpen && (
        <Sidebar
          view={view}
          onNavigate={setView}
          onCollapse={() => setSidebarOpen(false)}
          onOpenSettings={() => setSettingsOpen(true)}
          settingsOpen={settingsOpen}
        />
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar
          sidebarOpen={sidebarOpen}
          onExpandSidebar={() => setSidebarOpen(true)}
          theme={theme}
          onToggleTheme={toggle}
          lang={lang}
          onToggleLang={() => setLang((l) => (l === "zh" ? "en" : "zh"))}
          onCheckUpdate={openUpdate}
          updateAvailable={updateAvailable}
        />

        <main className="relative flex min-h-0 min-w-0 flex-1 flex-col">
          {view.name === "dashboard" && (
            <Dashboard onOpenSource={(id) => setView({ name: "source", id })} />
          )}
          {view.name === "hub" && (
            <CacheHub onOpenSource={(id) => setView({ name: "source", id, from: "hub" })} />
          )}
          {view.name === "source" && source && (
            <SourceDetail
              source={source}
              onBack={() => setView(view.from === "hub" ? { name: "hub" } : { name: "dashboard" })}
              onOpenList={() => setDrawerOpen(true)}
            />
          )}
          {view.name === "history" && <HistoryView />}

          {/* 清理中覆盖层：在变暗的视图上显示逐项进度。 */}
          {task.phase === "cleaning" && (
            <div className="absolute inset-0 z-20 flex items-center justify-center bg-black/20 p-6">
              <div className="w-full max-w-md">
                <CleanProgressPanel />
              </div>
            </div>
          )}
        </main>

        {/* 清理结果条（苹果式“撤销”）。文件已移入废纸篓，撤销是真实恢复。 */}
        {undoToast && task.lastResult && (
          <div className="material border-t border-border px-5 py-2.5">
            <div className="flex items-center justify-between gap-4">
              <button
                type="button"
                onClick={() => setDetailOpen(!detailOpen)}
                className="focus-ring interactive flex flex-1 items-center gap-2 text-left text-sm text-text-secondary"
              >
                {detailOpen ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                已释放{" "}
                <span className="tabular font-medium text-text">
                  {formatBytes(task.lastResult.reclaimed)}
                </span>{" "}
                · 文件已移到废纸篓
                {task.items.some((i) => i.state === "failed" || i.state === "skipped") && (
                  <span className="text-2xs text-text-muted">
                    （含{" "}
                    {
                      task.items.filter((i) => i.state === "failed" || i.state === "skipped").length
                    }{" "}
                    项未成功）
                  </span>
                )}
              </button>
              <div className="flex items-center gap-2">
                <Button
                  variant="secondary"
                  size="sm"
                  disabled={task.undoing}
                  onClick={async () => {
                    const ok = await task.undoLast();
                    setUndoToast(!ok);
                  }}
                >
                  {task.undoing ? "恢复中…" : "撤销"}
                </Button>
                <button
                  type="button"
                  onClick={() => setUndoToast(false)}
                  aria-label="关闭"
                  className="focus-ring interactive rounded-sm p-1 text-text-muted hover:text-text"
                >
                  <X size={14} />
                </button>
              </div>
            </div>

            {/* 展开的逐项结果。 */}
            {detailOpen && (
              <div className="mt-2 max-h-48 space-y-1 overflow-auto border-t border-border pt-2">
                {task.items.map((it) => (
                  <div key={it.ruleId} className="flex items-center gap-2.5 text-sm">
                    {it.state === "deleted" && <Check size={13} className="text-regenerable" />}
                    {it.state === "skipped" && <SkipForward size={13} className="text-text-muted" />}
                    {it.state === "failed" && <X size={13} className="text-destructive" />}
                    {it.state === "cleaning" && <Loader2 size={13} className="animate-spin text-accent" />}
                    <span className="flex-1 truncate text-text-secondary">{it.name}</span>
                    <span
                      className={`text-2xs ${
                        it.state === "deleted"
                          ? "text-regenerable"
                          : it.state === "failed"
                            ? "text-destructive"
                            : "text-text-muted"
                      }`}
                    >
                      {it.state === "deleted"
                        ? "已删除"
                        : it.state === "skipped"
                          ? "已跳过"
                          : it.state === "failed"
                            ? "失败"
                            : "处理中"}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      <UpdateDialog />

      {/* 设置模态弹窗：居中 + 背景虚化（§5.2）。 */}
      <SettingsModal open={settingsOpen} onClose={() => setSettingsOpen(false)}>
        <SettingsView />
      </SettingsModal>

      <Drawer open={drawerOpen} onClose={() => setDrawerOpen(false)} title="清理清单">
        <div className="mb-4 text-sm">
          共 <span className="tabular">{selectedItems.length}</span> 项 ·{" "}
          <span className="tabular font-medium">{formatBytes(selectedBytes)}</span>
        </div>

        {selectedItems.map((item) => (
          <div key={item.id} className="card mb-2 p-3">
            <div className="flex items-center justify-between">
              <span className="text-sm">{item.displayName}</span>
              <SizeText bytes={item.bytes} />
            </div>
            <div className="mt-1.5 flex items-center gap-1.5">
              <TypePill value={item.kind} />
              <RegenerabilityPill value={item.regenerability} />
            </div>
          </div>
        ))}

        {selectedItems.some((i) => i.regenerability !== "regenerable") && (
          <div className="mt-3 rounded-lg border border-destructive/30 bg-destructive-soft p-3 text-xs text-destructive">
            清单中包含需重新下载或不可恢复的项目，请逐项确认后再继续。
          </div>
        )}

        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setDrawerOpen(false)}>
            取消
          </Button>
          <Button
            variant="danger"
            onClick={async () => {
              setDrawerOpen(false);
              const payload = Array.from(selected).map((id) => ({
                id,
                name: selectedItems.find((i) => i.id === id)?.displayName ?? id,
              }));
              const reclaimed = await task.runClean(payload);
              clear();
              // 清理后的撤销条：文件进入废纸篓，因此撤销是真实的。
              if (reclaimed > 0) setUndoToast(true);
            }}
          >
            确认清理
          </Button>
        </div>
      </Drawer>
    </div>
  );
}

export default App;
