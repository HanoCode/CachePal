# CachePal Implementation Checklist

**Status**: All core infrastructure already exists; what remains is Settings expansion + frontend wiring.

## ✅ Already Implemented (Core Infrastructure)

| Feature | Location | Lines |
|---|---|---|
| `Budget` struct with MaxItems/MaxBytes/MaxSensitive | `internal/policy/policy.go:35-41` | ~8 lines |
| `checkBudget()` enforcement in Authorizer | `internal/policy/policy.go:82-130` | ~50 lines |
| `VerdictNeedsReview` verdict type | `internal/core/safety/safety.go:97-99` | ~3 lines |
| 24h recency guard in safety | `internal/core/safety/safety.go:236` | ~1 line |
| `Candidate.NeedsReview` field | `internal/core/scan/scan.go:9` | 1 field |
| `Candidate.Selectable()` method | `internal/core/scan/scan.go:32` | 1 method |
| Agent rules in agents.toml (Claude/Codex/Ollama) | `internal/core/rule/rules/agents.toml` | ~360 lines |
| Existing Settings with 40+ fields (P0-P3) | `internal/services/settings.go:27-206` | ~180 lines |
| Trash-first + undo pipeline | `internal/core/clean/clean.go` | full |
| Protected paths + symlink jail + path-root validation | `internal/core/safety/safety.go` | full |

## 📋 What Needs Implementation

### 1. Settings Expansion (~45 new fields across 3 partitions)

#### Phase 1A: Safety Partition (~15 fields to add)
- `protectCloudDisks` bool - protect OneDrive/Dropbox/Google Drive user data
- `protectSystemTree` bool - protect /System and system folders  
- `protectUserDirs` bool - protect key user directory subtrees
- `recencyWindowHours` int (default 24) - protection window
- `reserveWindowHours` int (default 2h) - reserve for active items
- `sensitiveConfirmRequired` bool (default true) - explicit confirm for sensitive
- `cloudDiskPaths` string array - custom cloud disk paths
- `systemTreePaths` string array - custom system tree paths
- `userDirRedLines` string array - user dir red line patterns
- `protectedBasenames` string array - additional protected basenames
- `protectedExtensions` string array - additional protected extensions
- `allowMeasureOnly` bool (default false) - allow measure-only cleanup
- `budgetMaxItems` int (default 0 = unlimited) - max items per run
- `budgetMaxBytes` int64 (default 0 = unlimited) - max bytes per run
- `budgetMaxSensitive` int (default 0 = unlimited) - max sensitive items per run

#### Phase 1B: Performance Partition (~15 fields to add)
- `autoScanEnabled` bool (default false) - scheduled scanning
- `scanFrequency` string (default "weekly") - daily/weekly/monthly
- `maxConcurrentScans` int (default 2) - parallel scan limit
- `sizeTallyEnabled` bool (default true) - show size tallies
- `largeFileThresholdGB` float (default 100) - large file alert threshold
- `cleanBatchSize` int (default 50) - max items per cleanup batch
- `aiAnalysisEnabled` bool (default false) - per-item AI categorization
- `aiModelTier` string (default "auto") - cheap/fast/expensive/reasoning
- `offlineMode` bool (default true) - AI analysis offline only
- `performanceReportEnabled` bool (default false) - disk growth reports
- `diskSnapshotDays` int (default 7) - snapshot retention for comparison
- `autoExcludeRunning` bool (default true) - exclude running tool caches
- `cleanupBatchDelaySeconds` int (default 500) - batch execution delay
- `budgetEnabled` bool (default true) - global budget enforcement
- `budgetNotifyThresholdPct` int (default 80) - budget notification threshold

#### Phase 1C: AI Partition (~15 fields to add)
- `agentCoverageEnabled` bool (default false) - AI agent data coverage
- `agentDataTypes` string array - session/convo/worktrees/logs/images/models
- `agentRecencyHours` int (default 24) - agent data recency window
- `agentReserveHours` int (default 2) - reserve for active agent data
- `aiAnalysisPerItem` bool (default false) - AI categorize each cleanup item
- `aiExcludeProtected` bool (default true) - never AI-suggest protected
- `skillIntegrationEnabled` bool (default false) - sansheng-style skill detection
- `skillDetectedTools` string array - tools detected by skill
- `skillAutoReview` bool (default false) - auto-review new habits
- `skillReviewWindowDays` int (default 7) - review window for new habits
- `skillGrantDeleteAuth` bool (default false) - grant delete auth after review
- `largeFileAIAnalysis` bool (default false) - AI on large files
- `modelWeightDetection` bool (default true) - detect model weights
- `sharingBlobDetection` bool (default true) - detect shared blobs
- `aiAnalysisOfflineOnly` bool (default true) - offline-first AI analysis

### 2. Settings Struct Merge

Add new fields to `internal/services/settings.go` `Settings` struct, grouped with comments:

```go
// Safety
protectCloudDisks            bool   `json:"protectCloudDisks"`
protectSystemTree            bool   `json:"protectSystemTree"`  
protectUserDirs              bool   `json:"protectUserDirs"`
recencyWindowHours           int    `json:"recencyWindowHours"`
reserveWindowHours           int    `json:"reserveWindowHours"`
sensitiveConfirmRequired     bool   `json:"sensitiveConfirmRequired"`
cloudDiskPaths               []string `json:"cloudDiskPaths"`
systemTreePaths              []string `json:"systemTreePaths"`
userDirRedLines              []string `json:"userDirRedLines"`
protectedBasenames           []string `json:"protectedBasenames"`
protectedExtensions          []string `json:"protectedExtensions"`
allowMeasureOnly             bool   `json:"allowMeasureOnly"`
budgetMaxItems               int    `json:"budgetMaxItems"`
budgetMaxBytes               int64  `json:"budgetMaxBytes"`
budgetMaxSensitive           int    `json:"budgetMaxSensitive"`

// Performance
autoScanEnabled              bool   `json:"autoScanEnabled"`
scanFrequency                string `json:"scanFrequency"`
maxConcurrentScans           int    `json:"maxConcurrentScans"`
sizeTallyEnabled             bool   `json:"sizeTallyEnabled"`
largeFileThresholdGB         float64 `json:"largeFileThresholdGB"`
cleanBatchSize               int    `json:"cleanBatchSize"`
aiAnalysisEnabled            bool   `json:"aiAnalysisEnabled"`
aiModelTier                  string `json:"aiModelTier"`
offlineMode                  bool   `json:"offlineMode"`
performanceReportEnabled     bool   `json:"performanceReportEnabled"`
diskSnapshotDays             int    `json:"diskSnapshotDays"`
autoExcludeRunning           bool   `json:"autoExcludeRunning"`
cleanupBatchDelaySeconds     int    `json:"cleanupBatchDelaySeconds"`
budgetEnabled                bool   `json:"budgetEnabled"`
budgetNotifyThresholdPct     int    `json:"budgetNotifyThresholdPct"`

// AI
agentCoverageEnabled          bool   `json:"agentCoverageEnabled"`
agentDataTypes               []string `json:"agentDataTypes"`
agentRecencyHours            int    `json:"agentRecencyHours"`
agentReserveHours            int    `json:"agentReserveHours"`
aiAnalysisPerItem             bool   `json:"aiAnalysisPerItem"`
aiExcludeProtected           bool   `json:"aiExcludeProtected"`
skillIntegrationEnabled       bool   `json:"skillIntegrationEnabled"`
skillDetectedTools            []string `json:"skillDetectedTools"`
skillAutoReview              bool   `json:"skillAutoReview"`
skillReviewWindowDays        int    `json:"skillReviewWindowDays"`
skillGrantDeleteAuth          bool   `json:"skillGrantDeleteAuth"`
largeFileAIAnalysis           bool   `json:"largeFileAIAnalysis"`
modelWeightDetection         bool   `json:"modelWeightDetection"`
sharingBlobDetection         bool   `json:"sharingBlobDetection"`
aiAnalysisOfflineOnly         bool   `json:"aiAnalysisOfflineOnly"`
```

### 3. Defaults Migration

In `services/settings.go` `LoadSettings()`, ensure all new fields have defaults:

```go
func (s *SettingsService) LoadSettings() Settings {
    raw, err := os.ReadFile(s.path)
    if err != nil {
        return Settings{SettingsVersion: 2, ...defaults...}
    }
    var s Settings
    json.Unmarshal(raw, &s)
    s.applyV2Defaults()  // sets new fields to defaults if missing
    s.SettingsVersion = 2
    return s
}
```

### 4. Frontend: SettingsView.tsx Partitions

Expand the 5 existing partitions into 8 with 3 new ones:

**New partition structure** (8 total):
1. General (existing)
2. Clean (existing)
3. Notification (existing)
4. Rules (existing)
5. Advanced (existing)
6. **Safety** (NEW) - protected paths, recency windows, risk config
7. **Performance** (NEW) - budget, size tallies, scheduling
8. **AI** (NEW) - agent coverage, AI analysis settings, skill integration

Each partition gets:
- Toggle switches for boolean settings
- Input fields for string/array settings
- Sliders for numeric settings
- Preview of what's protected/configurable

### 5. Agent Coverage: Move from Protected to 3-Layer

**Current**: `~/.claude/projects` and `~/.codex/sessions` are whole-protected in agents.toml

**Needed**: Per-data-type optional coverage, default OFF, 3-layer protection:

| Data Category | Recency Window | Reserve Window | Explicit Open Switch |
|---|---|---|---|
| Session transcripts | ✅ 24h protected | ✅ 2h reserve | ❌ never preselected |
| Conversation databases | ✅ 24h protected | ✅ 2h reserve | ❌ never preselected |
| Agent worktrees | ✅ 24h protected | ✅ 2h reserve | ❌ never preselected |
| Tool logs | ✅ 24h protected | ✅ 2h reserve | ❌ never preselected |
| Generated images | ✅ 24h protected | ✅ 2h reserve | ❌ never preselected |
| Model measurements | ✅ measure_only | ✅ reserve | ❌ never preselected |

**Implementation**: Remove `~/.claude/projects` and `~/.codex/sessions` from rule-level `protected` in agents.toml, add them as data-type configs in Settings safety partition with 3-layer protection.

### 6. Clean Batch Gate / Refcheck Expansion

Extend `refcheck.Consumer` to detect more code/config references:

- Add `Evidence` field: `file:line` locations
- Unknown paths: only show size, never offer for cleanup
- Known paths: show recovery guidance alongside size
- Consumer detects: git repo references, config file imports, module dependencies

### 7. Policy Verdict Downgrade

Add `VerdictNeedsReview` downgrade logic when:
- Budget or recency conditions trigger
- Items are "not preselected" but user can opt-in
- Safety verdict becomes "needs review" instead of auto-selected

### 8. Cross-Platform Protected Paths Expansion

Add to `internal/core/safety/safety.go`:

```go
// Cloud disk user data red lines (macOS example)
var CloudDiskPaths = []string{
    "/Users/username/OneDrive",
    "/Users/username/Dropbox", 
    "/Users/username/Google Drive",
}

// System tree red lines
var SystemTreePaths = []string{
    "/System",
    "/System/Library", 
    "/Library/System",
    "/Library/Extensions",
}

// User directory red lines
var UserDirRedLines = []string{
    "/Users/username/Library/Keychains",
    "/Users/username/Library/Group Containers/*/com.apple",
    "/Users/username/Library/Wallet",
}
```

### 9. Services Wiring

Wire new services in `internal/app/app.go` on startup:
- Initialize SettingsService with v2 defaults
- Initialize Budget-aware Authorizer
- Initialize Safety Policy with expanded paths
- Initialize AI analysis service (optional, offline-first)

### 10. Not Recommended for Integration (confirmed)

| Project | Why Not |
|---|---|
| **qclaw** (Q synthesizer) | Hard delete + recycle bin clearing - violates trash-first policy |
| **skillhub-ref** | Non-cleaner functionality - outside scope |
| **c-ai-** | Redundant with 390/CZ - already covered |
| **S3 (Windows 3-tier)** | CachePal has finer-grained models already |
| **S2 (performance redundant guard)** | Only extract description, no code integration |
| **S3 reference** | Documentation only, not code integration |

---

## 📊 Progress Summary

| Category | Total Items | ✅ Done | 📋 Remaining |
|---|---|---|---|
| Core Infrastructure | 8 | 8 (100%) | 0 |
| Settings Expansion | 45 | 0 (0%) | 45 |
| Frontend Partitions | 8 | 5 (63%) | 3 new |
| Agent Coverage | 6 data types | 0 (0%) | 6 configs |
| Clean Batch Gate | 3 aspects | 0 (0%) | full implementation |
| Policy Verdict | 1 feature | 1 (100%) | verdict downgrade wiring |
| Protected Paths | 3 categories | 0 (0%) | expand paths |
| Cross-Platform | 3 OS | macOS ready | Windows/Linux parity |

**Estimated effort**: 2 weeks for Settings + frontend, 1 week for agent coverage, 1 week for testing.

---

## 🎯 Next Immediate Steps

1. **Add 45 Settings fields** to `internal/services/settings.go` struct
2. **Add defaults migration** in `LoadSettings()` 
3. **Expand SettingsView.tsx** with 3 new partitions (Safety/Performance/AI)
4. **Update agents.toml** to move Claude/Codex from protected to 3-layer coverage
5. **Wire services** in `internal/app/app.go`
6. **Run tests** and verify migration works

This checklist covers everything needed to complete the integration plan from the DESIGN.md constraints and reference implementation analysis.