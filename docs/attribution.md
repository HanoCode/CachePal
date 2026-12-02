# 空间归因账本

清理工具最容易失去信任的时刻，不是删错了东西，而是**清完之后用户发现磁盘还是满的**。
归因账本的作用是提前说清楚这件事：CachePal 只解释磁盘的一部分，剩下的是系统、
应用、媒体和文档，不是缓存。

```bash
cachepal attribution [--scope ~/,/Volumes/Data]
```

## 1. 输出

```json
{
  "volume": { "path": "/", "totalBytes": 994662584320, "usedBytes": 736000000000, "freeBytes": 258662584320 },
  "volumeKnown": true,
  "attributedBytes": 128849018880,
  "reclaimableBytes": 38654705664,
  "lockedBytes": 90194313216,
  "unattributedBytes": 607150981120,
  "byRisk": { "safe": 30064771072, "confirm": 8589934592, "measure_only": 81506864128, "protected": 8589934592 },
  "byCategory": { "agent": 96636764160, "devenv": 30064771072, "system": 2147483648 },
  "segments": [
    { "key": "reclaimable", "label": "可清理", "bytes": 38654705664 },
    { "key": "locked", "label": "受保护/仅测量", "bytes": 90194313216 },
    { "key": "unattributed", "label": "未归因", "bytes": 607150981120 }
  ],
  "coverage": 0.175
}
```

## 2. 口径

| 字段 | 含义 |
| --- | --- |
| `attributedBytes` | 所有被规则命中的字节，含不可清理项 |
| `reclaimableBytes` | `selectable` 且**不是** `measure_only` 的部分，即「现在就能清」的上限 |
| `lockedBytes` | `protected` / `unknown` / `measure_only`。`measure_only` 虽然可选，但删除要二次确认，因此归到受保护侧 |
| `unattributedBytes` | `已用 - 已归因`，下限 0 |
| `coverage` | `已归因 / 已用`，夹在 `[0,1]` |

容量口径：macOS/Linux 用 `statfs`，已用取 `(Blocks - Bfree) * Bsize`，可用取
`Bavail * Bsize`。两者不同源，混用会算出「已用 + 可用 > 总量」。Windows 用
`GetDiskFreeSpaceEx`。

## 3. 为什么未归因总是很大

这是**正常且必要**的。CachePal 只认「缓存类」路径：AI 工具会话、构建产物、
包管理器缓存、系统缓存。用户的照片、视频、文档、应用本体、系统文件都不在
规则覆盖内，它们本来就应该占据大头。

账本的价值在于把这个比例摆出来：

- 覆盖率 20%、可清理 36G —— 用户知道「清完能拿回 36G，剩下 600G 不是缓存」，
  不会误以为工具没用；
- 覆盖率 80% 但可清理只有 2G —— 说明缓存已经被清得差不多了，
  再清也挤不出空间，该去看大文件/重复文件；
- `lockedBytes` 很大 —— 通常是模型权重（`measure_only`），
  这部分需要用户自己去 Ollama / HuggingFace 管理，工具不代劳。

## 4. 边界

- **只统计单卷**：卷由扫描范围推断（第一个存在的根，否则主目录）。
  跨卷扫描时 `attributed` 可能超过该卷 `used`，此时未归因归零、覆盖率夹到 1。
- **逻辑大小口径**：`SizeBytes` 来自扫描的 `st_size` 累加，不扣稀疏/克隆/硬链接。
  真实可释放量见 `internal/core/diskusage`，归因账本刻意不做这层换算，
  否则「已归因」会和「能释放多少」混为一谈。
- **扫描期间文件变化**会让数字有轻微漂移，不影响结论。
- **GUI 已接入**：深度清理页的磁盘条下方展示三段占比与覆盖率。GUI 卡片从
  现有 `ScanSummary` 计算（不新增后端调用）；CLI / MCP 走 `core/attribution`，
  两者口径一致（可清理 / 已归因其他 / 未归因）。
