import type { SourceCategory } from "@/services/types";

/** 汇总页分类的展示名与排序（order 越小越靠前）。 */
export const CATEGORY_META: Record<SourceCategory, { label: string; order: number }> = {
  agent: { label: "AI Agent", order: 0 },
  devtool: { label: "开发工具", order: 1 },
  devenv: { label: "开发环境", order: 2 },
  browser: { label: "浏览器", order: 3 },
  system: { label: "系统", order: 4 },
  other: { label: "其他", order: 5 },
};

/** 品牌显示名；未登记的 vendor 直接显示原始值。 */
export const VENDOR_LABEL: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  ollama: "Ollama",
  chrome: "Chrome",
  edge: "Edge",
  firefox: "Firefox",
  npm: "npm",
  go: "Go",
  pip: "pip",
  uv: "uv",
  vscode: "VS Code",
  jetbrains: "JetBrains IDE",
  rust: "Rust（cargo / rustup）",
  sccache: "sccache",
};

/** 品牌 logo 地址表。logo 待从 worldvectorlogo 获取后按 vendor 填入。 */
const LOGO_URLS: Record<string, string> = {};

/** 返回 vendor 对应的 logo 地址；没有则返回 null，界面回退为通用图标。 */
export function getVendorLogo(vendor: string): string | null {
  return LOGO_URLS[vendor] ?? null;
}

/** 品牌显示名，空 vendor 显示为“未归属”。 */
export function vendorLabel(vendor: string): string {
  if (!vendor) return "未归属";
  return VENDOR_LABEL[vendor] ?? vendor;
}

/** 分类显示名。 */
export function categoryLabel(c: SourceCategory): string {
  return CATEGORY_META[c]?.label ?? "其他";
}
