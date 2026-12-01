//go:build !darwin && !windows

package diskusage

import (
	"golang.org/x/sys/unix"
)

// probe 在 Linux 等 Unix 上只给出 st_blocks 口径；Btrfs/XFS reflink 无稳定的
// 用户态共享块查询接口（FIEMAP 只给 SHARED 标志，代价高），因此 CloneKnown=false。
func probe(path string) (FileUsage, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return FileUsage{}, err
	}
	u := FileUsage{
		Path: path, LogicalBytes: st.Size, AllocatedBytes: st.Blocks * 512,
		HardLinks: uint64(st.Nlink), Dev: uint64(st.Dev), Inode: st.Ino,
	}
	u.fill()
	return u, nil
}

func volume(path string) (VolumeInfo, error) {
	var sf unix.Statfs_t
	if err := unix.Statfs(path, &sf); err != nil {
		return VolumeInfo{}, err
	}
	return VolumeInfo{FSType: "unix", APFS: false, CloneAware: false}, nil
}
