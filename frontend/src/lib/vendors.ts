import type { SourceCategory } from "@/services/types";
import { t } from "@/lib/i18n";

/** 汇总页分类的展示名与排序（order 越小越靠前）。 */
export const CATEGORY_META: Record<SourceCategory, { label: string; order: number }> = {
  agent: { label: "AI Agent", order: 0 },
  devtool: { label: "开发工具", order: 1 },
  devenv: { label: "开发环境", order: 2 },
  browser: { label: "浏览器", order: 3 },
  system: { label: "系统", order: 4 },
  social: { label: "社交通讯", order: 5 },
  office: { label: "办公效率", order: 6 },
  game: { label: "游戏", order: 7 },
  diagnostic: { label: "诊断修复", order: 8 },
  other: { label: "其他", order: 9 },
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
  wechat: "微信",
  qq: "QQ",
  dingtalk: "钉钉",
  lark: "飞书",
  wps: "WPS",
  apple: "Apple",
  slack: "Slack",
  steam: "Steam",
  epic: "Epic",
  battlenet: "战网",
};

/** 品牌 logo 地址表。logo 待从 worldvectorlogo 获取后按 vendor 填入。 */
const LOGO_URLS: Record<string, string> = {
  // Default示例 logos - 从 worldvectorlogo.com 获取后填入
  // 格式: vendor: "https://cdn.worldvectorlogo.com/logo/svg_name.svg"
  claude: "https://cdn.worldvectorlogo.com/logo/svg/claude.svg",
  codex: "https://cdn.worldvectorlogo.com/logo/svg/codex.svg",
  vscode: "https://cdn.worldvectorlogo.com/logo/svg/vscode.svg",
  jetbrains: "https://cdn.worldvectorlogo.com/logo/svg/jetbrains.svg",
  chrome: "https://cdn.worldvectorlogo.com/logo/svg/chrome.svg",
  firefox: "https://cdn.worldvectorlogo.com/logo/svg/firefox.svg",
  chromium: "https://cdn.worldvectorlogo.com/logo/chromium.svg",
};

/** 返回 vendor 对应的 logo 地址；没有则返回 null，界面回退为通用图标。 */
export function getVendorLogo(vendor: string): string | null {
  return LOGO_URLS[vendor] ?? null;
}

/** 品牌显示名，空 vendor 显示为“未归属”。 */
export function vendorLabel(vendor: string): string {
  if (!vendor) return t("未归属");
  return VENDOR_LABEL[vendor] ?? vendor;
}

/** 分类显示名。 */
export function categoryLabel(c: SourceCategory): string {
  return t(CATEGORY_META[c]?.label ?? "其他");
}
