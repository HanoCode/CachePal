package services

// Disk returns the home volume's total/free space without running a full scan.
// Used by the top-bar disk chip at startup; ReclaimableBytes stays zero until
// the next scan produces a summary.
func (t *TaskService) Disk() DiskDTO {
	total, free, ok := diskStats()
	label := diskLabel()
	if !ok {
		label = "系统盘"
	}
	return DiskDTO{
		Label:      localizeDiskLabel(label, langOfSettings(t.Settings)),
		TotalBytes: total,
		FreeBytes:  free,
	}
}
