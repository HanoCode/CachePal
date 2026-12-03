//go:build darwin

package diskanalysis

import (
	"github.com/HanoCode/CachePal/internal/core/openpath"
)

func reveal(path string) string {
	if err := openpath.Open(path, openpath.Reveal); err != nil {
		return "无法在访达中显示: " + err.Error()
	}
	return ""
}
