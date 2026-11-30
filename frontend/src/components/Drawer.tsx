import { useEffect } from "react";
import { AnimatePresence, motion } from "motion/react";

/**
 * Right-side drawer (§6 confirm-list). Apple "fluid" behavior:
 * - Spring-driven (damping 0.8, response 0.3 — Apple's sheet values), so it can
 *   be grabbed and reversed mid-flight rather than running a fixed keyframe.
 * - Enters and exits along the SAME path (from/to the right) — spatial consistency.
 * - Backdrop is subtle so the main list stays readable. Esc closes.
 *
 * We animate transform/opacity only (compositor-friendly). AnimatePresence runs
 * the exit spring on unmount; `animate` starts from the live value on interrupt.
 */
export function Drawer({
  open,
  onClose,
  title,
  children,
}: {
  open: boolean;
  onClose: () => void;
  title: React.ReactNode;
  children: React.ReactNode;
}) {
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  return (
    <AnimatePresence>
      {open && (
        <div className="fixed inset-0 z-40">
          {/* Scrim: dim to focus. Fades with the panel. */}
          <motion.div
            className="absolute inset-0 bg-black/30"
            onClick={onClose}
            aria-hidden="true"
            initial={{ opacity: 0 }}
            animate={{ opacity: 1 }}
            exit={{ opacity: 0 }}
            transition={{ duration: 0.18, ease: "easeOut" }}
          />
          <motion.aside
            role="dialog"
            aria-modal="true"
            aria-label={typeof title === "string" ? title : "清单"}
            className="glass-panel absolute right-0 top-0 flex h-full w-[400px] flex-col"
            initial={{ x: "100%" }}
            animate={{ x: 0 }}
            exit={{ x: "100%" }}
            transition={{
              type: "spring",
              damping: 0.8,
              duration: 0.3,
            }}
          >
            <header className="flex h-12 shrink-0 items-center justify-between border-b border-border px-4">
              <h2 className="text-sm font-semibold">{title}</h2>
              <button
                type="button"
                onClick={onClose}
                aria-label="关闭"
                className="focus-ring interactive rounded-lg p-1 text-text-secondary hover:bg-surface-2 hover:text-text"
              >
                <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
                  <path
                    d="M4 4l8 8M12 4l-8 8"
                    stroke="currentColor"
                    strokeWidth="1.5"
                    strokeLinecap="round"
                  />
                </svg>
              </button>
            </header>
            <div className="flex-1 overflow-auto p-4">{children}</div>

          </motion.aside>
        </div>
      )}
    </AnimatePresence>
  );
}
