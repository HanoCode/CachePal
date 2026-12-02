package rule

import "slices"

// cloneRegistry 隔离所有可变字段，避免过滤、合并或编辑污染共享解析缓存。
func cloneRegistry(src *Registry) *Registry {
	if src == nil {
		return nil
	}
	dst := *src
	dst.Rules = slices.Clone(src.Rules)
	for i := range dst.Rules {
		r := &dst.Rules[i]
		r.Platforms = slices.Clone(r.Platforms)
		r.Apps = slices.Clone(r.Apps)
		r.Paths = slices.Clone(r.Paths)
		r.Exclude = slices.Clone(r.Exclude)
		r.Command = slices.Clone(r.Command)
		r.Guide = slices.Clone(r.Guide)
		r.CohortWith = slices.Clone(r.CohortWith)
		r.DiscoverRoots = slices.Clone(r.DiscoverRoots)
		if r.DefaultSelectedOverride != nil {
			v := *r.DefaultSelectedOverride
			r.DefaultSelectedOverride = &v
		}
	}
	dst.Protected = slices.Clone(src.Protected)
	dst.ProtectedPaths = slices.Clone(src.ProtectedPaths)
	dst.Generic = slices.Clone(src.Generic)
	dst.LargeScan.DirRoots = slices.Clone(src.LargeScan.DirRoots)
	dst.LargeScan.ExcludeUnder = slices.Clone(src.LargeScan.ExcludeUnder)
	return &dst
}
