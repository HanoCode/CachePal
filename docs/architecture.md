# 架构

## 分层

```
main.go                 GUI 入口：embed frontend/dist，调用 internal/app.Run
cmd/cachepal/main.go    CLI 入口：调用 internal/cli.Main
internal/app            Wails 装配：窗口、服务注册、事件注册
internal/services       Wails 绑定层（薄）：TaskService / SettingsService / UpdateService
internal/core/*         领域层，唯一真相源，不依赖 Wails
internal/policy         能力门控：Capability / AuthorizeAll
internal/update         在线更新：拉取、校验、替换、重启
internal/cli            无头 CLI：scan / clean / schema / version
frontend/src            React 界面：views → stores → services → bindings
```

## core 子包

- rule：Rule 与 Registry，TOML 加载（内置 embed + 自定义目录 + 已启用远程规则包），7 级 Risk，Selectable / DefaultSelected 在此强制。
- scan：并行扫描、glob 展开、去重、硬链接去重、MinAge 过滤、ListChildren 子项、进度回调、context 取消。
- safety：Policy，包含 protected deny-list、deny glob、符号链接越狱检测、Judge（24 小时 recency）。
- identity：FileIdentity（dev、inode、size、ctime），Verify 用于 TOCTOU 复检。
- trash：Trash 接口。darwin 移到 ~/.Trash；windows 用 SHFileOperationW；其它平台 Available 为 false。
- clean：Executor.Execute 与 Undo。Method 为 trash 或 permanent。
- guard：Agent 注册表、进程检测（Windows 用 tasklist，类 Unix 用 ps），Check、Veto、Start、Stop。
- hook：clean.RegisterHook 注册表，用于数据与过程逻辑之间的桥接。
- sysmaint/：系统维护模块各发现器（process / startup / uninstall / regresidue / slim），见 docs/sysmaint-design.md。
- largefiles：大文件扫描（遍历保留 ≥50MiB 候选，阈值内存重过滤不重扫），只读。
- duplicates：重复文件检测（大小分组 → 硬链接去重 → 采样 → 全量 sha256 → diskusage.Annotate 释放估算），只读；删除由服务层经 clean 管线进回收站。
- diskusage：磁盘占用语义（稀疏 / APFS 克隆 / 硬链接）与重复组释放估算，只读。
- appcatalog：软件信息库（Homebrew Cask / winget-pkgs 归一化数据 + 分级匹配 + 描述回退 + 在线更新）。只提供识别数据与上游声明的残留路径候选，不含风险语义、不删除、不 stat 文件系统；删除一律仍走 clean 管线与 safety。
  - 数据：`internal/core/appcatalog/data/catalog.json.gz`（gzip JSON，约 1.1 MB）随仓库提交，`go:embed` 进二进制；简介在生成阶段统一译为简体中文（覆盖率 96%）。
  - 校验：同目录的 `catalog.json.gz.sha256` 发布内容哈希（GitHub raw 不提供内容 SHA-256），客户端先读清单再下载数据包比对，缺少校验值一律拒绝。
  - 更新：「检查更新」默认直连本仓库 raw 地址，无需服务端；换源只需改设置项 `appCatalogURL`（JSON 接口形态亦受支持，便于后续迁官网）。
  - 生成：`scripts/appcatalog/gen.go`（+ `translate.go`），详见 todo.md 第十七节。

## 关键流程

### 扫描

1. TaskService.Scan 调用 loadRegistry，合并内置规则、已启用远程规则包与 customRulesDir 下的 TOML；默认内置优先，开启「允许修改内置规则」后同 ID 远程包/自定义规则可覆盖。
2. scan.New(reg, policy, home).WithMinAge(keepRecentDays).Scan(ctx) 生成 Plan。
3. 转为 SummaryDTO 返回。进度经 task:scan:progress 推送。

### 清理

1. TaskService.Clean(ids) 通过 selectedCandidates 取得候选项。
2. policy.AuthorizeAll 按能力过滤；sensitive 项需要显式授权。
3. clean.Executor.Execute 对每一项依次执行：safety 检查 → hook 前置 → guard 否决 → 回收站可用性闸门（permanent 跳过） → identity 复检（漂移只中止该项） → 移动 → hook 后置。
4. 结果写入清理历史，逐项进度经 task:clean:item 推送，结束时发送 task:clean:done。

### 撤销

TaskService.Undo(taskID) 按 Result.Moved 记录的「原位置 → 回收站名」把文件移回原位。回收站已被系统清空的记为 Missing，不记为失败。

### 在线更新

1. 启动 5 秒后，若设置 autoCheckUpdates 为真，UpdateService 调用 Check；之后每 24 小时检查一次。
2. update.Latest 向更新源请求 JSON，版本号经 Newer 比较。发现新版本后，若本机可替换（CanReplace），后台自动下载。
3. Stage：Windows 下载到 exe.new；macOS 下载 zip，解压后用 codesign 校验。下载经 SHA-256 校验，不一致即丢弃。
4. 状态变为 ready，前端显示「立即重启更新」。
5. 用户点击后 Apply：先记录自身路径，再 Install（Windows 把当前 exe 改名为 .old，再把新文件放到原位；macOS 替换 .app），然后 Relaunch，300 毫秒后退出。
6. 下次启动时 RemoveOld 删除 .old。

前端 updateStore 轮询 UpdateService.Status：检查或下载中每 0.5 秒一次，空闲时每 60 秒一次，启动后 6 秒取第一次。

### 设置

- 持久化路径：os.UserConfigDir()/CachePal/settings.json，取不到时回退到 ~/.cachepal/settings.json。
- LoadSettings 首次以默认值合并文件并执行迁移，随后返回互斥锁保护的内存快照副本；缺失或损坏时回退默认值。
- SaveSettings 原子写入成功后更新快照；外部手动修改配置需要重启才能载入。
- 性能缓存、快照索引与验证边界见 [性能优化记录](performance.md)。
- 已驱动行为的设置项：keepRecentDays、defaultMethod、customRulesDir、autoCheckUpdates。其余见 todo.md。

## 事件

由 internal/app/app.go 注册：task:error、task:scan:progress、task:scan:done、task:clean:start、task:clean:item、task:clean:done；sysmaint:uninstall:*（卸载后台扫描）；sysmaint:largefiles:* 与 sysmaint:duplicates:*（文件清理）；sysmaint:diskanalysis:progress / sysmaint:diskanalysis:done（磁盘空间分析，结果本体经 Result(scanID) 拉取）。

## 内置规则

builtin 规则位于 internal/core/rule/rules/：_shared（全局 protected 清单与 large_scan）、agents、browsers、generic、go、npm、pip、uv。
