# AGENTS.md

本文件是 AI 编码代理在本仓库工作时必须遵守的约定。改动前先读对应文档，再动代码。

## 项目速览

- CachePal 是 Go + Wails v3（beta.27）+ React / TypeScript / Vite 的桌面应用，扫描并清理 AI agent 与开发工具产生的可再生缓存。
- 定位：开发者仪表盘，不是安全卫士。所有交互围绕「空间去哪了、哪些能安全删、删了会发生什么」。
- 同时提供无头 CLI（cmd/cachepal）与在线更新（internal/update）。

## 先读哪些文档

- DESIGN.md：风险模型、安全决策、设计 token。标注「必须 / 禁止 / 永远」的条目是硬约束。
- todo.md：仓库中实际跟踪的待办文件（工作区中同时可见的 TODO.md 与之是同一个文件）。
- docs/project-overview.md：功能与范围。
- docs/architecture.md：分层、核心流程、事件。
- docs/development.md：环境、命令、常见任务。
- docs/component-api.md：前端组件、状态、服务与 Go 公共接口。
- docs/user-guide.md：面向最终用户的说明。
- docs/update-api.md：在线更新源接口规范。
- docs/rule-store-api.md：规则商店（清单 / 规则包 / 签名）接口规范。

## 硬约束

1. 风险语义只存在于 core（internal/core/rule 的 Risk）。前端只做颜色映射，禁止覆盖 Selectable / DefaultSelected。
2. 删除一律经系统回收站。回收站不可用时整体拒绝执行。永久删除只能由用户显式选择。
3. protected 路径不得进入任何清理流程，core 的 safety 在删除前逐层拦截。
4. 大小、风险、可再生性在后端计算并随 DTO 下发，前端不得重新 stat 文件系统。
5. internal/services 只做参数校验并组合 core，不重写领域逻辑。
6. 前端不包含 mock 数据，所有数据经 Wails bindings 取自真实扫描结果。
7. frontend/bindings 与 frontend/dist 是生成物，禁止手改。Go 服务的导出方法变更后运行 wails3 generate bindings。
8. 依赖不得使用 latest。@wailsio/runtime 固定为 3.0.0-beta.27。
9. 在线更新：安装包必须通过 SHA-256 校验，更新源缺少校验值时拒绝安装。版本为 dev 的构建不参与自动替换。
10. 代码注释使用中文（用户偏好）。

## 改动后的检查

- Go：gofmt -l（无输出为通过）；go build ./internal/... ；涉及 Windows 文件时加跑 GOOS=windows go vet ./internal/...
- 前端：cd frontend 后执行 npx tsc --noEmit
- 修改了导出的 Go 服务方法：wails3 generate bindings
- 全量单测：go test ./...
- 没有运行的检查，交付时明确写出，不得写成已通过。

## 提交约定

- 沿用仓库现有风格：type(scope): 中文描述，例如 feat(update): ...、fix(clean): ...、docs(todo): ...。
- 一次提交只做一件事。
- temp/ 是本地参考仓库，不参与构建，不修改，不提交。

## 修改范围

- 需要偏离 DESIGN.md 硬约束时，先在 todo.md 记录原因与决策，再改代码。
- 不改动与任务无关的 build/ 打包资源。
