package app

import (
	"strings"
	"testing"
)

// TestNavigationGuardCoversAllNavigationSinks 防止有人为了「少一点代码」删掉
// 某个导航入口：守门脚本必须同时覆盖 location 赋值、assign/replace、链接
// 点击、表单提交与 window.open，并且组合后的脚本是合法可解析的形态。
func TestNavigationGuardCoversAllNavigationSinks(t *testing.T) {
	src := navigationGuard()
	for _, needle := range []string{
		"Location.prototype.assign",
		"Location.prototype.replace",
		"Object.getOwnPropertyDescriptor(Location.prototype, 'href')",
		"addEventListener('click'",
		"addEventListener('submit'",
		"window.open =",
		"window.__cachepalNavGuard",
	} {
		if !strings.Contains(src, needle) {
			t.Fatalf("navigation guard is missing %q", needle)
		}
	}
	// 幂等标记必须包住整个脚本，避免每次导航叠加监听器。
	if !strings.Contains(src, "if (window.__cachepalNavGuard) { return; }") {
		t.Fatal("navigation guard must be idempotent")
	}
}

// TestNavigationOriginExpression 锁定「本地 origin」判据：生产走 wails:
// 自定义 scheme，开发走本地回环，两者都放行；外部 http(s) 站点不放行。
func TestNavigationOriginExpression(t *testing.T) {
	src := appOriginExpression
	for _, needle := range []string{"'wails:'", "'localhost'", "'127.0.0.1'"} {
		if !strings.Contains(src, needle) {
			t.Fatalf("origin expression is missing %q", needle)
		}
	}
	// 不能把任意 https 都当成本地：http(s) 必须同时命中回环主机名。
	if !strings.Contains(src, "host === 'localhost'") || !strings.Contains(src, "host === '127.0.0.1'") {
		t.Fatal("http(s) origins must be restricted to loopback hosts")
	}
	if strings.Contains(src, "return true") {
		t.Fatal("origin expression must not contain an unconditional allow")
	}
}

// TestNavigationRecoveryStopsForeignPage 复核脚本必须在离开本地 origin 时
// 停止加载并跳回首页。
func TestNavigationRecoveryStopsForeignPage(t *testing.T) {
	src := navigationRecovery()
	for _, needle := range []string{"window.stop()", "location.replace('/')"} {
		if !strings.Contains(src, needle) {
			t.Fatalf("navigation recovery is missing %q", needle)
		}
	}
}
