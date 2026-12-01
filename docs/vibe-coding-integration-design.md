# CachePal Vibe Coding 整合设计文档

状态：实施蓝图

本文是后续 Vibe Coding 的执行合同。实现代理必须按“阶段一 → 阶段二 → 阶段三”的顺序工作；每阶段的输出是下一阶段的输入。本文只把 `temp/` 作为只读参考，禁止修改、提交或把 `temp/magpie` 的代码作为实现依据。

## 0. 产品决策摘要

CachePal 是跨平台开发者磁盘清理与系统维护工具，不是“自动替用户做决定”的安全卫士。

- 普通缓存、日志、构建产物：后端按 `internal/core/rule.Risk` 判定，默认经系统回收站，可撤销；回收站不可用时拒绝执行。
- AI 会话、摘要、附件引用、embeddings：高价值本地数据，独立于普通清理，必须移动到 `~/.cachepal/quarantine/YYYY-MM-DD/`，写 manifest，支持 restore / purge，默认保留 30 天。
- 系统优化、隐私擦除、启动项、应用卸载：正式产品范围，但独立为 `sysmaint` 域，不进入主清理按钮或普通缓存选择集。每个模块拥有独立开关、扫描、确认、历史和回滚语义。
- AI 只能解释结构化事实，不能改变风险、选择状态、删除路径或执行结果。
- MangoDisk 仅部分借鉴；它不是架构基准。`magpie` 仅作为“AI 会话管理”外部概念参照，不读取、不复用其实现代码。

硬约束以 `AGENTS.md`、`DESIGN.md` 和现有 core 实现为准。若本文与它们冲突，应先在 `todo.md` 记录决策，再修改本文和代码。

---

# 阶段一：参考实现盘点与能力矩阵

## 1.1 参考范围与证据等级

纳入盘点的 `temp/` 清理类项目：

`390_ai-cache-cleaner`、`FluentCleaner`、`PureMac`、`c-ai-`、`cleanzo`、`cx-clear`、`dsh-clean-mac`、`lemon-cleaner`、`light-c`、`mangodisk`、`purrge`、`sansheng-disk-cleanup`。

以下项目不纳入实现整合：

- `temp/magpie`：不读取实现代码；只保留“AI 会话是高价值数据、需要独立管理”的产品启发。
- 非清理类项目：只可作为交互或工程经验，不能改变 CachePal 的清理安全边界。

证据分级：

- **已确认**：参考仓库中有代码、规则或文档直接证明。
- **部分**：有相关入口或局部能力，但缺少完整安全闭环。
- **信息不足，需人工确认**：无法从现有参考资料可靠判断，本文不编造结论。

## 1.2 能力矩阵

单元格格式为“有 / 部分 / 无 / 信息不足 + 一句话说明”。涉及未能从资料可靠确认的列，必须保留不确定性。

| 项目 | 清理对象类别 | 扫描策略 | 删除语义 | 规则库形态 | 跨平台 / 文件系统语义 | AI 会话能力 | 明显缺陷或痛点 |
|---|---|---|---|---|---|---|---|
| 390_ai-cache-cleaner | 有：AI 缓存、开发工具和可再生目录 | 部分：以目录扫描为主，增量能力信息不足 | 部分：回收站/可恢复语义有，但跨平台细节需确认 | 有：规则化目录清单 | 部分：多平台路径分支；APFS/NTFS 特殊语义信息不足 | 无：未见会话级管理 | 全量扫描开销、对象边界依赖规则维护 |
| FluentCleaner | 有：系统、应用、浏览器、缓存 | 有：常规全量分类扫描 | 部分：可恢复删除与永久删除边界需人工确认 | 部分：分类规则与实现混合 | 部分：Windows/macOS 适配；APFS/NTFS 特殊占用语义不足 | 无 | 功能面广但风险解释和规则审计粒度不一致 |
| PureMac | 有：macOS 系统、应用、缓存和隐私项 | 有：全量目录/系统扫描 | 部分：系统垃圾与隐私删除路径不同 | 部分：硬编码与分类逻辑为主 | 部分：macOS 语义较完整；非 macOS 不适用 | 无 | 偏向 macOS；系统级操作需更强的确认和回滚 |
| c-ai- | 有：AI 工具缓存、日志、临时文件 | 部分：主要为固定路径扫描 | 有：以清理为主，恢复/回收站细节信息不足 | 有：工具路径硬编码 | 部分：跨平台路径有分支；文件系统占用语义不足 | 部分：可识别 AI 工具数据，但未确认会话粒度 | 规则覆盖依赖版本，可能把高价值数据当作缓存 |
| cleanzo | 有：AI agent、技能、日志、缓存、残留 | 有：全量扫描，带进程/使用状态判断 | 有：回收站优先，并有撤销/历史思路 | 有：可审计的规则和分类 | 有：macOS/Windows/Linux 路径分支；APFS/NTFS 深层语义不足 | 部分：能区分 agent 数据类型，未形成独立会话隔离区 | 扫描面大；规则与平台特殊行为需要持续维护 |
| cx-clear | 有：开发工具、包管理器、缓存 | 部分：固定目录全量扫描 | 部分：删除路径信息不足 | 有：配置/规则型目录清单 | 部分：跨平台路径；特殊文件系统语义不足 | 无 | 对高价值数据的风险分层较弱 |
| dsh-clean-mac | 有：macOS 系统垃圾、应用残留、启动项、卸载、隐私 | 有：全量扫描，部分按模块扫描 | 有：SafeTrash/回收站/操作记录思路 | 部分：实现内分类规则，审计导出能力需确认 | 有：macOS 特化；APFS 克隆和稀疏占用信息不足 | 无 | macOS 专用；系统维护范围大，若合并主清理易造成误操作 |
| lemon-cleaner | 有：缓存、日志、应用和系统清理 | 有：全量分类扫描 | 部分：回收站/永久删除边界需人工确认 | 部分：规则与产品分类混合 | 部分：跨平台入口；APFS/NTFS 特殊语义不足 | 无 | 一键化倾向，用户不易理解具体路径和后果 |
| light-c | 有：Windows 缓存、注册表残留、系统瘦身、应用项 | 有：全量扫描，注册表按范围枚举 | 部分：注册表通过备份后删除；普通文件语义需确认 | 有：评分、铁证条件、备份规则 | 有：Windows/NTFS 语义；非 Windows 不适用 | 无 | 注册表不可进回收站，必须备份先行；系统命令不应代跑 |
| mangodisk | 有：系统优化、隐私擦除、启动项、应用卸载、缓存及系统垃圾 | 有：以全量深扫为主 | 部分：模块之间删除语义不统一，需按对象分级 | 部分：产品内规则/分类，完整开源审计粒度需确认 | 部分：平台模块明确；APFS/NTFS 共享块语义不足 | 无：不是 AI 会话实现基准 | “一键优化”易掩盖后果；隐私擦除在 SSD/APFS 上不应承诺取证级不可恢复 |
| purrge | 有：Claude/Codex、浏览器、缓存和日志 | 有：全量扫描，部分运行进程保护 | 部分：用户确认后清理，恢复语义需确认 | 部分：工具路径与分类规则 | 部分：macOS/Windows；文件系统占用语义不足 | 部分：能识别对话/agent 数据，但会话删除边界不足 | 会话、缓存和日志容易混在一起，认知负担高 |
| sansheng-disk-cleanup | 有：AI 工具、缓存、生成物、项目中间文件 | 有：全量扫描与人工分组 | 部分：预览/确认有，隔离区和 manifest 信息不足 | 有：脚本/规则/工具分类 | 部分：偏 macOS；APFS/稀疏文件语义缺失 | 部分：AI 工具记录和会话相关对象识别较细 | 重复文件和大对象原样抛给用户，解释成本高 |

### 矩阵使用规则

1. 安全闭环优先于功能数量。
2. 领域语义优先于 UI 方便：会话不能因为看起来像 jsonl 就按缓存处理。
3. 平台差异必须在 core 的平台文件中封装，不能由前端猜测。
4. 信息不足的能力先做只读探测和明确降级，不在没有证据时执行删除。

## 1.3 取长补短决策清单

| 能力维度 | 继承 | 放弃 / 不照搬 | CachePal 落地决策与架构影响 |
|---|---|---|---|
| 风险模型 | cleanzo、CachePal 自身 core Risk | 一键清理或仅按大小排序 | 风险、Selectable、DefaultSelected 只存在 `internal/core/rule` |
| 清理主流程 | MangoDisk 的“扫描 → 逐项确认 → 删除”交互骨架 | 把确认压缩成一键操作 | 保留结构化清单；所有模块独立生成 plan |
| 回收站与撤销 | cleanzo、dsh 的 trash-first | 任何无条件 unlink | 普通删除复用 `clean.Executor`；回收站不可用整体拒绝 |
| 规则可审计 | cleanzo 的规则化思路 | 分散在 UI 的路径判断 | TOML/Go 定义必须带风险、影响、平台、kind、guide |
| 进程保护 | cleanzo / dsh 的运行中检测 | 宽泛地阻断所有 node/脚本进程 | 复用 `guard`，只按目标 agent/工具进程 veto |
| AI 会话处理 | magpie 仅作产品概念参照；CachePal 已有 sessions | 把会话当普通缓存删除 | 新增 `quarantine` 隔离区，不进入普通清理候选集 |
| 增量扫描 | 文件系统事件的通用模式 | 每次全量深度遍历 | `dirindex` + FSEvents/ReadDirectoryChangesW/inotify，监听失败全量降级 |
| APFS/稀疏文件 | cleanzo 的 shared-block 关注点 | 逻辑大小等同可释放空间 | 新增 `diskusage` 语义层，输出估算与 hint，不伪造精确值 |
| 系统优化 | MangoDisk 的能力范围；optimization core | “优化分数”和无回滚的一键设置 | 独立 sysmaint；先扫描、预览、确认、变更台账、回滚 |
| 隐私擦除 | MangoDisk 的功能范围；浏览器/系统隐私分类经验 | SSD/APFS 上“安全擦除/不可恢复”承诺 | 做可解释的隐私数据清理，仍进回收站；排除密码、钥匙串、token、AI 会话 |
| 启动项 | MangoDisk / dsh 的发现能力 | 删除 plist 或注册表值作为默认动作 | 优先 enable/disable，状态未知时 fail-closed；系统级只读 |
| 应用卸载 | dsh 的 bundle ID、残留发现、兄弟安装位保护 | 未确认的 UninstallString、整目录模糊删除 | 官方卸载和残留清理两条路径；残留逐项回收站 |
| 注册表/系统瘦身 | light-c 的只读扫描、铁证、备份、官方命令引导 | 直接清理关键键或代跑 DISM | 作为 sysmaint 独立模块，备份先行；不能回收站的操作必须有恢复材料 |

## 1.4 冲突设计点与推荐选项

| 冲突 | 选项 A | 选项 B | 推荐 | 原因 |
|---|---|---|---|---|
| 删除：直接 unlink vs 回收站 | 快、不可恢复 | 可撤销、可追溯 | 普通数据选 B；仅用户明确选择永久删除时允许 A | CachePal 硬约束要求 trash-first |
| AI 会话：普通删除 vs 自有隔离区 | 复用缓存清理 | move + manifest + restore/purge | 选隔离区 | 会话是高价值、不可再生数据 |
| 扫描：每次全量 vs 事件驱动 | 简单但慢 | 目录 dirty 标记 | 事件驱动 + 全量降级 | 监听不可用不应阻断可用性 |
| APFS 克隆：逻辑大小 vs 预计物理释放 | 易理解但误导 | `st_size` 与 `st_blocks*512` 分层 | 选分层估算 | 删除克隆不一定释放等量空间 |
| 启动项：删除配置 vs disable | 彻底但难恢复 | 状态切换 | 选 disable | 用户意图是停止启动，不是删除证据 |
| 应用卸载：直接删 app vs 官方卸载 | 简单 | 官方入口 + 残留分离 | 选分离 | Windows/Linux 官方卸载语义不能被猜测 |
| 隐私擦除：取证级擦除 vs 可解释清理 | 过度承诺 | 清浏览数据、最近记录等 | 选可解释清理 | SSD/APFS、快照和备份使不可恢复无法保证 |
| 聚合视图：模糊去重 vs 认知辅助 | 自动合并 | 按项目/会话前缀展示 | 选认知辅助 | 不做模糊内容匹配，不替用户合并数据 |

## 1.5 MangoDisk 的保留范围

值得保留：扫描 → 逐项确认 → 执行的交互骨架；系统优化、隐私擦除、启动项、应用卸载四个正式入口；按模块展示对象、影响和结果。

不以 MangoDisk 为准：删除语义、隔离区与 manifest、系统优化回滚、隐私擦除的不可恢复承诺、APFS/稀疏文件占用语义，以及 AI 会话数据模型。

---

# 阶段二：整合方案设计

## 2.1 AI 会话删除语义

删除一个会话的默认对象清单由后端生成，至少包括对话记录、上下文摘要、session metadata、明确归属的附件索引/副本，以及有明确归属关系的 embeddings / 向量索引条目。无法证明归属关系的共享索引、模型、插件、凭据和 token 不自动移动。

路径固定为 `~/.cachepal/quarantine/YYYY-MM-DD/<entryID>/`。每次 move 写 `manifest.json`，字段至少为：`manifestVersion`、`entryId`、`state`、`sessionId`、`originalPaths`、`movedAt`、`messageCount`、`attachmentReferenceCount`、`totalBytes`、`sha256`、`retentionDays`。

实现必须优先同卷 rename；跨卷才使用 copy → sha256 校验 → 删除源。成功后原路径必须不存在。manifest 或 journal 写入失败，操作标失败，不得静默完成。

流程：`Prepare` 输出结构化清单和边界声明；确认 token 绑定 digest 与过期时间；`Move` 只接受有效确认；默认保留 30 天；`Restore` 校验 sha256；`Purge` 默认进系统回收站，永久清除必须单独显式确认。会话入口显示“数据只在本机内移动和保存，不会离开本机，除非你显式导出”。

缓存和构建产物可以继续走回收站/彻底删除语义，因为它们可再生成；会话不可再生成，不能进入普通缓存选择集。

## 2.2 扫描策略优化

目录状态表：

```sql
CREATE TABLE IF NOT EXISTS dir_index (
  dir_path TEXT PRIMARY KEY,
  last_scan_ts INTEGER NOT NULL DEFAULT 0,
  last_change_ts INTEGER NOT NULL DEFAULT 0,
  dirty_flag INTEGER NOT NULL DEFAULT 1
);
```

监听器统一为 `ChangeEvent{Path, Kind, ObservedAt}`：macOS 使用 FSEvents，Windows 使用 ReadDirectoryChangesW，Linux 使用 inotify。dirty 目录深度遍历；未 dirty 目录只做元数据/identity 检查；监听不可用、事件溢出或索引损坏时记录诊断并全量降级，不向用户报故障。

该设计针对参考项目普遍存在的每次全量深遍历问题；监听器只优化性能，不改变候选对象和安全判断。

## 2.3 APFS 与稀疏文件

重复检测结果只代表内容相同，不直接代表能释放同等磁盘空间。占用层比较 `st_size` 与 `st_blocks*512`，计算稀疏比例；可取得 APFS clone 信息时标记 `shared_blocks_hint`，否则标记估算或不可用。重复组输出逻辑大小、物理占用、共享块提示、单独删除预计释放空间、置信度和降级原因。

非 macOS、非 APFS 或无法取得 clone 信息时返回基础 stat 结果，功能不中断，不伪造 shared blocks。CLI 和 JSON 都支持该结构。

## 2.4 会话聚合视图

按 `agent + project directory + session ID prefix` 聚合，输出会话数、文件数、总大小、最近访问时间，以及 7 天内、7–30 天、30 天以上未访问分布。JSON 带 `schemaVersion`、平台和生成时间；聚合行必须能展开回精确会话文件。

批量隔离必须先展开成单会话清单，再复用隔离区 digest 确认。界面和 JSON 明确声明：聚合视图是认知辅助，不是模糊去重，不实现模糊内容匹配。

## 2.5 系统维护域

### 系统优化

流程为 `Scan → Preset → Prepare → Confirm → Execute → History/Rollback`。计划保存 before、expected、after、operation ID、确认时间和失败原因；预设只能增加推荐项，不能自动取消已生效项，也不能自动选高风险项。

### 隐私擦除

独立 `privacy` core/service，首批覆盖可定位、可解释的浏览器缓存、历史、Cookies、站点存储、最近打开记录和当前剪贴板。密码、钥匙串、token、AI 会话不在此域。Cookies/站点存储提示“可能退出登录”。删除仍经回收站和确认清单，不承诺取证级不可恢复。

### 启动项

macOS 用户级 LaunchAgents 可 enable/disable；系统级和状态 unknown 只读。Windows 首期可只读列出 HKCU/HKLM Run 与启动文件夹。记录 before/after、operation ID 和 rollback；按钮文案使用“禁用/启用”，不使用“删除”。

### 应用卸载

拆为官方卸载和残留清理。官方卸载只调用平台固定、清单确认过的官方入口，禁止执行未经验证的 UninstallString。残留按 bundle ID/安装身份精确匹配，存在兄弟安装位时保护共享目录；每个路径逐项列出，经回收站，可撤销。

四个模块来自 MangoDisk 所需能力范围，但具体安全语义以 CachePal 的 core、trash、identity、safety 和 journal 为准。

---

# 阶段三：核心代码骨架与验收标准

## 3.1 推荐目录结构

```text
internal/core/
├── quarantine/                 # AI 会话隔离区
├── sessions/                   # 发现、聚合、会话归属
├── dirindex/                   # SQLite 目录状态与 watcher 抽象
├── diskusage/                  # APFS、稀疏、clone 占用语义
└── sysmaint/
    ├── privacy/                # 隐私扫描与回收站清理
    ├── optimization/           # 系统偏好设置变更
    ├── startup/                # 启动项状态切换
    └── uninstall/              # 官方卸载与残留清理

internal/services/
├── sessions.go
├── quarantine.go
├── sysmaint_privacy.go
├── sysmaint_optimization.go
├── sysmaint_startup.go
└── sysmaint_uninstall.go
```

Services 只做参数校验、确认 token 校验、DTO 映射和 core 组合，不在 services 重写安全规则。

## 3.2 隔离区接口骨架

```go
type Manifest struct {
    ManifestVersion          int       `json:"manifestVersion"`
    EntryID                  string    `json:"entryId"`
    State                    string    `json:"state"`
    SessionID                string    `json:"sessionId"`
    OriginalPaths            []string  `json:"originalPaths"`
    MovedAt                  time.Time `json:"movedAt"`
    MessageCount             int       `json:"messageCount"`
    AttachmentReferenceCount int       `json:"attachmentReferenceCount"`
    TotalBytes               int64     `json:"totalBytes"`
    SHA256                   string    `json:"sha256"`
    RetentionDays            int       `json:"retentionDays"`
}

type Store interface {
    Move(ctx context.Context, req MoveRequest) (Manifest, error)
    Restore(ctx context.Context, entryID string, replace bool) error
    Purge(ctx context.Context, entryID string, permanent bool) error
    List(ctx context.Context) ([]Manifest, error)
}

type Confirmation struct {
    PlanID    string    `json:"planId"`
    Digest    string    `json:"digest"`
    ExpiresAt time.Time `json:"expiresAt"`
}
```

实现要点：同卷 rename；跨卷 copy + sha256 + 删除源；路径通过 safety/identity；每次状态变化写 journal；manifest 使用 0600；restore 前 hash 校验；purge 显式区分回收站和永久删除。

## 3.3 监听器与目录索引接口

```go
type ChangeEvent struct {
    Path       string
    Kind       string // create, write, remove, rename, overflow
    ObservedAt time.Time
}

type Watcher interface {
    Watch(ctx context.Context, roots []string) (<-chan ChangeEvent, error)
    Close() error
    Available() bool
}

type DirState struct {
    DirPath      string
    LastScanTS   int64
    LastChangeTS int64
    Dirty        bool
}
```

平台实现用 build tags 分离。watcher 失败只改变扫描模式，不改变用户可见功能。SQLite 依赖必须轻量、固定版本；若现有项目不允许新增驱动，先以同等接口接入现有持久化层，不把数据库选择扩散到 scanner。

## 3.4 APFS 返回结构

```go
type UsageInfo struct {
    LogicalBytes       int64   `json:"logicalBytes"`
    AllocatedBytes     int64   `json:"allocatedBytes"`
    SparseRatio        float64 `json:"sparseRatio"`
    SharedBlocksHint   bool    `json:"sharedBlocksHint"`
    EstimatedFreeBytes int64   `json:"estimatedFreeBytes"`
    Confidence         string  `json:"confidence"` // exact, estimated, unavailable
    DegradedReason     string  `json:"degradedReason,omitempty"`
}

func ProbeUsage(path string) (UsageInfo, error)
func IsAPFS(path string) (bool, error)
```

非 macOS / 非 APFS 平台返回基础 stat 结果和 `unavailable` 或 `estimated`，不得返回错误导致重复检测或清理中断。

## 3.5 聚合 JSON schema

```json
{
  "schemaVersion": 1,
  "generatedAt": "2026-12-02T00:00:00Z",
  "platform": "darwin",
  "groups": [{
    "groupId": "claude:project:abc123",
    "agent": "claude",
    "projectPath": "/Users/me/project",
    "sessionIdPrefix": "abc123",
    "sessionCount": 4,
    "fileCount": 8,
    "totalBytes": 123456,
    "lastAccessAt": "2026-11-30T00:00:00Z",
    "ageBuckets": {"within7d": 1, "7to30d": 2, "over30d": 1},
    "selectionMode": "expand-to-sessions"
  }]
}
```

`selectionMode` 只表示 UI 选择如何展开，不表示模糊去重。

## 3.6 隐私服务接口骨架

```go
type PrivacyItem struct {
    ID                    string
    App                   string
    Category              string
    Path                  string
    SizeBytes             int64
    Consequence           string
    Recovery              string
    RequiresSecondConfirm bool
    Risk                  rule.Risk
}

type PrivacyPlan struct {
    ID        string
    Items     []PrivacyItem
    Digest    string
    ExpiresAt time.Time
}

func Scan(ctx context.Context) ([]PrivacyItem, error)
func Prepare(items []string) PrivacyPlan
func Execute(ctx context.Context, plan PrivacyPlan, confirmed bool) Result
func Undo(taskID string) bool
```

首批实现只纳入可证明路径；密码、钥匙串、token、AI 会话和未知站点数据必须明确排除。执行复用 `clean.Executor`、`trash`、`identity`、`safety` 和历史 journal。

## 3.7 系统维护变更台账

```go
type ChangeRecord struct {
    OperationID string    `json:"operationId"`
    Module      string    `json:"module"`
    TargetID    string    `json:"targetId"`
    Before      string    `json:"before"`
    Expected    string    `json:"expected"`
    After       string    `json:"after"`
    StartedAt   time.Time `json:"startedAt"`
    FinishedAt  time.Time `json:"finishedAt"`
    Status      string    `json:"status"`
    Error       string    `json:"error,omitempty"`
}
```

执行前确认计划 digest 和过期时间；执行后重新 Scan 验证 after state；状态不确定时禁止继续操作，并把原因写入历史。

## 3.8 优先级与并行关系

### P0：安全底座

1. 隔离区 move/manifest/restore/purge；
2. 会话确认清单和聚合展开；
3. 隐私域的对象边界、trash-first 和二次确认；
4. 修复编译阻塞、规则 ID 唯一性和核心测试。

理由：直接降低不可逆数据损失风险，且是会话管理和隐私清理的共同依赖。

### P1：性能与空间解释

`dirindex` 表和 watcher 抽象、APFS/sparse `UsageInfo`、聚合 JSON 和 CLI 输出可以并行开发。理由：性能收益高、对删除语义侵入小，但必须先保证结果能回溯到精确路径。

### P2：系统维护闭环

系统优化 before/after/history/rollback、启动项 operation record/rollback、应用卸载官方入口与残留分离、隐私模块前端入口可并行；先确定公共 DTO、确认和历史协议。

---

# 验收标准

## 安全底线

- 会话移动成功后原路径不存在，隔离区 manifest 完整且 sha256 可重算。
- restore 后文件或目录 sha256 与移动前一致；目标冲突不会静默覆盖。
- 删除/移动前一定生成并确认结构化清单；过期或 digest 不匹配的确认不能执行。
- 普通清理回收站不可用时整体拒绝，不 fallback 到 unlink。
- protected/unknown 路径永远不能进入清理流程。
- 密码、钥匙串、token、AI 会话不会被隐私扫描纳入。

## 性能

- 用固定夹具记录首次全量扫描耗时、遍历目录数和 stat 次数。
- 对同一夹具无变更再次扫描，记录耗时、深度遍历目录数和 stat 次数；报告二次扫描相对首次的耗时比例，不能只声称“更快”。
- 事件不可用时，全量扫描仍成功；事件溢出后索引能自动恢复。
- APFS 重复组的逻辑大小、物理占用和估算释放空间字段稳定，非 APFS 不报错。

## 平台降级

- FSEvents、ReadDirectoryChangesW、inotify 任一不可用时，scanner 继续工作并标记 fallback。
- 非 macOS 或非 APFS 平台不显示伪造的 shared blocks；仍可输出基础占用信息。
- Windows/Linux 不支持官方卸载或启动项写入时只读展示和引导，不执行猜测命令。

## 可追溯性

- 批量隔离按聚合展开，每个会话都进入同一确认流程。
- journal 能按 operation ID / task ID 找到每个对象的 before、after、结果和失败原因。
- 系统优化与启动项每次变更有 before/expected/after；状态不确定时 fail-closed。
- 应用官方卸载与残留清理有不同 operation type，不能混成一次不可解释的删除。
- CLI 与 JSON 输出包含 schema/version 字段，日志不记录会话内容、token 或密钥。

## 工程验收命令

```bash
gofmt -l .
go build ./internal/...
go test ./...
GOOS=windows go vet ./internal/...
cd frontend && npx tsc --noEmit
```

macOS 的 FSEvents、`launchctl`、APFS clone 语义、官方卸载和 Full Disk Access 必须在真实 macOS 环境验证；Windows 启动项、注册表、官方卸载和 NTFS 行为必须在真实 Windows 环境验证。交付报告必须区分“已通过”“未运行”和“环境受限”，不能把未运行写成通过。

## Vibe Coding 执行规则

1. 开始前读取 `AGENTS.md`、`DESIGN.md`、`docs/architecture.md`、本文和相关模块文档。
2. 先查现有接口和未提交改动，增量接入，不 reset、checkout 或覆盖用户改动。
3. `temp/` 只读，不修改、不提交；不读取 `temp/magpie` 实现代码。
4. 每新增一个导出的 Go service 方法，运行 `wails3 generate bindings`；禁止手改生成 bindings/dist。
5. 每个模块先写 core 测试，再接 service，再接前端；前端不得重新 stat 文件系统或重写风险语义。
6. 完成一个模块后先跑该模块测试，再扩大到全量检查；交付时附实际命令和结果。

