package scan

// Candidate is one cleanable item produced by the scanner.
type Candidate struct {
	// RuleID is the rule that produced this candidate.
	RuleID string
	// Name is the human-readable rule name.
	Name string
	// Tier is the risk level: primary, optional, or keep.
	Tier string
	// Paths are the concrete paths measured for this candidate.
	Paths []string
	// SizeBytes is the total measured size across Paths.
	SizeBytes int64
	// ItemCount is the number of files/dirs measured.
	ItemCount int
	// Regenerable indicates whether the data can be recreated.
	Regenerable bool
	// Impact is the human-readable explanation shown in the UI.
	Impact string
	// Selected is the default checkbox state. Only primary-tier safe
	// items default to true.
	Selected bool
	// HookName is the optional name of a clean.Hook registered for this
	// rule (e.g. "npm"). Empty for rules that need no custom logic. The
	// scanner copies it from the rule so the executor can invoke the hook
	// by name without re-loading the rule registry.
	HookName string
}

// Plan is the full scan result: candidates grouped for UI display.
type Plan struct {
	Candidates []Candidate
	// TotalBytes is the sum of selected candidates.
	TotalBytes int64
	// TotalSelected is the count of selected candidates.
	TotalSelected int
}

// NewPlan derives totals from a candidate list.
func NewPlan(candidates []Candidate) *Plan {
	p := &Plan{Candidates: candidates}
	for _, c := range candidates {
		if c.Selected {
			p.TotalBytes += c.SizeBytes
			p.TotalSelected++
		}
	}
	return p
}
