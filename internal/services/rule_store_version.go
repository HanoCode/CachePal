package services

import "github.com/HanoCode/CachePal/internal/update"

// ruleStoreAppVersion 返回本机客户端版本，用于清单条目的 minAppVersion 判断。
// 版本号由 internal/update.Version 经 -ldflags 注入，开发构建为 "dev"。
// 定义在普通变量里，测试可临时替换。
var ruleStoreAppVersion = func() string { return update.Version }
