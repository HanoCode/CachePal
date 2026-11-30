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
      className="focus-ring relative h-5 w-9 shrink-0 rounded-full transition-colors"
      style={{ background: checked ? "var(--accent)" : "var(--border-strong)" }}
    >
      <span
        className="absolute top-0.5 h-4 w-4 rounded-full bg-white shadow transition-transform"
        style={{ left: checked ? "18px" : "2px" }}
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
        className="focus-ring h-[var(--control-h)] appearance-none rounded-md border border-border bg-surface-2 pl-3 pr-8 text-sm text-text"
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
    <div className="flex h-[var(--control-h)] items-center rounded-md border border-border bg-surface-2">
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
        className="focus-ring h-full w-16 rounded-md bg-transparent px-2 text-right text-sm tabular-nums text-text [appearance:textfield] [&::-webkit-inner-spin-button]:appearance-none [&::-webkit-outer-spin-button]:appearance-none"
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
      className="inline-flex h-[var(--control-h)] rounded-md border border-border bg-surface-2 p-0.5"
    >
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          role="radio"
          aria-checked={value === o.value}
          onClick={() => onChange(o.value)}
          className={`focus-ring rounded-[5px] px-2.5 text-2xs font-medium ${
            value === o.value ? "bg-surface text-text shadow-sm" : "text-text-secondary hover:text-text"
          }`}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}
