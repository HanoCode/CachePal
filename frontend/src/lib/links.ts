/** 官网地址。待确认后填入；留空时侧边栏的“官网”按钮处于禁用状态。 */
export const OFFICIAL_SITE_URL = "https://cachepal.ecod.cc";

/**
 * 用系统默认浏览器打开外部链接。
 * 桌面端（Wails）走 BrowserOpenURL；浏览器预览下退回 window.open。
 */
export function openExternal(url: string) {
  if (!url) return;
  const rt = (window as unknown as { runtime?: { BrowserOpenURL?: (u: string) => void } }).runtime;
  if (rt?.BrowserOpenURL) {
    rt.BrowserOpenURL(url);
  } else {
    window.open(url, "_blank", "noopener");
  }
}
