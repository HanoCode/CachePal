package services

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/extras"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/refcheck"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/startup"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
	"github.com/HanoCode/CachePal/internal/core/trash"
)

// AppDTO 是一条已安装应用。
type AppDTO struct {
	Name            string `json:"name"`
	Path            string `json:"path"`
	BundleID        string `json:"bundleId"`
	Version         string `json:"version"`
	InstalledAt     string `json:"installedAt,omitempty"`
	LastUsedAt      string `json:"lastUsedAt,omitempty"`
	SizeBytes       int64  `json:"sizeBytes,omitempty"`
	IconDataURL     string `json:"iconDataUrl,omitempty"`
	DetailsPending  bool   `json:"detailsPending"`
	Running         bool   `json:"running"`
	RunningKnown    bool   `json:"runningKnown"`
	Protected       bool   `json:"protected"` // 保护名单内，不可卸载
	MetadataError   string `json:"metadataError,omitempty"`
	InstallSource   string `json:"installSource,omitempty"`
	Publisher       string `json:"publisher,omitempty"`
	InstallLocation string `json:"installLocation,omitempty"`
	RegistryKey     string `json:"registryKey,omitempty"`
	Description     string `json:"description,omitempty"`
	// DescriptionSource 标注简介来源：curated（内置中文库）/ plist（平台自带）/
	// upstream（上游英文，需用户开启）/ empty（暂无）。
	DescriptionSource string `json:"descriptionSource,omitempty"`
	// CatalogMatch 是命中的上游记录标识（如 cask token / winget 包 ID），空表示未命中。
	CatalogMatch   string        `json:"catalogMatch,omitempty"`
	UninstallGuide []string      `json:"uninstallGuide,omitempty"`
	CanUninstall   bool          `json:"canUninstall"`
	UninstallMode  string        `json:"uninstallMode"`
	Leftovers      []LeftoverDTO `json:"leftovers"` // 预发现残留，供 UI 预览
	// ConfigRefs 是 shell / hook / MCP 配置中对该应用的文本引用，只提示不修改。
	ConfigRefs []ConfigRefDTO `json:"configRefs,omitempty"`
	// StartupRefs 是可能属于该应用的开机启动项；卸载前可先禁用。
	StartupRefs []StartupRefDTO `json:"startupRefs,omitempty"`
}

// ConfigRefDTO 是一条文件:行号引用证据。
type ConfigRefDTO struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Kind string `json:"kind"`
}

// StartupRefDTO 是一条与待卸载应用关联的启动项。
type StartupRefDTO struct {
	Label    string `json:"label"`
	Path     string `json:"path"`
	Program  string `json:"program"`
	Disabled bool   `json:"disabled"`
}

// LeftoverDTO 是一条残留。
type LeftoverDTO struct {
	Path       string `json:"path"`
	Location   string `json:"location"`
	Kind       string `json:"kind"`
	Confidence string `json:"confidence"`
	Reason     string `json:"reason"`
	// AutoSelect 表示确认页是否默认勾选该残留。上游声明的路径默认不勾选，
	// 由用户显式选择（见 uninstall.AutoSelect）。
	AutoSelect bool `json:"autoSelect"`
}

// AppListDTO 清单响应；Denied 表示开关未启用。
type AppListDTO struct {
	Denied    bool                 `json:"denied"`
	Supported bool                 `json:"supported"`
	Platform  string               `json:"platform"`
	Error     string               `json:"error,omitempty"`
	Report    uninstall.ScanReport `json:"report"`
	Apps      []AppDTO             `json:"apps"`
}

// UninstallScanProgressDTO 是卸载清单后台扫描的进度快照。
type UninstallScanProgressDTO struct {
	TaskID  string `json:"taskId"`
	Phase   string `json:"phase"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current"`
	Error   string `json:"error,omitempty"`
}

type UninstallScanItemDTO struct {
	Progress UninstallScanProgressDTO `json:"progress"`
	App      AppDTO                   `json:"app"`
}

type UninstallSizeItemDTO struct {
	TaskID string `json:"taskId"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
}

type UninstallScanDoneDTO struct {
	Progress  UninstallScanProgressDTO `json:"progress"`
	Report    uninstall.ScanReport     `json:"report"`
	Error     string                   `json:"error,omitempty"`
	Supported bool                     `json:"supported"`
	Platform  string                   `json:"platform"`
	Apps      []AppDTO                 `json:"apps"`
}

// UninstallItemDTO 是逐项结果。
type UninstallItemDTO struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	Status string `json:"status"` // deleted / skipped / failed
	Note   string `json:"note,omitempty"`
}

// UninstallResultDTO 是一次卸载的结果。
type UninstallResultDTO struct {
	TaskID       string             `json:"taskId"`
	DeletedCount int                `json:"deletedCount"`
	SkippedCount int                `json:"skippedCount"`
	FailedCount  int                `json:"failedCount"`
	Reclaimed    int64              `json:"reclaimed"`
	Undoable     bool               `json:"undoable"`
	Items        []UninstallItemDTO `json:"items"`
}

// OfficialUninstallResultDTO 是一次受控官方卸载的结果。命令由后端按扫描
// 到的稳定 ID 构造，前端不能传入任意可执行字符串。
type OfficialUninstallResultDTO struct {
	TaskID    string `json:"taskId"`
	Status    string `json:"status"` // started / completed / failed / unsupported
	ExitCode  int    `json:"exitCode"`
	Note      string `json:"note,omitempty"`
	StartedAt string `json:"startedAt"`
}

// UninstallService 提供应用卸载（系统维护模块 M4）。删除复用 skills 同款
// clean 管线（safety.Check → clean → trash → undo），回收站不可用整体拒绝。
type UninstallService struct {
	ctx      context.Context
	Settings *SettingsService

	mu         sync.Mutex
	executor   clean.Executor
	history    []HistoryDTO
	taskRuns   map[string][]clean.Result
	scanMu     sync.Mutex
	scanCancel context.CancelFunc
	scanTaskID string
}

type uninstallUndoRecord struct {
	TaskID string         `json:"taskId"`
	Items  []clean.Result `json:"items"`
}

type uninstallAppCache struct {
	SavedAt string   `json:"savedAt"`
	Apps    []AppDTO `json:"apps"`
}

var uninstallAppsCachePath = func() string {
	if uninstallUndoDir == "" {
		return ""
	}
	return filepath.Join(uninstallUndoDir, "apps-cache.json")
}()

func loadUninstallAppsCache() []AppDTO {
	if uninstallAppsCachePath == "" {
		return nil
	}
	raw, err := os.ReadFile(uninstallAppsCachePath)
	if err != nil {
		return nil
	}
	var cache uninstallAppCache
	if json.Unmarshal(raw, &cache) != nil || len(cache.Apps) == 0 {
		return nil
	}
	return cache.Apps
}

func saveUninstallAppsCache(apps []AppDTO) error {
	if uninstallAppsCachePath == "" || len(apps) == 0 {
		return nil
	}
	raw, err := json.Marshal(uninstallAppCache{SavedAt: time.Now().Format(time.RFC3339), Apps: apps})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(uninstallAppsCachePath), 0o700); err != nil {
		return err
	}
	tmp := uninstallAppsCachePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, uninstallAppsCachePath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func uninstallUndoPath(taskID string) string {
	if uninstallUndoDir == "" || taskID == "" {
		return ""
	}
	return filepath.Join(uninstallUndoDir, taskID+".json")
}

var uninstallUndoDir = func() string {
	home := homeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cachepal", "uninstall-journals")
}()

var uninstallHistoryPath = func() string {
	if uninstallUndoDir == "" {
		return ""
	}
	return filepath.Join(uninstallUndoDir, "history.json")
}()

func saveUninstallHistory(history []HistoryDTO) error {
	path := uninstallHistoryPath
	if path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(history, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func loadUninstallHistory() []HistoryDTO {
	if uninstallHistoryPath == "" {
		return nil
	}
	raw, err := os.ReadFile(uninstallHistoryPath)
	if err != nil {
		return nil
	}
	var history []HistoryDTO
	if json.Unmarshal(raw, &history) != nil {
		return nil
	}
	return history
}

func saveUninstallUndo(taskID string, results []clean.Result) error {
	path := uninstallUndoPath(taskID)
	if path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(uninstallUndoRecord{TaskID: taskID, Items: results}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func loadUninstallUndo(taskID string) ([]clean.Result, error) {
	path := uninstallUndoPath(taskID)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var record uninstallUndoRecord
	if err := json.Unmarshal(raw, &record); err != nil || record.TaskID != taskID {
		return nil, nil
	}
	return record.Items, nil
}

func discardUninstallUndo(taskID string) {
	if path := uninstallUndoPath(taskID); path != "" {
		_ = os.Remove(path)
	}
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*UninstallService)(nil)

// ServiceStartup 装配删除底座（与 SkillsService 同款构造）。
func (s *UninstallService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	s.ctx = ctx
	bin := trash.New()
	s.executor = clean.NewLocal(newSkillsPolicy(), bin) // 与 skills 共用同一 safety 策略
	s.taskRuns = map[string][]clean.Result{}
	s.history = loadUninstallHistory()
	return nil
}

// List 返回已安装应用清单（含预发现残留与保护标记）。
// IgnoreOrphan 将应用的 bundle ID 添加到“始终忽略”列表。
// 被忽略的应用在后续残留扫描中自动跳过。对应 PureMac ignoredOrphansKey 模式。
func (s *UninstallService) IgnoreOrphan(bundleID string) bool {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return false
	}
	return uninstall.MarkIgnoredOrphan(bundleID)
}

func (s *UninstallService) List() AppListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return AppListDTO{Denied: true, Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName()}
	}
	apps, report, err := uninstall.InstalledAppsWithReport()
	if err != nil {
		return AppListDTO{Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName(), Error: err.Error(), Report: report, Apps: []AppDTO{}}
	}
	out := make([]AppDTO, 0, len(apps))
	index := uninstall.SiblingIndex(apps)
	startupItems, _ := startup.Scan()
	for _, a := range apps {
		protected := uninstall.Protected(a.BundleID)
		dto := AppDTO{
			Name:          a.Name,
			Path:          a.Path,
			BundleID:      a.BundleID,
			Version:       a.Version,
			Running:       a.Running,
			RunningKnown:  a.RunningKnown,
			Protected:     protected,
			MetadataError: a.MetadataError,
			InstallSource: a.InstallSource, Publisher: a.Publisher, InstallLocation: a.InstallLocation,
			UninstallGuide: a.UninstallGuide, CanUninstall: a.CanUninstall, UninstallMode: a.UninstallMode,
			RegistryKey: a.RegistryKey,
		}
		dto.Description, dto.DescriptionSource, dto.CatalogMatch = describeFor(a)
		attachUninstallContext(&dto, a, startupItems)
		// 残留预发现：保护应用与运行中的应用不浪费 IO（前者不可卸载，后者会被拒绝）。
		if !protected && !a.Running && a.RunningKnown {
			for _, l := range uninstall.FindLeftoversWithIndex(a, index) {
				dto.Leftovers = append(dto.Leftovers, leftoverToDTO(l))
			}
		}
		out = append(out, dto)
	}
	return AppListDTO{Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName(), Report: report, Apps: out}
}

// CachedList 返回上一次成功发现的应用元数据，仅用于快速首屏展示。
// 任何卸载操作仍必须重新扫描并进行身份复核。
func (s *UninstallService) CachedList() AppListDTO {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return AppListDTO{Denied: true, Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName()}
	}
	apps := loadUninstallAppsCache()
	// 旧缓存可能写于简介功能之前：展示字段在读取时补齐，避免首屏一直「暂无简介」。
	for i := range apps {
		if apps[i].Description == "" {
			desc, source, match := describeFor(uninstall.App{
				BundleID: apps[i].BundleID, Name: apps[i].Name, Publisher: apps[i].Publisher, RegistryKey: apps[i].RegistryKey,
			})
			apps[i].Description, apps[i].DescriptionSource, apps[i].CatalogMatch = desc, source, match
		}
		for j := range apps[i].Leftovers {
			apps[i].Leftovers[j].AutoSelect = uninstall.AutoSelect(uninstall.Leftover{Kind: apps[i].Leftovers[j].Kind})
		}
	}
	return AppListDTO{Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName(), Apps: apps}
}

// StartScan 在后台扫描应用和残留，结果通过 sysmaint:uninstall:* 事件推送。
func (s *UninstallService) StartScan() string {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return ""
	}
	s.scanMu.Lock()
	if s.scanCancel != nil {
		s.scanCancel()
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.scanCancel = cancel
	taskID := newTaskID()
	s.scanTaskID = taskID
	s.scanMu.Unlock()
	go s.runScan(ctx, taskID)
	return taskID
}

// CancelScan 取消当前卸载扫描。
func (s *UninstallService) CancelScan() bool {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	if s.scanCancel == nil {
		return false
	}
	s.scanCancel()
	s.scanCancel = nil
	return true
}

func (s *UninstallService) runScan(ctx context.Context, taskID string) {
	s.emitUninstall("sysmaint:uninstall:start", UninstallScanProgressDTO{TaskID: taskID, Phase: "apps", Current: "开始扫描"})
	apps, report, err := uninstall.InstalledAppsWithReport()
	if err != nil {
		s.emitUninstall("sysmaint:uninstall:done", UninstallScanDoneDTO{Progress: UninstallScanProgressDTO{TaskID: taskID, Phase: "error", Error: err.Error()}, Error: err.Error(), Report: report, Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName(), Apps: []AppDTO{}})
		return
	}
	s.scanMu.Lock()
	if s.scanTaskID == taskID {
		s.scanCancel = nil
		s.scanTaskID = ""
	}
	s.scanMu.Unlock()
	total := len(apps)
	index := uninstall.SiblingIndex(apps)
	all := make([]AppDTO, len(apps))
	// 先发送仅含应用元数据的清单，让前端立即完成首屏渲染。
	for i := range apps {
		a := apps[i]
		dto := appToDTO(a)
		all[i] = dto
		s.emitUninstall("sysmaint:uninstall:item", UninstallScanItemDTO{Progress: UninstallScanProgressDTO{TaskID: taskID, Phase: "apps", Done: i + 1, Total: total, Current: a.Name}, App: dto})
	}
	// 慢操作在第二阶段并发补齐，固定 worker 数量避免为每个应用创建无限 goroutine。
	running := uninstall.RunningBundleIDs()
	runningKnown := uninstall.RunningBundleIDsKnown()
	startupItems, _ := startup.Scan()
	workers := 6
	if total < workers {
		workers = total
	}
	type detail struct {
		index int
		app   uninstall.App
		dto   AppDTO
	}
	jobs := make(chan int)
	results := make(chan detail)
	var wg sync.WaitGroup
	for n := 0; n < workers; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					continue
				}
				a := apps[i]
				a.Running = running[strings.ToLower(a.BundleID)]
				a.RunningKnown = runningKnown
				dto := appToDTO(a)
				dto.DetailsPending = false
				attachUninstallContext(&dto, a, startupItems)
				if !dto.Protected && !a.Running && a.RunningKnown {
					for _, l := range uninstall.FindLeftoversWithIndex(a, index) {
						dto.Leftovers = append(dto.Leftovers, leftoverToDTO(l))
					}
				}
				results <- detail{index: i, app: a, dto: dto}
			}
		}()
	}
	go func() {
		defer close(results)
		for i := range apps {
			select {
			case jobs <- i:
			case <-ctx.Done():
				close(jobs)
				wg.Wait()
				return
			}
		}
		close(jobs)
		wg.Wait()
	}()
	done := 0
	for item := range results {
		all[item.index] = item.dto
		done++
		s.emitUninstall("sysmaint:uninstall:item", UninstallScanItemDTO{Progress: UninstallScanProgressDTO{TaskID: taskID, Phase: "leftovers", Done: done, Total: total, Current: item.app.Name}, App: item.dto})
	}
	if ctx.Err() != nil {
		s.emitUninstall("sysmaint:uninstall:done", UninstallScanDoneDTO{Progress: UninstallScanProgressDTO{TaskID: taskID, Phase: "cancelled", Done: done, Total: total}})
		return
	}
	// 大小是最昂贵的目录遍历之一，放到详情完成后再逐项回填，不阻塞列表和残留结果。
	go s.runSizeScan(ctx, taskID, all)
	progress := UninstallScanProgressDTO{TaskID: taskID, Phase: "done", Done: total, Total: total}
	if len(report.Errors) > 0 && len(all) == 0 {
		progress.Phase = "error"
		progress.Error = "部分或全部应用来源不可用"
	}
	s.emitUninstall("sysmaint:uninstall:done", UninstallScanDoneDTO{Progress: progress, Error: progress.Error, Report: report, Supported: uninstall.PlatformSupported(), Platform: uninstall.PlatformName(), Apps: all})
	_ = saveUninstallAppsCache(all)
}

func (s *UninstallService) runSizeScan(ctx context.Context, taskID string, apps []AppDTO) {
	for _, app := range apps {
		if ctx.Err() != nil {
			return
		}
		bytes := uninstall.StatSize(app.Path)
		if bytes == 0 {
			continue
		}
		s.emitUninstall("sysmaint:uninstall:size", UninstallSizeItemDTO{TaskID: taskID, Path: app.Path, Bytes: bytes})
	}
}

// leftoverToDTO 转换一条残留，并带上默认勾选标记。
func leftoverToDTO(l uninstall.Leftover) LeftoverDTO {
	return LeftoverDTO{Path: l.Path, Location: l.Location, Kind: l.Kind, Confidence: l.Confidence, Reason: l.Reason, AutoSelect: uninstall.AutoSelect(l)}
}

// describeFor 返回应用的简介、来源标识与命中的上游记录 ID。
// 来源由 uninstall 包统一判定，services 层不再重复推断（避免两处规则漂移）。
func describeFor(a uninstall.App) (desc, source, match string) {
	desc, source, match = uninstall.DescribeApp(a)
	return desc, source, match
}

// attachUninstallContext 附加两类只读证据：配置引用（文件:行号）与关联启动项。
// 只提示，不自动修改配置或启动项；匹配使用完整名称/bundle ID，短词一律忽略。
func attachUninstallContext(dto *AppDTO, a uninstall.App, startupItems []startup.Item) {
	for _, ev := range refcheck.ConfigRefs(a.Name, a.BundleID) {
		dto.ConfigRefs = append(dto.ConfigRefs, ConfigRefDTO{File: ev.File, Line: ev.Line, Kind: ev.Kind})
	}
	name := strings.ToLower(strings.TrimSpace(a.Name))
	id := strings.ToLower(strings.TrimSpace(a.BundleID))
	if len(name) < 4 && len(id) < 4 {
		return
	}
	for _, it := range startupItems {
		hay := strings.ToLower(it.Label + " " + it.Program + " " + it.Path)
		hit := (len(name) >= 4 && strings.Contains(hay, name)) || (len(id) >= 4 && strings.Contains(hay, id))
		if hit {
			dto.StartupRefs = append(dto.StartupRefs, StartupRefDTO{Label: it.Label, Path: it.Path, Program: it.Program, Disabled: it.Disabled})
		}
	}
}

// appToDTO 把扫描结果转成 DTO（含简介来源与命中的上游记录）。

func appToDTO(a uninstall.App) AppDTO {
	desc, source, match := describeFor(a)
	return AppDTO{Name: a.Name, Path: a.Path, BundleID: a.BundleID, Version: a.Version, InstalledAt: a.InstalledAt, LastUsedAt: a.LastUsedAt, SizeBytes: a.SizeBytes, IconDataURL: a.IconDataURL, Running: a.Running, RunningKnown: a.RunningKnown, Protected: uninstall.Protected(a.BundleID), MetadataError: a.MetadataError, InstallSource: a.InstallSource, Publisher: a.Publisher, InstallLocation: a.InstallLocation, Description: desc, DescriptionSource: source, CatalogMatch: match, UninstallGuide: a.UninstallGuide, CanUninstall: a.CanUninstall, UninstallMode: a.UninstallMode, RegistryKey: a.RegistryKey, DetailsPending: !a.RunningKnown}
}

func (s *UninstallService) emitUninstall(name string, payload interface{}) {
	app := application.Get()
	if app != nil && s.ctx != nil {
		_ = app.Event.Emit(name, payload)
	}
}

// Size 统计一个应用（或残留路径）的大小，前端按需调用。
func (s *UninstallService) Size(path string) int64 {
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		return 0
	}
	return uninstall.StatSize(path)
}

// Uninstall 卸载一个应用：本体 + 用户勾选的残留逐项进回收站。
// 运行中的应用、保护名单内的应用、清单外的路径一律拒绝（fail-closed）。
func (s *UninstallService) Uninstall(appPath string, leftoverPaths []string) UninstallResultDTO {
	result := UninstallResultDTO{TaskID: newTaskID(), Items: []UninstallItemDTO{}}
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "应用卸载未启用"})
		result.FailedCount++
		return result
	}

	// 目标必须在清单内（清单外路径拒绝，对齐 skills 语义）。
	apps, err := uninstall.InstalledApps()
	if err != nil {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "无法获取应用清单"})
		result.FailedCount++
		return result
	}
	var target *uninstall.App
	for i := range apps {
		if apps[i].Path == appPath {
			target = &apps[i]
			break
		}
	}
	if target == nil {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Status: "failed", Note: "应用不在清单中，拒绝操作"})
		result.FailedCount++
		return result
	}
	if target.Running {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Status: "failed", Note: "应用正在运行，请先退出"})
		result.FailedCount++
		return result
	}
	if uninstall.Protected(target.BundleID) {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Status: "failed", Note: "受保护应用不可卸载"})
		result.FailedCount++
		return result
	}
	if target.UninstallMode != "trash_bundle" || !target.CanUninstall {
		result.Items = append(result.Items, UninstallItemDTO{Path: appPath, Name: target.Name, Status: "failed", Note: "该应用必须通过系统官方卸载入口处理，CachePal 不会直接删除安装目录"})
		result.FailedCount++
		return result
	}

	// 残留路径必须在预发现结果内（不能接受任意前端传参）。
	discovered := map[string]bool{}
	for _, l := range uninstall.FindLeftoversWithIndex(*target, uninstall.SiblingIndex(apps)) {
		discovered[l.Path] = true
	}
	var validLeftovers []string
	for _, p := range leftoverPaths {
		if discovered[p] {
			validLeftovers = append(validLeftovers, p)
		} else {
			result.Items = append(result.Items, UninstallItemDTO{Path: p, Status: "skipped", Note: "路径不在残留发现结果中"})
			result.SkippedCount++
		}
	}

	// 回收站可用性整体闸门（与主清理一致）。
	if t := trash.New(); !t.Available() {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "回收站不可用，已拒绝执行"})
		result.FailedCount += 1 + len(validLeftovers)
		return result
	}

	// 构造候选并逐项执行（本体优先，随后残留）。
	cands := []scan.Candidate{appCandidate(*target)}
	for _, p := range validLeftovers {
		cands = append(cands, leftoverCandidate(p))
	}
	var allResults []clean.Result
	var freed int64
	failed := false
	for _, c := range cands {
		if failed {
			allResults = append(allResults, clean.Result{RuleID: c.RuleID, Err: errors.New("已因前一项失败中止整批")})
			continue
		}
		results := s.executor.Execute(s.ctx, []scan.Candidate{c}, false, clean.MethodTrash)
		r := results[0]
		allResults = append(allResults, r)
		if r.Err != nil || (len(r.Skipped) > 0 && r.Skipped[0].Path == "") {
			// 任一回收站级失败整批中止（fail-closed）：已移动项保留可撤销，
			// 后续项不再执行。
			failed = true
			result.FailedCount++
			note := "回收站操作失败，已中止后续项"
			if r.Err != nil {
				note = r.Err.Error()
			}
			result.Items = append(result.Items, UninstallItemDTO{Path: c.Paths[0], Name: c.Name, Status: "failed", Note: note})
			continue
		}
		for _, sk := range r.Skipped {
			result.SkippedCount++
			result.Items = append(result.Items, UninstallItemDTO{Path: sk.Path, Name: c.Name, Status: "skipped", Note: sk.Reason})
		}
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			freed += r.FreedBytes
			result.Items = append(result.Items, UninstallItemDTO{Path: c.Paths[0], Name: c.Name, Status: "deleted"})
		}
	}
	result.Reclaimed = freed
	result.Undoable = result.DeletedCount > 0

	s.mu.Lock()
	s.taskRuns[result.TaskID] = allResults
	s.mu.Unlock()
	if result.Undoable {
		_ = saveUninstallUndo(result.TaskID, allResults)
	}
	s.mu.Lock()
	s.history = append([]HistoryDTO{{
		ID: result.TaskID, StartedAt: time.Now().Format("2006-01-02 15:04:05"),
		ReclaimedBytes: result.Reclaimed, DeletedCount: result.DeletedCount,
		SkippedCount: result.SkippedCount, FailedCount: result.FailedCount,
		Method: "trash", Undoable: result.Undoable, Source: "uninstall",
		Results: uninstallHistoryItems(result.Items),
	}}, s.history...)
	_ = saveUninstallHistory(s.history)
	s.mu.Unlock()
	return result
}

// CleanResidues 清理用户显式勾选的卸载残留（extras 发现结果内的路径）。
// 与 Uninstall 相同的安全语义：
//   - 双开关闸门：sysmaintUninstall + appResidueEnabled 任一关闭即拒绝；
//   - 路径必须在本次重新计算的残留发现结果内（不接受任意前端传参）；
//   - risk=audit（Group Containers / LaunchAgents / LaunchDaemons）一律跳过；
//   - 执行前跑重装保护（ReinstallGuard）：任一路径属于已重装应用则整体中止；
//   - 一律进回收站（MethodTrash），可经 Undo(taskID) 还原并记入卸载历史。
func (s *UninstallService) CleanResidues(paths []string) UninstallResultDTO {
	result := UninstallResultDTO{TaskID: newTaskID(), Items: []UninstallItemDTO{}}
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") || !SettingBool(s.Settings, "appResidueEnabled") {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "残留清理未启用"})
		result.FailedCount++
		return result
	}

	// 以本次真实发现结果为准重建白名单（对齐 Uninstall 的清单内校验）。
	items := extras.AppResidues(s.ctx, homeDir())
	allowed := map[string]extras.Residue{}
	for _, r := range items {
		allowed[r.Path] = r
	}
	var valid []string
	for _, p := range paths {
		r, ok := allowed[p]
		if !ok {
			result.Items = append(result.Items, UninstallItemDTO{Path: p, Status: "skipped", Note: "路径不在残留发现结果中"})
			result.SkippedCount++
			continue
		}
		if r.Risk == extras.ResidueAudit {
			result.Items = append(result.Items, UninstallItemDTO{Path: p, Name: r.Bundle, Status: "skipped", Note: "审计级残留不可清理，请人工确认"})
			result.SkippedCount++
			continue
		}
		valid = append(valid, p)
	}
	if len(valid) == 0 {
		if len(paths) > 0 && result.DeletedCount == 0 && result.FailedCount == 0 && result.SkippedCount == len(paths) {
			// 全部被拒：明确返回而不是静默成功。
			result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "没有可清理的残留项"})
			result.FailedCount++
		}
		return result
	}

	// 重装保护：任一路径已属于重装应用则整体中止（宁可不删，不可误删）。
	if extras.ReinstallGuard(valid, items) {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "检测到应用已被重新安装，已中止清理以保护数据"})
		result.FailedCount += len(valid)
		return result
	}

	// 回收站可用性整体闸门（与 Uninstall 一致）。
	if t := trash.New(); !t.Available() {
		result.Items = append(result.Items, UninstallItemDTO{Status: "failed", Note: "回收站不可用，已拒绝执行"})
		result.FailedCount += len(valid)
		return result
	}

	var allResults []clean.Result
	var freed int64
	for _, p := range valid {
		c := leftoverCandidate(p)
		if r, ok := allowed[p]; ok && r.Bundle != "" {
			c.Name = r.Bundle
		}
		results := s.executor.Execute(s.ctx, []scan.Candidate{c}, false, clean.MethodTrash)
		r := results[0]
		allResults = append(allResults, r)
		if r.Err != nil {
			result.FailedCount++
			result.Items = append(result.Items, UninstallItemDTO{Path: p, Name: c.Name, Status: "failed", Note: r.Err.Error()})
			continue
		}
		for _, sk := range r.Skipped {
			result.SkippedCount++
			result.Items = append(result.Items, UninstallItemDTO{Path: sk.Path, Name: c.Name, Status: "skipped", Note: sk.Reason})
		}
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			freed += r.FreedBytes
			result.Items = append(result.Items, UninstallItemDTO{Path: p, Name: c.Name, Status: "deleted"})
		}
	}
	result.Reclaimed = freed
	result.Undoable = result.DeletedCount > 0

	s.mu.Lock()
	s.taskRuns[result.TaskID] = allResults
	s.mu.Unlock()
	if result.Undoable {
		_ = saveUninstallUndo(result.TaskID, allResults)
	}
	s.mu.Lock()
	s.history = append([]HistoryDTO{{
		ID: result.TaskID, StartedAt: time.Now().Format("2006-01-02 15:04:05"),
		ReclaimedBytes: result.Reclaimed, DeletedCount: result.DeletedCount,
		SkippedCount: result.SkippedCount, FailedCount: result.FailedCount,
		Method: "trash", Undoable: result.Undoable, Source: "uninstall",
		Results: uninstallHistoryItems(result.Items),
	}}, s.history...)
	_ = saveUninstallHistory(s.history)
	s.mu.Unlock()
	return result
}

// ExecuteOfficialUninstall 使用平台固定的官方卸载入口。
// 仅允许 guide_only 应用，且必须通过本次真实扫描再次确认身份；不接受命令行参数。
func (s *UninstallService) ExecuteOfficialUninstall(appPath string, confirm bool) OfficialUninstallResultDTO {
	result := OfficialUninstallResultDTO{TaskID: newTaskID(), Status: "failed", ExitCode: -1, StartedAt: time.Now().Format("2006-01-02 15:04:05")}
	if !confirm {
		result.Note = "需要用户明确确认官方卸载"
		return result
	}
	if s.Settings == nil || !SettingBool(s.Settings, "sysmaintUninstall") {
		result.Note = "应用卸载未启用"
		return result
	}
	apps, err := uninstall.InstalledApps()
	if err != nil {
		result.Note = "无法重新读取应用清单"
		return result
	}
	var target *uninstall.App
	for i := range apps {
		if apps[i].Path == appPath {
			target = &apps[i]
			break
		}
	}
	if target == nil {
		result.Note = "应用不在最新清单中"
		return result
	}
	argv, ok, note := uninstall.OfficialUninstallArgv(*target)
	if !ok {
		result.Status = "unsupported"
		result.Note = note
		return result
	}
	result.Status = "started"
	cmd := exec.CommandContext(s.ctx, argv[0], argv[1:]...)
	err = cmd.Run()
	if err != nil {
		result.Status = "failed"
		result.Note = err.Error()
		if exitErr, ok := err.(*exec.ExitError); ok {
			result.ExitCode = exitErr.ExitCode()
		}
	} else {
		result.Status = "completed"
		result.ExitCode = 0
		result.Note = "官方卸载程序已完成，请重新扫描确认残留"
	}
	return result
}

func uninstallHistoryItems(items []UninstallItemDTO) []CleanItemDTO {
	out := make([]CleanItemDTO, 0, len(items))
	for _, item := range items {
		status := item.Status
		out = append(out, CleanItemDTO{RuleID: item.Name, Status: status, Note: item.Note})
	}
	return out
}

// History 返回应用卸载记录，供统一历史页面展示。
func (s *UninstallService) History() []HistoryDTO {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HistoryDTO, len(s.history))
	copy(out, s.history)
	return out
}

// ClearHistory 清空卸载历史（内存 + 持久化文件），供「空间变化历史」的清空入口。
func (s *UninstallService) ClearHistory() {
	s.mu.Lock()
	s.history = nil
	s.mu.Unlock()
	_ = saveUninstallHistory(nil)
}

// Undo 从回收站还原一次卸载（与 skills 同款）。
func (s *UninstallService) Undo(taskID string) bool {
	s.mu.Lock()
	results, ok := s.taskRuns[taskID]
	s.mu.Unlock()
	if !ok {
		results, _ = loadUninstallUndo(taskID)
		if len(results) == 0 {
			return false
		}
	}
	rep := s.executor.Undo(results)
	ok = rep != nil && len(rep.Failed) == 0
	if ok {
		discardUninstallUndo(taskID)
		s.mu.Lock()
		for i := range s.history {
			if s.history[i].ID == taskID {
				s.history[i].Undoable = false
				s.history[i].DeletedCount = 0
				s.history[i].ReclaimedBytes = 0
			}
		}
		_ = saveUninstallHistory(s.history)
		s.mu.Unlock()
	}
	return ok
}

// appCandidate 把应用本体包装成 clean 管线候选（risk confirm：卸载是用户显式
// 勾选的破坏性操作，绝不预选）。
func appCandidate(a uninstall.App) scan.Candidate {
	return scan.Candidate{
		RuleID:      "uninstall:" + a.BundleID,
		Name:        a.Name,
		Risk:        "confirm",
		Kind:        "app",
		Category:    "other",
		Paths:       []string{a.Path},
		Regenerable: false,
		Impact:      "应用本体。移除后需重新安装才能使用；可从回收站还原",
		Identity:    []identity.FileIdentity{identity.Capture(a.Path)},
	}
}

// leftoverCandidate 把一条残留包装成 clean 管线候选。
func leftoverCandidate(path string) scan.Candidate {
	name := filepath.Base(path)
	return scan.Candidate{
		RuleID:      "uninstall-leftover:" + name,
		Name:        name,
		Risk:        "confirm",
		Kind:        "app-leftover",
		Category:    "other",
		Paths:       []string{path},
		Regenerable: false,
		Impact:      "应用残留。移除后该应用的本地数据不再保留；可从回收站还原",
		Identity:    []identity.FileIdentity{identity.Capture(path)},
	}
}

// 保底引用（strings 供未来扩展）。
var _ = strings.TrimSpace
