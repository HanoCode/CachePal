//go:build darwin

package diskusage

import (
	"encoding/binary"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// <sys/attr.h> 常量。x/sys/unix 未导出 ATTR_CMNEXT_*，此处按头文件抄录。
const (
	attrBitMapCount       = 5
	attrCmnReturnedAttrs  = 0x80000000
	attrCmnextPrivateSize = 0x00000008
	attrCmnextCloneID     = 0x00000100
	attrCmnextExtFlags    = 0x00000200
	attrCmnextCloneRefcnt = 0x00001000

	fsoptNoFollow        = 0x00000001
	fsoptPackInvalAttrs  = 0x00000008
	fsoptAttrCmnExtended = 0x00000020

	efMayShareBlocks  = 0x00000001
	efSharesAllBlocks = 0x00000040
)

type attrList struct {
	bitmapCount, reserved                   uint16
	common, volume, directory, file, cmnExt uint32
}

// 返回缓冲布局（按属性位升序打包）：
// u32 length | attribute_set_t(5×u32) | off_t privatesize | u64 cloneid | u64 extflags | u32 refcnt
const replyLen = 4 + 20 + 8 + 8 + 8 + 4

func probe(path string) (FileUsage, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return FileUsage{}, err
	}
	u := FileUsage{
		Path: path, LogicalBytes: st.Size, AllocatedBytes: st.Blocks * 512,
		HardLinks: uint64(st.Nlink), Dev: uint64(st.Dev), Inode: st.Ino,
	}
	if st.Mode&unix.S_IFMT == unix.S_IFREG {
		cloneAttrs(path, &u)
	}
	u.fill()
	return u, nil
}

// cloneAttrs 用 getattrlist 读取克隆信息。非 APFS 卷或内核不返回相应位时
// 保持 CloneKnown=false（降级，不报错）。
func cloneAttrs(path string, u *FileUsage) {
	p, err := unix.BytePtrFromString(path)
	if err != nil {
		return
	}
	al := attrList{
		bitmapCount: attrBitMapCount,
		common:      attrCmnReturnedAttrs,
		cmnExt:      attrCmnextPrivateSize | attrCmnextCloneID | attrCmnextExtFlags | attrCmnextCloneRefcnt,
	}
	var buf [64]byte
	_, _, errno := unix.Syscall6(unix.SYS_GETATTRLIST,
		uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&al)),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		fsoptNoFollow|fsoptPackInvalAttrs|fsoptAttrCmnExtended, 0)
	if errno != 0 {
		return
	}
	le := binary.LittleEndian
	if le.Uint32(buf[0:]) < replyLen {
		return
	}
	// attribute_set_t 第 5 个字（偏移 4+16）是 forkattr/cmnext 位。
	returned := le.Uint32(buf[20:])
	want := uint32(attrCmnextPrivateSize | attrCmnextCloneID | attrCmnextExtFlags | attrCmnextCloneRefcnt)
	if returned&want != want {
		return
	}
	u.PrivateBytes = int64(le.Uint64(buf[24:]))
	u.CloneID = le.Uint64(buf[32:])
	flags := le.Uint64(buf[40:])
	u.CloneRefs = le.Uint32(buf[48:])
	u.MayShare = flags&efMayShareBlocks != 0
	u.SharesAll = flags&efSharesAllBlocks != 0
	u.CloneKnown = true
}

func volume(path string) (VolumeInfo, error) {
	var sf unix.Statfs_t
	if err := unix.Statfs(path, &sf); err != nil {
		return VolumeInfo{}, err
	}
	name := strings.TrimRight(string(sf.Fstypename[:]), "\x00")
	return VolumeInfo{FSType: name, APFS: name == "apfs", CloneAware: name == "apfs"}, nil
}
