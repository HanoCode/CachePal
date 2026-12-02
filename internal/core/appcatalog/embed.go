package appcatalog

import _ "embed"

// 内置软件信息库的资源文件。
//
// 数据以 gzip 压缩的 JSON 形式直接存放在仓库里
// （internal/core/appcatalog/data/catalog.json.gz），由 scripts/appcatalog/gen.go
// 生成后提交。之所以保留数据本体而不是 Go 字节切片源码：
//   - 审阅 diff 时能看出是数据变化，而不是几万行十六进制；
//   - 可以直接通过 GitHub 下载/校验，也是在线更新的原始来源；
//   - 不会拖慢编辑器与大文件扫描。
//
// 换源（重新生成数据）只需覆盖该文件，无需改动任何 Go 代码。

//go:embed data/catalog.json.gz
var builtinCatalogGz []byte
