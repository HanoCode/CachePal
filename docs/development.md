# 开发指南

## 环境

- Go 1.25（go.mod 为 go 1.25.0）。
- Node.js 22（与 CI 一致）。
- Wails CLI v3.0.0-beta.27：go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0-beta.27
- Windows 上运行 .sh 脚本需要 Git Bash。
- 制作 Windows 安装包需要 NSIS（build/windows/nsis）。

## 常用命令

| 命令 | 用途 |
| --- | --- |
| wails3 dev | 前端热更新与 Go 热重载，端口 9245 |
| wails3 generate bindings | Go 服务方法变更后重新生成 frontend/bindings |
| wails3 build | 本机构建 |
| wails3 task windows:build ARCH=amd64 CACHEPAL_VERSION=0.1.0 | Windows 构建并注入版本号 |
| wails3 task windows:package | 生成 NSIS 安装包 |
| go build ./cmd/cachepal | 构建 CLI |
| go test ./... | 全量单测 |
| cd frontend 后 npx tsc --noEmit | 前端类型检查 |
| GOOS=windows go vet ./internal/... | Windows 交叉 vet |
| bash scripts/test-update.sh | 本地更新链路测试（尚未实际运行） |
| bash scripts/verify-uninstall-linux.sh | Linux Flatpak/Snap/AppImage 卸载清单实机前置检查 |
| powershell -ExecutionPolicy Bypass -File scripts/verify-uninstall-windows.ps1 | Windows 注册表卸载清单实机前置检查 |

## 版本号

- 运行时版本来自 internal/update.Version，默认值为 dev。
- 发布时由 CACHEPAL_VERSION 经 -ldflags -X 注入（见 build/windows/Taskfile.yml）。
- build/config.yml 的 info.version 需要手动与发布版本保持一致（当前 0.1.0）。
- 发布时推送形如 v0.1.0 的 tag，由 .github/workflows/release.yml 构建并发布。
- 本地构建的版本为 dev，设置页显示 dev，更新检查显示「开发版本」，这是预期行为。

## 新增内置规则

1. 在 internal/core/rule/rules/ 下新建 <工具名>.toml，参考 npm.toml。
2. rule.LoadBuiltin 通过 embed 加载，Validate 会校验字段。
3. 运行 go test ./internal/core/rule/... 确认通过。
4. 只有过程逻辑无法用数据表达时，才用 clean.RegisterHook 注册钩子。

## 新增 Wails 服务方法

1. 在 internal/services 中实现方法，只组合 core。
2. 新增服务时，在 internal/app/app.go 的 Services 列表中注册。
3. 运行 wails3 generate bindings。
4. 前端从 frontend/bindings/github.com/HanoCode/CachePal/internal/services 导入。

## 新增 CLI 子命令

在 internal/cli/cli.go 的 switch 中增加分支，并更新 usage()。stdout 只输出一份 JSON，诊断信息走 stderr。

## 在线更新：本地测试

- scripts/test-update.sh（Git Bash）或 scripts/test-update.ps1：构建旧版 0.0.1 与新版 0.1.1，在 127.0.0.1:8000 起静态服务器，设置 CACHEPAL_UPDATE_FEED 后启动旧版。
- 测试目录为 ~/cachepal-update-test。不要把 app 目录指向日常使用的安装路径。
- 状态：脚本尚未实际运行。

## 发布

- 工作流：.github/workflows/release.yml。
- 更新源接口：docs/update-api.md。

## 故障排查

- 前端找不到新增的 Go 方法：重新运行 wails3 generate bindings。
- Windows 替换 exe 失败并提示被占用：通常是杀毒软件或同步盘占用，稍后重试。
- 测试脚本报找不到 wails3 task 子任务：确认当前目录是仓库根目录，且 Taskfile.yml 中的 windows 包含存在。
