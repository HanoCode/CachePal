//go:build windows

package slim

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi32             = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW    = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW = advapi32.NewProc("RegQueryValueExW")
	procRegCloseKey      = advapi32.NewProc("RegCloseKeyW")
)

const (
	hkeyLocalMachineSlim = 0x80000002
	keyReadSlim          = 0x20019
)

// hiberfilPath 返回 hiberfil.sys 真实路径（跟随系统分区，系统盘不一定叫 C:）。
func hiberfilPath() string {
	dir := os.Getenv("SystemRoot")
	if dir == "" {
		dir = `C:\Windows`
	}
	return filepath.Join(dir, "hiberfil.sys")
}

// HibernationEnabled 经注册表检测休眠是否启用（快、编码无关，light-c 同款；
// 读不到注册表时回退看 hiberfil.sys 是否存在）。
func HibernationEnabled() bool {
	if v, ok := regDword(`SYSTEM\CurrentControlSet\Control\Power`, "HibernateEnabled"); ok {
		return v != 0
	}
	// 回退：hiberfil.sys 存在视为启用。
	_, err := os.Stat(hiberfilPath())
	return err == nil
}

// fileSize 返回文件大小；不存在或读取失败返回 0。
func fileSize(path string) int64 {
	fi, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// vhdxRoots 计算需要扫描虚拟磁盘的根目录（WSL2 / Docker / Hyper-V）。
// WSL 发行版的 ext4.vhdx 在 %LOCALAPPDATA%\Packages\<distro>\LocalState\
// （glob 展开）；Docker Desktop 的 WSL2 后端数据在 %LOCALAPPDATA%\Docker\wsl；
// Hyper-V 常规根为 ProgramData 虚拟磁盘目录与 Public\Documents\Hyper-V。
func vhdxRoots() []string {
	local := os.Getenv("LOCALAPPDATA")
	var roots []string
	if local != "" {
		if matches, err := filepath.Glob(filepath.Join(local, "Packages", "*", "LocalState")); err == nil {
			roots = append(roots, matches...)
		}
		docker := filepath.Join(local, "Docker", "wsl")
		if st, err := os.Stat(docker); err == nil && st.IsDir() {
			roots = append(roots, docker)
		}
	}
	admin := os.Getenv("ProgramData")
	if admin == "" {
		admin = `C:\ProgramData`
	}
	vhdDir := filepath.Join(admin, "Microsoft", "Windows", "Virtual Hard Disks")
	if st, err := os.Stat(vhdDir); err == nil && st.IsDir() {
		roots = append(roots, vhdDir)
	}
	public := os.Getenv("PUBLIC")
	if public == "" {
		public = `C:\Users\Public`
	}
	hv := filepath.Join(public, "Documents", "Hyper-V")
	if st, err := os.Stat(hv); err == nil && st.IsDir() {
		roots = append(roots, hv)
	}
	return roots
}

// Items 返回首屏瘦身条目。winsxs 条目 Analyzing=true 立即返回（DISM 后台跑，
// 结果经 StartWinSxSAnalyze 的回调/事件补推，不阻塞首屏）。
func Items() []Item {
	items := make([]Item, 0, 4)

	// 休眠文件。
	enabled := HibernationEnabled()
	hibSize := fileSize(hiberfilPath())
	items = append(items, Item{
		ID:          ItemHibernation,
		Name:        "休眠文件",
		Description: "Windows 休眠功能会创建与内存大小相当的 hiberfil.sys 文件",
		Warning:     "关闭休眠将导致快速启动功能失效，电脑无法进入休眠状态",
		SizeBytes:   hibSize,
		StatusText: map[bool]string{
			true:  "当前已启用休眠和快速启动相关能力",
			false: "当前已关闭休眠，hiberfil.sys 不再占用系统盘空间",
		}[enabled],
		Guide: map[bool]string{
			true:  "powercfg /h off",
			false: "powercfg /h on",
		}[enabled],
	})

	// 页面文件（只测量 + 指引，不迁移）。
	pagefile := filepath.Join(os.Getenv("SystemDrive")+"\\", "pagefile.sys")
	items = append(items, Item{
		ID:          ItemPagefile,
		Name:        "页面文件",
		Description: "虚拟内存页面文件（pagefile.sys）",
		Warning:     "调整虚拟内存需要在系统属性中操作，错误配置可能导致系统不稳定",
		SizeBytes:   fileSize(pagefile),
		StatusText:  "在「系统属性 → 高级 → 性能设置 → 虚拟内存」中调整",
		Guide:       "sysdm.cpl（打开系统属性）",
	})

	// WinSxS（异步分析）。
	analyzeMu.Lock()
	running := analyzeRunning
	cached := lastWinSxS
	analyzeMu.Unlock()
	item := Item{
		ID:          ItemWinSxS,
		Name:        "WinSxS 组件存储",
		Description: "Windows 组件存储，随更新累积增长；可清理被取代的旧组件",
		Warning:     "清理不可逆：被取代的旧组件删除后无法卸载对应更新",
		StatusText:  cached.StatusText,
		Guide:       "Dism.exe /online /Cleanup-Image /StartComponentCleanup（不带 /ResetBase）",
		Analyzing:   running,
	}
	if cached.OK && !cached.AnalyzedAt.IsZero() && time.Since(cached.AnalyzedAt) < 30*time.Minute {
		item.SizeBytes = cached.SizeBytes
	} else if !running && !analyzeCancelled {
		item.Analyzing = true // 缓存过期且无后台分析在跑：前端拿到 Analyzing=true 等事件
	}
	items = append(items, item)

	// WSL2 / Docker / Hyper-V 虚拟磁盘（发现 + 测量，只引导不执行）。
	disks := scanVHDs(vhdxRoots())
	var total int64
	for _, d := range disks {
		total += d.SizeBytes
	}
	wsl := Item{
		ID:          ItemWSL2VHDX,
		Name:        "WSL2 虚拟磁盘",
		Description: "WSL2 / Docker Desktop / Hyper-V 的 .vhdx 虚拟磁盘；虚拟盘只涨不缩，Linux 内删文件不释放宿主机空间",
		Warning:     "压缩不可逆但不动文件内容；必须先 wsl --shutdown，否则磁盘被占用压缩会失败",
		SizeBytes:   total,
		VHDs:        disks,
		Guide: func() string {
			if len(disks) == 0 {
				return ""
			}
			// sifty 文档警示的坑：必须先整体关停 WSL，否则盘被占用 DISM 失败。
			return "wsl --shutdown\nDism.exe /Online /Optimize-VHD:\"<vhdx 路径>\" /Mode:Full\n（对清单中每一块 vhdx 各执行一次，需管理员终端）"
		}(),
	}
	if wsl.Guide != "" {
		wsl.StatusText = fmt.Sprintf("发现 %d 块虚拟磁盘，合计 %s；压缩前先 wsl --shutdown（需管理员终端）", len(disks), humanBytes(total))
	} else {
		wsl.StatusText = "未发现虚拟磁盘（未安装 WSL2 / Docker / Hyper-V）"
	}
	items = append(items, wsl)
	return items
}

// humanBytes 极简人类可读尺寸（GB/MB 自适应），失败回退原始字节数。
func humanBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// StartWinSxSAnalyze 非阻塞触发 DISM 分析；完成后调用 onDone（供 services 层
// 转发为 Wails 事件）。已有分析在跑时直接返回 false（不重复触发）。
// DISM 本体由它自己后台执行——注意：这里执行的是**分析**命令（AnalyzeComponentStore，
// 只读分析），不是清理；清理命令永远只出现在 Guide 里由用户自己执行。
func StartWinSxSAnalyze(onDone func(WinSxSResult)) bool {
	ctx, cancel := context.WithCancel(context.Background())
	analyzeMu.Lock()
	if analyzeRunning {
		analyzeMu.Unlock()
		cancel()
		return false
	}
	analyzeRunning = true
	analyzeCancel = cancel
	analyzeCancelled = false // 显式重新分析：清除上次的取消标记
	analyzeMu.Unlock()

	go func() {
		defer func() {
			cancel()
			analyzeMu.Lock()
			analyzeRunning = false
			analyzeCancel = nil
			analyzeMu.Unlock()
		}()
		// 分析最长等待 10 分钟（DISM 可能很慢；防止永久占住）。
		done := make(chan WinSxSResult, 1)
		go func() {
			out, err := exec.CommandContext(ctx, "Dism.exe", "/Online", "/Cleanup-Image", "/AnalyzeComponentStore").CombinedOutput()
			res := WinSxSResult{AnalyzedAt: time.Now(), OK: err == nil}
			if err != nil {
				res.StatusText = "分析失败：" + firstLine(string(out))
			} else {
				res.StatusText, res.SizeBytes = parseAnalyzeOutput(string(out))
			}
			done <- res
		}()
		select {
		case res := <-done:
			if ctx.Err() != nil {
				return // 已取消：丢弃结果，保留上次缓存
			}
			analyzeMu.Lock()
			lastWinSxS = res
			analyzeMu.Unlock()
			if onDone != nil {
				onDone(res)
			}
		case <-ctx.Done():
			return // 用户取消：不发事件、不写缓存
		case <-time.After(10 * time.Minute):
			if ctx.Err() != nil {
				return
			}
			res := WinSxSResult{AnalyzedAt: time.Now(), OK: false, StatusText: "分析超时（10 分钟），可重试"}
			analyzeMu.Lock()
			lastWinSxS = res
			analyzeMu.Unlock()
			if onDone != nil {
				onDone(res)
			}
		}
	}()
	return true
}

// parseAnalyzeOutput 从 DISM 分析输出提取结论与「可回收大小」。
func parseAnalyzeOutput(out string) (string, int64) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		// 输出形如 "组件存储大小: 8.23 GB" / "可回收的组件存储实际大小: 1.2 GB"。
		if strings.Contains(line, "可回收") || strings.Contains(line, "Reclaimable") {
			return line, parseSizeMB(line)
		}
	}
	return firstLine(out), 0
}

// parseSizeMB 极简尺寸提取："1.23 GB" / "456.78 MB" → 字节；失败 0。
func parseSizeMB(line string) int64 {
	_, size := extractNumberUnit(line)
	return size
}

// extractNumberUnit 从文本找最后一个 "数字 单位" 对。
func extractNumberUnit(s string) (float64, int64) {
	var num float64
	var unit string
	fields := strings.Fields(s)
	for i, f := range fields {
		if v := parseLeadingFloat(f); v != 0 {
			num = v
			if i+1 < len(fields) {
				unit = fields[i+1]
			}
		}
	}
	switch strings.ToUpper(unit) {
	case "GB":
		return num, int64(num * 1024 * 1024 * 1024)
	case "MB":
		return num, int64(num * 1024 * 1024)
	case "KB":
		return num, int64(num * 1024)
	}
	return num, 0
}

// parseLeadingFloat 提取字符串开头的浮点数；失败 0。
func parseLeadingFloat(s string) float64 {
	var out []rune
	for _, r := range s {
		if (r >= '0' && r <= '9') || r == '.' {
			out = append(out, r)
		} else {
			break
		}
	}
	if len(out) == 0 {
		return 0
	}
	var v float64
	fmt.Sscanf(string(out), "%f", &v)
	return v
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// —— winreg 最小封装（与 startup_windows.go 同款，不引 x/sys）——

func regDword(subkey, name string) (uint32, bool) {
	var key syscall.Handle
	subUTF16, _ := syscall.UTF16PtrFromString(subkey)
	r, _, _ := procRegOpenKeyExW.Call(
		hkeyLocalMachineSlim, uintptr(unsafe.Pointer(subUTF16)), 0, keyReadSlim, uintptr(unsafe.Pointer(&key)))
	if r != 0 {
		return 0, false
	}
	defer procRegCloseKey.Call(uintptr(key))
	nameUTF16, _ := syscall.UTF16PtrFromString(name)
	var val uint32
	var valLen uint32 = 4
	r, _, _ = procRegQueryValueExW.Call(
		uintptr(key), uintptr(unsafe.Pointer(nameUTF16)), 0,
		uintptr(unsafe.Pointer(&valLen)), uintptr(unsafe.Pointer(&val)), uintptr(unsafe.Pointer(&valLen)))
	if r != 0 {
		return 0, false
	}
	return val, true
}
