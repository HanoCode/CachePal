/**
 * Tri-state checkbox with the a11y contract (§7): role="checkbox" +
 * aria-checked="mixed" for the indeterminate state. Used for source rows that
 * aggregate independently-selectable children.
 */
export function TriStateCheckbox({
  checked,
  onChange,
  label,
  indeterminate = false,
}: {
  checked: boolean;
  onChange: () => void;
  label: string;
  indeterminate?: boolean;
}) {
  const state = indeterminate ? "mixed" : checked ? "true" : "false";
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={state}
      aria-label={label}
      onClick={onChange}
      className="focus-ring flex h-4 w-4 shrink-0 items-center justify-center rounded-[3px] border"
      style={{
        borderColor: checked || indeterminate ? "var(--accent)" : "var(--border-strong)",
        background: checked || indeterminate ? "var(--accent)" : "transparent",
      }}
    >
      {checked ? (
        <svg width="10" height="10" viewBox="0 0 12 12" aria-hidden="true">
          <path
            d="M2 6.2 4.8 9 10 3.4"
            fill="none"
            stroke="white"
            strokeWidth="1.8"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      ) : indeterminate ? (
        <span className="h-0.5 w-2 rounded-full bg-white" />
      ) : null}
    </button>
  );
}
