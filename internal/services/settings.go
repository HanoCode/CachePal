package services

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SettingsService persists user preferences to a JSON file under the user's
// config directory. It is a thin Wails binding: the frontend calls
// LoadSettings/SaveSettings and the backend owns the single source of truth,
// replacing the localStorage-based mock in api.ts.
//
// Field names mirror frontend/src/services/types.ts `Settings` exactly, so the
// generated bindings round-trip without a translation layer.
type SettingsService struct {
	path     string
	mu       sync.RWMutex
	snapshot *Settings
}

// AiHeader 是一条自定义请求头（mangodisk AiCustomHeader 同构）。
type AiHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// ModelPrice 是一个模型的 token 单价（USD / 百万 token），用于本地用量估算。
// 单价由用户维护，不联网抓取；未配置的模型在用量页单独标注，不按 0 计算。
type ModelPrice struct {
	Model      string  `json:"model"`
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead"`
	CacheWrite float64 `json:"cacheWrite"`
}

// Settings mirrors frontend `Settings`. Zero values are not meaningful — the
// frontend always merges over DefaultSettings, and SaveSettings persists the
// full object, so the backend just stores and returns it verbatim.
type Settings struct {
	// General
	Language    string `json:"language"`
	Theme       string `json:"theme"`
	CloseAction string `json:"closeAction"`

	// Cleaning
	DefaultMethod     string `json:"defaultMethod"`
	AutoClean         bool   `json:"autoClean"`
	AutoCleanSchedule string `json:"autoCleanSchedule"`
	KeepRecentDays    int    `json:"keepRecentDays"`

	// Notifications
	NotifyOnComplete   bool `json:"notifyOnComplete"`
	LowDiskThresholdGb int  `json:"lowDiskThresholdGb"`

	// Rules
	CustomRulesDir string `json:"customRulesDir"`
	// AllowBuiltinRuleEdit 默认关闭；开启后同 ID 的自定义规则或远程规则包可覆盖内置规则。
	AllowBuiltinRuleEdit bool `json:"allowBuiltinRuleEdit"`
	// RuleStoreURL 是远程规则商店清单地址；为空时使用本地缓存或内置空清单。
	RuleStoreURL     string `json:"ruleStoreURL"`
	MouseHaloEnabled bool   `json:"mouseHaloEnabled"`

	// Updates
	AutoCheckUpdates bool `json:"autoCheckUpdates"`

	// Advanced
	ConfirmPolicy    string `json:"confirmPolicy"`
	ScanSystemCaches bool   `json:"scanSystemCaches"`

	// 启动行为与扫描范围
	AutoScanOnLaunch bool     `json:"autoScanOnLaunch"`
	ScanCategories   []string `json:"scanCategories"`
	AutoStart        bool     `json:"autoStart"`
	// ScanRoots 扫描范围：盘符或目录列表；为空表示全盘。
	ScanRoots []string `json:"scanRoots"`

	// 以下字段来自 2026-12-01 集成裁决（temp/cache-cleanup-integration-design.md）。
	// Cleaning
	MinItemMB            int      `json:"minItemMB"`
	MaxItemMB            int      `json:"maxItemMB"`
	BudgetMaxItems       int      `json:"budgetMaxItems"`
	BudgetMaxBytes       int64    `json:"budgetMaxBytes"`
	BudgetMaxSensitive   int      `json:"budgetMaxSensitive"`
	IgnoredRuleIDs       []string `json:"ignoredRuleIds"`
	HistoryRetentionDays int      `json:"historyRetentionDays"`
	// ScanHistoryCount 扫描历史保留条数：每次扫描都记录，0 = 不记录。
	ScanHistoryCount int `json:"scanHistoryCount"`
	// ScanTrendEnabled 扫描快照差分（默认开）：只读持久化按来源大小，展示增长榜。
	ScanTrendEnabled bool  `json:"scanTrendEnabled"`
	ShowUnknownItems bool  `json:"showUnknownItems"`
	TimeBuckets      []int `json:"timeBuckets"`
	TargetFreeGB     int   `json:"targetFreeGB"`

	// AI tools
	AgentDeepClean     bool `json:"agentDeepClean"`
	AgentRetentionDays int  `json:"agentRetentionDays"`
	AgentKeepArchived  bool `json:"agentKeepArchived"`
	// SessionArchive* 驱动会话归档（design-baseline §6 / P1-1）。默认关。
	SessionArchiveEnabled  bool `json:"sessionArchiveEnabled"`
	SessionArchiveMaxAge   int  `json:"sessionArchiveMaxAgeDays"`
	SessionArchiveInactive int  `json:"sessionArchiveMaxInactivityDays"`
	SessionArchiveMaxCount int  `json:"sessionArchiveMaxSessionsPerAgent"`
	// FileArchive* 驱动通用旧文件归档。默认关；只压缩不删除原文件。
	FileArchiveEnabled    bool `json:"fileArchiveEnabled"`
	FileArchiveMinAgeDays int  `json:"fileArchiveMinAgeDays"`
	// Per-agent retention overrides (P1-1b): map[agent]maxAgeDays.
	SessionArchivePerAgent map[string]int `json:"sessionArchivePerAgent"`
	SkillsManagement       bool           `json:"skillsManagement"`
	SkillsAutoCheckUpdates bool           `json:"skillsAutoCheckUpdates"`
	SkillDirs              []string       `json:"skillDirs"`
	SkillIdleWindowDays    int            `json:"skillIdleWindowDays"`

	// Space accounting
	SizeAccounting    string   `json:"sizeAccounting"`
	SpaceReconcile    bool     `json:"spaceReconcile"`
	LargeFilesEnabled bool     `json:"largeFilesEnabled"`
	LargeFileMinMB    int      `json:"largeFileMinMB"`
	LargeFilesRoots   []string `json:"largeFilesRoots"`
	// DuplicateFiles* 驱动重复文件清理（系统维护模块）。默认开；
	// MinKB 单位为 KB（mangodisk 预设 200KB/1MB/10MB/100MB/500MB）。
	DuplicateFilesEnabled bool     `json:"duplicateFilesEnabled"`
	DuplicateFileMinKB    int      `json:"duplicateFileMinKB"`
	DuplicateFilesRoots   []string `json:"duplicateFilesRoots"`
	// DuplicateKeeperRule 是前端智能选择的保留规则：
	// shortestPath / shortestName / oldestModified / newestModified。
	DuplicateKeeperRule  string  `json:"duplicateKeeperRule"`
	SimilarPhotosEnabled bool    `json:"similarPhotosEnabled"`
	PhotoSimilarity      float64 `json:"photoSimilarity"`
	PhotoScanLimit       int     `json:"photoScanLimit"`
	AppResidueEnabled    bool    `json:"appResidueEnabled"`

	// 系统维护模块开关（docs/sysmaint-design.md §4）：全部默认开，开启后
	// 才渲染对应侧栏入口与服务方法可用；不进主清理链路。
	SysmaintMetrics     bool `json:"sysmaintMetrics"`
	SysmaintProcess     bool `json:"sysmaintProcess"`
	SysmaintStartup     bool `json:"sysmaintStartup"`
	SysmaintUninstall   bool `json:"sysmaintUninstall"`
	SysmaintRegistry    bool `json:"sysmaintRegistry"`
	SysmaintContextMenu bool `json:"sysmaintContextMenu"` // Windows 右键菜单残留清理，默认开
	SysmaintSlim        bool `json:"sysmaintSlim"`
	SysmaintDisk        bool `json:"sysmaintDisk"`     // 磁盘空间分析（只读分析 + 回收站删除）
	InstallerEnabled    bool `json:"installerEnabled"` // 安装包清理（默认开；只读扫描 + 回收站删除）

	// 软件信息库（随仓库分发的 Homebrew Cask / winget 元数据，简介已译为中文）
	// AppCatalogURL 是「检查更新」的数据源地址；为空时使用本仓库的默认地址。
	AppCatalogURL string `json:"appCatalogURL"`

	// AI analysis
	AIExplain   bool   `json:"aiExplain"`
	AIProvider  string `json:"aiProvider"` // ollama | openai-compatible
	AIEndpoint  string `json:"aiEndpoint"`
	AIModel     string `json:"aiModel"`
	AIAPIKey    string `json:"aiApiKey"`    // 用户提供的 API Key，仅发送到配置的 endpoint
	AIReasoning string `json:"aiReasoning"` // default | disabled（disabled 对齐 mangodisk：发送 thinking/enable_thinking 关闭标志）
	// AITemperature / AIMaxTokens 为 nil 表示「服务商默认」：请求体不携带该字段
	// （mangodisk transport.rs 同语义：只有显式覆盖才写入 body）。
	AITemperature *float64 `json:"aiTemperature"`
	AIMaxTokens   *int     `json:"aiMaxTokens"`
	AITimeoutMs   int      `json:"aiTimeoutMs"`
	AIBatchSize   int      `json:"aiBatchSize"`
	// AICustomHeaders 追加到 AI 请求的自定义请求头（name/value）；
	// 值支持 {uuid}/{timestamp} 占位符，每次请求展开一次。
	AICustomHeaders []AiHeader `json:"aiCustomHeaders"`

	// ModelPrices 是本地 token 用量估算使用的模型价目表（USD / 百万 token）。
	// 仅用于「用量与花费」展示，不参与任何清理决策；未配置的模型不按 0 计价。
	ModelPrices []ModelPrice `json:"modelPrices"`
	// ModelBudgetUSD 是 30 天用量的预算上限（USD）；0 表示不设预算。
	// 只用于展示进度，不阻止任何操作。
	ModelBudgetUSD float64 `json:"modelBudgetUSD"`

	// Safety
	RefCheckEnabled      bool     `json:"refCheckEnabled"`
	RefCheckScope        string   `json:"refCheckScope"`
	RefCheckBudgetMs     int      `json:"refCheckBudgetMs"`
	ProductionGlobs      []string `json:"productionGlobs"`
	BackupLedgerPath     string   `json:"backupLedgerPath"`
	CloudSyncProtected   bool     `json:"cloudSyncProtected"`
	UserDirsProtected    bool     `json:"userDirsProtected"`
	AllowUserDirsCleanup bool     `json:"allowUserDirsCleanup"`
	CustomProtectedNames []string `json:"customProtectedNames"`
	CustomProtectedExts  []string `json:"customProtectedExts"`
	// CustomProtectedPaths 是用户自定义路径白名单（前缀匹配）：命中的路径及其
	// 子路径在任何清理入口都不可删除，优先级低于内置硬红线但高于所有规则。
	CustomProtectedPaths []string `json:"customProtectedPaths"`
	// AllowCleanupPaths 是用户显式放行的清理路径（前缀匹配）：豁免用户目录
	// 红线与受保护文件名/扩展名；系统、云盘、凭证红线仍然生效。
	AllowCleanupPaths []string `json:"allowCleanupPaths"`
	LinuxTrashBackend string   `json:"linuxTrashBackend"`

	// Performance
	PerfGate            bool    `json:"perfGate"`
	GateMinFreeGBScan   int     `json:"gateMinFreeGBScan"`
	GateMinFreeGBClean  int     `json:"gateMinFreeGBClean"`
	GateMaxLoad         float64 `json:"gateMaxLoad"`
	GateMinMemGB        float64 `json:"gateMinMemGB"`
	GateBatchSize       int     `json:"gateBatchSize"`
	GateCheckIntervalMs int     `json:"gateCheckIntervalMs"`

	// Auto clean
	AutoCleanTime        string `json:"autoCleanTime"`
	AutoCleanRiskMax     string `json:"autoCleanRiskMax"`
	AutoCleanRequireIdle bool   `json:"autoCleanRequireIdle"`

	// Policy budget
	PolicyMaxItems     int `json:"policyMaxItems"`
	PolicyMaxBytesMB   int `json:"policyMaxBytesMB"`
	PolicyMaxSensitive int `json:"policyMaxSensitive"`

	// SettingsVersion 用于一次性迁移旧版设置，不暴露给前端。
	SettingsVersion int `json:"settingsVersion"`
}

// defaultScanCategories 是默认勾选的扫描分类：仅 AI Agent 与开发工具。
// 其余分类（开发环境、浏览器、系统、其他）默认关闭，用户可在设置中勾选。
var defaultScanCategories = []string{"agent", "devtool"}

// legacyScanCategories 是旧版全选默认值；加载旧配置时迁移为上面的默认集合。
var legacyScanCategories = []string{"agent", "devtool", "devenv", "browser", "system", "other"}

// ServiceStartup resolves the config path once. The signature matches Wails3's
// recognised lifecycle hook so it is invoked automatically at startup.
func (s *SettingsService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		// Fall back to the home dotfile so settings still persist.
		home := homeDir()
		if home == "" {
			return nil // nowhere to persist; Load returns defaults
		}
		s.path = filepath.Join(home, ".cachepal", "settings.json")
	} else {
		s.path = filepath.Join(cfgDir, "CachePal", "settings.json")
	}
	// 启动时即发布路径白名单：各服务的 executor 在 ServiceStartup 装配策略快照，
	// 若等到前端首次 LoadSettings，启动窗口内的策略会漏掉用户白名单。
	_ = s.LoadSettings()
	return nil
}

// DefaultSettings returns the built-in defaults. They mirror
// api.ts `defaultSettings` so a fresh install matches the mock behaviour.
func (s *SettingsService) DefaultSettings() Settings {
	return Settings{
		Language:             "zh-CN",
		Theme:                "light",
		CloseAction:          "tray",
		AutoStart:            true,
		DefaultMethod:        "trash",
		AutoClean:            false,
		AutoCleanSchedule:    "weekly",
		KeepRecentDays:       30,
		NotifyOnComplete:     true,
		LowDiskThresholdGb:   20,
		CustomRulesDir:       "~/.cachepal/rules",
		AllowBuiltinRuleEdit: false,
		RuleStoreURL:         "",
		MouseHaloEnabled:     false,
		ConfirmPolicy:        "non-regenerable",
		ScanSystemCaches:     false,
		AutoScanOnLaunch:     false,
		ScanCategories:       append([]string{}, defaultScanCategories...),
		ScanRoots:            []string{},
		AutoCheckUpdates:     true,

		MinItemMB:            0,
		MaxItemMB:            0,
		IgnoredRuleIDs:       []string{},
		HistoryRetentionDays: 90,
		ScanHistoryCount:     5,
		ScanTrendEnabled:     true,
		ShowUnknownItems:     true,
		TimeBuckets:          []int{0, 1, 3, 7, 14, 30, 90, 180, 365},
		TargetFreeGB:         0,

		AgentDeepClean:         false,
		AgentRetentionDays:     30,
		AgentKeepArchived:      true,
		SessionArchiveEnabled:  true,
		SessionArchiveMaxAge:   30,
		SessionArchiveInactive: 7,
		SessionArchiveMaxCount: 10,
		FileArchiveEnabled:     true,
		FileArchiveMinAgeDays:  90,
		SessionArchivePerAgent: map[string]int{"codex": 14, "claude": 30},
		SkillsManagement:       true,
		SkillsAutoCheckUpdates: true,
		SkillDirs:              []string{"~/.agents/skills", "~/.claude/skills", "~/.codex/skills", "~/.config/opencode/skills", "~/.workbuddy/skills"},
		SkillIdleWindowDays:    14,

		SizeAccounting:        "reclaimable",
		SpaceReconcile:        true,
		LargeFilesEnabled:     true,
		LargeFileMinMB:        100,
		LargeFilesRoots:       []string{},
		DuplicateFilesEnabled: true,
		DuplicateFileMinKB:    200,
		DuplicateFilesRoots:   []string{},
		DuplicateKeeperRule:   "shortestPath",
		SimilarPhotosEnabled:  true,
		PhotoSimilarity:       0.92,
		PhotoScanLimit:        5000,
		AppResidueEnabled:     true,

		// 系统维护模块：全部默认开（覆盖 docs/sysmaint-design.md 原「默认关」硬约束 2）。
		SysmaintMetrics:     true,
		SysmaintProcess:     true,
		SysmaintStartup:     true,
		SysmaintUninstall:   true,
		SysmaintRegistry:    true,
		SysmaintContextMenu: true,
		SysmaintSlim:        true,
		SysmaintDisk:        true,
		InstallerEnabled:    true,

		// 软件信息库：数据源地址留空表示用本仓库默认地址。
		AppCatalogURL: "",

		AIExplain:       false,
		AIProvider:      "ollama",
		AIEndpoint:      "http://127.0.0.1:11434",
		AIModel:         "",
		AIAPIKey:        "",
		AIReasoning:     "default",
		AITemperature:   nil, // 服务商默认
		AIMaxTokens:     nil, // 服务商默认
		AITimeoutMs:     8000,
		AIBatchSize:     20,
		AICustomHeaders: []AiHeader{},
		ModelPrices:     []ModelPrice{},

		RefCheckEnabled:      true,
		RefCheckScope:        "project",
		RefCheckBudgetMs:     2000,
		ProductionGlobs:      []string{},
		BackupLedgerPath:     "~/.cachepal/backup-ledger.json",
		CloudSyncProtected:   true,
		UserDirsProtected:    true,
		AllowUserDirsCleanup: false,
		CustomProtectedNames: []string{},
		CustomProtectedExts:  []string{},
		CustomProtectedPaths: []string{},
		AllowCleanupPaths:    []string{},
		LinuxTrashBackend:    "auto",

		// 性能门禁默认关闭：由用户在「设置 → 性能」中主动开启。
		// 关闭后扫描/清理不再因剩余磁盘、CPU 负载或内存不足被拦截。
		PerfGate:            false,
		GateMinFreeGBScan:   5,
		GateMinFreeGBClean:  2,
		GateMaxLoad:         4.0,
		GateMinMemGB:        1.0,
		GateBatchSize:       50,
		GateCheckIntervalMs: 1000,

		AutoCleanTime:        "03:00",
		AutoCleanRiskMax:     "safe",
		AutoCleanRequireIdle: true,

		PolicyMaxItems:     0,
		PolicyMaxBytesMB:   0,
		PolicyMaxSensitive: 0,

		SettingsVersion: 3,
	}
}

// LoadSettings returns the persisted settings, merged over the defaults so a
// partially-written or older file never leaves a field empty. A missing or
// corrupt file falls back to defaults rather than erroring the UI.
func (s *SettingsService) LoadSettings() Settings {
	s.mu.RLock()
	if s.snapshot != nil {
		st := cloneSettings(*s.snapshot)
		s.mu.RUnlock()
		publishProtectedPaths(st)
		return st
	}
	s.mu.RUnlock()
	s.mu.Lock()
	if s.snapshot == nil {
		st := s.loadSettingsFromDisk()
		s.snapshot = &st
	}
	st := cloneSettings(*s.snapshot)
	s.mu.Unlock()
	publishProtectedPaths(st)
	return st
}

// cloneSettings 隔离切片、映射和指针，调用方修改返回值不会污染内存快照。
func cloneSettings(st Settings) Settings {
	st.ScanCategories = cloneSettingSlice(st.ScanCategories)
	st.ScanRoots = cloneSettingSlice(st.ScanRoots)
	st.IgnoredRuleIDs = cloneSettingSlice(st.IgnoredRuleIDs)
	st.TimeBuckets = cloneSettingSlice(st.TimeBuckets)
	st.SkillDirs = cloneSettingSlice(st.SkillDirs)
	st.LargeFilesRoots = cloneSettingSlice(st.LargeFilesRoots)
	st.DuplicateFilesRoots = cloneSettingSlice(st.DuplicateFilesRoots)
	st.AICustomHeaders = cloneSettingSlice(st.AICustomHeaders)
	st.ModelPrices = cloneSettingSlice(st.ModelPrices)
	st.ProductionGlobs = cloneSettingSlice(st.ProductionGlobs)
	st.CustomProtectedNames = cloneSettingSlice(st.CustomProtectedNames)
	st.CustomProtectedExts = cloneSettingSlice(st.CustomProtectedExts)
	st.CustomProtectedPaths = cloneSettingSlice(st.CustomProtectedPaths)
	st.AllowCleanupPaths = cloneSettingSlice(st.AllowCleanupPaths)
	if st.SessionArchivePerAgent != nil {
		m := make(map[string]int, len(st.SessionArchivePerAgent))
		for k, v := range st.SessionArchivePerAgent {
			m[k] = v
		}
		st.SessionArchivePerAgent = m
	}
	if st.AITemperature != nil {
		v := *st.AITemperature
		st.AITemperature = &v
	}
	if st.AIMaxTokens != nil {
		v := *st.AIMaxTokens
		st.AIMaxTokens = &v
	}
	return st
}

func cloneSettingSlice[T any](v []T) []T {
	if v == nil {
		return nil
	}
	return append(make([]T, 0, len(v)), v...)
}

// 当前生效的路径白名单只读副本。newSkillsPolicy 等不接收 Settings 的
// 策略构造函数从这里取值，保证主清理、大文件、重复文件、安装包、隔离区
// 等所有删除入口共用同一份白名单；LoadSettings / SaveSettings 负责发布。
var (
	protectedPathsMu     sync.RWMutex
	activeProtectedPaths []string
)

func publishProtectedPaths(st Settings) {
	protectedPathsMu.Lock()
	activeProtectedPaths = cloneSettingSlice(st.CustomProtectedPaths)
	protectedPathsMu.Unlock()
}

func currentProtectedPaths() []string {
	protectedPathsMu.RLock()
	defer protectedPathsMu.RUnlock()
	return cloneSettingSlice(activeProtectedPaths)
}

// loadSettingsFromDisk 仅在首次读取时调用；后续修改统一通过 SaveSettings 发布。
func (s *SettingsService) loadSettingsFromDisk() Settings {
	def := s.DefaultSettings()
	if s.path == "" {
		return def
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return def
	}
	// Decode over the defaults: json.Unmarshal only overwrites keys present in
	// the file, so a partially-written or older file never blanks a field.
	merged := def
	if err := json.Unmarshal(raw, &merged); err != nil {
		return def
	}
	// v1 配置保存了旧版「全分类」默认值；迁移一次到新的默认勾选集合。
	// 用户显式保存过 v2 则原样保留，避免覆盖用户选择。版本号从原始 JSON
	// 读取：merged 已带默认值 2，直接用它无法识别缺少该字段的旧文件。
	var rawVersion struct {
		SettingsVersion int      `json:"settingsVersion"`
		ScanCategories  []string `json:"scanCategories"`
	}
	if err := json.Unmarshal(raw, &rawVersion); err == nil &&
		rawVersion.SettingsVersion < 2 && equalStrings(rawVersion.ScanCategories, legacyScanCategories) {
		merged.ScanCategories = append([]string{}, defaultScanCategories...)
	}
	// v2 → v3：性能门禁默认值由「开」改为「关」。旧文件里的 true 多半是
	// 历史默认值而非用户主动选择，统一迁移到新默认；用户之后仍可手动开启。
	if err := json.Unmarshal(raw, &rawVersion); err == nil && rawVersion.SettingsVersion < 3 {
		merged.PerfGate = def.PerfGate
	}
	merged.SettingsVersion = 3
	return merged
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SaveSettings persists the full settings object, creating the config dir if
// needed. It returns an error string (not error) because Wails bindings
// surface a Go error as a rejected promise; the frontend prefers a message.
func (s *SettingsService) SaveSettings(st Settings) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return "settings path unavailable"
	}
	// 任何显式保存都视为最新版，避免用户主动选择后被再次迁移。
	st.SettingsVersion = 3
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err.Error()
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err.Error()
	}
	// 设置包含 AI API Key 等敏感值：临时文件与最终文件均使用 0600，
	// 写入后 rename，避免半截文件或可读权限残留。
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
	if err != nil {
		return err.Error()
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err.Error()
	}
	if err := tmp.Close(); err != nil {
		return err.Error()
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return err.Error()
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		return err.Error()
	}
	if err := os.Chmod(s.path, 0o600); err != nil {
		return err.Error()
	}
	cached := cloneSettings(st)
	s.snapshot = &cached
	publishProtectedPaths(cached)
	if err := SyncAutostart(st.AutoStart); err != nil {
		log.Println("autostart:", err)
	}
	return ""
}
