$ErrorActionPreference = "Stop"
Write-Host "== CachePal Windows 卸载环境检查 =="
$roots = @(
  "HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall",
  "HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall",
  "HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall"
)
foreach ($root in $roots) {
  if (Test-Path $root) {
    Write-Host "[OK] $root"
    Get-ChildItem $root -ErrorAction SilentlyContinue | ForEach-Object {
      $item = Get-ItemProperty $_.PSPath -ErrorAction SilentlyContinue
      if ($item.DisplayName) { Write-Output ("{0} | {1} | {2}" -f $item.DisplayName, $item.DisplayVersion, $item.Publisher) }
    }
  } else { Write-Host "[INFO] 不可访问或不存在: $root" }
}
Write-Host "启动 CachePal 后验证注册表清单、残留和系统官方卸载引导。"
