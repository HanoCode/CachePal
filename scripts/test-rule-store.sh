#!/usr/bin/env bash
# CachePal 规则商店端到端测试（在仓库根目录的终端里运行）。
#
# 做两件事：
#   1. 用 scripts/rulepack 现场生成规则包与清单，起一个静态源，再编译临时 CLI
#      确认真实二进制能被构建（发布工具的产物即客户端下载的那种）；
#   2. 用客户端同一份 Go 代码对**经发布工具签名**的清单验签，校验发布工具与
#      客户端对签名断言的理解一致（这是签名功能最容易悄悄失效的地方）。
#
# 用法：
#   bash scripts/test-rule-store.sh           # 跑完自动清理
#   bash scripts/test-rule-store.sh --keep    # 保留临时目录，源继续运行便于手动验收
#
# 本机回环地址允许 http，不需要 TLS 证书。脚本不设置 HOME：本链路的读写都在
# 临时目录里（构建产物、临时测试文件），不触碰 ~/.cachepal。

set -euo pipefail

KEEP=0
for arg in "$@"; do
  case "$arg" in
    --keep) KEEP=1 ;;
    *) echo "未知参数：$arg" >&2; exit 2 ;;
  esac
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/cachepal-rule-store.XXXXXX")"
PORT="${PORT:-18081}"
SRV_PID=""

cleanup() {
  if [[ -n "$SRV_PID" ]]; then kill "$SRV_PID" 2>/dev/null || true; wait "$SRV_PID" 2>/dev/null || true; fi
  rm -f "$ROOT/internal/services/zz_rule_store_e2e_test.go"
  if [[ "$KEEP" -eq 1 ]]; then
    echo "临时目录保留在：$WORK"
  else
    rm -rf "$WORK"
  fi
}
trap cleanup EXIT

# 包内规则 ID 用测试专用前缀，避免与内置或真实包重名。
RULE_ID="e2e-demo-caches/build"
PACK_ID="e2e-demo-caches"

# ── 1. 生成演示规则包 ───────────────────────────────────────────────────────
mkdir -p "$WORK/src/$PACK_ID/rules" "$WORK/serve"
cat > "$WORK/src/$PACK_ID/pack.json" <<JSON
{
  "name": "端到端演示包",
  "version": "0.1.0",
  "description": "test-rule-store 生成的演示包",
  "verified": true
}
JSON
cat > "$WORK/src/$PACK_ID/rules/demo.toml" <<TOML
version = 1

[[rules]]
id = "$RULE_ID"
name = "演示构建缓存"
category = "devenv"
mode = "contents"
risk = "confirm"
paths = ["~/.cache/cachepal-e2e-demo"]
impact = "端到端测试用目录"
TOML

echo "==> 构建规则包"
(cd "$ROOT" && go run scripts/rulepack/rulepack.go build -src "$WORK/src" -out "$WORK/serve" -pack-url "http://127.0.0.1:$PORT/packs")
(cd "$ROOT" && go run scripts/rulepack/rulepack.go verify -out "$WORK/serve")

echo "==> 生成签名密钥并签名清单"
KEY="$WORK/sign.key"
(cd "$ROOT" && go run scripts/rulepack/rulepack.go keygen -key "$KEY" >/dev/null)
(cd "$ROOT" && go run scripts/rulepack/rulepack.go sign -out "$WORK/serve" -key "$KEY")
# Ed25519 私钥 = 32 字节种子 + 32 字节公钥；取后半段作为公钥。
PUB_B64="$(python3 -c "import base64,sys;raw=base64.b64decode(open(sys.argv[1]).read().strip());print(base64.b64encode(raw[32:]).decode())" "$KEY")"

# ── 2. 客户端验签：复用 services 的真实实现 ─────────────────────────────────
# Go 的 internal 包只允许同前缀模块导入，因此临时的外部模块不可行；
# 改为生成本仓库内的临时测试文件（带 build tag，跑完即删）。
echo "==> 用客户端代码校验发布工具签出的清单"
XT_FILE="$ROOT/internal/services/zz_rule_store_e2e_test.go"
trap 'rm -f "'"$XT_FILE"'"; cleanup' EXIT
cat > "$XT_FILE" <<'GO'
//go:build rule_store_e2e

package services

import (
	"os"
	"testing"
)

// 由 scripts/test-rule-store.sh 生成：校验发布工具（scripts/rulepack sign）
// 签出的清单能被客户端实现验过，且篡改后必须失败。
func TestPublishedRegistrySignatureE2E(t *testing.T) {
	good, err := os.ReadFile(os.Getenv("REGISTRY_PATH"))
	if err != nil {
		t.Fatal(err)
	}
	SetRuleStorePublicKeyForTest(os.Getenv("PUB"))
	if err := VerifyCatalogSignatureForTest(good); err != nil {
		t.Fatalf("签名校验失败（发布工具与客户端算法不一致）：%v", err)
	}
	bad, err := os.ReadFile(os.Getenv("TAMPERED_PATH"))
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyCatalogSignatureForTest(bad); err == nil {
		t.Fatal("篡改 sha256 后的清单不应通过验签")
	}
}
GO
# 篡改副本：把 sha256 的首位改掉。
python3 - "$WORK/serve/registry.json" "$WORK/tampered.json" <<'PY'
import json, sys
doc = json.load(open(sys.argv[1]))
sha = doc["packs"][0]["sha256"]
doc["packs"][0]["sha256"] = ("0" if sha[0] != "0" else "1") + sha[1:]
json.dump(doc, open(sys.argv[2], "w"))
PY
(
  cd "$ROOT"
  REGISTRY_PATH="$WORK/serve/registry.json" TAMPERED_PATH="$WORK/tampered.json" PUB="$PUB_B64" \
    go test -tags rule_store_e2e ./internal/services -run TestPublishedRegistrySignatureE2E -count=1
)
rm -f "$XT_FILE"
echo "  ✓ 交叉校验通过：签名认得出来，篡改认得出来"

# ── 3. 起静态源并确认可抓取 ─────────────────────────────────────────────────
echo "==> 启动本地规则商店：http://127.0.0.1:$PORT/registry.json"
(cd "$WORK/serve" && exec python3 -m http.server "$PORT" --bind 127.0.0.1 >/dev/null 2>&1) &
SRV_PID=$!
for _ in $(seq 1 50); do
  if curl -sf "http://127.0.0.1:$PORT/registry.json" >/dev/null 2>&1; then break; fi
  sleep 0.1
done
curl -sf "http://127.0.0.1:$PORT/packs/$PACK_ID-0.1.0.zip" -o "$WORK/pulled.zip"
echo "  ✓ 清单与规则包均可下载（包 $(wc -c < "$WORK/pulled.zip" | tr -d ' ') 字节）"

echo "==> 编译临时 CLI"
(cd "$ROOT" && go build -buildvcs=false -o "$WORK/cachepal-cli" ./cmd/cachepal)
echo "  ✓ 客户端二进制可构建"

echo
echo "自动化部分通过。手动验收（服务层依赖 Wails 对话框，需在应用内点一次）："
echo "  1. 设置 → 规则商店 → 规则清单地址填 http://127.0.0.1:$PORT/registry.json"
echo "     （本机回环地址允许 http；公网必须 https）"
echo "  2. 远程商店页应出现「端到端演示包」；点安装会先弹出预览，"
echo "     列出 ~/.cache/cachepal-e2e-demo（本机不存在时显示「本机暂无对应目录」）。"
echo "  3. 确认后列表显示已安装；安装目录：~/.cachepal/rule-packs/$PACK_ID/"
