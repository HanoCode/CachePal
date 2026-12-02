package services

// Custom-cleanup scan adapters. Each page keeps its own result shape and
// deletion pipeline; the rule scope itself always comes from the authoritative
// CustomCleanupService session created by PrepareScan.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/HanoCode/CachePal/internal/core/customcleanup"
	"github.com/HanoCode/CachePal/internal/core/duplicates"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/projects"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// ---------- Large files ----------

// ScanCustom scans large files from an authoritative custom-cleanup session.
// The emitted events and session are identical to a normal scan so filtering
// and deletion continue through the existing safe pipeline.
func (s *LargeFilesService) ScanCustom(scanID string, prefs CustomCleanupPreferencesDTO, minMB int) string {
	if !s.enabled() || s.CustomCleanup == nil {
		return ""
	}
	session, err := s.CustomCleanup.resolve(scanID, prefs, prefs.IncludeStandardRules)
	if err != nil {
		s.emitLarge("sysmaint:largefiles:error", FileCleanProgressDTO{Error: err.Error()})
		return ""
	}
	taskID := newTaskID()
	minBytes := minBytesFromMB(minMB)
	sizes := map[string]int64{}
	identities := map[string]identity.FileIdentity{}
	entries := make([]LargeFileEntryDTO, 0, len(session.result.Files))
	var foundBytes int64
	for _, f := range session.result.Files {
		sizes[f.Path] = f.Size
		identities[f.Path] = identity.Capture(f.Path)
		if f.Size < minBytes {
			continue
		}
		entries = append(entries, LargeFileEntryDTO{
			Name: f.Name, Path: f.Path, ParentPath: f.ParentPath, Size: f.Size, Modified: f.Modified,
		})
		foundBytes += f.Size
	}
	roots := append([]string{}, session.roots()...)
	s.emitLarge("sysmaint:largefiles:start", FileCleanProgressDTO{TaskID: taskID, Stage: "analyzing"})
	s.storeSession(taskID, nil, sizes, identities, roots)
	s.mu.Lock()
	if sess := s.sessions[taskID]; sess != nil {
		sess.customEntries = entries
	}
	s.mu.Unlock()
	s.emitLarge("sysmaint:largefiles:done", LargeFilesResultDTO{
		TaskID: taskID, Roots: roots, ScannedAt: time.Now().UTC().Format(time.RFC3339),
		MinBytes: minBytes, TotalBytes: foundBytes, TotalCount: len(entries),
		ReturnedCount: len(entries), Truncated: session.result.Truncated, Entries: entries,
	})
	return taskID
}

// ---------- Duplicates ----------

// ScanCustom builds duplicate groups from files matched by custom rules.
// Hashing is exact (sha256) and only files of equal size are compared.
func (s *DuplicatesService) ScanCustom(scanID string, prefs CustomCleanupPreferencesDTO, minKB int) string {
	if !s.enabled() || s.CustomCleanup == nil {
		return ""
	}
	session, err := s.CustomCleanup.resolve(scanID, prefs, prefs.IncludeStandardRules)
	if err != nil {
		s.emitDup("sysmaint:duplicates:error", FileCleanProgressDTO{Error: err.Error()})
		return ""
	}
	taskID := newTaskID()
	minBytes := minBytesFromKB(minKB)
	protected := newSkillsPolicy().Check
	bySize := map[int64][]customcleanup.Entry{}
	for _, f := range session.result.Files {
		if f.Size >= minBytes {
			bySize[f.Size] = append(bySize[f.Size], f)
		}
	}
	var groups []duplicates.Group
	var totalReclaim int64
	hashed := int64(0)
	for _, files := range bySize {
		if len(files) < 2 {
			continue
		}
		byHash := map[string][]customcleanup.Entry{}
		for _, f := range files {
			sum, err := hashFile(f.Path)
			if err != nil {
				continue
			}
			hashed++
			s.emitDup("sysmaint:duplicates:progress", FileCleanProgressDTO{
				TaskID: taskID, Stage: "hashing", HashedFiles: hashed,
			})
			byHash[sum] = append(byHash[sum], f)
		}
		for sum, same := range byHash {
			if len(same) < 2 {
				continue
			}
			members := make([]duplicates.Member, 0, len(same))
			policyCleanable := duplicates.PolicyCleanable
			for _, f := range same {
				if protected != nil && protected(f.Path) != nil {
					policyCleanable = duplicates.PolicyProtected
				}
				members = append(members, duplicates.Member{
					Path: f.Path, Name: f.Name, ParentPath: f.ParentPath,
					Size: f.Size, Modified: f.Modified, Policy: policyCleanable,
				})
			}
			reclaim := same[0].Size * int64(len(same)-1)
			totalReclaim += reclaim
			groups = append(groups, duplicates.Group{
				ID: sum[:16], SHA256: sum, BytesPerFile: same[0].Size,
				ReclaimBytes: reclaim, SharedHint: "自定义规则命中", Members: members,
			})
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].ReclaimBytes > groups[j].ReclaimBytes })
	roots := append([]string{}, session.roots()...)
	report := duplicates.Report{
		Locations: roots, MinBytes: minBytes, ScannedAt: time.Now().UTC().Format(time.RFC3339),
		FilesScanned: int64(len(session.result.Files)), SkippedCount: session.result.MissingRoots,
		TotalReclaim: totalReclaim, Groups: groups,
	}
	s.mu.Lock()
	s.sessions[taskID] = &report
	s.order = append(s.order, taskID)
	for len(s.order) > 8 {
		oldest := s.order[0]
		s.order = s.order[1:]
		delete(s.sessions, oldest)
	}
	s.mu.Unlock()
	s.emitDup("sysmaint:duplicates:start", FileCleanProgressDTO{TaskID: taskID, Stage: "analyzing"})
	s.emitDup("sysmaint:duplicates:done", s.duplicatesResultDTO(taskID, &report, 0, dupGroupsPageSize))
	return taskID
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---------- Projects ----------

// ProjectsReportCustom discovers project caches under the directories matched
// by custom rules (rules act as the project search scope).
func (s *WorkbenchService) ProjectsReportCustom(scanID string, prefs CustomCleanupPreferencesDTO, minMB int) (*projects.Report, error) {
	if s.CustomCleanup == nil {
		return nil, fmt.Errorf("自定义清理服务未初始化")
	}
	session, err := s.CustomCleanup.resolve(scanID, prefs, prefs.IncludeStandardRules)
	if err != nil {
		return nil, err
	}
	return s.ProjectsReport(session.roots(), minMB), nil
}

// ---------- Disk analysis ----------

// StartScanCustom starts disk analysis over the first directory matched by the
// rules. Analysis is single-root by design; the remaining roots stay in the
// saved rules for large-files/duplicates/deep-clean scans.
func (s *DiskAnalysisService) StartScanCustom(scanID string, prefs CustomCleanupPreferencesDTO) string {
	if s.CustomCleanup == nil {
		return ""
	}
	session, err := s.CustomCleanup.resolve(scanID, prefs, prefs.IncludeStandardRules)
	if err != nil {
		return ""
	}
	roots := session.roots()
	if len(roots) == 0 {
		return ""
	}
	return s.StartScan(roots[0])
}

// ---------- Deep clean ----------

// ScanCustom merges custom rule matches into the dashboard summary as a
// dedicated source. Custom items are registered for the normal Clean pipeline
// so deletion keeps the same safety gate and undo semantics.
func (t *TaskService) ScanCustom(scanID string, prefs CustomCleanupPreferencesDTO) (SummaryDTO, error) {
	if t.CustomCleanup == nil {
		return SummaryDTO{}, fmt.Errorf("自定义清理服务未初始化")
	}
	session, err := t.CustomCleanup.resolve(scanID, prefs, prefs.IncludeStandardRules)
	if err != nil {
		return SummaryDTO{}, err
	}
	summary, err := t.Scan()
	if err != nil {
		return summary, err
	}
	if !session.includeStandard {
		summary.Sources = []SourceDTO{}
		summary.ReclaimableBytes = 0
	}
	refs := map[string]scan.Candidate{}
	mergeCustomSources(&summary, session.preferences.Rules, session.result.Files, refs)

	t.mu.Lock()
	t.customRefs = refs
	t.mu.Unlock()
	t.emit(EventScanDone, summary)
	return summary, nil
}

// mergeCustomSources 把自定义规则命中的文件合并进 summary，并按规则顺序
// 生成 ItemDTO 与清理引用。跨规则全局去重：同一路径被多条规则命中时只保留
// 第一条，避免重复计入可回收量与清单。
func mergeCustomSources(summary *SummaryDTO, rules []customcleanup.Rule, files []customcleanup.Entry, refs map[string]scan.Candidate) {
	globalSeen := map[string]bool{}
	for _, rule := range rules {
		items := make([]ItemDTO, 0)
		for _, f := range files {
			if f.RuleID != rule.ID {
				continue
			}
			if globalSeen[f.Path] {
				continue
			}
			globalSeen[f.Path] = true
			id := "custom-" + rule.ID + "-" + fmt.Sprint(len(items))
			items = append(items, ItemDTO{
				ID: id, Name: f.Name, Risk: "confirm", Kind: "custom-file",
				Regenerability: "destructive", Selectable: true,
				SizeBytes: f.Size, ItemCount: 1,
				Paths:  []string{f.Path},
				Impact: "自定义规则命中的文件。删除后可从回收站还原",
			})
			refs[id] = largeFileCandidate(f.Path, f.Size)
		}
		if len(items) == 0 {
			continue
		}
		summary.Sources = append(summary.Sources, SourceDTO{
			ID: "custom." + rule.ID, Name: rule.Name, Icon: "FolderPlus",
			Category: "custom", Items: items, WorstReg: "destructive",
		})
	}
	summary.ReclaimableBytes = 0
	for _, source := range summary.Sources {
		for _, item := range source.Items {
			summary.ReclaimableBytes += item.SizeBytes
		}
	}
}

func (s *customCleanupSession) roots() []string {
	roots := []string{}
	seen := map[string]bool{}
	for _, rule := range s.preferences.Rules {
		for _, root := range rule.Roots {
			if !seen[root] {
				seen[root] = true
				roots = append(roots, root)
			}
		}
	}
	return roots
}

// cleanCustomItem resolves a custom item path through the same identity-aware
// candidate builder used by large files.
func cleanCustomItem(path string, size int64) scan.Candidate {
	return largeFileCandidate(filepath.Clean(path), size)
}
