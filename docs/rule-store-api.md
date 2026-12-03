# CachePal 规则商店接口规范

客户端「规则商店 → 远程商店」会从这里拉取清单，按清单安装规则包。本文档面向
托管规则商店的人：官方源、自建站点或第三方规则作者。客户端实现见
`internal/services/rule_store.go`，发布工具见 `scripts/rulepack/rulepack.go`。

## 1. 数据源地址

| 场景 | 地址 |
| --- | --- |
| 官方（默认） | `https://raw.githubusercontent.com/HanoCode/CachePal/main/rules/registry.json` |
| 自建站点 | `https://<你的站点>/rules/registry.json`，或在设置里填 `https://<你的站点>/rules/` |
| 关闭远程商店 | 设置里填 `off`（只用内置规则与本地导入的包） |

- 设置项：设置 → 规则商店 → 规则清单地址；也可在规则商店页右上「清单地址」。
- **留空 = 使用官方源**。
- 地址以 `/` 结尾时视为「仓库目录」，客户端自动拼接 `registry.json`。
- 必须是 `https`；`http` 只对本机回环地址（`127.0.0.1`、`::1`、`localhost`）放行，
  重定向到 `http` 一律拒绝。
- 不需要鉴权，不支持自定义请求头。

## 2. 清单 registry.json

`GET /rules/registry.json`，HTTP 200、`Content-Type: application/json`，响应体 ≤ 1 MB。
建议 `Cache-Control: max-age=3600`；客户端 6 小时内使用本地缓存，用户点「刷新」时强制重拉。

```json
{
  "version": 1,
  "generatedAt": "2026-12-03T00:00:00Z",
  "revoked": ["bad-pack-id"],
  "packs": [
    {
      "id": "frontend-caches",
      "name": "前端工具缓存",
      "version": "1.2.0",
      "description": "pnpm / bun / esbuild / turbo 缓存",
      "author": "CachePal 官方",
      "url": "https://cachepal.ecod.cc/rules/packs/frontend-caches-1.2.0.zip",
      "sha256": "64 位小写十六进制",
      "ruleCount": 4,
      "homepage": "https://cachepal.ecod.cc/rules/frontend-caches",
      "minAppVersion": "0.2.0",
      "platforms": ["darwin", "linux", "windows"],
      "category": "devenv",
      "tags": ["前端", "pnpm"],
      "verified": true,
      "warnings": ["包含 ~/.pnpm-store，通常体积较大"]
    }
  ],
  "signature": {
    "alg": "ed25519",
    "key": "公钥指纹：sha256(公钥) 前 16 位十六进制",
    "sig": "base64(签名)"
  }
}
```

字段说明：

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `version` | 是 | 清单结构版本，当前为 `1`。 |
| `packs[]` | 是 | 规则包列表。`id` 必须匹配 `^[a-z0-9][a-z0-9._-]{1,63}$`，重复 ID 只保留第一条。 |
| `packs[].name` | 否 | 显示名；缺失时用 `id`。 |
| `packs[].version` | 是 | 点分数字版本，客户端据此判断「有更新」。 |
| `packs[].url` | 是 | 规则包下载地址，必须是 https（本机回环除外）。 |
| `packs[].sha256` | 是 | 64 位十六进制；**缺失或长度不对直接拒绝安装**，不做降级。 |
| `packs[].minAppVersion` | 否 | 最低客户端版本（不带 `v`）。低于该版本的客户端不显示安装按钮，直接安装也会被拒绝。用于规则里出现新字段时保护老客户端。 |
| `packs[].platforms` | 否 | `darwin` / `linux` / `windows`；空 = 全平台。不匹配的包在对应系统上禁止安装。 |
| `packs[].verified` | 否 | 表示由 CachePal 官方发布：显示「官方」徽标，安装后**直接启用**。未标记的包为「第三方」，安装后**先停用**，用户确认启用后才参与扫描。 |
| `packs[].category` / `tags` | 否 | 展示与筛选。 |
| `packs[].warnings` | 否 | 安装确认弹窗中逐条展示。 |
| `revoked` | 否 | 已撤回的包 ID：不再允许安装或更新，已安装的在列表里标「已撤回」，仍可停用/卸载。 |
| `signature` | 否 | 清单签名，见第 5 节。 |

**兼容性约定**：新增字段一律可选。客户端会忽略不认识的字段，因此可以先发布清单，
再逐步升级客户端。

## 3. 规则包格式

zip，体积 ≤ 16 MB，文件数 ≤ 64，单文件 ≤ 1 MB，结构固定为：

```
manifest.json
rules/<任意名>.toml      ← 只允许单层 rules/ 目录
```

- 其他任何文件（README、图片、脚本、二级目录）都会导致整包被拒绝；
- 不允许路径穿越（`../`、绝对路径、盘符）与符号链接；
- `manifest.json`：

  ```json
  {
    "id": "frontend-caches",
    "name": "前端工具缓存",
    "version": "1.2.0",
    "description": "...",
    "author": "...",
    "ruleCount": 4
  }
  ```

  **`manifest.id` 必须与清单条目的 `id` 完全一致**，否则拒绝安装。

规则文件沿用内置规则的 TOML schema（`internal/core/rule/rule.go`），但有两条额外限制：

1. **禁止 `command` 字段**：远程规则只描述路径与展示用 `guide`，安装时和每次载入时
   都会检查，含 `command` 的包整体拒绝。
2. **规则 `id` 建议以 `<包ID>/` 开头**：所有启用包合并进同一个注册表，不同包使用
   相同 ID 时后加载的会覆盖先加载的。发布工具会强制这一前缀。
3. 规则与内置规则同 ID 时**默认不覆盖**；只有用户在设置里开启「允许修改内置规则」
   才会生效，安装预览里会列出这些冲突。

安装后客户端还会再解析一次（防止绕过安装直接改文件），失败则该包被跳过并在界面提示。

## 4. 发布与自建源

### 4.1 用发布工具（推荐）

```bash
# 1. 写源码：rules-packs/<id>/pack.json + rules/*.toml
# 2. 构建 + 校验 + 生成清单
go run scripts/rulepack/rulepack.go build \
    -src rules-packs -out rules \
    -pack-url https://cachepal.ecod.cc/rules/packs

# 3. 校验产物（含 sha256、manifest.id、规则校验）
go run scripts/rulepack/rulepack.go verify -out rules

# 4. 签名（见第 5 节）
go run scripts/rulepack/rulepack.go sign -out rules -key ~/.cachepal/rulepack.key
```

`build` 会强制：包 ID 合法、规则 ID 带 `<包ID>/` 前缀、无 `command`、通过
`rule.Registry.Validate`、zip 内时间戳固定（同样输入得到同样 sha256，便于
产物进 CDN 永久缓存）。

### 4.2 只托管静态文件

不需要任何服务端代码：把 `registry.json` 与 `packs/` 两个目录放到任意静态托管
（对象存储 + CDN 亦可）。第三方提供网站时，对方只需要满足：

1. 清单与包均可匿名 `GET`，https；
2. `sha256` 与实际文件一致；
3. 包结构符合第 3 节；
4. 响应体大小在上限内，清单建议 `max-age=3600`。

用户在本机设置里填入对方的清单地址即可接入；「恢复官方源」可一键切回。

### 4.3 GitHub 托管

把 `rules/registry.json` 提交进仓库，规则包上传到 Release，
`-pack-url https://github.com/<owner>/<repo>/releases/download/<tag>`，客户端用 raw 直链
读清单。注意 raw.githubusercontent 在国内部分网络不稳定，正式分发建议换官网或 CDN。

## 5. 清单签名

`sha256` 只能防下载出错；清单本身若被篡改，客户端会照单安装被替换的包。签名把
清单内容绑定到官方私钥：

- 算法：Ed25519；
- 断言内容：**去掉 `signature` 字段后，按客户端结构体重新编码的紧凑 JSON**
  （`json.Marshal`，字段顺序为结构体顺序，`omitempty` 字段为空时省略）；
  因此签名与文件缩进、键顺序无关，但**客户端与发布工具必须用同一份结构体**。
  `scripts/rulepack` 与 `internal/services` 的定义保持一致，并有交叉校验测试
  （`TestCatalogSigningAssertionMatchesPublishedShape`）；
- `signature.key` 是公钥指纹 `sha256(公钥)` 的前 16 位十六进制；
- 客户端策略：
  - 清单带 `signature` → **必须验过**，否则整份清单丢弃并回退缓存；
  - 清单不带 `signature` → 编译时钉住了公钥的构建**拒绝使用**；
  - 未钉公钥的构建（社区自编译）只接受**官方默认地址**或**本机回环地址**上的
    无签名清单；用户自填的任意地址必须带签名。理由：自填地址被篡改时，清单里的
    `sha256` 会一起被篡改，签名是唯一能挡住投毒的机制。
  - 钉住的公钥**格式错误**时 fail-closed（拒绝所有清单），不再退化为「不验签」。

钉住公钥：`scripts/rulepack keygen -pin` 输出的
`-X github.com/HanoCode/CachePal/internal/services.defaultRuleStorePublicKey=...`
加入构建参数。**一旦发版就不能再换**：密钥泄漏只能靠新版客户端换公钥。

## 6. 客户端的安装流程

1. 拉清单（缓存 TTL 6 小时）→ 验签 → 落缓存；
2. 用户点「安装」→ 下载 zip 到临时文件 → 校验 sha256（缺失即拒绝）；
3. 解压校验：路径白名单、禁软链、`manifest.id == 清单 id`、禁 `command`、
   `Registry.Validate`；
4. **预览**（推荐先在详情里点安装，弹窗展示）：展开 `~`、经 safety 判定、
   只测量用户目录下真实存在的目标，列出规则、路径与体积；
5. 写入 `~/.cachepal/rule-packs/<id>/`：先写 `<id>.stage`，旧版本改名为
   `<id>.old`，再原子改名；任一步失败旧版本仍在原位；
6. 写台账 `~/.cachepal/rule-packs/index.json`：官方包默认启用，第三方与本地
   导入的包默认停用。

## 7. 发布检查清单

- [ ] `rulepack build` 与 `rulepack verify` 均无错误；
- [ ] `manifest.id`、清单 `id`、下载文件名里的 id 三者一致；
- [ ] 规则 `id` 带 `<包ID>/` 前缀，没有 `command`；
- [ ] 每个包在新旧两个客户端版本上各安装一次：预览路径正确、安装后规则列表多出
      对应条目、卸载后恢复；
- [ ] 若启用签名：用带公钥的构建实测「正常清单通过、篡改 sha256 被拒」；
- [ ] 撤回旧的坏包时，把它加入 `revoked` 而不是直接删清单——直接删会让已安装的
      用户看不到撤回提示。
