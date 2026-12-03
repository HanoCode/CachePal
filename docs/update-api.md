# CachePal 在线更新接口规范

客户端（CachePal 桌面应用）启动后会每天检查一次更新，也可以在顶栏点击“检查更新”手动检查。检查时请求下面的接口，据此判断是否有新版本、显示更新说明，并下载安装包。

## 1. 接口地址

    GET https://cachepal.ecod.cc/api/latest

- 必须是 HTTPS，不需要鉴权。
- 返回 HTTP 200，`Content-Type: application/json`，响应体不超过 1 MB。
- 任何非 200 状态都会被客户端当作检查失败，并显示错误信息，用户可以重试。
- 建议 `Cache-Control: no-cache` 或 `max-age=300`，让新版本能被及时发现。

测试时可以用环境变量 `CACHEPAL_UPDATE_FEED` 把客户端指向其它地址，**但该变量只在
`-tags dev` 的开发构建里生效**（正式构建固定使用编译期常量，避免同机程序或父进程
替换更新源）。仅当显式指向本机回环地址（`127.0.0.1` / `localhost` / `::1`）时允许
`http`，供 `scripts/test-update.sh` / `scripts/test-update.ps1` 做端到端验证；
公网地址一律强制 HTTPS。

安装包校验链路（客户端侧，依次执行，任一失败即丢弃并拒绝安装）：

1. 下载地址与重定向必须是 HTTPS（回环地址除外），重定向最多 5 次；
2. `assets` 缺少 `sha256` 直接拒绝；下载后比对 SHA-256；
3. 平台签名：Windows 用 Authenticode（`Get-AuthenticodeSignature` 必须为 `Valid`），
   macOS 解压后用 `codesign --verify --deep --strict` 并要求带 TeamIdentifier；
   发布方标识可通过构建参数钉住（`-X ...update.windowsPublisher` / `...update.macTeamID`），
   未钉住时只要求签名有效。

## 2. 响应字段

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| version | string | 是 | 最新版本号，形如 `0.1.0`，不带 `v` 前缀。 |
| notes | string | 否 | Markdown 格式的更新说明，显示在更新弹窗中。 |
| url | string | 否 | 发布页地址，供“前往下载页”按钮使用（无法自动替换时）。 |
| assets | object | 是 | 以文件名为键，值为下面的 Asset 对象。 |

Asset 对象：

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| url | string | 是 | 安装包的直接下载地址，客户端会跟随重定向。 |
| size | number | 否 | 字节数，下载进度的兜底值。 |
| sha256 | string | 是 | 64 位小写十六进制 SHA-256。缺失或不一致时，客户端拒绝安装。 |

## 3. 安装包文件名

`assets` 的键必须与下面的名字完全一致，客户端按本机系统和架构选取：

| 平台 | 文件名 |
| --- | --- |
| Windows x64 | `CachePal-windows-amd64.exe` |
| Windows ARM64 | `CachePal-windows-arm64.exe` |
| macOS Apple 芯片 | `CachePal-darwin-arm64.zip`（压缩包内是 `CachePal.app`） |
| macOS Intel | `CachePal-darwin-amd64.zip`（压缩包内是 `CachePal.app`） |

`.github/workflows/release.yml` 同时构建并发布 Windows amd64 与 arm64 两个安装包，`latest.json` 的 `assets` 包含两者；客户端按 `runtime.GOARCH` 选取。未列出的平台会提示“没有适用于本机的安装包”。客户端的命名逻辑由 `internal/update/assetNameFor` 与发布流水线共同维护，并有单测校验一致性。

## 4. 版本规则

- 版本号按 `主.次.修订` 比较。只有 `version` 新于客户端当前版本时才提示更新。
- 带预发布后缀的版本（如 `0.2.0-beta.1`）不会被自动提示；客户端开发构建（版本为 `dev`）也不检查更新。

## 5. 示例响应

    {
      "version": "0.1.0",
      "notes": "## 更新内容\n- 新增在线更新",
      "url": "https://github.com/HanoCode/CachePal/releases/tag/v0.1.0",
      "assets": {
        "CachePal-windows-amd64.exe": {
          "url": "https://github.com/HanoCode/CachePal/releases/download/v0.1.0/CachePal-windows-amd64.exe",
          "size": 12345678,
          "sha256": "替换为该文件的 64 位小写 SHA-256"
        },
        "CachePal-windows-arm64.exe": {
          "url": "https://github.com/HanoCode/CachePal/releases/download/v0.1.0/CachePal-windows-arm64.exe",
          "size": 12345600,
          "sha256": "替换为该文件的 64 位小写 SHA-256"
        }
      }
    }

注意：示例里的 `\n` 是 JSON 转义，实际返回时应是合法 JSON。

## 6. 部署方式

推荐方式：由 `.github/workflows/release.yml` 在打 `v*` tag 时生成 `latest.json` 并随 GitHub Release 上传。服务器的 `/api/latest` 直接返回这份文件的内容，二选一即可：

1. 反向代理：`/api/latest` 转发到 `https://github.com/HanoCode/CachePal/releases/latest/download/latest.json`。
2. 定时同步：服务器定时拉取上面的地址，保存为本地文件，`/api/latest` 直接返回该文件。

注意：`latest.json` 里的 `url` 与 `sha256` 必须与 Release 中的安装包一致，否则客户端会校验失败。

## 7. 发布检查清单

- tag 名为 `v` 加版本号（如 `v0.1.0`），且与 `build/config.yml` 中的版本号一致。
- Release 中有 `CachePal-windows-amd64.exe`、`CachePal-windows-arm64.exe` 和 `latest.json`，且 `latest.json` 的 `assets` 同时包含两个键。
- 用一台旧版本的客户端实际检查一次，确认能发现新版本、能下载、校验通过并能重启；`scripts/test-update.ps1` 可用 `-Arch arm64` 覆盖 ARM64 链路。
