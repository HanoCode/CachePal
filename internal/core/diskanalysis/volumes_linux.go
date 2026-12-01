//go:build linux

package diskanalysis

import (
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// listVolumes 读 /proc/self/mounts 枚举真实文件系统挂载点，过滤伪文件
// 系统（proc/sysfs/tmpfs 等）与绑定挂载。容量用 statfs 实时查询。
func listVolumes() []Volume {
	raw, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil
	}
	pseudo := map[string]bool{
		"proc": true, "sysfs": true, "tmpfs": true, "devtmpfs": true,
		"devpts": true, "securityfs": true, "cgroup": true, "cgroup2": true,
		"pstore": true, "bpf": true, "debugfs": true, "tracefs": true,
		"configfs": true, "fusectl": true, "mqueue": true, "hugetlbfs": true,
		"ramfs": true, "squashfs": true, "overlay": true, "nsfs": true,
		"autofs": true, "binfmt_misc": true, "efivarfs": true,
	}
	seen := map[string]bool{}
	vols := []Volume{}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		mount := unescapeMount(fields[1])
		fstype := fields[2]
		if pseudo[fstype] || seen[mount] || !strings.HasPrefix(mount, "/") {
			continue
		}
		seen[mount] = true
		var st syscall.Statfs_t
		if err := syscall.Statfs(mount, &st); err != nil {
			continue
		}
		total := uint64(st.Blocks) * uint64(st.Bsize)
		free := uint64(st.Bavail) * uint64(st.Bsize)
		if total == 0 {
			continue
		}
		used := total - uint64(st.Bfree)*uint64(st.Bsize)
		vols = append(vols, Volume{
			Name:           volumeName(mount),
			MountPoint:     mount,
			TotalBytes:     total,
			UsedBytes:      used,
			AvailableBytes: free,
		})
	}
	sort.Slice(vols, func(i, j int) bool { return vols[i].MountPoint < vols[j].MountPoint })
	return vols
}

func volumeName(mount string) string {
	if mount == "/" {
		return "/"
	}
	return strings.TrimPrefix(mount, "/media/")
}

// unescapeMount 还原 /proc/mounts 里的八进制转义（\040 空格等）。
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
