// Package privacy 提供隐私数据的受控扫描与回收站清理。
//
// 边界（设计文档 §2.5 / §3.6）：
//   - 只纳入可定位、可解释的浏览器缓存/历史/Cookies/站点存储、最近打开记录；
//     密码、钥匙串、token、AI 会话与未知站点数据结构性排除。
//   - Cookies/站点存储会退出登录，必须二次确认；所有项仍经结构化清单 +
//     digest 绑定确认 + 系统回收站，不承诺取证级不可恢复。
//   - 执行复用 clean.Executor（safety/identity/TOCTOU/trash-first），
//     本包不重写安全规则，只补充隐私域的对象边界与确认语义。
package privacy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// Category 是隐私数据的可解释分类。
type Category string

const (
	CategoryCache       Category = "cache"
	CategoryHistory     Category = "history"
	CategoryCookies     Category = "cookies"
	CategorySiteData    Category = "siteData"
	CategoryRecentFiles Category = "recentFiles"
	CategoryClipboard   Category = "clipboard"
)

// Item 是扫描得到的一条可解释隐私对象。
type Item struct {
	ID                    string    `json:"id"`
	App                   string    `json:"app"`
	Category              Category  `json:"category"`
	Path                  string    `json:"path"`
	SizeBytes             int64     `json:"sizeBytes"`
	FileCount             int       `json:"fileCount"`
	Consequence           string    `json:"consequence"`
	Recovery              string    `json:"recovery"`
	RequiresSecondConfirm bool      `json:"requiresSecondConfirm"`
	Risk                  rule.Risk `json:"risk"`
	// Excluded 非空时该项被边界规则排除，只展示不提供清理。
	Excluded string `json:"excluded,omitempty"`
	// BlockedByPermission 表示该读取失败来自系统权限限制，可被 UI 转成授权引导。
	BlockedByPermission bool `json:"blockedByPermission,omitempty"`
}

// ScanResult 是一次隐私扫描的可审计输出。
type ScanResult struct {
	ScanID      string           `json:"scanId"`
	Platform    string           `json:"platform"`
	GeneratedAt time.Time        `json:"generatedAt"`
	Boundary    string           `json:"boundary"`
	Items       []Item           `json:"items"`
	Permission  *PermissionIssue `json:"permission,omitempty"`
}

// PermissionIssue 是一次只读扫描中发现的权限限制。它只驱动授权引导，
// 不改变隐私清理边界，也不会在授权后自动执行任何清理。
type PermissionIssue struct {
	Kind            string   `json:"kind"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	Instructions    string   `json:"instructions"`
	CanOpenSettings bool     `json:"canOpenSettings"`
	AffectedPaths   []string `json:"affectedPaths,omitempty"`
	Detail          string   `json:"detail,omitempty"`
}

const (
	PermissionKindFullDiskAccess = "fullDiskAccess"
	PermissionKindFileAccess     = "fileAccess"
)

// BoundaryNotice 必须原样展示给用户。
const BoundaryNotice = "仅清理本机能定位的浏览器缓存、历史、Cookies、站点数据与最近记录。" +
	"密码、钥匙串、token、AI 会话不在本域；Cookies/站点数据清理后可能退出登录。" +
	"所有删除先进入系统回收站，可撤销；不承诺取证级不可恢复。"

// ExclusionNotice 列出结构性排除项，供 UI 明示。
var ExclusionNotice = []string{"密码", "钥匙串 / 系统凭据", "token / API Key", "AI 会话与隔离区", "未知站点数据"}

// PlanItem 是结构化清单中的一行。身份快照只在执行期使用，不下发前端。
type PlanItem struct {
	ID                    string                  `json:"id"`
	App                   string                  `json:"app"`
	Category              Category                `json:"category"`
	Path                  string                  `json:"path"`
	SizeBytes             int64                   `json:"sizeBytes"`
	FileCount             int                     `json:"fileCount"`
	Consequence           string                  `json:"consequence"`
	RequiresSecondConfirm bool                    `json:"requiresSecondConfirm"`
	Risk                  rule.Risk               `json:"-"`
	Identity              []identity.FileIdentity `json:"-"`
}

// Plan 是清理前必须展示并确认的结构化清单。Digest 绑定清单内容。
type Plan struct {
	ID        string     `json:"id"`
	ScanID    string     `json:"scanId"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	Items     []PlanItem `json:"items"`
	Digest    string     `json:"digest"`
	Boundary  string     `json:"boundary"`
}

// Confirmation 是用户对清单的显式确认。ItemIDs 是最终勾选的子集。
type Confirmation struct {
	PlanID  string   `json:"planId"`
	Digest  string   `json:"digest"`
	ItemIDs []string `json:"itemIds"`
	// SecondConfirm 只在清单含需二次确认的项时才有意义。
	SecondConfirm bool      `json:"secondConfirm"`
	ConfirmedAt   time.Time `json:"confirmedAt"`
}

// ResultItem 是单个隐私对象的执行结果。
type ResultItem struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Status string `json:"status"` // moved / skipped / failed
	Error  string `json:"error,omitempty"`
	Moved  int    `json:"moved"`
}

// Result 是一次确认执行的审计输出。TaskID 用于 Undo。
type Result struct {
	TaskID     string       `json:"taskId"`
	PlanID     string       `json:"planId"`
	TrashName  string       `json:"trashName"`
	StartedAt  time.Time    `json:"startedAt"`
	FinishedAt time.Time    `json:"finishedAt"`
	Items      []ResultItem `json:"items"`
	FreedBytes int64        `json:"freedBytes"`
	Restorable bool         `json:"restorable"`
}

// UndoReport 汇总一次撤销。
type UndoReport struct {
	TaskID   string   `json:"taskId"`
	Restored []string `json:"restored"`
	Missing  []string `json:"missing"`
	Failed   []string `json:"failed"`
}

var (
	ErrNotConfirmed     = errors.New("privacy: 清单未确认或确认与清单不一致")
	ErrSecondConfirm    = errors.New("privacy: Cookies/站点数据需要二次确认")
	ErrTrashUnavailable = errors.New("privacy: 回收站不可用，拒绝清理（不回退到直接删除）")
)

// Checker 是 safety.Policy 的最小子集，便于测试注入。
type Checker interface {
	CheckAll(paths []string) error
}

// Engine 组合 privacy core 的依赖。所有时间与随机性通过注入控制。
type Engine struct {
	Exec  clean.Executor
	Bin   interface{ Available() bool }
	Guard Checker
	Now   func() time.Time
	NewID func(prefix string) string

	mu      sync.Mutex
	scans   map[string]*ScanResult
	plans   map[string]*Plan
	history map[string][]clean.Result
}

// NewEngine 构造 Engine。exec 为 nil 时 Execute 会拒绝执行（只读模式）。
func NewEngine(exec clean.Executor, guard Checker) *Engine {
	return &Engine{
		Exec:    exec,
		Guard:   guard,
		Now:     time.Now,
		NewID:   defaultID,
		scans:   map[string]*ScanResult{},
		plans:   map[string]*Plan{},
		history: map[string][]clean.Result{},
	}
}

// CatalogItem 是平台清单中的静态定义；路径由平台文件注入，本文件不含平台判断。
type CatalogItem struct {
	ID          string
	App         string
	Category    Category
	Path        string
	Consequence string
	Risk        rule.Risk
	Second      bool
}

// Scan 只做只读探测：存在性、大小、文件数与路径级 safety 校验。
func (e *Engine) Scan(ctx context.Context, home string) (*ScanResult, error) {
	if home == "" {
		return nil, fmt.Errorf("privacy: 无法定位用户目录")
	}
	now := e.now()
	out := &ScanResult{
		ScanID:      e.id("privacy-scan"),
		Platform:    runtime.GOOS,
		GeneratedAt: now,
		Boundary:    BoundaryNotice,
		Items:       make([]Item, 0, 8),
	}
	catalog := platformCatalog(home)
	var permissionPaths []string
	var permissionErr error
	// 稳定顺序：平台文件定义顺序即 UI 顺序，扫描结果可复现。
	for _, def := range catalog {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		item := Item{
			ID: def.ID, App: def.App, Category: def.Category, Path: def.Path,
			Consequence: def.Consequence, Risk: def.Risk,
			RequiresSecondConfirm: def.Second,
			Recovery:              "移入系统回收站，可在历史页撤销",
		}
		switch {
		case def.Category == CategoryClipboard:
			item.Excluded = "剪贴板内容可能包含凭据且无法进入回收站；CachePal 不读取、不缓存、不清空"
		case isExcluded(def.Path):
			item.Excluded = "命中隐私域排除边界（凭据 / token / AI 会话）"
		default:
			if err := e.guardCheck(def.Path); err != nil {
				item.Excluded = err.Error()
			} else {
				n, size, err := measurePath(def.Path)
				if err != nil {
					if IsPermissionError(err) {
						item.BlockedByPermission = true
						item.Excluded = fmt.Sprintf("需要相关权限：%v", err)
						permissionPaths = append(permissionPaths, def.Path)
						if permissionErr == nil {
							permissionErr = err
						}
					} else {
						item.Excluded = fmt.Sprintf("无法读取：%v", err)
					}
				} else {
					item.FileCount = n
					item.SizeBytes = size
				}
			}
		}
		out.Items = append(out.Items, item)
	}
	if len(permissionPaths) > 0 {
		detail := ""
		if permissionErr != nil {
			detail = permissionErr.Error()
		}
		out.Permission = NewPermissionIssue(permissionPaths, detail)
	}
	e.mu.Lock()
	e.scans[out.ScanID] = out
	e.mu.Unlock()
	return out, nil
}

// Prepare 从一次扫描生成结构化清单。only 为空表示全部可清理项；
// 被排除项、零字节项不进入清单。
func (e *Engine) Prepare(scanID string, only []string) (*Plan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	scan := e.scans[scanID]
	if scan == nil {
		return nil, fmt.Errorf("privacy: 扫描 %s 不存在或已过期，请重新扫描", scanID)
	}
	allowed := map[string]bool{}
	for _, id := range only {
		allowed[id] = true
	}
	now := e.now()
	p := &Plan{
		ID:        e.idLocked("privacy-plan"),
		ScanID:    scanID,
		CreatedAt: now,
		ExpiresAt: now.Add(2 * time.Minute),
		Boundary:  BoundaryNotice,
		Items:     make([]PlanItem, 0, len(scan.Items)),
	}
	for _, it := range scan.Items {
		if it.Excluded != "" || it.SizeBytes <= 0 {
			continue
		}
		if len(only) > 0 && !allowed[it.ID] {
			continue
		}
		ids := identity.Capture(it.Path)
		p.Items = append(p.Items, PlanItem{
			ID: it.ID, App: it.App, Category: it.Category, Path: it.Path,
			SizeBytes: it.SizeBytes, FileCount: it.FileCount,
			Consequence:           it.Consequence,
			RequiresSecondConfirm: it.RequiresSecondConfirm,
			Identity:              []identity.FileIdentity{ids},
		})
	}
	p.Digest = planDigest(p)
	e.plans[p.ID] = p
	return p, nil
}

// Confirm 对清单中勾选的项生成确认。含 Cookies/站点数据时 secondConfirm 必须为 true。
func (e *Engine) Confirm(planID string, itemIDs []string, secondConfirm bool) (Confirmation, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.plans[planID]
	if p == nil {
		return Confirmation{}, fmt.Errorf("privacy: 清单 %s 不存在，请重新生成", planID)
	}
	if len(itemIDs) == 0 {
		return Confirmation{}, fmt.Errorf("privacy: 未勾选任何项目")
	}
	allowed := map[string]bool{}
	secondSet := map[string]bool{}
	for _, it := range p.Items {
		allowed[it.ID] = true
		secondSet[it.ID] = it.RequiresSecondConfirm
	}
	needsSecond := false
	for _, id := range itemIDs {
		if !allowed[id] {
			return Confirmation{}, fmt.Errorf("privacy: 项目 %s 不在清单中", id)
		}
		if secondSet[id] {
			needsSecond = true
		}
	}
	if needsSecond && !secondConfirm {
		return Confirmation{}, ErrSecondConfirm
	}
	return Confirmation{
		PlanID: planID, Digest: p.Digest, ItemIDs: append([]string(nil), itemIDs...),
		SecondConfirm: secondConfirm, ConfirmedAt: e.now(),
	}, nil
}

// Execute 只在有效确认下执行。digest 不符、过期、回收站不可用均整体拒绝。
func (e *Engine) Execute(ctx context.Context, c Confirmation) (*Result, error) {
	e.mu.Lock()
	p := e.plans[c.PlanID]
	e.mu.Unlock()
	if p == nil {
		return nil, ErrNotConfirmed
	}
	if err := verifyConfirmation(p, c, e.now()); err != nil {
		return nil, err
	}
	if e.Exec == nil {
		return nil, fmt.Errorf("privacy: 清理执行器未装配")
	}
	if e.guardTrashUnavailable() {
		return nil, ErrTrashUnavailable
	}

	picked := map[string]bool{}
	for _, id := range c.ItemIDs {
		picked[id] = true
	}
	cands := make([]scan.Candidate, 0, len(c.ItemIDs))
	items := make([]ResultItem, 0, len(c.ItemIDs))
	for _, it := range p.Items {
		if !picked[it.ID] {
			continue
		}
		cands = append(cands, scan.Candidate{
			RuleID: "privacy:" + it.ID, Name: it.App + "/" + string(it.Category),
			Risk: it.Risk, Paths: []string{it.Path}, Identity: it.Identity,
			Impact: it.Consequence,
		})
		items = append(items, ResultItem{ID: it.ID, Path: it.Path, Status: "skipped"})
	}
	started := e.now()
	results := e.Exec.Execute(ctx, cands, false, clean.MethodTrash)
	out := &Result{
		TaskID: e.id("privacy-task"), PlanID: p.ID,
		StartedAt: started, FinishedAt: e.now(),
		Items: items, Restorable: true,
	}
	byRule := map[string]clean.Result{}
	for _, r := range results {
		byRule[r.RuleID] = r
	}
	var allMoved []clean.Result
	for i := range out.Items {
		r, ok := byRule["privacy:"+out.Items[i].ID]
		if !ok {
			out.Items[i].Error = "执行器未返回结果"
			continue
		}
		out.Items[i].Moved = len(r.Moved)
		switch {
		case r.Err != nil:
			out.Items[i].Status = "failed"
			out.Items[i].Error = r.Err.Error()
			out.Restorable = false
		case len(r.Moved) > 0:
			out.Items[i].Status = "moved"
			out.FreedBytes += r.FreedBytes
			allMoved = append(allMoved, clean.Result{Moved: r.Moved})
		case len(r.Skipped) > 0:
			out.Items[i].Error = r.Skipped[0].Reason
		}
	}
	if len(allMoved) > 0 {
		if named, ok := e.Exec.(interface{ TrashName() string }); ok {
			out.TrashName = named.TrashName()
		}
	}
	e.mu.Lock()
	e.history[out.TaskID] = allMoved
	e.mu.Unlock()
	return out, nil
}

// Undo 复用 clean.Executor.Undo，恢复某次确认执行移入回收站的全部条目。
func (e *Engine) Undo(taskID string) (*UndoReport, error) {
	e.mu.Lock()
	results := e.history[taskID]
	e.mu.Unlock()
	if len(results) == 0 {
		return nil, fmt.Errorf("privacy: 任务 %s 不存在或无可恢复条目", taskID)
	}
	if e.Exec == nil {
		return nil, fmt.Errorf("privacy: 清理执行器未装配")
	}
	rep := e.Exec.Undo(results)
	out := &UndoReport{TaskID: taskID}
	out.Restored = rep.Restored
	out.Missing = append(out.Missing, rep.Missing...)
	for _, s := range rep.Failed {
		out.Failed = append(out.Failed, s.Path)
	}
	return out, nil
}

func (e *Engine) guardCheck(path string) error {
	if e.Guard == nil {
		return nil
	}
	return e.Guard.CheckAll([]string{path})
}

func (e *Engine) now() time.Time {
	if e.Now == nil {
		return time.Now()
	}
	return e.Now()
}

func (e *Engine) id(prefix string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.idLocked(prefix)
}

func (e *Engine) idLocked(prefix string) string {
	if e.NewID != nil {
		return e.NewID(prefix)
	}
	return defaultID(prefix)
}

func defaultID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
}

// guardTrashUnavailable 直接检查注入的回收站后端。后端不可用整体拒绝，
// 不回退到直接删除（design-baseline §5.1）。
func (e *Engine) guardTrashUnavailable() bool {
	return e.Bin != nil && !e.Bin.Available()
}

// IsPermissionError 区分系统权限限制与普通读取失败。macOS TCC 常返回
// "operation not permitted"（EPERM），它不等同于 os.IsPermission(EACCES)。
func IsPermissionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, frag := range []string{
		"permission denied", "operation not permitted", "access denied", "eacces", "eperm",
	} {
		if strings.Contains(msg, frag) {
			return true
		}
	}
	return false
}

// NewPermissionIssue 把一次权限读取失败转换成稳定的 UI 引导结构。
// 这里只描述授权动作；真正打开设置由服务层固定 URI 完成。
func NewPermissionIssue(paths []string, detail string) *PermissionIssue {
	out := &PermissionIssue{
		Kind:          PermissionKindFileAccess,
		Title:         "需要相关权限",
		Description:   "CachePal 缺少完成此操作所需的权限",
		Instructions:  "请检查该文件/目录的读取权限，确认当前用户可访问后重新扫描。",
		AffectedPaths: append([]string(nil), paths...),
		Detail:        detail,
	}
	if runtime.GOOS == "darwin" {
		out.Kind = PermissionKindFullDiskAccess
		out.Title = "检查完全磁盘访问权限"
		out.Instructions = "在系统设置 → 隐私与安全性 → 完全磁盘访问中允许 CachePal 访问本机数据，然后重新扫描。若已开启，请重启 CachePal 后重试或检查扫描日志。"
		out.CanOpenSettings = true
	}
	return out
}

func verifyConfirmation(p *Plan, c Confirmation, now time.Time) error {
	if c.PlanID != p.ID || c.Digest != p.Digest || planDigest(p) != p.Digest {
		return ErrNotConfirmed
	}
	if c.ConfirmedAt.IsZero() || c.ConfirmedAt.Before(p.CreatedAt) || now.After(p.ExpiresAt) || now.Sub(c.ConfirmedAt) > p.ExpiresAt.Sub(p.CreatedAt) {
		return ErrNotConfirmed
	}
	if len(c.ItemIDs) == 0 {
		return ErrNotConfirmed
	}
	picked := map[string]bool{}
	for _, id := range c.ItemIDs {
		picked[id] = true
	}
	for _, it := range p.Items {
		if picked[it.ID] && it.RequiresSecondConfirm && !c.SecondConfirm {
			return ErrSecondConfirm
		}
	}
	return nil
}

// planDigest 绑定清单 ID、每项的路径/大小/文件数/二次确认标记。
func planDigest(p *Plan) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s\n", p.ID, p.ScanID)
	items := append([]PlanItem(nil), p.Items...)
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	for _, it := range items {
		fmt.Fprintf(h, "%s|%s|%d|%d|%t|%s\n", it.ID, it.Path, it.SizeBytes, it.FileCount, it.RequiresSecondConfirm, it.Category)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// measurePath 返回直接子项数量与递归总字节数。
func measurePath(path string) (int, int64, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, 0, err
	}
	if !fi.IsDir() {
		return 1, fi.Size(), nil
	}
	var count int
	var total int64
	err = filepath.WalkDir(path, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		count++
		total += info.Size()
		return nil
	})
	return count, total, err
}

// isExcluded 对白名单再做一次结构性排除，防止平台清单误加入凭据类路径。
func isExcluded(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	for _, frag := range []string{
		"password", "keychain", "credentials", "token", "secrets",
		"login data", "web data", "autofill", "session storage", "local storage", "indexeddb",
	} {
		if strings.Contains(base, frag) {
			return true
		}
	}
	full := strings.ToLower(filepath.ToSlash(path))
	for _, frag := range []string{"/.claude/", "/.codex/", "/.workbuddy/", "/.cachepal/quarantine/"} {
		if strings.Contains(full, frag) {
			return true
		}
	}
	return false
}

// Platform 返回当前平台的稳定标识。
func Platform() string { return runtime.GOOS }

// ExclusionList 返回 UI 可展示的排除说明副本。
func ExclusionList() []string { return append([]string(nil), ExclusionNotice...) }
