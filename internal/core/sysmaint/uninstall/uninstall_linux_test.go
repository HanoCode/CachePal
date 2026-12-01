//go:build linux

package uninstall

import "testing"

func TestOfficialUninstallArgvLinux(t *testing.T) {
	argv, ok, _ := OfficialUninstallArgv(App{InstallSource: "Flatpak (user)", BundleID: "org.example.App", UninstallMode: "guide_only"})
	if !ok || len(argv) != 3 || argv[0] != "flatpak" || argv[1] != "uninstall" || argv[2] != "org.example.App" {
		t.Fatalf("flatpak argv = %#v, ok=%v", argv, ok)
	}
	argv, ok, _ = OfficialUninstallArgv(App{InstallSource: "Snap", BundleID: "snap:code", UninstallMode: "guide_only"})
	if !ok || len(argv) != 3 || argv[0] != "snap" || argv[1] != "remove" || argv[2] != "code" {
		t.Fatalf("snap argv = %#v, ok=%v", argv, ok)
	}
	if _, ok, _ := OfficialUninstallArgv(App{InstallSource: "AppImage", BundleID: "/tmp/a.AppImage", UninstallMode: "guide_only"}); ok {
		t.Fatal("AppImage must not have an automatic uninstall argv")
	}
}
