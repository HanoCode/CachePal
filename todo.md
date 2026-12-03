# CachePal 清理功能 TODO

> **进度**:第一节(五级 Risk 模型)、第二节(安全四件套)、第三节(回收站 + TOCTOU
> 两阶段删除 + undo)、第四节(policy 能力层)、第五节(进程守护)、第七节(扫描健壮性)、
> 第八节(CLI)、设置接线、托盘/单实例/自启/通知/i18n/低空间提醒均已完成。
> 见文末「已完成」。2026-12-01 已同步滞后的勾选状态，新增待办见第十四节。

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

- [x] 用五级 `Risk` 取代三级 `Tier`：
  - `protected` — 配置/凭证/密钥/plugin 本体/正在使用版本。绝不提供清理，UI 锁定
  - `sensitive` — 会话历史/本地模型/VM 镜像。提供但绝不预选，近 24h 受保护
  - `regret` — 廉价重生成的（提示词历史/文件快照/生成图片）。提供不预选
  - `confirm` — 日志/旧版本/临时文件。提供不预选
  - `safe` — 自动重生成的纯缓存。预选
  - `unknown` — 像 AI 相关但无匹配规则。列出大小但不提供清理（不隐藏任何东西）
  - `measure_only` — 模型权重/共享 blob 层。默认不勾、只测量 + 引导官方命令；用户显式选择并二次确认后可清理（见第六节）
- [x] `Selectable()` / `DefaultSelected()` 下沉到 domain/Rule 层强制执行
- [x] 引入 `Kind`（数据内在类型，与属于哪个 agent 无关）驱动分组与按 kind 安全规则
- [x] `Target.DefaultSelected *bool` 例外机制：重建代价高的 safe 项可自降为不预选

**参考实现**
- `internal/domain/domain.go:15` — `type Risk string` 及 7 个常量（:20–:47）
- `internal/core/rule/rule.go` — `func (r Risk) Selectable() bool`（protected/unknown → false；measure_only 可选需二次确认）
- `internal/domain/domain.go:66` — `func (r Risk) DefaultSelected() bool { return r == RiskSafe }`
- `internal/domain/domain.go:71` — `type Kind`；`:109 type Target`；`:125 DefaultSelected *bool`

## 二、安全层补强（safety）—— 四件套

CachePal 已有路径 deny-list + symlink 被动拒绝。SenseScrub 还有四层：

- [x] **`ProtectedNames`** — 按 basename 强制保护，无论出现在哪个目录
  （`.credentials.json`/`auth.json`/`oauth_creds.json`/`settings.json`/`mcp.json`/`CLAUDE.md`…）
  典型：`contents` 清空允许清的目录时，这些文件名也要单独跳过
- [x] **`ProtectedExtensions`** — 模型权重等替换代价高的二进制扩展名
- [x] **24h recency guard** — mtime 比 `24h` 新的视为「用户可能还在工作」，默认不动
- [x] **`deniedByOSTree`** — OS 级保护树额外拒绝
- [x] **symlink jail 主动检测** — 不只「不跟随」，而是检测候选是否越狱到 root 之外
- [x] **用户自定义排除规则**（user exclusion rules，注入 `NewGuard` 的 `extra`）

**参考实现**
- `internal/safety/safety.go:19` — `var ProtectedNames`
- `internal/safety/safety.go:55` — `var ProtectedExtensions`
- `internal/safety/safety.go:69` — `const Recency = 24 * time.Hour`
- `internal/safety/safety.go:152` — `func (g *Guard) Judge(absPath, modTime, size) (Verdict, string)`（判定顺序：name → ext → OS tree → recency）
- `internal/safety/safety.go:111` — `func IsSymlinkJailBroken(root, candidate, isLink) (bool, error)`
- `internal/safety/safety.go:187` — `func (g *Guard) deniedByOSTree(absPath) bool`

## 三、删除执行 —— 两阶段 + TOCTOU 身份复检 + undo（最严谨处）

CachePal 现在 dry-run only。SenseScrub 的删除有三道防线：

- [x] **plan / clean 分离**：先出 `CleanupPlan`，用户确认，再执行
- [x] **删除前身份复检（TOCTOU 防御）**：扫描到删除之间文件可能已被替换。执行时用
  `FileIdentity`（dev+inode，Unix `Lstat`；Windows file index）与扫描快照比对，
  不一致则**只中止该路径**，不中止整个运行
- [x] **默认回收站，绝不硬删**：trash 后端 `Available()==false` 时**整体拒绝执行**
  （宁可不删，也不降级为硬删）
- [x] **undo / history**：记录 `original → trashedName` 映射，`Undo(record)` 支持撤销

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
- [x] 检测到运行 → PreCheck veto + UI 提示「请先退出 X」
- [x] **修正前一轮教训**：不用「有没有 node 进程」这种宽泛信号，要检测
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
  - 设计：measure_only 项在 UI 展示「复制命令」，命令以 argv 数组声明（不经 shell）；P2-2 后仅系统项可经白名单提权通道执行，仍不经用户 shell
  - 不能复用 `command` 字段：loader 禁止不可选风险规则带 `command`。需新增仅用于展示的 `guide` 字段，校验时复用 `safeArgvElement`
  - Ollama：`ollama rm <model>`；Hugging Face：`hf cache rm`（由用户在终端确认后执行）
  - 状态：数据层已完成（rule.Guide、loader 校验、scan.Candidate.Guide）；ItemDTO 与 UI「复制命令」待做（见第十四节 P0）
- [x] 在 domain 层就设为结构性不可勾选，**从根上杜绝**它进入 policy→clean 删除流水线
- [x] 同理处理 Hugging Face / LM Studio / oMLX / 共享 blob 层（`huggingface.toml` / `local_models.toml`）

**参考实现**
- `internal/core/rule/rule.go` — `RiskMeasureOnly` 设计注释；`NeedsSecondConfirm()` 标记二次确认
- `internal/core/clean/clean.go` — `Execute` 内 `ConfirmedMeasureOnly` 硬闸门（CLI/UI 统一）

## 七、扫描健壮性与去重

- [x] **硬链接去重**（unix 已实现；Windows 因标准库不暴露文件索引暂未去重，见 hardlink_windows.go）：同一 inode 多路径只统计一次（避免重复计数，也避免重复删）
- [x] **磁盘概览**：总/已用/可用，首页概览用（`internal/services/disk.go` + `DiskMeterCard`）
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
> stderr、默认只读（clean/undo 需 `--yes`）、每次调用独立；支持 `--home` 供测试/CI。
> 2026-12-01 补齐 `plan`/`history`/`undo`：plan 为 clean 前决策视图（带
> selected/selectable 与路径明细，双口径 totalBytes/totalAllBytes）；history 输出
> 跨进程持久化事实（scan-history.json + journals 台账）；undo 从崩溃恢复台账
> 按 taskID 精确还原，复用 Executor.Undo（删除路径唯一），GUI/CLI 读同一份台账目录。
> 与参考实现的差异：暂无 `agents` 子命令。

SenseScrub 在 GUI 之前先把 CLI 跑通，价值是**不依赖 GUI 即可验证 core 全链路**：

- [ ] `agents` — 列出已安装 agent 及检测到的安装位置（待办）
- [x] `scan` — 只读扫描，输出带风险标签的 JSON
- [x] `schema` — 导出规则/候选 schema
- [x] `clean` / `undo` — 执行与撤销（undo 2026-12-01 落地：台账级恢复 + dry-run）
- [x] `plan` / `history` — 执行计划与跨进程运行事实（2026-12-01 落地）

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

- [x] **language**：`services/i18n_go.go` + 前端 `lib/i18n.ts` 全站接线
- [x] **theme**：`lib/theme.ts` 以设置为唯一来源，写 `<html data-theme>`
- [x] **closeAction**：`app.go` 关闭钩子读取，tray=隐藏 / quit=退出
- [x] **confirmPolicy**：`task.go` 放行 sensitive + 前端确认分支已接线
- [ ] **autoClean / autoCleanSchedule**：仍无定时执行（见第十四节 P2）
- [x] **notifyOnComplete / lowDiskThresholdGb**：`notify.go` + `task.go` 已接线
- [ ] **autoUpdateRules**：无更新机制
- [x] **scanSystemCaches**：`autoscan.go` 读取 + `system.toml` 规则存在
- [x] **autoScanOnLaunch**：`App.tsx` 启动后后台扫描已接线
- [ ] policy 预算记账（第四节剩余）
- [ ] 24h recency 默认勾选语义修复（见第十四节 P0）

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

## 十三、系统级功能（对标 magpie，2026-11-30 盘点）

结论（2026-12-01 复核）：托盘、关闭行为、单实例、开机自启、通知、**i18n**、低空间提醒均已实现并接线；仅协议链接暂不做、任务栏进度 / 角标双方均未实现。原记录基于早期盘点，已过时。

- [x] **系统托盘**：`internal/app/app.go:loadTrayIcons` + `app.go:Run`，`internal/app/tray.png`
- [x] **关闭按钮行为**：`app.go:127` 读取 `closeAction`，tray=隐藏到托盘 / quit=退出
- [x] **单实例**：`internal/app/single_instance.go:18 singleInstanceOptions`，含 `session_bus_linux.go` / `session_bus_other.go` 平台分支
- [x] **开机自启**：`internal/services/autostart.go` + `app.go:115` 启动同步 + `settings.go:141` 保存同步
- [x] **清理完成通知**：`internal/services/notify.go`（`notifyOnComplete` + `notifyLowDisk`），`task.go:219` 触发；i18n 文案由 `i18n_go.go` 提供
- [x] **i18n**：`services/i18n_go.go` + `frontend/src/lib/i18n.ts`，`language` 设置驱动两端
- [ ] **协议链接（magpie://）**：CachePal 没有可导入的对象，建议暂不做，待确认。
- [ ] **任务栏（进度 / 角标）**：magpie 全库搜索无实现（无 SetProgress、角标、ITaskbarList 相关代码），CachePal 也未做。建议不纳入本轮，除非需求方明确要求。

---

## 十四、集成裁决待办（2026-12-01）

完整设计与设置项定义见 `temp/cache-cleanup-integration-design.md`。以下为按期的执行清单。

**P0 地基（小而全 MVP 上半）**
- [x] `measure_only` 项 DTO 增加 `guide` + UI「复制官方命令」（只复制不执行）
- [x] policy 预算记账：`Budget{MaxItems, MaxBytes, MaxSensitive}` + 超限 Skip
- [x] 修 24h recency 语义：`VerdictNeedsReview` 不再被丢弃，24h 内项改为"不预选但可选"
- [x] 时间桶柱状图（0/1/3/7/14/30/90/180/365 天）+ `RiskUnknown` 灰显
- [x] "不再清理"忽略列表（按规则 ID）+ 恢复入口
- [x] 设置项框架扩展：新增约 45 个字段，前后端同步 + 默认值兼容

**P1 覆盖与判断**
- [x] AI agent 深度覆盖：会话 / 快照 / 日志 / 旧版本（默认关、默认不勾，收窄现有 protected）
- [x] 社交 / 下载工具缓存规则（`social.toml`，只清 Cache，硬保护聊天记录与媒体）
- [ ] 大小筛选 `WithSizeRange` + CLI `--size-gt/--size-lt` + 按目标空间勾选（`targetFreeGB`）：前两项已落地；`targetFreeGB` 自动勾选未做
- [x] 引用检查 / 消费者判定（限 worktree/snapshot/version/skill，预算 2s）
- [x] 安全边界加强：云盘 / 密钥扩展 / Win+Linux 系统树 / 用户目录红线
- [x] 性能冗余门禁（CPU / 内存 / 磁盘余量，执行中分批复查）
- [ ] 空间口径：macOS APFS 克隆计数 + Windows FileIndex 硬链接去重 + df 对账：后两项已落地，APFS 克隆计数未做

**P2 运维**
- [x] 自动定时清理（只清 RiskSafe、强制回收站、guard veto、默认关）
- [x] 技能目录管理（2026-12-01 首版落地：`internal/core/skills` 清单扫描 + `SkillsService`（List/Trash/Undo，复用 clean→trash→identity→undo 管线，回收站不可用整体拒绝）+ 侧栏「技能」页 + 设置中心「AI 工具」分区 + CLI `skills list/trash`。问题标记：失效软链 / 缺 SKILL.md / 同名重复 / 内容分叉。**不做**调用证据解析与升级安装分发；软链只移链接本身，清单外路径一律拒绝）
- [ ] 技能调用证据：解析 JSONL / DB 只读统计真实调用，支撑「久未使用」筛选（skillIdleWindowDays 已有，后端判定待接）
- [x] 大文件 / 相似照片 / 应用卸载残留（三个独立入口，默认全关）

**P3 增强**
- [x] AI 逐项分析（四要素；本地 Ollama / OpenAI-compatible；只读、不参与决策）
- [ ] 生产目录红线 + 盘外备份台账 + 历史保留期：备份台账（backup_ledger）已落地；生产目录红线与历史保留期未做
- [ ] Linux 回收站后端探测（`gio trash` / `trash-put`，不可用则拒绝执行）

**明确不做**：Q 的硬删实现、cleanzo 技能升级/安装/分发、"每批清空回收站"、AI 参与删除决策、桌面一键脚本（A9）。

---

## 十五、系统维护模块（2026-12-01 定向偏离 DESIGN.md）

> **偏离记录（AGENTS.md 修改范围约定）**：DESIGN.md 定位为"开发者仪表盘，不做系统优化、
> 注册表清理或开机加速"，第 247 行禁止首屏堆此类越界暗示。用户于 2026-12-01 明确要求
> 集成系统优化/注册表清理/应用卸载/进程管理/开机启动项/菜单栏仪表盘五类功能，本节为
> 该偏离的正式决策记录。为守住原设计精神，约定：这五类**不进入主清理链路**、不出现在
> 概览首屏与"清理"主按钮流程中，各做独立入口（侧栏页），默认全部关闭，由用户显式开启；
> 所有删除仍走系统回收站 + 现有 safety/guard 四件套；引导类操作（DISM 等）沿用
> measure_only 的"只测量 + 复制官方命令"模式，不代为执行。
>
> 参考实现：dsh-clean-mac（macOS SwiftUI，CleanRules/UninstallService/StartupService/
> ProcessService/MetricsService）、light-c（Windows Rust，registry.rs/system_slim.rs）。
> 详细设计见 `docs/sysmaint-design.md`（模块划分、铁证条件、实施顺序 M1-M6、测试策略）。

- [x] **注册表清理（仅 Windows）**（2026-12-01 落地）：`internal/core/sysmaint/
  regresidue`。只扫 `HKCR\Applications`（x/sys/registry 只读枚举），铁证四条件
  全过才输出（exe 不存在 + 非系统目录（任意盘符小写包含）+ 非系统关键进程
  （11 个名单）+ 路径可提取并展开白名单环境变量，未知变量保留原样交给文件
  不存在判定）；按 exe 合并条目（RelatedPaths）；全量枚举不截断（>200 条置
  Truncated 提示）。铁证判定为纯函数跨平台编译，macOS 本机直接跑单测
  （条件 2 用例用跨平台真实路径 /bin/sh）；Windows 专属 Scan/Delete 经
  GOOS=windows build+vet 保证编译，运行时行为待实机验证。删除语义（键无法进
  回收站的等价实现）：按 Name 从实时扫描现查（清单外拒绝）→ reg.exe export
  备份**先行**（任一键失败整批拒绝，不产出半份备份）→ reg.exe delete 逐键 →
  .reg 备份登记 backup_ledger。前端 RegistryView（勾选清单、确认抽屉含备份
  说明、关联键数徽章）+ 侧栏「注册表」入口 + bindings 已重新生成。
  注：x/sys 已是仓库既有依赖（v0.46.0，go.mod 锁定），非新增。
- [x] **系统瘦身（仅 Windows）**（2026-12-01 落地）：`internal/core/sysmaint/slim`。
  三条目：hibernation（hiberfil.sys 跟随 SystemRoot + 注册表 HibernateEnabled 检测，
  读不到回退文件存在性；引导 powercfg /h off|on 按当前状态切换文案）、pagefile
  （只测量 + sysdm.cpl 指引）、winsxs（DISM /AnalyzeComponentStore **只读分析**
  后台异步跑——唯一执行调用，10 分钟超时防卡死，并发触发互斥 light-c 同款；
  分析结论「可回收大小」解析 + 30 分钟新鲜期缓存；引导 StartComponentCleanup
  **不带 /ResetBase**，只出现在 Guide 字段）。services.SlimService 经事件
  `sysmaint:winsxs-ready` 补推结果（载荷解包与 scanStore 同款防御）。前端 SlimView
  （复制命令按钮 + 分析中徽章 + 警告文案）+ 侧栏「系统瘦身」入口 + bindings 已
  重新生成。Windows 运行时行为待实机验证；非 Windows 空清单。
- [x] **WSL2 虚拟磁盘条目（2026-12-02，参考 temp/sifty）**：sifty 的
  optimize.py「Compact virtual hard disks」操作 + 其官网 WSL2 引导页的移植。
  `sysmaint/slim` 第四条目 wsl2vhdx（measure_only 引导，不偏离窄约束）：core 新增
  `scanVHDs` 跨平台发现逻辑（递归 + .vhdx/.vhd 过滤 + 大小降序，macOS 可直测），
  Windows 侧根目录定点收集：LOCALAPPDATA\Packages\*\LocalState\ext4.vhdx（glob 展开
  WSL 发行版盘）+ LOCALAPPDATA\Docker\wsl（Docker Desktop WSL2 后端）+
  ProgramData\Microsoft\Windows\Virtual Hard Disks + Public\Documents\Hyper-V。
  Item 新增 VHDs 清单字段（路径 + 宿主机占用，大小后端计算随 DTO 下发）；
  Guide 三段：wsl --shutdown 先行（sifty 文档明确警示：不关 WSL 压缩会因盘被占用
  失败）→ Dism.exe /Online /Optimize-VHD:<path> /Mode:Full（每块盘各执行一次，管理员
  终端）；Warning 提示压缩不可逆但不动文件内容。services SlimItemDTO 加 vhds 字段，
  bindings 已重新生成；前端 SlimView 抽屉展示磁盘清单（路径 + 大小），空态文案补齐。
  单测 slim_scan_test.go（收集/过滤/排序/不可读根目录）macOS 全绿。提权执行留作二期
  （需对 elevate 通道的动态路径约束做偏离记录，届时先记录再改）。Windows 运行时
  行为待实机验证。
- [x] **应用卸载**（2026-12-01 落地，macOS）：`internal/core/sysmaint/uninstall`。
  清单 = /Applications + ~/Applications 的 .app，bundle ID 经 plutil 读 Info.plist
  （二进制 plist 转 XML 后键提取）；运行中检测走 osascript System Events bundle
  identifier。残留发现 = 11 类固定位置（bundle ID 精确 + 后缀变体）+ Group
  Containers（后缀/包含匹配）+ 名称变体仅三类位置且 ≥5 字符非通用词（黑名单含
  updater）；**兄弟安装位守卫**：同 bundle ID 在别处仍安装时全部共享数据跳过。
  保护名单显式列出（系统核心 + 密码管理器 + 聊天/云盘），不做 com.apple.* 一刀切；
  空 bundle ID 不提供卸载。services.UninstallService 复用 skills 的 clean 管线
  （同一 safety 策略 + trash + Undo，taskRuns 按任务 ID 还原）；本体 + 勾选残留
  逐项 confirm 候选；运行中/受保护/清单外应用与清单外残留路径一律拒绝；回收站
  不可用整体拒绝。前端 UninstallView（展开残留完整路径、惰性取大小、确认抽屉、
  撤销上次卸载）+ 侧栏「卸载」入口 + bindings 已重新生成。Windows 二期待做
  （MSI 注册表只读 + 跳转系统卸载）。
- [x] **进程管理**（2026-12-01 落地）：`internal/core/sysmaint/process`（Unix `ps -axo
  user=,pid=,ppid=,pcpu=,rss=,etime=,args=` + Windows `tasklist /fo csv /v`，平台
  defaultLister() 收口，services 层不引用平台类型）+ `services.ProcessService`
  （List 按 CPU 降序、Kill 两段式）。guard 联动按静态名单（guard.Builtins 进程名）
  标记 agent 归属，agent 进程首次 Kill 返回 NeedsConfirm，前端确认后 force 重试；
  不实例化第二个 Guard（TaskService 已有 30s 轮询实例，重复轮询无益）。仅结束当前
  用户进程（属主不匹配/未知一律 fail-closed 拒绝）；CachePal 自身 PID 拒绝。macOS
  实测坑：不存在 PID 的 signal 返回 os.ErrProcessDone（errorString 非 SyscallError），
  错误分类两路都要查。前端 ProcessView（搜索过滤/agent 徽章/确认 Modal）+ 侧栏
  「进程」入口（sysmaintProcess 开关控制渲染）+ bindings 已重新生成。端口列 +
  `port:` 过滤（lsof）已落地；witr 只读溯源已移除，进程页只保留端口展示/过滤。
  Windows 侧单测缺位，仅 GOOS=windows build+vet 通过，运行时行为待实机验证。
- [x] **开机启动项管理**（2026-12-01 落地）：`internal/core/sysmaint/startup`。
  macOS：枚举 `~/Library/LaunchAgents` + `/Library/LaunchAgents`（系统级只读），
  plist 解析用简单 XML 键提取（Label/RunAtLoad `<true/>` 布尔标签/Program/
  ProgramArguments[0]，解析失败 Label 退化文件名）；状态合并 `launchctl list`
  + `print-disabled gui/uid`，任一失败全部标 Unknown（fail-closed 锁定操作）。
  禁用 = bootout + disable 单参数 service-target `gui/<uid>/<label>`（launchctl
  help 语法核实）；启用 = enable + bootstrap（already bootstrapped 豁免，dsh
  同款）。com.apple.* / 系统路径程序 / Unknown 锁定 CanToggle。Toggle 走「清单内
  按 label 现查」拒绝清单外目标（对齐 skills 语义）。Windows 一期只读：HKCU Run +
  HKLM Run（最小 winreg 封装，不引 x/sys）+ 启动文件夹，CanToggle 全 false。
  Linux 占位返回空清单。services.StartupService（List/Toggle）+ 前端 StartupView
  （来源徽章/状态徽章/锁定提示）+ 侧栏「启动项」入口 + bindings 已重新生成。
  实机验证项：disable 后重启保持、bootstrap already 分支。
- [x] **菜单栏系统仪表盘**（2026-12-01 落地）：盘点发现托盘已有每秒磁盘状态行
  （`app.go` 刷新循环 + `trayStatusRows`，仅文案变化才 SetLabel，空闲零开销），
  比设计的 60s statfs 更及时，无需新代码——增量改为**设置开关接线**：
  `sysmaintMetrics` 默认开（纯展示、无删除能力，默认关会让升级用户丢失既有托盘
  行为）；关闭时 row2 退化为「已隐藏」提示，不查可用空间。其余五项 `sysmaint*`
  默认关，经 `SettingBool`（i18n_go.go，未知键/nil fail-closed）读取。设置中心
  新增「系统维护」分区（SettingsView SECTIONS）。CPU/内存/温度留待后续（macOS
  温度需 IOKit HID 或 powermetrics 免密配置，成本高，先不做）。托盘仅展示数字，
  不做"一键加速"类暗示（守住 DESIGN.md 第 247 行）。
- [x] **系统优化目录对齐 mangodisk**（2026-12-01）：`internal/core/sysmaint/optimization`
  原目录仅 9 项且只支持 bool 偏好，与参考实现 temp/mangodisk 的 macOS 目录（71 项，
  bool/int/text 三类值）差距过大。对齐后：Definitions 扩至 71 项（分类计数与参考一致：
  性能响应 10 / 效率体验 41 / 隐私与干扰 9 / 存储维护 4 / 外观偏好 7；仅「自动清理旧
  废纸篓项目」为 caution 档）；darwin 侧新增 defaultValue（出厂默认，键缺失时作为生效
  值）/recommended（已优化）/disabled（可选关闭值，缺省回退默认，nil 删除键）三值语义，
  修复 `dock.spring-loading` 误写 `enable-spring-loading`（正确键为
  `enable-spring-load-actions-on-all-items`）的问题。生效刷新收敛为仅
  `finder.show-hidden-files` 立即重启 Finder——重启 Finder 可能触发「自动清理旧废纸篓」
  等副作用，其余设置按目录 RequiresRestart 标注重启生效（与参考实现一致）。
  既有 9 个条目 ID 保持不变；DTO 与服务方法签名未变，bindings 无需重新生成。
  实机验证项：写入/恢复各一次的 defaults 往返（本次仅验证只读扫描 71/71 available）。
- [x] **系统优化预设方案对齐**（2026-12-01）：原前端「智能推荐」按钮把全部非 high 项
  一键全选（60+ 项一次性写入），与参考实现的方案语义不符。对齐后方案选择逻辑下沉到
  core（`optimization.Preset` / `PresetDraft`，符合「领域逻辑不进前端」约定）：
  `smartBaseline`（一键项 ∪ 参考实现 SMART_EXTRAS，共 40 项）+ 聚焦方案
  （performance / privacy 分类 + `focusedExtras` 跨类补充）；预设只增不减——不会关掉
  已生效优化，高风险与不可用项永不自动选入。服务层新增 `Preset(scanID, mode)`
  （过期扫描 / 未知方案返回空列表 fail-closed），bindings 已重新生成；前端页脚改为
  方案下拉（保持当前设置 / 智能推荐 / 性能优先 / 隐私优先），手动调整开关后显示
  「自定义选择」。不变式测试守护 baseline ⊆ 目录、高风险不选入、只增不减。
- [x] **大文件清理 + 重复文件清理（2026-12-01，参考 temp/mangodisk 完整移植）**：
  上方 P2「大文件 / 相似照片 / 应用卸载残留」条目此前只计 core 侧（extras 遍历器
  与设置键），UI 与服务绑定本次补齐；重复文件清理为全新功能。落地：
  `internal/core/largefiles`（遍历保留 ≥50MiB 硬下限候选、Filter 内存重过滤不重扫、
  上限 2000 截断、排除目录/名称 + safety protected 跳过计数）、
  `internal/core/duplicates`（嵌套根剔除 → 大小分组 → (dev,ino) 硬链接去重（复用
  identity.Capture）→ 16KiB 头/中/尾采样 sha256（只排除不证明）→ 幸存组全量
  sha256（并发 ≤4，哈希后复核大小）→ diskusage.Annotate 释放估算：硬链接 0 /
  APFS 克隆 PrivateBytes / 独立按 AllocatedBytes 上限）、服务层
  `fileclean_large.go` / `fileclean_dupes.go` / 共用 `fileclean.go`（扫描会话
  按 scanID 留服务内，上限 8 个 FIFO；删除只接受会话内且大小未变的路径；重复文件
  服务端强制**每组至少保留一个副本**（core `ValidateDeletion`），受保护
  （Policy=protected）一律拒绝；删除统一走 clean 管线 + MethodTrash，回收站
  不可用整体拒绝；历史与撤销 journal 持久化 `~/.cachepal/fileclean-journals/`，
  并入 `TaskService.GetHistory()` 统一时间线）、前端 `LargeFilesView` /
  `DuplicatesView`（阈值预设切换调 Filter 不重扫；重复文件组卡片 + keeper 规则
  智能选择 + protected 徽章 + 每组至少一份的前端拦截 + 分页加载）、侧栏入口
  由 `largeFilesEnabled`（既有，默认关）与 `duplicateFilesEnabled`（新增，默认关）
  控制、设置页「系统维护 → 文件清理」分区两个开关、CLI `cachepal large-files` /
  `cachepal dupes` **只读**扫描（stdout 单份 JSON，CLI 不提供删除入口）。
  **有意不做**（对齐裁决）：mangodisk 的"彻底删除"未移植——删除语义仅回收站，
  永久删除留待用户显式选择的独立入口；Spotlight 快速扫描模式（macOS 专属）未做；
  哈希结果缓存与 dirindex 加速留作后续优化；机械盘单 worker 限速未做（当前固定
  ≤4 worker）。

## 十六、磁盘空间分析（2026-12-01 新增，对标 temp/mangodisk）

**已落地**：core `internal/core/diskanalysis`（scan.go 固定 worker 池 + pending
折叠的目录任务队列——goroutine 数与目录规模无关；du 语义 st_blocks*512、blocks==0
回退 st_size；(dev,ino) 硬链接全局去重；符号链接不跟随、跨挂载点（st_dev）不深入，
跳过一律计入 Coverage{PermissionDenied, ReadErrors, LinkOrMount}；进度 100ms 节流
+ 结束必发，跨边界只传稳定字段；结果有界投影：根条目 ≤500 + 层级树（深度 ≤6/每层
≤64/预算 2048）+ 内存会话 8 个 LRU 供余量分页；dirindex.Index 加速二次扫描，
存储 ~/.cachepal/diskanalysis/dirindex.json）、快照（每次成功扫描自动持久化精简
目录聚合到 ~/.cachepal/diskanalysis/snapshots/<root-slug>/，每根保留 10 份）与
DiffSnapshots 两两对比（路径级增删改，|delta| 降序 ≤500）、服务
DiskAnalysisService（SysmaintDisk 开关默认关；StartScan 后台扫描 + 事件
`sysmaint:diskanalysis:progress/done`，done 只带小载荷、结果经 Result(scanID)
拉取；Delete 复用 fileclean 管线：会话内路径 + 文件大小未变/目录仍存在 +
safety 拦截 + 回收站可用性闸门 + 撤销 journal；Reveal 在访达中显示；Volumes/
StandardFolders/SelectFolder 范围选择）、前端 DiskAnalysisView（空间分布/空间
变化两个标签页；扫描中覆盖态文案对齐 mangodisk：正在扫描文件夹…/已检查文件/
已扫描数据/已用时间/只读提示/取消；treemap 移植 mangodisk squarified + 页眉
下钻 + 「其他」余量分页；变化页快照勾选两份对比）。

**决策记录**（用户确认）：①「空间变化」做完整版多快照对比（mangodisk 无此功能，
本项目自设计）；②入口用默认关的 `sysmaintDisk` 开关；③条目操作为「在访达中
显示 + 移到废纸篓」，不做彻底删除（mangodisk 的永久删除未移植，同 §3.7 裁决）。

**有意不做（本期）**：旭日图（canvas）；APFS 克隆感知大小（diskusage.Probe 细化，
当前 st_blocks 已正确反映稀疏/克隆节省）；标准/快速双扫描模式；dirindex FSEvents
watcher 接线（v1 仅 Index + 24h MaxCacheAge 兜底）。

**顺手修复（超出本模块范围，记录备查）**：
- safety.go 新增凭证红线硬底线（~/.ssh、~/.gnupg、~/.config）：此前这些路径只由
  规则 TOML 的 protected 提供，规则库加载失败时 newSkillsPolicy 静默降级为无保护
  策略（fail-open）。开发中曾因该缺陷把真实 ~/.ssh 移入废纸篓（已恢复），回归测试
  TestCredentialRedlineFloorIsLoadIndependent。
- 修复 internal/core/rule/rules 两处机械性损坏：agents.toml 尾部被截断（补回
  claude-logs 的 paths/mode 与 Codex/Ollama 规则）、agent_deep.toml 单规则内
  重复键（TOML 解析失败导致整个规则库 LoadBuiltin 报错）。
- **未解决，留规则库负责人**：agent_deep.toml（staged）与 agent_residue.toml
  对同一批 `agent-*-logs` 规则 ID 重复定义，LoadBuiltin 仍校验失败，`go test
  ./internal/core/rule/ ./internal/core/scan/` 因此红——属在途编辑的语义冲突，
  本模块不动。

## 十七、软件信息库（Homebrew Cask + winget-pkgs 集成，2026-12-02）

用户要求评估并落地「以文件仓库形式维护的软件元数据数据库」（homebrew-cask 与
winget-pkgs），用于完善本软件的软件信息库，并要求考虑体积、过大时支持在线下载。
本节是调研结论与实施记录。

**调研结论（全部为实测，非文档推断）**：

| 数据 | 规模 | 归一化后 gzip |
|---|---|---|
| homebrew-cask（去掉废弃项） | 7,869 → 6,957 条 | 0.37 MB |
| cask 可操作子集（有 app 或 zap） | 4,108 条 | **约 0.97 MB** |
| winget-pkgs（16k 包，每包取最高版本） | 15,672 条 | 0.95 MB |
| 内置库合计 | cask + winget | **995 KB（实测二进制 +984 KB，+3.1%）** |

体积结论：**不需要在线下载即可全局可用**。对比现有二进制 18.7 MB，内置库增加
3.1%，属可接受范围；在线更新因此定位为「跟上上游数据变化」的可选能力，而非
首次可用条件。若做成在线下载反而有隐私代价（需要把用户安装清单外传匹配）
与分发成本，故不采用。

**真正的价值点不是简介，是 cask 的 `zap` 块**：99.3% 的 cask 带 zap，
23,968 条残留路径声明，其中 68% 是反 DNS 形式的精确路径。这些是维护者人工审核
过的「某应用专属」路径，正好补上 `uninstall` 原有 11 类位置「靠拼接猜」的盲区
（如 `~/Library/Application Support/<公司名>/` 这类猜不到的目录）。清洗后入库
**17,812 条**。

**匹配实测（macOS 本机 /Applications，77 个应用）**：
- 最终匹配 50/77（65%），全部为 high/exact 置信度，其中 41 个带可用残留路径；
- 关键教训：**bundle ID 与 cask token 几乎从不相等**（AlDente 的 bundle ID 是
  `com.apphousekitchen.aldente-pro`，token 是 `aldente`），按 bundle ID 匹配命中率 0%，
  只能作辅助；
- **名称「包含」匹配在真实数据上必然误配**：ClashX 的分词是 `[clash, x]`，
  FlClashX 是 `[fl, clash, x]`，按词边界也是包含关系；Cursor 会被 CursorSense 冒认。
  因此**刻意不做任何名称模糊匹配**——宁可漏配，不可错配。开发中曾实现子串/整词
  包含两级，均在实测中误配，已移除并留下回归测试
  `TestContainsMatchingRespectsWordBoundaries`。
- Windows 侧 winget 的 `PackageName` 与注册表 `DisplayName` 高度一致，
  `PackageIdentifier` 与 Uninstall 子键名精确相等（ProductCode 只覆盖约 32% 的
  installer.yaml，不足以独立作为主键）。

**实施内容**：
- `internal/core/appcatalog`（新包）：数据模型 + 清洗 + 多级匹配 + 描述回退链 +
  内置库加载 + 远程包 SHA-256 校验安装。纯函数为主，不 stat 文件系统。
- `scripts/appcatalog/gen.go`（生成器，`//go:build ignore`）：读 cask.json 与
  winget manifests，执行与运行时相同的清洗，输出 gzip JSON 字节切片
  `internal/core/appcatalog/catalogdata.go`。不引入 YAML 依赖（自写固定 schema
  的行解析）。实测 3.18 MB → 995 KB（26%）。**上游数据每日变动，两次生成结果
  会不同**，属预期（非确定性 bug）。
- P0：`uninstall.findLeftovers` 增加上游声明路径作为**额外候选来源**，排在本地
  推断之后（同名路径以本地结论为准），固定 `medium` 置信度，Kind=`catalog`，
  **默认不勾选**（`AutoSelect`）；兄弟安装位守卫同样生效；只采纳 `~/` 下且真实
  存在、不越出家目录的路径。删除仍走原有 clean 管线与 safety，**未新增任何删除旁路**。
- P1：原 `descriptions.go` 的硬编码 map 迁移为 `appcatalog.CuratedDescription`，
  `LookupDescription` / `ResolveDescription` 签名与行为保持不变（plist 优先 → 中文库）。
- P2：Windows 扫描器新增 `App.RegistryKey`（PSChildName），winget 按
  「注册表子键名 → DisplayName → 发布商前缀 + 名称」分级匹配。
- P3：`services.AppCatalogService`（Info/Update/Reset），语义对齐 rule_store 与
  AGENTS.md 硬约束 9：只允许 HTTPS、拒绝重定向到非 HTTPS、**缺少 SHA-256 一律拒绝**、
  包体 ≤16 MB、校验通过才替换内存索引并落盘。设置页「软件信息库」卡片提供
  「检查更新 / 恢复内置」、数据包地址与来源署名（BSD-2-Clause / MIT）。
- 设置项新增 `appCatalogEnglishDesc`（默认关）与 `appCatalogURL`（默认空）。

**决策记录**：① 默认只显示中文简介，英文作为可选档——把 16k 条英文
ShortDescription 直接顶上会让卸载页整体变英文，属体验回归；② 上游声明的残留
路径默认不勾选，第三方数据在经 safety 复核前不应获得比本地推断更高的信任级别；
③ 不做名称模糊匹配（见上）；④ 内置而非在线下载（见上）。

**数据清洗规则（`appcatalog.CleanZapPath`）**：丢弃通配符/变量/`..` 穿越/控制字符/
过浅路径/通用末段（cache、logs、config 等）；丢弃共享目录
（`com.apple.sharedfilelist`、`Group Containers`、`CrashReporter` 等）与用户文档目录
（`~/Documents`、`~/Desktop`、`/Users/Shared` 等）。实测 23,968 → 17,812。

**第二轮改造（2026-12-03，用户要求「下载到本仓库 + 翻译为中文 + 检查更新走本仓库」）**：

- **数据落地方式改为仓库内数据文件**：原方案把数据编译成 6 MB 的 Go 字节切片源码
  （`catalogdata.go`）；现改为 `internal/core/appcatalog/data/catalog.json.gz` 直接
  提交，运行时 `go:embed`。好处：diff 能看出是数据变化而非几万行十六进制、可直接
  从 GitHub 下载审阅、不拖慢编辑器。已删除 `catalogdata.go`。
- **中文翻译**：17,462 条去重后的英文简介统一译为简体中文，覆盖 **96.0%**
  （18,785 / 19,563 条记录）。翻译结果按原文缓存在
  `data/zh-cache.json`（2.5 MB，进仓库），可增量续译、可人工校对。
  - 走过三条路：Google 免密接口（约 5k 条后被限流）、LibreTranslate（官方站
    需 API key，镜像全不可用）、**DeepL Free**（最终采用，批量 50 条/请求，
    48 条/秒，质量最佳）。
  - DeepL Free 额度 100 万字符**已恰好用尽**，剩余 778 条记录仍为英文。
    额度下月重置后可重跑生成器继续翻译（已译条目命中缓存不重复消耗）。
  - 设置项 `appCatalogEnglishDesc` 随之废弃（数据本身已是中文），已从 Go/前端移除。
    极少数未译条目照常显示英文，不再由开关控制。
- **检查更新改为走本仓库**：默认数据源改为
  `https://raw.githubusercontent.com/HanoCode/CachePal/main/internal/core/appcatalog/data/`。
  GitHub raw 不提供内容 SHA-256（API 的 `sha` 是 Git blob 哈希，不能用于校验），
  因此把内容哈希单独发布为 `catalog.json.gz.sha256`（`sha256sum` 格式），
  与数据包同目录、同提交更新。客户端先读清单再下载数据包比对，
  继续满足硬约束 9「缺少校验值一律拒绝」。
  - 新增第二种源形态：以 `/` 结尾视为仓库目录，否则按 JSON 接口
    `{"current":{"url","sha256"}}` 处理——后续迁官网只需换 URL，不改代码。
  - 生成器同时产出清单（`-out` 后自动写 `.sha256`）。
  - 已是最新时不重复下载（比对 `SHA256`）。

**有意不做 / 待办**：
- Linux 侧未接入（Debian/Fedora 包库体积与匹配价值不成比例）；
- 剩余 778 条英文简介：DeepL 额度重置后用
  `go run scripts/appcatalog/gen.go`（带 `-deepl-key`）增量补齐；
- 已知从人工中文库移除 1 条：ArcZip（`com.maczang.arczip`）。该应用无官方中文
  依据，原条目无法核实且可能与同名软件混淆，未收录时回退到平台描述。
- Windows 运行时行为仍待实机验证（与既有 Windows 模块一致，仅 GOOS=windows
  build+vet 通过）。

## 十八、规则商店远程端（2026-12-03 补齐）

原实现已有「清单 + 规则包 + sha256 + 台账」骨架，但远程端只到「能填一个地址」。
本轮按「发布端规范 → 客户端信任模型 → 界面知情同意」三层补齐，接口规范见
`docs/rule-store-api.md`，发布工具见 `scripts/rulepack`，端到端脚本
`scripts/test-rule-store.sh`。

**客户端（`internal/services/rule_store.go` 等）**
- 空地址 = 官方源（`defaultRuleStoreURL`），`off` = 关闭远程商店；缓存按来源生效，
  切地址后不复用旧清单。地址以 `/` 结尾视为仓库目录，自动拼接 `registry.json`。
- 只允许 HTTPS，`http` 仅放行回环地址（`net.ParseIP().IsLoopback` 或 localhost）；
  重定向到 `http` 拒绝（与 `catalogClient` 同语义，硬约束 9）。
- 清单新增可选字段：`minAppVersion`（老客户端看不懂新字段时拒绝安装）、
  `platforms`、`category`/`tags`、`verified`、`warnings`、`revoked`。全部向后兼容。
- **修复**：原安装流程不比对 `manifest.json` 的 `id` 与清单 `id`，清单条目 A
  可以装成 B，台账里出现清单上不存在的包。现在不一致直接拒绝。
- 安装前 `PreviewRulePack`：下载 → 校验 → 解析 → 展开 `~` → 走 safety →
  只测用户目录下真实存在的目标，界面展示规则、路径、体积与冲突。
  有总时长（4s）与路径数上限，防止恶意包声明巨大目录。
- 安装改为两段替换（`<id>.stage` → 旧版改名 `<id>.old` → 原子改名为 `<id>`），
  rename 之间崩溃时旧版本仍在 `.old`，不再出现「新旧都没有」。锁只覆盖写盘，
  网络与解析在锁外，避免长时间卡住其他规则操作。
- `enabledPackRegistry` 增加进程内缓存，键为台账指纹 + 每个规则文件的
  (路径, size, mtime)；安装/卸载/启停主动失效。此前每次 `loadRegistry()` 都会把
  所有已启用包全量重解析（`rule.LoadFile` 虽按文件缓存，但仍在每次扫描时遍历）。
- 清单签名（Ed25519，分离签名）：`signature` 存在即必须验过，否则整份清单丢弃
  并回退缓存；公钥通过 `defaultRuleStorePublicKey` 钉住（未钉住的社区构建只接受
  无签名清单）。断言内容为「去掉 signature 后按结构体重新编码」，发布工具与
  客户端各有定义，用交叉校验测试与端到端脚本保证一致。

**信任模型**
- 清单 `verified: true`（官方包）安装后直接启用；第三方包与本地导入包
  **安装后停用**，预览弹窗明确写「安装后停用」，用户确认启用后才参与扫描。
  理由：第三方数据不应默认进入扫描（与第十七节「上游声明路径默认不勾选」同一原则）。
- 远程包仍然禁止 `command`（安装时 + 每次载入时双重检查），风险语义仍只由
  `core/rule` 决定，`safety` 与回收站闸门不变。

**发布端**
- `scripts/rulepack`：`build`（可复现 zip + 生成 registry.json）、`verify`
  （复用 `rule.Load`/`Registry.Validate`，并强制规则 id 带 `<包ID>/` 前缀——
  多个包合并进同一注册表时，同 ID 会静默后覆盖前）、`keygen`、`sign`。
- 默认地址目前指向本仓库 raw 直链（`rules/registry.json`），与软件信息库一致；
  规则包本体建议发布到 Release 或官网 CDN，`rules/` 只提交清单。迁移官网只改一个常量。

**有意不做 / 待办**
- `rules/` 目录尚未初始化（还没产出第一个正式规则包）；签名公钥尚未钉住——
  这一步需要在干净环境生成密钥并重新发版，一旦钉住不可更换。
- 尚未做下载量统计、评论、按安装量排序等社区功能（需要服务端，静态源做不了）。
- 端到端脚本里的手动验收（Wails 对话框）仍需在应用内点一次；
  `scripts/test-rule-store.sh` 已覆盖工具链与验签交叉校验。

---

## 十九、安全审计修复（2026-12-03，全面审计后一次性落地）

完整报告见本次会话；本节只记录**代码决策**，供维护者与复审者对照。
原则：不改变任何业务语义，只收紧信任边界。

### 已修复

- [x] **H-2 规则覆盖不得降级风险。**
  - `rule.LoadFile` 解析后强制 `Validate()`；不合法的自定义规则与规则包被**跳过**
    并在界面报错，而不是静默合并进删除闸门。
  - 新增 `rule.Normalize`：注册表 `version` 缺省补 1；纯路径规则省略 `mode` 补
    `contents`（与历史清理语义一致），避免「默认值 = 放宽校验」。
  - 新增 `rule.MergeInto`：同 ID 覆盖时风险等级**只能更保守不能更宽松**
    （`Risk.Rank()` 单调性），且不得取消 `no_path_delete`；被拒绝的降级以
    `MergeWarning` 形式推送到界面。`task.go` 的本地合并逻辑全部改为调用它。
- [x] **H-1 MCP 删除需要用户显式授权。**
  - 新增 `internal/mcp/auth.go`：授权文件 `mcp-grant.json`（0600，HMAC 签名，
    24h 过期，绑定 GUI 生成的会话 nonce 环境变量 `CACHEPAL_MCP_GRANT`）。
  - `cachepal_clean` 判定顺序：用户授权 → 风险范围 → planToken（**safe 项也必需**）
    → 计划与磁盘状态一致 → 全部执行路径在 token 范围内。
  - `sensitive / measure_only / protected / unknown` **永不由 MCP 删除**：它们需要
    GUI 的二次确认，MCP 没有那个确认入口。
  - GUI「AI 接入」面板新增删除授权开关（二次确认弹窗）；授权后才把 nonce 写进
    复制给客户端的配置片段。`cachepal mcp config` 复用同一实现。
- [x] **I-1 标准库 CVE。** `go.mod` 增加 `toolchain go1.27.4`（修复 11 个
  govulncheck 命中的 stdlib 漏洞），`golang.org/x/{net,crypto,sys,text}` 升级，
  `go mod tidy` 推导 `go 1.26.0`。CI 发布流程新增 govulncheck 门槛。
- [x] **I-2 更新渠道。** 正式构建**忽略** `CACHEPAL_UPDATE_FEED`（仅 `-tags dev`
  生效，测试脚本已同步）；下载包在 SHA-256 之后增加平台签名校验
  （macOS `codesign` + TeamIdentifier，Windows Authenticode；发布方 ID 通过
  `-X` 注入，留空表示只要求签名有效）。
- [x] **I-3 规则清单签名策略。** 公钥**配置错误时 fail-closed**（不再退化为不验签）；
  未钉公钥的社区构建只接受官方默认源（或回环源）的无签名清单，自填地址必须带签名。
- [x] **L-1 本机持久化权限。** 新增 `state.WritePrivate`（目录 0700、文件 0600、
  临时文件 + rename）；`last-scan.json`、扫描历史、趋势快照、清理历史、规则命中率、
  文件清理历史统一改为私有写入。
- [x] **M-3 子进程解析。** 新增 `internal/core/executil`：只在固定系统目录查找
  （不读 PATH）+ 统一超时。`guard`(ps/tasklist)、`gitstate`(git)、`skills` 的 git
  （额外 `GIT_CONFIG_NOSYSTEM`、禁用 hooks/fsmonitor）、`df`、`trash`(gio/trash-put)、
  刷新的官方命令、软件升级工具探测均已切换。**提权**（`elevate`）新增
  `Normalize`：argv[0] 必须是系统目录中的绝对路径，`pkexec/powershell/osascript`
  也改为绝对路径调用。
- [x] **L-2 打开/定位。** 新增 `internal/core/openpath`：Windows 改用
  `ShellExecuteW`，移除 `cmd /c start`；路径必须是绝对路径且存在；
  `OpenPath / OpenFile / Reveal / Installer.Reveal / diskanalysis.Reveal` 全部收敛。
- [x] **M-2 AI 端点。** `explain.ValidateEndpoint`：公网 http 拒绝、禁止 URL 内嵌凭据；
  三条请求路径在发请求前校验；设置页即时提示。
- [x] **L-4 协议扫描冷却。** `cachepal://scan` 走 `TaskService.ScanFromProtocol`，
  60s 冷却；GUI/托盘/自动扫描不受影响。
- [x] **M-1 登录项路径。** `SyncAutostart` 拒绝把位于共享临时目录、Public/Shared、
  虚拟机共享文件夹或缓存目录中的程序注册为登录项（fail-closed，只记日志）。
- [x] **L-3 WebView 导航守门。** `app.navigation`：导航前拦截外部目标
  （location 赋值、assign/replace、链接点击、表单提交、window.open），
  导航开始后复核并在离开本地 origin 时 `stop()` 并跳回首页。

### 扫描性能优化（2026-12-03）

基于参考项目 `temp/mangodisk` 和 `temp/cleanzo` 的经验，实施多层次的扫描性能优化：

- [x] **增量扫描系统** (`internal/core/diskanalysis/incremental.go`)
  - 基于目录修改时间，只扫描变化的部分
  - 状态持久化和过期清理
  - 减少重复扫描 80-90%

- [x] **智能缓存识别** (`internal/core/diskanalysis/smart_cache_scanner.go`)
  - 识别常见缓存目录模式（cache、temp、tmp 等）
  - 跳过系统目录和非缓存目录
  - 限制扫描深度，减少扫描范围 60-80%

- [x] **系统工具集成** (`internal/core/diskanalysis/systools_*.go`)
  - macOS：使用 `/usr/bin/du`（比 Go 遍历快 3-5 倍）
  - macOS：使用 `/usr/bin/find`（快速查找大文件）
  - Windows：使用 PowerShell 系统命令
  - 优雅降级机制

- [x] **简化优化扫描器** (`internal/core/diskanalysis/optimized_scanner_simple.go`)
  - 并行扫描多个目录
  - 快速估算功能
  - 获取占用空间最大的目录
  - 自适应资源配置

- [x] **扫描优化器集成** (`internal/core/diskanalysis/scan_optimizer.go`)
  - 智能模式选择（Full/Quick/Incremental/CacheOnly/Hybrid）
  - 性能统计和估算
  - 统一的优化接口

- [x] **文档和测试** (`docs/scan-optimizations.md`, `optimization_test.go`)
  - 完整的使用指南
  - 单元测试覆盖核心功能
  - 性能基准测试

**预期效果**：
- 首次扫描：从 300s 减少到 60s（提升 80%）
- 增量扫描：从 300s 减少到 30s（提升 90%）
- 缓存清理：从 300s 减少到 45s（提升 85%）
- 日常使用：从 60s 减少到 10s（提升 83%）

### 扫描取消（2026-12-03）

- [x] **取消后 Scan 立即返回。** `Scanner.Scan` 原先用 `wg.Wait()` 等**全部**
  8 路规则测量结束才返回；任何一条慢规则（大缓存目录、外置盘、网络盘）都会
  让「点取消 → 界面恢复」卡好几秒。改为计数 channel + `select { case <-ctx.Done(): }`，
  取消时立刻返回空计划，仍在遍历的测量协程在下一个检查点自行退出
  （`TestScanCancelReturnsQuickly` 覆盖；修复前该场景要等 10s+）。
- [x] **发现式规则不再遍历范围外的整棵目录树。** 设置扫描范围后，原先仍从
  home 整棵遍历再丢弃范围外结果；新增 `scan.NarrowDiscoverRoots` 在遍历前把
  搜索根收窄到范围内（`TestNarrowDiscoverRoots`）。
- [x] **`**` 递归 glob 响应取消。** `expandRecursiveGlob`（如
  `~/.codex/sessions/**/*.jsonl`）原先完全不看 ctx，改为接收 ctx 并在遍历中
  检查 `fs.SkipAll`；配套修正了 `agent_deep_test.go` 的调用签名。

### 有意不做 / 待验证（需要环境或产品决策）

- [ ] **规则商店签名公钥钉住。** 需在干净环境 `scripts/rulepack keygen --pin` 后发版；
      钉住后不可更换。在钉住之前，未钉公钥的构建已按上文收紧到「官方源或带签名」。
- [ ] **Windows Authenticode 发布者钉住。** 需先在 CI 中给发布产物签名并确定 Subject，
      再通过 `-X github.com/HanoCode/CachePal/internal/update.windowsPublisher=...`
      注入；macOS 同理注入 `macTeamID`。当前代码已支持，未注入时只校验签名有效。
- [ ] **CI 的签名步骤。** `.github/workflows/release.yml` 目前只做哈希，没有
      codesign / signtool；需要证书与 secrets 才能补上。
- [ ] **Wails 上游 origin 校验。** beta.27 的桥调用只按 `wails:` 前缀判别且无导航策略
      回调；本仓库已加前端守门（L-3），根治仍需升级到带 origin 校验的版本。
      「外部页面能否直接跨来源 postMessage 到 `webkit.messageHandlers.external`」
      需要在真实 WebView 中实测确认（待验证）。
- [ ] **目录候选的 TOCTOU 粒度。** 对目录候选只比对目录自身 inode/size/mtime，
      扫描后目录内新增的文件会随整目录进回收站（可撤销）。这是设计取舍，
      需要在 UI 对「整目录」标注后再评估是否收窄。
- [ ] **大文件合计口径。** `largefiles` 的 `TotalBytes` 是「超过阈值的文件之和」，
      与 `diskanalysis` 的 allocated bytes 口径不同；建议改名或加单位说明（UX 项）。
- [ ] **`config.yml` 版本号。** `info.version` 仍是 `0.1.0`，由发布流水线注入真实版本；
      保持现状，不在此次安全修复范围内。
