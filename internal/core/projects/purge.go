package projects

import (
	"context"
	"sort"

	"github.com/HanoCode/CachePal/internal/core/clean"
	"github.com/HanoCode/CachePal/internal/core/identity"
	"github.com/HanoCode/CachePal/internal/core/rule"
	"github.com/HanoCode/CachePal/internal/core/scan"
)

// PurgeItem 是单个缓存目录的清理结果。
type PurgeItem struct {
	RuleID     string       `json:"ruleId"`
	Project    string       `json:"project"`
	Path       string       `json:"path"`
	Action     string       `json:"action"`
	FreedBytes int64        `json:"freedBytes"`
	Skipped    []clean.Skip `json:"skipped,omitempty"`
	Error      string       `json:"error,omitempty"`
}

// ProjectSkip 是因 verdict 不合格而未被处理的项目。
type ProjectSkip struct {
	Root    string `json:"root"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

// PurgeOutcome 是一次项目清理的结果，CLI 与 GUI 共用同一份 DTO。
type PurgeOutcome struct {
	DryRun    bool          `json:"dryRun"`
	Projects  []string      `json:"projects"`
	Skipped   []ProjectSkip `json:"skipped"`
	Items     []PurgeItem   `json:"items"`
	Reclaimed int64         `json:"reclaimed"`
	Note      string        `json:"note,omitempty"`
}

// Purge 按项目报告执行一次清理（或 dry-run）。
//
// 这是项目清理唯一的入口：CLI 与 GUI 都必须走它，不能在界面层另拼候选。
// 过滤规则：
//   - verdict=blocked 永不清理；
//   - verdict=review 只有 includeReview=true 才清理；
//   - only 非空时只处理列出的项目根。
//
// 执行仍交给传入的 clean.Executor：policy / risk / veto / TOCTOU / trash
// 全部复用，本函数不重写任何安全判断。dry-run 也走执行器，因此预览里的
// error 就是真执行时会遇到的 error。
func Purge(ctx context.Context, reg *rule.Registry, exec clean.Executor, rep *Report,
	only map[string]bool, includeReview, dry bool) *PurgeOutcome {

	out := &PurgeOutcome{
		DryRun:   dry,
		Projects: []string{},
		Skipped:  []ProjectSkip{},
		Items:    []PurgeItem{},
	}
	if rep == nil || len(rep.Projects) == 0 {
		out.Note = "no project data; run a scan first"
		return out
	}

	byID := make(map[string]*rule.Rule, len(reg.Rules))
	for i := range reg.Rules {
		byID[reg.Rules[i].ID] = &reg.Rules[i]
	}

	var cands []scan.Candidate
	var meta []PurgeItem
	for _, p := range rep.Projects {
		if len(only) > 0 && !only[p.Root] {
			continue
		}
		allowed := p.Verdict == "clean" || (includeReview && p.Verdict == "review")
		if !allowed {
			out.Skipped = append(out.Skipped, ProjectSkip{Root: p.Root, Verdict: p.Verdict, Reason: p.Reason})
			continue
		}
		out.Projects = append(out.Projects, p.Root)
		for _, c := range p.Caches {
			r := byID[c.RuleID]
			if r == nil {
				continue
			}
			cands = append(cands, scan.Candidate{
				RuleID:        r.ID,
				Name:          r.Name + " · " + p.Name,
				Risk:          r.Risk,
				Kind:          r.EffectiveKind(),
				Category:      r.EffectiveCategory(),
				Vendor:        r.Vendor,
				Paths:         []string{c.Path},
				SizeBytes:     c.SizeBytes,
				ItemCount:     c.ItemCount,
				Regenerable:   r.Regenerable,
				Impact:        r.Impact,
				ImpactWarning: r.ImpactWarning,
				HookName:      r.Hook,
				Guide:         r.Guide,
				Identity:      []identity.FileIdentity{identity.Capture(c.Path)},
			})
			meta = append(meta, PurgeItem{RuleID: r.ID, Project: p.Root, Path: c.Path})
		}
	}

	if len(cands) == 0 {
		out.Note = "no project passed the safety filter; include reviewable projects to widen the scope"
		return out
	}

	results := exec.Execute(ctx, cands, dry, clean.MethodTrash)
	for i, r := range results {
		item := meta[i]
		item.Action = string(r.Action)
		item.FreedBytes = r.FreedBytes
		item.Skipped = r.Skipped
		if r.Err != nil {
			item.Error = r.Err.Error()
		}
		for _, m := range r.Moved {
			out.Reclaimed += m.Size
		}
		out.Items = append(out.Items, item)
	}
	sort.SliceStable(out.Projects, func(i, j int) bool { return out.Projects[i] < out.Projects[j] })
	switch {
	case dry:
		out.Note = "dry run: gates ran but nothing was moved"
	case out.Reclaimed == 0:
		out.Note = "nothing was moved; check per-item errors (running process, permission, identity drift)"
	}
	return out
}
