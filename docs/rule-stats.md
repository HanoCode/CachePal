# 规则命中率（rule stats）

规则命中率回答一个很具体的问题：**哪些规则真的扫出了东西，哪些只是躺在规则表里**。
统计完全保存在本机，不上传、不影响风险判定，也不改变任何清理决策。

## 口径

- **分母（scans）**：本次扫描中实际参与的规则。已按平台、系统缓存开关、分类勾选、
  默认关闭的 opt-in 规则过滤；被设置排除的规则不记一次「未命中」。
- **命中（hits）**：规则在本次扫描中量到了内容（字节数或条目数 > 0）。
- 命中取自 `scan.Plan.Measured`，即 **UI 尺寸/最近使用时间过滤之前** 的测量事实。
  临时把 `minItemMB` 调高不会把真实命中改写为未命中。
- 通用缓存根（`generic:*`）和用户自定义规则不进入这份按规则统计；前者不是用户可见的规则，
  后者没有稳定 ID。
- 只有 GUI 的常规扫描写入统计。CLI / MCP 的临时扫描 scope 与规则集不同，
  若混入分母会让命中率失去可比性；它们只读取这份统计。

## 存储

路径：`rule-stats.json`，与 `settings.json` / `scan-history.json` 同目录。
每条规则保存：

```json
{
  "ruleId": "npm-cache",
  "name": "npm 缓存",
  "scans": 12,
  "hits": 4,
  "hitRate": 0.3333,
  "bytes": 241172480,
  "items": 1830,
  "lastBytes": 67108864,
  "lastHitAt": "2026-12-02T01:00:00Z"
}
```

`hitRate` 由 core 计算（`hits / scans`），GUI / CLI / MCP 共用同一份结果。

## 使用

```bash
cachepal rules stats --top 10   # 按 hitRate 排序，只读
cachepal rules stats --all      # 不截断
```

MCP 中通过 `cachepal_rules {"stats":true}` 读取，不触发扫描。
GUI：侧栏「规则商店」顶部显示命中率概览；每条规则明细附 `命中 X/Y (N%)` 与最近一次体量。

## 为什么不把它接到清理决策

命中率低不等于规则有害：它可能只是对应工具没装、缓存被其他工具清掉，或用户长期不用。
规则体检（`rules lint`）负责判断规则是否腐烂；命中率只提供线索，不会自动禁用或删除规则。
