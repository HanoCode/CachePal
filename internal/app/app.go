// Package app wires together the Wails application: metadata, services,
// windows, and the embedded frontend assets.
package app

import (
	"embed"

	"log"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/HanoCode/CachePal/internal/services"
)

// trayIcon 是系统托盘图标（build/appicon.png 的副本），由 embed 打包进二进制。
//
//go:embed tray.png
var trayIcon []byte

// Run builds and starts the CachePal desktop application. The embedded
// frontend is passed in from package main, which owns the //go:embed
// directive so that frontend/dist resolves relative to the module root.
func Run(assets embed.FS) {
	// Register the task events the frontend subscribes to. The binding
	// generator picks these up; payloads are the services-layer DTOs.
	application.RegisterEvent[string]("task:error")
	application.RegisterEvent[services.ScanProgressDTO]("task:scan:progress")
	application.RegisterEvent[services.SummaryDTO]("task:scan:done")
	application.RegisterEvent[services.CleanProgressDTO]("task:clean:start")
	application.RegisterEvent[services.CleanProgressDTO]("task:clean:item")
	application.RegisterEvent[services.CleanResultDTO]("task:clean:done")

	// Create a new Wails application by providing the necessary options.
	// 'Name' and 'Description' are application metadata.
	// 'Assets' configures the asset server pointing at the frontend files.
	// 'Services' is the list of Go structs whose methods the frontend can call.
	// Settings 先构造并注入 TaskService：清理/扫描行为（删除方式、确认策略、
	// 保留天数、自定义规则目录）由设置驱动，每次 Scan/Clean 读取最新值。
	settingsSvc := &services.SettingsService{}
	taskSvc := &services.TaskService{Settings: settingsSvc}
	updateSvc := &services.UpdateService{Settings: settingsSvc}

	// quitting 在托盘「退出」时置位：退出会对所有窗口发出 WindowClosing，
	// 此时关闭拦截必须放行，否则应用无法退出。
	var quitting atomic.Bool

	wailsApp := application.New(application.Options{
		Name:        "CachePal",
		Description: "CachePal — a desktop assistant built with Go and Wails3",
		Services: []application.Service{
			application.NewService(taskSvc),
			application.NewService(settingsSvc),
			application.NewService(updateSvc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	// Create a new window with the necessary options.
	// 'Title' is the title of the window.
	// 'Mac' options tailor the window when running on macOS.
	// 'BackgroundColour' is the background colour of the window.
	// 'URL' is the URL that will be loaded into the webview.
	mainWin := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "CachePal",
		// DESIGN.md §5.1: default 1180x760, minimum 960x620.
		Width:     1180,
		Height:    760,
		MinWidth:  960,
		MinHeight: 620,
		Mac: application.MacWindow{
			// Must match the CSS --titlebar-h (44px) so the drag region lines up
			// with the HTML titlebar.
			InvisibleTitleBarHeight: 44,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		// Matches the dark --bg token (#0d0f12).
		BackgroundColour: application.NewRGB(13, 15, 18),
		URL:              "/",
	})

	// 关闭按钮行为由设置 closeAction 决定：tray 隐藏到托盘，quit 直接退出。
	// 每次关闭时读取最新设置，设置页改动即时生效。
	mainWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting.Load() && settingsSvc.LoadSettings().CloseAction == "tray" {
			e.Cancel()
			mainWin.Hide()
		}
	})

	// 系统托盘：左键显示窗口，菜单提供「打开」与「退出」。退出调用 Quit，不经过关闭拦截。
	showMain := func() {
		mainWin.Show()
		mainWin.Focus()
	}
	tray := wailsApp.SystemTray.New()
	tray.SetIcon(trayIcon)
	tray.SetTooltip("CachePal")
	menu := wailsApp.NewMenu()
	menu.Add("打开 CachePal").OnClick(func(*application.Context) { showMain() })
	menu.AddSeparator()
	menu.Add("退出 CachePal").OnClick(func(*application.Context) {
		quitting.Store(true)
		application.InvokeAsync(wailsApp.Quit)
	})
	tray.SetMenu(menu)
	tray.OnClick(showMain)

	// Emit a "time" event every second so the frontend can display a live clock.
	go func() {
		for {
			now := time.Now().Format(time.RFC1123)
			wailsApp.Event.Emit("time", now)
			time.Sleep(time.Second)
		}
	}()

	// Run the application. This blocks until the application has been exited.
	err := wailsApp.Run()
	if err != nil {
		log.Fatal(err)
	}
}
