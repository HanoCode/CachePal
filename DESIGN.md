# CachePal 设计规范

本文件是前端落地前的**决策依据**，不是设计草图。凡出现"必须 / 禁止 / 永远"的条目为硬约束，后续加视图不得偏离；"建议"条目为默认值，可按实现成本调整。

定位一句话：**开发者仪表盘，不是安全卫士。** 所有交互围绕"让用户三秒内建立'空间去哪了、哪些能安全删、删了会发生什么'的信任"。

---

## 0. 与模板现状的偏差（落地时必须处理）

仓库当前是 Wails3 `beta.27` react-ts 模板原样状态，以下均需改造：

| 现状 | 目标 |
|---|---|
| `public/style.css` neon-red 模板（`--accent:#ff4d4d`、golden-ratio 间距、`bg-desktop.jpg`） | 整体替换为本文件 token 体系 |
| 窗口 `1000×618`（`app.go:52`） | `1180×760`，最小 `960×620`，加 `SetMinSize` |
| `@wailsio/runtime: "latest"` | **pin 到 `beta.27` 对应的确定版本**，禁止 `latest` |
| `body { --wails-draggable: drag }` + 交互元素逐个 no-drag | **反转**：只有标题栏是 drag 区，body 恢复 no-drag |
| 前端无 Tailwind / router / Zustand / shadcn | 见 §6 技术栈 |

---

## 1. 三条设计原则

1. **数字优先**：大小、文件数、天数一律 `tabular-nums` 等宽数字；精确字节在 hover tooltip 给出（`1,234,567,890 字节 · 342 文件 · 最近修改 2026-11-20`），列表内只给人类可读值（`1.24 GB`）。大小列右对齐。**大小在后端算好随 DTO 下发，前端只做展示。**

2. **风险克制编码**：颜色只出现在徽章、确认页、进度失败态。列表行本身保持中性，靠徽章区分。红色**只**用于 `destructive` 后果，禁止用红标注"缓存"——缓存不是错误。

3. **删除前必有清单**：任何清理动作可下钻到精确路径。确认页是**分组清单**（含总大小、文件数、后果提示块），不是一句"确定吗"。

---

## 2. 风险模型（以 core 为准，7 级 Risk）

> **本文件以 `internal/core/rule/rule.go` 的 `Risk` 为唯一权威。** core 在 domain 层强制
> `Risk.Selectable()` / `Risk.DefaultSelected()`，任何 UI/CLI 都无法解锁保护项——前端
> 不得重写这些语义，只能做**颜色映射**。早期草案的"两轴三级"模型已废弃。

core 的 7 级 Risk，每个风险在 **domain 层**决定了它是否可勾选、是否默认勾选：

| Risk | 语义 | Selectable | DefaultSelected | 前端颜色映射 |
|---|---|---|---|---|
| `protected` | 配置/凭证/密钥/plugin 本体/使用中版本 | **锁定** | 否 | destructive 红 |
| `sensitive` | 会话历史/本地模型/VM 镜像 | 可勾选 | **否**（近 24h 受保护） | redownload 琥珀 |
| `regret` | 廉价重生成（提示词历史/快照/生成图） | 可勾选 | 否 | redownload 琥珀 |
| `confirm` | 日志/旧版本/临时文件 | 可勾选 | 否 | destructive 红 |
| `safe` | 纯缓存，自动重生成 | 可勾选 | **是** | regenerable 绿 |
| `unknown` | 像 AI 相关但无匹配规则 | **锁定**（只列大小） | 否 | 中性 |
| `measure_only` | 模型权重/共享 blob 层（Ollama/HF） | 可勾选（需二次确认） | 否 | 中性 |

### 前端颜色映射（唯一允许的前端风险逻辑）

前端 `services/api.ts` 的 `riskToRegenerability()` 把 7 级 Risk 折叠成 3 个**展示色**
（`regenerable` 绿 / `redownload` 琥珀 / `destructive` 红），映射必须与 Go 侧
`regenerabilityFor()`（internal/services/task_dto.go）**完全一致**：safe→绿；
sensitive/regret→琥珀；confirm/unknown/measure_only/protected→红。这**不改变**勾选语义
——勾选与否完全由 core 的 `Selectable()` / `DefaultSelected()` 决定，前端只是展示。
后端已在每个 ItemDTO 上预计算 `regenerability`，前端仅在后端字段缺失时用它兜底。

### 类型轴（纯中性，无颜色）

core 的 `Kind`（`session / plugin / skill / mcp / codegraph / depcache / log / temp /
worktree / model / config / credential / other`）用中性 pill 展示，只描述"这是什么"，
不携带风险暗示。放在行尾独立列，宽度固定。

**删除风险由 core 的 Risk 决定，前端只负责展示颜色。** 这条是用户信任的地基。

---

## 3. 三条硬性安全决策

1. **预勾选由 core 决定，前端不得覆盖。** `safe` 项按 `Risk.DefaultSelected()` 默认勾选，
   其余默认不勾。core 在 domain 层强制 `Selectable()`，前端 checkbox 对不可选风险（
   `protected / unknown`）必须禁用。禁止"跳过确认自动执行"的叠加——
   任何清理都先过确认清单抽屉。`measure_only` 可勾选但默认不勾，且在清单之外必须
   再过一道专属风险确认弹窗；后端 `policy` 与 `clean` 双重校验二次确认标志，
   CLI 也须显式传 `--confirm-measure`，任何路径都无法绕过。

2. **agent 会话数据永久豁免批量清理。** 会话是 `sensitive`，core 已确保 `DefaultSelected()==false`
   且近 24h 受保护（`safety.Recency = 24h`）；会话类永远是独立 opt-in 类别，任何
   "推荐清理"批量操作都不触碰。

3. **确认策略分层**（与 core Risk 对齐）：
   - `safe` / `regret`：经清单抽屉确认一次后，可在设置开"不再询问"
   - `sensitive` / `confirm`：永远二次确认
   - 永久删除：永远二次确认，确认按钮用 `destructive` **描边**而非填充（填充红按钮易误点）

4. **信任边界在「用户确认」之后不能再被外部数据改写。** 风险等级、保护路径与
   「是否允许删除」只能变严，不能变宽：
   - 自定义规则 / 远程规则包覆盖内置规则时，风险等级必须**不低于**内置
     （`rule.Risk.Rank()` 单调），且不得取消 `no_path_delete`；
   - 规则文件解析后必须通过 `Validate()`，不合法即跳过；
   - MCP（agent）路径：`cachepal_clean` 需要用户在「AI 接入」中显式开启的删除授权
     （GUI 写入、HMAC 签名、绑定会话 nonce）+ planToken（safe 项同样需要）；
     `sensitive / measure_only / protected / unknown` 永不通过 MCP 删除。

### 后置可撤销（Apple Agency/Forgiveness）

**所有清理走系统回收站（`core/trash`），不是硬删除。** 清理完成后前端显示
"已释放 X · 文件已移到废纸篓 · [撤销]"，撤销调 `TaskService.Undo(taskID)` 从回收站还原。
`protected` 路径永远不会进入任何清理流程——core 的 safety deny-list 在删除前逐层拦截。

---

## 3.1 AI 解释（仅解释，不决策）

> **硬约束：AI 只解释，不决策、不执行、不改风险等级。** AI 输出是展示信息，不是清理指令。

- **定位**：AI 为扫描项生成四要素解释（`what/purpose/risk/keepImpact`），帮助用户理解“是什么、干什么用、风险、不删影响”。它**不**参与风险判定、可选性、默认勾选、清理执行或任何路径决策。
- **真相源**：风险、可选性、默认勾选、保护/拦截**永远**由 core（`rule.Risk`、safety、policy、clean）决定。前端不得用 AI 输出覆盖或暗示覆盖这些语义。
- **输入边界（metadata-only）**：发送给模型的上下文只能包含 core 扫描结果中的结构化元数据（名称、kind、risk、category、大小、数量、影响、重建代价/联网/共享/登录态/清理后提示等）。**禁止**发送文件内容、代码片段、无关路径或任何可执行信息。
- **输出约束**：输出固定四要素；只描述事实、后果与代价。**禁止**出现“建议清理/建议删除/可以删除/应该删除/无需保留”等执行建议或结论。后端必须经过 `FourPart.Validate()`（或等价硬闸门）校验，命中执行建议即整条丢弃并回退规则文案。
- **不确定性声明**：当信息不足时，AI 必须明确说明不确定性，不得编造文件用途、所有权、备份状态或恢复保证；大小/路径/名称不证明可删性。
- **失败回退**：AI 未配置、超时、配额/限流、取消、空响应、格式非法、闸门拦截时，**静默回退规则文案**或展示明确失败态，不影响扫描/清理主流程。AI 失败**不得**改变条目风险或可选状态。
- **隐私与配置**：默认关闭。用户显式启用后才调用；API Key 等凭据仅发送到用户配置的 endpoint，不写入日志/事件 payload。 prompts/assets 禁止硬编码真实密钥。

---

## 4. 设计 Token

权威来源是 `frontend/src/styles/tokens.css`（语义变量）和 `globals.css`（映射到 Tailwind）。本节只是摘要，冲突时以代码为准。

- 默认浅色（`:root`），暗色为 `[data-theme="dark"]`，可切换。
- 变量命名以代码为准：`--redownload`（不是 `--re-download`），`--radius-sm/md/lg`（不是 `--r-sm`），`--space-1` 至 `--space-10`，`--text-2xs` 至 `--text-3xl`，`--control-h*`、`--row-h*`。
- 风险色仅三个：`--regenerable`、`--redownload`、`--destructive`，各自带 `-soft` 底，透明度 0.12。
- 次要文字：暗色 `--text-muted` 为 `#8a919d`，浅色为 `#6b6b70`，在 bg 与 surface 上对比度均 ≥ 4.5:1（已用 WCAG 公式核对）。
- 字体：`--font-ui` 系统栈，`--font-mono` 用于数字和路径。

约束：
- 主操作**永远只有一个** accent 按钮（底栏"清理"），其余为描边或纯文字按钮。
- 动画只用于展开/折叠、进度、状态切换，150–200ms ease-out，**不做弹跳**。
- 浅色主题：`*-bg` soft 底降透明度（否则发脏），保证对比度 ≥ 4.5:1。

---

## 5. 框架与页面

### 5.1 布局

`自定义标题栏(44px) + 侧栏(200px) + 主区 + 底栏(64px 常驻)`。

- 默认 `1180×760`，最小 `960×620`。窄窗口（<1100）侧栏折叠为图标 56px。
- **平台差异**：Mac 用隐藏 inset 标题栏（`MacTitleBarHiddenInset`，当前 `app.go` 已 80% 到位）+ 半透明材质；**Windows / Linux v1 保留系统标题栏**，不做自定义窗口控件（frameless + snap layout 成本过高，非主干）。
- 底栏常驻：是**唯一的全局选择反馈**，跨页存在。选中项 > 0 才激活主按钮，否则显示"未选择任何项"且按钮禁用。

### 5.2 页面

1. **概览**：磁盘条（总/可用/可回收，可回收段用 accent 软色叠加）→ 可回收大字（48px）+ "来自 N 来源 · 上次扫描 x 前" → 两个操作（"仅勾选可再生项"accent / "重新扫描"描边）→ 来源聚合列表（图标+名 / 大小 / 可再生性徽章+类型 pill+展开箭头），点行进扫描结果视图**而非弹窗**。
   - **禁止**：环形图/仪表盘指针图（分类占比用横向条+列表）、"一键加速""系统评分""绿色对勾表示已优化"。
2. **扫描结果（分类详情）**：面包屑 + 工具栏（全选/按大小/按可再生性筛选/搜索）+ 树形列表（来源主行=聚合大小+最高可再生性等级，子行=具体缓存项独立勾选，三态复选框联动）+ 右侧 320px 可选详情面板（精确路径列表、文件类型分布、**该清理动作的具体说明**）。子项默认折叠，>50 条虚拟化。
3. **Agents 专项**：表格（Agent / 会话 / 缓存 / 模型 / 最近活动 / 可再生性），列可排序。顶部"闲置超过 N 天"筛选（默认 30）——agent 清理按闲置时间而非单纯大小推荐。
4. **清理历史**：每行=时间/来源/释放/删除·跳过项数/可恢复性，可展开看逐项结果与失败原因。**不是装饰，是用户第二次信任的依据。**
5. **设置**：分组卡片或二级导航，不一长条。分区=通用（语言/主题/关闭行为）/ 清理（回收站 vs 永久默认、保留 N 天、确认策略）/ 通知 / 规则目录 / 关于。

---

## 6. 核心流程（状态机）

`idle → scanning → preview → cleaning → done`，后端 TaskService 唯一真相源，前端 store 只镜像状态 + 选择集（`Set<itemId>`）。Wails 事件按 task id 过滤。

- **扫描中**：结果流式分批推送，每批 120ms 淡入插入，**不整页 loading**。顶部"已扫描 4/6 来源"，可取消。骨架屏仅首屏。
- **完成**：**不预勾选**（见 §3.1），底栏激活，概览数字更新。空结果给明确文案（"未发现可清理 · npm 缓存 1 小时前被使用"）。
- **清单抽屉**：底栏"查看清单"→ 右侧抽屉（保留上下文）。按来源分组、总大小、总文件数、后果提示块（`re-download`/`destructive` 才出现，列"将执行官方命令 / 需重新下载 / 不可恢复"）、删除方式选择。
- **执行中**：底栏变进度条 + 当前项 + 取消。逐项打勾/标红。**禁止关闭窗口**（或提示"清理中"）。可后台化到托盘。
- **完成**：轻量结果面板（**非全屏庆祝动画**）："已释放 X · 跳过 Y"，失败项及原因，附"打开历史/再次扫描" + 系统通知。

### 边界情况（决定像不像成品）

- `scanning / cleaning / idle` 全局互斥可见（底栏或标题栏指示器）。
- 权限不足：**行内**提示 + "以管理员身份清理此项"次级入口，不让整个扫描失败。
- 文件占用：失败项标"文件正在使用"，不笼统报错。
- 规则匹配 0 文件：静默跳过，不弹错。
- 单来源 > 5000 项：只显前 N + "查看全部路径"，列表虚拟化。
- 键盘：⌘K 全局搜索 / 空格切换勾选 / ↑↓ 移动 / Enter 展开 / Esc 关抽屉。焦点环用 `--accent`，**仅键盘导航时显示**。

---

## 7. 无障碍（硬约束，非加分项）

本工具本质是"一大列复选框 + 键盘导航"，a11y 是核心契约：

- `TriStateCheckbox`：`role="checkbox"` + `aria-checked="mixed"`（半选态）。
- 树形行：`aria-expanded` / `aria-level`。
- 扫描/清理进度：`aria-live="polite"` 播报状态变更。
- **优先用 Radix/shadcn 白拿这些契约**，禁止手搓 checkbox/dialog/tooltip/scrollarea 的 a11y 行为。

---

## 8. 技术栈与结构

**选型**：Tailwind（映射 §4 token）+ Radix/shadcn 无头组件（Dialog/Tooltip/Checkbox/Popover/ScrollArea）+ `lucide-react` 图标 + Zustand store + `@tanstack/react-virtual`。**禁止**整套重型 UI 库、ECharts 等图表库（最多轻量横条）。

```
frontend/src/
├── app/          App.tsx、router（hash router 或简单 view state）
├── components/   Badge、SizeText、RegenerabilityPill、TypePill、
│                 TriStateCheckbox、DataRow、Drawer、ProgressBar
├── views/        Dashboard、CategoryScan、Agents、History、Settings
├── stores/       scanStore、selectionStore、taskStore
├── services/     wails 绑定封装 + 事件订阅（按 task id 过滤）
└── styles/       tokens.css、globals.css
```

**性能**：列表 `@tanstack/react-virtual`；事件高频推送用 `requestAnimationFrame` 合批，不逐事件 setState。

**Go 侧（已建成，见 `internal/`）**：
- **`internal/core/`** — 领域层，含全部风险/安全语义，是**唯一真相源**：
  - `scan`（并行扫描 + glob 展开 + 去重 + ctx 取消）
  - `clean`（执行器：safety gate → hook → 回收站，TOCTOU 身份校验，`Undo()`）
  - `rule`（声明式 TOML 规则引擎 + 7 级 Risk，`Selectable()`/`DefaultSelected()` 在 domain 层强制）
  - `safety`（protected deny-list + symlink jail + recency guard）
  - `trash`（系统回收站抽象，darwin/windows/other）
- **`internal/services/`** — 薄 Wails 绑定层，**只组合 core，不重写领域逻辑**：
  - `TaskService`：`Scan()` / `Clean(ids)` / `Undo(taskID)` / `GetHistory()` / `Agents()`，
    事件按 task 推送（`task:scan:progress` / `task:scan:done` / `task:clean:item` /
    `task:clean:done` / `task:error`）
  - `SettingsService`：`LoadSettings()` / `SaveSettings()` / `DefaultSettings()`

大小统计全部在后端（core 扫描）完成，前端 `api.ts` 只做展示。前端**不包含任何 mock 数据**
——所有数据经 Wails bindings 来自真实文件系统扫描。

---

## 8.1 现状偏差与新增约束（2026-11-30 盘点）

- **UI 基础件**：依赖中没有 Radix / shadcn，SettingsModal、UpdateDialog、Drawer 均为手写。§7 要求 dialog 的 a11y 行为由 Radix/shadcn 提供，当前不满足。二选一并记入 todo.md：引入 Radix Dialog；或登记为例外，并补齐焦点陷阱、Esc 关闭、焦点归还。
- **Tailwind**：已在 devDependencies 中，§8 中「无 Tailwind」的描述已过时。
- **§0 已完成项**：默认窗口 1180×760、最小 960×620（internal/app/app.go）；@wailsio/runtime 已固定为 3.0.0-beta.27。
- **在线更新约束（新增）**：
  - 更新源必须是 HTTPS。安装包必须通过 SHA-256 校验，缺失校验值时拒绝安装。
  - 只有正式版本（x.y.z，无预发布后缀）参与自动替换。版本为 dev 的构建只显示状态，不检查更新。
  - 自动检查每 24 小时一次，可在设置「自动检查更新」中关闭。
  - 发现新版本后自动下载，但替换程序必须由用户点击「立即重启更新」触发，不静默安装。
  - Windows 通过把旧 exe 改名为 .old 再放入新版完成替换，.old 在下次启动时删除。

## 8.2 系统级功能（对标 magpie，2026-11-30 盘点）

参考 `temp/magpie/docs/subsystems/gui-shell.md` 与 `docs/reference.md`。下表为 CachePal 现状，已对照 `internal/app/app.go`、`internal/services/settings.go` 与前端设置页：

| 功能 | magpie | CachePal 现状 |
|---|---|---|
| 托盘图标与托盘菜单 | 有（`internal/gui/app.go` 的 `SystemTray`，菜单见 `traymenu.go`） | 未实现（`internal/app/app.go` 无 SystemTray） |
| 关闭按钮最小化到托盘 | 有 | 未实现。设置项 `closeAction` 默认 `tray`，但无代码读取；无拦截关闭事件的代码，关窗口即退出应用 |
| 单实例（二次启动交给已运行实例） | 有：Wails `SingleInstance`（非 macOS 且 `sessionBus()` 为真时，`app.go` 的 `singleInstance()`）；macOS 用文件锁（`instance_darwin.go`）。二次启动可激活窗口、打开面板或转交导入链接 | 未实现 |
| 开机自启 | 有：`internal/autostart`。Windows 写 HKCU 下 Run 值，参数为 `tray`，登录后只进托盘、不开窗；若 Task Manager 曾关闭该项，启用时清除 StartupApproved 标记 | 未实现 |
| 系统通知 | 有：Wails `notifications` 服务，首次需要时才启动（`quota_alert_notify.go`）；回合结束文案按语言生成（`turn_done.go`） | 未实现。`notifyOnComplete` 默认 `true`，但无发送代码 |
| 自定义协议链接（magpie://） | 有 | 未实现，暂无对应场景 |
| 任务栏（进度 / 角标） | 全库搜索 SetProgress、badge、ITaskbarList 等均无结果，magpie 也未实现 | 未实现 |

约束（建议，待确认）：
- 托盘实现前，`closeAction` 的默认值不得为 `tray`；设置页对未生效的选项需标注「暂未生效」。
- 托盘常驻不得绕过确认清单：从托盘触发清理仍须经过 §3 的确认抽屉。
- 开机自启默认关闭，只能由用户在设置中显式开启。
- 清理完成通知只在 `task:clean:done` 与失败时发送，并尊重 `notifyOnComplete`。

## 9. 落地顺序

1. **主干（覆盖 80% 使用）**：token 替换 + 窗口参数 + Dashboard + CategoryScan + 底栏 + 确认抽屉。
2. Agents 专项视图 + 清理历史。
3. 设置页 + 浅色主题 + 平台细节收尾。

第一版把 token 和组件规范定死，后续加视图即拼装，不走形。

---

## 10. 参考与避坑

**可借鉴**：DaisyDisk（磁盘条+下钻）、DevCleaner（Xcode 缓存分类粒度）、Activity Monitor（数字排版+克制配色）、CleanSys（风险徽章+侧栏实时大小）、agent-cleaner（会话 vs 附属分组、默认不勾选）。

**禁止**：环形图/仪表盘指针；绿色对勾表示"已优化"；"推荐清理"做成不可审查黑盒（必须可下钻到路径）；用红标"缓存"；底栏主按钮无选中可点；首屏堆"清理注册表/加速开机"等越界暗示。
