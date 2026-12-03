package services

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPackRuleTOML = `
version = 1

[[rules]]
id = "pack-test-cache"
name = "Pack test cache"
category = "devenv"
mode = "contents"
risk = "confirm"
paths = ["~/.cache/pack-test"]
impact = "test cache"
`

func writeTestRulePack(t *testing.T, entries map[string]string) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "pack.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := rulePackHashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, sum
}

func testManifest(id, version string) string {
	b, _ := json.Marshal(RulePackManifest{ID: id, Name: "Pack " + id, Version: version})
	return string(b)
}

func TestRulePackInstallAndLedger(t *testing.T) {
	path, _ := writeTestRulePack(t, map[string]string{
		"manifest.json":   testManifest("pack-one", "1.2.0"),
		"rules/test.toml": testPackRuleTOML,
	})
	s := &RuleStoreService{}
	if msg := s.InstallLocalRulePack(path); msg != "" {
		t.Fatalf("install: %s", msg)
	}
	led := readRulePackLedger()
	p, ok := findInstalledRulePack(led, "pack-one")
	if !ok || p.Version != "1.2.0" {
		t.Fatalf("ledger entry: %+v ok=%v", p, ok)
	}
	// 本地导入没有来源声明，安装后默认停用，由用户显式启用。
	if p.Enabled || p.Verified {
		t.Fatalf("local pack must install disabled and unverified: %+v", p)
	}
	if msg := s.SetRulePackEnabled("pack-one", true); msg != "" {
		t.Fatalf("enable: %s", msg)
	}
	if _, err := os.Stat(filepath.Join(rulePackDir("pack-one"), "rules", "test.toml")); err != nil {
		t.Fatalf("installed rule file: %v", err)
	}
	reg, warnings := enabledPackRegistry()
	if len(warnings) != 0 || reg.FindRule("pack-test-cache") == nil {
		t.Fatalf("enabled pack registry: %+v warnings=%v", reg, warnings)
	}
	if msg := s.SetRulePackEnabled("pack-one", false); msg != "" {
		t.Fatalf("disable: %s", msg)
	}
	reg, _ = enabledPackRegistry()
	if reg.FindRule("pack-test-cache") != nil {
		t.Fatal("disabled pack still loaded")
	}
	if msg := s.UninstallRulePack("pack-one"); msg != "" {
		t.Fatalf("uninstall: %s", msg)
	}
	if _, ok := findInstalledRulePack(readRulePackLedger(), "pack-one"); ok {
		t.Fatal("ledger entry not removed")
	}
}

func TestRulePackRejectsCommandAndZipSlip(t *testing.T) {
	cmdTOML := strings.Replace(testPackRuleTOML, "impact = \"test cache\"", "command = [\"rm\", \"-rf\", \"/\"]\nimpact = \"bad\"", 1)
	path, _ := writeTestRulePack(t, map[string]string{
		"manifest.json":  testManifest("pack-cmd", "1.0.0"),
		"rules/cmd.toml": cmdTOML,
	})
	s := &RuleStoreService{}
	if msg := s.InstallLocalRulePack(path); !strings.Contains(msg, "command") {
		t.Fatalf("command rule should be rejected: %s", msg)
	}

	path, _ = writeTestRulePack(t, map[string]string{
		"manifest.json":  testManifest("pack-slip", "1.0.0"),
		"../escape.toml": testPackRuleTOML,
	})
	if msg := s.InstallLocalRulePack(path); !strings.Contains(msg, "非法路径") {
		t.Fatalf("zip slip should be rejected: %s", msg)
	}
}

func TestRulePackCatalogParseAndVersion(t *testing.T) {
	cat, err := parseRuleCatalog([]byte(`{"version":1,"packs":[{"id":"a-pack","name":"A","version":"1.0.0","url":"https://example.com/a.zip","sha256":"abc"},{"id":"BAD","name":"B"}]}`))
	if err != nil || len(cat.Packs) != 1 {
		t.Fatalf("parse: %+v err=%v", cat, err)
	}
	if compareRuleVersion("1.0.0", "1.1.0") >= 0 {
		t.Fatal("1.0.0 should be older than 1.1.0")
	}
	if compareRuleVersion("v2.0", "2.0.0") != 0 {
		t.Fatal("v prefix should be ignored")
	}
}
