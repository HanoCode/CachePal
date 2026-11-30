package rule

// Tier classifies the risk/recommendation level of a rule.
type Tier string

const (
	TierPrimary  Tier = "primary"  // safe, default-selected in UI
	TierOptional Tier = "optional" // needs explicit user decision
	TierKeep     Tier = "keep"     // never delete; shown for transparency
)

// DataType distinguishes what kind of data a rule targets. AI agent stores
// often mix session data (valuable) with cache/log (regenerable); keeping
// these separate prevents "session ≠ garbage" mistakes.
type DataType string

const (
	DataTypeSession DataType = "session"
	DataTypeCache   DataType = "cache"
	DataTypeLog     DataType = "log"
	DataTypeModel   DataType = "model"
	DataTypeGeneric DataType = "generic"
)

// PathMode controls how a path-based rule deletes its target.
type PathMode string

const (
	PathModeContents PathMode = "contents" // clear contents, keep the directory
	PathModeWhole    PathMode = "whole"    // remove the entire directory
	PathModeGlob     PathMode = "glob"     // match glob pattern under each path
)

// Rule is one declarative cleanup rule loaded from a TOML file.
//
// A rule is either path-based (Paths + Mode) or command-based (Command).
// Paths are always used for size measurement during scan, even when
// Command is set, so the UI can show real numbers before running a command.
type Rule struct {
	ID          string   `toml:"id"`
	Name        string   `toml:"name"`
	Tier        Tier     `toml:"tier"`
	Regenerable bool     `toml:"regenerable"`
	Platforms   []string `toml:"platforms"` // darwin | linux | windows; empty = all
	DataType    DataType `toml:"data_type"`
	Impact      string   `toml:"impact"`
	Apps        []string `toml:"apps"`
	MinMB       int      `toml:"min_mb"` // only recommend if size >= this

	// Path-based cleanup fields
	Mode    PathMode `toml:"mode"`
	Paths   []string `toml:"paths"`
	Exclude []string `toml:"exclude"`

	// Command-based cleanup fields; when set, cleanup runs this argv array
	// instead of file operations. No shell interpolation is performed.
	Command []string `toml:"command"`

	// Hook is an optional name linking this rule to a clean.Hook registered
	// in Go code (e.g. "npm"). This is the stable bridge between declarative
	// data and procedural logic: rules without a hook need no Go code, rules
	// that need a pre-check or post-run step declare the hook name here and
	// the engine invokes the registered hook by that name. Empty means no
	// custom logic. See internal/core/clean/hook.go.
	Hook string `toml:"hook"`
}

// AppliesToPlatform reports whether the rule applies on the given platform
// (values from runtime.GOOS: darwin, linux, windows).
func (r Rule) AppliesToPlatform(goos string) bool {
	if len(r.Platforms) == 0 {
		return true
	}
	for _, p := range r.Platforms {
		if p == goos {
			return true
		}
	}
	return false
}

// IsCommandBased reports whether cleanup should invoke a command.
func (r Rule) IsCommandBased() bool {
	return len(r.Command) > 0
}
