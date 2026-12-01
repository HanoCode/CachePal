//go:build windows

package uninstall

import "testing"

func TestOfficialUninstallArgvWindowsRefusesRegistryCommand(t *testing.T) {
	if argv, ok, _ := OfficialUninstallArgv(App{InstallSource: "Windows 注册表卸载清单", BundleID: "{ABC}", UninstallMode: "guide_only"}); ok || len(argv) != 0 {
		t.Fatalf("windows argv = %#v, ok=%v; registry commands must not execute", argv, ok)
	}
}
