package sysstatus

import (
	"encoding/binary"
	"testing"
	"time"
)

func TestParseBatteryJSONModernShape(t *testing.T) {
	data := []byte(`{"SPPowerDataType":[{"sppower_battery_charge_info":{"sppower_battery_state_of_charge":72,"charging":true,"sppower_battery_fully_charged":false},"sppower_battery_health_info":{"sppower_battery_health":"Normal","sppower_battery_health_maximum_capacity":"91%","sppower_battery_cycle_count":143},"sppower_ac_charger_information":{"sppower_battery_charger_connected":true}}]}`)
	b := parseBatteryJSON(data)
	if b == nil {
		t.Fatal("expected battery")
	}
	if b.Percent != 72 || !b.Charging || !b.Plugged || b.Cycles != 143 || b.MaxCapacity != 91 || b.Condition != "Normal" {
		t.Fatalf("unexpected battery: %+v", b)
	}
}

func TestParseBatteryJSONFlatShapeAndNoBattery(t *testing.T) {
	data := []byte(`{"SPPowerDataType":[{"soc_percent":55,"charging":false,"connected":true,"cycle_count":20,"maximum_capacity":90,"condition":"Good"}]}`)
	b := parseBatteryJSON(data)
	if b == nil || b.Percent != 55 || !b.Plugged || b.Cycles != 20 {
		t.Fatalf("unexpected flat battery: %+v", b)
	}
	if got := parseBatteryJSON([]byte(`{"SPPowerDataType":[{"sppower_ac_power":{"connected":true}}]}`)); got != nil {
		t.Fatalf("desktop must have no battery: %+v", got)
	}
}

func TestParseLoadAvgBytes(t *testing.T) {
	var b [24]byte
	binary.LittleEndian.PutUint32(b[0:4], 512)
	binary.LittleEndian.PutUint32(b[4:8], 1024)
	binary.LittleEndian.PutUint32(b[8:12], 2048)
	binary.LittleEndian.PutUint64(b[16:24], 256)
	l1, l5, l15 := parseLoadAvgBytes(b[:])
	if l1 != 2 || l5 != 4 || l15 != 8 {
		t.Fatalf("unexpected loads: %v %v %v", l1, l5, l15)
	}
}

func TestMemoryAndRateRules(t *testing.T) {
	m := memoryFromVM(1000, 10, 40, 10, 20, 5, 30, 1, 7, 9)
	if m.App != 300 || m.Wired != 200 || m.Compressed != 50 || m.Used != 550 || m.Cached != 400 {
		t.Fatalf("unexpected memory: %+v", m)
	}
	if got := byteRate(100, 300, time.Second); got != 200 {
		t.Fatalf("unexpected rate: %v", got)
	}
	if got := byteRate(300, 100, time.Second); got != -1 {
		t.Fatalf("counter rollback must be unknown: %v", got)
	}
}

func TestClusterUsageAndSMART(t *testing.T) {
	prev := [][4]uint32{{10, 5, 85, 0}, {20, 10, 70, 0}}
	cur := [][4]uint32{{20, 10, 170, 0}, {25, 15, 160, 0}}
	perf, eff := clusterUsage(prev, cur, []byte{'P', 'E'})
	if perf != 15 || eff != 10 {
		t.Fatalf("unexpected cluster usage: %v %v", perf, eff)
	}
	var page [64]byte
	page[0] = 0
	binary.LittleEndian.PutUint16(page[1:3], 320)
	page[3], page[5] = 100, 12
	binary.LittleEndian.PutUint64(page[48:56], 2)
	var ssd SSDInfo
	if !smartLogInfo(page[:], &ssd) || ssd.TempC != 47 || ssd.Spare != 100 || ssd.Used != 12 || ssd.Written != 1024000 {
		t.Fatalf("unexpected SMART: %+v", ssd)
	}
}
