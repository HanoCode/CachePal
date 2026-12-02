# 规则体检（rules lint）

103 条规则是随工具版本一起长大的。某个 agent 改了缓存目录、某个包管理器换了路径、
某个系统组件被移除——规则就悄悄失效了。失效的规则不会报错，只会让扫描结果越来越少，
而用户和开发者都看不出原因。

```bash
cachepal rules lint [--strict] [--home <目录>]
cachepal rules list [--risk safe] [--category agent] [--all]
```

## 1. 检查什么

| 检查 | code | 严重度 |
| --- | --- | --- |
| 路径字面前缀是否存在 | `pathGone` / `pathMissing` | warn / info |
| 是否有任何可执行目标 | `noTarget` | error |
| 重复的规则 id | `duplicateId` | error |
| exclude 与 paths 完全相同（永远清不到东西） | `excludeAll` | error |
| 命令型规则缺命令 | `missingCommand` | error / warn |
| impact 为空 | `noImpact` | warn |
| 路径落在受保护位置 | `protectedPath` | warn |
| 当前平台不适用 | `otherPlatform` | info |

`--strict` 在存在 error 级问题时返回退出码 6，可直接接进 CI。

## 2. 两个关键判断

### 2.1 跨平台路径不能误判

一条规则常同时声明 macOS / Windows / Linux 三套路径：

```toml
paths = ["~/.cache/google-chrome", "~/Library/Caches/Google/Chrome", "~/AppData/Local/Google/Chrome/User Data/Cache"]
```

在 macOS 上，后两条不该被判成失效。lint 按路径形态推断平台
（`AppData`/盘符 → windows；`~/Library`、`/Users/`、`com.apple` → darwin；
`/var/`、`/etc/`、`/usr/` → linux），只检查与当前平台一致的路径。

这条启发式必须把 macOS 的 `/var/folders/...`、`/private/var/...` 先判成 darwin，
否则临时目录下的路径会被误当成 Linux 路径跳过。

### 2.2 「工具没装」≠「规则腐烂」

| 情况 | 判定 | code |
| --- | --- | --- |
| 路径缺失，最近的存在的祖先是 home 或 `~/.cache`、`~/Library/Caches`、`~/.config` | 工具没装，正常 | `pathMissing` (info) |
| 路径缺失，但最近的存在的祖先是具体的工具目录（如 `~/.claude`） | 工具装过、缓存位置变了 → 规则需要更新 | `pathGone` (warn) |

判据是「最近的存在的祖先是否具体」。这样 `~/.cache/google-chrome`（Chrome 没装）
不会报警，而 `~/.claude/logs`（Claude 装了、但 logs 目录没了）会。

## 3. 当前基线（2026-12-02，macOS）

```
total 107  applicable 91  withTargets 50  withoutTargets 41
severity: info 51, warn 23, error 0
codes:    pathGone 21, pathMissing 35, otherPlatform 16, missingCommand 2
```

- **error 为 0**：内置规则没有结构性错误，`--strict` 可安全接进 CI。
- **21 条 `pathGone`** 是真实的规则腐烂信号，例如
  `agent-codex-snapshots`（`~/.codex/shell-snapshots`）、
  `agent-codex-cache`（`~/.codex/cache`）、`agent-claude-logs`（`~/.claude/logs`）。
  这类规则需要人工确认工具的新布局后再改路径或删除。
- **41 条无目标**大多是对应工具没装（Chrome、Edge、Firefox、Ollama、CocoaPods 等），
  属于正常状态。

## 4. 边界

- **只查字面前缀**，不展开通配符。`~/.claude/projects/**/*.jsonl` 只检查
  `~/.claude/projects` 是否存在；目录在、当前没有匹配文件，视为正常（缓存被清空）。
- **不做命中率统计**：需要在每次扫描后持久化 per-rule 计数，属于另一条改动。
  现在的替代信号是 `cachepal scan` 的实际输出。
- **平台推断是启发式**：`/usr/local` 这类跨平台路径可能被误判，属于已知取舍。
- 体检不扫全盘，只做 `stat`，毫秒级。
