package app

import (
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/services"
)

// singleInstanceUniqueID 是单实例的唯一标识，与 build/config.yml 的 productIdentifier 保持一致。
const singleInstanceUniqueID = "com.hanocode.cachepal"

// singleInstanceOptions 返回单实例配置。
// 仅 Windows 与 Linux 启用：macOS 沿用系统 LaunchServices 的重新打开行为，不用 Wails 单实例（与 magpie 一致）。
// Linux 需要 D-Bus session bus，没有时 Wails 单实例锁无法工作，直接关闭。
// onAction 处理第二次启动携带的 cachepal:// 链接动作。
func singleInstanceOptions(main func() *application.WebviewWindow, onAction func(services.ProtocolAction)) *application.SingleInstanceOptions {
	if runtime.GOOS == "darwin" || !sessionBusAvailable() {
		return nil
	}
	return &application.SingleInstanceOptions{
		UniqueID: singleInstanceUniqueID,
		OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
			application.InvokeAsync(func() {
				// 带 cachepal:// 链接：交给链接动作处理（其中会显示窗口）。
				if act := services.ParseProtocolAction(data.Args); act != services.ActionNone {
					onAction(act)
					return
				}
				// 普通二次启动：激活已运行的窗口。
				if w := main(); w != nil {
					w.Show()
					w.Focus()
				}
			})
		},
	}
}
