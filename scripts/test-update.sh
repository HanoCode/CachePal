#!/usr/bin/env bash
# CachePal 在线更新本地测试脚本（Windows 上用 Git Bash 运行）。
# 作用：构建旧版本（被测）与新版本（更新包），在本机起一个更新源，
# 然后启动旧版本，让它自动发现新版本、下载、替换并重启。
#
# 用法（在仓库根目录的 Git Bash 中）：
#   bash scripts/test-update.sh                 # 构建两个版本并启动
#   bash scripts/test-update.sh --skip-build    # 已构建过，只重新生成 latest.json 并启动
#   bash scripts/test-update.sh --stop          # 停止本地更新源
#   OLD_VERSION=0.0.1 NEW_VERSION=0.1.1 PORT=8000 bash scripts/test-update.sh

set -euo pipefail

OLD_VERSION="${OLD_VERSION:-0.0.1}"
NEW_VERSION="${NEW_VERSION:-0.1.1}"
PORT="${PORT:-8000}"
SKIP_BUILD=0
STOP=0
for arg in "$@"; do
  case "$arg" in
    --skip-build) SKIP_BUILD=1 ;;
    --stop) STOP=1 ;;
    *) echo "未知参数：$arg" >&2; exit 2 ;;
  esac
done

TEST_ROOT="${HOME}/cachepal-update-test"
APP_DIR="$TEST_ROOT/app"       # 被测的旧版本
SERVE_DIR="$TEST_ROOT/serve"   # 更新源：latest.json 与新版本安装包
PID_FILE="$TEST_ROOT/server.pid"
LOG_FILE="$TEST_ROOT/server.log"
ASSET="CachePal-windows-amd64.exe"
BASE="http://127.0.0.1:$PORT"
REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

stop_server() {
  if [ -f "$PID_FILE" ]; then
    kill "$(cat "$PID_FILE")" 2>/dev/null || true
    rm -f "$PID_FILE"
    echo "已停止本地更新源"
  else
    echo "没有记录的更新源进程"
  fi
}

if [ "$STOP" -eq 1 ]; then
  stop_server
  exit 0
fi

# 本脚本只为 Windows（Git Bash）设计：替换 exe 的逻辑只在 Windows 上有意义。
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) ;;
  *) echo "本脚本需要在 Windows 的 Git Bash 中运行" >&2; exit 1 ;;
esac

command -v wails3 >/dev/null 2>&1 || { echo "找不到 wails3，请先安装 Wails CLI" >&2; exit 1; }
command -v cygpath >/dev/null 2>&1 || { echo "找不到 cygpath，请确认使用的是 Git Bash" >&2; exit 1; }
# 注意：Windows 自带的 python 可能只是应用商店的占位命令，需要是真正安装的 Python
PYTHON="$(command -v python3 || command -v python || true)"
[ -n "$PYTHON" ] || { echo "找不到 python / python3，用于启动本地更新源" >&2; exit 1; }

mkdir -p "$APP_DIR" "$SERVE_DIR"
cd "$REPO_ROOT"

build_version() {
  local version="$1" target="$2"
  echo "构建版本 $version ..."
  # EXTRA_TAGS=dev：正式构建忽略 CACHEPAL_UPDATE_FEED，测试脚本必须用 dev 构建。
  wails3 task windows:build ARCH=amd64 CACHEPAL_VERSION="$version" EXTRA_TAGS=dev
  cp "bin/cachepal.exe" "$target"
}

if [ "$SKIP_BUILD" -eq 0 ]; then
  build_version "$OLD_VERSION" "$APP_DIR/cachepal.exe"
  build_version "$NEW_VERSION" "$SERVE_DIR/$ASSET"
fi

[ -f "$SERVE_DIR/$ASSET" ] || { echo "缺少 $SERVE_DIR/$ASSET，请去掉 --skip-build 重新构建" >&2; exit 1; }

SHA="$(sha256sum "$SERVE_DIR/$ASSET" | cut -d' ' -f1)"
SIZE="$(stat -c %s "$SERVE_DIR/$ASSET")"
echo "新版本 SHA-256 = $SHA"

# 写 latest.json：UTF-8 无 BOM（Go 解析遇到 BOM 会失败）；notes 里的 \n 是 JSON 转义
cat > "$SERVE_DIR/latest.json" <<EOF
{
  "version": "$NEW_VERSION",
  "notes": "## 测试更新\n- 验证在线更新的检查、下载、替换与重启",
  "url": "$BASE/",
  "assets": {
    "$ASSET": {
      "url": "$BASE/$ASSET",
      "size": $SIZE,
      "sha256": "$SHA"
    }
  }
}
EOF
echo "已生成 latest.json"

# 启动本地更新源（已在运行则复用）
if curl -sf "$BASE/latest.json" >/dev/null 2>&1; then
  echo "更新源已在运行，复用"
else
  stop_server >/dev/null 2>&1 || true
  cd "$SERVE_DIR"
  "$PYTHON" -m http.server "$PORT" --bind 127.0.0.1 >"$LOG_FILE" 2>&1 &
  echo $! > "$PID_FILE"
  cd "$REPO_ROOT"
  sleep 2
fi
curl -sf "$BASE/latest.json" >/dev/null || { echo "更新源启动失败，见 $LOG_FILE" >&2; exit 1; }
echo "更新源：$BASE/latest.json"

# 以旧版本启动 CachePal，并指向本地更新源。
# 启动后 5 秒自动检查一次，也可以点顶栏“检查更新”。
export CACHEPAL_UPDATE_FEED="$BASE/latest.json"
OLD_WIN="$(cygpath -w "$APP_DIR/cachepal.exe")"
echo "启动旧版本 $OLD_VERSION"
# start 会让程序脱离本脚本运行，脚本可以直接结束
cmd.exe /c start "" "$OLD_WIN"
