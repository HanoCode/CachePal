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
	// 托盘菜单动作：通知前端跳转视图 / 开始扫描（字符串载荷为动作名）。
	application.RegisterEvent[string]("tray:navigate")
	application.RegisterEvent[services.ScanProgressDTO]("task:scan:progress")
	application.RegisterEvent[services.SummaryDTO]("task:scan:done")
	application.RegisterEvent[services.CleanProgressDTO]("task:clean:start")
	application.RegisterEvent[services.CleanProgressDTO]("task:clean:item")
	application.RegisterEvent[services.CleanResultDTO]("task:clean:done")
	application.RegisterEvent[services.AiExplainDeltaDTO]("ai:explain:delta")
	application.RegisterEvent[services.AiExplainDoneDTO]("ai:explain:done")
	application.RegisterEvent[services.UninstallScanProgressDTO]("sysmaint:uninstall:start")
	application.RegisterEvent[services.UninstallScanProgressDTO]("sysmaint:uninstall:error")
	application.RegisterEvent[services.UninstallScanProgressDTO]("sysmaint:uninstall:done")
	application.RegisterEvent[services.UninstallScanItemDTO]("sysmaint:uninstall:item")
	application.RegisterEvent[services.UninstallScanDoneDTO]("sysmaint:uninstall:complete")
	// 应用更新：扫描进度、逐条结果与结束。
	application.RegisterEvent[services.AppUpdateProgressDTO]("appmgr:updates:start")
	application.RegisterEvent[services.AppUpdateItemDTO]("appmgr:updates:item")
	application.RegisterEvent[services.AppUpdateDoneDTO]("appmgr:updates:done")
	// 磁盘空间分析：进度（100ms 节流）与结束（结果经 Result(scanID) 拉取）。
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:diskanalysis:progress")
	application.RegisterEvent[services.DiskScanDoneDTO]("sysmaint:diskanalysis:done")
	// 大文件清理与重复文件清理：start/progress/error 用统一进度载荷；
	// done 用各自的结果 DTO（会话由服务按 scanID 保存，前端按需 Filter/分页）。
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:largefiles:start")
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:largefiles:progress")
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:largefiles:error")
	application.RegisterEvent[services.LargeFilesResultDTO]("sysmaint:largefiles:done")
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:duplicates:start")
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:duplicates:progress")
	application.RegisterEvent[services.FileCleanProgressDTO]("sysmaint:duplicates:error")
	application.RegisterEvent[services.DuplicatesResultDTO]("sysmaint:duplicates:done")

	// Create a new Wails application by providing the necessary options.
	// 'Name' and 'Description' are application metadata.
	// 'Assets' configures the asset server pointing at the frontend files.
	// 'Services' is the list of Go structs whose methods the frontend can call.
	// Settings 先构造并注入 TaskService：清理/扫描行为（删除方式、确认策略、
	// 保留天数、自定义规则目录）由设置驱动，每次 Scan/Clean 读取最新值。
	settingsSvc := &services.SettingsService{}
	customCleanupSvc := &services.CustomCleanupService{}
	uninstallSvc := &services.UninstallService{Settings: settingsSvc}
	appUpdatesSvc := &services.AppUpdatesService{Settings: settingsSvc}
	largeFilesSvc := &services.LargeFilesService{Settings: settingsSvc, CustomCleanup: customCleanupSvc}
	dupSvc := &services.DuplicatesService{Settings: settingsSvc, CustomCleanup: customCleanupSvc}
	taskSvc := &services.TaskService{Settings: settingsSvc, Uninstall: uninstallSvc, LargeFiles: largeFilesSvc, Duplicates: dupSvc, CustomCleanup: customCleanupSvc}
	installerSvc := &services.InstallerService{Settings: settingsSvc}
	refreshSvc := &services.RefreshService{}
	cleanWorkbenchSvc := &services.CleanWorkbenchService{Task: taskSvc, Installer: installerSvc}
	skillsSvc := &services.SkillsService{Settings: settingsSvc}
	ruleStoreSvc := &services.RuleStoreService{Settings: settingsSvc}
	// 软件信息库：内置 cask / winget 元数据，支持在线更新（默认由安装包自带）。
	appCatalogSvc := &services.AppCatalogService{Settings: settingsSvc}
	aiAgentsSvc := &services.AIAgentsService{}
	// AI 用量与已安装资产：只读，单价来自设置里的模型价目表。
	aiUsageSvc := &services.AIUsageService{Settings: settingsSvc}
	// 会话隔离区：发现/聚合/确认清单/隔离/恢复/清除闭环。
	quarantineSvc := &services.QuarantineService{Settings: settingsSvc}
	updateSvc := &services.UpdateService{Settings: settingsSvc}
	processSvc := &services.ProcessService{Settings: settingsSvc}
	startupSvc := &services.StartupService{Settings: settingsSvc}
	slimSvc := &services.SlimService{Settings: settingsSvc}
	registrySvc := &services.RegistryService{Settings: settingsSvc}
	contextMenuSvc := &services.ContextMenuService{Settings: settingsSvc}
	optimizationSvc := &services.SystemOptimizationService{Settings: settingsSvc}
	privacySvc := &services.PrivacyService{Settings: settingsSvc}
	diskSvc := &services.DiskAnalysisService{Settings: settingsSvc, CustomCleanup: customCleanupSvc}
	aiExplainSvc := services.NewAiExplainService(settingsSvc)
	restoreSvc := &services.RestoreCenterService{Settings: settingsSvc, Task: taskSvc}
	// 磁盘分析历史并入 TaskService.GetHistory 的统一「空间变化历史」时间线。
	taskSvc.DiskAnalysis = diskSvc
	statusSvc := services.NewSystemStatusService()
	// WorkbenchService：GUI 的 AI 接入面板 / 项目页 / 归因卡片共用后端。
	workbenchSvc := services.NewWorkbenchService()
	workbenchSvc.CustomCleanup = customCleanupSvc
	panelSvc := &PanelService{}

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
			application.NewService(customCleanupSvc),
			application.NewService(taskSvc),
			application.NewService(skillsSvc),
			application.NewService(ruleStoreSvc),
			application.NewService(appCatalogSvc),
			application.NewService(aiAgentsSvc),
			application.NewService(aiUsageSvc),
			application.NewService(quarantineSvc),
			application.NewService(processSvc),
			application.NewService(startupSvc),
			application.NewService(uninstallSvc),
			application.NewService(appUpdatesSvc),
			application.NewService(largeFilesSvc),
			application.NewService(dupSvc),
			application.NewService(installerSvc),
			application.NewService(refreshSvc),
			application.NewService(cleanWorkbenchSvc),
			application.NewService(slimSvc),
			application.NewService(registrySvc),
			application.NewService(contextMenuSvc),
			application.NewService(optimizationSvc),
			application.NewService(privacySvc),
			application.NewService(diskSvc),
			application.NewService(restoreSvc),
			application.NewService(aiExplainSvc),
			application.NewService(statusSvc),
			application.NewService(workbenchSvc),
			application.NewService(settingsSvc),
			application.NewService(updateSvc),
			application.NewService(panelSvc),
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

	// 托盘弹窗：无边框 NSPanel，AttachWindow 负责按菜单栏图标居中定位、
	// 左键切换显示；/?tray=1 让同一份前端渲染轻量面板。
	// HideOnFocusLost 让点击面板外时自动收起（NSPanel 的 windowDidResignKey）。
	// 页面不再叠第二层卡片，避免出现双层边框。
	// 窗口底色必须透明：Wails 靠 contentView.layer 裁剪 16px 圆角，若 NSWindow
	// 背景不透明，圆角外会露出同色矩形，视觉上仍是直角。
	panelWin := wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "TrayPanel",
		Title:            "CachePal",
		Hidden:           true,
		Frameless:        true,
		DisableResize:    true,
		AlwaysOnTop:      true,
		HideOnFocusLost:  true,
		Width:            360,
		Height:           530,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		URL:              "/?tray=1",
		Mac: application.MacWindow{
			Backdrop:         application.MacBackdropTransparent,
			CornerType:       application.MacWindowCornerTypeRounded,
			CornerRadius:     16,
			WindowClass:      application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{FloatingPanel: true},
		},
	})

	// 开机自启登记与设置保持一致（每次启动重写一次，可修正程序移动后的路径）。
	if err := services.SyncAutostart(settingsSvc.LoadSettings().AutoStart); err != nil {
		log.Println("autostart:", err)
	}

	// 通过 cachepal:// 链接首次启动时，直接执行链接动作。
	if act := services.ParseProtocolAction(os.Args[1:]); act != services.ActionNone {
		runProtocolAction(act, mainWin, taskSvc)
	}

	// 导航守门：两个窗口都不允许离开本地 origin（见 navigation.go）。
	// 必须在 Run 之前注册，钩子在窗口创建后即可用。
	installNavigationGuard(mainWin)
	installNavigationGuard(panelWin)

	// 关闭按钮行为由设置 closeAction 决定：tray 隐藏到托盘，quit 直接退出。
	// 每次关闭时读取最新设置，设置页改动即时生效。
	mainWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !quitting.Load() && settingsSvc.LoadSettings().CloseAction == "tray" {
			e.Cancel()
			mainWin.Hide()
		}
	})

	// 系统托盘：左键展开自定义面板（AttachWindow 负责定位/切换/失焦隐藏），右键保留原生菜单。
	// 原生菜单为文字兜底：顶部两行只读状态（扫描中实时进度或可回收 / 磁盘容量），下方动作项与退出。
	// 状态行用禁用项展示，点击不触发任何行为；退出调用 Quit，不经过关闭拦截。
	showMain := func() {
		mainWin.Show()
		mainWin.Focus()
	}
	emitTray := func(action string) {
		showMain()
		_ = wailsApp.Event.Emit("tray:navigate", action)
	}
	panelSvc.hidePanel = func() { panelWin.Hide() }
	panelSvc.showMain = showMain
	panelSvc.emit = func(action string) { _ = wailsApp.Event.Emit("tray:navigate", action) }
	panelSvc.quit = func() {
		quitting.Store(true)
		application.InvokeAsync(wailsApp.Quit)
	}
	tray := wailsApp.SystemTray.New()
	// 左键弹自定义面板并按图标定位；右键仍显示原生菜单作为兼容入口。
	tray.AttachWindow(panelWin).WindowOffset(6)
	trayIcons := loadTrayIcons()
	tray.SetIcon(trayIcons[0])
	// 空闲态呼吸动效：8 帧 × 300ms = 2.4s 一轮，克制不抢注意力。
	if len(trayIcons) > 1 {
		go func() {
			ticker := time.NewTicker(300 * time.Millisecond)
			defer ticker.Stop()
			i := 0
			for range ticker.C {
				if quitting.Load() {
					return
				}
				if !mainWin.IsVisible() || taskSvc.ScanProgress().Active {
					if i != 0 {
						i = 0
						tray.SetIcon(trayIcons[0])
					}
					continue
				}
				i = (i + 1) % len(trayIcons)
				tray.SetIcon(trayIcons[i])
			}
		}()
	}
	tray.SetTooltip("CachePal")

	menu := wailsApp.NewMenu()
	rows := trayStatusRows(taskSvc, settingsSvc, time.Now(), taskSvc.ScanProgress())
	status1 := menu.Add(rows[0]).SetEnabled(false)
	status2 := menu.Add(rows[1]).SetEnabled(false)
	menu.AddSeparator()
	menu.Add(services.UILabel(settingsSvc, "tray.open")).OnClick(func(*application.Context) { showMain() })
	menu.Add(services.UILabel(settingsSvc, "tray.scan")).OnClick(func(*application.Context) { emitTray("scan") })
	menu.Add(services.UILabel(settingsSvc, "tray.cleanSelected")).OnClick(func(*application.Context) { emitTray("clean") })
	menu.Add(services.UILabel(settingsSvc, "tray.hub")).OnClick(func(*application.Context) { emitTray("hub") })
	menu.Add(services.UILabel(settingsSvc, "tray.history")).OnClick(func(*application.Context) { emitTray("history") })
	menu.AddSeparator()
	menu.Add(services.UILabel(settingsSvc, "tray.quit")).OnClick(func(*application.Context) { panelSvc.quit() })
	tray.SetMenu(menu)

	// 状态行每秒刷新以跟上扫描进度；只在文案变化时 SetLabel，空闲态不产生多余刷新。
	// 只读取内存中的进度快照、磁盘统计与上次扫描缓存，不触发扫描。
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		last := rows
		for range ticker.C {
			r := trayStatusRows(taskSvc, settingsSvc, time.Now(), taskSvc.ScanProgress())
			if r == last {
				continue
			}
			status1.SetLabel(r[0])
			status2.SetLabel(r[1])
			last = r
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
		// 协议触发的扫描有 60s 冷却：网页可以反复调用 cachepal://scan，
		// 不能让它变成全盘扫描洪泛。只读操作，不涉及删除。
		go func() { _, _ = task.ScanFromProtocol() }()
	}
}
