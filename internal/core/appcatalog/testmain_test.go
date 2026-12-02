package appcatalog

import (
	"os"
	"testing"
)

// TestMain 把测试期间的 HOME 指向临时目录。
//
// 必要性：包的 init() 会在启动时读取 ~/.cachepal/app-catalog/ 下的远程数据包；
// 而 Update/SaveRemotePack 相关的测试会写这个目录。若不在测试里隔离 HOME，
// 一次 `go test` 就会把假的（仅 1 条记录的）数据包写进开发者的真实用户目录，
// 导致后续运行程序时索引被这份假数据覆盖——开发中确实踩到过。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cachepal-appcatalog-test")
	if err != nil {
		os.Exit(1)
	}
	oldHome := os.Getenv("HOME")
	os.Setenv("HOME", dir)
	code := m.Run()
	os.Setenv("HOME", oldHome)
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
