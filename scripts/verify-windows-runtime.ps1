# CachePal Windows 运行时验证脚本（需在 Windows 实机 PowerShell 执行）
# 只读预检系统状态，不修改注册表、启动项、进程或任何文件；随后打印手动验证清单。
# 用法：
#   ./scripts/verify-windows-runtime.ps1
#   ./scripts/verify-windows-runtime.ps1 -Json     # 机器可读输出（便于附到验证报告）
param([switch]$Json)

$ErrorActionPreference = 'Continue'
$results = @()

function Add-Result($module, $item, $ok, $detail) {
    $script:results += [pscustomobject]@{ Module = $module; Item = $item; OK = [bool]$ok; Detail = [string]$detail }
}

function Test-RegRoot($path) {
    if (-not (Test-Path $path)) { return @{ OK = $false; Detail = '不可访问或不存在' } }
    $props = Get-ItemProperty -Path $path -ErrorAction SilentlyContinue
    $n = 0
    if ($props) { $n = ($props.PSObject.Properties | Where-Object { $_.Name -notlike 'PS*' }).Count }
    return @{ OK = $true; Detail = "可读，值/子项约 $n 个" }
}

# 1. 注册表：卸载清单与启动项来源
$uninstallRoots = @(
    'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall',
    'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall',
    'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall'
)
foreach ($root in $uninstallRoots) {
    $r = Test-RegRoot $root
    Add-Result '注册表/卸载清单' $root $r.OK $r.Detail
}
$runRoots = @(
    'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run',
    'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Run'
)
foreach ($root in $runRoots) {
    $r = Test-RegRoot $root
    Add-Result '启动项' $root $r.OK $r.Detail
}

# 2. 进程枚举（进程页数据源）
try {
    $procs = @(Get-Process -ErrorAction Stop)
    Add-Result '进程' 'Get-Process' $true "枚举到 $($procs.Count) 个进程"
} catch {
    Add-Result '进程' 'Get-Process' $false $_.Exception.Message
}

# 3. 系统瘦身：候选目标是否存在（只统计，不清理）
$slimTargets = @(
    'C:\hiberfil.sys',
    'C:\pagefile.sys',
    'C:\Windows\WinSxS',
    (Join-Path $env:LOCALAPPDATA 'Packages'),
    (Join-Path $env:LOCALAPPDATA 'Docker\wsl')
)
foreach ($p in $slimTargets) {
    $exists = Test-Path -LiteralPath $p -ErrorAction SilentlyContinue
    Add-Result '系统瘦身' $p $true ("存在={0}（只读统计，未清理）" -f $exists)
}

# 4. 系统优化：任务 9 使用的 HKCU 键可读
$optRoots = @(
    'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced',
    'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize',
    'HKCU:\Software\Microsoft\Windows\CurrentVersion\Privacy',
    'HKCU:\Control Panel\Desktop'
)
foreach ($root in $optRoots) {
    $r = Test-RegRoot $root
    Add-Result '系统优化' $root $r.OK $r.Detail
}

# 5. 软件信息库：本地配置目录 + 更新源连通性
$cfgDir = Join-Path $env:APPDATA 'CachePal'
Add-Result '软件信息库' $cfgDir (Test-Path $cfgDir) '应用配置目录（首次启动后生成）'
try {
    $feedUrl = 'https://cachepal.ecod.cc/api/latest'
    $resp = Invoke-WebRequest -Uri $feedUrl -Method Head -TimeoutSec 8 -UseBasicParsing -ErrorAction Stop
    Add-Result '软件信息库' $feedUrl $true "HTTP $($resp.StatusCode)"
} catch {
    Add-Result '软件信息库' '更新源' $true ("未连通（离线可继续验证内置库）：{0}" -f $_.Exception.Message)
}

# 6. 更新链路：残留文件检查
$binDir = Join-Path (Split-Path -Parent $PSScriptRoot) 'bin'
foreach ($suffix in @('.old', '.new')) {
    $p = Join-Path $binDir "cachepal.exe$suffix"
    Add-Result '更新链路' $p (-not (Test-Path -LiteralPath $p)) '不应残留（RemoveOld 在启动时清理）'
}

if ($Json) {
    $results | ConvertTo-Json -Depth 4
} else {
    Write-Host '== CachePal Windows 运行时预检（只读） =='
    $results | Format-Table -AutoSize Module, Item, OK, Detail
    $bad = @($results | Where-Object { -not $_.OK })
    Write-Host ("预检通过 {0}/{1} 项" -f ($results.Count - $bad.Count), $results.Count)
    Write-Host ''
    Write-Host '== 手动验证清单（需在 GUI 中逐项确认） =='
    Write-Host '  1. 应用管理页：Windows 应用可执行卸载（调用官方卸载器 → 残留入回收站 → 可撤销）。'
    Write-Host '  2. 启动项页：HKCU Run 项可禁用/启用并撤销；HKLM 与系统项保持只读。'
    Write-Host '  3. 系统优化页：显示 23 项 Windows HKCU 优化，勾选后可生效并恢复默认。'
    Write-Host '  4. 注册表/系统瘦身/进程页：只读取值正确，删除或引导前均需二次确认。'
    Write-Host '  5. 软件信息库：加载内置 cask/winget 元数据，在线更新可拉取新数据包。'
    Write-Host '  6. 更新链路：运行 ./scripts/test-update.ps1（可加 -Arch arm64），确认检查→下载→校验→替换→重启→删除 .old。'
    Write-Host '  7. 状态看板：网络上下行速率有真实读数，健康分随采样更新。'
}
