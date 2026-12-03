# CachePal 在线更新本地测试脚本（Windows 实机）
# 作用：构建一个旧版本（被测）和一个新版本（更新包），在本机起一个更新源，
# 然后启动旧版本，让它自动发现新版本、下载、校验、替换、重启，并在下次启动清理 .old。
# 用法（在仓库根目录的 PowerShell 中运行）：
#   ./scripts/test-update.ps1                       # amd64
#   ./scripts/test-update.ps1 -Arch arm64          # arm64
#   ./scripts/test-update.ps1 -SkipBuild           # 已构建过，只重新生成 latest.json 并启动
#
# 更新源使用 http://127.0.0.1：客户端只对本机回环地址放行 http，公网仍强制 HTTPS。
param(
    [string]$OldVersion = '0.0.1',
    [string]$NewVersion = '0.1.1',
    [int]$Port = 8000,
    [ValidateSet('amd64', 'arm64')][string]$Arch = 'amd64',
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
Set-Location (Split-Path -Parent $PSScriptRoot)

# 测试目录放在用户目录下，避免权限问题
$testRoot = Join-Path $env:USERPROFILE 'cachepal-update-test'
$appDir   = Join-Path $testRoot 'app'     # 被测的旧版本
$serveDir = Join-Path $testRoot 'serve'   # 更新源：latest.json 与新版本安装包
New-Item -ItemType Directory -Force -Path $appDir, $serveDir | Out-Null

$assetName = "CachePal-windows-${Arch}.exe"
$oldExe    = Join-Path $appDir 'cachepal.exe'
$newExe    = Join-Path $serveDir $assetName
$base      = 'http://127.0.0.1:' + $Port

function Build-Version($version, $target, $arch) {
    # 通过 -ldflags 注入版本号，构建产物在 bin 目录下
    Write-Host ('构建版本 ' + $version + ' (' + $arch + ') ...')
    # EXTRA_TAGS=dev：正式构建忽略 CACHEPAL_UPDATE_FEED，测试脚本必须用 dev 构建。
    wails3 task windows:build ARCH=$arch CACHEPAL_VERSION=$version EXTRA_TAGS=dev
    if ($LASTEXITCODE -ne 0) { throw ('构建 ' + $version + ' 失败') }
    Copy-Item (Join-Path 'bin' 'cachepal.exe') $target -Force
}

if (-not $SkipBuild) {
    Build-Version $OldVersion $oldExe $Arch
    Build-Version $NewVersion $newExe $Arch
}

# 计算新版安装包的 SHA-256 和大小，生成 latest.json
# 注意：必须写成 UTF-8 无 BOM，Go 的 JSON 解析遇到 BOM 会报错
$sha  = (Get-FileHash $newExe -Algorithm SHA256).Hash.ToLower()
$size = (Get-Item $newExe).Length
$feed = [ordered]@{
    version = $NewVersion
    notes   = '## 测试更新' + [char]10 + '- 验证在线更新的检查、下载、替换与重启'
    url     = $base + '/'
    assets  = [ordered]@{
        $assetName = [ordered]@{
            url    = $base + '/' + $assetName
            size   = $size
            sha256 = $sha
        }
    }
}
$json = $feed | ConvertTo-Json -Depth 6
[System.IO.File]::WriteAllText((Join-Path $serveDir 'latest.json'), $json, (New-Object System.Text.UTF8Encoding($false)))
Write-Host ('已生成 latest.json，SHA-256 = ' + $sha)

# 启动本地更新源（需要本机安装 Python；没有的话可换成任何能返回 latest.json 和安装包的静态服务器）
$listening = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue
if (-not $listening) {
    Start-Process -FilePath 'python' -ArgumentList '-m', 'http.server', [string]$Port, '--bind', '127.0.0.1' -WorkingDirectory $serveDir -WindowStyle Hidden
    Start-Sleep -Seconds 2
}

# 以旧版本启动 CachePal，并指向本地更新源。
# 验证清单：检查更新 → 下载 → SHA-256 校验 → 替换 → 重启 → 下次启动删除 .old。
$env:CACHEPAL_UPDATE_FEED = $base + '/latest.json'
Write-Host ('启动旧版本 ' + $OldVersion + ' (' + $Arch + ')，更新源：' + $env:CACHEPAL_UPDATE_FEED)
Start-Process -FilePath $oldExe
