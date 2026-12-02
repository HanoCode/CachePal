// Package sysstatus 提供系统状态的只读采样。指标、阈值与解析规则镜像参考实现 temp/cleanzo，
// 所有读数来自真实系统接口；读不到时保持零值/-1/nil，前端显示“不可用”，禁止伪造数值。
package sysstatus

import (
	"encoding/binary"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// MemoryStatus 是「活动监视器」语义的内存分布，单位均为字节。
type MemoryStatus struct {
	Total      uint64 `json:"total"`
	Used       uint64 `json:"used"`
	App        uint64 `json:"app"`
	Wired      uint64 `json:"wired"`
	Compressed uint64 `json:"compressed"`
	Cached     uint64 `json:"cached"`
	Pressure   uint64 `json:"pressure"` // 1 正常，2 警告，4 严重；未知按 1
	SwapUsed   uint64 `json:"swapUsed"`
	SwapTotal  uint64 `json:"swapTotal"`
}

// CPUStatus 是整机 CPU 使用率与 1/5/15 分钟负载。
type CPUStatus struct {
	Usage  float64 `json:"usage"`
	Load1  float64 `json:"load1"`
	Load5  float64 `json:"load5"`
	Load15 float64 `json:"load15"`
}

// BatteryStatus 对应系统设置里的电池信息；系统不报告的字段保持零值。
type BatteryStatus struct {
	Percent      int     `json:"percent"`
	Charging     bool    `json:"charging"`
	Full         bool    `json:"full"`
	Plugged      bool    `json:"plugged"`
	Cycles       int     `json:"cycles"`
	MaxCapacity  int     `json:"maxCapacity"`
	Condition    string  `json:"condition"`
	Temperature  float64 `json:"temperature"`
	AdapterWatts int     `json:"adapterWatts"`
}

// DiskStat 是启动盘的容量快照。
type DiskStat struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
	Free  int64 `json:"free"`
}

// SSDInfo 是内置 NVMe 盘的静态信息；只有 SMART 读取成功时健康字段才有效。
type SSDInfo struct {
	Model    string `json:"model"`
	Capacity uint64 `json:"capacity"`
	SMART    bool   `json:"smart"`
	Warning  int    `json:"warning"`
	TempC    int    `json:"tempC"`
	Spare    int    `json:"spare"`
	Used     int    `json:"used"`
	Written  uint64 `json:"written"`
}

// DisplayInfo 是当前连接的一块显示器。
type DisplayInfo struct {
	ID      uint32 `json:"id"`
	Name    string `json:"name"`
	Builtin bool   `json:"builtin"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Hz      int    `json:"hz"`
}

// MachineInfo 描述机器本身，进入页面时读一次。
type MachineInfo struct {
	Model      string        `json:"model"`
	ModelID    string        `json:"modelId"`
	PerfCores  int           `json:"perfCores"`
	EffCores   int           `json:"effCores"`
	GPUCores   int           `json:"gpuCores"`
	Displays   []DisplayInfo `json:"displays"`
	DisplaySig string        `json:"displaySig"`
	SSD        *SSDInfo      `json:"ssd"`
}

// MachineSample 是随采样周期更新的实时机器读数。
// 未知值约定：百分比/速率为 -1，温度/功率为 0，Thermal/FanCount 为 -1。
type MachineSample struct {
	Thermal    int     `json:"thermal"`
	ChipTemp   float64 `json:"chipTemp"`
	FanCount   int     `json:"fanCount"`
	Fans       []int   `json:"fans"`
	Power      float64 `json:"power"`
	PerfCPU    float64 `json:"perfCpu"`
	EffCPU     float64 `json:"effCpu"`
	GPU        float64 `json:"gpu"`
	GPUMemory  uint64  `json:"gpuMemory"`
	DiskRead   float64 `json:"diskRead"`
	DiskWrite  float64 `json:"diskWrite"`
	DiskTemp   float64 `json:"diskTemp"`
	NetDown    float64 `json:"netDown"`
	NetUp      float64 `json:"netUp"`
	NetKind    string  `json:"netKind"`
	DisplaySig string  `json:"displaySig"`
}

// Sample 是一次完整读数，供首页与菜单栏共用。
type Sample struct {
	Memory    MemoryStatus   `json:"memory"`
	CPU       CPUStatus      `json:"cpu"`
	Disk      DiskStat       `json:"disk"`
	Battery   *BatteryStatus `json:"battery"`
	Machine   *MachineSample `json:"machine"`
	Health    int            `json:"health"` // 0–100 的健康分，未知指标按满分处理；只读展示，不参与清理决策
	UpdatedAt string         `json:"updatedAt"`
}

// healthScore 按 CPU、内存压力、磁盘余量、电池健康与 SMART 告警计算健康分。
// 只读派生指标：任何一项取不到时不扣分；不参与清理决策。
func healthScore(s Sample, ssd *SSDInfo) int {
	score := 100
	if s.CPU.Usage > 85 {
		score -= 15
	} else if s.CPU.Usage > 65 {
		score -= 8
	}
	if s.Memory.Total > 0 {
		switch {
		case s.Memory.Pressure >= 4:
			score -= 20
		case s.Memory.Pressure == 2:
			score -= 10
		default:
			used := float64(s.Memory.Used) / float64(s.Memory.Total)
			switch {
			case used > 0.9:
				score -= 15
			case used > 0.75:
				score -= 8
			}
		}
	}
	if s.Disk.Total > 0 {
		free := float64(s.Disk.Free) / float64(s.Disk.Total)
		switch {
		case free < 0.05:
			score -= 25
		case free < 0.15:
			score -= 12
		}
	}
	if b := s.Battery; b != nil {
		if b.MaxCapacity > 0 && b.MaxCapacity < 80 {
			score -= 10
		}
		if b.Cycles > 500 {
			score -= 5
		}
	}
	if ssd != nil {
		if ssd.Warning > 0 {
			score -= 10
		}
		if ssd.TempC > 60 {
			score -= 5
		}
	}
	if score < 0 {
		return 0
	}
	return score
}

func newMachineSample() *MachineSample {
	return &MachineSample{
		Thermal: -1, FanCount: -1, Fans: []int{},
		PerfCPU: -1, EffCPU: -1, GPU: -1,
		DiskRead: -1, DiskWrite: -1, NetDown: -1, NetUp: -1,
	}
}

// clampPct 把百分比限制在 0–100。
func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// byteRate 计算两次累计计数之间的字节速率；倒退（设备消失）记为未知。
func byteRate(prev, cur uint64, elapsed time.Duration) float64 {
	if elapsed <= 0 || cur < prev {
		return -1
	}
	return float64(cur-prev) / elapsed.Seconds()
}

// clusterUsage 计算性能核/能效核在两次逐核计数之间的忙碌占比；无核或无流逝返回 -1。
// 计数是 32 位且会回绕，所以差值在 uint32 上计算。
func clusterUsage(prev, cur [][4]uint32, kinds []byte) (perf, eff float64) {
	var busy, total [2]uint64
	if len(prev) == len(cur) {
		for i := range cur {
			if i >= len(kinds) {
				break
			}
			k := 0
			switch kinds[i] {
			case 'P':
			case 'E':
				k = 1
			default:
				continue
			}
			delta := func(j int) uint64 { return uint64(cur[i][j] - prev[i][j]) }
			b := delta(0) + delta(1) + delta(3)
			busy[k] += b
			total[k] += b + delta(2)
		}
	}
	share := func(k int) float64 {
		if total[k] == 0 {
			return -1
		}
		return clampPct(float64(busy[k]) / float64(total[k]) * 100)
	}
	return share(0), share(1)
}

// sensorRotation 轮流读取 SoC 温度传感器，并保留每次读到的最高值。
type sensorRotation struct {
	latest []float64
	next   int
}

func newSensorRotation(n int) sensorRotation { return sensorRotation{latest: make([]float64, n)} }

func (r *sensorRotation) pick(k int) []int {
	n := len(r.latest)
	if n == 0 {
		return nil
	}
	if k > n {
		k = n
	}
	out := make([]int, 0, k+1)
	for j := 0; j < k; j++ {
		out = append(out, (r.next+j)%n)
	}
	r.next = (r.next + k) % n
	if hot := r.hottest(); hot >= 0 && !slicesContains(out, hot) {
		out = append(out, hot)
	}
	return out
}

func slicesContains(v []int, want int) bool {
	for _, x := range v {
		if x == want {
			return true
		}
	}
	return false
}

func (r *sensorRotation) record(i int, celsius float64) { r.latest[i] = celsius }

func (r *sensorRotation) hottest() int {
	best := -1
	for i, v := range r.latest {
		if v > 0 && (best < 0 || v > r.latest[best]) {
			best = i
		}
	}
	return best
}

func (r *sensorRotation) highest() float64 {
	if i := r.hottest(); i >= 0 {
		return r.latest[i]
	}
	return 0
}

// bootTimeMax 是 2100-01-01 的 unix 秒；kern.boottime 是 struct timeval，超出此范围即解析失败。
const bootTimeMax = int64(4102444800)

func parseBootTimeBytes(b []byte) int64 {
	if len(b) < 8 {
		return 0
	}
	v := int64(binary.LittleEndian.Uint64(b[:8]))
	if v <= 0 || v > bootTimeMax {
		return 0
	}
	return v
}

// swapUsage 对应 XNU 的 struct xsw_usage。
type swapUsage struct {
	Total, Avail, Used uint64
	PageSize           uint32
	Encrypted          bool
}

func parseSwapUsageBytes(b []byte) (swapUsage, bool) {
	var su swapUsage
	if len(b) < 24 {
		return su, false
	}
	su.Total = binary.LittleEndian.Uint64(b[0:8])
	su.Avail = binary.LittleEndian.Uint64(b[8:16])
	su.Used = binary.LittleEndian.Uint64(b[16:24])
	if len(b) >= 28 {
		su.PageSize = binary.LittleEndian.Uint32(b[24:28])
	}
	if len(b) >= 32 {
		su.Encrypted = int32(binary.LittleEndian.Uint32(b[28:32])) != 0
	}
	return su, true
}

const loadAvgMax = 1e6

func loadScaleAt(b []byte, off, n int) uint64 {
	if off+n > len(b) {
		return 0
	}
	if n == 4 {
		return uint64(binary.LittleEndian.Uint32(b[off : off+4]))
	}
	return binary.LittleEndian.Uint64(b[off : off+8])
}

// parseLoadAvgBytes 解析 vm.loadavg 的 struct loadavg：三个 int32 定点数除以 fscale。
func parseLoadAvgBytes(b []byte) (l1, l5, l15 float64) {
	if len(b) < 12 {
		return
	}
	ld := [3]float64{
		float64(int32(binary.LittleEndian.Uint32(b[0:4]))),
		float64(int32(binary.LittleEndian.Uint32(b[4:8]))),
		float64(int32(binary.LittleEndian.Uint32(b[8:12]))),
	}
	for _, scale := range []uint64{loadScaleAt(b, 16, 8), loadScaleAt(b, 12, 4), loadScaleAt(b, 12, 8)} {
		if scale == 0 {
			continue
		}
		l1, l5, l15 = ld[0]/float64(scale), ld[1]/float64(scale), ld[2]/float64(scale)
		if l1 >= 0 && l1 <= loadAvgMax && l5 >= 0 && l5 <= loadAvgMax && l15 >= 0 && l15 <= loadAvgMax {
			return
		}
	}
	return 0, 0, 0
}

// memoryFromVM 把页计数换算为活动监视器的分类。
func memoryFromVM(totalBytes, page uint64, internal, purgeable, wire, compressor, external uint64, pressure, swapUsed, swapTotal uint64) MemoryStatus {
	if totalBytes == 0 || page == 0 || internal < purgeable {
		return MemoryStatus{}
	}
	app := (internal - purgeable) * page
	mem := MemoryStatus{
		Total: totalBytes, App: app, Wired: wire * page, Compressed: compressor * page,
		Pressure: pressure, SwapUsed: swapUsed, SwapTotal: swapTotal,
	}
	mem.Used = mem.App + mem.Wired + mem.Compressed
	mem.Cached = (external + purgeable) * page
	return mem
}

// memoryFromWindows 按 MEMORYSTATUSEX / PERFORMANCE_INFORMATION 组装同一套内存语义。
func memoryFromWindows(total, available, nonPaged, cache, commit, limit uint64) MemoryStatus {
	if total == 0 {
		return MemoryStatus{}
	}
	used := total - min(total, available)
	pressure := uint64(1)
	freeRatio := float64(available) / float64(total)
	commitRatio := 0.0
	if limit > 0 {
		commitRatio = float64(commit) / float64(limit)
	}
	if freeRatio < 0.05 || commitRatio > 0.95 {
		pressure = 4
	} else if freeRatio < 0.10 || commitRatio > 0.85 {
		pressure = 2
	}
	return MemoryStatus{
		Total: total, Used: used, Wired: nonPaged, App: used - min(used, nonPaged),
		Cached: cache, SwapTotal: limit - min(limit, total), SwapUsed: commit - min(commit, used),
		Pressure: pressure,
	}
}

// smartLogInfo 解析 NVMe SMART / Health 日志页（log page 02h）。
func smartLogInfo(page []byte, ssd *SSDInfo) bool {
	if len(page) < 64 {
		return false
	}
	ssd.SMART = true
	ssd.Warning = int(page[0])
	if kelvin := int(binary.LittleEndian.Uint16(page[1:3])); kelvin > 273 {
		ssd.TempC = kelvin - 273
	}
	ssd.Spare = int(page[3])
	ssd.Used = int(page[5])
	ssd.Written = binary.LittleEndian.Uint64(page[48:56]) * 512000
	return true
}

// displaySignature 把显示器 ID 集合编码为稳定签名（顺序无关）。
func displaySignature(ids []uint32) string {
	sorted := append([]uint32(nil), ids...)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0 && sorted[j] < sorted[j-1]; j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	parts := make([]string, len(sorted))
	for i, id := range sorted {
		parts[i] = strconv.FormatUint(uint64(id), 10)
	}
	return strings.Join(parts, ",")
}

// ---- 电池 JSON 解析（system_profiler SPPowerDataType）-----------------------

func parseBoolAny(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "yes", "true", "1":
			return true
		}
	case float64:
		return x != 0
	}
	return false
}

func parseIntAny(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case string:
		if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(x), "%")); err == nil {
			return n
		}
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

func batteryStr(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func firstVal(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

// powerScan 收集 system_profiler JSON 中可能嵌套的电池块，兼容 macOS 26 的字段改名。
type powerScan struct {
	charge, health, acPower, charger map[string]any
	acOn                             bool
	cycles                           int
}

func (s *powerScan) walk(v any) {
	switch x := v.(type) {
	case map[string]any:
		if m, ok := x["sppower_battery_charge_info"].(map[string]any); ok {
			s.charge = m
		}
		if m, ok := x["sppower_battery_health"].(map[string]any); ok {
			s.health = m
		}
		if m, ok := x["sppower_battery_health_info"].(map[string]any); ok {
			s.health = m
		}
		if m, ok := x["sppower_ac_power"].(map[string]any); ok {
			s.acPower = m
		}
		if m, ok := x["sppower_ac_charger_information"].(map[string]any); ok {
			s.charger = m
		}
		if ps, ok := x["AC Power"].(map[string]any); ok && parseBoolAny(ps["Current Power Source"]) {
			s.acOn = true
		}
		if c := parseIntAny(firstVal(x, "cycle_count", "sppower_battery_cycle_count")); c > s.cycles {
			s.cycles = c
		}
		for _, val := range x {
			s.walk(val)
		}
	case []any:
		for _, item := range x {
			s.walk(item)
		}
	}
}

// readFlatBattery 兼容把字段直接平铺在 items 里的旧版 macOS。
func readFlatBattery(b *BatteryStatus, seen map[string]bool, v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if !seen[k] {
				seen[k] = true
				switch k {
				case "soc_percent", "current_capacity":
					if b.Percent == 0 {
						b.Percent = parseIntAny(val)
					}
				case "charging":
					b.Charging = parseBoolAny(val)
				case "fully_charged":
					b.Full = parseBoolAny(val)
				case "connected":
					b.Plugged = parseBoolAny(val)
				case "cycle_count":
					if b.Cycles == 0 {
						b.Cycles = parseIntAny(val)
					}
				case "maximum_capacity", "max_capacity":
					if b.MaxCapacity == 0 {
						b.MaxCapacity = parseIntAny(val)
					}
				case "condition":
					if b.Condition == "" {
						b.Condition = batteryStr(val)
					}
				}
			}
			readFlatBattery(b, seen, val)
		}
	case []any:
		for _, item := range x {
			readFlatBattery(b, seen, item)
		}
	}
}

// parseBatteryJSON 以固定顺序套用收集到的各字段：健康块的最大容量优先于型号块。
// 台式机（没有电池）返回 nil；缺失字段保留零值。
func parseBatteryJSON(data []byte) *BatteryStatus {
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil
	}
	b := &BatteryStatus{}
	var scan powerScan
	scan.walk(root)
	if scan.charge != nil {
		b.Full = parseBoolAny(firstVal(scan.charge, "fully_charged", "sppower_battery_fully_charged"))
		b.Charging = parseBoolAny(firstVal(scan.charge, "charging", "sppower_battery_is_charging"))
		if soc, ok := scan.charge["state_of_charge"].(map[string]any); ok {
			if p := parseIntAny(soc["soc_percent"]); p > 0 {
				b.Percent = p
			} else {
				b.Percent = parseIntAny(soc["current_capacity"])
			}
			b.MaxCapacity = parseIntAny(soc["max_capacity"])
		}
		if p := parseIntAny(scan.charge["sppower_battery_state_of_charge"]); p > 0 {
			b.Percent = p
		}
	}
	if scan.health != nil {
		b.Condition = batteryStr(firstVal(scan.health, "condition", "sppower_battery_health"))
		if m := parseIntAny(firstVal(scan.health, "maximum_capacity", "sppower_battery_health_maximum_capacity")); m > 0 {
			b.MaxCapacity = m
		}
		if c := parseIntAny(firstVal(scan.health, "cycle_count", "sppower_battery_cycle_count")); c > 0 {
			scan.cycles = c
		}
	}
	b.Cycles = scan.cycles
	if scan.acPower != nil {
		b.Plugged = parseBoolAny(scan.acPower["connected"])
	}
	if scan.charger != nil {
		b.Plugged = parseBoolAny(scan.charger["sppower_battery_charger_connected"])
	}
	if scan.acOn {
		b.Plugged = true
	}
	if scan.charge == nil && scan.health == nil {
		readFlatBattery(b, map[string]bool{}, root)
	}
	if b.Percent == 0 && b.Cycles == 0 && b.MaxCapacity == 0 {
		return nil
	}
	if b.Percent > 100 {
		return nil
	}
	return b
}
