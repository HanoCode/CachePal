package services

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/gate"
	"github.com/HanoCode/CachePal/internal/core/guard"
	"github.com/HanoCode/CachePal/internal/core/refcheck"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/safety"
	"github.com/HanoCode/CachePal/internal/core/scan"
	"github.com/HanoCode/CachePal/internal/core/trash"
	"github.com/HanoCode/CachePal/internal/policy"
)

// TaskService is the thin Wails binding layer over the core engine. It owns NO
// domain logic — it composes core/scan, core/clean, core/rule, core/safety and
// core/trash, and adapts their results to the DTOs the frontend renders. All
// risk semantics live in core; this layer never re-derives them.
type TaskService struct {
	ctx context.Context

	// Settings 由 app.go 注入；Scan/Clean 每次读取最新值，
	// 使 keepRecentDays / confirmPolicy / defaultMethod / customRulesDir
	// 等设置即时生效，无需重启。
	Settings      *SettingsService
	Uninstall     *UninstallService
	LargeFiles    *LargeFilesService
	Duplicates    *DuplicatesService
	DiskAnalysis  *DiskAnalysisService
	CustomCleanup *CustomCleanupService

	mu       sync.Mutex
	executor clean.Executor
	// guard 检测 agent 是否在运行，清理前否决归属规则。
	guard    *guard.Guard
	lastPlan *scan.Plan
	// lastPolicy 是最近一次成功扫描使用的最终安全策略，供子项列举复用。
	lastPolicy *safety.Policy
	// scanGeneration 标识最近一次成功扫描，隔离迟到的子项列举结果。
	scanGeneration uint64
	// lastSummary 缓存启动恢复的上次扫描结果：进程重启后没有 lastPlan，
	// 明细页仍需按持久化的规则路径列出子项。
	lastSummary SummaryDTO
	// lastAutoScan 是定时清理上次扫描的时间，只由后台循环访问。
	lastAutoScan time.Time
	// taskRuns maps an undo token (task id) to the results of that clean run,
	// so Undo can reverse exactly one run.
	taskRuns map[string][]clean.Result
	history  []HistoryDTO
	// childRefs 保存最近一次 ListChildren 登记的子项快照（键 -> 快照）。清理时只信任这里。
	childRefs map[string]childRef
	// customRefs 保存自定义清理扫描命中的文件（itemID -> 候选），使自定义项
	// 与标准项走同一条 clean 闸门与撤销管线。
	customRefs map[string]scan.Candidate
	// activeCleanTasks 是本进程正在执行的清理 taskID。崩溃恢复只处理
	// 不在此集合中的台账，避免撤销同进程内并发的定时/手动清理。
	activeCleanTasks map[string]bool
	// progressMu 保护托盘状态行读取的扫描进度快照；progressRun 让旧扫描
	// 结束时不会清掉后来那次扫描的进度（自动扫描与手动扫描可并发）。
	progressMu   sync.RWMutex
	progressRun  uint64
	scanProgress ScanProgressSnapshot

	// cancelMu / scanCancel 保存当前扫描的取消句柄。取消是协作式的：
	// CancelScan 只取消 ctx，core/scan 在每个 worker 里检查 ctx.Done()。
	cancelMu   sync.Mutex
	scanCancel context.CancelFunc
	// scanRunMu 保证同一时刻只有一次扫描，避免旧结果覆盖新计划。
	scanRunMu sync.Mutex
	// protocolScanMu 保护最后一次 cachepal://scan 触发的时间，用于冷却期：
	// 协议链接来自任意网页，不能被连点或脚本变成扫描洪泛。
	protocolScanMu   sync.Mutex
	lastProtocolScan time.Time
}

var _ interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
} = (*TaskService)(nil)

// ServiceStartup wires the core engine. The trash backend decides whether
// cleanup is even offered (no trash → no delete, per the "offer nothing rather
// than hard-delete" rule in core).
func (t *TaskService) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	t.ctx = ctx
	bin := trash.New()
	// 进程守护在后台周期检测；清理时 Veto 会现查进程表，不依赖后台缓存放行。
	t.guard = guard.New(guard.Config{})
	t.guard.Start(ctx)
	t.executor = clean.NewLocalWithVetoer(newPolicyFor(t.settings()), bin, t.guard)
	t.taskRuns = map[string][]clean.Result{}
	t.activeCleanTasks = map[string]bool{}
	// 恢复上次进程内的深度清理历史；其余模块历史由各自服务在启动时加载。
	t.history = loadCleanHistory()
	go t.autoScanLoop(ctx)
	go t.autoCleanLoop(ctx)
	go t.lowDiskWatchLoop(ctx)
	return nil
}

// settings 返回当前设置；服务未注入或未初始化时返回 nil（调用方需容忍）。
func (t *TaskService) settings() *Settings {
	if t.Settings == nil {
		return nil
	}
	st := t.Settings.LoadSettings()
	return &st
}

// adaptiveScanConfig 把 core/scan 的自适应决策转成扫描器参数。
// 这里不重写任何领域逻辑：系统负载、历史与偏好都由 core 推导，
// services 只负责把设置翻译成 core 的输入形状。
// 返回 nil 表示「沿用扫描器默认值」。
//
// 注意：当前配置层不驱动 DirIndex —— TaskService 的扫描尚未接入目录缓存，
// 因此 DirIndexEnabled 恒为 false，core 会据此不承诺缓存加速。
func (t *TaskService) adaptiveScanConfig(st *Settings) *scan.AdaptiveConfig {
	gen := scan.NewConfigGenerator()
	gen.DirIndexEnabled = false
	if st != nil {
		// 用户显式要求保留最近 N 天缓存时，视为偏向准确性：宁可慢也不复用旧结果。
		gen.UserPreferences.PreferAccuracy = st.KeepRecentDays > 0
		gen.UserPreferences.PreferSpeed = st.KeepRecentDays <= 0
		// 性能门禁开启说明用户在意后台资源占用，按内存敏感处理。
		gen.UserPreferences.MemorySensitive = st.PerfGate
	}
	cfg := gen.GenerateConfig(scan.ScanTypeProject, nil, nil)
	return &cfg
}

// loadRegistry 加载内置规则，再合并已启用的远程规则包与 customRulesDir 下的 *.toml。
// 目录不存在或为空时只用内置规则；解析失败的文件记为错误事件但不中断。
// 远程包与自定义规则只有在 allowBuiltinRuleEdit 开启时才能覆盖同 ID 内置规则。
func (t *TaskService) loadRegistry() (*rule.Registry, error) {
	reg, err := rule.LoadBuiltin()
	if err != nil {
		return nil, err
	}
	st := t.settings()
	allowOverride := st != nil && st.AllowBuiltinRuleEdit
	if packs, warnings := enabledPackRegistry(); packs != nil {
		for _, w := range warnings {
			t.emit(EventError, w)
		}
		t.mergeWithWarnings(reg, packs, allowOverride)
	}
	if st == nil || st.CustomRulesDir == "" {
		return filterOptInRules(reg, st), nil
	}
	dir := st.CustomRulesDir
	if strings.HasPrefix(dir, "~") {
		dir = filepath.Join(homeDir(), strings.TrimPrefix(dir, "~"))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return reg, nil // 目录不存在是常态，不是错误
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".toml") {
			continue
		}
		partial, err := rule.LoadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.emit(EventError, trText(langOf(st), "err.customRule", e.Name(), err))
			continue
		}
		t.mergeWithWarnings(reg, partial, allowOverride)
	}
	return filterOptInRules(reg, st), nil
}

// filterOptInRules 把需要显式开启的覆盖项挡在扫描之外。
// 用户裁决：会话/快照/旧版本默认关闭，只支持不开启。
func filterOptInRules(reg *rule.Registry, st *Settings) *rule.Registry {
	if st != nil && st.AgentDeepClean {
		return reg
	}
	kept := make([]rule.Rule, 0, len(reg.Rules))
	for _, r := range reg.Rules {
		if !r.NeedsOptIn {
			kept = append(kept, r)
		}
	}
	reg.Rules = kept
	return reg
}

// mergeWithWarnings 合并规则来源，并把被安全规则拒绝的降级尝试展示给用户。
// 降级（例如自定义规则把内置 sensitive 改成 safe）不会生效，只产生一条错误事件，
// 让用户知道自己的覆盖为什么没起作用，而不是静默忽略。
func (t *TaskService) mergeWithWarnings(dst, src *rule.Registry, allowOverride bool) {
	for _, w := range rule.MergeInto(dst, src, rule.MergeOptions{AllowOverride: allowOverride}) {
		t.emit(EventError, w.Msg)
	}
}

// mergeRegistry 把 src 的规则与保护路径并入 dst（按 ID 去重，内置规则优先）。
func mergeRegistry(dst, src *rule.Registry) {
	rule.MergeInto(dst, src, rule.MergeOptions{})
}

// mergeRegistryWithOverride 在 allowOverride 时允许同 ID 的自定义规则替换内置规则。
// 关闭时保持原有语义：内置优先，自定义同 ID 被忽略。保护路径始终合并。
// 风险等级单调性由 rule.MergeInto 强制执行：覆盖可以更保守，不能更宽松。
func mergeRegistryWithOverride(dst, src *rule.Registry, allowOverride bool) {
	rule.MergeInto(dst, src, rule.MergeOptions{AllowOverride: allowOverride})
}

// newPolicy builds the safety policy from the builtin registry's protected
// list plus its own defaults. Symlinks are never followed (passive refusal).
func newPolicy() *safety.Policy {
	return newPolicyFor(nil)
}

// newPolicyFor builds the safety policy for one operation. Settings add:
//   - productionGlobs: user-declared production paths (hard deny)
//   - cloudSyncProtected: iCloud / OneDrive / Dropbox /坚果云 sync roots
//   - userDirsProtected: Desktop / Documents / Downloads (unless explicitly
//     enabled by allowUserDirsCleanup)
//   - customProtectedNames/Exts: extra basename / extension deny globs
func newPolicyFor(st *Settings) *safety.Policy {
	reg, _ := rule.LoadBuiltin()
	return newPolicyForRegistry(reg, st)
}

// newPolicyForRegistry 从本次扫描最终合并的 Registry 构造安全策略，确保自定义
// 规则声明的 protected/protected_paths 与内置保护项进入同一条判定链。
func newPolicyForRegistry(reg *rule.Registry, st *Settings) *safety.Policy {
	var protected []string
	var protectedPaths []string
	if reg != nil {
		protected = append(protected, reg.Protected...)
		protectedPaths = append(protectedPaths, reg.ProtectedPaths...)
	}
	home := homeDir()
	var deny []string

	if st != nil {
		// 用户自定义路径白名单走前缀匹配，与规则包声明的 protected_paths 同等强度。
		protectedPaths = append(protectedPaths, st.CustomProtectedPaths...)
		deny = append(deny, st.ProductionGlobs...)
		if st.CloudSyncProtected {
			deny = append(deny,
				"~/Library/Mobile Documents/com~apple~CloudDocs/*",
				"~/OneDrive/*", "~/Dropbox/*", "~/Nutstore Files/*",
			)
		}
		// 用户目录由 DefaultRedlines 的前缀保护兜底；白名单非空时不再叠加
		// deny glob，否则会连白名单路径一起拒绝。非白名单路径仍被前缀拦截。
		if st.UserDirsProtected && !st.AllowUserDirsCleanup && len(st.AllowCleanupPaths) == 0 {
			deny = append(deny, "~/Desktop/*", "~/Documents/*", "~/Downloads/*")
		}
		for _, name := range st.CustomProtectedNames {
			name = strings.TrimSpace(name)
			if name != "" {
				// Basename-only pattern: matches at any depth.
				deny = append(deny, name)
			}
		}
		for _, ext := range st.CustomProtectedExts {
			ext = strings.TrimSpace(ext)
			if ext == "" {
				continue
			}
			if !strings.HasPrefix(ext, ".") {
				ext = "." + ext
			}
			// Match any file with this extension at any depth.
			deny = append(deny, "*"+ext)
		}
	}

	// 用户关闭「用户目录保护」或显式开启「允许用户目录清理」时，必须切到
	// AllowUserDirs 变体：NewPolicy 会无条件把 Downloads/Desktop 等并入硬红线，
	// 仅靠上面追加 deny glob 无法解除（反向也不行）。系统树、云盘、凭证目录
	// 与符号链接仍受保护；清理仍走回收站，可撤销。
	allowUserDirs := st != nil && (!st.UserDirsProtected || st.AllowUserDirsCleanup)
	allowPaths := []string(nil)
	if st != nil {
		allowPaths = st.AllowCleanupPaths
	}
	if allowUserDirs && len(allowPaths) > 0 {
		return safety.NewPolicyAllowUserDirsWithAllowedPaths(home, protected, protectedPaths, deny, allowPaths, false)
	}
	if allowUserDirs {
		return safety.NewPolicyAllowUserDirs(home, protected, protectedPaths, deny, false)
	}
	if len(allowPaths) > 0 {
		return safety.NewPolicyWithAllowedPaths(home, protected, protectedPaths, deny, allowPaths, false)
	}
	return safety.NewPolicy(home, protected, protectedPaths, deny, false)
}

// Task event names pushed to the frontend. Task-scoped payloads avoid
// cross-talk between concurrent runs (DESIGN.md §8).
const (
	EventScanProgress = "task:scan:progress"
	EventScanDone     = "task:scan:done"
	EventCleanStart   = "task:clean:start"
	EventCleanItem    = "task:clean:item"
	EventCleanDone    = "task:clean:done"
	EventError        = "task:error"
)

// ScanProgressDTO is one streaming progress tick for a scan run.
type ScanProgressDTO struct {
	Current      string `json:"current"` // rule name just measured
	Done         int    `json:"done"`
	Total        int    `json:"total"`
	FilesChecked int    `json:"filesChecked"`
	BytesScanned int64  `json:"bytesScanned"`
}

// CleanProgressDTO is one streaming tick for a clean run: the item being
// processed right now, plus running counters.
type CleanProgressDTO struct {
	TaskID  string `json:"taskId"`
	Current string `json:"current"` // rule name being cleaned
	Done    int    `json:"done"`
	Total   int    `json:"total"`
}

func (t *TaskService) emit(name string, payload interface{}) {
	app := application.Get()
	if app == nil || t.ctx == nil {
		return
	}
	_ = app.Event.Emit(name, payload)
}

// ScanProgressSnapshot 是一次扫描的真实进度快照，供托盘状态行只读展示。
// Total 为 0 表示规则总数还未知（扫描准备中）。
type ScanProgressSnapshot struct {
	Active bool
	Done   int
	Total  int
}

func (t *TaskService) beginScanProgress() uint64 {
	t.progressMu.Lock()
	defer t.progressMu.Unlock()
	t.progressRun++
	t.scanProgress = ScanProgressSnapshot{Active: true}
	return t.progressRun
}

func (t *TaskService) updateScanProgress(run uint64, done, total int) {
	t.progressMu.Lock()
	defer t.progressMu.Unlock()
	if t.progressRun != run {
		return
	}
	t.scanProgress = ScanProgressSnapshot{Active: true, Done: done, Total: total}
}

func (t *TaskService) endScanProgress(run uint64) {
	t.progressMu.Lock()
	defer t.progressMu.Unlock()
	if t.progressRun == run {
		t.scanProgress = ScanProgressSnapshot{}
	}
}

// ScanProgress 返回当前扫描进度快照；不触发扫描、不阻塞扫描。
func (t *TaskService) ScanProgress() ScanProgressSnapshot {
	t.progressMu.RLock()
	defer t.progressMu.RUnlock()
	return t.scanProgress
}

// CancelScan 中断当前扫描。无扫描在跑时返回 false。取消后 Scan 返回
// Cancelled 摘要，不落盘、不写历史、不发 done 事件，保留上次结果。
func (t *TaskService) CancelScan() bool {
	t.cancelMu.Lock()
	defer t.cancelMu.Unlock()
	if t.scanCancel == nil {
		return false
	}
	t.scanCancel()
	return true
}

// Scan measures all cleanup candidates on the real filesystem via core/scan,
// streaming a REAL per-rule progress tick as each measurement finishes (the
// scanner runs rules 8-at-a-time; done/total is an atomic counter), then
// returns the dashboard summary.
func (t *TaskService) Scan() (SummaryDTO, error) {
	return t.scan(false)
}

// ScanFromProtocol 执行由 cachepal://scan 链接触发的扫描。
//
// 协议链接来自任意网页，可以被反复点击或脚本批量触发。扫描本身只读，但全盘
// 遍历会占满 CPU 与磁盘 IO，因此这条入口额外加一个冷却期：与上一次协议触发
// 的扫描间隔小于 protocolScanCooldown 时直接返回取消结果，只刷新窗口。
// GUI 按钮、托盘与自动扫描走 Scan()，不受冷却影响。
func (t *TaskService) ScanFromProtocol() (SummaryDTO, error) {
	return t.scan(true)
}

// protocolScanCooldown 是协议触发扫描的最小间隔。
const protocolScanCooldown = 60 * time.Second

func (t *TaskService) scan(fromProtocol bool) (SummaryDTO, error) {
	if !t.scanRunMu.TryLock() {
		return SummaryDTO{Cancelled: true}, nil
	}
	defer t.scanRunMu.Unlock()
	if fromProtocol {
		t.protocolScanMu.Lock()
		last := t.lastProtocolScan
		t.lastProtocolScan = timeNow()
		t.protocolScanMu.Unlock()
		if !last.IsZero() && timeNow().Sub(last) < protocolScanCooldown {
			return SummaryDTO{Cancelled: true}, nil
		}
	}
	// Per-run context so CancelScan can abort this run only (not the app ctx).
	base := t.ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithCancel(base)
	t.cancelMu.Lock()
	t.scanCancel = cancel
	t.cancelMu.Unlock()
	defer func() {
		cancel()
		t.cancelMu.Lock()
		t.scanCancel = nil
		t.cancelMu.Unlock()
	}()

	run := t.beginScanProgress()
	defer t.endScanProgress(run)
	scanStarted := timeNow()
	scannedAt := scanStarted.Format("2006-01-02T15:04:05")

	// 性能门禁：磁盘/CPU 余量不足时拒绝扫描，并给出结构化原因。
	if st := t.settings(); st != nil && st.PerfGate {
		r := gate.Check(gate.StageScan, gate.Config{
			Enabled: st.PerfGate, MinFreeGBScan: st.GateMinFreeGBScan,
			MaxLoad: st.GateMaxLoad, MinMemGB: st.GateMinMemGB,
		})
		if gate.Blocked(r) {
			err := fmt.Errorf("扫描已暂停：%s", strings.Join(r.Reasons, "；"))
			t.emit(EventError, err.Error())
			return SummaryDTO{}, err
		}
	}

	reg, err := t.loadRegistry()
	if err != nil {
		t.emit(EventError, err.Error())
		return SummaryDTO{}, err
	}
	reg = t.applySystemFilter(reg)
	reg = t.applyCategoryScope(reg)
	policy := newPolicyForRegistry(reg, t.settings())
	scanner := scan.New(reg, policy, homeDir()).WithProgress(func(p scan.Progress) {
		t.updateScanProgress(run, p.Done, p.Total)
		t.emit(EventScanProgress, ScanProgressDTO{Current: p.Current, Done: p.Done, Total: p.Total, FilesChecked: p.FilesChecked, BytesScanned: p.BytesScanned})
	})
	// 自适应参数（core/scan.ConfigGenerator）：按系统负载、历史耗时与用户偏好
	// 推导本次扫描的资源档位。services 只做参数透传，领域决策留在 core。
	if cfg := t.adaptiveScanConfig(t.settings()); cfg != nil {
		scanner = scanner.WithWorkerLimit(cfg.WorkerCount)
	}
	// keepRecentDays：最近 N 天内使用过的缓存不推荐清理（0 = 不过滤）。
	// minItemMB / maxItemMB：候选大小筛选（0 = 不限）。
	if st := t.settings(); st != nil {
		if st.KeepRecentDays > 0 {
			scanner = scanner.WithMinAge(st.KeepRecentDays)
		}
		scanner = scanner.WithSizeRange(st.MinItemMB, st.MaxItemMB)
	}
	// 扫描范围（ScanRoots）：空 = 全盘；设置后只扫描指定盘符或目录。
	if st := t.settings(); st != nil {
		scanner = scanner.WithScope(st.ScanRoots)
	}

	plan, err := scanner.Scan(ctx)
	// 用户中断优先于任何扫描错误：丢弃本次结果，不替换 lastPlan、不落盘、
	// 不写历史、不 emit done。
	if ctx.Err() != nil {
		return SummaryDTO{Cancelled: true}, nil
	}
	if err != nil {
		t.emit(EventError, err.Error())
		return SummaryDTO{}, err
	}
	// 只看实际参与本次扫描的规则；测量事实先于 UI 过滤保存。
	t.recordRuleStats(reg, plan, scanStarted)

	t.mu.Lock()
	t.lastPlan = plan
	t.lastPolicy = policy
	t.scanGeneration++
	// 新扫描会替换候选集，旧的子项/自定义快照必须作废。
	t.childRefs = map[string]childRef{}
	t.customRefs = map[string]scan.Candidate{}
	t.mu.Unlock()

	summary := toSummary(plan, scannedAt)
	applyBackupHints(&summary, t.settings())
	applyAIExplanations(&summary, t.settings())
	summary.Disk.Label = localizeDiskLabel(summary.Disk.Label, langOfSettings(t.Settings))
	// 成功扫描后覆写持久化结果，供下次启动恢复；写入失败只记录日志，不影响本次结果。
	if err := saveLastScan(summary); err != nil {
		log.Println("save last scan:", err)
	}
	// 记录本次扫描到扫描历史（条数由设置控制，0 = 不记录）。
	t.recordScanHistory(summary, scanStarted, timeSince(scanStarted))
	// 扫描趋势（默认关）：只读持久化每次扫描的按来源大小，用于 7/30 天增长榜。
	t.recordTrend(summary, scanStarted)
	t.notifyLowDisk(summary)
	t.emit(EventScanDone, summary)
	return summary, nil
}

// selectedCandidates 把勾选的键解析为候选。规则键整条清理；子项键只接受已登记的快照。
func (t *TaskService) selectedCandidates(ids []string) []scan.Candidate {
	t.mu.Lock()
	plan := t.lastPlan
	custom := t.customRefs
	t.mu.Unlock()
	if plan == nil && len(custom) == 0 {
		return nil
	}
	whole := make(map[string]bool, len(ids))
	var childKeys []string
	for _, id := range ids {
		if isChildKey(id) {
			childKeys = append(childKeys, id)
		} else {
			whole[id] = true
		}
	}
	// Cohort expansion: selecting one rule pulls in its declared companions
	// (e.g. Codex session index + rollout jsonl) so they land in the same
	// CleanupPlan and a single undo restores a consistent state.
	if reg, err := t.loadRegistry(); err == nil {
		queue := make([]string, 0, len(whole))
		for id := range whole {
			queue = append(queue, id)
		}
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			r := reg.FindRule(id)
			if r == nil {
				continue
			}
			for _, dep := range r.CohortWith {
				if !whole[dep] {
					whole[dep] = true
					queue = append(queue, dep)
				}
			}
		}
	}

	var out []scan.Candidate
	if plan != nil {
		for _, c := range plan.Candidates {
			if whole[c.RuleID] {
				out = append(out, c)
			}
		}
		out = append(out, t.selectedFromChildKeys(plan, childKeys, whole)...)
	}
	// Custom rule items are resolved only from the current scan session.
	for _, id := range ids {
		if c, ok := custom[id]; ok {
			out = append(out, c)
		}
	}
	return out
}

// Clean runs the core executor over the checked candidates one at a time,
// emitting a real progress tick BEFORE each item executes and a per-item
// result event after it completes. Deletion method follows the defaultMethod
// setting (trash = reversible via Undo; permanent = unrecoverable), and an
// authorizer skips non-selectable risks and unconfirmed sensitive items
// before anything executes.
//
// confirmMeasureOnly 是 measure_only（模型权重/共享 blob）的二次确认标志：
// 前端专属风险弹窗或 CLI --confirm-measure 才会置位。未置位时该类候选被
// policy 与 clean 双重拒绝。
// Clean 保留旧签名；新调用方应使用 CleanWith 并逐项传递确认。
func (t *TaskService) Clean(ids []string, confirmMeasureOnly bool) CleanResultDTO {
	return t.CleanWith(ids, CleanOptions{ConfirmMeasureOnly: confirmMeasureOnly})
}

func (t *TaskService) CleanWith(ids []string, opts CleanOptions) CleanResultDTO {
	cands := t.selectedCandidates(ids)
	for i := range cands {
		if cands[i].Risk.NeedsSecondConfirm() {
			cands[i].ConfirmedMeasureOnly = opts.ConfirmMeasureOnly
		}
	}
	taskID := newTaskID()

	result := CleanResultDTO{TaskID: taskID, Method: string(clean.MethodTrash)}
	// df 对账基线：清理前记录卷可用空间。
	_, freeBefore, freeOK := diskStats()
	if len(cands) == 0 {
		// 持久化的结果只用于查看：本会话没有扫描快照（含身份校验），
		// 不据此删除，提示用户重新扫描，避免静默无操作。
		if len(ids) > 0 {
			t.emit(EventError, trText(langOf(t.settings()), "err.rescanRequired"))
		}
		t.emit(EventCleanDone, result)
		return result
	}

	// 纵深闸门：执行前统一授权（风险闸门 + sensitive 双确认 + 路径/文件安全）。
	// confirmPolicy=never 时视为用户已预授权敏感项之外的一切；sensitive 是否放行
	// 由 confirmPolicy 是否为 never 决定——默认（always/non-regenerable）不放行，
	// 需前端走敏感项确认流程后传 confirm=true 再调（预留 CleanConfirm）。
	st := t.settings()
	reg, _ := t.loadRegistry()
	// 清理前门禁：保证回收站可写（磁盘余量）且机器不过载。
	if st != nil && st.PerfGate {
		r := gate.Check(gate.StageClean, gate.Config{
			Enabled: st.PerfGate, MinFreeGBClean: st.GateMinFreeGBClean,
			MaxLoad: st.GateMaxLoad, MinMemGB: st.GateMinMemGB,
		})
		if gate.Blocked(r) {
			msg := "清理已暂停：" + strings.Join(r.Reasons, "；")
			t.emit(EventError, msg)
			result.SkippedCount = len(cands)
			for _, c := range cands {
				result.Results = append(result.Results, CleanItemDTO{RuleID: c.RuleID, Status: "skipped", Note: msg})
			}
			t.emit(EventCleanDone, result)
			return result
		}
	}
	// allowSensitive 只能来自本次请求的显式确认；全局 confirmPolicy=never
	// 不能替代 sensitive 的二次确认。
	allowSensitive := opts.ConfirmSensitive
	budget := policy.Budget{}
	if st != nil {
		budget.MaxItems = st.PolicyMaxItems
		budget.MaxBytes = int64(st.PolicyMaxBytesMB) << 20
		budget.MaxSensitive = st.PolicyMaxSensitive
	}
	// 路径安全由 executor 的 safety 闸门负责；这里用当前设置重建策略做二次拒绝，
	// 使生产目录红线/云盘保护在设置改动后立即生效（无需重启 executor）。
	auth := policy.NewWithBudget(newPolicyForRegistry(reg, st), nil, budget)
	// 引用检查：默认开启，project 范围只查当前工作目录；Consumer 命中会拒绝清理。
	if st != nil && st.RefCheckEnabled {
		roots := []string{}
		if wd, err := os.Getwd(); err == nil {
			roots = append(roots, wd)
		}
		if st.RefCheckScope == "all" {
			roots = append(roots, homeDir())
		}
		auth = auth.WithRefChecker(refcheck.New(roots, 200, st.RefCheckBudgetMs))
	}
	authCands, skipped := auth.AuthorizeAll(cands, allowSensitive)
	cands = authCands
	for _, sk := range skipped {
		result.SkippedCount++
		result.Results = append(result.Results, CleanItemDTO{
			RuleID: sk.RuleID, Status: "skipped", Note: sk.Reason,
		})
	}
	cleanMethod := clean.MethodTrash
	wantPermanent := st != nil && st.DefaultMethod == "permanent"
	if wantPermanent && !opts.ConfirmPermanent {
		msg := "永久删除需要本次请求的二次确认；已改为不执行"
		result.SkippedCount = len(cands)
		for _, c := range cands {
			result.Results = append(result.Results, CleanItemDTO{RuleID: c.RuleID, Status: "skipped", Note: msg})
		}
		t.emit(EventCleanDone, result)
		return result
	}
	if wantPermanent {
		cleanMethod = clean.MethodPermanent
		result.Method = string(cleanMethod)
	}
	// total/cands[0] 在授权之后取值：授权可能清空候选列表。
	total := len(cands)
	if total > 0 {
		t.emit(EventCleanStart, CleanProgressDTO{TaskID: taskID, Current: cands[0].Name, Done: 0, Total: total})
		// 崩溃恢复台账：只登记通过全部闸门的候选，写入失败不阻断清理。
		t.startCleanJournal(taskID, cands, cleanMethod)
	}

	var allFreed int64
	var movedCount int
	var allResults []clean.Result
	for i, c := range cands {
		// Progress tick before the item runs — real sequencing, not a replay.
		t.emit(EventCleanItem, CleanProgressDTO{
			TaskID: taskID, Current: c.Name, Done: i, Total: total,
		})

		// Execute one candidate: full safety gate + TOCTOU re-check + trash.
		results := t.executor.Execute(t.ctx, []scan.Candidate{c}, false, cleanMethod)
		r := results[0]
		allResults = append(allResults, r)
		// 崩溃恢复：无论成功/失败/跳过都标记该项已处理；Moved 非空时落盘，
		// 这样中途崩溃后重启能撤销已移入回收站的项。
		t.checkpointCleanJournal(taskID, i, c.RuleID, c.Name, r.Moved)
		if r.Err != nil {
			result.FailedCount++
			result.Results = append(result.Results, CleanItemDTO{
				RuleID: r.RuleID, Status: "failed", Note: r.Err.Error(),
			})
			continue
		}
		for _, s := range r.Skipped {
			result.SkippedCount++
			result.Results = append(result.Results, CleanItemDTO{
				RuleID: r.RuleID, Status: "skipped", Note: s.Reason,
			})
		}
		allFreed += r.FreedBytes
		movedCount += len(r.Moved)
		if len(r.Moved) > 0 {
			result.DeletedCount += len(r.Moved)
			result.Results = append(result.Results, CleanItemDTO{
				RuleID: r.RuleID, Status: "deleted",
			})
		}
	}
	result.Reclaimed = allFreed

	// df 对账：对比卷的实际可用空间变化与预估释放量。差异来源可能是共享块、
	// 其他进程写入或系统保留；只展示事实，不改写预估口径。
	if (st == nil || st.SpaceReconcile) && freeOK {
		if _, after, ok := diskStats(); ok {
			delta := after - freeBefore
			note := ""
			if delta < allFreed {
				note = "差异可能来自共享块、其他进程写入或系统保留"
			}
			result.SpaceReconcile = &SpaceReconcileDTO{
				EstimatedBytes: allFreed, ActualBytes: delta, Note: note,
			}
		}
	}

	// 先持久化撤销快照，再清除崩溃台账，避免两步之间崩溃丢失恢复依据。
	snapshotSaved := true
	if movedCount > 0 {
		if err := saveCleanSnapshot(taskID, allResults); err != nil {
			snapshotSaved = false
			t.emit(EventError, "保存清理快照失败："+err.Error())
		}
	}
	if snapshotSaved {
		t.finishCleanJournal(taskID)
	}

	// Remember this run's results so Undo can reverse exactly this clean.
	t.mu.Lock()
	t.taskRuns[taskID] = allResults
	t.history = append([]HistoryDTO{{
		ID:             taskID,
		StartedAt:      timeNow().Format("2006-01-02 15:04:05"),
		ReclaimedBytes: allFreed,
		DeletedCount:   movedCount,
		SkippedCount:   result.SkippedCount,
		FailedCount:    result.FailedCount,
		Method:         string(cleanMethod),
		Results:        result.Results,
		SpaceReconcile: result.SpaceReconcile,
		Undoable:       cleanMethod == clean.MethodTrash && movedCount > 0 && snapshotSaved,
		Source:         "clean",
	}}, t.history...)
	saveCleanHistory(t.history)
	t.mu.Unlock()

	t.emit(EventCleanDone, result)
	t.notifyCleanDone(result)
	return result
}

// Undo reverses one clean run identified by its task id, restoring every moved
// path from the OS trash back to its original location. It first uses the
// in-memory ledger, then falls back to the persisted snapshot so undo survives
// an app restart. Both paths call the same clean.Executor.Undo.
func (t *TaskService) Undo(taskID string) bool {
	t.mu.Lock()
	results := t.taskRuns[taskID]
	t.mu.Unlock()
	if results == nil {
		loaded, err := loadCleanSnapshot(taskID)
		if err != nil || len(loaded) == 0 {
			return false
		}
		results = loaded
	}
	rep := t.executor.Undo(results)
	if rep == nil {
		return false
	}
	// A failed rename leaves the ledger intact for a retry. An empty trash
	// (all entries Missing) is terminal: nothing can be restored later.
	restored := len(rep.Restored) > 0
	if len(rep.Failed) == 0 {
		t.mu.Lock()
		for i := range t.history {
			if t.history[i].ID == taskID {
				t.history[i].Undoable = false
				t.history[i].DeletedCount = 0
				t.history[i].ReclaimedBytes = 0
				t.history[i].Snapshot = nil
				t.history[i].SnapshotCount = 0
			}
		}
		delete(t.taskRuns, taskID)
		saveCleanHistory(t.history)
		t.mu.Unlock()
		discardCleanSnapshot(taskID)
	}
	return restored
}

// GetHistory returns recent clean runs for the History view (most recent first).
func (t *TaskService) GetHistory() []HistoryDTO {
	t.mu.Lock()
	all := make([]HistoryDTO, len(t.history))
	copy(all, t.history)
	inMemoryUndo := make(map[string]bool, len(t.taskRuns))
	for id, results := range t.taskRuns {
		inMemoryUndo[id] = len(results) > 0
	}
	t.mu.Unlock()

	// historyRetentionDays：超期历史从列表隐藏（回收站本身由 OS 管理）。
	st := t.settings()
	days := 90
	if st != nil && st.HistoryRetentionDays > 0 {
		days = st.HistoryRetentionDays
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	out := make([]HistoryDTO, 0, len(all))
	for _, h := range all {
		ts, err := time.Parse("2006-01-02 15:04:05", h.StartedAt)
		if err != nil || !ts.Before(cutoff) {
			out = append(out, h)
		}
	}
	if t.Uninstall != nil {
		out = append(out, t.Uninstall.History()...)
	}
	// 大文件清理与重复文件清理（系统维护模块）的历史同样并入统一时间线。
	if t.LargeFiles != nil {
		out = append(out, t.LargeFiles.History()...)
	}
	if t.Duplicates != nil {
		out = append(out, t.Duplicates.History()...)
	}
	// 磁盘空间分析的删除记录也并入「空间变化历史」。
	if t.DiskAnalysis != nil {
		out = append(out, t.DiskAnalysis.History()...)
	}
	if t.Uninstall != nil || t.LargeFiles != nil || t.Duplicates != nil || t.DiskAnalysis != nil {
		sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt > out[j].StartedAt })
	}

	// 快照单独存放，读取历史时回填。旧记录没有快照文件且本进程也没有内存
	// 台账时，不再显示无法执行的撤销入口。
	for i := range out {
		if out[i].Source != "" && out[i].Source != "clean" {
			continue
		}
		snapshot, err := loadCleanSnapshot(out[i].ID)
		if err == nil && len(snapshot) > 0 {
			entries := cleanSnapshotEntries(snapshot)
			out[i].Snapshot = entries
			out[i].SnapshotCount = len(entries)
			continue
		}
		if !inMemoryUndo[out[i].ID] {
			out[i].Undoable = false
		}
	}
	return out
}

// regenRankVal ranks a regenerability for "worst" comparisons: higher = riskier.
func regenRankVal(r Regenerability) int {
	switch r {
	case Regenerable:
		return 0
	case Redownload:
		return 1
	default:
		return 2
	}
}

// Agents returns a per-agent breakdown for the Agents view. It aggregates the
// last scan plan's candidates by rule, splitting each agent's bytes across the
// session / cache / model data classes. If no scan has run yet it returns an
// empty slice — the caller should trigger Scan first.
func (t *TaskService) Agents() []AgentStatsDTO {
	t.mu.Lock()
	plan := t.lastPlan
	t.mu.Unlock()
	if plan == nil {
		return []AgentStatsDTO{}
	}

	byAgent := map[string]*AgentStatsDTO{}
	var order []string
	for _, c := range plan.Candidates {
		a, ok := byAgent[c.RuleID]
		if !ok {
			a = &AgentStatsDTO{
				ID:       c.RuleID,
				Name:     c.Name,
				Icon:     iconFor(string(c.Kind)),
				WorstReg: string(regenerabilityFor(c.Risk)),
			}
			byAgent[c.RuleID] = a
			order = append(order, c.RuleID)
		}
		// Split the measured bytes into the data class the frontend charts.
		switch c.Kind {
		case rule.KindSession:
			a.SessionBytes += c.SizeBytes
		case rule.KindModel:
			a.ModelBytes += c.SizeBytes
		default:
			a.CacheBytes += c.SizeBytes
		}
		a.TotalBytes += c.SizeBytes

		// Keep the highest-risk regenerability across the agent's items.
		regen := regenerabilityFor(c.Risk)
		if regenRankVal(regen) > regenRankVal(Regenerability(a.WorstReg)) {
			a.WorstReg = string(regen)
		}
	}

	out := make([]AgentStatsDTO, 0, len(order))
	for _, id := range order {
		out = append(out, *byAgent[id])
	}
	return out
}
