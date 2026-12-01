package app

// PanelService 是托盘弹窗暴露给前端的窄接口：只做窗口切换与动作转发，
// 不承载业务逻辑。弹窗内的状态展示仍走既有 TaskService / 前端 store。
type PanelService struct {
	hidePanel func()
	showMain  func()
	emit      func(string)
	quit      func()
}

// PanelAction 处理弹窗上的操作。open/settings/update/history/clean 等先收起
// 弹窗、唤醒主窗口，再复用主窗口的 tray:navigate 处理器，避免两套安全逻辑。
func (p *PanelService) PanelAction(action string) {
	// 设置同步只转发事件，不收起弹窗、不唤醒主窗口。
	if action == "settingsChanged" {
		if p.emit != nil {
			p.emit(action)
		}
		return
	}
	if p.hidePanel != nil {
		p.hidePanel()
	}
	switch action {
	case "close":
		return
	case "quit":
		if p.quit != nil {
			p.quit()
		}
		return
	case "scan", "dashboard", "hub", "history", "settings", "update", "clean":
		if p.showMain != nil {
			p.showMain()
		}
		if p.emit != nil {
			p.emit(action)
		}
	}
}
