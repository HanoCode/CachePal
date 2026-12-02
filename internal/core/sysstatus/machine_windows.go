//go:build windows

package sysstatus

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows 网卡类型常量（netioapi.h 的 IFTYPE）。
const (
	ifTypeEthernet  = 6
	ifTypeIEEE80211 = 71
	ifTypeTunnel    = 131
	ifTypeLoopback  = 24
	ifTypePPP       = 23
)

// windowsSampler 只跟踪默认路由所在网卡的累计字节数。
// 默认路由走 VPN / 隧道时统计该虚拟接口，避免和物理网卡重复计数。
type windowsSampler struct {
	prevIn, prevOut uint64
	prevAt          time.Time
	ifIndex         uint32
	ifKind          string
	ready           bool
}

func newWindowsMachineSampler() machineSampler { return &windowsSampler{} }

// Read 返回一次实时读数。Sampler 已按 2 秒节流调用本方法。
func (s *windowsSampler) Read(now time.Time) *MachineSample {
	m := newMachineSample()
	idx, ok := defaultInterfaceIndex()
	if !ok {
		return m
	}
	row, ok := interfaceRow(idx)
	if !ok {
		return m
	}
	// 接口被重建（索引复用）时丢弃上一轮计数，避免把旧接口的读数算到新接口上。
	if s.ready && s.ifIndex != idx {
		s.ready = false
	}
	elapsed := now.Sub(s.prevAt)
	if s.ready && elapsed > 0 {
		m.NetDown = byteRate(s.prevIn, row.InOctets, elapsed)
		m.NetUp = byteRate(s.prevOut, row.OutOctets, elapsed)
	}
	s.prevIn, s.prevOut, s.prevAt = row.InOctets, row.OutOctets, now
	s.ifIndex, s.ifKind, s.ready = idx, netKind(row.Type), true
	m.NetKind = s.ifKind
	return m
}

func (s *windowsSampler) Close() {}

// defaultInterfaceIndex 查询到 8.8.8.8 的默认路由接口索引。只查路由表，不发包。
func defaultInterfaceIndex() (uint32, bool) {
	// SockaddrInet4.Addr 为网络字节序，8.8.8.8 逐字节对称。
	sa := &windows.SockaddrInet4{Port: 0, Addr: [4]byte{8, 8, 8, 8}}
	var idx uint32
	if err := windows.GetBestInterfaceEx(sa, &idx); err != nil {
		return 0, false
	}
	return idx, true
}

// interfaceRow 从网卡表中找出指定索引的行。表由系统分配，读完必须 FreeMibTable。
func interfaceRow(idx uint32) (windows.MibIfRow2, bool) {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfTableNormal, &table); err != nil {
		return windows.MibIfRow2{}, false
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	if table == nil || table.NumEntries == 0 {
		return windows.MibIfRow2{}, false
	}
	for _, row := range unsafe.Slice(&table.Table[0], int(table.NumEntries)) {
		if row.InterfaceIndex == idx {
			return row, true
		}
	}
	return windows.MibIfRow2{}, false
}

// netKind 把 IFTYPE 映射为前端认识的接口类型；未知类型留空显示「—」。
func netKind(t uint32) string {
	switch t {
	case ifTypeEthernet:
		return "ethernet"
	case ifTypeIEEE80211:
		return "wifi"
	case ifTypeTunnel, ifTypePPP:
		return "tunnel"
	case ifTypeLoopback:
		return ""
	default:
		return ""
	}
}
