/** Display helpers. Bytes arrive pre-computed from the backend (§1). */

const UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

/** Human-readable size: 1234567 → "1.2 MB". Lists show this, not raw bytes. */
export function formatBytes(bytes: number): string {
  if (bytes <= 0) return "0 B";
  const exp = Math.min(
    Math.floor(Math.log(bytes) / Math.log(1024)),
    UNITS.length - 1,
  );
  const value = bytes / 1024 ** exp;
  const decimals = exp === 0 || value >= 100 ? 0 : value >= 10 ? 1 : 2;
  return `${value.toFixed(decimals)} ${UNITS[exp]}`;
}

/** Full precision for the hover tooltip (§1). */
export function formatBytesExact(bytes: number): string {
  return `${bytes.toLocaleString("en-US")} 字节`;
}

/** "12 天前" / "今天" from a day count. */
export function formatDaysAgo(days: number | null): string {
  if (days === null) return "—";
  if (days === 0) return "今天";
  if (days === 1) return "1 天前";
  return `${days} 天前`;
}

/** Relative scan time: ISO → "刚刚" / "N 分钟前". */
export function formatScanTime(iso: string): string {
  const diffMin = Math.floor((Date.now() - new Date(iso).getTime()) / 60000);
  if (diffMin < 1) return "刚刚";
  if (diffMin < 60) return `${diffMin} 分钟前`;
  const h = Math.floor(diffMin / 60);
  if (h < 24) return `${h} 小时前`;
  return `${Math.floor(h / 24)} 天前`;
}

/** Thousands-separated count. */
export function formatCount(n: number): string {
  return n.toLocaleString("en-US");
}
