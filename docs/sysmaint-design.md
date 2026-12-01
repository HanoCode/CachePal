# 系统维护模块设计（系统优化 / 注册表 / 卸载 / 进程 / 启动项 / 仪表盘）

生成时间：2026-12-01　状态：**已实施（M1–M6 全部落地）**；系统维护主模块已落地，macOS 卸载支持后台扫描、取消、残留证据和跨进程撤销；Windows 与 Linux 应用清单支持只读发现并引导官方卸载入口。M5/M6 Windows 侧代码及跨平台清单仍待实机验证。实施记录逐条见 todo.md 第十五节，本文 §3 各模块附「实现映射」表。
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

**Windows**：只读对接 MSI/应用注册表卸载入口（`HKCU/HKLM\...\Uninstall`），
展示发布者、安装位置和系统设置指引，不执行 `UninstallString`，不做静默卸载。

**Linux**：只读枚举 `flatpak list --app`、`snap list`，以及用户
`~/Applications`、`~/AppImages` 下的 AppImage 文件。条目只提供软件中心或系统包管理器
指引，不把包管理器命令传入删除管线，也不扫描整个用户目录。

**验收**：清单含本体+残留且可逐项取消；系统应用不可卸载；同 bundle ID 双安装
时共享数据被跳过；删除全部经回收站且可撤销。

### 3.5 注册表清理（仅 Windows）

**状态**：M6 核心扫描+备份+删除框架已落地（约 75%），实机验证部分待测。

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

**实现映射**（2026-12-01 落地，逐条对照设计）：

| 设计点 | 实现位置 | 说明 |
| --- | --- | --- |
| 只读扫描 | `internal/core/sysmaint/regresidue/regresidue_windows.go` `Scan()` | `x/sys/registry` 只读枚举 `HKCR\Applications`；无 `shell\open\command` 的键直接跳过 |
| 铁证四条件 | `internal/core/sysmaint/regresidue/verdict.go` `DefinitelySafeToDelete()` | 纯函数跨平台编译（`//go:build !js`），macOS 本机可直接跑单测；条件 2 用跨平台真实路径 `/bin/sh` 验证 |
| 环境变量展开 | `verdict.go` `ExpandEnvVars()` | 白名单 9 个变量（SystemRoot/PROGRAMFILES/…）；未知变量保留原样交给文件不存在判定兜底 |
| exe 路径提取 | `verdict.go` `ExtractExePath()` | 引号内优先，否则首 token 去尾逗号；非 exe 形态返回空 |
| 系统目录名单 | `verdict.go` `systemDirs` | 6 个目录小写包含匹配（任意盘符） |
| 系统进程名单 | `verdict.go` `systemExes` | 11 个（rundll32/svchost/cmd/powershell/regsvr32/winlogon/taskmgr/conhost/smss/spoolsv/dllhost） |
| 按 exe 合并条目 | `regresidue_windows.go` `Scan()` | `seenExe` 索引，同 exe 的多个应用键进 `RelatedPaths` |
| 全量枚举 | `regresidue_windows.go` `Scan()` | `ReadSubKeyNames(-1)` 全量；services 层 >200 条置 `Truncated` |
| reg.exe export 备份 | `regresidue_windows.go` `ExportBackup()` | 主键 + RelatedPaths 逐键导出，**任一键失败整体失败不产出半份备份**；合并写入单个 .reg |
| reg.exe delete | `regresidue_windows.go` `DeleteAll()` | 备份成功后才逐键 `reg delete /f`；中途失败返回已产生的备份路径 |
| 备份登记 | `internal/services/sysmaint_registry.go` `Delete()` | `.reg` 路径经 `saveBackupEntry` 写入 backup_ledger（CheckedAt 自动补 RFC3339） |
| 清单外拒绝 | `internal/services/sysmaint_registry.go` `Delete()` | 按 Name 从实时扫描现查，数量不匹配即拒绝（fail-closed） |
| 服务/开关 | `internal/services/sysmaint_registry.go` | `sysmaintRegistry` 开关门控 Scan/Delete；关闭时返回 `Denied` |
| 非 Windows | `internal/core/sysmaint/regresidue/regresidue_other.go` | `Scan()` 空清单，`ExportBackup`/`DeleteAll` 返回 `ErrUnsupported` |
| 前端 | `frontend/src/views/RegistryView.tsx` | 勾选清单 + 确认抽屉（含"备份先行"说明）+ `关联 {n} 键` 徽章 + `truncated` 提示条 |
| 单测 | `internal/core/sysmaint/regresidue/verdict_test.go` | 铁证四条件用例（含系统目录/系统进程误判）、`ExtractExePath` 引号/尾逗号、`ExpandEnvVars` 未知变量保留 |
| 服务测试 | `internal/services/sysmaint_registry_test.go` | deny 语义、清单外 name 拒绝 |

**依赖说明**：`golang.org/x/sys` 为仓库既有依赖（go.mod 锁定 v0.46.0，非本次新增）。

### 3.6 系统瘦身（仅 Windows）

**状态**：M5 核心框架、测量+事件链路已落地（约 85%），实机 DISM 行为待验证。

**参考**：light-c `system_slim/mod.rs`。全部条目 = 测量 + 状态 + 警告 + 引导动作，**无一项由 CachePal 直接执行**（硬约束 4 的完整体现）。

**实现映射**：

| 设计点 | 实现位置 | 说明 |
| --- | --- | --- |
| 条目模型 | `internal/core/sysmaint/slim/slim.go` | `Item{ID,Name,Description,Warning,SizeBytes,StatusText,Guide,Analyzing}`；无 `Actionable/ActionText` 字段，Guide 即唯一动作载体 |
| 休眠检测 | `internal/core/sysmaint/slim/slim_windows.go` | `HibernationEnabled()` 先读注册表 `HKLM\SYSTEM\...\Power\HibernateEnabled`，失败回退 `hiberfil.sys` 存在性；大小跟随 `%SystemRoot%` |
| 页面文件 | `internal/core/sysmaint/slim/slim_windows.go` | 测量 `%SystemDrive%\pagefile.sys`；Guide 指向 `sysdm.cpl` |
| WinSxS 异步分析 | `internal/core/sysmaint/slim/slim_windows.go` | `StartWinSxSAnalyze(onDone)` 非阻塞；`analyzeMu` 串行化；10 分钟超时；执行 `Dism.exe /Online /Cleanup-Image /AnalyzeComponentStore`（**只读分析**，不是清理） |
| 结果缓存 | `internal/core/sysmaint/slim/slim_windows.go` | `lastWinSxS` 缓存 30 分钟；过期且无后台任务时条目 `Analyzing=true` 触发新分析 |
| 服务/事件 | `internal/services/sysmaint_slim.go` | `List()` 受 `sysmaintSlim` 开关门控；分析完成 Emit `sysmaint:winsxs-ready` |
| 前端 | `frontend/src/views/SlimView.tsx` | 订阅 `sysmaint:winsxs-ready`，防御性解包 `e.data`/数组载荷，更新 winsxs 条目 |
| 非 Windows | `internal/core/sysmaint/slim/slim_other.go` | `Items()` 空，`StartWinSxSAnalyze` 恒 false |

条目模型（当前实现）：

```go
type Item struct {
    ID          ItemID `json:"id"`          // hibernation / pagefile / winsxs
    Name        string `json:"name"`
    Description string `json:"description"`
    Warning     string `json:"warning"`
    SizeBytes   int64  `json:"sizeBytes,omitempty"`
    StatusText  string `json:"statusText"`
    Guide       string `json:"guide"`       // 官方命令原文；只复制不执行
    Analyzing   bool   `json:"analyzing"`
}
```

- **休眠文件**：测量 `hiberfil.sys`（跟随 `%SystemRoot%`），注册表检测 `HibernateEnabled`；引导 `powercfg /h off` / `on`。警告包含"关闭后快速启动失效，无法休眠"。
- **WinSxS 组件清理**：首屏 `Analyzing=true` 立即返回，后台跑 `Dism.exe /Online /Cleanup-Image /AnalyzeComponentStore`（只读分析），完成后经 Wails 事件推送 `sysmaint:winsxs-ready`；30 分钟内命中缓存。执行引导复制 `/StartComponentCleanup`（**不带 /ResetBase**）。
- **虚拟内存 / 页面文件**：只测量 `%SystemDrive%\pagefile.sys` 大小，给 `sysdm.cpl` 指引，不做迁移。

**验收标准**（已验证 ✅ / 代码层面符合、待实机 ⚠️）：

- ✅ 三条目测量/展示逻辑完整（hibernation/pagefile/winsxs）
- ✅ DISM 分析非阻塞，`analyzeMu` 防并发，10 分钟超时防卡死
- ✅ `sysmaint:winsxs-ready` 事件链路完整（服务 Emit → 前端 `Events.On`）
- ✅ 全部动作 measure_only：Guide 仅复制；代码中无代执行清理命令
- ✅ 非 Windows build tag 排除
- ⚠️ 真实 Windows 机器上 DISM 输出编码/解析、超时与权限行为待实机验证

---

### 3.7 大文件清理与重复文件清理（2026-12-01 新增）

**参考**：`temp/mangodisk`（Tauri/Rust+Vue 参考仓库）的 `large_files` 与 `duplicates`
完整管线。语义有意的偏离：mangodisk 删除是"彻底删除"（永久），CachePal **只走
回收站**（硬约束 2），撤销从回收站还原；Spotlight 快速扫描模式未移植（macOS
专属优化，后续可做）。

**设置开关**：大文件用既有 `largeFilesEnabled`（默认关）；重复文件新增
`duplicateFilesEnabled`（默认关）、`duplicateFileMinKB`（默认 200）、
`duplicateFilesRoots`、`duplicateKeeperRule`（前端智能选择保留规则，默认
`shortestPath`）。均不进主扫描→清理链路（§15 约定）。

**实现映射**：

| 设计点 | 实现位置 | 说明 |
| --- | --- | --- |
| 大文件遍历 | `internal/core/largefiles/largefiles.go` | 遍历期保留 ≥50MiB 硬下限候选；结果按用户阈值过滤；`Filter()` 内存重过滤不重扫；排序 size desc；上限 2000 条 `Truncated`；排除目录/名称 + safety protected 跳过计数 |
| 重复检测管线 | `internal/core/duplicates/duplicates.go` | 嵌套根剔除 → 大小分组 → (dev,ino) 硬链接去重（复用 `identity.Capture`）→ 16KiB 头/中/尾采样 sha256（只排除不证明）→ 幸存组全量 sha256（并发 ≤4，哈希后复核大小）→ 交 `diskusage.Annotate` 释放估算（硬链接 0 / APFS 克隆 PrivateBytes / 独立按 AllocatedBytes 上限） |
| 删除不变式 | `duplicates.Report.ValidateDeletion` | 服务端强制：路径在报告内、非 protected、大小未变、**每组至少保留一个副本**；任一违反整批拒绝 |
| 扫描会话 | `internal/services/fileclean_large.go` / `fileclean_dupes.go` | 会话留服务内按 scanID 引用，上限 8 个 FIFO（mangodisk session 语义）；删除只接受会话内且大小未变的路径；删除后对账移除（成员 <2 的组丢弃） |
| 删除执行 | `internal/services/fileclean.go` | 共用循环：回收站可用性整体闸门 → `scan.Candidate{Risk:"confirm", Kind:"large-file"/"duplicate-copy", Identity}` → `clean.Executor` + `MethodTrash`；历史 + 撤销 journal 持久化 `~/.cachepal/fileclean-journals/` |
| 事件 | `sysmaint:largefiles:start/progress/done/error`、`sysmaint:duplicates:*` | `done` 下发结果 DTO（重复文件含首页 200 组），余量走 `GetGroups(scanID, offset, limit)` 分页 |
| 前端 | `frontend/src/views/LargeFilesView.tsx` / `DuplicatesView.tsx` | 大文件：表格 + 全选 + 底栏选择反馈 + 确认清单；重复文件：组卡片 + keeper 规则智能选择 + protected 徽章 + 每组至少一份的前端拦截；结果页 `OperationResultDetails` + 撤销 |
| CLI | `internal/cli/fileclean.go` | `cachepal large-files` / `cachepal dupes` **只读**扫描，stdout 单份 JSON；CLI 不提供删除入口 |

**验收标准**（✅ 代码层面 / ⚠️ 待端到端手测）：

- ✅ 两个 core 包只读、单测覆盖（下限/截断/重过滤、嵌套根、硬链接去重、
  采样排除、保留一不变式、取消）
- ✅ 删除全部经 `clean` 管线 + `MethodTrash`，回收站不可用整体拒绝
- ✅ 事件注册 typed payload（`FileCleanProgressDTO` 等），绑定已重新生成
- ✅ 历史并入 `TaskService.GetHistory()` 统一时间线
- ⚠️ GUI 全流程（扫描 → 智能选择 → 回收站 → 撤销）与 CLI 冒烟待手测

---

### 3.8 磁盘空间分析（2026-12-01 新增，参考 temp/mangodisk）

**参考**：mangodisk `src-tauri/crates/mangodisk-core/src/storage/`（遍历 + 有界投影
+ session/remainder）与 `src/pages/analysis/`（treemap + 双栏）。空间变化（快照
两两对比）mangodisk 无对应实现，为本项目自设计（决策记录见 todo.md 第十六节）。

**新增 Go 包** `internal/core/diskanalysis`：固定 worker 池 + pending 折叠的目录
任务队列（goroutine 数恒等于 worker 数，与目录规模无关）；du 语义（st_blocks*512，
blocks==0 回退 st_size）；(dev,ino) 硬链接全局去重；符号链接不跟随、跨挂载点
（st_dev）不深入，跳过一律计入 Coverage；进度 100ms 节流 + 结束必发；结果有界
（根条目 ≤500 + 层级树深度 ≤6/每层 ≤64/预算 2048 + 余量分页）；dirindex.Index
加速二次扫描。快照持久化 `~/.cachepal/diskanalysis/snapshots/`，每根路径保留
10 份。平台文件：stat_unix/stat_windows（占用字节与硬链接身份）、volumes_*/reveal_*
（卷枚举与访达定位）。

**服务** `internal/services/diskanalysis.go`：`SysmaintDisk` 开关默认关（硬约束 2）；
StartScan 后台扫描 + `sysmaint:diskanalysis:progress/done` 事件（done 只带小载荷，
结果经 Result(scanID) 拉取）；Delete 复用 §3.7 的 fileclean 管线（会话内路径 +
文件大小未变/目录仍存在 + safety 拦截 + 回收站闸门 + 撤销）；Reveal 只读定位。
前端 `DiskAnalysisView` + `diskAnalysisStore` + `lib/diskanalysis/treemap.ts`。

**四条硬约束对照**：不进主链路（独立侧栏入口，`sysmaintDisk` 控制）；默认关；
删除路径唯一（回收站，复用 fileclean journal，与 skills/uninstall/largefiles
同款）；无代跑系统命令。

## 4. 通用架构约定

**目录结构**：

```
internal/core/sysmaint/          # 各模块核心逻辑（进程/启动项/卸载/注册表/瘦身）
  process/  startup/  uninstall/  regresidue/  slim/
internal/core/largefiles/        # 大文件扫描（§3.7）
internal/core/duplicates/        # 重复文件检测（§3.7，复用 core/diskusage）
internal/core/diskanalysis/      # 磁盘空间分析（§3.8：扫描器/快照/卷枚举/Reveal）
internal/services/               # 每模块一个 XxxService（Wails 导出）
  sysmaint_process.go  sysmaint_startup.go  sysmaint_uninstall.go
  sysmaint_registry.go  sysmaint_slim.go
  fileclean.go  fileclean_large.go  fileclean_dupes.go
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
`sysmaintRegistry` / `sysmaintSlim` / `sysmaintDisk`，全部默认 false；设置中心新增"系统维护"分区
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

| 阶段 | 内容 | 量级 | 依赖 | 状态 |
| --- | --- | --- | --- | --- |
| M1 | 菜单栏仪表盘（磁盘余量） + 设置项框架扩展 | 小 | 无 | ✅ 落地（增量改为开关接线，托盘每秒刷新为既有能力） |
| M2 | 进程管理（List/Kill/guard 联动） | 中 | 设置项 | ✅ 落地（macOS 实测；Windows 待实机；端口过滤 lsof 未做） |
| M3 | 开机启动项（macOS 全量 + Windows 只读） | 中 | 设置项 | ✅ 落地（macOS 实测；disable 重启保持/bootstrap already 待实机） |
| M4 | 应用卸载（macOS 清单 + 残留 + 回收站卸载） | 大 | trash 管线 | ✅ 落地（macOS；Windows 二期 MSI 未做） |
| M5 | 系统瘦身（测量 + DISM 异步 + 引导） | 中 | 事件机制 | ✅ 代码落地（Windows 实机行为待验证） |
| M6 | 注册表清理（铁证 + 备份 + 删除） | 大 | backup_ledger、既有依赖 x/sys | ✅ 代码落地（Windows 实机行为待验证） |

顺序理由：M1-M3 纯用户级、低风险、快速可见；M4 是回收站语义在系统维护侧的
第一次完整落地，为 M5/M6 的"引导 + 等价删除"模式定型；注册表最后，因为它
依赖实机验证。**实施时的偏差**：M6 最终复用仓库既有依赖 `golang.org/x/sys`
（v0.46.0 已锁定），未新增依赖；M1 的"60s statfs"未新写——盘点发现托盘已有
每秒刷新（更及时），增量改为 `sysmaintMetrics` 开关接线，且默认值修正为
**开**（纯展示无删除能力，默认关会让升级用户丢失既有托盘行为，与设计文档
"全部默认关"的原始表述不同）。

每个阶段交付时：`gofmt -l` 无输出、`go build ./internal/...`、`go test ./...`、
`npx tsc --noEmit` 全过；Windows 包加 `GOOS=windows go vet`；新增导出方法后
`wails3 generate bindings`。未能运行的检查在交付说明中如实列出。

---

## 6. 与既有文档的关系

- todo.md 第十五节为本设计的立项与偏离记录，实施时逐项勾选（**已全部勾选**，
  每条含落地细节与实机验证项）；
- `docs/project-overview.md` 已追加"系统维护"功能表段落（标注默认关闭、
  Windows 侧待实机验证）；
- `docs/architecture.md` 待补充 `internal/core/sysmaint` 分层说明（实施后；
  当前未动，下次整理架构文档时补上）；
- DESIGN.md 不改动原文——偏离以 todo.md 记录为准，DESIGN.md 第 247 行
  "禁止首屏越界暗示"仍然约束本模块的全部 UI。

---

## 7. 遗留与后续（2026-12-01 实施后盘点）

**待实机验证**（代码完成、无法在 macOS 开发机验证）：

- Windows：注册表扫描/export/delete 真实行为、DISM 输出解析与权限、
  tasklist/taskkill 解析、HKCU/HKLM Run 枚举；
- macOS：启动项 disable 后重启保持、bootstrap "already bootstrapped" 分支。

**未做（设计内明确裁剪或二期）**：

- 进程端口过滤（lsof，设计 §3.2 提及但列为后续）；
- 应用卸载 Windows 侧（MSI 注册表只读 + 跳转系统卸载，设计 §3.4 二期）；
- 启动项 Windows 写操作（一期只读，二期接 HKCU Run）；
- 菜单栏 CPU/内存/温度（重依赖，设计 §3.1 明确不做）。

**已知的实现与设计差异**（均已记录在对应模块）：

- `SlimItem` 无 `Actionable/ActionText` 字段——Guide 即唯一动作载体，语义等价；
- M1 仪表盘未新写 statfs 循环——复用托盘既有每秒刷新，增量是开关；
- M6 未新增依赖——复用既有 x/sys（设计原文写"新依赖"，实施时发现已有）。
