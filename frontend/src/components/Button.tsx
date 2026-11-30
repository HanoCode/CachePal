import type { ButtonHTMLAttributes } from "react";
import type { LucideIcon } from "lucide-react";

type Variant = "primary" | "secondary" | "danger" | "ghost";
type Size = "sm" | "md";

/**
 * Unified button. All buttons share height (--control-h), radius, type and
 * focus ring. Icon + label gap is fixed. Variant controls color only.
 */
export function Button({
  variant = "secondary",
  size = "md",
  icon: Icon,
  iconRight: IconRight,
  children,
  className = "",
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: Variant;
  size?: Size;
  icon?: LucideIcon;
  iconRight?: LucideIcon;
}) {
  const variants: Record<Variant, string> = {
    primary: "bg-accent text-white hover:bg-accent-hover",
    secondary: "border border-border text-text hover:bg-surface-2",
    danger: "border border-destructive text-destructive hover:bg-destructive-soft",
    ghost: "text-text-secondary hover:bg-surface-2 hover:text-text",
  };
  const sizes: Record<Size, string> = {
    sm: "h-[var(--control-h)] px-2.5 text-2xs",
    md: "h-[var(--control-h)] px-3 text-sm",
  };
  return (
    <button
      type="button"
      className={`focus-ring inline-flex items-center justify-center gap-1.5 rounded-md font-medium transition-colors disabled:opacity-40 disabled:pointer-events-none ${variants[variant]} ${sizes[size]} ${className}`}
      {...rest}
    >
      {Icon && <Icon size={14} />}
      {children}
      {IconRight && <IconRight size={14} />}
    </button>
  );
}
