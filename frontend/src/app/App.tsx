import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Events } from "@wailsio/runtime";
import { useMouseHalo } from "@/lib/mouseHaloEffect";
import { useScrollFade } from "@/lib/useScrollFade";
import {
  Home,
  LayoutDashboard,
  Blocks,
  Activity,
  PackageOpen,
  HardDriveDownload,
  FileCog,
  Power,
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
  Users,
  Info,
  CircleHelp,
  Wrench,
  Rocket,
  FileSearch,
  Copy,
  PieChart,
  Bot,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { useScanStore } from "@/stores/scanStore";
import { useSettingsStore } from "@/stores/settingsStore";
import { useSelectionStore } from "@/stores/selectionStore";
import { useTaskStore } from "@/stores/taskStore";
import { showToast } from "@/stores/toastStore";
import { useTheme } from "@/lib/theme";
import { t, useT } from "@/lib/i18n";
import { useUpdateStore } from "@/stores/updateStore";
import { UpdateDialog } from "@/components/UpdateDialog";
import { OFFICIAL_SITE_URL, openExternal } from "@/lib/links";
import type { CacheItem } from "@/services/types";
import { Dashboard } from "@/views/Dashboard";
import { SystemOverview } from "@/views/SystemOverview";
import { SourceDetail } from "@/views/SourceDetail";
import { useChildStore } from "@/stores/childStore";
import { CHILD_KEY_SEP, isChildKey, ruleIdOfKey } from "@/lib/selectionKeys";
import { HistoryView } from "@/views/HistoryView";
import { SettingsView } from "@/views/SettingsView";
import { Drawer } from "@/components/Drawer";
import { SettingsModal } from "@/components/SettingsModal";
import { AboutModal } from "@/components/AboutModal";
import { CommunityModal } from "@/components/CommunityModal";
import { GuideModal } from "@/components/GuideModal";
import { CleanProgressPanel } from "@/components/TaskProgressPanel";
import { Button } from "@/components/Button";
import { RegenerabilityPill, TypePill } from "@/components/pills";
import { SizeText } from "@/components/SizeText";
import { diskBreakdown, formatBytes } from "@/lib/format";
import { DiskSegmentsBar } from "@/components/DiskMeterCard";
import { BrandMark } from "@/components/BrandMark";
import { StartupSplash } from "@/components/StartupSplash";
import { Toast } from "@/components/Toast";
import { RecoveryNotice } from "@/components/RecoveryNotice";
import { SelectionBar } from "@/components/SelectionBar";
import { PageShell } from "@/components/PageShell";
import { ScanCoverageNotice } from "@/components/ScanCoverageNotice";
import { SkillsView } from "@/views/SkillsView";
import { AiHubView } from "@/views/AiHubView";
import { ProcessView } from "@/views/ProcessView";
import { StartupView } from "@/views/StartupView";
import { AppManagementView } from "@/views/AppManagementView";
import { SlimView } from "@/views/SlimView";
import { RegistryView } from "@/views/RegistryView";
import { LargeFilesView } from "@/views/LargeFilesView";
import { DuplicatesView } from "@/views/DuplicatesView";
import { DiskAnalysisView } from "@/views/DiskAnalysisView";
import { Modal } from "@/components/Modal";
import { SystemMaintenanceView } from "@/views/SystemMaintenanceView";
import { SystemOptimizationView } from "@/views/SystemOptimizationView";

type View =
  | { name: "overview" }
  | { name: "dashboard" }
  | { name: "skills" }
  | { name: "aihub" }
  | { name: "process" }
  | { name: "startup" }
  | { name: "uninstall" }
  | { name: "slim" }
  | { name: "registry" }
  | { name: "largefiles" }
  | { name: "dupes" }
  | { name: "disk" }
  | { name: "maintenance" }
  | { name: "optimization" }
  | { name: "history" }
  | { name: "source"; id: string };

/** 侧边栏主导航，参考 mangodisk 分组展示：存储空间 / 隐私与安全 / 系统工具。
 *  labelKey 为 null 的组不渲染分组标题（概览置顶、清理历史作为次级入口垫底）。
 *  sysmaint 键标记系统维护模块入口：由对应设置开关决定是否渲染（§15），
 *  整组条目都被开关关掉时，分组标题一并隐藏。
 *  大文件/重复文件清理复用该机制，开关是既有的 largeFilesEnabled 与新增的
 *  duplicateFilesEnabled（默认关，docs/sysmaint-design.md §4）。 */
type NavItem = {
  key: string;
  labelKey: string;
  icon: LucideIcon;
  view: View;
  sysmaint?:
    | "sysmaintMetrics"
    | "sysmaintProcess"
    | "sysmaintStartup"
    | "sysmaintUninstall"
    | "sysmaintRegistry"
    | "sysmaintSlim"
    | "sysmaintDisk"
    | "largeFilesEnabled"
    | "duplicateFilesEnabled";
};

const NAV_GROUPS: { labelKey: string | null; items: NavItem[] }[] = [
  // 不分组：概览
  {
    labelKey: null,
    items: [{ key: "overview", labelKey: "nav.overview", icon: Home, view: { name: "overview" } }],
  },
  // 存储空间：深度清理（扫描）、大文件、重复文件、磁盘分析
  {
    labelKey: "nav.group.storage",
    items: [
      { key: "dashboard", labelKey: "nav.scan", icon: LayoutDashboard, view: { name: "dashboard" } },
      { key: "largefiles", labelKey: "nav.largefiles", icon: FileSearch, view: { name: "largefiles" }, sysmaint: "largeFilesEnabled" },
      { key: "dupes", labelKey: "nav.dupes", icon: Copy, view: { name: "dupes" }, sysmaint: "duplicateFilesEnabled" },
      { key: "disk", labelKey: "nav.disk", icon: PieChart, view: { name: "disk" }, sysmaint: "sysmaintDisk" },
    ],
  },
  // AI 工具：已安装 agent 的扫描与清理（总览 → 详情，页面内面包屑返回）+ 技能
  {
    labelKey: "nav.group.ai",
    items: [
      { key: "aihub", labelKey: "nav.aihub", icon: Bot, view: { name: "aihub" } },
      { key: "skills", labelKey: "nav.skills", icon: Blocks, view: { name: "skills" } },
    ],
  },
  // 隐私与安全：注册表残留清理
  {
    labelKey: "nav.group.privacy",
    items: [
      { key: "registry", labelKey: "nav.registry", icon: FileCog, view: { name: "registry" }, sysmaint: "sysmaintRegistry" },
    ],
  },
  // 系统工具：应用、启动项、进程、优化、瘦身、维护
  {
    labelKey: "nav.group.system",
    items: [
      { key: "uninstall", labelKey: "nav.uninstall", icon: PackageOpen, view: { name: "uninstall" }, sysmaint: "sysmaintUninstall" },
      { key: "startup", labelKey: "nav.startup", icon: Power, view: { name: "startup" }, sysmaint: "sysmaintStartup" },
      { key: "process", labelKey: "nav.process", icon: Activity, view: { name: "process" }, sysmaint: "sysmaintProcess" },
      { key: "optimization", labelKey: "nav.optimization", icon: Rocket, view: { name: "optimization" } },
      { key: "slim", labelKey: "nav.slim", icon: HardDriveDownload, view: { name: "slim" }, sysmaint: "sysmaintSlim" },
      { key: "maintenance", labelKey: "nav.maintenance", icon: Wrench, view: { name: "maintenance" }, sysmaint: "sysmaintMetrics" },
    ],
  },
  // 不分组：清理历史（次级导航，位于分组之后）
  {
    labelKey: null,
    items: [{ key: "history", labelKey: "nav.history", icon: History, view: { name: "history" } }],
  },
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
      className={`icon-tilt focus-ring interactive flex h-[var(--control-h-lg)] items-center gap-2.5 rounded-lg px-3 text-sm disabled:cursor-not-allowed disabled:opacity-40 ${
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
      className="icon-tilt focus-ring interactive flex h-[var(--control-h)] min-w-[var(--control-h)] items-center justify-center gap-1 rounded-lg px-1.5 text-text-secondary hover:bg-accent-soft hover:text-accent"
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
  onOpenAbout,
  onOpenCommunity,
}: {
  view: View;
  onNavigate: (v: View) => void;
  onCollapse: () => void;
  onOpenSettings: () => void;
  onOpenAbout: () => void;
  onOpenCommunity: () => void;
}) {
  const t = useT();
  return (
    <nav className="material flex w-56 shrink-0 flex-col border-r border-border">
      {/* 顶部标题栏：左侧 88px 留给 macOS 红绿灯，右端只保留收起按钮。整行可拖动窗口。 */}
      <div
        className="flex h-[var(--titlebar-h)] shrink-0 items-center pt-2 pr-2"
        style={{ ["--wails-draggable" as string]: "drag" }}
      >
        <span className="w-[88px] shrink-0" aria-hidden="true" />
        <div className="flex-1" />
        <ChromeButton label={t("top.collapse")} onClick={onCollapse}>
          <PanelLeftClose size={16} />
        </ChromeButton>
      </div>

      {/* 品牌区：Logo + 名称，位于标题栏下方的侧栏顶部。 */}
      <div className="flex min-w-0 items-center gap-2.5 px-5 pt-3">
        <BrandMark variant="breathe" size={32} title={t("CachePal 吉祥物")} />
        <div className="min-w-0 leading-tight">
          <div className="truncate text-md font-semibold">CachePal</div>
          <div className="truncate text-2xs text-text-muted">{t("AI 缓存管家")}</div>
        </div>
      </div>

      {/* 主导航：存储空间 / 隐私与安全 / 系统工具 分组（对齐 mangodisk） */}
      <div className="flex flex-col p-3 pt-2">
        {NAV_GROUPS.map(({ labelKey, items }, groupIdx) => {
          // 系统维护入口由设置开关控制渲染（默认关 → 隐藏）。
          const visible = items.filter(({ sysmaint }) => {
            if (!sysmaint) return true;
            return useSettingsStore.getState().settings[sysmaint] === true;
          });
          // 整组被开关关掉时，分组标题一并隐藏。
          if (visible.length === 0) return null;
          return (
            <div key={labelKey ?? `plain-${groupIdx}`} className="flex flex-col gap-0.5">
              {labelKey && (
                <div className="px-3 pb-1 pt-3 text-2xs font-medium text-text-muted">{t(labelKey)}</div>
              )}
              {visible.map(({ key, labelKey, icon, view: target }) => {
                // 钻取到来源详情时，始终高亮扫描入口。
                const isActive =
                  key === "dashboard"
                    ? view.name === "dashboard" || view.name === "source"
                    : view.name === key;
                return (
                  <SidebarAction
                    key={key}
                    icon={icon}
                    label={t(labelKey)}
                    active={isActive}
                    onClick={() => onNavigate(target)}
                  />
                );
              })}
            </div>
          );
        })}
      </div>

      <div className="flex-1" />

      {/* 底部：左「用户社群」右「设置/关于」一行。磁盘余量已移到顶栏左侧。 */}
      <div className="border-t border-border p-3">
        <div className="flex items-center justify-between gap-1">
          <button
            type="button"
            onClick={onOpenCommunity}
            className="icon-tilt focus-ring interactive group flex h-[var(--control-h-lg)] min-w-0 items-center gap-2 rounded-lg px-2 text-sm text-text-secondary hover:bg-surface-2 hover:text-accent"
          >
            <span className="flex h-6 w-6 shrink-0 items-center justify-center rounded-md bg-accent-soft text-accent">
              <Users size={14} />
            </span>
            <span className="truncate">{t("用户群")}</span>
            <ChevronRight size={13} className="shrink-0 opacity-60 transition-colors duration-[var(--motion-fast)]" />
          </button>
          <ChromeButton label={t("设置")} onClick={onOpenSettings}>
            <SettingsIcon size={16} />
          </ChromeButton>
          <ChromeButton label={t("关于")} onClick={onOpenAbout}>
            <Info size={16} />
          </ChromeButton>
        </div>
      </div>
    </nav>
  );
}

/** 顶栏左侧磁盘条：磁盘名 + 已使用/总量 + 四段比例条（macOS 存储式样），可用量在条内。 */
function DiskSummary() {
  const disk = useScanStore((s) => s.headerDisk ?? s.summary?.disk);
  const sources = useScanStore((s) => s.summary?.sources);
  if (!disk) {
    return (
      <div
        className="flex h-[var(--control-h)] w-[240px] shrink-0 items-center rounded-lg px-3 text-2xs text-text-muted"
        style={{
          background: "linear-gradient(100deg, var(--accent-soft), transparent)",
          border: "1px solid var(--accent-soft)",
        }}
      >
        {t("加载磁盘信息…")}
      </div>
    );
  }
  const d = diskBreakdown(disk, sources);
  return (
    <div
      className="flex h-9 w-[240px] shrink-0 flex-col justify-center gap-0.5 rounded-lg px-3"
      style={{
        background: "linear-gradient(100deg, var(--accent-soft) 0%, transparent 100%)",
        border: "1px solid var(--accent-soft)",
        boxShadow: "var(--shadow-card)",
      }}
      title={`${disk.label} · ${t("已使用")} ${formatBytes(d.usedBytes)}/${formatBytes(d.totalBytes)}`}
    >
      <div className="flex items-baseline justify-between gap-2 leading-none">
        <span className="truncate text-2xs text-text-secondary">{disk.label}</span>
        <span className="tabular shrink-0 text-2xs font-medium tabular-nums">
          {t("已使用")} {formatBytes(d.usedBytes)}/{formatBytes(d.totalBytes)}
        </span>
      </div>
      <DiskSegmentsBar d={d} className="h-1" showFreeLabel={false} accentOnly />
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
  onOpenWebsite,
  onOpenGuide,
  updateAvailable,
}: {
  sidebarOpen: boolean;
  onExpandSidebar: () => void;
  theme: "light" | "dark";
  onToggleTheme: () => void;
  lang: "zh" | "en";
  onToggleLang: () => void;
  onCheckUpdate: () => void;
  onOpenWebsite: () => void;
  onOpenGuide: () => void;
  updateAvailable: boolean;
}) {
  const t = useT();
  return (
    <div
      className="material relative flex h-[var(--titlebar-h)] shrink-0 items-center gap-1 border-b border-border pt-2 pr-3"
      style={{ ["--wails-draggable" as string]: "drag" }}
    >
      {!sidebarOpen && (
        <>
          <span className="w-[88px] shrink-0" aria-hidden="true" />
          <ChromeButton label={t("top.expand")} onClick={onExpandSidebar}>
            <PanelLeft size={16} />
          </ChromeButton>
        </>
      )}
      {/* 磁盘余量：顶栏水平垂直居中（绝对定位，不受 pt-2 影响）。 */}
      <div className="pointer-events-none absolute left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2">
        <DiskSummary />
      </div>
      {/* 占位，把右侧按钮推到最右 */}
      <div className="flex-1" />
      <button
        type="button"
        onClick={onOpenWebsite}
        title={t("访问官网")}
        aria-label={t("访问官网")}
        style={{ ["--wails-draggable" as string]: "no-drag" }}
        className="focus-ring interactive group mr-1 flex h-[var(--control-h)] items-center gap-1.5 rounded-lg px-2 text-xs text-text-secondary hover:bg-accent-soft hover:text-accent"
      >
        <Globe size={15} className="transition-transform duration-[var(--motion-base)] ease-[var(--motion-ease)] group-hover:rotate-12" />
        <span className="relative">
          {t("官网")}
          <span className="absolute -bottom-0.5 left-0 h-px w-full bg-accent opacity-0 transition-opacity duration-[var(--motion-fast)] group-hover:opacity-100" />
        </span>
      </button>
      <ChromeButton label={updateAvailable ? t("top.updateAvailable") : t("top.checkUpdate")} onClick={onCheckUpdate}>
        {/* 有新版本（已发现、下载中或已下载）时，图标右上角显示角标。 */}
        <span className="relative flex items-center justify-center">
          <RefreshCw size={16} />
          {updateAvailable && (
            <span className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full bg-accent ring-2 ring-surface" />
          )}
        </span>
      </ChromeButton>
      <ChromeButton
        label={theme === "light" ? t("top.toDark") : t("top.toLight")}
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
        label={t("top.switchLang")}
        onClick={onToggleLang}
      >
        <Languages size={16} />
        <span className="text-2xs font-medium">{t("top.langShort")}</span>
      </ChromeButton>
      {/* 操作指南：参考图版式，内容按 CachePal 实际流程编写。 */}
      <ChromeButton label={t("操作指南")} onClick={onOpenGuide}>
        <CircleHelp size={16} />
      </ChromeButton>
    </div>
  );
}

export function App() {
  const mouseHaloEnabled = useSettingsStore((s) => s.settings.mouseHaloEnabled);
  useMouseHalo(mouseHaloEnabled);
  // 首页保留为产品介绍页；系统状态概览是独立导航页。
  // 概览同时承担产品首页和系统状态页，避免启动时落到已废弃的 home 路由。
  const [view, setView] = useState<View>({ name: "overview" });
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [drawerOpen, setDrawerOpen] = useState(false);
  // 勾选「仅测量」项时的确认：确认前先撤销勾选，确认后再放回清单。
  const [measurePending, setMeasurePending] = useState<{
    keys: string[];
    labels: string[];
    allNoPathDelete: boolean;
  } | null>(null);
  const confirmedMeasureKeys = useRef<Set<string>>(new Set());
  const prevSelected = useRef<Set<string>>(new Set(useSelectionStore.getState().selected));
  // 托盘事件只注册一次；用 ref 取最新的清理入口，避免 effect 依赖导致重复订阅。
  const requestCleanRef = useRef<() => void>(() => {});
  const [undoToast, setUndoToast] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  const undoListRef = useScrollFade<HTMLDivElement>();
  // 设置改为居中模态弹窗（背景虚化），不再是主区路由页。
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [aboutOpen, setAboutOpen] = useState(false);
  const [communityOpen, setCommunityOpen] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  // 语言切换目前只改变按钮状态，界面文案尚未国际化。
  const lang = useSettingsStore((s) => s.settings.language) === "en" ? "en" : "zh";
  const { theme, toggle } = useTheme();

  const {
    summary,
    state: scanState,
    startScan,
    loadDisk,
    loadLastScan,
    error: scanError,
    clearError: clearScanError,
    background: scanBackground,
    setBackground: setScanBackground,
    permissionPrompt,
    permissionPaths,
    dismissPermissionPrompt,
    openPermissionSettings,
  } = useScanStore();
  const scanCoverage = useScanStore((s) => s.summary?.coverage);
  const { selected, clear } = useSelectionStore();
  const loadSettings = useSettingsStore((s) => s.load);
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

  // 清理进行中：Esc 不得关闭任何弹窗或隐藏唯一的进度信号。capture 阶段拦截，
  // 覆盖 Modal/Drawer 各自注册的 window keydown 监听。
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (useTaskStore.getState().phase !== "cleaning") return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopImmediatePropagation();
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);

  // 托盘菜单动作：跳转视图、开始扫描或清理选中项。事件载荷按 Wails3 的多种包装形式解包。
  useEffect(() => {
    Events.On("tray:navigate", (e: any) => {
      const raw = e?.data ?? e;
      const action = Array.isArray(raw) ? raw[0] : raw;
      if (action === "scan") {
        setView({ name: "dashboard" });
        void startScan();
        return;
      }
      if (action === "clean") {
        setView({ name: "dashboard" });
        if (useSelectionStore.getState().selected.size === 0) {
          showToast(t("请先勾选要清理的项"), "info");
          return;
        }
        // 走现有 requestClean：按设置弹清单或直接清理，保留风险确认闸门。
        requestCleanRef.current();
        return;
      }
      if (action === "hub") setView({ name: "dashboard" });
      if (action === "history") setView({ name: "history" });
      if (action === "dashboard") setView({ name: "dashboard" });
      if (action === "settings") setSettingsOpen(true);
      if (action === "update") openUpdate();
      if (action === "settingsChanged") void loadSettings();
    });
  }, [startScan, openUpdate, loadSettings]);

  // 启动即取磁盘容量与上次扫描结果；两者都不触发全量扫描。
  useEffect(() => {
    void loadDisk();
    void loadLastScan();
  }, [loadDisk, loadLastScan]);

  // 启动后是否后台自动扫描由设置 autoScanOnLaunch 决定。设置加载完成后只判断一次，
  // 之后的重新扫描仍走各视图里的按钮。
  const settingsLoaded = useSettingsStore((s) => s.loaded);
  const autoScanOnLaunch = useSettingsStore((s) => s.settings.autoScanOnLaunch);
  const launchScanDecided = useRef(false);
  useEffect(() => {
    if (!settingsLoaded || launchScanDecided.current) return;
    launchScanDecided.current = true;
    if (autoScanOnLaunch && scanState === "idle" && !summary) void startScan();
  }, [settingsLoaded, autoScanOnLaunch, scanState, summary, startScan]);

  // 扫描完成后回到扫描概览，用户从来源列表点击后再进入左右分屏清理页。
  // 已在结果页重新扫描时保留当前上下文，避免扫描期间打断用户正在查看的来源。
  const previousScanState = useRef(scanState);
  useEffect(() => {
    if (previousScanState.current === "scanning" && scanState === "done") {
      setView((current) => (current.name === "source" ? current : { name: "dashboard" }));
    }
    previousScanState.current = scanState;
  }, [scanState]);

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

  // 所有勾选入口（扫描概览、明细页、按空间勾选）统一在这里拦截：
  // 新增的 measure_only 未确认前先撤销勾选，弹窗确认后再放回。
  useEffect(() => {
    const added = Array.from(selected).filter((k) => !prevSelected.current.has(k));
    prevSelected.current = new Set(selected);
    // 取消勾选后再次勾选仍需重新确认。
    for (const k of Array.from(confirmedMeasureKeys.current)) {
      if (!selected.has(k)) confirmedMeasureKeys.current.delete(k);
    }
    const pending = added.filter((k) => {
      if (confirmedMeasureKeys.current.has(k)) return false;
      const ruleId = isChildKey(k) ? ruleIdOfKey(k) : k;
      return itemById.get(ruleId)?.risk === "measure_only";
    });
    if (pending.length === 0) return;

    const reverted = new Set(selected);
    pending.forEach((k) => reverted.delete(k));
    useSelectionStore.setState({ selected: reverted });
    prevSelected.current = reverted;

    const labels = pending.map((k) => {
      const ruleId = isChildKey(k) ? ruleIdOfKey(k) : k;
      const parent = itemById.get(ruleId);
      const child = isChildKey(k) ? (kids[ruleId] ?? []).find((x) => x.key === k) : undefined;
      return child ? `${parent?.displayName ?? ruleId} · ${child.name}` : parent?.displayName ?? k;
    });
    const allNoPathDelete = pending.every((k) => {
      const ruleId = isChildKey(k) ? ruleIdOfKey(k) : k;
      return itemById.get(ruleId)?.noPathDelete === true;
    });
    setMeasurePending({ keys: pending, labels, allNoPathDelete });
  }, [selected, itemById, kids]);

  // 清单行：规则键取规则名与大小；子项键取子项名与大小（来自 childStore）。
  const selectedItems = useMemo(() => {
    const rows: {
      id: string;
      displayName: string;
      bytes: number;
      kind: CacheItem["kind"];
      regenerability: CacheItem["regenerability"];
      risk?: string;
      impactWarning?: string;
      rebuildCost?: string;
      rebuildCostNote?: string;
      requiresNetwork?: boolean;
      shared?: boolean;
      affectsLoginState?: boolean;
      postCleanHint?: string;
      noPathDelete?: boolean;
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
          risk: parent.risk,
          impactWarning: parent.impactWarning,
          rebuildCost: parent.rebuildCost,
          rebuildCostNote: parent.rebuildCostNote,
          requiresNetwork: parent.requiresNetwork,
          shared: parent.shared,
          affectsLoginState: parent.affectsLoginState,
          postCleanHint: parent.postCleanHint,
          noPathDelete: parent.noPathDelete,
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
          risk: item.risk,
          impactWarning: item.impactWarning,
          rebuildCost: item.rebuildCost,
          rebuildCostNote: item.rebuildCostNote,
          requiresNetwork: item.requiresNetwork,
          shared: item.shared,
          affectsLoginState: item.affectsLoginState,
          postCleanHint: item.postCleanHint,
          noPathDelete: item.noPathDelete,
        });
      }
    }
    return rows;
  }, [selected, itemById, kids]);
  const selectedBytes = selectedItems.reduce((a, i) => a + i.bytes, 0);

  /** 执行清理（清单抽屉确认后与免确认路径共用）。 */
  const runCleanNow = async (confirmMeasureOnly = false) => {
    const payload = Array.from(selected).map((id) => ({
      id,
      name: selectedItems.find((i) => i.id === id)?.displayName ?? id,
    }));
    const reclaimed = await task.runClean(payload, confirmMeasureOnly);
    clear();
    // 清理后的撤销条：文件进入废纸篓，因此撤销是真实的。
    if (reclaimed > 0) setUndoToast(true);
  };

  /**
   * 清理入口：按设置「清理确认策略」决定是否先弹出清单（DESIGN §3.3）。
   * always：每次都弹清单；non-regenerable：全部可再生时直接清理；
   * never：safe / regret 直接清理，其余仍弹清单。
   */
  const requestClean = () => {
    if (selectedItems.length === 0) return;
    const policy = useSettingsStore.getState().settings.confirmPolicy;
    // 永久删除永远二次确认（DESIGN §3.3），不受确认策略影响。
    const permanent = useSettingsStore.getState().settings.defaultMethod === "permanent";
    const noConfirm =
      selectedItems.length > 0 &&
      !permanent &&
      !selectedItems.some((i) => i.risk === "measure_only") &&

      (policy === "never"
        ? selectedItems.every((i) => i.risk === "safe" || i.risk === "regret")
        : policy === "non-regenerable"
          ? selectedItems.every((i) => i.regenerability === "regenerable")
          : false);
    if (noConfirm) void runCleanNow();
    else setDrawerOpen(true);
  };
  requestCleanRef.current = requestClean;

  return (
    <div className="flex h-full">
      <StartupSplash ready={settingsLoaded} />
      {sidebarOpen && (
        <Sidebar
          view={view}
          onNavigate={setView}
          onCollapse={() => setSidebarOpen(false)}
          onOpenSettings={() => setSettingsOpen(true)}
          onOpenAbout={() => setAboutOpen(true)}
          onOpenCommunity={() => setCommunityOpen(true)}
        />
      )}

      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar
          sidebarOpen={sidebarOpen}
          onExpandSidebar={() => setSidebarOpen(true)}
          theme={theme}
          onToggleTheme={toggle}
          lang={lang}
          onToggleLang={() => useSettingsStore.getState().update("language", lang === "zh" ? "en" : "zh-CN")}
          onCheckUpdate={openUpdate}
          onOpenWebsite={() => openExternal(OFFICIAL_SITE_URL)}
          onOpenGuide={() => setGuideOpen(true)}
          updateAvailable={updateAvailable}
        />

        <PageShell
          notice={scanCoverage && scanCoverage.skippedCount > 0 ? <ScanCoverageNotice coverage={scanCoverage} /> : undefined}
        >
          <RecoveryNotice />
          {view.name === "overview" && (
            <SystemOverview
              onOpenScan={() => setView({ name: "dashboard" })}
              onOpenAnalysis={() => setView({ name: "dashboard" })}
              onOpenAgents={() => setView({ name: "skills" })}
              onOpenHistory={() => setView({ name: "history" })}
            />
          )}
          {view.name === "dashboard" && (
            <Dashboard onOpenSource={(id) => setView({ name: "source", id })} />
          )}
          {view.name === "skills" && <SkillsView />}
          {view.name === "aihub" && <AiHubView />}
          {view.name === "optimization" && <SystemOptimizationView />}
          {view.name === "maintenance" && <SystemMaintenanceView onNavigate={(next) => setView(next as View)} onOpenSettings={() => setSettingsOpen(true)} />}
          {view.name === "process" && <ProcessView />}
          {view.name === "startup" && <StartupView />}
          {view.name === "uninstall" && <AppManagementView />}
          {view.name === "slim" && <SlimView />}
          {view.name === "registry" && <RegistryView />}
          {view.name === "largefiles" && <LargeFilesView />}
          {view.name === "dupes" && <DuplicatesView />}
          {view.name === "disk" && <DiskAnalysisView />}
          {view.name === "source" && source && (
            <SourceDetail
              source={source}
              onBack={() => setView({ name: "dashboard" })}
            />
          )}
          {view.name === "history" && <HistoryView />}

          {/* 选中项浮动栏：扫描概览与明细页共用，有勾选才显示。 */}
          {(view.name === "dashboard" || view.name === "source") && (
            <SelectionBar
              count={selectedItems.length}
              bytes={selectedBytes}
              onContinue={requestClean}
            />
          )}

          {/* 清理中覆盖层：在变暗的视图上显示逐项进度。 */}
          {task.phase === "cleaning" && (
            <div
              role="dialog"
              aria-modal="true"
              aria-label={t("正在清理…")}
              className="absolute inset-0 z-20 flex items-center justify-center bg-black/20 p-6"
            >
              <div className="w-full max-w-md">
                <CleanProgressPanel />
              </div>
            </div>
          )}
        </PageShell>

        {/* 后台扫描时，非概览页也能看到状态并一键回到进度。 */}
        {scanState === "scanning" && scanBackground && view.name !== "dashboard" && (
          <button
            type="button"
            onClick={() => {
              setView({ name: "dashboard" });
              setScanBackground(false);
            }}
            className="focus-ring interactive card fixed bottom-5 right-5 z-30 flex items-center gap-2 px-3 py-2"
          >
            <Loader2 size={15} className="animate-spin text-accent" />
            <span className="text-sm font-medium">{t("后台扫描中")}</span>
            <span className="text-xs text-text-muted">{t("查看进度")}</span>
          </button>
        )}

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
                {t("已释放")}{" "}
                <span className="tabular font-medium text-text">
                  {formatBytes(task.lastResult.reclaimed)}
                </span>{" "}
                · {t("文件已移到废纸篓")}
                {task.items.some((i) => i.state === "failed" || i.state === "skipped") && (
                  <span className="text-2xs text-text-muted">
                    （{t("含")}{" "}
                    {
                      task.items.filter((i) => i.state === "failed" || i.state === "skipped").length
                    }{" "}
                    {t("项未成功")}）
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
                  {task.undoing ? t("恢复中…") : t("撤销")}
                </Button>
                <button
                  type="button"
                  onClick={() => setUndoToast(false)}
                  aria-label={t("关闭")}
                  className="focus-ring interactive rounded-sm p-1 text-text-muted hover:text-text"
                >
                  <X size={14} />
                </button>
              </div>
            </div>

            {/* 展开的逐项结果。 */}
            {detailOpen && (
              <div ref={undoListRef} className="scroll-fade mt-2 max-h-48 space-y-1 overflow-auto border-t border-border pt-2">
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
                        ? t("已删除")
                        : it.state === "skipped"
                          ? t("已跳过")
                          : it.state === "failed"
                            ? t("失败")
                            : t("处理中")}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
      <Modal open={permissionPrompt} onClose={dismissPermissionPrompt} label={t("检查完全磁盘访问权限")} width={560}>
        <div className="pr-6">
          <h2 className="text-lg font-semibold">{t("检查完全磁盘访问权限")}</h2>
          <p className="mt-2 text-sm text-text-secondary">
            {t("部分受保护的应用数据无法读取，已先跳过扫描。授权后重新扫描即可补全结果。")}
          </p>
          <div className="mt-4 rounded-lg border border-border bg-surface-2 px-3 py-2 text-sm text-text-secondary">
            {t("已跳过")} <span className="tabular font-medium text-text">{permissionPaths.toLocaleString()}</span> {t("处需要权限的路径")}
          </div>
          <div className="mt-5 flex justify-end gap-2">
            <Button variant="secondary" onClick={dismissPermissionPrompt}>{t("暂时跳过")}</Button>
            <Button variant="primary" onClick={() => void openPermissionSettings()}>{t("打开完全磁盘访问设置")}</Button>
          </div>
        </div>
      </Modal>

      <UpdateDialog />

      {/* 扫描失败弹窗：带快捷设置入口，避免错误只藏在空态里。 */}
      <Modal open={!!scanError} onClose={clearScanError} label={t("扫描失败")} width={420}>
        <h2 className="mb-2 pr-6 text-lg font-semibold">{t("扫描失败")}</h2>
        <p className="mb-2 break-words text-sm text-text-secondary">{scanError}</p>
        <p className="mb-5 text-xs text-text-muted">{t("请检查扫描范围与分类设置后重试。")}</p>
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="secondary" onClick={() => { useSettingsStore.getState().reset(); clearScanError(); }}>
            {t("恢复默认")}
          </Button>
          <Button variant="secondary" onClick={() => { clearScanError(); setSettingsOpen(true); }}>
            {t("打开设置")}
          </Button>
          <Button variant="primary" icon={RefreshCw} onClick={() => { clearScanError(); void startScan(); }}>
            {t("重试")}
          </Button>
        </div>
      </Modal>

      {/* 设置模态弹窗：居中 + 背景虚化（§5.2）。 */}
      <SettingsModal open={settingsOpen} onClose={() => setSettingsOpen(false)}>
        <SettingsView />
      </SettingsModal>

      <AboutModal open={aboutOpen} onClose={() => setAboutOpen(false)} />
      <CommunityModal open={communityOpen} onClose={() => setCommunityOpen(false)} />
      <GuideModal open={guideOpen} onClose={() => setGuideOpen(false)} />

      <Modal
        open={measurePending !== null}
        onClose={() => setMeasurePending(null)}
        label={t("确认勾选仅测量项")}
        width={480}
        dismissible={task.phase !== "cleaning"}
        initialFocusSelector="[data-safe-cancel]"
      >
        <h2 className="text-lg font-semibold">{t("确认勾选仅测量项")}</h2>
        <p className="mt-3 text-sm text-text-muted">
          {measurePending?.allNoPathDelete
            ? t("该系统级位置禁止按路径删除，请通过官方命令清理。")
            : t("勾选的模型权重或共享缓存可能破坏工具的 digest 索引，或移除仍被其他工具引用的模型。")}
        </p>
        {measurePending && measurePending.labels.length > 0 && (
          <ul className="mt-2 max-h-32 space-y-1 overflow-y-auto rounded-lg bg-surface-2 px-3 py-2 text-xs text-text-secondary">
            {measurePending.labels.map((label) => (
              <li key={label} className="truncate">· {label}</li>
            ))}
          </ul>
        )}
        <p className="mt-2 text-sm text-text-muted">
          {measurePending?.allNoPathDelete
            ? t("详情面板提供官方命令，可复制后自行在终端执行。")
            : t("确认后才会加入清理清单；文件会先移入回收站，可在清理历史中撤销。")}
        </p>
        <div className="mt-5 flex justify-end gap-2">
          <Button data-safe-cancel variant="secondary" onClick={() => setMeasurePending(null)}>
            {t("取消")}
          </Button>
          {measurePending && !measurePending.allNoPathDelete && (
            <Button
              variant="danger"
              onClick={() => {
                const keys = measurePending.keys;
                keys.forEach((k) => confirmedMeasureKeys.current.add(k));
                const next = new Set(useSelectionStore.getState().selected);
                keys.forEach((k) => next.add(k));
                useSelectionStore.setState({ selected: next });
                setMeasurePending(null);
              }}
            >
              {t("我已知晓，确认勾选")}
            </Button>
          )}
        </div>
      </Modal>

      <Drawer
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        title={t("清理清单")}
        dismissible={task.phase !== "cleaning"}
        initialFocusSelector="[data-safe-cancel]"
      >
        <div className="mb-4 text-sm">
          {t("共")} <span className="tabular">{selectedItems.length}</span> {t("项")} ·{" "}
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
            {(item.rebuildCost || item.requiresNetwork || item.shared || item.affectsLoginState || item.postCleanHint || item.impactWarning) && (
              <div className="mt-2 space-y-0.5 rounded-md bg-muted/50 px-2 py-1.5 text-xs text-muted-foreground">
                {item.rebuildCost && (
                  <div>
                    {t("重建代价：{level}", {
                      level: item.rebuildCostNote
                        ? `${item.rebuildCost}（${item.rebuildCostNote}）`
                        : item.rebuildCost,
                    })}
                  </div>
                )}
                {item.requiresNetwork && <div>{t("需联网重建")}</div>}
                {item.shared && <div>{t("与其他工具共享，实际释放空间可能小于显示值")}</div>}
                {item.affectsLoginState && <div>{t("可能影响登录态")}</div>}
                {item.postCleanHint && <div>{t("重建提示：{hint}", { hint: item.postCleanHint })}</div>}
                {item.impactWarning && <div>{t("清理后果：{warning}", { warning: item.impactWarning })}</div>}
              </div>
            )}
          </div>
        ))}

        {selectedItems.some((i) => i.regenerability !== "regenerable") && (
          <div className="mt-3 rounded-lg border border-destructive/30 bg-destructive-soft p-3 text-xs text-destructive">
            {t("清单中包含需重新下载或不可恢复的项目，请逐项确认后再继续。")}
          </div>
        )}

        <div className="mt-4 flex justify-end gap-2">
          <Button data-safe-cancel variant="secondary" onClick={() => setDrawerOpen(false)}>
            {t("取消")}
          </Button>
          <Button
            variant="danger"
            onClick={() => {
              // 勾选时已做过风险确认；这里把标志传给后端闸门即可。
              void runCleanNow(selectedItems.some((i) => i.risk === "measure_only"));
            }}
          >
            {t("确认清理")}
          </Button>
        </div>
      </Drawer>

      <Toast />
    </div>
  );
}

export default App;
