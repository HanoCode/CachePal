# CachePal 清理功能 TODO

> **进度**:第一节(五级 Risk 模型)、第二节(安全四件套)、第三节(回收站 + TOCTOU
> 两阶段删除 + undo)、第四节(policy 能力层)、第五节(进程守护)、第七节(扫描健壮性)、
> 第八节(CLI)、设置接线(keepRecentDays / defaultMethod / customRulesDir)已完成。
> 见文末「已完成」。

对标参考项目 `~/code/github/agent-cache-clean`（**SenseScrub**，Go，核心约 5.7k 行，
同为 Go + Wails 同栈，可近乎直接移植）。本清单只列 CachePal **尚未集成**的能力；
CachePal 已具备的（声明式 TOML 规则 + 多文件 loader、core 分层、protected 路径
deny-list、符号链接被动拒绝、并行可取消扫描、dry-run、hook 桥接机制）不重复列出。

SenseScrub 的一句话模型：`agent → component → target → candidate`，由五级风险
（`Risk`）**唯一**决定一个候选项是被预选 / 被提供 / 还是结构性锁定。每个 TODO
下方标注「参考实现」，指向可直接对照阅读的 SenseScrub 源码位置。

---

## 一、五级风险模型（Risk）—— 架构地基，最高优先级

CachePal 现在是三级 `Tier`（primary/optional/keep）。SenseScrub 是五级 + 2 个
结构性不可勾选桶，且 `Selectable()` / `DefaultSelected()` 在 **domain 层**强制，
任何 UI/CLI 都无法意外解锁保护项。

- [ ] 用五级 `Risk` 取代三级 `Tier`：
  - `protected` — 配置/凭证/密钥/plugin 本体/正在使用版本。绝不提供清理，UI 锁定
  - `sensitive` — 会话历史/本地模型/VM 镜像。提供但绝不预选，近 24h 受保护
  - `regret` — 廉价重生成的（提示词历史/文件快照/生成图片）。提供不预选
  - `confirm` — 日志/旧版本/临时文件。提供不预选
  - `safe` — 自动重生成的纯缓存。预选
  - `unknown` — 像 AI 相关但无匹配规则。列出大小但不提供清理（不隐藏任何东西）
  - `measure_only` — 模型权重/共享 blob 层。只读测量 + 引导官方命令（见第六节）
- [ ] `Selectable()` / `DefaultSelected()` 下沉到 domain/Rule 层强制执行
- [ ] 引入 `Kind`（数据内在类型，与属于哪个 agent 无关）驱动分组与按 kind 安全规则
- [ ] `Target.DefaultSelected *bool` 例外机制：重建代价高的 safe 项可自降为不预选

**参考实现**
- `internal/domain/domain.go:15` — `type Risk string` 及 7 个常量（:20–:47）
- `internal/domain/domain.go:53` — `func (r Risk) Selectable() bool`（protected/unknown/measure_only → false）
- `internal/domain/domain.go:66` — `func (r Risk) DefaultSelected() bool { return r == RiskSafe }`
- `internal/domain/domain.go:71` — `type Kind`；`:109 type Target`；`:125 DefaultSelected *bool`

## 二、安全层补强（safety）—— 四件套

CachePal 已有路径 deny-list + symlink 被动拒绝。SenseScrub 还有四层：

- [ ] **`ProtectedNames`** — 按 basename 强制保护，无论出现在哪个目录
  （`.credentials.json`/`auth.json`/`oauth_creds.json`/`settings.json`/`mcp.json`/`CLAUDE.md`…）
  典型：`contents` 清空允许清的目录时，这些文件名也要单独跳过
- [ ] **`ProtectedExtensions`** — 模型权重等替换代价高的二进制扩展名
- [ ] **24h recency guard** — mtime 比 `24h` 新的视为「用户可能还在工作」，默认不动
- [ ] **`deniedByOSTree`** — OS 级保护树额外拒绝
- [ ] **symlink jail 主动检测** — 不只「不跟随」，而是检测候选是否越狱到 root 之外
- [ ] **用户自定义排除规则**（user exclusion rules，注入 `NewGuard` 的 `extra`）

**参考实现**
- `internal/safety/safety.go:19` — `var ProtectedNames`
- `internal/safety/safety.go:55` — `var ProtectedExtensions`
- `internal/safety/safety.go:69` — `const Recency = 24 * time.Hour`
- `internal/safety/safety.go:152` — `func (g *Guard) Judge(absPath, modTime, size) (Verdict, string)`（判定顺序：name → ext → OS tree → recency）
- `internal/safety/safety.go:111` — `func IsSymlinkJailBroken(root, candidate, isLink) (bool, error)`
- `internal/safety/safety.go:187` — `func (g *Guard) deniedByOSTree(absPath) bool`

## 三、删除执行 —— 两阶段 + TOCTOU 身份复检 + undo（最严谨处）

CachePal 现在 dry-run only。SenseScrub 的删除有三道防线：

- [ ] **plan / clean 分离**：先出 `CleanupPlan`，用户确认，再执行
- [ ] **删除前身份复检（TOCTOU 防御）**：扫描到删除之间文件可能已被替换。执行时用
  `FileIdentity`（dev+inode，Unix `Lstat`；Windows file index）与扫描快照比对，
  不一致则**只中止该路径**，不中止整个运行
- [ ] **默认回收站，绝不硬删**：trash 后端 `Available()==false` 时**整体拒绝执行**
  （宁可不删，也不降级为硬删）
- [ ] **undo / history**：记录 `original → trashedName` 映射，`Undo(record)` 支持撤销

**参考实现**
- `internal/domain/domain.go:261` — `type FileIdentity`；`:272 IsZero()`；`:314 PathSnapshot`；`:325 CleanupPlan`；`:340 CleanupRecord`
- `internal/clean/clean.go:61` — `func (e *Executor) Run(ctx, plan) (*Report, error)`（逐项 verify，单路径失败只中止该项）
- `internal/clean/clean.go:128` — `func verify(snap PathSnapshot) (string, bool)`
- `internal/clean/clean.go:163` — `func liveIdentity(fi) FileIdentity`（从已 stat 的 FileInfo 读身份，零额外 syscall）
- `internal/plan/identity_unix.go:19` — `platformIdentity(path)`（用 Lstat，符号链接捕获自身身份，绝不捕获 target）
- `internal/clean/clean.go:197` — `func (e *Executor) Undo(rec) *UndoReport`
- `internal/trash/trash.go:20` — `type Trash interface`（`Name`/`Available`/`Move`）
- `internal/trash/trash_darwin.go:27` — `Available()`；`:32 Move(ctx, paths)`

## 四、策略授权层（policy）—— 能力模型

CachePal 无独立授权抽象，「能否删」散在业务里。SenseScrub 用 `Capability` 显式建模：

- [x] **`Authorizer` + `Capability`**：host 启动时授予一组能力，每次运行构造一个 Authorizer（`internal/policy`）
- [x] **`AuthorizeAll(cands, requireSensitiveConfirm)` → (deletable, skipped)**：
  sensitive 项需显式确认，与 safe 区分
- [x] **能力门控**：`requireSensitiveConfirm` 未授予则 sensitive 整体跳过；未授予 `CapDeleteSensitive` 同样跳过
- [ ] **纵深四闸门**：每次删除都要过 policy.Authorize（安全判定 + 能力 + 预算记账）。当前仅完成安全判定 + 能力门控，**预算记账未实现**
- [ ] **待验证：recency 默认勾选**：`safety.Judge` 对 24h 内修改的文件返回 `VerdictNeedsReview`，但 `scanner.go` 的 measure 循环（`verdict, _ :=`）丢弃了结果；`Selected` 仅由 `Risk.DefaultSelected()` 决定。最近修改的 RiskSafe 项是否因此被默认勾选，**尚未复现**。现有 `TestRecentlyModifiedNotBlocked` 只记录当前行为，不是 bug 复现测试。

**参考实现**
- `internal/policy/policy.go:27` — `type Capability`（`CapReadHome`/`CapTrashMove`/`CapHardDelete`/`CapProcessList`/`CapAutostart`/`CapNotify`）
- `internal/policy/policy.go:63` — `type Input`（含 `Granted map[Capability]bool`）
- `internal/policy/policy.go:96` — `type Decision`；`:82 type Effect`
- `internal/policy/policy.go:103` — `type Authorizer`（含并发预算记账）
- `internal/policy/policy.go:117` — `func New(guard, in) *Authorizer`

## 五、进程占用检测（guard）—— 后台守护，非每次才查

CachePal 的 hook 机制刚建好，这是落地场景。SenseScrub 做成**持续后台守护**：

- [x] **agent 注册表带进程名 + 安装检测**（home / PATH / desktop app 三者合取）
- [x] **跨平台进程检测**（实际实现：`tasklist` on Windows / `ps -axo comm=` on unix，ps 可拿到完整进程名）
- [x] **后台 `Guard`**：`Start/Stop` 周期检测，`Check(ctx)` 返回 Status，缓存 `LastStatus`；`Veto` 复用 2 秒内的快照
- [ ] 检测到运行 → PreCheck veto + UI 提示「请先退出 X」
- [ ] **修正前一轮教训**：不用「有没有 node 进程」这种宽泛信号，要检测
  **目标 agent 自身进程**（`claude`/`Cursor`/`ollama`）

**参考实现**
- `internal/guard/guard.go:98` — `func New(cfg Config) *Guard`
- `internal/guard/guard.go:104` — `func (g *Guard) Check(ctx) (Status, error)`
- `internal/guard/guard.go:149/157/172` — `LastStatus()` / `Start(ctx)` / `Stop()`
- `internal/guard/guard.go:183` — `func (g *Guard) loop(ctx)`（后台周期循环）
- `internal/registry/registry.go:36` — `func Builtins(env) *Registry`（安装检测：home 存在 ∧/∨ PATH ∧/∨ desktop app）
- `internal/proc/` — `proc_darwin.go` / `proc_windows.go` 跨平台进程枚举

## 六、模型权重的「策略 B」—— 只读测量 + 引导官方命令

SenseScrub 最聪明的设计，CachePal 应直接采纳：

- [x] **`measure_only` 风险**：Ollama blobs/manifests 有 digest 索引、被多 tag 共享、
  硬链接层被多工具引用 —— 手删会破坏索引或误删保留模型
- [ ] 本体只做**只读测量** + **引导用户在终端跑官方命令**（`ollama rm` / `hf cache rm`）
  - 设计：measure_only 项在 UI 展示「复制命令」，命令以 argv 数组声明（不经 shell），CachePal 永不执行它
  - 不能复用 `command` 字段：loader 禁止不可选风险规则带 `command`。需新增仅用于展示的 `guide` 字段，校验时复用 `safeArgvElement`
  - Ollama：`ollama rm <model>`；Hugging Face：`hf cache rm`（由用户在终端确认后执行）
  - 状态：数据层已完成（rule.Guide、loader 校验、scan.Candidate.Guide）；ItemDTO 与 UI「复制命令」待做
- [x] 在 domain 层就设为结构性不可勾选，**从根上杜绝**它进入 policy→clean 删除流水线
- [ ] 同理处理 Hugging Face / LM Studio / oMLX / 共享 blob 层

**参考实现**
- `internal/domain/domain.go:40-47` — `RiskMeasureOnly` 的设计注释（解释为何绝不路径删除）
- `internal/domain/domain.go:53` — `Selectable()` 把 measure_only 归为 false

## 七、扫描健壮性与去重

- [x] **硬链接去重**（unix 已实现；Windows 因标准库不暴露文件索引暂未去重，见 hardlink_windows.go）：同一 inode 多路径只统计一次（避免重复计数，也避免重复删）
- [ ] **磁盘概览**：总/已用/可用，首页概览用
- [x] **有界并行 + 可取消**：worker 上界为 8（sem），ctx 取消在扫描前与 worker 内部均生效（TestScanHonoursCancellation）；UI 取消由 services 层传入 t.ctx 打通
- [x] **FAKE_ROOT 固定夹具**：`internal/fakeroot`（Go 忽略 testdata 目录，故不放 testdata/）——
  固定目录树 + 端到端测试（LoadBuiltin + Scan 在假根上运行，不碰真实数据）
  - 顺带修复同类缺陷：`~/.claude`、`~/.codex` 整目录保护导致 logs/cache 在测量前被拒收，
    已收窄为保护会话/配置/密钥等子路径（与 ollama 同类）

**参考实现**
- `internal/scan/scan.go`（761 行，最大的单文件）— 有界 worker、可取消、不跟随链接
- `internal/disk/disk.go` + `disk/stat_windows.go` — 跨平台磁盘用量
- `internal/testdata/fakeroot/` — 固定假根夹具（`.claude`/`.codex`/`.npm` 真实结构）

## 八、AI-first CLI（可在 GUI 之前先落地）

> 状态：已实现（`internal/cli` + `cmd/cachepal`）。stdout 只输出 JSON、诊断走
> stderr、默认只读（clean 需 `--yes`）、每次调用独立；支持 `--home` 供测试/CI。
> 与参考实现的差异：暂无 `agents`、`plan`、`history`、`undo` 子命令。

SenseScrub 在 GUI 之前先把 CLI 跑通，价值是**不依赖 GUI 即可验证 core 全链路**：

- [ ] `agents` — 列出已安装 agent 及检测到的安装位置
- [ ] `scan` — 只读扫描，输出带风险标签的 JSON
- [ ] `schema` — 导出规则/候选 schema
- [ ] `clean` / `undo` — 执行与撤销

**参考实现**
- `internal/cli/main.go`、`clean_cmd.go`、`undo_cmd.go`、`schema.go`

## 九、UI 数据契约（为 Wails 前端做准备）

- [ ] `Candidate` 补充字段：`risk`/`kind`/`agent`/`component`/`recency`/
  `selectable`/`defaultSelected`/`measure_only`
- [ ] 按 agent → component → target 层级聚合视图
- [ ] 可回收空间按 risk / kind / agent 多维聚合
- [ ] `Decision` + `SkipReport` 直接驱动「可删 / 已跳过及原因」展示

**参考实现**
- `internal/domain/domain.go:202 type Candidate`（含全部 UI 字段）
- `internal/domain/domain.go:96 type Decision`（Effect + 原因）

---

## 优先级建议

1. **五级 Risk 模型 + Selectable 下沉**（一）— 所有后续的地基，决定 UI/CLI/plan/clean 一致性
2. **安全四件套**（二）— ProtectedNames / ProtectedExtensions / 24h recency / symlink jail，成本低收益高
3. **回收站 + TOCTOU 身份复检 + undo**（三）— 让真实删除可安全上线
4. **进程检测做成后台 Guard**（五）— hook 机制的第一个真实用途
5. **measure_only 策略 B**（六）— 直接采纳，处理最大可回收池（模型权重）
6. **policy 能力层 + CLI + UI 契约**（四、八、九）— 解耦与接入

> **核心设计约束**（与参考项目一致）：扫描与清理共用同一套 target 展开 +
> 身份快照逻辑。plan/clean 分离后，执行端必须能拿扫描端的 `FileIdentity` 做
> 复检，这是 TOCTOU 防御的前提，两侧类型要在 domain 层共享。

## 已完成的清理

- [x] 删除错误的 npm flock 钩子（`internal/core/clean/builtin/`，flock 方案
  与 npm 实际用的 `proper-lockfile` 不符，`O_CREATE` 会凭空建锁文件永远误报没锁）
- [x] 移除 `rules/npm.toml` 里指向已删钩子的 `hook = "npm"` 字段
- [x] 保留 `clean/hook.go` + `hook_test.go`（通用桥接机制本身正确）

## 已完成 —— 第一节：五级 Risk 模型 + Selectable 下沉

- [x] `Risk` 七级枚举（protected/sensitive/regret/confirm/safe/unknown/measure_only）
  取代三级 `Tier`，对齐 SenseScrub 语义
- [x] `Risk.Selectable()` / `DefaultSelected()` 在 `rule.go` domain 层强制；
  `Candidate.Selectable()` 镜像同一语义。结果：任何 UI/CLI 路径都无法解锁保护项
- [x] scanner 选中逻辑从字符串比较改为 `Risk.DefaultSelected()`（只 safe 预选）
- [x] `Kind` 十三类（session/plugin/skill/mcp/depcache/log/temp/worktree/
  model/config/credential/other）取代旧 `DataType`
- [x] `data_type` 兼容：`EffectiveKind()` 从 legacy key 派生 Kind，规则文件零改动
- [x] 校验器增强：`!Risk.Selectable() && hasCommand` 拒绝（不可选风险永不清理）
- [x] TOML 全量迁移 tier=→risk=（primary→safe / optional→sensitive / keep→measure_only）
- [x] 新增 `risk_test.go` 锁定四条不变量
- [x] 端到端验证：ollama 显示 selectable=false（策略 B 从 domain 层杜绝进删除流水线）

## 已完成 —— 第二节：安全四件套

- [x] **ProtectedNames** — 24 个受保护 basename（凭证/密钥/配置/CLAUDE.md 等），
  无论在哪个目录都强制拒绝
- [x] **ProtectedExtensions** — 模型权重扩展名（safetensors/ckpt/pt/onnx/gguf 等），
  删除代价数十 GB
- [x] **24h Recency** — 近 24h 修改的视为进行中工作，`VerdictNeedsReview`（不预选但可选）
- [x] **SymlinkJailBroken** — 主动越狱检测：遍历候选路径每个组件，任一为 symlink
  即告警（区别于 Check 里被动的 symlink 拒绝）
- [x] `Judge()` 汇聚判定：basename → extension → recency → OK/Denied/NeedsReview
- [x] **接入扫描流水线**：contents 模式逐条测量 `measureContentsSafe`，对每个顶层
  条目跑 Judge，Denied 的从可回收体积中排除——保护文件既不被计入也不被提供
- [x] 测试：`safety_test.go` 6 个单测 + `scanner_test.go` 2 个端到端集成测试
  （证明 contents 扫描真的排除 .env / .safetensors）

## 已完成 —— 第三节：回收站 + TOCTOU 两阶段删除 + undo

- [x] **`identity` 包**（scan/clean 共享）：`FileIdentity`（dev+inode+size+ctime，
  Unix 用 `Lstat` 捕获链接自身身份）；darwin/linux/windows 三平台 `Capture`；
  `Verify()` 做 TOCTOU 复检——inode 漂移即中止该路径，无 inode 时回退 size+mtime
- [x] **`trash` 包**：`Trash` 接口（Move/Name/Available），三后端按 build tag 选择
  - darwin：直接移到 `~/.Trash`（不用 AppleScript，headless 会超时），冲突唯一化
  - windows：`SHFileOperationW` + `FOF_ALLOWUNDO` 送回收站
  - other（Linux CI）：`Available()=false`，供测试注入 fake
- [x] **两阶段删除**：执行序改为 safety → hook → dry → trash 可用性闸门 →
  逐路径 identity 复检 → 移动 → hook postRun。漂移路径记为 `Skip`（只中止该项，
  不中止整个运行）——这正是 TOCTOU 防御
- [x] **"宁可不删也不硬删"**：`Available()==false`（含 nil backend）整体拒绝执行
- [x] **undo**：`Result.Moved` 记录 `original→trashedName`，`Undo()` 重命名回原位、
  重建缺失父目录；回收站副本已被 OS 清空的报 `Missing`（非 Failed）
- [x] `scan.Candidate.Identity` 携带扫描时快照，供执行端复检
- [x] 测试：identity 4 个 + clean 9 个（含 drift 只中止单路径、trash 不可用拒绝、
  undo 恢复/missing 分支）
- [x] 三平台交叉编译干净（Linux 失败仅 Wails GUI 库自身，与 core 引擎无关）
- [x] 顺带清理：删除 `internal/services/` 下一批绕过 core 分层的半成品文件
  （dto.go/scan.go/task.go/staging.go/volume*.go，含语法错误且引用未定义符号），
  保留自洽的 `copytree.go` 与已提交的 `greet.go`/`services.go`

## 已完成 —— 设置接线（设置项不再是摆设）

此前 15 个设置字段全部只保存、无一处被读取。本轮接通核心三项（其余见「待办」）：

- [x] **keepRecentDays → scan**：`TaskService` 持有注入的 `SettingsService`，每次
  Scan 读取最新值，经 `scan.WithMinAge(n)` 排除最近 N 天修改的顶层条目。
  新增 `WithMinAge` 选项 + `TestWithMinAgeSkipsRecentEntries`
- [x] **defaultMethod → clean**：`clean.Executor.Execute` 增加 `Method` 参数
  （trash=默认可恢复 / permanent=显式永久删除）。permanent 跳过回收站闸门，
  其余闸门（风险/安全/TOCTOU/进程否决）不变。`Clean` 每次读最新设置选择方式
- [x] **customRulesDir → rules**：`loadRegistry()` 合并内置规则 + 自定义目录下
  `*.toml`（按 ID 去重、内置优先；解析失败记事件不中断；目录不存在是常态）
- [x] 顺带修复 `identity.Verify` 缺陷：全零快照（扫描时未捕获身份）时错误地
  用零值 mtime 对比真实文件，导致所有未捕获身份的路径被误判"已修改"而跳过
- [x] 测试：`TestKeepRecentDaysSettingAffectsScan` / `TestDefaultMethodSettingDrivesExecutor`
  / `TestCustomRulesDirMerged` 证明设置真正驱动行为

## 设置项待办（已核实未接线，逐项排期）

- [ ] **language**：无 i18n 依赖，"English" 下拉无效。需引入 i18n + 翻译字典
- [ ] **theme**：`lib/theme.ts` 是独立 useState，不读设置
- [ ] **closeAction**：无托盘/退出逻辑读取
- [ ] **confirmPolicy**：前端无按此字段的确认分支（页脚承诺的行为未实现）
- [ ] **autoClean / autoCleanSchedule**：无定时任务
- [ ] **notifyOnComplete / lowDiskThresholdGb**：无通知代码；磁盘概览在另一会话
- [ ] **autoUpdateRules**：无更新机制
- [ ] **scanSystemCaches**：无系统级规则，开关暂无内容可扫
- [ ] policy 预算记账（第四节剩余）

## 十二、在线更新与发布 —— 待办（2026-11-30 盘点）

- [ ] 在 Windows 实机跑通「检查 → 下载 → 替换 → 重启 → 删除 .old」全链路。scripts/test-update.ps1 与 .sh 尚未实际运行。
- [ ] internal/update 单测：Newer / Released / parse 的版本比较，SHA-256 不一致，缺校验值，Install 失败时回滚。
- [ ] UpdateDialog：补焦点陷阱、Esc 关闭、焦点归还（DESIGN §7）。
- [ ] 产物名不一致：Taskfile 的 APP_NAME 为 cachepal，产物是 bin/cachepal.exe，而脚本与 release.yml 曾写成 CachePal.exe（Windows 大小写不敏感，可能侥幸通过）。已统一为 cachepal.exe，需实际构建确认。
- [ ] macOS 自动更新未验证：.app 替换、codesign 校验、Relaunch 的 open 行为。
- [ ] .github/workflows/release.yml 未在 GitHub Actions 实跑。目前只构建 windows amd64，未产出 arm64；发布物只有 latest.json，没有 SHA256SUMS。
- [ ] 服务端 https://cachepal.ecod.cc/api/latest 尚未部署（接口规范见 docs/update-api.md）。
- [ ] 设置页版本号在本地构建下显示 dev，需确认是否可接受。
- [ ] 顶栏角标只在 found / downloading / ready 时出现，没有系统通知。
- [ ] app.go 中每秒发出的 time 事件是模板遗留，与功能无关，可以删除。
- [ ] README.md 的项目结构已过期，缺 cmd/、internal/cli、internal/policy、internal/update、internal/core/guard 等。
- [ ] DESIGN §7 的 UI 基础件决策（见 DESIGN.md §8.1）。
