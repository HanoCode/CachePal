import { formatBytes, formatBytesExact } from "@/lib/format";

/**
 * Human-readable size, right-aligned tabular numerals, exact bytes on hover (§1).
 */
export function SizeText({
  bytes,
  className = "",
}: {
  bytes: number;
  className?: string;
}) {
  return (
    <span
      title={formatBytesExact(bytes)}
      className={`tabular text-text tabular-nums ${className}`}
    >
      {formatBytes(bytes)}
    </span>
  );
}
