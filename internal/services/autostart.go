package services

import "github.com/wailsapp/wails/v3/pkg/application"

// AutostartArg 是开机自启时传给程序的参数：只进托盘、不开窗口（与 magpie 一致）。
const AutostartArg = "tray"

// SyncAutostart 按设置同步系统的开机自启登记。应用未运行（如单元测试）时不做任何事。
// Windows 写入 HKCU 的 Run 值，参数为 tray；登录后由 app 包据此只显示托盘。
func SyncAutostart(enabled bool) error {
	app := application.Get()
	if app == nil || app.Autostart == nil {
		return nil
	}
	if enabled {
		return app.Autostart.EnableWithOptions(application.AutostartOptions{Arguments: []string{AutostartArg}})
	}
	return app.Autostart.Disable()
}
