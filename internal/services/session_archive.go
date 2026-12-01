package services

import (
	"os"
	"path/filepath"
	"time"

	"github.com/HanoCode/CachePal/internal/core/archive"
	"github.com/HanoCode/CachePal/internal/core/rule"
)

// ArchiveDecisionDTO is one session's retention verdict, shown in the UI.
type ArchiveDecisionDTO struct {
	Path      string `json:"path"`
	Agent     string `json:"agent"`
	SizeBytes int64  `json:"sizeBytes"`
	ModTime   string `json:"modTime"`
	Archive   bool   `json:"archive"`
	Reason    string `json:"reason"`
}

// ArchivePreviewDTO is the read-only preview of what would be archived.
type ArchivePreviewDTO struct {
	Enabled     bool                 `json:"enabled"`
	ColdRoot    string               `json:"coldRoot"`
	Retention   archive.Retention    `json:"retention"`
	PerAgent    map[string]int       `json:"perAgent"`
	Decisions   []ArchiveDecisionDTO `json:"decisions"`
	ArchivedCnt int                  `json:"archivedCount"`
}

// ArchiveResultDTO reports a single ArchiveSessions run.
type ArchiveResultDTO struct {
	Archived []string `json:"archived"`
	Skipped  []string `json:"skipped"`
	Errors   []string `json:"errors"`
}

// archiveColdRoot returns the cold-storage root. It MUST stay at
// ~/.cachepal/histories_archived so it matches the global deny-list in
// rules/_shared.toml on every platform (UserConfigDir differs per OS and would
// leave the archive unprotected on macOS/Windows).
func archiveColdRoot() string {
	if home := homeDir(); home != "" {
		return filepath.Join(home, ".cachepal", "histories_archived")
	}
	return ""
}

// archiveRetention builds the effective policy from settings. Per-agent map
// values (from P1-1b) are expanded into archive.PerAgent overrides.
func archiveRetention(st *Settings) (archive.Retention, archive.PerAgent) {
	if st == nil {
		return archive.DefaultRetention(), archive.DefaultPerAgent()
	}
	g := archive.Retention{
		MaxAgeDays:          st.SessionArchiveMaxAge,
		MaxInactivityDays:   st.SessionArchiveInactive,
		MaxSessionsPerAgent: st.SessionArchiveMaxCount,
	}
	if g.MaxAgeDays <= 0 && g.MaxInactivityDays <= 0 && g.MaxSessionsPerAgent <= 0 {
		g = archive.DefaultRetention()
	}
	pa := archive.PerAgent{}
	if len(st.SessionArchivePerAgent) > 0 {
		for agent, days := range st.SessionArchivePerAgent {
			pa[agent] = archive.Retention{
				MaxAgeDays:          days,
				MaxInactivityDays:   g.MaxInactivityDays,
				MaxSessionsPerAgent: g.MaxSessionsPerAgent,
			}
		}
	} else {
		pa = archive.DefaultPerAgent()
	}
	return g, pa
}

// ArchivePreview discovers session transcripts from the opt-in agent rules and
// returns which ones the retention policy would archive. Read-only: no files
// are touched. When the feature is disabled the decisions are still computed
// so the user can see what enabling it would do.
func (t *TaskService) ArchivePreview() ArchivePreviewDTO {
	st := t.settings()
	enabled := st != nil && st.SessionArchiveEnabled
	g, pa := archiveRetention(st)
	out := ArchivePreviewDTO{
		Enabled:   enabled,
		ColdRoot:  archiveColdRoot(),
		Retention: g,
		PerAgent:  map[string]int{},
		Decisions: []ArchiveDecisionDTO{},
	}
	for agent, days := range pa {
		out.PerAgent[agent] = days.MaxAgeDays
	}

	reg, err := t.loadRegistry()
	if err != nil {
		return out
	}
	home := homeDir()
	for _, r := range reg.Rules {
		if r.Kind != rule.KindSession || r.ID == "agent-claude-session-env" {
			continue // environment snapshots are not transcripts
		}
		sessions := archive.Discover(r.Paths, r.Vendor, home)
		for _, d := range archive.Select(sessions, g, pa, time.Now()) {
			out.Decisions = append(out.Decisions, ArchiveDecisionDTO{
				Path:      d.Session.Path,
				Agent:     d.Session.Agent,
				SizeBytes: d.Session.Size,
				ModTime:   d.Session.ModTime.Format(time.RFC3339),
				Archive:   d.Archive,
				Reason:    d.Reason,
			})
			if d.Archive {
				out.ArchivedCnt++
			}
		}
	}
	return out
}

// ArchiveSessions compresses the given transcript paths into the cold directory
// and verifies each archive before returning success. It NEVER deletes or
// overwrites the originals — callers must route originals through Clean so the
// trash/undo invariants hold. Existing archives are skipped (idempotent).
func (t *TaskService) ArchiveSessions(paths []string) ArchiveResultDTO {
	res := ArchiveResultDTO{Archived: []string{}, Skipped: []string{}, Errors: []string{}}
	st := t.settings()
	if st == nil || !st.SessionArchiveEnabled {
		res.Errors = append(res.Errors, "session archive is disabled in settings")
		return res
	}
	root := archiveColdRoot()
	if root == "" {
		res.Errors = append(res.Errors, "archive root unavailable")
		return res
	}
	g, pa := archiveRetention(st)

	for _, p := range paths {
		// Re-derive agent from path so per-agent policy is respected even if the
		// caller passes an arbitrary path.
		agent := agentFromPath(p)
		fi, err := os.Stat(p)
		if err != nil {
			res.Errors = append(res.Errors, p+": "+err.Error())
			continue
		}
		sess := archive.Session{Path: p, Agent: agent, ModTime: fi.ModTime(), Size: fi.Size()}
		dec := archive.Select([]archive.Session{sess}, g, pa, time.Now())
		if len(dec) == 0 || !dec[0].Archive {
			reason := "not eligible"
			if len(dec) > 0 {
				reason = dec[0].Reason
			}
			res.Skipped = append(res.Skipped, p+" ("+reason+")")
			continue
		}
		dst := archive.ArchivePath(root, agent, sess.ModTime, p)
		if _, err := os.Stat(dst); err == nil {
			res.Skipped = append(res.Skipped, p+" (already archived)")
			continue
		}
		if _, err := archive.Archive(p, dst); err != nil {
			res.Errors = append(res.Errors, p+": "+err.Error())
			continue
		}
		if err := archive.Verify(dst); err != nil {
			res.Errors = append(res.Errors, dst+": verify failed: "+err.Error())
			continue
		}
		res.Archived = append(res.Archived, dst)
	}
	return res
}

// agentFromPath maps a transcript path to its agent name for per-agent policy.
func agentFromPath(path string) string {
	switch {
	case filepath.IsAbs(path) && containsDir(path, ".claude"):
		return "claude"
	case filepath.IsAbs(path) && containsDir(path, ".codex"):
		return "codex"
	default:
		return "unknown"
	}
}

func containsDir(path, dir string) bool {
	for p := filepath.Dir(path); p != "/" && p != "."; p = filepath.Dir(p) {
		if filepath.Base(p) == dir {
			return true
		}
	}
	return false
}
