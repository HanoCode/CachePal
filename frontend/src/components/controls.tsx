/**
 * Form controls used by the Settings view. All share --control-h height and a
 * single focus ring. Switch = accessible toggle; Select = native dropdown
 * styled to match; NumberField = numeric input with unit suffix.
 */
import type { SelectHTMLAttributes } from "react";
import { ChevronDown } from "lucide-react";

export function Switch({
  checked,
  onChange,
  label,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      onClick={() => onChange(!checked)}
      className="focus-ring interactive relative h-[22px] w-10 shrink-0 rounded-full border-2 border-transparent transition-colors"
      style={{
        background: checked ? "var(--accent)" : "var(--border-strong)",
        boxShadow: checked ? "0 1px 2px var(--accent-soft)" : "none",
      }}
    >
      <span
        className="absolute left-0.5 top-1/2 h-4 w-4 rounded-full bg-white shadow-sm transition-transform"
        style={{ transform: `translate(${checked ? "16px" : "0"}, -50%)` }}
      />
    </button>
  );
}

export function Select<T extends string>({
  value,
  onChange,
  options,
  label,
  ...rest
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: string }[];
  label: string;
} & Omit<SelectHTMLAttributes<HTMLSelectElement>, "value" | "onChange">) {
  return (
    <div className="relative">
      <select
        aria-label={label}
        value={value}
        onChange={(e) => onChange(e.target.value as T)}
        className="focus-ring h-[var(--control-h)] appearance-none rounded-lg border border-border bg-surface pl-3 pr-8 text-sm text-text shadow-sm"
        {...rest}
      >
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {o.label}
          </option>
        ))}
      </select>
      <ChevronDown size={14} className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-text-muted" />
    </div>
  );
}

export function NumberField({
  value,
  onChange,
  unit,
  label,
  min = 0,
  max = 9999,
}: {
  value: number;
  onChange: (v: number) => void;
  unit?: string;
  label: string;
  min?: number;
  max?: number;
}) {
  return (
    <div className="flex h-[var(--control-h)] items-center rounded-lg border border-border bg-surface shadow-sm">
      <input
        type="number"
        aria-label={label}
        value={value}
        min={min}
        max={max}
        onChange={(e) => {
          const n = Number(e.target.value);
          if (!Number.isNaN(n)) onChange(Math.min(max, Math.max(min, n)));
        }}
        className="focus-ring h-full w-16 rounded-lg bg-transparent px-2 text-right text-sm tabular-nums text-text [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
      />
      {unit && <span className="pr-2.5 text-2xs text-text-muted">{unit}</span>}
    </div>
  );
}

/** Segmented control for 2–3 mutually exclusive options. */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  label,
}: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: string }[];
  label: string;
}) {
  return (
    <div
      role="radiogroup"
      aria-label={label}
      className="inline-flex h-[var(--control-h)] rounded-lg border border-border bg-surface-2 p-0.5"
    >
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={`focus-ring interactive rounded-md px-2.5 text-2xs font-medium ${
            value === o.value ? "bg-surface text-text shadow-sm" : "text-text-secondary hover:text-text"
          }`}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}
