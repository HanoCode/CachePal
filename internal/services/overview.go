package services

import "time"

// OverviewDTO 是概览页四块卡片共用的只读快照。
// 系统指标只在 services 层读取，不进入 core 的清理决策链路。
type OverviewDTO struct {
	Device    DeviceStatusDTO   `json:"device"`
	Hardware  HardwareInfoDTO   `json:"hardware"`
	Cleanup   CleanupStatusDTO  `json:"cleanup"`
	Disk      DiskDTO           `json:"disk"`
	Disks     []OverviewDiskDTO `json:"disks"`
	UpdatedAt string            `json:"updatedAt"`
}

type DeviceStatusDTO struct {
	CPUPercent           float64  `json:"cpuPercent"`
	MemoryPercent        float64  `json:"memoryPercent"`
	GPUPercent           *float64 `json:"gpuPercent,omitempty"`
	CPUTemperatureC      *float64 `json:"cpuTemperatureC,omitempty"`
	NetworkUploadBps     float64  `json:"networkUploadBps"`
	NetworkDownloadBps   float64  `json:"networkDownloadBps"`
	DiskReadBps          float64  `json:"diskReadBps"`
	DiskWriteBps         float64  `json:"diskWriteBps"`
	CPUAvailable         bool     `json:"cpuAvailable"`
	MemoryAvailable      bool     `json:"memoryAvailable"`
	GPUAvailable         bool     `json:"gpuAvailable"`
	TemperatureAvailable bool     `json:"temperatureAvailable"`
	NetworkAvailable     bool     `json:"networkAvailable"`
	DiskIOAvailable      bool     `json:"diskIOAvailable"`
}

type HardwareInfoDTO struct {
	DeviceName  string `json:"deviceName"`
	CPUName     string `json:"cpuName"`
	CoreCount   int    `json:"coreCount"`
	ThreadCount int    `json:"threadCount"`
	MemoryBytes int64  `json:"memoryBytes"`
	GPUName     string `json:"gpuName"`
	OSName      string `json:"osName"`
	OSVersion   string `json:"osVersion"`
	Arch        string `json:"arch"`
}

type CleanupStatusDTO struct {
	ReclaimableBytes int64  `json:"reclaimableBytes"`
	ScannedAt        string `json:"scannedAt"`
	SourceCount      int    `json:"sourceCount"`
	ItemCount        int    `json:"itemCount"`
}

// Overview 返回概览页需要的系统快照和最近一次真实扫描摘要。
func (t *TaskService) Overview() OverviewDTO {
	total, free, ok := diskStats()
	disk := DiskDTO{Label: diskLabel(), TotalBytes: total, FreeBytes: free}
	if !ok {
		disk.Label = "系统盘"
	}
	t.mu.Lock()
	summary := t.lastSummary
	t.mu.Unlock()
	if summary.ScannedAt != "" {
		disk.ReclaimableBytes = summary.ReclaimableBytes
	}
	cleanup := CleanupStatusDTO{ReclaimableBytes: summary.ReclaimableBytes, ScannedAt: summary.ScannedAt}
	for _, source := range summary.Sources {
		cleanup.SourceCount++
		cleanup.ItemCount += len(source.Items)
	}
	return OverviewDTO{
		Device:    overviewDeviceStatus(),
		Hardware:  overviewHardware(),
		Cleanup:   cleanup,
		Disk:      disk,
		Disks:     overviewDisks(),
		UpdatedAt: time.Now().Format(time.RFC3339),
	}
}

func overviewHardware() HardwareInfoDTO {
	return platformHardware()
}

// overviewDeviceStatus 当前只填入可稳定取得的内存占用；无法读取的指标保持 0/空，
// 前端显示“不可用”，禁止用示例值伪造系统状态。
func overviewDeviceStatus() DeviceStatusDTO {
	return platformDeviceStatus()
}
