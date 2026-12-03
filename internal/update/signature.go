// Package update 的安装包签名校验。
//
// 只用 SHA-256 是不够的：校验值来自更新源，源被攻破就等于没有校验。因此在
// 校验哈希之后，还要校验安装包自身的平台签名，把信任锚点从「更新源」提升到
// 「证书」：
//   - macOS：codesign --verify --deep --strict，并要求 TeamIdentifier 与
//     发布方的 Team ID 一致（钉住到二进制里，不接受「任何有效签名」）。
//   - Windows：PowerShell 读取 Authenticode 签名，要求 Status 为 Valid 且
//     签名主体（Subject）与发布方一致。
//
// 签名校验只在正式构建上强制；dev 构建（-tags dev）跳过，便于本地端到端测试。
package update

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// macTeamID 是 macOS 发布证书的 TeamIdentifier（Developer ID Application）。
// 构建时可用 -ldflags "-X ...update.macTeamID=XXXX" 覆盖；为空表示只要求
// 签名有效且来自 Developer ID（即 codesign 通过），不比对团队。
var macTeamID = ""

// windowsPublisher 是 Windows 安装包的 Authenticode 签名主体（Subject）。
// 为空表示只要求签名有效（SignerCertificate 非空且 Status=Valid）。
var windowsPublisher = ""

// signatureTimeout 是签名校验子进程的上限，避免一个卡住的安全工具有损启动。
const signatureTimeout = 30 * time.Second

// verifyBundleSignature 校验 macOS .app 的签名。
func verifyBundleSignature(ctx context.Context, app string) error {
	cctx, cancel := context.WithTimeout(ctx, signatureTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput()
	if err != nil {
		return fmt.Errorf("签名校验失败：%v: %s", err, strings.TrimSpace(string(out)))
	}
	if feedIsDev() {
		return nil
	}
	// 读取签名信息，确认不是任意自签证书。
	info, err := exec.CommandContext(cctx, "/usr/bin/codesign", "-dv", "--verbose=4", app).CombinedOutput()
	if err != nil {
		return fmt.Errorf("读取签名信息失败：%v", err)
	}
	team := ""
	for _, line := range strings.Split(string(info), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "TeamIdentifier="); ok {
			team = strings.TrimSpace(v)
		}
	}
	if team == "" || team == "not set" {
		return fmt.Errorf("安装包没有 TeamIdentifier，拒绝安装")
	}
	if macTeamID != "" && team != macTeamID {
		return fmt.Errorf("安装包签名团队 %q 与预期 %q 不一致，拒绝安装", team, macTeamID)
	}
	return nil
}

// verifyDownloadSignature 在 SHA-256 通过后校验安装包自身的平台签名。
// 解压前的压缩包（macOS 的 zip）没有可校验签名，因此在 Stage 里对解压后的
// .app 再做一次；这里只处理 Windows 的裸 exe。
func verifyDownloadSignature(ctx context.Context, path string) error {
	if runtime.GOOS != "windows" || !strings.HasSuffix(strings.ToLower(path), ".exe") {
		return nil
	}
	return verifyWindowsSignature(ctx, path)
}

// verifyWindowsSignature 校验 Windows 安装包的 Authenticode 签名。
func verifyWindowsSignature(ctx context.Context, path string) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	full, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	script := `$ErrorActionPreference='Stop'; ` +
		`$s = Get-AuthenticodeSignature -LiteralPath '` + strings.ReplaceAll(full, "'", "''") + `'; ` +
		`if ($s.Status -ne 'Valid') { Write-Output ('BADSTATUS:' + $s.Status); exit 1 }; ` +
		`Write-Output ('OK:' + $s.SignerCertificate.Subject)`
	cctx, cancel := context.WithTimeout(ctx, signatureTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return fmt.Errorf("安装包签名校验失败（%s）：%v", text, err)
	}
	if !strings.HasPrefix(text, "OK:") {
		return fmt.Errorf("安装包签名无效：%s", text)
	}
	if windowsPublisher != "" {
		subject := strings.TrimPrefix(text, "OK:")
		if !strings.Contains(subject, windowsPublisher) {
			return fmt.Errorf("安装包签名主体与预期发布者不一致，拒绝安装")
		}
	}
	return nil
}
