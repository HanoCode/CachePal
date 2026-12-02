# 项目级缓存清理（git 感知）

`node_modules`、`target`、`.next/cache` 这类缓存不是按规则聚合的，而是按**项目**聚合的。
CachePal 用项目维度重新组织它们，并在清理前读取 git 状态，回答一个问题：
**现在删掉这个项目的构建缓存，会不会让用户丢掉正在做的工作？**

## 1. 只读报告

```bash
cachepal projects [--roots ~/code,~/work] [--min-mb 50]
```

输出（截断）：

```json
{
  "roots": ["/Users/me/code"],
  "projects": [
    {
      "root": "/Users/me/code/app",
      "name": "app",
      "totalBytes": 1288490188,
      "caches": [
        { "ruleId": "proj-next-cache", "path": ".../app/.next/cache", "sizeBytes": 314572800 }
      ],
      "git": { "isRepo": true, "branch": "main", "dirty": true, "dirtyFiles": 2, "ahead": 0, "idleDays": 0 },
      "verdict": "review",
      "reason": "2 tracked files modified but not committed"
    }
  ],
  "totalBytes": 1288490188,
  "safeBytes": 0,
  "countsByVerdict": { "review": 1 }
}
```

`--roots` 缺省使用规则里声明的 `discover_roots`（`~/code`、`~/Developer`、
`~/Documents/GitHub`、`~/projects`、`~/src`、`~/dev`、`~/source/repos`）。

## 2. verdict 的含义

| verdict | 含义 | 默认是否清理 |
| --- | --- | --- |
| `clean` | 无未提交改动、无未推送提交、且最近 3 天没有提交 | 是 |
| `review` | 有未提交改动 / 未推送提交 / 近期活跃，或不是 git 仓库 | 否，需 `--include-review` |
| `blocked` | git 状态无法判定（git 缺失、目录不可读、命令超时） | 永不 |

判断口径：

- **只看已跟踪文件**（`git status -uno`）。未跟踪文件里通常就是刚生成的构建产物，
  把它们算成「有改动」会让每个项目都变成 dirty。
- **「活跃」定义为 3 天内有提交**。活跃仓库的缓存删了会立刻让下一次构建变慢，
  这是用户最可能后悔的场景。
- **`blocked` 是失败关闭**：读不到 git 状态时不猜，直接不允许批量清理。

> 缓存本身永远可再生，`verdict` 判断的不是「删除是否安全」（那是 core 风险模型的事），
> 而是「用户是否可能正在依赖这份构建状态」。

## 3. 清理

```bash
cachepal projects purge [--roots ...] [--only /path/a,/path/b] \
                        [--include-review] [--yes]
```

- 缺省 dry-run，并且**dry-run 也走真实执行器**：policy、agent veto、hook 预检都会跑，
  只是不移动文件。因此预览里的 `error` 就是真执行时会遇到的错误。
- `--only` 指定项目根，只处理这些项目。
- 删除走 `policy → risk → veto → identity(TOCTOU) → trash`，和 GUI 完全同一条链路。
- 输出逐项 `action` / `freedBytes` / `skipped` / `error`，以及 `reclaimed` 汇总。

## 4. MCP

Agent 通过 `cachepal_projects` 读同一份报告（每个项目最多带 6 个缓存目录），
再用 `cachepal_clean` 执行——项目规则的风险是 `confirm`，所以必须带 `planToken`。
`blocked` 的项目不会被任何工具清理。

## 5. 已知边界

- **不处理 `cohort_with`**：部分规则要求同批清理（如 Codex 会话 + 索引），
  项目清理目前逐目录处理，不展开 cohort。遇到这类规则请走深度清理。
- **不进入 `node_modules` 内部**：发现器跳过依赖目录，`node_modules/.cache`
  这类嵌套缓存由规则直接拼接路径覆盖，不做递归发现。
- **GUI 已接入**：侧栏「分析 → 项目缓存」。GUI 与 CLI 共用 `core/projects.Purge`，
  安全过滤只有一份；勾选「需确认」项目会自动打开 `includeReview`。
- **git 调用有 3 秒上限**：网络文件系统上的大仓库可能返回 `blocked`，
  这是有意的失败关闭。
