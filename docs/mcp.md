# CachePal MCP Server

CachePal 通过 Model Context Protocol 把「能清什么、为什么能清、清完会怎样」交给 AI agent，
但**不把删除权交出去**。agent 可以扫描、计划、解释，真正执行时仍然要过 core 的
`policy → risk → veto → identity → trash` 闸门。

## 1. 启动

```bash
cachepal mcp          # 在 stdio 上运行，供客户端拉起
cachepal mcp config   # 打印客户端配置，不写任何文件
```

`mcp` 子命令不读 flag，stdout 只承载 JSON-RPC。所有诊断信息走 stderr，
因此不会污染协议流。

## 2. 接入客户端

推荐从 GUI「设置 → AI 接入」或 `cachepal mcp config` 复制配置，两者输出同一份内容。

**默认只能扫描与规划。** 删除能力需要在「AI 接入」面板里显式开启「允许 agent 删除」，
开启后配置片段会多一个 `env`，把一次性的会话 nonce 交给 MCP server：

```json
{
  "mcpServers": {
    "cachepal": {
      "command": "/Applications/CachePal.app/Contents/MacOS/cachepal",
      "args": ["mcp"],
      "env": { "CACHEPAL_MCP_GRANT": "<开启授权后生成的 nonce>" }
    }
  }
}
```

Codex（`~/.codex/config.toml`）：

```toml
[mcp_servers.cachepal]
command = "/Applications/CachePal.app/Contents/MacOS/cachepal"
args = ["mcp"]

[mcp_servers.cachepal.env]
CACHEPAL_MCP_GRANT = "<开启授权后生成的 nonce>"
```

未授权时没有 `env` 段：`cachepal_scan / plan / explain / rules / projects / attribution /
history` 照常可用，`cachepal_clean` 一律返回「MCP 删除权限未开启」。授权 24 小时
过期，可随时关闭；改变授权后需要重启客户端并重新复制配置。

## 3. 工具

| 工具 | 读/写 | 作用 |
| --- | --- | --- |
| `cachepal_scan` | 只读 | 扫描候选，返回体量、风险、是否可再生、影响说明 |
| `cachepal_plan` | 只读 | 生成计划与 `planToken`，每项带 `clean` / `needsReview` / `blocked` 判定与理由 |
| `cachepal_explain` | 只读 | 解释单条规则：风险语义、重建成本、是否影响登录态、官方命令 |
| `cachepal_clean` | **写** | 唯一会删除的工具，移入系统回收站，可撤销 |
| `cachepal_projects` | 只读 | 按项目汇总构建缓存并附 git 状态（未提交 / 未推送 / 闲置天数）与 verdict |
| `cachepal_attribution` | 只读 | 空间归因：已用 / 可清理 / 受保护 / 未归因与覆盖率 |
| `cachepal_rules` | 只读 | 规则目录；`lint=true` 返回规则体检，`stats=true` 返回本地规则命中率 |
| `cachepal_history` | 只读 | 历次扫描摘要 + 崩溃中断、仍可 `undo` 的任务 |

### 3.1 典型会话

```
用户：帮我看看 Claude Code 占了多少空间

agent → cachepal_scan {"scope": ["~/"]}
        ← 候选列表，按体量降序，含 risk/impact

agent → cachepal_explain {"ruleId": "claude-sessions"}
        ← "sensitive: session history…"; verdict=needsReview

agent → cachepal_plan {"risks": ["safe"]}
        ← planToken, 计划项, selectedBytes

agent → cachepal_clean {"ruleIds": [...], "confirm": true, "planToken": "..."}
        ← 每项 action/freedBytes/skipped，reclaimed 汇总
```

## 4. 安全模型

MCP 层不新增任何删除通道，只在既有闸门之上补**调用方约束**。调用方是一个
可能被提示注入的 agent，因此「让它自己填参数」不能算作用户确认：所有删除
参数都只是 agent 的声明，真正的授权来自 agent 接触不到的地方。

1. **用户授权（必要）。** `cachepal_clean` 只认 GUI「AI 接入」写入的授权文件
   `mcp-grant.json`（0600、HMAC 签名、24h 过期、绑定会话 nonce）。没有授权时
   工具直接拒绝；授权可选「规则白名单」与「单次体积上限」。agent 无法自行创建
   或修改这份授权。
2. **风险范围。** `sensitive`（会话历史）、`measure_only`（模型权重）、
   `protected`、`unknown` **永远不由 MCP 删除**——它们需要 GUI 的二次确认，
   MCP 没有那个确认入口。agent 应把这类项交回用户。
3. **`planToken` 必填（含 safe 项）。** token 由 `cachepal_plan` 签发，15 分钟过期，
   进程退出即失效。执行前用当前扫描结果复核：某项体量增长超过 10% + 1MB、
   计划中的项已消失，或候选的执行路径不在 token 覆盖范围内，即返回
   `stateChanged` 并要求重新计划。
4. **dry-run 免费。** `confirm` 缺省为 false，此时只返回将删什么，不要求授权与 token。

除此之外，以下约束由 core 强制执行，MCP 无法绕过：

- `protected` / `unknown` 风险在 `clean.Execute` 第一步就被拒绝；
- `measure_only`（模型权重、共享 blob）需要 `confirmMeasure=true` 才进入执行器；
- `no_path_delete` 的系统位置只给 `guide` 命令，永不按路径删除；
- 删除前做 TOCTOU 身份复检，漂移的路径单独跳过；
- 归属 agent 正在运行时，veto 会拒绝清理（dry-run 也走这条闸门）。

## 5. 已知边界

- **单会话状态**：token 存在进程内存里。客户端重启后必须重新 `plan`，
  这是有意的——重启后的旧计划不该继续有效。
- **不写扫描历史**：MCP 扫描不会写 `scan-history.json`，避免与 GUI 并发写同一份文件。
  agent 的历史在 `cachepal_history` 里读，但看不到 agent 自己的扫描。
- **全盘扫描较慢**：`scope` 缺省读设置里的 `scanRoots`；都没配置时会扫全盘，
  在慢盘上可能接近 10 分钟上限。agent 应优先传具体目录。
- **GUI 入口**：设置页 →「AI 接入」展示可直接复制的配置。GUI 主程序本身
  即为 MCP server（`CachePal mcp`），不需要额外构建 CLI。

## 6. 调试

```bash
# 手工握手
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
  | cachepal mcp
```

协议层错误（方法不存在、参数非法）走 JSON-RPC `error`；工具执行失败走
`result.isError=true`，让模型能读到失败原因继续推理，而不是让整个会话失败。
