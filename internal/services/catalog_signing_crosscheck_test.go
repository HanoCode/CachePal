package services

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// 发布工具（scripts/rulepack）与客户端必须对同一份清单内容算出一致的断言
// 字节，否则签名永远验不过。这里用一份由脚本生成的清单样本做交叉校验：
// 断言字节 = Go 结构体重新编码（去掉 signature），不得依赖原始 JSON 的空白。
func TestCatalogSigningAssertionMatchesPublishedShape(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟脚本写出的 registry.json（缩进、字段顺序与 writeJSON 一致）。
	published := `{
  "version": 1,
  "packs": [
    {
      "id": "demo-pack",
      "name": "演示规则包",
      "version": "1.0.0",
      "description": "演示",
      "url": "packs/demo-pack-1.0.0.zip",
      "sha256": "20360b0b9cd68a8238bee8b0738b94366c0a9e33881fb5997a7ac84302f3c095",
      "ruleCount": 1,
      "verified": true
    }
  ],
  "generatedAt": "2026-12-03T03:44:09Z"
}`
	assertion, err := catalogSigningAssertion([]byte(published))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(assertion), "signature") {
		t.Fatalf("assertion must not contain signature: %s", assertion)
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, assertion))

	// 把签名塞回清单（任意空白）后，客户端必须验过。
	var doc map[string]any
	if err := json.Unmarshal([]byte(published), &doc); err != nil {
		t.Fatal(err)
	}
	doc["signature"] = map[string]any{
		"alg": "ed25519", "key": signingKeyFingerprint(pub), "sig": sig,
	}
	signed, _ := json.MarshalIndent(doc, "", "    ")
	old := defaultRuleStorePublicKey
	defaultRuleStorePublicKey = base64.StdEncoding.EncodeToString(pub)
	t.Cleanup(func() { defaultRuleStorePublicKey = old })
	if err := verifyCatalogSignature(signed, nil); err != nil {
		t.Fatalf("cross-check failed: %v", err)
	}
}
