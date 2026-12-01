// Package app wires together the Wails application: metadata, services,
// windows, and the embedded frontend assets.
package app

import (
	"embed"
	"fmt"

	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/HanoCode/CachePal/internal/services"
)

// 系统托盘图标由 embed 打包进二进制：tray.png 是静态回退图，
// tray_frames/ 是品牌 logo 的 8 帧呼吸动效（2.4s 一轮）。
//
//go:embed tray.png
var trayFallbackIcon []byte

//go:embed tray_frames/*.png
var trayFrames embed.FS

// loadTrayIcons 返回托盘动效帧；任一帧读取失败时回退到静态图。
func loadTrayIcons() [][]byte {
	var icons [][]byte
	for i := 0; i < 8; i++ {
		b, err := trayFrames.ReadFile(fmt.Sprintf("tray_frames/frame_%02d.png", i))
		if err != nil {
			log.Println("tray frame:", err)
			return [][]byte{trayFallbackIcon}
		}
		icons = append(icons, b)
	}
	return icons
}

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
	skillsSvc := &services.SkillsService{Settings: settingsSvc}
	updateSvc := &services.UpdateService{Settings: settingsSvc}

	// 主窗口在下方创建；单实例回调需要引用它，故先声明。
	var mainWin *application.WebviewWindow
	// quitting 在托盘「退出」时置位：退出会对所有窗口发出 WindowClosing，
	// 此时关闭拦截必须放行，否则应用无法退出。
	var quitting atomic.Bool

	wailsApp := application.New(application.Options{
		// 单实例：二次启动时不再开新进程，而是激活已运行的窗口。
		SingleInstance: singleInstanceOptions(func() *application.WebviewWindow { return mainWin }, func(a services.ProtocolAction) { runProtocolAction(a, mainWin, taskSvc) }),
		Name:           "CachePal",
		Description:    "CachePal — a desktop assistant built with Go and Wails3",
		Services: []application.Service{
			application.NewService(taskSvc),
			application.NewService(skillsSvc),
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
	mainWin = wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "CachePal",
		Hidden: startInTray(),
		// DESIGN.md §5.1: default 1180x760, minimum 960x620.
		Width:     1180,
		Height:    760,
		MinWidth:  960,
		MinHeight: 620,
		Mac: application.MacWindow{
			// 必须与 CSS 的 --titlebar-h (48px) 保持一致，使拖动区域与 HTML 标题栏对齐。
			InvisibleTitleBarHeight: 48,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		// Matches the dark --bg token (#0d0f12).
		BackgroundColour: application.NewRGB(13, 15, 18),
		URL:              "/",
	})

	// 开机自启登记与设置保持一致（每次启动重写一次，可修正程序移动后的路径）。
	if err := services.SyncAutostart(settingsSvc.LoadSettings().AutoStart); err != nil {
		log.Println("autostart:", err)
	}

	// 通过 cachepal:// 链接首次启动时，直接执行链接动作。
	if act := services.ParseProtocolAction(os.Args[1:]); act != services.ActionNone {
		runProtocolAction(act, mainWin, taskSvc)
	}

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
	trayIcons := loadTrayIcons()
	tray.SetIcon(trayIcons[0])
	// 空闲态呼吸动效：8 帧 × 300ms = 2.4s 一轮，克制不抢注意力。
	if len(trayIcons) > 1 {
		go func() {
			ticker := time.NewTicker(300 * time.Millisecond)
			defer ticker.Stop()
			i := 0
			for range ticker.C {
				i = (i + 1) % len(trayIcons)
				tray.SetIcon(trayIcons[i])
			}
		}()
	}
	tray.SetTooltip("CachePal")
	menu := wailsApp.NewMenu()
	menu.Add(services.UILabel(settingsSvc, "tray.open")).OnClick(func(*application.Context) { showMain() })
	menu.AddSeparator()
	menu.Add(services.UILabel(settingsSvc, "tray.quit")).OnClick(func(*application.Context) {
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

// startInTray 报告本次启动是否来自开机自启（参数 tray）：只进托盘，不开窗口。
func startInTray() bool {
	for _, a := range os.Args[1:] {
		if a == services.AutostartArg {
			return true
		}
	}
	return false
}

// runProtocolAction 执行 cachepal:// 链接的动作。
// open 显示窗口；scan 显示窗口并后台扫描。清理不经链接触发，仍须用户在确认清单中确认（DESIGN.md §3）。
func runProtocolAction(a services.ProtocolAction, win *application.WebviewWindow, task *services.TaskService) {
	if win != nil {
		win.Show()
		win.Focus()
	}
	if a == services.ActionScan {
		go task.Scan()
	}
}
