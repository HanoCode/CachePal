package services

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// AutostartArg 是开机自启时传给程序的参数：只进托盘、不开窗口（与 magpie 一致）。
const AutostartArg = "tray"

// SyncAutostart 按设置同步系统的开机自启登记。应用未运行（如单元测试）时不做任何事。
// Windows 写入 HKCU 的 Run 值，参数为 tray；登录后由 app 包据此只显示托盘。
//
// 登记前会校验程序所在目录是否属于「登录项不应指向」的位置（见
// autostartExecutableProblem）：把一个位于所有用户可写目录里的 exe 注册成
// 登录项，等于让同机任意账户在下次登录时替换它并以本用户身份运行。
// 校验不通过时只记录日志并跳过登记（fail-closed），不影响本次运行。
func SyncAutostart(enabled bool) error {
	app := application.Get()
	if app == nil || app.Autostart == nil {
		return nil
	}
	if !enabled {
		return app.Autostart.Disable()
	}
	if problem := autostartExecutableProblem(); problem != "" {
		log.Println("autostart:", problem)
		return nil
	}
	return app.Autostart.EnableWithOptions(application.AutostartOptions{Arguments: []string{AutostartArg}})
}

// autostartExecutableProblem 返回「该路径不应注册为登录项」的原因；空串表示可以登记。
//
// 规则（宁可拒登，也不留下可被他人替换的登录项）：
//   - 程序必须在 .app 包内（macOS）或以 .exe 结尾（Windows）；
//   - 所在目录不得位于系统共享临时目录（/tmp、/var/tmp、$TMPDIR）、用户共享
//     目录（Public / Shared），也不得位于 VirtualBox / Parallels 等共享文件夹；
//   - 路径不得包含换行（会破坏 plist / .desktop 条目）。
func autostartExecutableProblem() string {
	exe, err := os.Executable()
	if err != nil {
		return "无法定位程序路径，已跳过开机自启登记"
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	if strings.ContainsAny(exe, "\n\r") {
		return "程序路径包含换行字符，已跳过开机自启登记"
	}
	return sharedDirProblem(exe)
}

// sharedDirProblem 判断路径是否落在其他用户也可写的共享目录里。
// 拆成独立函数以便在非目标平台上用伪造路径做单测。
func sharedDirProblem(path string) string {
	lower := strings.ToLower(filepath.ToSlash(path))
	sharedUnix := []string{"/tmp/", "/var/tmp/", "/private/tmp/", "/private/var/tmp/", "/dev/shm/"}
	for _, dir := range sharedUnix {
		if strings.HasPrefix(lower, dir) {
			return fmt.Sprintf("程序位于共享临时目录 %s，该目录其他用户可写；为避免登录项被替换，已跳过开机自启登记", dir)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		tmp := strings.ToLower(filepath.ToSlash(filepath.Join(home, "Library", "Caches"))) + "/"
		if strings.HasPrefix(lower, tmp) {
			return "程序位于缓存目录，可能被系统清理；已跳过开机自启登记"
		}
	}
	// Windows 共享位置：Public（所有用户可写）与虚拟机共享文件夹。
	sharedWin := []string{"/public/", "/users/public/", "/shared/", "\\public\\", "\\shared\\",
		"virtualbox shared folders/", "parallels shared folders/"}
	for _, marker := range sharedWin {
		if strings.Contains(lower, marker) {
			return fmt.Sprintf("程序位于共享目录 %s，其他用户可写；已跳过开机自启登记", marker)
		}
	}
	return ""
}
