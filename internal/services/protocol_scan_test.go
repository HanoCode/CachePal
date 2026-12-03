package services

import (
	"testing"
	"time"
)

// TestProtocolScanHasCooldown 验证 cachepal://scan 的冷却：
// 网页可以反复触发协议链接，扫描本身只读但全盘遍历会占满 CPU/IO，
// 因此同一分钟内第二次协议扫描必须直接放弃。
func TestProtocolScanHasCooldown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ts := &TaskService{Settings: &SettingsService{path: t.TempDir() + "/settings.json"}}

	// 第一次协议扫描：允许执行（空 home，扫描很快返回）。
	if _, err := ts.ScanFromProtocol(); err != nil {
		t.Fatalf("first protocol scan: %v", err)
	}
	// 冷却期内第二次：直接返回取消结果，不进入扫描。
	res, err := ts.ScanFromProtocol()
	if err != nil {
		t.Fatalf("second protocol scan: %v", err)
	}
	if !res.Cancelled {
		t.Fatal("扫描冷却期内第二次协议扫描应被跳过")
	}
}

// TestProtocolScanCooldownExpires 验证冷却过期后可以再次扫描，
// 且普通 Scan() 入口不受冷却影响。
func TestProtocolScanCooldownExpires(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ts := &TaskService{Settings: &SettingsService{path: t.TempDir() + "/settings.json"}}

	if _, err := ts.ScanFromProtocol(); err != nil {
		t.Fatal(err)
	}
	// 把上次时间推回冷却期之前。
	ts.protocolScanMu.Lock()
	ts.lastProtocolScan = time.Now().Add(-2 * protocolScanCooldown)
	ts.protocolScanMu.Unlock()

	res, err := ts.ScanFromProtocol()
	if err != nil {
		t.Fatal(err)
	}
	if res.Cancelled {
		t.Fatal("冷却过期后协议扫描应恢复执行")
	}

	// 普通入口（GUI / 托盘 / 自动扫描）不读冷却。
	ts.protocolScanMu.Lock()
	ts.lastProtocolScan = time.Now()
	ts.protocolScanMu.Unlock()
	if _, err := ts.Scan(); err != nil {
		t.Fatalf("manual scan must ignore the protocol cooldown: %v", err)
	}
}
