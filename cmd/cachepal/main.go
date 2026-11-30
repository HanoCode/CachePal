// cachepal 是 CachePal 的无头 CLI 入口。GUI（根目录 main.go）与 CLI 背后
// 是同一个 core 引擎；本文件只做分发，逻辑在 internal/cli。
package main

import (
	"os"

	"github.com/HanoCode/CachePal/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
