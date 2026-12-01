package rule

// Registry is the full set of rules plus global safety and scan configuration.
type Registry struct {
	Version        int                `toml:"version"`
	Rules          []Rule             `toml:"rules"`
	Protected      []string           `toml:"protected"`       // paths never to delete (exact path match)
	ProtectedPaths []string           `toml:"protected_paths"` // paths never to delete (prefix/subdir match)
	Generic        []GenericCacheRoot `toml:"generic"`         // generic cache roots + size thresholds
	LargeScan      LargeScan          `toml:"large_scan"`
}

// GenericCacheRoot is a directory whose contents are all caches (e.g.
// ~/Library/Caches). Instead of listing every app, the scanner can treat
// everything under the root as a candidate when it exceeds MinMB.
type GenericCacheRoot struct {
	Root   string `toml:"root"`
	MinMB  int    `toml:"min_mb"`
	Risk   Risk   `toml:"risk"`
	Impact string `toml:"impact"`
	// Category 是该通用缓存根的归属大类（通常为 system）。
	Category string `toml:"category"`
}

// LargeScan configures the "large files/dirs" scanner, a separate concern
// from cache cleaning: it surfaces big files and dirs for user review.
type LargeScan struct {
	FileMinMB    int      `toml:"file_min_mb"`
	DirMinMB     int      `toml:"dir_min_mb"`
	DirRoots     []string `toml:"dir_roots"`
	DirDepth     int      `toml:"dir_depth"`
	ExcludeUnder []string `toml:"exclude_under"`
}

// FindRule returns the rule with the given ID, or nil.
func (r *Registry) FindRule(id string) *Rule {
	for i := range r.Rules {
		if r.Rules[i].ID == id {
			return &r.Rules[i]
		}
	}
	return nil
}
