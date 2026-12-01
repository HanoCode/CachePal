# 系统维护模块设计（系统优化 / 注册表 / 卸载 / 进程 / 启动项 / 仪表盘）

生成时间：2026-12-01　状态：**设计稿，未实施**
对应立项：todo.md 第十五节（对 DESIGN.md 定位的**定向偏离**，偏离原因与约束记录在 todo.md，此处不再重复）

配套参考仓库（temp/，只读，不参与构建）：

- **dsh-clean-mac** — macOS / SwiftUI，对标 CleanMyMac。安全模型与本项目同源
  （SafeTrasher → PathGuard → 废纸篓 → 操作日志），为卸载、进程、启动项、
  仪表盘四个模块的主要参考。
- **light-c** — Windows / Tauri + Rust。为注册表清理、系统瘦身两个模块的主要参考。

---

## 1. 目标与边界

**目标**：把五类系统维护能力装进 CachePal，同时不破坏"开发者仪表盘"的信任模型。

**四条硬约束**（对应 todo.md 第十五节偏离记录）：

1. **不进主链路**：五类功能不出现在概览首屏、主清理按钮流程与 `scan → clean`
   流水线中，各做独立侧栏入口；侧栏顺序排在"技能"之后。
2. **默认全关**：每个模块由独立设置项开关（`sysmaintRegistry` / `sysmaintSlim` /
   `sysmaintUninstall` / `sysmaintProcess` / `sysmaintMetrics`），默认 false，
   关闭时对应服务方法返回未启用错误、侧栏不渲染入口。
3. **删除路径唯一**：模块内的一切删除（应用本体、残留、启动项 plist、注册表键）
   一律经回收站（`internal/core/trash`），复用 `safety` 拦截与 backup_ledger；
   回收站不可用时整体拒绝执行。Windows 注册表删除以 `reg.exe export` 备份 +
   删除组合等价实现（注册表键无法进回收站，见 §3）。
4. **能引导的不代跑**：DISM、powercfg、powermetrics 等系统命令一律
   measure_only 语义——只测量，界面给"复制官方命令"，绝不代为执行。

**不做**：一键加速 / 系统评分 / "已优化"对勾（DESIGN.md 第 247 行仍然生效）；
系统级目录（/System、/Library(系统级)、HKLM 等）的一切写操作；他人进程的结束。

---

## 2. 模块总览与参考映射

| 模块 | 参考实现（源码位置） | 平台 | 新增 Go 包 | 主要复用 |
| --- | --- | --- | --- | --- |
| 菜单栏仪表盘 | dsh `MetricsService.swift`（CPU 用 host_processor_info 差分、内存 host_statistics64；**第一版只做磁盘**） | macOS 优先 | 无（扩展 tray） | `services/disk.go` |
| 进程管理 | dsh `ProcessService.swift`（`ps -axo pid=,ppid=,pcpu=,rss=,etime=,args=` + lsof 端口） | macOS + Windows + Linux | `internal/core/sysmaint/process` | `guard/agent.go` 进程名单 |
| 开机启动项 | dsh `StartupService.swift`（枚举 LaunchAgents plist + `launchctl list` / `print-disabled`） | macOS 起步 | `internal/core/sysmaint/startup` | `internal/autostart` |
| 应用卸载 | dsh `UninstallService.swift`（bundle ID 精确匹配 + 12 类残留位置 + 兄弟安装位守卫） | macOS 起步 | `internal/core/sysmaint/uninstall` | `core/trash`、确认抽屉 |
| 注册表清理 | light-c `scanner/registry.rs` + `registry_scoring.rs`（铁证条件 + reg.exe export 备份） | 仅 Windows | `internal/core/sysmaint/regresidue` | backup_ledger、`safety` |
| 系统瘦身 | light-c `system_slim/mod.rs`（DISM 后台分析 + 事件推送 + 引导执行） | 仅 Windows | `internal/core/sysmaint/slim` | `measure_only` Guide 语义 |

---

## 3. 各模块详细设计

### 3.1 菜单栏系统仪表盘

**参考**：dsh `MetricsService.swift` 的轻量哲学——零轮询、低开销。dsh 实测常驻
CPU ≈ 0%、内存约 50MB；其 CPU 采样用 `host_processor_info` **差分**（不阻塞采样窗），
内存用 `host_statistics64`，温度走 IOKit HID（免 root，但比 CPU die 低 15-30°C）。

**第一版范围**（决策：温度与 CPU 留待后续，成本/收益低）：

- 托盘菜单顶部展示**磁盘可用空间**：仅 60s 一次 `statfs`（复用 `services/disk.go`
  的现有实现），无常驻线程；菜单打开时即时刷新一次。
- 托盘 tooltip 与菜单项文案由 i18n 提供（`services/i18n_go.go` 同款机制）。
- 仅展示数字与告警（可用空间低于现有 lowDisk 阈值时标色），**不做任何"优化"暗示**。

**后续可选**（不在本期）：
- CPU/内存：Go 侧用 `host_statistics64`（cgo 或 gopsutil 二选一，倾向 gopsutil
  纯 Go、有回退）。dsh 的差分算法可直接对照。
- 温度：dsh 依赖 IOKit HID（CHIDTemp C 桥）或 powermetrics 免密 sudoers 配置——
  两者都是重依赖，且读数有歧义（主板传感器 ≠ CPU die），不做。

**验收**：托盘 60s 刷新一次磁盘余量；打开菜单即时刷新；设置 `sysmaintMetrics`
关闭后不展示。

### 3.2 进程管理

**参考**：dsh `ProcessService.swift`。全部信息来自 `ps` / `lsof`，无需 root；
杀他人进程时失败要干净（EPERM 不崩）。

**数据模型**（对齐 dsh `RunningProcess`）：

```go
// internal/core/sysmaint/process/process.go
type Info struct {
    PID       int32
    PPID      int32
    CPU       float64  // ps pcpu 原样
    RSS       int64    // ps rss (KB) * 1024
    StartTime string   // ps etime 原样（如 "3-02:11:45"）
    Command   string   // 完整 args，供"如何启动"展示
    Ports     []int    // lsof -nP -iTCP -sTCP:LISTEN 按进程聚合，惰性查询
}

// Name() = Command 第一个 token 的 basename —— 与 dsh 一致
```

**服务**（`internal/services/process.go`，`ProcessService`）：

- `List(filter string) ProcessListDTO` — `ps -axo pid=,ppid=,pcpu=,rss=,etime=,args=`
  （Windows 用 `tasklist /fo csv /v` + `wmic` 等价字段；解析失败的字段留空，不整行丢弃）。
  filter 支持名称 / PID / 端口三种前缀（`name:`、`pid:`、`port:`），与 dsh 交互一致。
- `Kill(pid int32) KillResultDTO` — **仅允许当前用户进程**：ps 输出里带 `user=`
  列比对 `os.Getuid()`/`os.Getlogin()`（Windows 比对 `tasklist` 的会话名）；
  非当前用户直接拒绝，不尝试。`SIGTERM` 先行，Windows 用 `taskkill /PID`。
- **guard 联动**：Kill 前查 `guard.AgentState`——目标进程名命中某个 agent 的
  `Processes` 名单且该 agent 的规则正被清理流程依赖（`guard` LastStatus 为
  running）时，返回阻断并给出 agent 名称，需 `force=true` 且二次确认才放行。
  这是把既有 veto 语义扩展到进程模块，不是新造判断。

**风险语义**：进程结束不是删除，不进回收站；阻断理由与 agent 名必须展示在
确认弹层中（explain 风格文案）。

**验收**：列出/过滤/结束当前用户进程三步可用；结束 agent 进程时能看到阻断与
解释；他人进程（如 root 的 launchd）直接拒绝。

### 3.3 开机启动项管理

**参考**：dsh `StartupService.swift`。

**macOS**（`internal/core/sysmaint/startup/darwin.go`）：

- 枚举 `~/Library/LaunchAgents/*.plist`（**仅用户级**，不碰 /Library/LaunchDaemons）。
  解析 Label、RunAtLoad、Program / ProgramArguments[0]、plist 路径。
- 状态合并：`launchctl list`（loaded 集）+ `launchctl print-disabled gui/$(uid)`
  （disabled 集），两者都失败时该项标 `unknown` 并禁用操作按钮（fail-closed）。
- `Disable(path)` / `Enable(path)`：持久化走 `launchctl disable/enable gui/$(uid) <label>`；
  **不删除 plist、不 unload**——禁用只改 launchd 的 disabled db，重启后保持，
  与 dsh 行为一致。
- 硬保护：plist 的 Program 指向系统路径（/System、/usr/sbin 等）或 label 带
  `com.apple.` 前缀的项**只读展示**，禁用按钮禁用（对齐 dsh ProtectionList 精神，
  复用 `core/safety` 的 deny 思路）。

**Windows**（`startup_windows.go`）：第一版**只读**——列出 `HKCU\...\Run`、
`HKLM\...\Run`、启动文件夹三处的项（名称、命令、来源）。HKLM 项标记"系统级，
需管理员，CachePal 不修改"。本项目 `internal/autostart` 已有 HKCU Run 读写经验
（写自身 tray 项），第三方项的删除留待二期。

**Linux**：暂不做（XDG autostart 可作为二期，priority 低）。

**验收**：macOS 能列出/禁用/启用用户级启动项且重启后保持；com.apple 项只读；
Windows 只读列出三处来源。

### 3.4 应用卸载

**参考**：dsh `UninstallService.swift`（译自 Mole 的 uninstall 思路）。

**清单扫描**（`internal/core/sysmaint/uninstall/darwin.go`）：

- 扫描 `/Applications` 与 `~/Applications` 的 `.app`，读 bundle ID、版本、大小
  （SizeWalker 同款按需统计）、上次使用时间（Spotlight `kMDItemLastUsedDate`，
  查询失败留空——与 dsh 一致，不阻塞）。
- `ProtectionList` 等价硬保护：系统应用、聊天 / 密码 / 云盘类 bundle ID 前缀
  不出现在可卸载清单（保护名单独立于缓存侧的 protected 路径，单独维护在
  `sysmaint/uninstall/protected.go`，可测试注入）。

**残留发现**（bundle ID 精确匹配优先 + 保守名称变体）：

- 12 类候选位置（直接对齐 dsh `candidatePairs`）：HTTPStorages、Cookies、
  Application Scripts、Containers、Saved Application State、Preferences（.plist）、
  LaunchAgents（.plist）、Application Support、Caches、Logs、WebKit，
  外加名称变体（原名、去空格；仅当名称 ≥5 字符且非通用词时启用变体）。
- **兄弟安装位守卫**（dsh 同款）：同一 bundle ID 在另一个存活安装位仍存在时，
  跳过共享数据目录，避免误删正在使用的另一份安装。
- 命中的每一条残留都展示完整路径与大小，可单独取消勾选——沿用主界面
  "可下钻到路径"的信任模型。

**卸载流程**：App 本体 + 残留构成一张确认清单（复用现有清单确认抽屉组件），
用户勾选后逐项进**回收站**；任何一项 Trash 失败 → 整批中止（fail-closed，
与主清理语义一致），已完成项留在回收站可撤销（复用 clean_journal 记录）。

**Windows**：二期。需对接 MSI 注册表卸载入口（`HKLM\...\Uninstall` 只读列出 +
跳转系统"应用和功能"），不做静默卸载。

**验收**：清单含本体+残留且可逐项取消；系统应用不可卸载；同 bundle ID 双安装
时共享数据被跳过；删除全部经回收站且可撤销。

### 3.5 注册表清理（仅 Windows）

**参考**：light-c `scanner/registry.rs` + `registry_scoring.rs`。light-c 的安全
声明值得原文照录进 Go 实现的包注释：

1. 只读扫描：扫描阶段绝不修改任何注册表键值；
2. 铁证条件：关联 exe 不存在 + 非系统路径 + 非系统进程，**三项全部满足**才输出；
3. 范围收敛：只扫 `HKCR\Applications`（文件关联残留），不碰系统关键区域；
4. 真实备份：删除前 `reg.exe export` 生成可恢复的 .reg 文件；
5. 用户确认：所有删除需明确勾选。

**铁证条件**（`regresidue/verdict.go`，四条全过才列为候选）：

1. `shell\open\command` 中能提取出 exe 路径（`PathResolver`：引号剥离、
   `%SystemRoot%` 等环境变量展开——light-c 用正则替换，Go 侧 `os.ExpandEnv`
   语义等价但注意注册表用的变量集，按 light-c 的白名单展开）；
2. exe 在磁盘上**不存在**（存在 = 程序可能仍在使用）；
3. 路径不在系统目录（`\windows\system32` / `\syswow64` / `\system\` / `\winsxs` /
   `\servicing` / `\assembly`，小写包含匹配）；
4. 文件名不是系统关键进程（rundll32.exe / svchost.exe 等，名单独立常量）。

任何不确定一律返回 false（light-c 原则：安全优先）。

**性能细节**（light-c 实测经验，直接采纳）：

- `PathCache`：路径存在性查询带大小写不敏感缓存（Windows 路径统一小写做 key），
  避免同一 exe 的重复文件系统调用；
- 按 exe 路径索引合并条目：同一 exe 的多个应用键合并为一条，备份与删除覆盖
  全部关联键；
- **全量枚举不中途截断**（light-c 明确修过旧版"扫到 100 条静默 break"的缺陷）；
  超 200 条时置 `truncated=true`，前端提示"清理后重新扫描可继续发现"。

**备份与删除**：`reg.exe export <key> <backup.reg>` 先行，备份文件经
backup_ledger 登记（含恢复指引：双击导入）；随后逐键 `reg.exe delete`。
注册表键本身无法进回收站——这是对硬约束 3 的等价实现，**备份先于任何删除
成功是前置条件**（备份失败 → 整批拒绝，fail-closed）。

**扫描/删除用 `golang.org/x/sys/windows/registry`**（新依赖，locked 版本，
不用 `latest`——硬约束 8）。 refusal：非 Windows 平台整个包以 build tag 排除。

**验收**：只读扫描不写注册表；铁证四条单测覆盖（含环境变量展开、系统目录
误判用例）；备份失败不删任何键；.reg 文件可实际导入恢复。

### 3.6 系统瘦身（仅 Windows）

**参考**：light-c `system_slim/mod.rs`。全部条目 = 测量 + 状态 + 警告 + 引导动作，
**无一项由 CachePal 直接执行**（硬约束 4 的完整体现）。

条目模型（对齐 light-c `SlimItemStatus`）：

```go
type SlimItem struct {
    ID          string // hibernation / winsxs-cleanup / pagefile
    Name        string
    Description string
    Warning     string
    Size        int64
    Actionable  bool
    ActionText  string // "复制命令"
    Guide       string // 官方命令原文，走 measure_only 的 guide 语义
    Analyzing   bool   // DISM 后台分析中
}
```

- **休眠文件**：测量 `C:\hiberfil.sys`（存在性与大小；读不到内容不算失败），
  引导 `powercfg /h off`（复制命令，不代跑）。警告文案包含"关闭后无法使用
  Windows 快速启动"。
- **WinSxS 组件清理**：DISM 分析动辄几十秒到几分钟——照搬 light-c 的**异步模式**：
  首屏标 `Analyzing=true` 立即返回，`Dism.exe /online /Cleanup-Image /AnalyzeComponentStore`
  在后台跑，完成后经 Wails 事件（项目已有事件机制）推送 `sysmaint:winsxs-ready`；
  分析结论展示"可回收大小估计"，执行引导复制
  `/StartComponentCleanup`（**不带 /ResetBase**——light-c 未带，我们也不带，
  /ResetBase 不可逆且会阻止更新卸载）。
- **虚拟内存 / 页面文件**：只测量 pagefile.sys 大小，给控制面板跳转指引，
  不做迁移。

**验收**：三个条目测量/展示正确；DISM 分析不阻塞界面且事件能送达；所有动作
均为"复制命令"，全库搜索无 `exec.Command("Dism")` 等执行调用。

---

## 4. 通用架构约定

**目录结构**：

```
internal/core/sysmaint/          # 各模块核心逻辑（进程/启动项/卸载/注册表/瘦身）
  process/  startup/  uninstall/  regresidue/  slim/
internal/services/               # 每模块一个 XxxService（Wails 导出）
  process.go  startup.go  uninstall.go  sysmaint_registry.go  sysmaint_slim.go
```

- core 层只做发现与判定（含平台 build tag 文件），不 import services；
- services 层只做设置开关检查、参数校验、DTO 组装（对齐硬约束 5）；
- 所有平台差异用 `//go:build` 分文件（`_darwin.go` / `_windows.go` / `_other.go`），
  不运行时判断；涉及 Windows 的包交付前跑 `GOOS=windows go vet ./internal/...`；
- 每个发现器用 Env 注入模式（参照 `guard.Env`、`skills` 的清单注入）以便单测；
- i18n：用户可见文案全部走 `services/i18n_go.go` + `frontend/src/lib/i18n.ts`；
- 新导出方法落地后跑 `wails3 generate bindings`（硬约束 7）。

**设置项**（扩展 settings.go 既有框架，见 todo.md 十四节"设置项框架扩展"）：
`sysmaintMetrics` / `sysmaintProcess` / `sysmaintStartup` / `sysmaintUninstall` /
`sysmaintRegistry` / `sysmaintSlim`，全部默认 false；设置中心新增"系统维护"分区
集中摆放并说明风险。

**前端**：侧栏新增"系统维护"组（在"技能"之后），五个入口各自独立页；关闭开关时
入口隐藏。页面遵守 design-baseline：风险颜色只在徽章与确认层、横向条列表、
无环形图、确认按钮 destructive 描边。

**测试策略**：

- macOS 可实测：进程 / 启动项 / 卸载三项全流程 + 仪表盘；
- Windows 侧：单测注入 Env（伪造注册表读取、伪造 ps 输出）+ `GOOS=windows go vet`；
  注册表与瘦身涉及实机行为，**标注"待实机验证"**（与在线更新同款标注），
  交付说明中明确写出未跑的检查（AGENTS.md 检查约定）。

---

## 5. 实施顺序与工作量

| 阶段 | 内容 | 量级 | 依赖 |
| --- | --- | --- | --- |
| M1 | 菜单栏仪表盘（磁盘余量） + 设置项框架扩展 | 小 | 无 |
| M2 | 进程管理（List/Kill/guard 联动） | 中 | 设置项 |
| M3 | 开机启动项（macOS 全量 + Windows 只读） | 中 | 设置项 |
| M4 | 应用卸载（macOS 清单 + 残留 + 回收站卸载） | 大 | trash 管线 |
| M5 | 系统瘦身（测量 + DISM 异步 + 引导） | 中 | 事件机制 |
| M6 | 注册表清理（铁证 + 备份 + 删除） | 大 | backup_ledger、新依赖 registry |

顺序理由：M1-M3 纯用户级、低风险、快速可见；M4 是回收站语义在系统维护侧的
第一次完整落地，为 M5/M6 的"引导 + 等价删除"模式定型；注册表最后，因为它
依赖实机验证且引入新依赖。

每个阶段交付时：`gofmt -l` 无输出、`go build ./internal/...`、`go test ./...`、
`npx tsc --noEmit` 全过；Windows 包加 `GOOS=windows go vet`；新增导出方法后
`wails3 generate bindings`。未能运行的检查在交付说明中如实列出。

---

## 6. 与既有文档的关系

- todo.md 第十五节为本设计的立项与偏离记录，实施时逐项勾选；
- `docs/project-overview.md` 需在实施后追加"系统维护"功能表段落（标注默认关闭）；
- `docs/architecture.md` 需补充 `internal/core/sysmaint` 分层说明（实施后）；
- DESIGN.md 不改动原文——偏离以 todo.md 记录为准，DESIGN.md 第 247 行
  "禁止首屏越界暗示"仍然约束本模块的全部 UI。
