// Package app 的 WebView 导航守门。
//
// 背景：CachePal 的 Go 服务经 Wails 绑定暴露给渲染层，渲染层可能被引导去
// 加载远程页面（`window.location = …`）。Wails v3 beta.27 的 macOS 实现只按
// 消息前缀（`wails:`）判别桥调用，没有校验消息来源，且未安装
// WKNavigationDelegate 的导航策略回调；一旦主框架导航到外部页面，那个页面
// 就站在了 Go 服务的调用面上。
//
// 防线（纵深，不依赖上游版本）：
//  1. 前端引导层：任何导航前先确认目标仍在本地 origin，否则拦截。它覆盖
//     `window.location` 赋值、`location.href/replace/assign`、链接点击、
//     表单提交与 `window.open`；
//  2. 导航后复核：每次 `WebViewDidStartProvisionalNavigation` 检查当前
//     location，若已离开本地 origin，立即调用 `window.stop()` 并跳回首页。
//
// 引导层只能通过 Wails 在导航完成时注入到**顶层窗口**的脚本来安装，外部
// 页面无法在加载前抢先覆盖；`stop()` + 跳回让「被注入的页面」最多停留一
// 个导航周期，而不是成为一个可交互的会话。
//
// 真正的修复仍在服务端：升级到校验 origin 的 Wails 版本后，这里可以作为
// 第二道防线保留。
package app

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// appOrigin 是嵌入资源在 WebView 中的来源。生产构建下 Wails 通过
// `wails://` 自定义 scheme 提供资源；开发模式下是 Vite/本地服务。
// 判据取「host 为空（自定义 scheme 或 devserver 的本地地址）或回环地址」，
// 因此不需要在编译期区分 dev / production。
const appOriginExpression = `(() => {
  const u = location;
  const proto = u.protocol;
  const host = u.hostname;
  return (proto === 'wails:' || ((proto === 'http:' || proto === 'https:') &&
    (host === 'localhost' || host === '127.0.0.1' || host === '[::1]' || host === '::1')));
})()`

// navigationGuard 返回安装导航守门的脚本。脚本幂等：重复执行只替换一次。
func navigationGuard() string {
	return `(() => {
  if (window.__cachepalNavGuard) { return; }
  window.__cachepalNavGuard = true;
  const local = ` + appOriginExpression + `;
  const block = (target) => {
    if (!local) { return false; }
    // 空目标（锚点）与同源导航放行。
    if (target === undefined || target === null || target === '') { return false; }
    let u;
    try { u = new URL(String(target), location.href); } catch (e) { return false; }
    const sameOrigin = u.protocol === location.protocol && u.host === location.host;
    const safeScheme = u.protocol === 'wails:' || u.protocol === 'http:' || u.protocol === 'https:';
    return !(sameOrigin && safeScheme);
  };
  // location.assign / replace
  try {
    const assign = Location.prototype.assign;
    Location.prototype.assign = function (t) { if (block(t)) { return; } return assign.call(this, t); };
    const replace = Location.prototype.replace;
    Location.prototype.replace = function (t) { if (block(t)) { return; } return replace.call(this, t); };
  } catch (e) {}
  // location.href 赋值走 defineProperty 拦截（实例属性）
  try {
    const hrefDesc = Object.getOwnPropertyDescriptor(Location.prototype, 'href');
    if (hrefDesc && hrefDesc.set) {
      Object.defineProperty(location, 'href', {
        configurable: true,
        get: hrefDesc.get.bind(location),
        set(t) { if (block(t)) { return; } hrefDesc.set.call(location, t); },
      });
    }
  } catch (e) {}
  // 链接点击：外部链接交给系统打开，不离开本地页面。
  document.addEventListener('click', (ev) => {
    const a = ev.target && ev.target.closest ? ev.target.closest('a[href]') : null;
    if (!a) { return; }
    const href = a.getAttribute('href') || '';
    if (href.startsWith('#')) { return; }
    if (block(href)) {
      ev.preventDefault();
      ev.stopPropagation();
    }
  }, true);
  // 表单提交与 window.open 也一并拦截。
  document.addEventListener('submit', (ev) => {
    const action = ev.target && ev.target.getAttribute ? ev.target.getAttribute('action') : '';
    if (action && block(action)) { ev.preventDefault(); ev.stopPropagation(); }
  }, true);
  const open = window.open;
  window.open = function (t) { if (block(t)) { return null; } return open.apply(this, arguments); };
})();`
}

// navigationRecovery 在导航开始后复核当前地址，若已离开本地 origin
// 则停止加载并回到首页，避免外部页面成为可交互的会话。
func navigationRecovery() string {
	return `(() => {
  const local = ` + appOriginExpression + `;
  if (!local) {
    try { window.stop(); } catch (e) {}
    try { location.replace('/'); } catch (e) {}
  }
})();`
}

// installNavigationGuard 为每个顶层窗口安装导航守门。
func installNavigationGuard(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	// 每次导航完成时重装（页面被替换后 window 上的标记随之丢失）。
	win.RegisterHook(events.Mac.WebViewDidFinishNavigation, func(*application.WindowEvent) {
		win.ExecJS(navigationGuard())
	})
	// 导航开始即复核：外部页面不会被当作正常页面留下来。
	win.RegisterHook(events.Mac.WebViewDidStartProvisionalNavigation, func(*application.WindowEvent) {
		win.ExecJS(navigationRecovery())
	})
	// 首次加载：WebView 尚未完成导航，ExecJS 会排队到 runtime 就绪后执行。
	win.ExecJS(navigationGuard())
}
