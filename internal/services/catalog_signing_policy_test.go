package services

import (
	"encoding/json"
	"strings"
	"testing"
)

// unsignedCatalog 构造一份没有 signature 字段的最小合法清单。
func unsignedCatalog() []byte {
	b, _ := json.Marshal(RuleCatalog{Version: 1, Packs: []RuleCatalogEntry{{ID: "pack-a"}}})
	return b
}

// TestUnpinnedBuildRejectsUnsignedCustomSource 未钉公钥的构建（社区自编译）
// 仍允许官方默认地址的无签名清单，但用户自填的任意地址必须带签名。
func TestUnpinnedBuildRejectsUnsignedCustomSource(t *testing.T) {
	old := overrideRuleStorePublicKey
	overrideRuleStorePublicKey = ""
	defer func() { overrideRuleStorePublicKey = old }()

	if err := verifyCatalogSignatureFor(unsignedCatalog(), defaultRuleStoreURL); err != nil {
		t.Fatalf("official default source should stay usable without a pinned key: %v", err)
	}
	err := verifyCatalogSignatureFor(unsignedCatalog(), "https://evil.example.com/registry.json")
	if err == nil || !strings.Contains(err.Error(), "签名") {
		t.Fatalf("custom unsigned source must be rejected, got %v", err)
	}
}

// TestPinnedBuildRejectsUnsignedCatalog 钉住公钥后必须强制验签。
func TestPinnedBuildRejectsUnsignedCatalog(t *testing.T) {
	old := overrideRuleStorePublicKey
	overrideRuleStorePublicKey = "4S7U1YO5N3BwqaTPjBd12brFSUAQ0g6Iq3Jhv3C-KnQ=" // 仅格式合法的占位公钥
	defer func() { overrideRuleStorePublicKey = old }()

	err := verifyCatalogSignatureFor(unsignedCatalog(), defaultRuleStoreURL)
	if err == nil {
		t.Fatal("pinned builds must reject unsigned catalogs")
	}
	if !defaultCatalogSigner().Enforced() {
		t.Fatal("override key must enforce signatures")
	}
}

// TestInvalidPinnedKeyFailsClosed 钉住的公钥损坏时不允许退化成「不验签」。
func TestInvalidPinnedKeyFailsClosed(t *testing.T) {
	oldDef, oldOv := defaultRuleStorePublicKey, overrideRuleStorePublicKey
	defaultRuleStorePublicKey, overrideRuleStorePublicKey = "not-base64!!", ""
	defer func() { defaultRuleStorePublicKey, overrideRuleStorePublicKey = oldDef, oldOv }()

	s := defaultCatalogSigner()
	if _, isInvalid := s.(invalidSigner); !isInvalid {
		t.Fatalf("broken pinned key must produce an invalid signer, got %T", s)
	}
	if err := verifyCatalogSignatureFor(unsignedCatalog(), defaultRuleStoreURL); err == nil {
		t.Fatal("broken pinned key must reject catalogs (fail-closed)")
	}
}
