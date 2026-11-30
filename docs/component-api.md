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

## 状态（frontend/src/stores）

| Store | 主要字段与方法 |
| --- | --- |
| scanStore | summary：扫描结果 |
| selectionStore | selected：已勾选 id 集合；clear() |
| taskStore | phase、items、lastResult、undoing；runClean(payload)、undoLast() |
| childStore | 子项数据 |
| settingsStore | settings、loaded；load()、update(key, value)、reset() |
| updateStore | status、dialogOpen、applyError；init()、openDialog()、closeDialog()、check()、download()、apply() |

## 前端服务（frontend/src/services）

- api.ts：fetchScanSummary、fetchAgents、fetchHistory、cleanItems(ids)、undoClean(taskId)、loadSettings、saveSettings、defaultSettings。
- update.ts：getUpdateStatus、checkForUpdate、downloadUpdate、applyUpdate；UpdateStatus 与 Go 端 UpdateStatusDTO 一一对应。
- types.ts：Settings、CacheItem、CacheSource、ScanSummary、Regenerability、ItemKind 等领域类型。

## Go 绑定服务（internal/services）

| 服务 | 方法 |
| --- | --- |
| TaskService | Scan() SummaryDTO；Clean(ids) CleanResultDTO；Undo(taskID) bool；GetHistory() []HistoryDTO；Agents() []AgentStatsDTO；ListChildren(ruleID) []ChildDTO |
| SettingsService | LoadSettings() Settings；SaveSettings(st) string（空串表示成功）；DefaultSettings() Settings |
| UpdateService | Status()、Check()、Download()、Apply() string（空串表示成功，随后程序退出） |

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

## 更新包（internal/update）

Feed、Latest(ctx)、Newer(a, b)、Released(v)、AssetName()、CanReplace()、Download(ctx, asset, path, progress)、Stage(ctx, rel, progress)、Install(staged)、Self()、Relaunch(self)、RemoveOld()。更新源接口见 docs/update-api.md。
