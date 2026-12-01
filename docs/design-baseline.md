# CachePal 设计基线 v2.0（设计文档 × 代码现状 对照整合）

> 本文整合了《CachePal 详细设计文档 v1.1》（外部设计基线）与 2026-12-01 代码现状的对照分析结果，
> 是后续实现、评审与迭代的**统一设计基线**。凡标注「✅ 已落地」的条目以代码为准；
> 凡标注「🆕 新增」的条目为本文裁决后引入的新要求。
>
> 相关文档：[DESIGN.md](../DESIGN.md)（前端决策依据）、[architecture.md](architecture.md)、
> `todo.md`（执行清单）、`temp/cache-cleanup-integration-design.md`（集成裁决记录）。

---

## 1. 产品概述

### 1.1 定位

CachePal 是一个以「可解释、可恢复、风险分级」为核心原则的跨平台缓存清理工具，
覆盖包管理器、开发工具、AI Agent、本地模型、生图/视频工具、通讯软件、系统缓存与游戏缓存，
并在此基础上提供空间归因、运行时卫生、卸载残留清理与 Agent 状态治理能力。

补充定位（源自 DESIGN.md，与 v1.1 一致）：**开发者仪表盘，不是安全卫士。**
所有交互围绕「空间去哪了、哪些能安全删、删了会发生什么」。

### 1.2 核心设计原则

1. **官方命令优先，路径删除兜底**：有官方清理命令的工具（Ollama、npm、Homebrew、hf 等）
   必须调用官方命令或展示 guide，不直接删目录。✅ 已落地（`command=` / `guide=` 字段，`Risk.AllowsCommand()` 禁止 measure_only 携带自动命令）。
2. **风险分级 + 隔离区**：所有删除先移入回收站，支持恢复；按风险等级决定默认勾选状态。
   ✅ 已落地（trash-first + undo 台账；回收站不可用整体拒绝执行）。
3. **AI 只解释、不决策** 🆕（裁决修订，覆盖 v1.1 §4.3）：AI 对所有风险级别只做
   「是什么 / 干什么用 / 风险 / 保留影响」四要素解释，**不输出「建议清理」类执行建议**，
   不参与任何删除决策。敏感路径对 AI 不可见（只发送元数据，永不发送文件内容）。
   > v1.1 原文允许 AI 对 safe 类给出执行建议；代码现状更保守，且与「AI 不决策」
   > 原则自洽，本文裁决保留代码现状。
4. **影响透明**：每条规则携带「删除后会发生什么」的元数据。🆕 结构化升级见 §2.2。
5. **共享缓存感知**：对 Hugging Face、Ollama 等共享层，不按目录显示大小承诺释放空间。
   ✅ 已落地（measure_only 语义 + 扫描端硬链接去重；共享 blob 由 refcheck 辅助判定）。
6. **系统级操作高危弹窗**：需要 sudo 的系统级清理、布局重置类操作必须二次确认并展示影响。
   ✅ 已落地（UI 确认清单页 + 白名单官方命令提权，见 §5.3 / P2-2）。

### 1.3 已确认的产品决策（v1.1 决策 + 本文修订）

| 决策项 | 结论 | 状态 |
|---|---|---|
| 分发形态 | 不上 App Store，直接下载分发 | ✅ 已落地（SHA-256 在线更新） |
| AI 权限 | 高风险分析（只解释）；低风险**也只解释**（修订） | ✅ 已落地 |
| 清理范围 | 包含卸载残留，扩展为「空间治理」 | ✅ 部分落地（extras 三入口） |
| 系统级缓存 | 需要，但高危操作弹窗提醒 | ✅ 已补齐（P0-2：Linux 系统规则 + WinSxS 只测量 + DISM guide） |
| 共享缓存空间估算 | 接受近似值，UI 中说明 | ✅ 已落地 |
| 定时清理 | 提供，默认关、仅 safe 级 | ✅ 已落地（auto_clean） |
| 游戏着色器缓存 | 诊断性清理，默认不自动清 | ✅ 已落地（game.toml 全 confirm） |
| Dock db | 默认不勾选，文案明确「Launchpad 布局重置」 | ✅ 已落地（P0-4：`rules/dock.toml`，diagnostic 分组） |
| Agent transcript | 归档删除 | ✅ 已落地（P1-1：gzip 冷存储 + 保留策略，原件仍走回收站） |
| FDA 拒绝时降级可用 | 详见 §5.2 | ✅ 已落地（P1-2：darwin-only 真实读取检测 + 分类折叠） |
| measure_only 可否删除 🆕 | 显式选择可勾选 + 清单外专属二次确认弹窗 + 强制回收站 + guide 展示（覆盖 v1.1「仅展示/手动」） | ✅ 已落地（2026-12-01 实施：`NeedsSecondConfirm()` + `ConfirmedMeasureOnly` 双闸门） |

---

## 2. 影响评估模型（规则引擎核心）

### 2.1 三维评估

**维度一：数据性质**

- 纯可再生：删除后工具自动重建（浏览器 HTTP 缓存、Electron GPUCache、`__pycache__`）。
- 有条件可再生：重建依赖外部条件（网络、源码、账户状态）。
- 不可再生：删除即永久丢失（Agent 会话 transcript、聊天记录数据库、凭据、许可证）。

现状：由 `regenerable bool` + Risk 分级近似表达。🆕 结构化字段见 §2.2。

**维度二：重建成本**

- 秒级到分钟级：浏览器缓存、`__pycache__`、Electron GPUCache。
- 分钟级到小时级：JetBrains caches 重新索引、Xcode DerivedData 首次构建变慢。
- 小时级或不可接受的冷启动代价：torch.compile/Triton 缓存、Docker 构建缓存。
- 网络成本主导：Hugging Face 大模型重下数 GB 到数十 GB；Homebrew `--prune=all` 删当前版本下载。

**维度三：副作用范围**

- 仅影响自身：独立构建缓存、日志。
- 影响其他工具：HF blobs 被 ComfyUI/Transformers 共享；Ollama blobs 被多 tag 共享，
  `ollama rm` 只回收失去最后一个 manifest 引用的 blob。
- 影响系统稳定性：WinSxS 是硬链接组件存储，只能 DISM；Prefetch 不建议高频清理。

### 2.2 规则元数据字段 🆕（v1.1 §2.2 采纳，结构化升级）

每条规则在现有字段（`risk` / `regenerable` / `impact` / `mode` / `paths` / `command` / `guide`）之外，
增加以下结构化字段，随 DTO 下发，前端据此渲染「后果提示块」：

| 字段 | 类型 | 语义 |
|---|---|---|
| `rebuild_cost` | low / medium / high + 描述 | 重建耗时档位与典型描述（实现拆为 `rebuild_cost` + `rebuild_cost_note` 两个可选字段） |
| `requires_network` | bool | 重建是否依赖网络 |
| `shared` | bool | 是否与其他工具共享（硬链接/共享 blob） |
| `affects_login_state` | bool | 是否影响登录态/偏好 |
| `post_clean_hint` | string | 清理后的官方验证/重建命令提示 |

**输出口径**：不是单纯「可释放 X GB」，而是
「可释放 X GB，代价：下次构建约慢 3 倍 / 需重新下载 6 GB / 需重新登录」。

> 改造范围：`internal/core/rule/rule.go`（Rule 结构）、`loader.go`（解析）、
> `internal/services/task_dto.go`（下发）。**不触碰 Risk 语义**，符合硬约束 1（风险语义只在 core）。
> 向后兼容：字段全部可选，缺省时 UI 回退到现有 `impact` 文案。
> **✅ 已落地（2026-12-01，P0-1）**：字段经 `Rule → Candidate → ItemDTO` 下发；
> 确认页逐项展示后果；`explain.FromRule` 的 `KeepImpact` 按本口径追加「代价：…」。

### 2.3 风险分级（唯一权威：`internal/core/rule/rule.go` 的 Risk）

代码现状为 **7 级 Risk**，在 domain 层强制 `Selectable()` / `DefaultSelected()`，
任何 UI/CLI 无法解锁保护项。本文确认 7 级模型为唯一权威（v1.1 的三档 UI 策略是其投影）：

| Risk | 语义 | Selectable | DefaultSelected |
|---|---|---|---|
| `protected` | 配置/凭证/密钥/plugin 本体/使用中版本 | 锁定 | 否 |
| `sensitive` | 会话历史/本地模型/VM 镜像 | 可勾选 | 否（24h recency 保护） |
| `regret` | 廉价重生成（提示词历史/快照/生成图） | 可勾选 | 否 |
| `confirm` | 日志/旧版本/临时文件 | 可勾选 | 否 |
| `safe` | 纯缓存，自动重生成 | 可勾选 | **是** |
| `unknown` | 像 AI 相关但无匹配规则 | 锁定（只列大小） | 否 |
| `measure_only` | 模型权重/共享 blob 层 | 显式选择可勾选（**需二次确认** + 强制回收站）；`no_path_delete` 系统级位置例外，永远不可按路径删 | 否 |

配套机制（均 ✅ 已落地）：`DefaultSelectedOverride`（重建代价高的 safe 项自降为不预选）、
`ProtectedExtensions`（.safetensors/.gguf/.pth 等模型后缀硬保护）、
policy 能力门控 + `Budget{MaxItems, MaxBytes, MaxSensitive}` 预算、
refcheck 引用检查（Consumer 命中即阻断）、guard 运行中进程 veto、gate 性能冗余门禁。

---

## 3. 清理规则清单（按类别）

> 现有规则库位于 `internal/core/rule/rules/*.toml`（36 个文件），声明式 TOML，
> 新增覆盖面只加文件不改 Go 代码。

### 3.1 包管理器

✅ 已落地。npm/pnpm/brew 等带官方 `command=`；pnpm content-addressable store
与 npm `_npx` 禁止 `rm -rf`，与 v1.1 原则一致。覆盖：npm、yarn、pnpm、bun、pip、uv、
poetry、cargo、go、homebrew、jvm（Gradle/Maven）、CocoaPods、composer/nuget。

### 3.2 构建工具与项目级缓存

✅ 大部分落地（`project_caches.toml` 9 条 + `rust_target.toml` 等）。
安全可重建（safe）：`.next/cache`、`.turbo`、`.vite`、`.parcel-cache`、`.pytest_cache`、
`.ruff_cache`、`.mypy_cache`、`__pycache__` 等。
中风险（confirm，默认不勾）：`target/`、`node_modules/`、`dist/`、`build/`、`coverage/`。

⚠️ 差距：v1.1 的「闲置 ≥14 天的项目才清理」语义只有全局 keepRecentDays 与规则级
`min_age_days`，未做项目级闲置判定。维持现状（recency 全局兜底），不做专项。

### 3.3 开发工具与 IDE

✅ 已落地（jetbrains、vscode、cursor、xcode、swiftpm 等）。要点保持：
JetBrains caches 需 IDE 关闭后清理（guard veto）；VS Code/Cursor 避开
Local Storage / IndexedDB（🆕 升级为全局硬保护，见 §3.6）。

### 3.4 AI 编程 Agent

✅ 已落地且比 v1.1 更严：

- `agent_deep.toml`（9 条，`needs_opt_in`，默认关 + 默认不勾）：Claude Code 会话/快照/
  备份/遥测、Codex 会话/索引/快照，按数据性质分规则，`impact` 写明「删除仅本地生效」。
- `agent_residue.toml` + `agents.toml` 覆盖其余 Agent 产物。
- 24h recency 保护 + guard 运行中 veto + trash-first。
- 凭据、settings、plugins（Tier 0）由 ProtectedNames + protected 路径 deny-list 永不触碰。

MCP 与运行时卫生：孤儿 MCP 进程、headless 浏览器残留**不做**（与「缓存清理仪表盘」
定位有偏差，见 §8 P2 裁决）。

### 3.5 本地 AI 模型与生图/视频

✅ 已落地且比 v1.1 更严：

- Ollama/HF/LM Studio/llama.cpp/MLX/oMLX/torch/whisper 模型本体 = `measure_only`，
  只测量 + `guide` 引导官方命令（`ollama rm`、`hf cache prune`）。
- HF `*.incomplete` 残留单独 confirm 规则，受 keepRecentDays 约束（进行中的下载不被推荐）。
- 模型权重后缀（.safetensors/.ckpt/.pt/.pth/.onnx/.gguf/.tflite/.mlpackage/.mlmodel/.mlx）
  进入 `ProtectedExtensions` 全局硬保护。

### 3.6 通讯与 Electron 应用

✅ 大部分落地（`social.toml`：微信/QQ/钉钉/飞书/企微/Telegram/Discord/Slack/迅雷/百度网盘，
只清 Cache，聊天记录与媒体在排除列表）。沙盒容器（`~/Library/Containers`）只选择性清 Cache 子目录。

✅ **Electron 通用硬保护（P0-3 已落地；v1.1 §3.6「硬编码拒绝」采纳为全局约束）**：
`Local Storage`、`IndexedDB`、`Session Storage`、`Cookies` 等目录名加入
`internal/core/safety` 的 ProtectedNames/deny globs，从「各规则自觉 exclude」
升级为全局硬拦——这不是功能，是数据丢失防线。

### 3.7 系统缓存

⚠️ 部分落地。macOS 用户级（`~/Library/Caches`、诊断报告）有；Windows %TEMP%/更新下载/WER 有。

✅ **P0 补齐项（P0-2 已落地）**：

- **Linux**：apt/dnf/pacman/zypper 缓存、journald 日志、coredumps、
  Flatpak/Snap 旧版本（`flatpak uninstall --unused` 等官方命令）。纯 TOML。
- **Windows**：WinSxS 禁止路径删除，用 `measure_only` + `guide` 引导
  `DISM /Online /Cleanup-Image /StartComponentCleanup`（硬编码拒绝，与「不建议做的事」对齐）；
  Prefetch 不建规则。
- **macOS Dock 诊断修复**（v1.1 §3.7 采纳）：
  `com.apple.dock.iconcache` = safe（删除后 killall Dock 自动重建）；
  `Dock/*.db` = confirm 默认不勾，文案明写「Launchpad 图标布局将重置」；
  定位为「诊断性修复」而非常规空间清理。

### 3.8 游戏

✅ 已落地（`game.toml`：Steam/Epic/BattleNet，全部 confirm 默认不勾）。
驱动层着色器缓存（NVIDIA DXCache/GLCache）不自动清——官方立场仅损坏时删除。

---

## 4. AI 能力边界

### 4.1 现状（✅ 已落地，本文确认为准绳）

`internal/core/explain`：四要素解释（是什么/用途/风险/保留影响）。
规则版免费常驻；AI 版可选接本地 Ollama / OpenAI-compatible 端点，
**只发送元数据**（名称、kind、risk、大小、impact、年龄，以及 §2.2 的 rebuild_cost /
requires_network / shared / affects_login_state / post_clean_hint），永不发送文件内容，
任何失败静默回退规则版文案，不改变风险、选择或路径。
`affects_login_state` / `shared` 字段落地后，解释文案按 §2.2 口径生成后果描述。

✅ P2-4 兼容版：`explain.FourPart` 是四要素唯一口径，统一字段顺序、AI prompt 与输出闸门；
prompt 明确禁止执行建议措辞，AI 输出命中「建议清理 / 建议删除 / 可以删除 / 无需保留」等
13 类措辞即整条丢弃并回退规则版文案。仅做解释模板化，**不输出「建议清理」、不改
§1.2「AI 只解释不决策」裁决**。

### 4.2 硬边界（修订 v1.1 §4.2/4.3）

- AI 不直接删除、移动或修改任何文件（架构上不可能：explain 是 display-only）。
- AI **不输出执行建议**（对全部风险级别，覆盖 v1.1「safe 类可建议执行」的原始设计）。
- AI 不猜测文件归属；归属未确认时输出「归属未确认，建议仅查看」。
- 敏感路径不进入 AI 输入：AI 只见元数据，无从建议具体路径。

---

## 5. 安全模型与权限边界

### 5.1 删除路径唯一原则 🆕（硬约束确认）

任何清理动作（含本文新增能力）必须复用 `policy → clean → trash → identity → undo` 流水线。
禁止硬删、禁止清空回收站、禁止绕过 domain 层风险语义。
新能力只能新增 risk/kind/字段，不能新开执行通道。

### 5.2 macOS FDA 分级降级（v1.1 §5.2 采纳，✅ 已落地 → P1-2）

- **已获 FDA**：完整扫描受保护区域（Containers、Mail、Safari 数据等）。
- **仅获部分文件夹**：扫描范围限定用户授权的目录，其余区域 UI 标记
  「未授权，无法扫描」而非报错。
- **完全拒绝**：可用类别照常工作（包管理器缓存、构建产物、用户级 Caches、
  Electron 缓存、模型缓存）；不可用类别折叠展示，文案
  「需要完全磁盘访问才能扫描此区域」+「前往系统设置」按钮。

**检测陷阱**（v1.1 明确警告）：不能用 fileExists/isReadableFile 判断 FDA（TCC 触发前短路返回），
需真实读取受保护路径（如 TCC.db、Safari CloudTabs.db），让失败读取本身触发登记。
FDA 请求不在启动时弹出，在用户首次扫描受保护类别时按需触发并附带具体说明。
实现用构建 tag 隔离（darwin-only），不影响其他平台。✅ 已落地：`internal/core/fda/`（darwin/other 双实现）、`services/fda.go`（真实读取 TCC.db / CloudTabs.db；system/office 分类折叠 + 前往系统设置按钮），三平台编译通过。

### 5.3 提权策略（sudo / 特权 Helper）

✅ P2-2 已落地（2026-12-01 用户裁决启动，仍未引入常驻特权 Helper）：
`internal/core/elevate` 只执行规则库声明的官方命令 argv——前端仅传 ruleID，后端查表并校验
`measure_only + no_path_delete + guide`，可执行文件限定固定白名单（dism/apt-get/dnf/pacman/
zypper/journalctl/coredumpctl/flatpak/snap/softwareupdate/tmutil/mdutil），参数经 shell 转义。
macOS 用 `osascript ... with administrator privileges` 弹系统密码框，Linux 用 `pkexec`，
Windows 用 PowerShell `RunAs`；其他平台明确拒绝。必须二次确认，不进入路径删除通道，
policy/clean 的 no_path_delete 双闸门继续生效。系统级路径仍以只测量 + guide 为默认呈现。

### 5.4 竞态、符号链接与原子性

✅ 已落地且超过 v1.1 设想：

- safety symlink jail（被动拒绝）+ 路径 deny-list + ProtectedNames/Ext。
- clean 两阶段删除 + TOCTOU 身份复检（identity 包，删除前 fd/stat 二次确认）。
- trash-first + undo 台账（backup_ledger），回收站不可用整体拒绝执行。
- APFS 硬链接去重（扫描端，避免重复计数）。

✅ **崩溃恢复台账（P2-3 已落地）**：`internal/core/clean/journal.go` 按 taskID 分文件、
原子写（临时文件 + rename），只记录候选路径与实际移入回收站的条目；`Clean` 与定时清理
在每项执行后 checkpoint，正常结束即删除台账。进程中途崩溃时，下次启动由 `PendingCleans()`
列出未完成清理，前端 `RecoveryNotice` 展示横幅；`RecoverPending()` 复用同一个
`Executor.Undo` 撤销已移动项，不新开删除/恢复通道。台账损坏按「无可恢复任务」处理，
不阻断启动；崩溃窗口内未确认的项只计数提示用户核对回收站，不做自动删除。
活跃清理任务（同进程的定时/手动清理）被排除，避免误撤销。

### 5.5 跨平台可删除性验证

✅ 部分落地（Windows 锁定文件跳过/报告；deny globs Unix 完整，Win/Linux 部分）。
Linux SELinux/chattr +i 检测、Windows ACL 拒绝项 → 随 P0-2 规则补齐一并覆盖。
「跨平台规则不是路径映射，删除前可删除性验证必须按平台实现」——保留为原则。

---

## 6. 会话归档删除（v1.1 §6 采纳，✅ 已落地 → P1-1）

- 参数化保留策略：`max_age_days`（默认 30）、`max_inactivity_days`（默认 7）、
  `max_sessions_per_agent`（默认 10）。
- 归档动作：超出上限的 transcript **压缩归档**（gzip）到冷目录
  `histories_archived/YYYYMM/`，归档后不参与召回，可手动恢复。
- **与硬约束的相容性**：归档是新增的复制动作；原件的移除仍走
  `policy → clean → trash → identity → undo`，删除路径唯一原则不破坏。
- 🆕 **归档目录必须进入 deny-list**：防止被下一轮扫描当作「未知占用」清掉，否则归档失去意义。
- Claude Code 等对用户是不可再生的调试/决策上下文，只清理超出用户自定义保留期的项。

---

## 7. 扩展功能

### 7.1 空间归因（✅ 已落地 → P1-3）

- 扫描快照差分：持久化每次扫描摘要（来源、大小、时间），展示 7/30 天增长最多的目录。
  默认关，设置中开启。只读，不自动删。
  ✅ `internal/services/scan_trend.go`：`ScanTrendEnabled` 默认关；每次扫描只读落盘按来源大小；
  `ScanTrend()` 返回 7/30 天增长榜与失效规则标记（`stale`）；Dashboard 的 `TrendCard` 展示。
- APFS 本地快照感知（`tmutil listlocalsnapshots`）：对有本地快照的卷提示
  「实际可回收空间可能小于显示值」。与 §10 共享缓存口径提示同属「不承诺释放空间」原则。
  ✅ darwin 构建 tag 隔离检测，其他平台零影响。

### 7.2 僵尸进程与端口回收（P2-1 已落地）

✅ `internal/core/procmon` 只读诊断：unix 用 `ps` + `lsof`，Windows 用 `tasklist` + `netstat`。
僵尸进程（Z 状态）列出 PID/PPID/父进程名——进程已退出、无法 kill，只提示由父进程回收；
端口扫描只覆盖 :3000/:5173/:8000，命令失败逐项记入 `Errors`，不阻断其他诊断。

✅ `TaskService.TerminatePortProcess(pid, port, confirm)` 必须显式二次确认；终止前重新查询
端口占用，防 PID 复用误杀；拒绝系统进程、应用自身、非白名单端口及 guard 名单中的 AI
agent 进程。macOS/Linux 用 SIGTERM，Windows 用 `taskkill`（不含 `/T`，不扩散到子进程）。
前端 Dashboard 卡片只读展示，终止按钮必须先弹确认框；guard 原有的运行中 agent veto 不变。

### 7.3 Agent 状态仪表盘与差异化保留（⚠️ 部分）

✅ 会话/快照/索引/备份已按数据性质分规则列出；agent 检测（guard）展示安装/运行状态。
✅ per-agent 差异化保留策略（Codex 14 天、Claude 30 天）已随 P1-1 落地：`archive.PerAgent` +
`sessionArchivePerAgent` 设置（可覆盖）。

### 7.4 卸载残留清理（✅ P1-4 已落地）

✅ `internal/core/extras.Residue`：只列不清、独立入口；名称匹配 + Info.plist Bundle ID /
SMPrivilegedExecutables helper ID 双重匹配（修正早期「仅 Bundle ID 匹配」的不准描述）。

🆕 P1 扩展（对齐 v1.1 §7.4 完整清单，✅ 已落地）：

- 扫描目录补齐：Saved Application State、HTTPStorages、WebKit、LaunchAgents、
  Logs（Preferences/ByHost 未纳入，避免误报用户配置）。
- 从 Info.plist 提取 helper ID / SMPrivilegedExecutables 声明，提高匹配精度。
- 风险三档：通常可删（Caches/Logs/Saved State/HTTPStorages/WebKit）= `confirm`；
  Application Support/Containers = `review`；Group Containers/LaunchAgents/LaunchDaemons = `audit`（仅审核、默认不勾）。
- 重装中止：`ReinstallGuard` / `TaskService.ResidueReinstallGuard` 在清理前复查。
- 安全护栏：所有候选默认不勾；清理中途检测到 App 被重装立即停止。

### 7.5 陈旧文件与重复文件（✅ 已落地）

`extras.LargeFiles`（大文件）+ `extras.SimilarPhotos`（dHash 相似照片分组）。
保持 v1.1 原则：处理用户数据非可再生缓存，必须「需确认」，预览完整（每组保留哪份、删哪份），
不直接永久删除。SHA-256 重复文件去重暂不做（dHash 已覆盖主诉求）。

### 7.6 诊断修复入口

✅ P0-4 已落地：新增 `rules/dock.toml`（iconcache safe / Dock db confirm 默认不勾 /
QuickLook / 字体缓存）+ 前端 `diagnostic` 分类（设置默认关闭）。UI 上与「空间清理」明确区分，
不承诺释放大量空间。网络/DNS 缓存、启动项管理暂不做。

### 7.7 定时清理调度（✅ 已落地，较 v1.1 简化）

现状：应用内调度器（`auto_clean`），默认关、仅 RiskSafe、强制回收站、guard veto、
性能门禁、失败记录不重试。v1.1 的 LaunchAgent plist + 防篡改 + 空闲窗口
（NSBackgroundActivityScheduler）**不采纳**：应用内调度已满足诉求，
LaunchAgent 引入防篡改复杂度与常驻成本，收益不成比例。

---

## 8. 规则生命周期与可维护性

✅ 已落地：

- **登记表驱动**：声明式 TOML（`rules/*.toml`），扫描引擎、UI、CLI 从同一张表派生；
  新增产物类型只需加一条登记。
- **校验**：`ValidationError` 批量列出规则文件全部问题；builtin 覆盖率测试 +
  fakeroot 假根目录端到端测试（结构对齐真实用户目录）。

❌ 待落地（低优先）：失效规则发现（应用更新改变缓存结构后，定期校验规则路径是否存在，
标记失效规则）→ 并入 P1-3 扫描快照的基础设施。

## 9. 透明度与用户信任

✅ 已落地：

- 确认页是分组清单（总大小、文件数、后果提示），不是一句「确定吗」（DESIGN.md）。
- 🆕 measure_only 在清单确认之外再弹一次专属风险确认（digest 索引 / 共享引用 / 回收站可撤销 / 官方命令），
  后端 `policy` 与 `clean` 双闸门校验 `ConfirmedMeasureOnly`，CLI 需 `--confirm-measure`。
- trash-first + undo：信任来自可撤销，而非营销话术。
- 清理后报告实际结果（Results DTO）；measure_only 的 guide 只展示/复制不执行。
- 大小在后端计算并随 DTO 下发，前端不重新 stat（硬约束 4）。

🆕 补充口径（v1.1 §10 采纳）：

- 共享缓存近似值说明：UI 提示「实际释放空间可能小于显示值（硬链接/共享 blob）」。
- 清理后重新扫描验证实际释放空间，不用扫描显示大小作承诺。
- refcheck 证据展示（file:line 命中）作为「被项目引用」的依据。

## 10. 不建议做的事（硬约束清单，全文有效）

1. 不手删 Ollama blobs/manifests（破坏索引，共享层可能属于保留模型）。
2. 不删 Cursor/VS Code 的 IndexedDB/Local Storage（登录态丢失）→ 🆕 升级为全局硬拦。
3. 不对 Hugging Face 缓存直接 rm -rf（硬链接共享，释放空间被高估，可能破坏引用）。
4. 不在无回收站时提供「一键全清」；回收站不可用整体拒绝执行。
5. 不对 WinSxS 提供手动删除入口，硬编码拒绝，仅引导 DISM。
6. 不默认自动清理游戏着色器缓存。
7. 不对 Dock db 默认勾选。
8. 不让 AI 对任何类别给出「可以删除」的结论（修订：含 safe 类）。
9. 🆕 不引入常驻特权 Helper；只允许白名单官方命令经系统授权对话框按需执行一次（P2-2 裁决）。
10. 🆕 不清空回收站、不做「每批清空回收站」（沿用既有裁决）。
11. 🆕 归档目录进入 deny-list，任何规则不得命中。

## 11. 裁决记录（v1.1 × 代码现状 的三个冲突）

| 冲突点 | v1.1 | 代码现状 | 裁决 |
|---|---|---|---|
| AI 能否说「建议清理」 | safe 类可给执行建议 | 只做四要素解释 | **代码现状**——与「AI 不决策」一脉相承 |
| measure_only 可否勾选删除 | 仅展示/手动 | 显式选择可勾选 + 强制回收站 + guide | **放开为可勾选，但增加清单外专属二次确认弹窗 + policy/clean 双闸门**（CLI 需 `--confirm-measure`） |
| 会话删除方式 | gzip 归档后再删 | 直接进回收站 | **吸收归档**——归档是复制动作，删除仍走回收站，不违反硬约束 |

另：v1.1 §7.7 的 LaunchAgent 调度不采纳（见 §7.7）；§5.1 特权 Helper 降级为 P2 观察项后，于 2026-12-01 裁决重启 P2-2，采用白名单命令提权而非常驻 Helper（见 §5.3）。

---

## 12. 任务计划

> 纳入 `todo.md` 跟踪。排序原则：先补防线（硬保护、硬编码拒绝）与低成本高回报项，
> 再做能力项；每项完成后跑 AGENTS.md「改动后的检查」全量检查。

### P0 — 防线与低成本高回报（✅ 5/5 已落地 2026-12-01）

| # | 任务 | 涉及 | 验收标准 |
|---|---|---|---|
| P0-1 | **结构化影响元数据**：`rebuild_cost` / `requires_network` / `shared` / `affects_login_state` / `post_clean_hint` 字段 + DTO 下发 + 前端后果提示块 | `rule.go`、`loader.go`、`task_dto.go`、前端确认页 | ✅ 已落地（2026-12-01）：6 字段可选向后兼容（描述另用 `rebuild_cost_note`）；确认页逐项展示后果；解释文案同步 §2.2 口径；`tsc --noEmit` 通过 |
| P0-2 | **Linux + Windows 系统缓存规则补齐**：apt/dnf/pacman/zypper/journald/coredump/flatpak/snap（measure_only + guide）；WinSxS = measure_only + DISM guide，禁止路径删除 | 新增 `rules/linux_system.toml`、扩充 `rules/system.toml` | ✅ 已落地：新增 `no_path_delete` 字段 + policy/clean 双闸门；系统级位置只测量 + 官方命令；fakeroot Linux 端到端测试（linux only）；GOOS=windows go vet 通过 |
| P0-3 | **Electron 通用硬保护**：`Local Storage`/`IndexedDB`/`Session Storage`/`Cookies` 进入 safety ProtectedNames | `internal/core/safety/safety.go` + 测试 | ✅ 已落地：全局 basename 硬拦，误配规则也拒绝；单测覆盖 |
| P0-4 | **Dock 诊断性规则**：iconcache safe、Dock db confirm 默认不勾 + 「Launchpad 布局重置」文案；诊断修复分组 | 新增 `rules/dock.toml`、前端分组 | ✅ 已落地：另补 QuickLook / 字体缓存；新增 `diagnostic` category，设置页默认关闭；确认页可见 |
| P0-5 | **todo.md 第十四节勾选状态同步**：Budget、Guide DTO、refcheck、gate、extras、auto_clean、social.toml 等已实现项补勾选 | `todo.md` | ✅ 已落地：已实现项勾选，部分落地项（targetFreeGB、APFS 克隆、生产目录红线）保留未勾并注明差距 |

### P1 — 能力扩展（中等工程量）

| # | 任务 | 涉及 | 验收标准 |
|---|---|---|---|
| P1-1 | **会话归档删除**：参数化保留（max_age/max_inactivity/max_sessions）+ gzip 归档到冷目录 + 归档目录进 deny-list；原件仍走回收站管线；设置中心接入 | `internal/core/`（新包）、`services/`、settings | ✅ 已落地：`archive` 包 + `ArchivePreview`/`ArchiveSessions`；age 与 inactivity 取 AND（旧语义下 7 天会架空 30 天）；冷目录进全局 protected；默认关 |
| P1-1b | per-agent 差异化保留策略（依赖 P1-1） | settings、agent_deep 规则 | ✅ 已落地：`archive.PerAgent` + `sessionArchivePerAgent`（Codex 14 / Claude 30） |
| P1-2 | **macOS FDA 分级降级**：真实读取检测（TCC.db/CloudTabs.db）、未授权类别折叠展示 + 前往设置按钮、按需触发授权 | darwin 构建 tag 隔离的检测包、services、前端 | ✅ 已落地：darwin/other 双实现；system/office 折叠 + 设置按钮；三平台编译通过 |
| P1-3 | **扫描快照差分**：持久化扫描摘要、7/30 天增长榜、失效规则标记；APFS 本地快照提示 | services（存储）、Dashboard | ✅ 已落地：默认关、只读；`TrendCard` 展示增长榜与 APFS 提示 |
| P1-4 | **卸载残留扫描清单扩展**：Saved State/HTTPStorages/WebKit/LaunchAgents/Logs 五类目录 + Info.plist helper ID 提取 + 三档风险 + 重装中止 | `internal/core/extras/` | ✅ 已落地：三档风险映射、默认不勾、Group Containers 仅审核；Preferences/ByHost 未纳入（避免误报配置） |

### P2 — 观察项（需再次裁决才启动）

| # | 任务 | 说明 |
|---|---|---|
| P2-1 | 僵尸进程/端口回收 | ✅ 已落地：`procmon` 只读诊断 + 白名单端口受控终止（二次确认 + 重新校验 + agent 拒绝）；僵尸只报告父进程 |
| P2-2 | 特权 Helper / sudo 系统级清理 | ✅ 已落地：`core/elevate` 白名单官方命令 + 系统授权对话框（osascript/pkexec/RunAs），前端只传 ruleID，二次确认，不新开路径删除 |
| P2-3 | 持久化待完成队列（崩溃恢复） | ✅ 已落地：按 taskID 原子台账 + checkpoint；`PendingCleans`/`RecoverPending` 复用 Undo；前端启动恢复横幅 |
| P2-4 | AI 结构化建议协议（v1.1 §4.3） | ✅ 兼容版已落地：四要素模板统一 prompt/字段口径 + AI 输出禁建议闸门 + 结构化元数据入 prompt；不输出「建议清理」，不改 AI 不决策裁决 |

### 明确不做（沿用既有裁决 + 本文新增）

- 硬删实现、清空回收站、「每批清空回收站」。
- AI 参与删除决策（含 safe 类执行建议）。
- cleanzo 式技能升级/安装/分发。
- 桌面一键脚本。
- LaunchAgent 外部调度（应用内调度已满足）。
- SHA-256 重复文件去重（dHash 相似照片已覆盖主诉求）。
- MCP 运行时卫生 / 端口治理（并入 P2-1 观察）。

---

*本文取代 v1.1 作为设计基线；v1.1 原文（含参考项目清单与待确认问题）保留在对话记录中，
其待确认问题 1/2/4 已由代码现状裁决，其余随对应任务启动时再细化。*
