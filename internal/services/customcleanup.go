package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/customcleanup"
)

const customCleanupSessionLimit = 8

// CustomCleanupRuleDTO mirrors the frontend rule draft. Size limits are in MB;
// -1 means "unlimited" so the binding uses plain numbers instead of null.
type CustomCleanupRuleDTO struct {
	SchemaVersion          int      `json:"schemaVersion"`
	ID                     string   `json:"id"`
	Name                   string   `json:"name"`
	Roots                  []string `json:"roots"`
	NamePatterns           []string `json:"namePatterns"`
	MinimumMB              float64  `json:"minimumMB"`
	MaximumMB              float64  `json:"maximumMB"`
	ModifiedMode           string   `json:"modifiedMode"`
	ModifiedDays           int      `json:"modifiedDays"`
	Recursive              bool     `json:"recursive"`
	RemoveEmptyDirectories bool     `json:"removeEmptyDirectories"`
	SameFilesystem         bool     `json:"sameFilesystem"`
}

// CustomCleanupPreferencesDTO is the persisted rule set.
type CustomCleanupPreferencesDTO struct {
	SchemaVersion        int                    `json:"schemaVersion"`
	IncludeStandardRules bool                   `json:"includeStandardRules"`
	Rules                []CustomCleanupRuleDTO `json:"rules"`
}

// CustomScanPrepareDTO is the authoritative result of a custom rule scan.
// Other services consume it by scanID; the frontend cannot substitute rules.
type CustomScanPrepareDTO struct {
	ScanID        string   `json:"scanId"`
	FileCount     int      `json:"fileCount"`
	BytesCount    int64    `json:"bytesCount"`
	EmptyDirCount int      `json:"emptyDirCount"`
	MissingRoots  int      `json:"missingRoots"`
	Truncated     bool     `json:"truncated"`
	Roots         []string `json:"roots"`
	RuleNames     []string `json:"ruleNames"`
}

type customCleanupSession struct {
	scanID          string
	preferences     customcleanup.Preferences
	result          customcleanup.ScanResult
	includeStandard bool
}

// CustomCleanupService owns rule persistence and the authoritative scan
// session shared by every page's custom-cleanup entry point.
type CustomCleanupService struct {
	ctx  context.Context
	path string

	mu       sync.Mutex
	sessions map[string]*customCleanupSession
	order    []string
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*CustomCleanupService)(nil)

func (s *CustomCleanupService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	s.sessions = map[string]*customCleanupSession{}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		home := homeDir()
		if home == "" {
			return nil
		}
		dir = filepath.Join(home, ".cachepal")
	} else {
		dir = filepath.Join(dir, "CachePal")
	}
	if err := os.MkdirAll(dir, 0o700); err == nil {
		s.path = filepath.Join(dir, "custom-cleanup.json")
	}
	return nil
}

func (s *CustomCleanupService) context() context.Context {
	if s.ctx == nil {
		return context.Background()
	}
	return s.ctx
}

// LoadPreferences returns the saved rules, or a single unsaved empty rule on
// first use so the dialog matches the reference implementation.
func (s *CustomCleanupService) LoadPreferences() CustomCleanupPreferencesDTO {
	prefs := s.read()
	return toPreferencesDTO(prefs)
}

func (s *CustomCleanupService) read() customcleanup.Preferences {
	empty := customcleanup.Preferences{
		SchemaVersion:        customcleanup.SchemaVersion,
		IncludeStandardRules: true,
		Rules:                []customcleanup.Rule{},
	}
	if s.path == "" {
		return empty
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return empty
	}
	var prefs customcleanup.Preferences
	if err := json.Unmarshal(data, &prefs); err != nil {
		return empty
	}
	if err := customcleanup.Validate(prefs); err != nil {
		return empty
	}
	return customcleanup.Normalize(prefs)
}

// SavePreferences validates and persists the rule set. Invalid rules are
// rejected with a readable reason instead of being silently dropped.
func (s *CustomCleanupService) SavePreferences(prefs CustomCleanupPreferencesDTO) error {
	core := fromPreferencesDTO(prefs)
	if err := customcleanup.Validate(core); err != nil {
		return err
	}
	core = customcleanup.Normalize(core)
	if s.path == "" {
		return errors.New("无法定位配置目录")
	}
	data, err := json.MarshalIndent(core, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	return nil
}

// PrepareScan validates the draft, scans the filesystem and publishes an
// authoritative session. Cleanup services resolve files by scanID only.
func (s *CustomCleanupService) PrepareScan(prefs CustomCleanupPreferencesDTO) (CustomScanPrepareDTO, error) {
	core := fromPreferencesDTO(prefs)
	if err := customcleanup.Validate(core); err != nil {
		return CustomScanPrepareDTO{}, err
	}
	core = customcleanup.Normalize(core)
	protected := func(path string) error { return newSkillsPolicy().Check(path) }
	result, err := customcleanup.Scan(s.context(), core.Rules, protected, nil)
	if err != nil {
		return CustomScanPrepareDTO{}, err
	}
	scanID := newTaskID()
	roots := make([]string, 0, len(core.Rules))
	names := make([]string, 0, len(core.Rules))
	for _, rule := range core.Rules {
		roots = append(roots, rule.Roots...)
		names = append(names, rule.Name)
	}
	s.mu.Lock()
	s.sessions[scanID] = &customCleanupSession{
		scanID: scanID, preferences: core, result: result,
		includeStandard: core.IncludeStandardRules,
	}
	s.order = append(s.order, scanID)
	for len(s.order) > customCleanupSessionLimit {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.sessions, oldest)
	}
	s.mu.Unlock()
	var bytes int64
	for _, f := range result.Files {
		bytes += f.Size
	}
	return CustomScanPrepareDTO{
		ScanID: scanID, FileCount: len(result.Files), BytesCount: bytes,
		EmptyDirCount: len(result.EmptyDirectories), MissingRoots: result.MissingRoots,
		Truncated: result.Truncated, Roots: roots, RuleNames: names,
	}, nil
}

// resolve returns the authoritative session after verifying the draft has not
// changed since the scan. Rules and scope are compared exactly (MangoDisk
// session semantics); missing directories that reappear stay unauthorized.
func (s *CustomCleanupService) resolve(scanID string, prefs CustomCleanupPreferencesDTO, includeStandard bool) (*customCleanupSession, error) {
	if s == nil {
		return nil, errors.New("自定义清理服务未初始化")
	}
	s.mu.Lock()
	session := s.sessions[scanID]
	s.mu.Unlock()
	if session == nil {
		return nil, errors.New("自定义清理结果已过期，请重新扫描")
	}
	core := customcleanup.Normalize(fromPreferencesDTO(prefs))
	if !sameRules(session.preferences.Rules, core.Rules) {
		return nil, errors.New("自定义清理规则与扫描结果不一致，请重新扫描")
	}
	if session.includeStandard != includeStandard {
		return nil, errors.New("扫描范围与结果不一致，请重新扫描")
	}
	return session, nil
}

func sameRules(a, b []customcleanup.Rule) bool {
	if len(a) != len(b) {
		return false
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func toPreferencesDTO(prefs customcleanup.Preferences) CustomCleanupPreferencesDTO {
	rules := make([]CustomCleanupRuleDTO, 0, len(prefs.Rules))
	for _, r := range prefs.Rules {
		dto := CustomCleanupRuleDTO{
			SchemaVersion: r.SchemaVersion, ID: r.ID, Name: r.Name,
			Roots: append([]string{}, r.Roots...), NamePatterns: append([]string{}, r.NamePatterns...),
			MinimumMB: -1, MaximumMB: -1,
			ModifiedMode: r.ModifiedTime.Mode, ModifiedDays: r.ModifiedTime.Days,
			Recursive: r.Recursive, RemoveEmptyDirectories: r.RemoveEmptyDirectories,
			SameFilesystem: r.SameFilesystem,
		}
		if r.MinimumBytes != nil {
			dto.MinimumMB = float64(*r.MinimumBytes) / (1024 * 1024)
		}
		if r.MaximumBytes != nil {
			dto.MaximumMB = float64(*r.MaximumBytes) / (1024 * 1024)
		}
		rules = append(rules, dto)
	}
	return CustomCleanupPreferencesDTO{
		SchemaVersion: prefs.SchemaVersion, IncludeStandardRules: prefs.IncludeStandardRules,
		Rules: rules,
	}
}

func fromPreferencesDTO(dto CustomCleanupPreferencesDTO) customcleanup.Preferences {
	rules := make([]customcleanup.Rule, 0, len(dto.Rules))
	for _, r := range dto.Rules {
		rule := customcleanup.Rule{
			SchemaVersion: customcleanup.SchemaVersion, ID: r.ID, Name: r.Name,
			Roots: append([]string{}, r.Roots...), NamePatterns: append([]string{}, r.NamePatterns...),
			ModifiedTime: customcleanup.ModifiedTime{Mode: r.ModifiedMode, Days: r.ModifiedDays},
			Recursive:    r.Recursive, RemoveEmptyDirectories: r.RemoveEmptyDirectories,
			SameFilesystem: r.SameFilesystem,
		}
		if r.MinimumMB >= 0 {
			b := int64(r.MinimumMB * 1024 * 1024)
			rule.MinimumBytes = &b
		}
		if r.MaximumMB >= 0 {
			b := int64(r.MaximumMB * 1024 * 1024)
			rule.MaximumBytes = &b
		}
		rules = append(rules, rule)
	}
	return customcleanup.Preferences{
		SchemaVersion: customcleanup.SchemaVersion, IncludeStandardRules: dto.IncludeStandardRules,
		Rules: rules,
	}
}

// SelectFolders opens a native multi-selection directory dialog for the rule
// editor. Cancel returns an empty slice.
func (s *CustomCleanupService) SelectFolders() []string {
	app := application.Get()
	if app == nil {
		return []string{}
	}
	paths, err := app.Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("选择扫描目录").
		PromptForMultipleSelection()
	if err != nil {
		return []string{}
	}
	return paths
}

// Reveal opens a directory in the system file manager.
func (s *CustomCleanupService) Reveal(path string) string {
	if path == "" {
		return "empty path"
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "windows":
		cmd = exec.Command("explorer", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return err.Error()
	}
	go func() { _ = cmd.Wait() }()
	return ""
}
