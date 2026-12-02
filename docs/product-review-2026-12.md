# CachePal 产品评审与路线图（2026-12-02）

> 范围：基于当前仓库代码（非文档自述）与 2026 年主流清理工具的对照。
> 结论用于排期，不替代 `DESIGN.md` 的硬约束；两者冲突时以 `DESIGN.md` 与 `AGENTS.md` 为准。

## 1. 一句话结论

CachePal 的安全底座已经强于多数同类开源项目：7 级 Risk 下沉 domain、回收站 + undo、
TOCTOU 身份复检、崩溃恢复台账、会话隔离区、refcheck、进程 veto。**当前短板不在“删得安全”，
而在三处：产品身份被系统维护功能稀释、判断依据不足（为什么该删）、安全能力没有开放给 AI agent。**

## 2. 代码现状（2026-12-02 核对）

| 维度 | 现状 |
| --- | --- |
| 规则 | 39 个 TOML、107 条 `[[rules]]`，声明式，新增覆盖只加文件 |
| 领域层 | `internal/core` 约 40 个子包，风险语义唯一真相源 |
| 绑定层 | 20 个 Wails 服务文件，`internal/services` 只做校验与组合 |
| 界面 | 17 个导航入口、9 个设置分区、70+ 设置字段 |
| 已落地能力 | 磁盘 treemap + 快照对比、重复文件 sha256、大文件、技能管理/升级、AI Hub、会话隔离区、加密会话同步、系统维护六件套、托盘/自启/单实例/通知/i18n/自动清理/在线更新 |
| 平台 | macOS 完整；Windows 部分仅编译验证；Linux 回收站为 stub（`trash_other.go` 恒返回不可用） |
| 测试 | `go test ./internal/core/rule ./internal/services` 通过；前端无测试框架 |

## 3. 功能缺口（按价值排序）

| # | 缺口 | 参照 | 价值 | 成本 |
| --- | --- | --- | --- | --- |
| 1 | MCP Server / Agent 可调用 API | Mole CLI、cx-clear | 让 Agent 能查询与生成计划，执行仍受 policy/clean 闸门约束；现有安全资产可直接复用 | 中 |
| 2 | 空间归因账本 | DaisyDisk、`df` 对账 | 回答“磁盘用了 500G，为什么只解释了 120G”，需要已归因/未归因/系统占用三段 | 中 |
| 3 | 项目级 git 安全清理 | Mole `mo purge` | 清 `node_modules`/`target` 前检查 dirty、未推送提交、闲置天数 | 中低 |
| 4 | 规则生命周期 | BleachBit、Czkawka | 路径存在性 lint、命中率、规则自动更新与签名分发 | 中 |
| 5 | 清理前后证据链 | S2 结算单 | 预测 vs 实际释放、清理前快照与一键回滚 | 中 |
| 6 | 覆盖补齐 | Mole `mo installer`、Czkawka | 安装包、iOS 备份、Xcode Archives/DeviceSupport、空目录/坏软链、相似照片 | 低 |
| 7 | 目标空间勾选 | cleanzo | `targetFreeGB` 字段已存在但无消费逻辑 | 低 |

**明确不做**：杀毒/恶意软件扫描、无证据的注册表深度清理、“一键加速/系统评分”、
AI 参与删除决策、清空回收站。

## 4. UI/UX 诊断

1. **首屏错位**：默认页是设备状态（CPU/内存/GPU/温度），回答的是“机器累不累”，
   不是“空间去哪了”。DESIGN 的“三秒建立信任”没有在首屏兑现。
2. **入口平铺**：17 个入口里 6 个是系统维护，违背 DESIGN 的“独立入口、不进主链路”，
   产品看起来像“清理 + 系统管家”的混合体。
3. **Agent 入口分散**：AI 工具、技能、隔离区、深度扫描的 agent 分类、设置 AI 分区、
   会话同步共 6 处。
4. **装饰过量**：极光背景、网格、鼠标光晕、呼吸 logo、图标倾斜与数据密集型工具冲突。
5. **确认交互四套**：清单 Drawer、measure-only Modal、AiHub 危险确认、各页自建确认。
6. **设置是杂物间**：9 分区 70+ 开关，模块默认关闭后从侧栏消失，功能“存在但看不见”。
7. **工程性 UI 缺口**：无 ErrorBoundary（一次渲染异常即白屏）、无前端测试、无 ⌘K。

### 4.1 信息架构（已落地，2026-12-02 修正）

六个分组 + 全局命令面板。**所有入口常驻，不随设置开关隐藏**——开关决定模块是否
参与自动清理/托盘展示，不决定入口是否存在；把入口藏在默认关闭的开关后面，
用户会以为功能被删掉了。

| 分组 | 内容 | 说明 |
| --- | --- | --- |
| 概览 | 设备状态 | 独立分类置顶 |
| （清理） | 深度扫描 | 空间优先，无分组标题；启动页仍为概览（用户反馈恢复） |
| 分析 | 磁盘空间分析、大文件、重复文件 | 只读，不删除 |
| AI 工作区 | AI 工具、技能、会话隔离区 | 按 Agent 组织 |
| 隐私与安全 | 隐私清理、注册表清理 | 按数据性质组织，不混进系统工具 |
| 系统工具 | 设备状态、应用卸载、启动项、进程、系统优化、空间瘦身 | 条目多，可折叠但默认展开 |
| （历史） | 清理历史 | 次级导航，垫底 |

侧栏导航区独立滚动（`flex-1 min-h-0 overflow-y-auto`），条目多于窗口高度时不会
被截断。

视觉方向：内容页去掉极光/网格/光晕；只保留一个暖色 accent；风险三档颜色不动；
“可回收”数字做成视觉主角。

## 5. 路线图

| 阶段 | 内容 | 验收 |
| --- | --- | --- |
| P0（本次） | 文档、ErrorBoundary、⌘K、四模式导航、空间优先首屏、安装包规则、targetFreeGB | 新用户三秒内说出“能清多少、删了会怎样” |
| P1 | MCP Server、git 安全清理、空间归因账本、预测 vs 实际 + 回滚、规则 lint | Agent 能生成计划但无法绕过闸门 |
| P2 | 规则包签名与分发、CI/团队模式、Windows/Linux 实机验证、周报 | 从个人工具变成可交付工作流 |

## 6. 本次实现清单（P0）

- [x] 本文档
- [x] ErrorBoundary：渲染异常显示可恢复界面，不再白屏
- [x] ⌘K 命令面板：导航 / 扫描 / 设置 / 主题，键盘可操作
- [x] 侧栏收敛为 概览 / 清理 / 分析 / AI 工作区 / 隐私与安全 / 系统工具 / 历史；入口常驻不随开关隐藏，系统工具组可折叠但默认展开，导航区独立滚动
- [x] 首屏空间优先：可回收大字 + 磁盘条 + 开始扫描 / 查看上次结果
- [x] 新增 `installers.toml`：下载目录安装包、iOS 备份、Xcode Archives/DeviceSupport
- [x] `targetFreeGB` 接线：按目标空间勾选，仅可再生项

### 6.1 本次有意不做

- 统一确认组件：涉及 4 个视图的交互重构，单独排期，避免与在途的隔离区/隐私模块改动冲突。
- 相似照片 UI：core `extras.SimilarPhotos` 已存在，但需要新增服务会话与删除管线，
  与 `fileclean` 的会话模型合并后再做，避免出现第二条删除通道。
- 极光/光晕清理：属于视觉规范调整，需要同步 DESIGN.md，先不动。

## 7. P1 进展

### 7.1 MCP Server（已完成）

`cachepal mcp` 在 stdio 上提供 MCP，暴露六个工具：`scan` / `plan` / `explain` /
`clean` / `rules` / `history`。实现见 `internal/mcp`，接入说明见 `docs/mcp.md`。

- 删除仍走 `clean.Execute`，MCP 没有第二条通道；`protected` / `unknown` 在 core 就被拒。
- 新增唯一约束：非 `safe` 风险必须携带 `planToken`（15 分钟 TTL），执行前复核体量，
  变化超 10% + 1MB 返回 `stateChanged`。dry-run 不要求 token。
- 共享装配下沉到 `internal/core/engine`，CLI 与 MCP 用同一套 policy/executor/guard。
- 只读快照（设置、扫描历史、台账）下沉到 `internal/core/state`，避免三方各读一份路径。

GUI：设置页新增「AI 接入」分区，展示 command / 工具数 / Claude·Cursor JSON 与
Codex TOML 的复制按钮。GUI 主二进制现在也支持 `mcp` 子命令，配置里的 command
指向它即可，无需额外构建 CLI。

### 7.2 项目级 git 安全清理（已完成）

`cachepal projects` 把 `node_modules` / `target` / `.next/cache` 按项目重新聚合，
并读取 git 状态给出 verdict（`clean` / `review` / `blocked`）。实现见
`internal/core/gitstate`、`internal/core/projects`，说明见 `docs/project-purge.md`。

- 只看已跟踪文件的改动（`-uno`），避免把刚生成的产物算成 dirty；
- 「活跃」= 3 天内有提交，活跃仓库默认不清；
- `blocked`（git 不可用）失败关闭，批量清理直接拒绝；
- `cachepal projects purge` 的 dry-run 也走真实执行器，预览即真实闸门结论；
- MCP 增加只读工具 `cachepal_projects`，执行仍复用 `cachepal_clean` 的 token 闸门。

GUI：侧栏「分析 → 项目缓存」页，扫描结果按 verdict 上色（可清理/需确认/不可判定），
附 git 分支、未提交/未推送、闲置天数；勾选后先预览再确认。清理走
`core/projects.Purge`，与 CLI 共用同一份过滤与闸门。

`cohort_with` 已在 `TaskService.selectedCandidates` 中展开：选中一条规则会按规则声明
递归拉入同批 companion，使一次清理与一次 undo 覆盖一致状态。

### 7.3 空间归因账本（已完成）

`cachepal attribution` 把「磁盘用了多少」和「CachePal 解释了多少」对上账：
卷总量/已用/可用、已归因、可清理、受保护/仅测量、未归因、覆盖率，并按风险与
分类拆分。实现见 `internal/core/space`、`internal/core/attribution`，
说明见 `docs/attribution.md`。

- `measure_only`（模型权重、共享 blob）归到「受保护/仅测量」而不是「可清理」，
  因为删除需要二次确认，放进可清理会高估用户的可行动范围；
- 卷未知时只报已归因部分，不编造分母；
- 扫描期间文件变化导致「已归因 > 已用」时，未归因归零、覆盖率夹到 1；
- MCP 增加只读工具 `cachepal_attribution`。

GUI：深度清理页磁盘条下方新增 `AttributionCard`，显示可清理 / 已归因其他 /
未归因三段与覆盖率，从现有 `ScanSummary` 计算，不新增后端调用。

### 7.4 规则体检（已完成）

`cachepal rules lint` 静态体检 107 条内置规则：路径字面前缀是否还存在、是否有可执行
目标、结构性问题（重复 id / 缺 impact / exclude 覆盖全部）。实现见
`internal/core/rulelint`，说明见 `docs/rule-lint.md`；MCP 通过
`cachepal_rules {lint:true}` 读同一份结果。

两个避免误报的判断：

- **跨平台路径**：一条规则常同时写 macOS/Windows/Linux 三套路径，按路径形态推断平台后
  只检查当前平台，否则 macOS 上会把 Windows 路径全判成失效；
- **「工具没装」≠「规则腐烂」**：路径缺失时看最近的存在的祖先——是 home / `~/.cache`
  这类通用根就记为 info（没装），是具体工具目录（如 `~/.claude`）才记为 warn（布局变了）。

当前基线（macOS）：error 0、warn 23、info 51；其中 21 条 `pathGone` 是真实的腐烂信号
（`~/.codex/shell-snapshots`、`~/.claude/logs` 等），41 条无目标多为工具未安装。
`--strict` 在存在 error 时返回 6，可接 CI。

命中率统计已在 §7.6 落地。

### 7.5 预测 vs 实际 + 清理前快照回滚（已完成）

历史页现在同时回答两个信任问题：**预计释放的空间与实际可用空间变化差多少**，
以及**清理前到底移走了哪些条目、能否逐条还原**。

实现见 `internal/services/clean_snapshot.go`、`task.go`、`task_dto.go` 与
`frontend/src/views/HistoryView.tsx`：

- 清理前记录卷可用空间，清理后再读一次；差值与候选体积预估一起写入
  `HistoryDTO.SpaceReconcile` 并持久化，重启后仍能看到。
- 每次实际移入回收站的条目写入独立快照台账 `~/.cachepal/undo/clean/<taskID>.json`。
  台账只保存 `clean.Result.Moved`，不保存候选路径，也不是文件系统副本。
- 历史读取时回填 `Snapshot` / `SnapshotCount`。旧记录没有快照且本进程也没有内存
  台账时，撤销入口自动隐藏，避免显示无法执行的按钮。
- `Undo(taskID)` 先查内存台账，未命中再读持久化快照；两条路径都调用同一个
  `clean.Executor.Undo`。撤销失败保留台账供重试；全部条目 Missing（回收站已清空）
  则关闭撤销入口并清除台账。
- 清空历史只清记录，不删除快照台账，也不触碰回收站文件。
- 统一历史页按来源分派撤销：深度清理 / 卸载 / 大文件 / 重复文件 / 磁盘分析，
  但后端仍只有一条 `clean.Executor.Undo` 恢复路径。

展示顺序为：预测 vs 实际 → 逐项结果 → 清理前快照 → 撤销入口。差异只展示事实，
不改写预估口径；说明文案明确提示共享块、其他进程写入与系统保留都可能导致差异。

### 7.6 每规则命中率（已完成）

`scan.Plan.Measured` 先保存 UI 过滤前的测量事实，`core/rulestats` 再把每次 GUI 扫描
折叠成本地聚合统计（`scans` / `hits` / `hitRate` / `bytes` / `lastBytes` / `lastHitAt`），
说明见 `docs/rule-stats.md`。

- 分母只计入本次实际参与扫描的规则：平台、系统缓存开关、分类勾选、opt-in 默认关闭
  都已生效，未被扫描的规则不会被误算为「未命中」。
- 命中取自过滤前测量，临时调高 `minItemMB` 不会把真实命中改写成未命中。
- 通用缓存根（`generic:*`）不进入按规则统计；CLI / MCP 的临时扫描不写分母，只读结果。
- 只读查询：`cachepal rules stats [--top N]` 与 `cachepal_rules {"stats":true}`。
- GUI：设置 → 规则页顶部展示命中率概览，每条规则附 `命中 X/Y (N%)` 与最近体量。

命中率只是线索，不参与风险判定，也不会自动禁用规则；规则是否腐烂仍由 `rules lint` 判断。

### 7.7 隐私清理权限引导（已完成）

隐私清理域已具备只读扫描、边界排除、结构化清单、digest 绑定确认、Cookies 二次确认、
回收站删除与撤销。参考 `temp/mangodisk` 的权限引导模式，补齐了「读不到 → 可授权 →
重新扫描」的闭环：

- `privacy.Engine.Scan` 区分系统权限错误与普通读取失败。macOS TCC 的 `operation not
  permitted`（EPERM）和 `os.ErrPermission` 都会生成 `PermissionIssue`，该项仍保持
  `Excluded`，不会进入清理清单。
- `PermissionIssue` 携带稳定的 `kind`、标题、说明、操作指引、受影响路径与
  `canOpenSettings`；服务层映射为 `PrivacyPermissionDTO`，不是只把错误塞进 toast。
- GUI 隐私页在权限不足时展示独立引导卡：说明缺少什么权限、为什么需要、如何授权，
  并提供「打开完全磁盘访问设置」与「重新扫描」。授权后必须重新扫描并重新确认清单，
  不会自动继续删除。
- 设置跳转复用后端固定 URI，不把任意 URL 暴露给 WebView；并参考 MangoDisk 按
  macOS 版本选择 `PrivacySecurity.extension`（13+）或旧 `preference.security`（12-），
  避免打开系统设置后停在错误页面。
- 非 macOS 也保留可解释的权限提示，但不提供无效的「完全磁盘访问」跳转。

### 7.8 设置项补齐与审计（已完成）

设置后端（`Settings` 结构 + `settings.json`）字段齐全，但有若干字段从未在 GUI 暴露，
属于「数据层支持、用户无法触达」。

本次补齐：

- **光标光晕开关**：`mouseHaloEnabled` 此前只能改配置文件。现放入「通用 → 外观」，
  关闭后 `useMouseHalo` 不再派发 `requestAnimationFrame` 循环，也不创建 halo 元素。
- **开机自动启动**：`autoStart` 后端（`SyncAutostart` + `application.Autostart`）早已实现，
  但没有任何 UI 入口。现放入「通用 → 窗口」。
- **启动后自动扫描**：`autoScanOnLaunch` 由 `App.tsx` 消费，但用户无法配置，放入
  「通用 → 启动与隐私」。
- **清理前生产文件检查**：`refCheckEnabled` 是只读安全预检，默认开，之前无法关闭或确认，
  放入「通用 → 启动与隐私」。

审计结论（当前**不建议**新增独立设置项的字段）：

| 字段 | 结论 |
| --- | --- |
| `minItemMB` / `maxItemMB` | 已在清理结果页内联编辑，重复入口反而混乱 |
| `scanRoots` | 由概览页「扫描模式」下拉维护，属于任务级上下文而非偏好 |
| `targetFreeGB` | 每次清理的目标可能不同，属于任务参数 |
| `timeBuckets` / `historyRetentionDays` | 技术参数，普通用户无判断依据 |
| `showUnknownItems` | **确属缺口**：前后端都没有消费方，属于未实现功能而非漏配 UI |
| `sizeAccounting` | **确属缺口**：只有默认值，没有服务端消费逻辑 |
| `policyMax*` / `budgetMax*` | 与安全护栏耦合，暴露给用户等于弱化安全边界 |
| `sessionArchivePerAgent` | 由 AI 工具详情页按 agent 设置，全局页面重复无意义 |

仍开放的设置缺口（未实现，非 UI 问题）：

- `showUnknownItems`：需要先在扫描结果里区分「已知规则命中」与「未知大目录」，
  再提供「显示未知项」开关；没有分类就无法只加开关。
- `sizeAccounting`：需要 core 提供 logical（逻辑大小）与 reclaimable（可回收估算）
  两种口径的并行计算，按块分配/硬链接/APFS 克隆会显著影响结果。
- 定时清理的时间点（`autoCleanTime`）与「空闲时才清理」（`autoCleanRequireIdle`）
  目前只在 DTO 里有字段，调度器未读取；真正补上需要重做 `autoclean` 调度。

## 8. 风险与约束

- 不新增删除通道：删除仍走 `policy → clean → trash → identity → undo`；快照回滚复用同一个
  `clean.Executor.Undo`，不另开恢复或删除路径。
- 风险语义仍只在 core：目标勾选只按 `selectable` 与 `regenerability` 过滤，不改 Risk。
- 隐私模块本次只新增只读扫描的权限信号与系统设置跳转；对象边界、确认 token、
  回收站删除与撤销路径均保持原样。
