import { t } from "@/lib/i18n";
import { useEffect, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useScrollFade } from "@/lib/useScrollFade";
import { AnimatePresence, motion } from "motion/react";
import { X } from "lucide-react";

/**
 * 通用居中模态弹窗：背景虚化 + Esc / 点击遮罩关闭 + 弹簧入场（与 SettingsModal 同款手感）。
 * 供「关于」「社群」复用；设置弹窗保持原样不动。
 * dismissible=false 用于活动操作：Esc、遮罩点击与关闭按钮全部失效，只有所属工作流能结束它。
 * initialFocusSelector 让破坏性确认默认聚焦安全项，而不是确认按钮。
 */
export function Modal({
  open,
  onClose,
  label,
  width = 440,
  dismissible = true,
  initialFocusSelector,
  children,
}: {
  open: boolean;
  onClose: () => void;
  label: string;
  width?: number;
  dismissible?: boolean;
  initialFocusSelector?: string;
  children: ReactNode;
}) {
  const scrollRef = useScrollFade<HTMLDivElement>();
  const focusRoot = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open || !dismissible) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, dismissible, onClose]);

  // scrollRef 已指向当前 dialog 根节点，直接在此查找安全操作即可。
  useEffect(() => {
    if (!open || !initialFocusSelector) return;
    focusRoot.current?.querySelector<HTMLElement>(initialFocusSelector)?.focus();
  }, [open, initialFocusSelector]);

  // Portal 到 body：父级 .scroll-fade 的 mask-image 会限制 fixed 定位，
  // 不脱离该层时遮罩与弹窗会被裁在内容区。
  return createPortal(
    <AnimatePresence>
      {open && (
        <div className="fixed inset-0 z-50 flex items-center justify-center p-6">
          <motion.div
            className="absolute inset-0 bg-black/25"
            style={{ backdropFilter: "blur(14px) saturate(140%)" }}
            onClick={dismissible ? onClose : undefined}
            aria-hidden="true"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.18, ease: "easeOut" }}
          />
          <motion.div
            role="dialog"
            aria-modal="true"
            aria-label={label}
            ref={(node) => { focusRoot.current = node; scrollRef(node); }}
            className="dialog-surface scroll-fade relative max-h-[90vh] w-full overflow-y-auto rounded-xl border border-border bg-surface p-6"
            style={{ maxWidth: width, boxShadow: "var(--shadow-pop)" }}
            initial={{ opacity: 0, scale: 0.96, y: 12 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            exit={{ opacity: 0, scale: 0.97, y: 8 }}
            transition={{ type: "spring", duration: 0.3, bounce: 0 }}
          >
            {dismissible && (
              <button
                type="button"
                onClick={onClose}
                aria-label={t("关闭")}
                className="icon-tilt focus-ring interactive absolute right-4 top-4 rounded-lg p-1 text-text-muted hover:bg-surface-2 hover:text-accent"
              >
                <X size={16} />
              </button>
            )}
            {children}
          </motion.div>
        </div>
      )}
    </AnimatePresence>,
    document.body,
  );
}
