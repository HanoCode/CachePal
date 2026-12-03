//go:build !dev

// 正式构建：更新源不可被环境变量覆盖。
//
// 为什么：CACHEPAL_UPDATE_FEED 一旦在正式构建里生效，任何能影响本进程环境
// 的同机程序或父进程都能把更新源换成自己的服务器。虽然安装包仍有 SHA-256
// 校验，但校验值同样来自那个被替换的源，等于没有校验。因此正式构建固定
// 使用编译期常量 defaultFeed。
package update

// feedOverride 在正式构建中恒为空：环境变量被忽略。
func feedOverride() string { return "" }

// feedIsDev 报告当前是否为开发构建。
func feedIsDev() bool { return false }
