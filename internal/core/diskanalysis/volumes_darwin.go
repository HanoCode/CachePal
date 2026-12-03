//go:build darwin

package diskanalysis

import (
	"context"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/executil"
)

// listVolumes 通过 df -kl 枚举本地卷。macOS 上 / 和 /System/Volumes/* 的
// 数据卷同属一个 APFS 容器，df 已按挂载点去重展示。
func listVolumes() []Volume {
	out, err := executil.Run(context.Background(), 5*time.Second, "df", "-klP")
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	vols := []Volume{}
	for _, line := range strings.Split(string(out), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 9 {
			continue
		}
		// 挂载点可能含空格：df -P 输出前 5 列固定，其余都是挂载点。
		mount := strings.Join(fields[5:], " ")
		if mount == "" || seen[mount] {
			continue
		}
		seen[mount] = true
		total, err1 := strconv.ParseUint(fields[1], 10, 64)
		used, err2 := strconv.ParseUint(fields[2], 10, 64)
		avail, err3 := strconv.ParseUint(fields[3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		vols = append(vols, Volume{
			Name:           volumeName(mount),
			MountPoint:     mount,
			TotalBytes:     total * 1024,
			UsedBytes:      used * 1024,
			AvailableBytes: avail * 1024,
		})
	}
	sort.Slice(vols, func(i, j int) bool { return vols[i].MountPoint < vols[j].MountPoint })
	return vols
}

// volumeName 取挂载点的可读名称：/Volumes/X → X；根卷返回 "/"，
// 由前端按平台渲染友好名（如 Macintosh HD），后端只发稳定标识。
func volumeName(mount string) string {
	if mount == "/" {
		return "/"
	}
	return filepath.Base(mount)
}
