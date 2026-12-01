//go:build darwin

package optimization

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type valueKind string

const (
	kindBool valueKind = "bool"
	kindInt  valueKind = "int"
	kindText valueKind = "text"
)

// prefValue 是一个偏好标量；nil 表示键未写入用户域，使用系统默认值。
type prefValue struct {
	kind valueKind
	b    bool
	i    int64
	s    string
}

func boolValue(v bool) *prefValue { return &prefValue{kind: kindBool, b: v} }

func intValue(v int64) *prefValue { return &prefValue{kind: kindInt, i: v} }

func textValue(v string) *prefValue { return &prefValue{kind: kindText, s: v} }

// equal 比较两个偏好值；两个 nil（键均缺失）视为相等。
func (v *prefValue) equal(other *prefValue) bool {
	if v == nil || other == nil {
		return v == other
	}
	if v.kind != other.kind {
		return false
	}
	switch v.kind {
	case kindBool:
		return v.b == other.b
	case kindInt:
		return v.i == other.i
	case kindText:
		return v.s == other.s
	}
	return false
}

// settingSpec 描述一个设置的取值位置与关键值：
//   - defaultValue：macOS 出厂默认，键缺失时的生效值；
//   - recommended：表示“已优化”的推荐值；
//   - disabled：可选，关闭已优化设置时写回的显式值（缺省回退 defaultValue；nil 表示删除键）。
type settingSpec struct {
	domain       string
	key          string
	kind         valueKind
	defaultValue *prefValue
	recommended  *prefValue
	disabled     *prefValue
}

var settings = map[string]settingSpec{
	"finder.show-extensions":                 {"NSGlobalDomain", "AppleShowAllExtensions", kindBool, boolValue(false), boolValue(true), nil},
	"finder.show-path-bar":                   {"com.apple.finder", "ShowPathbar", kindBool, boolValue(false), boolValue(true), nil},
	"finder.show-status-bar":                 {"com.apple.finder", "ShowStatusBar", kindBool, boolValue(false), boolValue(true), nil},
	"finder.show-hidden-files":               {"com.apple.finder", "AppleShowAllFiles", kindBool, boolValue(false), boolValue(true), nil},
	"finder.show-posix-path":                 {"com.apple.finder", "_FXShowPosixPathInTitle", kindBool, boolValue(false), boolValue(true), nil},
	"finder.disable-animations":              {"com.apple.finder", "DisableAllAnimations", kindBool, boolValue(false), boolValue(true), nil},
	"finder.folders-first":                   {"com.apple.finder", "_FXSortFoldersFirst", kindBool, boolValue(false), boolValue(true), nil},
	"finder.search-current-folder":           {"com.apple.finder", "FXDefaultSearchScope", kindText, textValue("SCev"), textValue("SCcf"), nil},
	"finder.disable-extension-warning":       {"com.apple.finder", "FXEnableExtensionChangeWarning", kindBool, boolValue(true), boolValue(false), nil},
	"finder.show-hard-drives":                {"com.apple.finder", "ShowHardDrivesOnDesktop", kindBool, boolValue(false), boolValue(true), nil},
	"finder.show-external-drives":            {"com.apple.finder", "ShowExternalHardDrivesOnDesktop", kindBool, boolValue(false), boolValue(true), nil},
	"finder.show-removable-media":            {"com.apple.finder", "ShowRemovableMediaOnDesktop", kindBool, boolValue(false), boolValue(true), nil},
	"finder.default-list-view":               {"com.apple.finder", "FXPreferredViewStyle", kindText, nil, textValue("Nlsv"), nil},
	"finder.folders-first-on-desktop":        {"com.apple.finder", "_FXSortFoldersFirstOnDesktop", kindBool, nil, boolValue(true), nil},
	"finder.enable-quit-menu":                {"com.apple.finder", "QuitMenuItem", kindBool, nil, boolValue(true), nil},
	"finder.remove-old-trash-items":          {"com.apple.finder", "FXRemoveOldTrashItems", kindBool, nil, boolValue(true), nil},
	"panels.expand-save":                     {"NSGlobalDomain", "NSNavPanelExpandedStateForSaveMode", kindBool, boolValue(false), boolValue(true), nil},
	"panels.expand-print":                    {"NSGlobalDomain", "PMPrintingExpandedStateForPrint", kindBool, boolValue(false), boolValue(true), nil},
	"desktop.prevent-network-ds-store":       {"com.apple.desktopservices", "DSDontWriteNetworkStores", kindBool, boolValue(false), boolValue(true), nil},
	"desktop.prevent-usb-ds-store":           {"com.apple.desktopservices", "DSDontWriteUSBStores", kindBool, boolValue(false), boolValue(true), nil},
	"dock.auto-hide":                         {"com.apple.dock", "autohide", kindBool, boolValue(false), boolValue(true), nil},
	"dock.minimize-to-application":           {"com.apple.dock", "minimize-to-application", kindBool, boolValue(false), boolValue(true), nil},
	"dock.use-scale-effect":                  {"com.apple.dock", "mineffect", kindText, textValue("genie"), textValue("scale"), nil},
	"mission-control.keep-space-order":       {"com.apple.dock", "mru-spaces", kindBool, boolValue(true), boolValue(false), nil},
	"dock.hide-recent-apps":                  {"com.apple.dock", "show-recents", kindBool, boolValue(true), boolValue(false), nil},
	"dock.disable-launch-animation":          {"com.apple.dock", "launchanim", kindBool, boolValue(true), boolValue(false), nil},
	"dock.show-only-open-apps":               {"com.apple.dock", "static-only", kindBool, boolValue(false), boolValue(true), nil},
	"dock.dim-hidden-apps":                   {"com.apple.dock", "showhidden", kindBool, boolValue(false), boolValue(true), nil},
	"dock.remove-auto-hide-delay":            {"com.apple.dock", "autohide-delay", kindInt, nil, intValue(0), nil},
	"dock.enable-magnification":              {"com.apple.dock", "magnification", kindBool, nil, boolValue(true), nil},
	"mission-control.group-windows-by-app":   {"com.apple.dock", "expose-group-apps", kindBool, boolValue(false), boolValue(true), nil},
	"window.disable-animations":              {"NSGlobalDomain", "NSAutomaticWindowAnimationsEnabled", kindBool, nil, boolValue(false), nil},
	"window.close-app-windows":               {"NSGlobalDomain", "NSQuitAlwaysKeepsWindows", kindBool, nil, boolValue(false), nil},
	"window.double-click-titlebar-minimize":  {"NSGlobalDomain", "AppleActionOnDoubleClick", kindText, textValue("Maximize"), textValue("Minimize"), textValue("Maximize")},
	"screenshots.disable-shadow":             {"com.apple.screencapture", "disable-shadow", kindBool, boolValue(false), boolValue(true), nil},
	"screenshots.use-png":                    {"com.apple.screencapture", "type", kindText, textValue("png"), textValue("png"), textValue("jpg")},
	"screenshots.disable-thumbnail":          {"com.apple.screencapture", "show-thumbnail", kindBool, boolValue(true), boolValue(false), nil},
	"keyboard.full-navigation":               {"NSGlobalDomain", "AppleKeyboardUIMode", kindInt, intValue(0), intValue(2), nil},
	"keyboard.fast-key-repeat":               {"NSGlobalDomain", "KeyRepeat", kindInt, nil, intValue(2), nil},
	"keyboard.short-repeat-delay":            {"NSGlobalDomain", "InitialKeyRepeat", kindInt, nil, intValue(15), nil},
	"keyboard.disable-press-and-hold":        {"NSGlobalDomain", "ApplePressAndHoldEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"keyboard.use-standard-function-keys":    {"NSGlobalDomain", "com.apple.keyboard.fnState", kindBool, nil, boolValue(true), nil},
	"documents.save-locally":                 {"NSGlobalDomain", "NSDocumentSaveNewDocumentsToCloud", kindBool, boolValue(true), boolValue(false), nil},
	"printing.quit-after-finish":             {"com.apple.print.PrintingPrefs", "Quit When Finished", kindBool, boolValue(false), boolValue(true), nil},
	"safari.show-full-url":                   {"com.apple.Safari", "ShowFullURLInSmartSearchField", kindBool, nil, boolValue(true), nil},
	"safari.disable-safe-download-auto-open": {"com.apple.Safari", "AutoOpenSafeDownloads", kindBool, nil, boolValue(false), nil},
	"safari.show-status-bar":                 {"com.apple.Safari", "ShowOverlayStatusBar", kindBool, nil, boolValue(true), nil},
	"safari.enable-develop-menu":             {"com.apple.Safari", "IncludeDevelopMenu", kindBool, nil, boolValue(true), nil},
	"textedit.plain-text-default":            {"com.apple.TextEdit", "RichText", kindBool, nil, boolValue(false), nil},
	"photos.disable-auto-open":               {"com.apple.ImageCapture", "disableHotPlug", kindBool, nil, boolValue(true), nil},
	"privacy.disable-personalized-ads":       {"com.apple.AdLib", "allowApplePersonalizedAdvertising", kindBool, nil, boolValue(false), nil},
	"sharing.disable-airdrop":                {"com.apple.NetworkBrowser", "DisableAirDrop", kindBool, nil, boolValue(true), nil},
	"activity-monitor.show-all-processes":    {"com.apple.ActivityMonitor", "ShowCategory", kindInt, intValue(102), intValue(100), nil},
	"app-store.enable-auto-updates":          {"com.apple.commerce", "AutoUpdate", kindBool, nil, boolValue(true), nil},
	"text.disable-auto-correct":              {"NSGlobalDomain", "NSAutomaticSpellingCorrectionEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"text.disable-smart-quotes":              {"NSGlobalDomain", "NSAutomaticQuoteSubstitutionEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"text.disable-smart-dashes":              {"NSGlobalDomain", "NSAutomaticDashSubstitutionEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"text.disable-auto-capitalization":       {"NSGlobalDomain", "NSAutomaticCapitalizationEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"text.disable-period-substitution":       {"NSGlobalDomain", "NSAutomaticPeriodSubstitutionEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"finder.warn-before-empty-trash":         {"com.apple.finder", "WarnOnEmptyTrash", kindBool, boolValue(true), boolValue(true), boolValue(false)},
	"dock.spring-loading":                    {"com.apple.dock", "enable-spring-load-actions-on-all-items", kindBool, nil, boolValue(true), nil},
	"dock.scroll-to-expose":                  {"com.apple.dock", "scroll-to-open", kindBool, nil, boolValue(true), nil},
	"dock.fast-auto-hide-animation":          {"com.apple.dock", "autohide-time-modifier", kindInt, nil, intValue(0), nil},
	"safari.disable-search-suggestions":      {"com.apple.Safari", "SuppressSearchSuggestions", kindBool, boolValue(false), boolValue(true), nil},
	"safari.disable-top-hit-preload":         {"com.apple.Safari", "PreloadTopHit", kindBool, boolValue(true), boolValue(false), nil},
	"text.disable-text-completion":           {"NSGlobalDomain", "NSAutomaticTextCompletionEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"text.disable-inline-predictions":        {"NSGlobalDomain", "NSAutomaticInlinePredictionEnabled", kindBool, boolValue(true), boolValue(false), nil},
	"sound.disable-volume-feedback":          {"NSGlobalDomain", "com.apple.sound.beep.feedback", kindBool, boolValue(true), boolValue(false), nil},
	"time-machine.hide-new-disk-prompts":     {"com.apple.TimeMachine", "DoNotOfferNewDisksForBackup", kindBool, boolValue(false), boolValue(true), nil},
	"security.require-password-after-sleep":  {"com.apple.screensaver", "askForPassword", kindBool, boolValue(true), boolValue(true), boolValue(false)},
	"security.lock-immediately-after-sleep":  {"com.apple.screensaver", "askForPasswordDelay", kindInt, intValue(0), intValue(0), intValue(5)},
}

func Scan(ctx context.Context) ([]Item, error) {
	out := make([]Item, 0, len(Definitions))
	for _, def := range Definitions {
		item := def
		item.Available = true
		spec, ok := settings[def.ID]
		if !ok {
			item.Available = false
			out = append(out, item)
			continue
		}
		observed, err := readValue(ctx, spec)
		if err != nil {
			// 读取失败（如返回非预期格式）时标记不可用，交由前端隐藏。
			item.Available = false
		} else {
			effective := observed
			if effective == nil {
				effective = spec.defaultValue
			}
			item.Optimized = effective.equal(spec.recommended)
		}
		out = append(out, item)
	}
	return out, nil
}

func Apply(ctx context.Context, id string, target Target) error {
	spec, ok := settings[id]
	if !ok {
		return fmt.Errorf("unsupported setting: %s", id)
	}
	// optimized 写入推荐值；default 写回显式出厂默认（未提供时删除键，恢复系统默认）。
	value := spec.recommended
	if target == Default {
		value = spec.disabled
		if value == nil {
			value = spec.defaultValue
		}
	}
	if err := writeValue(ctx, spec, value); err != nil {
		return fmt.Errorf("apply %s: %w", id, err)
	}
	refresh(id)
	return nil
}

// refresh 只对立即生效且无副作用的设置重启对应组件。
// 重启 Finder 可能触发“自动清理旧废纸篓”等行为，其余 Finder 设置保持重启生效（见目录标注）。
func refresh(id string) {
	if id == "finder.show-hidden-files" {
		_ = exec.Command("/usr/bin/killall", "Finder").Run()
	}
}

// readValue 读取当前偏好值；键未写入用户域时返回 nil（视为系统默认），这不是错误。
func readValue(ctx context.Context, spec settingSpec) (*prefValue, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", spec.domain, spec.key).Output()
	if err != nil {
		return nil, nil
	}
	value := strings.TrimSpace(string(out))
	switch spec.kind {
	case kindBool:
		switch {
		case value == "1" || strings.EqualFold(value, "true") || strings.EqualFold(value, "yes"):
			return boolValue(true), nil
		case value == "0" || strings.EqualFold(value, "false") || strings.EqualFold(value, "no"):
			return boolValue(false), nil
		}
		return nil, fmt.Errorf("invalid boolean value %q", value)
	case kindInt:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid integer value %q", value)
		}
		return intValue(n), nil
	case kindText:
		return textValue(value), nil
	}
	return nil, fmt.Errorf("unsupported value kind %q", spec.kind)
}

// writeValue 写入偏好值；nil 表示删除键。
func writeValue(ctx context.Context, spec settingSpec, value *prefValue) error {
	var cmd *exec.Cmd
	if value == nil {
		cmd = exec.CommandContext(ctx, "/usr/bin/defaults", "delete", spec.domain, spec.key)
	} else {
		args := []string{"write", spec.domain, spec.key}
		switch value.kind {
		case kindBool:
			args = append(args, "-bool", strconv.FormatBool(value.b))
		case kindInt:
			args = append(args, "-int", strconv.FormatInt(value.i, 10))
		case kindText:
			args = append(args, "-string", value.s)
		default:
			return fmt.Errorf("unsupported value kind %q", value.kind)
		}
		cmd = exec.CommandContext(ctx, "/usr/bin/defaults", args...)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		// defaults delete 在键不存在时返回非零，但这正是期望的默认状态。
		if value == nil && strings.Contains(strings.ToLower(string(output)), "does not exist") {
			return nil
		}
		return fmt.Errorf("defaults %s %s %s: %w (%s)", cmd.Args[1], spec.domain, spec.key, err, strings.TrimSpace(string(output)))
	}
	return nil
}
