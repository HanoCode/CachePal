# 大文件清理 + 重复文件清理（参考 temp/mangodisk 完整移植）

## Context

CachePal 需要新增两个系统维护功能：**大文件清理**与**重复文件清理**，交互与管线参考 `temp/mangodisk`（Tauri/Rust+Vue 参考仓库，只读）的完整实现：扫描会话留在后端按 scanID 引用、阈值重过滤不重扫、两段哈希（采样→全量）、每组至少保留一个的服务端不变式、进度/取消、删除历史。经确认：**删除语义仅走系统回收站**（符合 DESIGN.md 硬约束，永久删除不做、记入 todo.md），**CLI 子命令一并加上**。

已有地基直接复用：
- `internal/core/diskusage`（dupes.go）：`Annotate()` 已实现释放估算（硬链接 0、APFS 克隆 PrivateBytes、独立 AllocatedBytes 上限）与 `SharedHint`/`Note` —— 重复文件分组后直接喂给它。
- `internal/services/settings.go:93-96`：`largeFilesEnabled/largeFileMinMB/largeFilesRoots` 已存在（默认关）；前端 `types.ts`/`api.ts defaultSettings` 已镜像。
- 删除管线：sysmaint 卸载流程（`internal/services/sysmaint_uninstall.go:528-642`）是任意路径删除的完整范本：设置闸门 → 清单校验 → trash 可用性整体闸门 → `scan.Candidate{Risk:"confirm", Identity: identity.Capture}` → `clean.Executor` + `MethodTrash` → taskRuns/HistoryDTO/undo journal。
- 历史合并：`TaskService.GetHistory()`（task.go:628）已合并 `Uninstall.History()`，照此扩展。
- 原生目录选择器：Wails beta.27 `application.Get().Dialog.OpenFile().CanChooseDirectories(true)` 可用。

遵循 sysmaint 约定（docs/sysmaint-design.md §4/§15）：core 只做发现/判断不删东西；独立侧栏入口、设置开关默认关、不进主扫描链路；服务每模块一个文件；`//go:build` 拆平台差异；注释中文。

## 一、Go core 层（新增两个包，只读）

### 1. `internal/core/largefiles/largefiles.go`（新包，mangodisk large_files 管线的 Go 版）
- 类型：`Entry{Name, Path, ParentPath, Size, Modified}`；`Result{ScanID, Roots, ScannedAt, MinBytes, TotalBytes, TotalCount, ReturnedCount, Truncated, SkippedCount, Entries}`。
- `Scanner`（带 `cancel context.Context` + 原子取消位）：
  - `Scan(ctx, roots, minBytes, Exclusions, progressFn)`：`filepath.WalkDir` 全深度遍历（`~/` 展开、symlink 不跟随），遍历期保留 ≥ `CandidateFloorBytes`（50 MiB 硬下限，用户阈值低于它则抬升）；跳过用户排除路径/名称与 safety protected 路径（计数进 SkippedCount）。
  - 排序 `size desc, path asc`，结果上限 2000 条 + `Truncated` 标记；完整 retained 列表留在 Scanner 内供重过滤。
  - `Filter(minBytes)`：内存重过滤，不重遍历（mangodisk `filter_large_files` 语义）。
  - `progressFn` 节流回调（当前路径/已扫描项数与字节/已发现项数与字节）。
- 不复用 `extras.LargeFiles`（它是 depth=2 限制版，语义不同）；extras 包不动。
- 单测 `_test.go`：floor 抬升、截断、Filter 不重扫、排除目录/名称、取消。

### 2. `internal/core/duplicates/duplicates.go`（新包，mangodisk 两段哈希管线）
- 管线（对齐 mangodisk `service.rs` 但用 sha256，不引入新依赖）：
  1. `normalizeRoots`：绝对化（`~/` 展开）、canonicalize、排序去重、剔除嵌套在其它根之下的根；
  2. 遍历 + 按逻辑大小分组，只留 >1 成员的桶；
  3. 物理别名过滤：同 `(dev, ino)` 硬链接去重；
  4. 采样哈希（只用于排除）：`sha256(大小小端字节 + 头/中/尾 16KiB 三段)`；采样组剩 >1 才进全量；
  5. 全量 sha256（1 MiB 缓冲循环），并发 worker ≤4、按 ctx 取消、进度节流回调（阶段 analyzing → validating → hashing）；
  6. 分组（len>1），组 ID = hash 前 16 hex；交 `diskusage.Annotate()` 探测并按 `ReclaimKeepOne` 降序排。
- 类型：`Member{Path, Name, ParentPath, Size, Modified, Policy: "cleanable"|"protected"}`；`Group{ID, SHA256, BytesPerFile, ReclaimBytes, SharedHint, Note, Members}`；`Report{ScanID, Locations, MinBytes, Groups, TotalReclaim, Truncated}`。protected 标记在扫描期用 `safety` protected 判定打上（受保护条目不可选删）。
- `ValidateDeletion(report, selectedPaths) (valid []string, errs []error)`：**服务端强制每组至少保留一个副本**；路径必须在该报告内、必须 cleanable、当前大小一致（mtime/身份复核交给 clean executor 的 TOCTOU）。
- 单测 `_test.go`：嵌套根剔除、硬链接去重、采样剔除不同内容、全量分组、至少保留一不变式、取消、并发哈希正确性。

## 二、Go services 层（每模块一个文件，薄绑定）

### 3. `internal/services/fileclean_large.go` — `LargeFilesService`
- `ServiceStartup` 注入 ctx + executor（`clean.NewLocal(policy, trash.New())`，policy 参照 `newSkillsPolicy()`）。
- 设置闸门：`largeFilesEnabled` 为 false 时所有方法返回 `Denied` DTO（fail-closed，对齐 `SlimService.List()`）。
- 方法：
  - `SelectFolder() string`：Wails 原生目录选择（`Dialog.OpenFile().CanChooseDirectories(true)`）。
  - `Scan(roots []string, minMB int) string`：异步 goroutine 跑 `largefiles.Scanner`，emit `sysmaint:largefiles:start/:progress/:done/:error`（typed DTO 注册见 app.go）；扫描会话存入服务内 `map[scanID]*session`（最多 8 个 FIFO 淘汰，存 retained 列表 + 结果）。
  - `Filter(scanID string, minMB int) ResultDTO`：重过滤不重扫。
  - `Cancel() bool`。
  - `Delete(scanID string, paths []string) FileCleanResultDTO`：路径必须在会话内且大小一致（否则 skipped）；trash 可用性整体闸门；逐项构造 `largeFileCandidate(path)`（`scan.Candidate{RuleID:"large-file:"+name, Risk:"confirm", Kind:"large-file", Category:"other", Impact:"用户大文件，删除后需自行恢复或重新获取", Identity: identity.Capture}`，对齐 `leftoverCandidate` sysmaint_uninstall.go:756）→ `executor.Execute(ctx, cands, false, clean.MethodTrash)`；taskRuns + 撤销 journal + HistoryDTO（`Source:"largefiles"`），历史持久化 `~/.cachepal/fileclean-journals/`（参照 uninstall-journals 的 load/save 模式）。
  - `Undo(taskID string) bool`；`History() []HistoryDTO`。

### 4. `internal/services/fileclean_dupes.go` — `DuplicatesService`
- 同构。设置闸门用新键 `duplicateFilesEnabled`。
- `Scan(locations []string)` 跑 `duplicates` 管线（emit `sysmaint:duplicates:start/:progress/:done/:error`）；结果组可能很多，`Scan` 返回首页（200 组）+ `GetGroups(scanID, offset, limit)` 分页取余（对齐 mangodisk 40/页语义，CachePal 用 200）。
- `Delete(scanID, paths)`：先过 `duplicates.ValidateDeletion`（每组至少保留一个服务端强制，违反整批拒绝），其余同 LargeFilesService（Kind:"duplicate-copy"，RuleID 前缀 `dup-copy:`）。
- `Undo` / `History`（`Source:"duplicates"`）。

### 5. 设置与接线（修改）
- `internal/services/settings.go`：新增 `DuplicateFilesEnabled bool`、`DuplicateFileMinKB int`（默认 200，预设 200KB/1MB/10MB/100MB/500MB）、`DuplicateFilesRoots []string`、`DuplicateKeeperRule string`（默认 `shortestPath`，取值 shortestPath/shortestName/oldestModified/newestModified）；`DefaultSettings()` 补默认值。
- `internal/app/app.go`：构造并 `application.NewService()` 注册两服务（带 Settings 注入）；`RegisterEvent` 增 typed payloads：`FileCleanProgressDTO`（scanID/stage/currentPath/itemsScanned/bytesScanned/foundItems/foundBytes/elapsedMs）→ `sysmaint:largefiles:*` 与 `sysmaint:duplicates:*`。
- `internal/services/task.go` `GetHistory()`：在 `t.Uninstall` 之后追加合并 `LargeFiles.History()` 与 `Duplicates.History()`。
- `internal/cli/cli.go` + 新文件 `internal/cli/fileclean.go`：只读子命令
  - `cachepal large-files [--roots a,b] [--min-mb 100] [--limit N] [--json]`
  - `cachepal dupes [--roots a,b] [--min-kb 200] [--json]`
  - 输出表格式对齐现有 CLI 风格；`dupes --json` 直接复用 `diskusage.Report.WriteJSON`；CLI 不提供删除。

## 三、前端

### 6. bindings（生成物）
- 服务方法定型后运行 `wails3 generate bindings`，`frontend/bindings` 随之更新，禁止手改。

### 7. `frontend/src/services/types.ts` + `api.ts`
- `Settings` 增 `duplicateFilesEnabled/duplicateFileMinKB/duplicateFilesRoots/duplicateKeeperRule`，`defaultSettings` 同步。
- 新增接口：`LargeFileEntry/LargeFilesResult/FileCleanProgress/FileCleanResult`、`DupEntry/DupGroup/DuplicatesResult`；api 封装 `scanLargeFiles/filterLargeFiles/cancelLargeFiles/selectFolderLargeFiles/deleteLargeFiles/undoLargeFiles`、`scanDuplicates/getDuplicateGroups/cancelDuplicates/deleteDuplicates/undoDuplicates`（防御性 `dto.x ?? []` 归一，对齐现有写法）。

### 8. `frontend/src/views/LargeFilesView.tsx`（新）
- PageShell + ResultWorkspace 框架，状态机：空态（未扫描）→ 扫描中（进度面板：当前路径/已发现 N 项 · X + 取消按钮）→ 结果（汇总条「发现 {count} 个 ≥ {size} 的文件 · 共占用 X」+ 阈值预设切换【调 Filter 不重扫】+ 表格列：复选/文件名/路径/大小/修改时间）→ 确认 Modal（清单分组 + 总大小 + 「受保护或无法访问的文件会跳过」提示 + destructive 描边按钮）→ 结果（OperationResultDetails + 「已移到废纸篓 · 撤销」）。
- 扫描范围卡片：SelectFolder 选目录 + 根列表（可移除），持久化到 `largeFilesRoots/largeFileMinMB`。
- 空态文案：「当前范围没有符合条件的大文件 / 可以降低大小条件或重新选择扫描范围」。

### 9. `frontend/src/views/DuplicatesView.tsx`（新）
- 同框架。范围卡片 + 最小文件预设 + 「智能选择」下拉（保留路径最短/文件名最短/最早修改/最近修改，来自 `duplicateKeeperRule`）。
- 组卡片列表：`{count} 个副本 · 每个 {size} · 最多可释放 {reclaim}` + SharedHint note（如「组内文件互为 APFS 克隆，删除副本几乎不释放空间」）+ 组内副本勾选（勾选时前端拦截最后一份不可勾）+ 受保护徽章（protected 条目禁用）+ 组级「选择 {n} 个副本」快捷。
- 三阶段进度文案：正在查找重复文件…/正在检查可能重复的文件…/正在比较文件内容…。
- 「加载更多」走 GetGroups 分页。
- 确认 Modal + 删除 + OperationResultDetails + 撤销，同上。
- 智能选择逻辑（keeper 规则、protected 组全保、每组至少一个）为纯前端选择辅助，后端仍强制校验。

### 10. `frontend/src/app/App.tsx`
- `View` 联合类型增 `{ name: "largefiles" } | { name: "dupes" }`。
- `NAV` 增两项：`{ key:"largefiles", labelKey:"nav.largefiles", icon: FileSearch, view:{name:"largefiles"}, sysmaint:"largeFilesEnabled" }`、`{ key:"dupes", labelKey:"nav.dupes", icon: Copy, view:{name:"dupes"}, sysmaint:"duplicateFilesEnabled" }`（`sysmaint` 字段类型联合扩展这两个设置键；排序放在 registry 之后、history 之前）。
- 路由渲染两视图。
- `frontend/src/lib/i18n.ts`：zh 直接用句子作 key，`en` 表补全部新句子的英文；`nav.largefiles`/`nav.dupes` 两个 key 两表都加。

## 四、文档与 todo

- `docs/sysmaint-design.md`：新增两节（§3.x 大文件清理 / 重复文件清理：风险口径 confirm、回收站唯一删除路径、每组保留一不变式、设置开关）。
- `docs/component-api.md`：Go 绑定服务表加两个服务方法；前端组件/视图表加两视图与 api 函数。
- `docs/architecture.md`：分层图补 sysmaint/fileclean 包一句话（顺带补上早已缺失的 sysmaint 说明）。
- `todo.md`：登记 —— 大文件清理 UI 入口落地（原 350 行只算了 core）；重复文件清理新增；**永久删除未做**（按裁决仅回收站，永久删除留独立显式入口后续做）；Spotlight 快速扫描、哈希缓存、dirindex 加速为后续优化。

## 五、验证

1. `gofmt -l`（无输出通过）；`go build ./internal/...`；`go test ./...`（新 core 包单测随实现添加）。
2. 涉及平台分支文件（如 Windows inode/file index 处理）时加跑 `GOOS=windows go vet ./internal/...`。
3. `wails3 generate bindings`（导出方法变更后必须）。
4. `cd frontend && npx tsc --noEmit`。
5. 端到端手测：设置开启两开关 → 侧栏出现入口 → 造测试目录（大文件 + `cp` 出硬链接/副本）→ 扫描/取消/阈值重过滤/智能选择/删除 → 废纸篓确认 + 撤销恢复 → 清理历史出现记录；CLI `cachepal large-files` / `cachepal dupes` 输出与 JSON。

## 关键参考（实现时对照）

- 删除执行范本：`internal/services/sysmaint_uninstall.go:528-642`、`leftoverCandidate:756`
- 释放估算复用：`internal/core/diskusage/dupes.go`（`Annotate/estimate/Member/Group`）
- 事件注册范本：`internal/app/app.go:57-61`
- 历史合并范本：`internal/services/task.go:628-654`
- 前端扫描→确认→执行范本：`frontend/src/views/UninstallView.tsx`、`SystemOptimizationView.tsx`、`SlimView.tsx`（事件解包防御写法）
- mangodisk 语义对照：扫描会话/过滤（`large_files/session.rs`、`models.rs`）、两段哈希（`duplicates/service.rs:911,1820`）、保留一不变式（`session.rs:121`）、i18n 中文文案（`zh-CN.json` largeFiles/duplicateFiles 节）