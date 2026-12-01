package services

import (
	"context"

	"github.com/HanoCode/CachePal/internal/core/extras"
	"github.com/HanoCode/CachePal/internal/core/sysmaint/uninstall"
)

// ResidueDTO is the frontend-facing leftover candidate. Selectable is always
// false here: the UI must never pre-select user-data leftovers.
type ResidueDTO struct {
	Path       string             `json:"path"`
	Bundle     string             `json:"bundle,omitempty"`
	BundleID   string             `json:"bundleId,omitempty"`
	Risk       extras.ResidueRisk `json:"risk"`
	Selectable bool               `json:"selectable"`
}

// ListResidues returns uninstalled-app leftovers when the feature is enabled.
// Read-only; removal must go through the standard Clean pipeline after the
// user explicitly opts in. Group Containers / LaunchAgents / LaunchDaemons are
// risk=audit and must stay unselected.
func (t *TaskService) ListResidues() []ResidueDTO {
	st := t.settings()
	if st == nil || !st.AppResidueEnabled {
		return []ResidueDTO{}
	}
	items := extras.AppResidues(context.Background(), homeDir())
	out := make([]ResidueDTO, 0, len(items))
	for _, r := range items {
		// 用户标记「始终忽略」的 bundle 不再出现在残留清单中。
		if uninstall.IsIgnoredOrphan(r.BundleID) {
			continue
		}
		out = append(out, ResidueDTO{
			Path: r.Path, Bundle: r.Bundle, BundleID: r.BundleID,
			Risk: r.Risk, Selectable: false,
		})
	}
	return out
}

// ResidueReinstallGuard reports whether any of the given residual paths now
// belongs to a reinstalled app. Call before any clean run on residues; abort
// when true.
func (t *TaskService) ResidueReinstallGuard(paths []string) bool {
	st := t.settings()
	if st == nil || !st.AppResidueEnabled {
		return false
	}
	items := extras.AppResidues(context.Background(), homeDir())
	return extras.ReinstallGuard(paths, items)
}
