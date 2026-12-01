#!/usr/bin/env bash
set -euo pipefail
echo "== CachePal Linux 卸载环境检查 =="
if command -v flatpak >/dev/null 2>&1; then
  echo "[OK] flatpak: $(flatpak --version)"
  flatpak list --app --columns=application,name,version,installation || true
else
  echo "[INFO] flatpak 未安装"
fi
if command -v snap >/dev/null 2>&1; then
  echo "[OK] snap: $(snap version | head -n 1)"
  snap list || true
else
  echo "[INFO] snap 未安装"
fi
for dir in "$HOME/Applications" "$HOME/AppImages"; do
  if [[ -d "$dir" ]]; then
    echo "[OK] AppImage 目录: $dir"
    find "$dir" -maxdepth 1 -type f -iname '*.appimage' -print
  else
    echo "[INFO] AppImage 目录不存在: $dir"
  fi
done
echo "启动 CachePal 后验证清单、残留、二次确认、卸载后重新扫描。"
