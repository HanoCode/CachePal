// Package archive implements session archival deletion (design-baseline §6).
//
// Archiving is a COPY action, not a deletion: an eligible transcript is gzip-
// compressed into a cold directory (histories_archived/YYYYMM/) before the
// original is removed. The original's removal still goes through the single
// deletion pipeline (policy → clean → trash → identity → undo) — this package
// never deletes. Callers archive first, then hand the originals to clean.
//
// The archive root must be deny-listed so a later scan never treats it as
// "unknown occupancy" and cleans it away. See rules/_shared.toml.
package archive

import (
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Retention is the parameterised retention policy. A session is archived when
// it is older than MaxAgeDays, inactive longer than MaxInactivityDays, or an
// agent holds more than MaxSessionsPerAgent sessions (oldest first).
//
// Defaults are conservative (30 / 7 / 10) per design-baseline §6.
type Retention struct {
	MaxAgeDays          int `json:"maxAgeDays"`
	MaxInactivityDays   int `json:"maxInactivityDays"`
	MaxSessionsPerAgent int `json:"maxSessionsPerAgent"`
}

// DefaultRetention returns the conservative built-in policy.
func DefaultRetention() Retention {
	return Retention{MaxAgeDays: 30, MaxInactivityDays: 7, MaxSessionsPerAgent: 10}
}

// PerAgent overrides retention for a named agent (e.g. Codex 14 days,
// Claude 30 days — design-baseline §7.3 / P1-1b). A missing key falls back
// to the global policy.
type PerAgent map[string]Retention

// DefaultPerAgent returns the built-in per-agent windows.
func DefaultPerAgent() PerAgent {
	return PerAgent{
		"codex":  {MaxAgeDays: 14, MaxInactivityDays: 7, MaxSessionsPerAgent: 10},
		"claude": {MaxAgeDays: 30, MaxInactivityDays: 7, MaxSessionsPerAgent: 10},
	}
}

// Session is a transcript candidate. Now-relative fields are resolved by the
// caller so Select stays a pure function.
// Session is a transcript candidate. Two independent time signals keep both
// retention thresholds meaningful:
//   - CreatedAt: when the session began — drives MaxAgeDays.
//   - ModTime:   last activity — drives MaxInactivityDays.
//
// CreatedAt falls back to ModTime when unknown.
type Session struct {
	Path      string
	Agent     string
	CreatedAt time.Time
	ModTime   time.Time
	Size      int64
}

func (s Session) created() time.Time {
	if s.CreatedAt.IsZero() {
		return s.ModTime
	}
	return s.CreatedAt
}

// EffectivePolicy resolves the policy for an agent: per-agent override first,
// then the global fallback.
func (pa PerAgent) EffectivePolicy(agent string, fallback Retention) Retention {
	if p, ok := pa[agent]; ok {
		return p
	}
	return fallback
}

// Decision is the outcome for one session.
type Decision struct {
	Session Session
	Archive bool
	Reason  string
}

// Select decides which sessions to archive. A session is archived when it is
// BOTH older than MaxAgeDays AND inactive beyond MaxInactivityDays (AND, not OR
// — otherwise the shorter inactivity window would make the 30-day age window
// meaningless), OR it is among the oldest excess beyond MaxSessionsPerAgent.
//
// A session newer than the recency guard (24h) is NEVER archived — the user may
// still be working in it (safety invariant, mirrors safety.Recency).
func Select(sessions []Session, global Retention, perAgent PerAgent, now time.Time) []Decision {
	out := make([]Decision, 0, len(sessions))

	// Group by agent for the count-based rule.
	byAgent := make(map[string][]int)
	for i, s := range sessions {
		byAgent[s.Agent] = append(byAgent[s.Agent], i)
	}

	// Mark count-based excess: oldest first by ModTime.
	excess := make(map[int]bool)
	for agent, idxs := range byAgent {
		p := perAgent.EffectivePolicy(agent, global)
		if p.MaxSessionsPerAgent <= 0 || len(idxs) <= p.MaxSessionsPerAgent {
			continue
		}
		sort.Slice(idxs, func(a, b int) bool {
			ca, cb := sessions[idxs[a]].created(), sessions[idxs[b]].created()
			if ca.Equal(cb) {
				return sessions[idxs[a]].Path < sessions[idxs[b]].Path
			}
			return ca.Before(cb)
		})
		// Archive len(idxs) - Max oldest sessions.
		for _, i := range idxs[:len(idxs)-p.MaxSessionsPerAgent] {
			excess[i] = true
		}
	}

	for i, s := range sessions {
		d := Decision{Session: s}
		p := perAgent.EffectivePolicy(s.Agent, global)

		// Recency guard: never archive a session touched in the last 24h.
		inactive := now.Sub(s.ModTime)
		if inactive < 24*time.Hour {
			d.Reason = "active within 24h; kept"
			out = append(out, d)
			continue
		}

		age := now.Sub(s.created())
		ageOver := p.MaxAgeDays <= 0 || age > time.Duration(p.MaxAgeDays)*24*time.Hour
		inactiveOver := p.MaxInactivityDays <= 0 || inactive > time.Duration(p.MaxInactivityDays)*24*time.Hour
		switch {
		case ageOver && inactiveOver:
			d.Archive, d.Reason = true, fmt.Sprintf("older than %dd and inactive beyond %dd", p.MaxAgeDays, p.MaxInactivityDays)
		case excess[i]:
			d.Archive, d.Reason = true, fmt.Sprintf("exceeds %d sessions per %s", p.MaxSessionsPerAgent, s.Agent)
		default:
			d.Reason = "within retention"
		}
		out = append(out, d)
	}
	return out
}

// Discover resolves rule path patterns (with a single `**` segment, e.g.
// `~/.claude/projects/**/*.jsonl`) into concrete session files. Unreadable
// subtrees are skipped. home is injected for testability.
func Discover(patterns []string, agent, home string) []Session {
	var out []Session
	seen := make(map[string]bool)
	for _, pat := range patterns {
		expanded := pat
		if strings.HasPrefix(expanded, "~/") {
			expanded = filepath.Join(home, expanded[2:])
		}
		var matches []string
		if idx := strings.Index(expanded, "**"); idx >= 0 {
			base := strings.TrimSuffix(expanded[:idx], string(filepath.Separator))
			rest := strings.TrimPrefix(expanded[idx+2:], string(filepath.Separator))
			namePat := rest
			if i := strings.LastIndex(rest, string(filepath.Separator)); i >= 0 {
				namePat = rest[i+1:]
			}
			_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				if ok, _ := filepath.Match(namePat, d.Name()); ok && !seen[p] {
					seen[p] = true
					matches = append(matches, p)
				}
				return nil
			})
		} else {
			m, _ := filepath.Glob(expanded)
			for _, p := range m {
				if !seen[p] {
					seen[p] = true
					matches = append(matches, p)
				}
			}
		}
		for _, p := range matches {
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() {
				continue
			}
			out = append(out, Session{
				Path:    p,
				Agent:   agent,
				ModTime: fi.ModTime(),
				Size:    fi.Size(),
			})
		}
	}
	return out
}

// ArchivePath returns the cold-directory destination for a session, keyed by
// year-month so archives are easy to browse and prune manually.
// root is the archive root (e.g. ~/.cachepal/histories_archived).
func ArchivePath(root, agent string, modTime time.Time, srcPath string) string {
	base := filepath.Base(srcPath)
	name := base + ".gz"
	return filepath.Join(root, modTime.Format("200601"), agent, name)
}

// Archive gzip-compresses src into dst and returns the number of bytes written.
// It refuses to overwrite an existing archive (idempotence: re-running must not
// silently replace a verified copy). The original is left untouched.
func Archive(src, dst string) (int64, error) {
	fi, err := os.Stat(src)
	if err != nil {
		return 0, fmt.Errorf("stat source: %w", err)
	}
	if fi.IsDir() {
		return 0, fmt.Errorf("source %q is a directory, not a transcript file", src)
	}
	if _, err := os.Lstat(dst); err == nil {
		return 0, fmt.Errorf("archive already exists: %s", dst)
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, fmt.Errorf("create archive dir: %w", err)
	}

	in, err := os.Open(src)
	if err != nil {
		return 0, fmt.Errorf("open source: %w", err)
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, fmt.Errorf("create temp archive: %w", err)
	}
	gz := gzip.NewWriter(out)
	n, err := io.Copy(gz, in)
	if err != nil {
		gz.Close()
		out.Close()
		os.Remove(tmp)
		return 0, fmt.Errorf("compress: %w", err)
	}
	if err := gz.Close(); err != nil {
		out.Close()
		os.Remove(tmp)
		return 0, fmt.Errorf("close gzip: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return 0, fmt.Errorf("close archive: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return 0, fmt.Errorf("publish archive: %w", err)
	}
	return n, nil
}

// Verify decompresses the archive fully to /dev/null-equivalent and confirms
// it is readable. Used before the caller removes the original.
func Verify(archivePath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()
	_, err = io.Copy(io.Discard, gz)
	if err != nil {
		return fmt.Errorf("read gzip payload: %w", err)
	}
	return gz.Close()
}
