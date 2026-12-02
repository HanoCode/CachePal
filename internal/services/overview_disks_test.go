package services

import (
	"testing"

	"github.com/HanoCode/CachePal/internal/core/diskanalysis"
)

func TestBuildOverviewDisks(t *testing.T) {
	volumes := []diskanalysis.Volume{
		{Name: "Data", MountPoint: "/Volumes/Data", TotalBytes: 200, AvailableBytes: 50, UsedBytes: 150},
		{Name: "/", MountPoint: "/", TotalBytes: 100, AvailableBytes: 40, UsedBytes: 60},
		{Name: "Data", MountPoint: "/System/Volumes/Data", TotalBytes: 300, AvailableBytes: 10, UsedBytes: 290},
		{Name: "dev", MountPoint: "/dev/disk3", TotalBytes: 400, AvailableBytes: 10, UsedBytes: 390},
	}

	disks := buildOverviewDisks(volumes, "/", "Macintosh HD")
	if len(disks) != 2 {
		t.Fatalf("want 2 selectable disks, got %d: %+v", len(disks), disks)
	}
	if !disks[0].System || disks[0].Name != "Macintosh HD" || disks[0].MountPoint != "/" {
		t.Fatalf("system disk must come first with friendly name, got %+v", disks[0])
	}
	if disks[0].TotalBytes != 100 || disks[0].AvailableBytes != 40 || disks[0].UsedBytes != 60 {
		t.Fatalf("system disk capacity mismatch: %+v", disks[0])
	}
	if disks[1].System || disks[1].Name != "Data" || disks[1].MountPoint != "/Volumes/Data" {
		t.Fatalf("secondary disk mismatch: %+v", disks[1])
	}
}
