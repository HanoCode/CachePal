//go:build dev

// 开发构建：允许用环境变量覆盖更新源（端到端测试 scripts/test-update.sh 使用）。
// 正式构建里同一变量被忽略，见 feed_release.go。
package update

import "os"

// feedEnv 是开发构建下可覆盖更新源的环境变量名。
const feedEnv = "CACHEPAL_UPDATE_FEED"

// feedOverride 返回环境变量给出的更新源；开发构建生效。
func feedOverride() string {
	return os.Getenv(feedEnv)
}

// feedIsDev 报告当前是否为开发构建。
func feedIsDev() bool { return true }
