# 组件与接口参考

本文列出可被其它模块直接使用的公共接口。签名以源码为准。

## 前端组件（frontend/src/components）

| 组件 | 导出 | 说明 |
| --- | --- | --- |
| Button | Button({ variant, size, icon, iconRight, ...button 属性 }) | variant：primary / secondary / danger / ghost；size：sm / md |
| Drawer | Drawer({ open, onClose, title, children }) | 右侧抽屉，用于确认清单 |
| SettingsModal | SettingsModal({ open, onClose, children }) | 居中模态弹窗，背景虚化 |
| UpdateDialog | UpdateDialog() | 无属性，直接读取 updateStore |
| SizeText | SizeText({ bytes }) | 人类可读大小，等宽数字 |
| RegenerabilityPill | RegenerabilityPill({ value }) | value：regenerable / redownload / destructive |
| TypePill | TypePill({ value }) | 类型标签，中性色 |
| Switch / Select / NumberField / Segmented | 见 controls.tsx | 设置页表单控件 |
| TriStateCheckbox | 见 TriStateCheckbox.tsx | 三态复选框（全选、部分、未选） |
| SourceCard | SourceCard，及 ruleCheckState、sourceCheckState、sourceBytes | 来源卡片与勾选状态计算 |
| ScanProgressPanel / CleanProgressPanel | 无属性 | 读取 taskStore 显示进度 |
| ProgressBar | ProgressBar | 进度条 |
| PageShell | PageShell({ title, subtitle, actions, summary, toolbar, notice, footer, overlay, contentWidth }) | 统一页面框架（sysmaint 各模块页使用） |
| ResultWorkspace | ResultWorkspace({ summary, toolbar, notice, children }) | 结果区槽位框架，空态/扫描态/结果态共用几何 |
| OperationResultDetails | OperationResultDetails({ entries: OperationResultEntry[] }) | 逐项结果证据（deleted/skipped/failed 分组 + 复制路径） |

## 状态（frontend/src/stores）

| Store | 主要字段与方法 |
| --- | --- |
| scanStore | summary：扫描结果 |
| selectionStore | selected：已勾选 id 集合；clear() |
| taskStore | phase、items、lastResult、undoing；runClean(payload)、undoLast() |
| childStore | 子项数据 |
| settingsStore | settings、loaded；load()、update(key, value)、reset() |
| updateStore | status、dialogOpen、applyError；init()、openDialog()、closeDialog()、check()、download()、apply() |
| diskAnalysisStore | tab、scope、phase、progress、result、navHistory/navIndex、snapshots/diff；startScan(root)、cancelScan()、drillDown(path)、goBack/goForward/goHome、loadSnapshots(root)、compareSnapshots(root, a, b)、deleteEntries(paths)、undoDelete()；subscribeDiskEvents() 订阅 `sysmaint:diskanalysis:*` |

## 前端服务（frontend/src/services）

- api.ts：fetchScanSummary、fetchAgents、fetchHistory、cleanItems(ids)、undoClean(taskId)、loadSettings、saveSettings、defaultSettings。
- api.ts（磁盘空间分析）：fetchDiskVolumes、fetchDiskFolders、selectDiskFolder、startDiskScan(root)、cancelDiskScan、fetchDiskResult(scanID)、fetchDiskRemainder(scanID, offset, limit)、fetchDiskSnapshots(root)、fetchDiskDiff(root, idA, idB)、revealDiskEntry(path)、deleteDiskEntries(scanID, paths)、undoDiskDelete(taskID)。
- api.ts（大文件/重复文件）：scanLargeFiles(roots, minMB)、filterLargeFiles(scanID, minMB)、cancelLargeFiles、deleteLargeFiles(scanID, paths)、undoLargeFiles；scanDuplicates(locations, minKB)、getDuplicateGroups(scanID, offset, limit)、cancelDuplicates、deleteDuplicates、undoDuplicates、selectScanFolder(kind)。
- update.ts：getUpdateStatus、checkForUpdate、downloadUpdate、applyUpdate；UpdateStatus 与 Go 端 UpdateStatusDTO 一一对应。
- types.ts：Settings、CacheItem、CacheSource、ScanSummary、Regenerability、ItemKind 等领域类型。

## 视图（frontend/src/views）

- LargeFilesView：大文件清理（范围卡片 + 阈值预设重过滤 + 表格勾选 + 确认清单 + 回收站结果与撤销）。
- DuplicatesView：重复文件清理（组卡片 + keeper 规则智能选择 + 每组至少保留一份的前端拦截 + 分页加载）。
- DiskAnalysisView：磁盘空间分析（空间分布/空间变化两个标签页；分布 = 条目列表 + treemap 下钻 + 「其他」余量分页；变化 = 快照两两对比；扫描中覆盖态对齐参考实现文案）。treemap 布局在 frontend/src/lib/diskanalysis/treemap.ts（移植自 temp/mangodisk）。

## Go 绑定服务（internal/services）

| 服务 | 方法 |
| --- | --- |
| TaskService | Scan() SummaryDTO；Clean(ids) CleanResultDTO；Undo(taskID) bool；GetHistory() []HistoryDTO；Agents() []AgentStatsDTO；ListChildren(ruleID) []ChildDTO |
| SettingsService | LoadSettings() Settings；SaveSettings(st) string（空串表示成功）；DefaultSettings() Settings |
| UpdateService | Status()、Check()、Download()、Apply() string（空串表示成功，随后程序退出） |
| UninstallService | List() AppListDTO；StartScan() string；CancelScan() bool；Uninstall(path, leftovers) UninstallResultDTO；Undo(taskID) bool |
| AppCatalogService | Info() AppCatalogInfoDTO（当前数据源、记录数、残留路径数、来源署名、只读不联网）；Update() (AppCatalogInfoDTO, error)（拉取清单与数据包，强制 HTTPS 且必须有 SHA-256，缺失即拒绝）；Reset() (AppCatalogInfoDTO, error)（删除远程包，回退内置库） |
| SystemOptimizationService | Scan() SystemOptimizationCatalogDTO；Preset(scanID, mode) SystemOptimizationPresetDTO（方案期望状态，core 计算，只增不减）；Prepare(scanID, changes) SystemOptimizationPlanDTO；Execute(planID) SystemOptimizationResultDTO |
| LargeFilesService | SelectFolder() string；Scan(roots, minMB) string（异步，`sysmaint:largefiles:*` 事件）；Filter(scanID, minMB) LargeFilesResultDTO（内存重过滤不重扫）；Cancel() bool；Delete(scanID, paths) FileCleanResultDTO（回收站，可撤销）；Undo(taskID) bool；History() []HistoryDTO |
| DuplicatesService | SelectFolder() string；Scan(locations, minKB) string（异步，`sysmaint:duplicates:*` 事件）；GetGroups(scanID, offset, limit) DupGroupsPageDTO；Cancel() bool；Delete(scanID, paths) FileCleanResultDTO（服务端强制每组至少保留一份；回收站）；Undo(taskID) bool；History() []HistoryDTO |
| DiskAnalysisService | Volumes() DiskVolumeListDTO；StandardFolders() DiskFoldersDTO（标准文件夹 + 最近分析根路径）；SelectFolder() string；StartScan(root) string（异步，`sysmaint:diskanalysis:progress/done` 事件，后端 100ms 节流）；CancelScan() bool；Result(scanID) DiskAnalysisResultDTO（可见条目 ≤500 + 层级树）；Remainder(scanID, offset, limit) DiskRemainderPageDTO；Snapshots(root) DiskSnapshotListDTO；Diff(root, idA, idB) DiskDiffDTO；Reveal(path) string（空串成功）；Delete(scanID, paths) FileCleanResultDTO（会话内校验 + safety 拦截 + 回收站）；Undo(taskID) bool；History() []HistoryDTO |

## core 公共接口（internal/core）

- rule.LoadBuiltin() (*Registry, error)；rule.LoadFile(path)；rule.Load(data)；Registry.Validate()
- rule.Risk：Selectable()、DefaultSelected()
- scan.New(reg, policy, home) *Scanner；WithProgress、WithMinAge、Scan(ctx) (*Plan, error)
- safety.NewPolicy(home, protected, denyGlobs, allowSymlinks) *Policy；Check、CheckAll、Judge、SymlinkJailBroken、SafeRoot
- clean.NewLocalWithVetoer(policy, bin, vetoer) Executor；Execute(ctx, cands, dry, method) []Result；Undo(results) *UndoReport
- clean.RegisterHook(name, h)；LookupHook(name)；RegisteredHooks()
- trash.New() Trash：Name、Available、Move
- guard.New(cfg) *Guard；Check(ctx)、LastStatus()、Veto(ctx, ruleID)、Start(ctx)、Stop()
- identity.Capture(path)；identity.Verify(path, snap)
- policy.New(sp, granted) *Authorizer；AuthorizeAll(cands, allowSensitive) (deletable, skipped)
- largefiles.New() *Scanner；Scan(ctx, roots, minBytes, excl, protected, onProgress) (Result, error)；Filter(minBytes) Result；Cancel()
- duplicates.New() *Scanner；Scan(ctx, roots, minBytes, excl, protected, onProgress) (Report, error)；Report.ValidateDeletion(selected) ([]string, error)；Cancel()
- diskusage.Probe(path)；diskusage.Annotate(groups) Report（FindDuplicates/Report.WriteJSON/WriteTable 供 CLI）
- diskanalysis.Scanner{Root, DirIndex, Progress, Now}；Scan(ctx) (*Result, error)（du 语义、硬链接去重、跨挂载点不深入、100ms 进度节流）；Session.Remainder；SnapshotFromResult/SnapStore.Save/List/Load/Roots；DiffSnapshots(a, b)；Volumes()；Reveal(path)

## 更新包（internal/update）

Feed、Latest(ctx)、Newer(a, b)、Released(v)、AssetName()、CanReplace()、Download(ctx, asset, path, progress)、Stage(ctx, rel, progress)、Install(staged)、Self()、Relaunch(self)、RemoveOld()。更新源接口见 docs/update-api.md。
