package services

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/HanoCode/CachePal/internal/core/rule"
)

// BackupEntry records an off-disk backup of one cleanup target. Only backups
// on a different volume count; same-disk copies are NOT a backup. The ledger
// is informational only — it never relaxes any safety gate.
type BackupEntry struct {
	Path      string `json:"path"`
	Backend   string `json:"backend"`
	Location  string `json:"location"`
	CheckedAt string `json:"checkedAt"`
}

type backupLedger struct {
	Entries []BackupEntry `json:"entries"`
}

func ledgerPath(st *Settings) string {
	if st == nil || st.BackupLedgerPath == "" {
		return filepath.Join(homeDir(), ".cachepal", "backup-ledger.json")
	}
	p := st.BackupLedgerPath
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}

// loadLedger reads the ledger. Missing or malformed file yields an empty
// ledger (a broken ledger must never block cleanup).
func loadLedger(st *Settings) backupLedger {
	var l backupLedger
	data, err := os.ReadFile(ledgerPath(st))
	if err != nil {
		return l
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return backupLedger{}
	}
	return l
}

// backupFor returns the newest ledger entry for path.
func backupFor(l backupLedger, path string) *BackupEntry {
	var best *BackupEntry
	for i := range l.Entries {
		e := &l.Entries[i]
		if e.Path != path {
			continue
		}
		if best == nil || e.CheckedAt > best.CheckedAt {
			best = e
		}
	}
	return best
}

// applyBackupHints annotates items whose loss is harder to reverse (session,
// snapshot, version) with their recovery source. Entries in the ledger are
// informational; nothing here relaxes a safety gate.
func applyBackupHints(s *SummaryDTO, st *Settings) {
	if s == nil {
		return
	}
	l := loadLedger(st)
	for i := range s.Sources {
		for j := range s.Sources[i].Items {
			item := &s.Sources[i].Items[j]
			switch rule.Kind(item.Kind) {
			case rule.KindSession, rule.KindSnapshot, rule.KindVersion:
			default:
				continue
			}
			if e := backupFor(l, item.ID); e != nil && e.Location != "" {
				item.BackupHint = "已备份（盘外）：" + e.Location
			} else {
				item.BackupHint = "仅回收站可恢复"
			}
		}
	}
}

// saveBackupEntry appends or replaces an entry for path.
func saveBackupEntry(st *Settings, e BackupEntry) error {
	l := loadLedger(st)
	if e.CheckedAt == "" {
		e.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	}
	replaced := false
	for i := range l.Entries {
		if l.Entries[i].Path == e.Path {
			l.Entries[i] = e
			replaced = true
			break
		}
	}
	if !replaced {
		l.Entries = append(l.Entries, e)
	}
	p := ledgerPath(st)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o600)
}
