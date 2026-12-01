// Package refcheck answers one narrow question: is a candidate path actually
// referenced by live project code/config, or does it only appear in history?
//
// It is deliberately conservative. Only a small set of Kinds is checked
// (worktree / snapshot / version / skill / session); caches and logs are
// skipped so ordinary scans stay fast. Results are evidence, not a verdict:
// a Consumer hit blocks deletion, everything else leaves the existing safety
// gates in charge. Work is bounded per item and globally; on timeout the item
// is reported as Unknown (never silently approved or denied).
package refcheck

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// Verdict classifies how a path is referenced.
type Verdict string

const (
	None       Verdict = "none"
	Historical Verdict = "historical"
	Consumer   Verdict = "consumer"
	Unknown    Verdict = "unknown" // check did not finish within budget
)

// Evidence is one file:line match (at most 3 per item).
type Evidence struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Kind string `json:"kind"` // "consumer" | "historical"
}

// Result is the outcome for one candidate.
type Result struct {
	Verdict   Verdict    `json:"verdict"`
	Evidence  []Evidence `json:"evidence,omitempty"`
	Truncated bool       `json:"truncated,omitempty"`
}

// Checker performs bounded reference checks. Safe for concurrent use; the
// global budget is shared across all checks in one run.
type Checker struct {
	roots      []string
	perItem    time.Duration
	global     time.Duration
	mu         sync.Mutex
	deadline   time.Time
	started    bool
	historical *regexp.Regexp
}

// New builds a Checker. roots are the directories to search (typically the
// active project). Empty roots disables checking (everything returns None).
func New(roots []string, perItemMs, globalMs int) *Checker {
	if perItemMs <= 0 {
		perItemMs = 200
	}
	if globalMs <= 0 {
		globalMs = 2000
	}
	return &Checker{
		roots:      roots,
		perItem:    time.Duration(perItemMs) * time.Millisecond,
		global:     time.Duration(globalMs) * time.Millisecond,
		historical: regexp.MustCompile(`(?i)(\.jsonl$|\.log$|\.ndjson$|history)`),
	}
}

// Applicable reports whether this Kind is worth checking. Caches, logs and
// model weights never run a reference scan.
func Applicable(k rule.Kind) bool {
	switch k {
	case rule.KindWorktree, rule.KindSnapshot, rule.KindVersion, rule.KindSession:
		return true
	default:
		return false
	}
}

// Check looks for references to any of paths inside the configured roots.
func (c *Checker) Check(ctx context.Context, k rule.Kind, paths []string) Result {
	if !Applicable(k) || len(c.roots) == 0 || len(paths) == 0 {
		return Result{Verdict: None}
	}
	c.mu.Lock()
	if !c.started {
		c.deadline = time.Now().Add(c.global)
		c.started = true
	}
	deadline := c.deadline
	c.mu.Unlock()

	if time.Now().After(deadline) {
		return Result{Verdict: Unknown}
	}
	ctx, cancel := context.WithTimeout(ctx, c.perItem)
	defer cancel()
	if d, ok := ctx.Deadline(); ok && d.After(deadline) {
		var cancel2 context.CancelFunc
		ctx, cancel2 = context.WithDeadline(ctx, deadline)
		defer cancel2()
	}

	needles := make([]string, 0, len(paths))
	for _, p := range paths {
		base := filepath.Base(filepath.Clean(p))
		if len(base) >= 4 {
			needles = append(needles, base)
		}
	}
	if len(needles) == 0 {
		return Result{Verdict: None}
	}

	result := Result{Verdict: None}
	for _, root := range c.roots {
		if ctx.Err() != nil {
			return Result{Verdict: Unknown, Evidence: result.Evidence, Truncated: true}
		}
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || d.IsDir() {
				return nil
			}
			// Skip binary-ish / huge files by extension.
			switch strings.ToLower(filepath.Ext(path)) {
			case ".png", ".jpg", ".jpeg", ".gif", ".pdf", ".zip", ".gz", ".gguf", ".safetensors":
				return nil
			}
			hist := c.historical.MatchString(filepath.Base(path))
			f, err := os.Open(path)
			if err != nil {
				return nil
			}
			defer f.Close()
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
			line := 0
			for sc.Scan() {
				line++
				text := sc.Text()
				for _, n := range needles {
					if !strings.Contains(text, n) {
						continue
					}
					kind := "consumer"
					if hist {
						kind = "historical"
					}
					if kind == "consumer" {
						result.Verdict = Consumer
					} else if result.Verdict == None {
						result.Verdict = Historical
					}
					if len(result.Evidence) < 3 {
						result.Evidence = append(result.Evidence, Evidence{File: path, Line: line, Kind: kind})
					} else {
						result.Truncated = true
					}
					break
				}
			}
			return nil
		})
		if ctx.Err() != nil {
			return Result{Verdict: Unknown, Evidence: result.Evidence, Truncated: true}
		}
	}
	return result
}
