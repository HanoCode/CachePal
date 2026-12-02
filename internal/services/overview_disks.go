package services

import (
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HanoCode/CachePal/internal/core/diskanalysis"
)

// OverviewDiskDTO 是概览页磁盘下拉的一项。与 DiskAnalysisService.Volumes
// 不同，它不受 sysmaintDisk 开关约束：概览是只读系统监控，始终可用。
type OverviewDiskDTO struct {
	Name           string `json:"name"`
	MountPoint     string `json:"mountPoint"`
	TotalBytes     int64  `json:"totalBytes"`
	AvailableBytes int64  `json:"availableBytes"`
	UsedBytes      int64  `json:"usedBytes"`
	System         bool   `json:"system"`
}

const overviewDisksTTL = 30 * time.Second

var (
	overviewDisksMu    sync.Mutex
	overviewDisksAt    time.Time
	overviewDisksCache []OverviewDiskDTO
)

// overviewDisks 返回可展示的卷列表。df/挂载表读取带 30 秒缓存，避免概览
// 每 5 秒刷新反复 fork 外部命令。
func overviewDisks() []OverviewDiskDTO {
	overviewDisksMu.Lock()
	defer overviewDisksMu.Unlock()
	if !overviewDisksAt.IsZero() && time.Since(overviewDisksAt) < overviewDisksTTL {
		return overviewDisksCache
	}
	disks := buildOverviewDisks(diskanalysis.Volumes(), overviewSystemMount(), diskLabel())
	overviewDisksCache = disks
	overviewDisksAt = time.Now()
	return disks
}

func buildOverviewDisks(volumes []diskanalysis.Volume, systemMount, systemLabel string) []OverviewDiskDTO {
	out := make([]OverviewDiskDTO, 0, len(volumes))
	for _, v := range volumes {
		if !overviewSelectableMount(v.MountPoint) {
			continue
		}
		isSystem := strings.EqualFold(v.MountPoint, systemMount)
		name := v.Name
		if isSystem {
			name = systemLabel
		} else if name == "" || name == "/" {
			name = v.MountPoint
		}
		out = append(out, OverviewDiskDTO{
			Name:           name,
			MountPoint:     v.MountPoint,
			TotalBytes:     int64(v.TotalBytes),
			AvailableBytes: int64(v.AvailableBytes),
			UsedBytes:      int64(v.UsedBytes),
			System:         isSystem,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].System != out[j].System {
			return out[i].System
		}
		return out[i].MountPoint < out[j].MountPoint
	})
	return out
}

// overviewSelectableMount 排除系统卷下的私有挂载与设备伪挂载，
// 与扫描页的范围选择保持同一口径。
func overviewSelectableMount(mount string) bool {
	if mount == "" || mount == "/dev" || strings.HasPrefix(mount, "/dev/") {
		return false
	}
	if mount == "/System" || strings.HasPrefix(mount, "/System/") {
		return false
	}
	return true
}

func overviewSystemMount() string {
	if runtime.GOOS == "windows" {
		drive := os.Getenv("SystemDrive")
		if drive == "" {
			drive = "C:"
		}
		return drive + `\`
	}
	return "/"
}
