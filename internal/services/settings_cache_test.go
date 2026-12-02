package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestSettingsSnapshotIsolation(t *testing.T) {
	s := newTestSettings(t)
	st := s.DefaultSettings()
	temperature, tokens := 0.5, 100
	st.AITemperature, st.AIMaxTokens = &temperature, &tokens
	st.AICustomHeaders = []AiHeader{{Name: "test", Value: "original"}}
	if msg := s.SaveSettings(st); msg != "" {
		t.Fatal(msg)
	}
	st.ScanCategories[0] = "changed"
	st.SessionArchivePerAgent["claude"] = 1
	*st.AITemperature = 1
	got := s.LoadSettings()
	if got.ScanCategories[0] == "changed" || got.SessionArchivePerAgent["claude"] == 1 || *got.AITemperature != 0.5 {
		t.Fatal("保存参数污染快照")
	}
	got.ScanCategories[0] = "changed"
	got.SessionArchivePerAgent["claude"] = 1
	got.AICustomHeaders[0].Value = "changed"
	*got.AIMaxTokens = 0
	again := s.LoadSettings()
	if again.ScanCategories[0] == "changed" || again.SessionArchivePerAgent["claude"] == 1 || again.AICustomHeaders[0].Value != "original" || *again.AIMaxTokens != 100 {
		t.Fatal("返回值污染快照")
	}
}

func TestSettingsSnapshotAvoidsDiskAndFailedSave(t *testing.T) {
	s := newTestSettings(t)
	st := s.DefaultSettings()
	st.Theme = "dark"
	if msg := s.SaveSettings(st); msg != "" {
		t.Fatal(msg)
	}
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.path, 0700); err != nil {
		t.Fatal(err)
	}
	if s.LoadSettings().Theme != "dark" {
		t.Fatal("热路径重新读盘")
	}
	st.Theme = "light"
	if msg := s.SaveSettings(st); msg == "" {
		t.Fatal("预期保存失败")
	}
	if s.LoadSettings().Theme != "dark" {
		t.Fatal("失败保存替换了快照")
	}
}

func TestSettingsSnapshotConcurrent(t *testing.T) {
	s := newTestSettings(t)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				st := s.LoadSettings()
				st.ScanCategories[0] = "local"
			}
		}()
	}
	for i := 0; i < 3; i++ {
		if msg := s.SaveSettings(s.DefaultSettings()); msg != "" {
			t.Fatal(msg)
		}
	}
	wg.Wait()
	if s.LoadSettings().ScanCategories[0] == "local" {
		t.Fatal("并发读取污染快照")
	}
}

func BenchmarkLoadSettingsSnapshot(b *testing.B) {
	s := &SettingsService{path: filepath.Join(b.TempDir(), "settings.json")}
	raw, err := json.Marshal(s.DefaultSettings())
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(s.path, raw, 0o600); err != nil {
		b.Fatal(err)
	}
	s.LoadSettings()
	b.Run("disk", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			s.loadSettingsFromDisk()
		}
	})
	b.Run("snapshot", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			s.LoadSettings()
		}
	})
}
