package services

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// settingsTransferVersion 是导入导出文件的结构版本。
const settingsTransferVersion = 1

// settingsTransfer 表示一份可迁移的清理配置。只导出影响清理行为的字段，
// 不导出 API Key、主题、语言等本机偏好。
type settingsTransfer struct {
	Version     int      `json:"version"`
	ExportedAt  string   `json:"exportedAt"`
	ScanRoots   []string `json:"scanRoots"`
	Categories  []string `json:"scanCategories"`
	ScanSystem  bool     `json:"scanSystemCaches"`
	MinItemMB   int      `json:"minItemMB"`
	MaxItemMB   int      `json:"maxItemMB"`
	Ignored     []string `json:"ignoredRuleIds"`
	Method      string   `json:"defaultMethod"`
	KeepDays    int      `json:"keepRecentDays"`
	BudgetItems int      `json:"budgetMaxItems"`
	BudgetBytes int64    `json:"budgetMaxBytes"`
	BudgetSens  int      `json:"budgetMaxSensitive"`
	Sysmaint    bool     `json:"sysmaintEnabled"`
	Protected   []string `json:"customProtectedNames"`
	Exts        []string `json:"customProtectedExts"`
}

// SettingsTransferPreviewDTO 是导入预览：只给摘要，不直接应用。
type SettingsTransferPreviewDTO struct {
	OK         bool     `json:"ok"`
	Message    string   `json:"message,omitempty"`
	ScanRoots  []string `json:"scanRoots"`
	Categories []string `json:"scanCategories"`
	Ignored    []string `json:"ignoredRuleIds"`
	Method     string   `json:"method"`
	Sysmaint   bool     `json:"sysmaintEnabled"`
}

// ExportCleanupSettings 打开保存对话框，把可迁移的清理配置写入用户选择的文件。
// 取消返回空串；失败返回错误提示。
func (s *SettingsService) ExportCleanupSettings() string {
	app := application.Get()
	if app == nil {
		return "application unavailable"
	}
	path, err := app.Dialog.SaveFile().
		CanCreateDirectories(true).
		SetFilename("cachepal-settings.json").
		AddFilter("CachePal Settings", "*.json").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return ""
	}
	st := s.LoadSettings()
	payload := settingsTransfer{
		Version:     settingsTransferVersion,
		ExportedAt:  time.Now().UTC().Format(time.RFC3339),
		ScanRoots:   st.ScanRoots,
		Categories:  st.ScanCategories,
		ScanSystem:  st.ScanSystemCaches,
		MinItemMB:   st.MinItemMB,
		MaxItemMB:   st.MaxItemMB,
		Ignored:     st.IgnoredRuleIDs,
		Method:      st.DefaultMethod,
		KeepDays:    st.KeepRecentDays,
		BudgetItems: st.BudgetMaxItems,
		BudgetBytes: st.BudgetMaxBytes,
		BudgetSens:  st.BudgetMaxSensitive,
		Sysmaint:    st.SysmaintProcess || st.SysmaintRegistry || st.SysmaintUninstall || st.SysmaintDisk,
		Protected:   st.CustomProtectedNames,
		Exts:        st.CustomProtectedExts,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err.Error()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err.Error()
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return err.Error()
	}
	return ""
}

// ImportCleanupSettingsPreview 读取导出文件并返回可确认的摘要。
// 不在此处写设置，避免一次文件选择就静默改写本机配置。
func (s *SettingsService) ImportCleanupSettingsPreview() SettingsTransferPreviewDTO {
	app := application.Get()
	if app == nil {
		return SettingsTransferPreviewDTO{OK: false, Message: "application unavailable"}
	}
	path, err := app.Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		AddFilter("CachePal Settings", "*.json").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return SettingsTransferPreviewDTO{OK: false, Message: "cancelled"}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return SettingsTransferPreviewDTO{OK: false, Message: err.Error()}
	}
	var payload settingsTransfer
	if err := json.Unmarshal(raw, &payload); err != nil {
		return SettingsTransferPreviewDTO{OK: false, Message: "invalid settings file"}
	}
	if payload.Version != settingsTransferVersion {
		return SettingsTransferPreviewDTO{OK: false, Message: fmt.Sprintf("unsupported version %d", payload.Version)}
	}
	categories := payload.Categories
	if len(categories) == 0 {
		categories = defaultScanCategories
	}
	method := payload.Method
	if method != "trash" && method != "permanent" {
		method = "trash"
	}
	return SettingsTransferPreviewDTO{
		OK:         true,
		ScanRoots:  payload.ScanRoots,
		Categories: categories,
		Ignored:    payload.Ignored,
		Method:     method,
		Sysmaint:   payload.Sysmaint,
	}
}

// ApplyCleanupSettingsImport 把确认过的导入摘要写入当前设置。
// 只写导出范围内允许的字段；其余设置保持本机原样。
func (s *SettingsService) ApplyCleanupSettingsImport(preview SettingsTransferPreviewDTO) string {
	if !preview.OK {
		return "import not confirmed"
	}
	st := s.LoadSettings()
	st.ScanRoots = preview.ScanRoots
	st.ScanCategories = preview.Categories
	st.ScanSystemCaches = preview.Sysmaint
	st.MinItemMB = 0
	st.MaxItemMB = 0
	st.IgnoredRuleIDs = preview.Ignored
	st.DefaultMethod = preview.Method
	st.SysmaintProcess = preview.Sysmaint
	st.SysmaintRegistry = preview.Sysmaint
	st.SysmaintUninstall = preview.Sysmaint
	st.SysmaintDisk = preview.Sysmaint
	return s.SaveSettings(st)
}
