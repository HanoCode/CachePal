import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { Check, ChevronDown, FolderPlus, HardDrive, ScanSearch, X, type LucideIcon } from "lucide-react";

/** 扫描模式：范围不同，但都走完整遍历管线（对齐 mangodisk 的扫描范围语义）。 */
export type FileScanMode = "standard" | "volumes" | "custom";

/** 大文件/重复文件页无结果时的插画。颜色全部取主题 token，深色模式自动适配。 */
function FileScanArt({ kind }: { kind: "large" | "duplicates" }) {
  return (
    <svg viewBox="0 0 200 150" className="h-[150px] w-[200px]" aria-hidden="true">
      <ellipse cx="100" cy="76" rx="72" ry="60" fill="var(--accent-soft)" opacity="0.7" />
      <path d="M32 48h10M37 43v10" stroke="var(--accent)" strokeOpacity="0.35" strokeWidth="2" strokeLinecap="round" />
      <path d="M160 38h8M164 34v8" stroke="var(--accent)" strokeOpacity="0.35" strokeWidth="2" strokeLinecap="round" />
      <circle cx="40" cy="100" r="2.5" fill="var(--accent)" opacity="0.4" />
      <circle cx="160" cy="108" r="3" fill="var(--accent)" opacity="0.35" />

      {kind === "duplicates" ? (
        <>
          <g transform="rotate(-8 76 76)">
            <rect x="43" y="34" width="72" height="88" rx="10" fill="var(--accent-soft)" stroke="var(--accent)" strokeOpacity="0.35" strokeWidth="2" />
            <rect x="54" y="48" width="50" height="30" rx="5" fill="var(--surface)" stroke="var(--border)" />
            <path d="M58 72l12-11 9 8 8-7 11 10" fill="none" stroke="var(--accent)" strokeOpacity="0.6" strokeWidth="2" />
            <path d="M55 88h48M55 97h34" stroke="var(--border-strong)" strokeWidth="3" strokeLinecap="round" opacity="0.45" />
          </g>
          <g transform="rotate(7 124 76)">
            <rect x="86" y="30" width="72" height="88" rx="10" fill="var(--surface)" stroke="var(--border)" strokeWidth="2" />
            <rect x="97" y="45" width="50" height="30" rx="5" fill="var(--accent-soft)" />
            <path d="M101 69l12-11 9 8 8-7 11 10" fill="none" stroke="var(--accent)" strokeOpacity="0.6" strokeWidth="2" />
            <path d="M98 85h48M98 94h34" stroke="var(--border-strong)" strokeWidth="3" strokeLinecap="round" opacity="0.45" />
          </g>
          <rect x="81" y="91" width="40" height="34" rx="11" fill="var(--accent)" />
          <path d="M93 103h16M93 112h16" stroke="white" strokeWidth="3.5" strokeLinecap="round" />
        </>
      ) : (
        <>
          <path d="M57 47a9 9 0 0 1 9-9h41l24 24v69a9 9 0 0 1-9 9H66a9 9 0 0 1-9-9z" fill="var(--accent-soft)" stroke="var(--accent)" strokeOpacity="0.35" strokeWidth="2" />
          <path d="M68 42h31l14 14h-9a9 9 0 0 1-9-9z" fill="var(--surface)" stroke="var(--accent)" strokeOpacity="0.35" />
          <rect x="79" y="68" width="48" height="34" rx="5" fill="var(--surface)" stroke="var(--border)" />
          <path d="M84 95l12-12 9 8 8-7 9 11" fill="none" stroke="var(--accent)" strokeOpacity="0.65" strokeWidth="2" />
          <circle cx="91" cy="77" r="3" fill="var(--accent)" opacity="0.55" />
          <path d="M80 112h46M80 121h28" stroke="var(--border-strong)" strokeWidth="3" strokeLinecap="round" opacity="0.45" />
          <rect x="119" y="96" width="36" height="36" rx="12" fill="var(--accent)" />
          <path d="M132 117l9-9m0 0h-7m7 0v7M135 111l-9 9m0 0h7m-7 0v-7" fill="none" stroke="white" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" />
        </>
      )}
    </svg>
  );
}

/**
 * 标准/选择磁盘/自定义清理分裂按钮。菜单项直接发起对应模式的扫描流程；
 * Portal 到 body 避免被滚动区裁切，样式走语义 token 以适配深浅主题。
 * 深度清理页头部复用：primaryLabel 改为「重新扫描」，variant 走描边样式。
 */
export function ScanModeButton({
  mode,
  onSelect,
  onScan,
  t,
  primaryLabel,
  variant = "accent",
  disabled = false,
}: {
  mode: FileScanMode;
  onSelect: (mode: FileScanMode) => void;
  onScan: () => void;
  t: (key: string) => string;
  /** 主按钮文案；默认「开始扫描」，结果页重扫时可传「重新扫描」。 */
  primaryLabel?: string;
  /** accent = 实心品牌色（空态页）；outline = 白底描边（页头，与 secondary Button 同款）。 */
  variant?: "accent" | "outline";
  disabled?: boolean;
}) {
  const modes: { value: FileScanMode; icon: LucideIcon; label: string; description: string }[] = [
    { value: "standard", icon: ScanSearch, label: t("标准扫描"), description: t("检查当前用户目录中的大文件和开发产物") },
    { value: "volumes", icon: HardDrive, label: t("选择磁盘"), description: t("在其他磁盘中查找更多开发文件") },
    { value: "custom", icon: FolderPlus, label: t("自定义清理"), description: t("按指定目录和文件大小查找文件") },
  ];
  const variantClass =
    variant === "accent"
      ? "bg-accent text-white shadow-sm shadow-accent/25 hover:bg-accent-hover"
      : "bg-surface border border-border text-text shadow-sm hover:bg-surface-2";

  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState<{ top: number; left: number } | null>(null);

  useLayoutEffect(() => {
    if (!open) {
      setPosition(null);
      return;
    }
    const btn = buttonRef.current;
    const menu = menuRef.current;
    if (!btn || !menu) return;
    const r = btn.getBoundingClientRect();
    const gap = 8;
    const margin = 8;
    const below = r.bottom + gap + menu.offsetHeight + margin <= window.innerHeight;
    const left = Math.max(margin, Math.min(r.right - menu.offsetWidth, window.innerWidth - menu.offsetWidth - margin));
    setPosition({ top: below ? r.bottom + gap : Math.max(margin, r.top - gap - menu.offsetHeight), left });
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!wrapRef.current?.contains(target) && !menuRef.current?.contains(target)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const selectMode = (next: FileScanMode) => {
    onSelect(next);
    setOpen(false);
  };

  // outline（页头）走紧凑尺寸：高度对齐 --control-h，菜单收窄；accent（空态页）保持大尺寸。
  const compact = variant === "outline";
  const heightClass = compact ? "h-[var(--control-h)]" : "h-10";
  const primarySizeClass = compact ? "px-3 text-xs" : "px-5 text-sm";

  return (
    <div className="relative inline-flex" ref={wrapRef}>
      <button
        type="button"
        onClick={onScan}
        disabled={disabled}
        className={`focus-ring interactive ${heightClass} rounded-l-lg ${primarySizeClass} font-medium disabled:pointer-events-none disabled:opacity-40 ${variantClass}`}
      >
        {primaryLabel ?? t("开始扫描")}
      </button>
      <button
        ref={buttonRef}
        type="button"
        aria-label={t("扫描模式")}
        aria-haspopup="menu"
        aria-expanded={open}
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
        className={`focus-ring interactive inline-flex ${heightClass} ${compact ? "w-8" : "w-10"} items-center justify-center rounded-r-lg border-l border-white/30 disabled:pointer-events-none disabled:opacity-40 ${variantClass} ${
          variant === "outline" ? "border-l-border border-white/0" : ""
        }`}
      >
        <ChevronDown size={compact ? 14 : 16} />
      </button>
      {open &&
        createPortal(
          <div
            ref={menuRef}
            role="menu"
            className={`dialog-surface fixed z-[60] border border-border bg-surface ${
              compact ? "w-[300px] rounded-xl p-1.5" : "w-[350px] rounded-2xl p-2"
            }`}
            style={{ boxShadow: "var(--shadow-pop)", top: position?.top ?? -9999, left: position?.left ?? -9999 }}
          >
            {modes.map(({ value, icon: Icon, label, description }) => (
              <button
                key={value}
                type="button"
                role="menuitem"
                onClick={() => selectMode(value)}
                className={`flex w-full items-start text-left hover:bg-surface-2 ${
                  compact ? "gap-2.5 rounded-lg px-2.5 py-2" : "gap-3 rounded-xl px-3 py-3"
                } ${mode === value ? "bg-accent-soft" : ""}`}
              >
                <Icon size={compact ? 16 : 20} className="mt-0.5 shrink-0 text-text" />
                <span className="min-w-0">
                  <span className={`block font-semibold text-text ${compact ? "text-xs" : "text-sm"}`}>{label}</span>
                  <span className={`block leading-relaxed text-text-secondary ${compact ? "mt-0.5 text-2xs" : "mt-1 text-xs"}`}>{description}</span>
                </span>
              </button>
            ))}
          </div>,
          document.body,
        )}
    </div>
  );
}

/**
 * 顶部扫描位置控件：默认「用户的磁盘」（roots 为空），下拉两项切换——
 * 用户的磁盘 / 选择目录；仅当用户选过目录后才显示所选目录（可移除，移除完回到磁盘）。
 */
export function ScanLocationPicker({
  roots,
  onAdd,
  onRemove,
  onClear,
  t,
}: {
  roots: string[];
  onAdd: () => void;
  onRemove: (path: string) => void;
  onClear: () => void;
  t: (key: string) => string;
}) {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState<{ top: number; left: number } | null>(null);

  useLayoutEffect(() => {
    if (!open) {
      setPosition(null);
      return;
    }
    const btn = buttonRef.current;
    const menu = menuRef.current;
    if (!btn || !menu) return;
    const r = btn.getBoundingClientRect();
    const gap = 6;
    const margin = 8;
    const below = r.bottom + gap + menu.offsetHeight + margin <= window.innerHeight;
    const left = Math.max(margin, Math.min(r.left, window.innerWidth - menu.offsetWidth - margin));
    setPosition({ top: below ? r.bottom + gap : Math.max(margin, r.top - gap - menu.offsetHeight), left });
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!wrapRef.current?.contains(target) && !menuRef.current?.contains(target)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const label = roots.length === 0
    ? t("用户的磁盘")
    : roots.length === 1
      ? shortPath(roots[0])
      : `${shortPath(roots[0])} +${roots.length - 1}`;

  return (
    <div className="relative" ref={wrapRef}>
      <button
        ref={buttonRef}
        type="button"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="focus-ring interactive flex h-[var(--control-h)] max-w-[220px] items-center gap-2 rounded-lg border border-border bg-surface px-2.5 text-xs text-text shadow-sm"
      >
        <HardDrive size={14} className="shrink-0 text-text-muted" />
        <span className="truncate">{label}</span>
        <ChevronDown size={14} className="shrink-0 text-text-muted" />
      </button>
      {open &&
        createPortal(
          <div
            ref={menuRef}
            role="menu"
            className="dialog-surface fixed z-[60] w-[280px] rounded-lg border border-border bg-surface p-1.5"
            style={{ boxShadow: "var(--shadow-pop)", top: position?.top ?? -9999, left: position?.left ?? -9999 }}
          >
            {roots.map((root) => (
              <div key={root} className="flex items-center gap-2 rounded-md px-2 py-1.5 hover:bg-surface-2">
                <HardDrive size={14} className="shrink-0 text-text-muted" />
                <span className="min-w-0 flex-1 truncate font-mono text-2xs text-text" title={root}>{root}</span>
                <button
                  type="button"
                  aria-label={t("移除")}
                  onClick={() => onRemove(root)}
                  className="focus-ring interactive rounded p-1 text-text-muted hover:text-text"
                >
                  <X size={13} />
                </button>
              </div>
            ))}
            {roots.length > 0 && <div className="my-1 h-px bg-border" />}
            <button
              type="button"
              role="menuitemradio"
              aria-checked={roots.length === 0}
              onClick={() => {
                onClear();
                setOpen(false);
              }}
              className="flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-xs text-text hover:bg-surface-2"
            >
              <HardDrive size={14} className="shrink-0 text-text-muted" />
              <span className="min-w-0 flex-1">{t("用户的磁盘")}</span>
              {roots.length === 0 && <Check size={14} className="shrink-0 text-accent" />}
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setOpen(false);
                onAdd();
              }}
              className="flex w-full items-center gap-2 rounded-md px-2 py-2 text-left text-xs text-text hover:bg-surface-2"
            >
              <FolderPlus size={14} className="shrink-0 text-text-muted" />
              {t("选择目录")}
            </button>
          </div>,
          document.body,
        )}
    </div>
  );
}

/** 路径过长时只展示最后一段；根目录沿用 macOS 的卷标。 */
function shortPath(path: string): string {
  if (path === "/" || path === "") return "Macintosh HD";
  const parts = path.split(/[\\/]/).filter(Boolean);
  return parts[parts.length - 1] ?? path;
}

/**
 * 两个清理页共用的无结果引导：插画 + 标题 + 说明 + 扫描按钮。
 * 主按钮按上次模式重扫；下拉三项分别进入标准/磁盘/自定义扫描流程。
 */
export function FileScanIntro({
  kind,
  title,
  description,
  onScan,
  scanMode,
  onSelectMode,
  t,
}: {
  kind: "large" | "duplicates";
  title: string;
  description: string;
  onScan: () => void;
  scanMode: FileScanMode;
  onSelectMode: (mode: FileScanMode) => void;
  t: (key: string) => string;
}) {
  return (
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center px-6 py-10 text-center">
      <FileScanArt kind={kind} />
      <h2 className="mt-5 text-xl font-medium tracking-tight text-text">{title}</h2>
      <p className="mt-2 max-w-xl text-sm leading-normal text-text-secondary">{description}</p>
      <div className="mt-6">
        <ScanModeButton mode={scanMode} onSelect={onSelectMode} onScan={onScan} t={t} />
      </div>
    </div>
  );
}
