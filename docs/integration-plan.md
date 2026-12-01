# CachePal Integration Plan: Reference Implementation Matrix & Design Specification

**Generated**: 2026-12-01  
**Status**: Phase 1 complete - reference extraction; Phase 2: implementation planning

---

## 1. Reference Implementation Matrix

### 1.1 Risk Model Comparison

| Risk Level | CachePal (Core) | Cleanzo | MangoDisk | Purrge | Sansheng | LightC | DSH-clean-mac |
|---|---|---|---|---|---|---|---|
| **protected** | ✅ config/keys/plugins/active version | ✅ protected home dirs | ✅ system/db protect | ✅ settings/sign-in/skills/plugins | ✅ AI tool configs | ⚠️ registry protect | ✅ PathGuard + system protect |
| **sensitive** | ✅ session history/local models | ⚠️ sensitive/optional distinction | ✅ model weights measure_only | ✅ conversation history | ✅ AI convo records | ✅ session history | ⚠️ 24h recency guard |
| **regret** | ✅ cheaply regenerated | ⚠️ not explicit | ✅ generated images | ✅ regrows/loses little | ✅ project mid-thumbnails | ✅ rebuildable caches | ✅ temp/log files |
| **confirm** | ✅ logs/old versions/ temp | ✅ AI residue categories | ✅ leftovers | ⚠️ logs/cache offered | ✅ temp/cache files | ✅ orphaned registry | ✅ logs/old versions |
| **safe** | ✅ auto-regenerates | ✅ pure cache | ✅ auto-rebuild | ✅ logs/caches preselected | ✅ pure cache | ✅ temporary files | ✅ caches without protection |
| **unknown** | ❌ listed but never offered | ✅ unknown listed with size | ✅ unrecognized | ⚠️ listed but protected | ✅ unrecognized | ⚠️ no explicit | ⚠️ unknown rows listed |
| **measure_only** | ⚠️ needs second confirm | ❌ not explicit | ✅ model weights/shared blobs | ❌ not explicit | ⚠️ measure semantics | ⚠️ AI model storage | ❌ not explicit |

### 1.2 Key Architectural Patterns

| Pattern | CachePal | Cleanzo | MangoDisk | Purrge | Sansheng | LightC | DSH |
|---|---|---|---|---|---|---|---|
| **Risk-driven selection** | ✅ core semantic | ✅ explicit levels | ✅ risk tags per item | ✅ safety levels | ✅ AI-aware categories | ✅ safety indicators | ✅ PathGuard enforced |
| **Trash-first policy** | ✅ mandatory | ✅ always trash | ✅ always trash | ✅ user approval first | ✅ preview + confirm | ✅ recycle bin | ✅ mandatory trash |
| **Identity/TOCTOU guard** | ✅ verified paths | ✅ re-verify before delete | ✅ path validation | ✅ running process guard | ✅ preview before delete | ✅ pre-check | ✅ PathGuard enforced |
| **Recency protection** | ✅ 24h window | ✅ similar concept | ⚠️ not explicit | ✅ recent items protected | ✅ idle days tracking | ✅ time-based | ⚠️ not explicit |
| **Clone-aware cleanup** | ❌ not implemented | ✅ reclaimTally shared blocks | ⚠️ not explicit | ❌ not explicit | ❌ not explicit | ❌ not explicit | ❌ not implemented |
| **Budget/accounting** | ⚠️ planned not implemented | ✅ size limits per category | ⚠️ not explicit | ❌ not explicit | ❌ not explicit | ❌ not explicit | ❌ not implemented |
| **History/records** | ✅ clean history | ✅ clean_history.go | ✅ operation records | ✅ not explicit | ✅ triage scripts | ✅ not explicit | ✅ operations.log |
| **Platform coverage** | macOS/Win | ✅ macOS/Win/Linux | ✅ macOS/Win/Linux (Tauri) | ✅ macOS/Windows | ✅ macOS only | ✅ Windows | ✅ macOS + Windows/Linux |

### 1.3 Data Categories Across References

| Category | CachePal | Cleanzo | MangoDisk | Purrge | Sansheng | LightC | DSH |
|---|---|---|---|---|---|---|---|
| **AI tool caches** | ✅ Claude/Codex/Ollama | ✅ Claude/Codex/Ollama/LM | ✅ all AI models | ✅ Claude/Codex | ✅ Codex/Claude Code | ✅ Claude/Codex/Cursor | ✅ AI tool caches |
| **Package manager caches** | ✅ npm/pip/go/bun | ✅ npm/pip/go/cargo/bun | ✅ package managers | ✅ not explicit | ✅ not explicit | ✅ npm/pip/uv/yarn | ✅ not explicit |
| **Browser caches** | ✅ | ✅ | ✅ | ✅ | ⚠️ not explicit | ✅ | ✅ |
| **System temp/log** | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| **Social/Downloader cache** | ❌ | ❌ | ❌ | ⚠️ WeChat/QQ/DingTalk | ❌ | ✅ WeChat/QQ/DingTalk/Lark | ✅ |
| **Build artifacts** | ✅ | ✅ | ✅ | ❌ | ✅ scripts/triage | ✅ | ✅ |
| **AI model weights** | ✅ measure_only | ✅ Ollama/HF/LM Studio | ✅ model blobs | ⚠️ AI model storage | ✅ not explicit | ✅ AI model storage | ❌ |
| **Generated images** | ⚠️ regret category | ✅ not explicit | ✅ generated files | ✅ not explicit | ✅ generated images | ✅ not explicit | ❌ |
| **Session history** | ✅ sensitive | ✅ sensitive conversation | ⚠️ not explicit | ✅ conversation history | ✅ AI conversation records | ⚠️ not explicit | ⚠️ protected |
| **Project mid-thumbs** | ❌ | ❌ | ❌ | ❌ | ✅ project intermediates | ❌ | ❌ |
| **Registry/Windows system** | ❌ (macOS focus) | ❌ | ❌ | ✅ not explicit | ❌ | ✅ registry+slim | ✅ not explicit |
| **Process running guard** | ✅ guard/agent.go | ✅ running process check | ✅ not explicit | ✅ running process guard | ⚠️ not explicit | ❌ | ✅ process service |

---

## 2. CachePal Gap Analysis

Based on the DESIGN.md constraints and reference implementations, here are the specific gaps and planned additions:

### 2.1 Already Implemented (Design Compliant)
- ✅ 7-level Risk model with domain-enforced Selectable/DefaultSelected
- ✅ Trash + TOCTOU + undo pipeline
- ✅ ProtectedNames/Extensions + 24h recency + symlink jail
- ✅ TOML declarative rules + custom rules directory
- ✅ CLI: scan/clean/schema/version
- ✅ Settings with DefaultSettings merge
- ✅ Process veto (guard/agent.go)
- ✅ Clean history tracking
- ✅ 5 frontend partitions (general/clean/notification/rules/advanced)

### 2.2 Gap: AI Agent Deep Coverage
**Current**: `agents.toml` only has Claude logs, Codex cache, Ollama measure_only; `~/.claude/projects`/`~/.codex/sessions` are whole-protected

**Needed**: Per-data-type optional coverage with 3-layer protection:
1. **Recency window** (default 24h protected)
2. **Explicit open switch** per data category
3. **Reserve window** for actively used items

**Data categories to offer** (default OFF, never preselected):
- Session transcripts (per-project or per-month with 24h recent exclusion)
- Conversation databases (same 24h guard)
- Agent worktrees (one-by-one, never preselected)
- Tool logs (per-tool categorization)
- Generated images per tool
- Model measurements (already measure_only semantics)

**Implementation**: Move `~/.claude/projects` and `~/.codex/sessions` from rule-level `protected` to "recency + reserve window + explicit open switch" three-layer protection. Keep config/credentials/keys/plugins/active version under hard protection.

### 2.3 Gap: Protected Paths Expansion
**Current**: Unix-protected dirs (~/Library/Containers, /Library, /Desktop, /Documents, etc.)

**Needed**: Add cloud disk / system tree / user directory red lines

**New protected paths**:
- **Cloud disks**: OneDrive, Dropbox, Google Drive (user data subfolders)
- **System tree**: /System, /System/Library, /Library/System (macOS); C:\Windows, C:\Program Files (Windows)
- **User directory red lines**: ~/Library/Keychains, ~/Library/Group Containers/*/com.apple*, Apple Wallet data
- **Credential files**: *.keychain, *.p12, *.pfx, *.jks, credential .env files

### 2.4 Gap: Budget/Accounting
**Current**: `CapDeleteSensitive` capability only; no budget enforcement

**Needed**: Per-run budget limiting total items/bytes

**Implementation**:
- Add `Budget` struct with `MaxItems`, `MaxBytes`, `MaxSensitive`
- Budget is "fourth gate" after risk + safety + policy
- If exceeded, items are skipped with "budget exceeded" reason
- Default: 0 (no limit) for first release; configurable per-settings

### 2.5 Gap: Policy Verdict Downgrade
**Current**: `CapDeleteSensitive` allows cleanup without explicit user confirm

**Needed**: `VerdictNeedsReview` downgrades sensitive items to "not preselected"

**Implementation**:
- Add `VerdictNeedsReview` to safety verdict types
- When budget or recency conditions trigger, verdict becomes "needs review"
- Frontend: show as unchecked, requires user to explicitly opt-in
- Policy layer: `requireSensitiveConfirm` gate

### 2.6 Gap: Clean Batch Gate / Reference Check
**Current**: refcheck exists but limited scope

**Needed**: Expanded reference check with consumer evidence

**Implementation**:
- Extend `refcheck.Consumer` to detect more code/config references
- Add `Evidence` field: file:line locations
- Unknown paths: only show size, never offer for cleanup
- Known paths: show recovery guidance alongside size

### 2.7 Gap: Services Layer Expansion
**Current**: settings/disk/autostart/notify/i18n/autoscan (scan+notify only)

**Needed**: Full services expansion

**New services**:
1. **Scheduler**: automatic scheduled scanning (daily/weekly), default closed
2. **AI analysis**: per-item AI categorization (optional, offline by default)
3. **Skills/large file service**: integrate sansheng-style AI tool detection
4. **Large file threshold**: size-based filtering with tallies

### 2.8 Gap: Frontend Partitions
**Current**: 5 partitions (general/clean/notification/rules/advanced)

**Needed**: 3 new partitions for safety/performance/AI

**New frontend structure**:
```
SettingsView.tsx partitions:
1. General (existing)
2. Clean (existing) 
3. Notification (existing)
4. Rules (existing)
5. Advanced (existing)
6. **Safety** (NEW) - protected paths, recency windows, risk config
7. **Performance** (NEW) - budget, size tallies, scheduling
8. **AI** (NEW) - agent coverage, AI analysis settings, skill integration
```

### 2.9 Gap: Not Recommended for Integration
Based on the design doc §6 and reference evaluation:

- ❌ **Q (qclaw)**: Hard delete + recycle bin clearing - violates CachePal's trash-first policy
- ❌ **SH (skillhub-ref)**: Non-cleaner functionality - outside scope
- ❌ **c-ai**: Covered by 390/CZ - redundant
- ❌ **S3 (Windows 3-tier)**: CachePal has finer-grained models already
- ⚠️ **S2 (performance redundant guard)**: Only extract the four-element description, no direct integration
- ⚠️ **S3 reference**: Only as documentation, not code integration

---

## 3. Implementation Roadmap

### Phase 1: Core Infrastructure (Weeks 1-2)
- [ ] Extend `internal/core/rule` with new risk categories if needed
- [ ] Expand `internal/core/safety` protected paths (cloud disks, system trees)
- [ ] Implement `Budget` struct in `internal/policy`
- [ ] Add `VerdictNeedsReview` to safety verdict types
- [ ] Update `internal/services/settings.go` with ~45 new fields

### Phase 2: AI Agent Coverage (Weeks 2-3)
- [ ] Move `~/.claude/projects`/`~/.codex/sessions` from protected to recency/reserve/w switch
- [ ] Add per-data-type configuration in settings
- [ ] Implement recency window calculation (24h default)
- [ ] Add reserve window for active projects
- [ ] Frontend: Safety partition UI

### Phase 3: Services &Scheduler (Weeks 3-4)
- [ ] Implement scheduler service (daily/weekly, default off)
- [ ] Add AI analysis service (optional, offline-first)
- [ ] Integrate skills/large file detection (sansheng-inspired)
- [ ] Frontend: Performance + AI partitions

### Phase 4: Frontend Integration (Weeks 4-5)
- [ ] Expand SettingsView.tsx with 3 new partitions
- [ ] Update settings schema with new fields
- [ ] Wire new services to frontend controls
- [ ] Settings migration from v1 to v2

### Phase 5: Testing & Polish (Weeks 5-6)
- [ ] Unit tests for new safety paths
- [ ] Integration tests for budget enforcement
- [ ] Performance testing of AI analysis (offline fallback)
- [ ] Cross-platform testing (macOS primary, Windows/Linux secondary)

---

## 4. Frontend Design Details

### 4.1 Settings Schema Expansion

Add to `Services/SettingsService` approximately 45 new fields across 3 partitions:

**Safety Partition** (~15 fields):
- `protectCloudDisks` (bool) - protect OneDrive/Dropbox/Google Drive user data
- `protectSystemTree` (bool) - protect /System and system folders
- `protectUserDirs` (bool) - protect key user directory subtrees
- `recencyWindowHours` (int, default 24) - protection window
- `reserveWindowHours` (int, default 2h) - reserve for active items
- `sensitiveConfirmRequired` (bool, default true) - explicit confirm for sensitive
- `cloudDiskPaths` (string array) - custom cloud disk paths
- `systemTreePaths` (string array) - custom system tree paths
- `userDirRedLines` (string array) - user dir red line patterns
- `protectedBasenames` (string array) - additional protected basenames
- `protectedExtensions` (string array) - additional protected extensions
- `allowMeasureOnly` (bool, default false) - allow measure-only cleanup
- `budgetMaxItems` (int, default 0 = unlimited) - max items per run
- `budgetMaxBytes` (int64, default 0 = unlimited) - max bytes per run

**Performance Partition** (~15 fields):
- `autoScanEnabled` (bool, default false) - scheduled scanning
- `scanFrequency` (string, default "weekly") - daily/weekly/monthly
- `maxConcurrentScans` (int, default 2) - parallel scan limit
- `sizeTallyEnabled` (bool, default true) - show size tallies
- `largeFileThresholdGB` (float, default 100) - large file alert threshold
- `cleanBatchSize` (int, default 50) - max items per cleanup batch
- `aiAnalysisEnabled` (bool, default false) - per-item AI categorization
- `aiModelTier` (string, default "auto") - cheap/fast/expensive/reasoning
- `offlineMode` (bool, default true) - AI analysis offline only
- `performanceReportEnabled` (bool, default false) - disk growth reports
- `diskSnapshotDays` (int, default 7) - snapshot retention for comparison
- `autoExcludeRunning` (bool, default true) - exclude running tool caches
- `cleanupBatchDelaySeconds` (int, default 500) - batch execution delay

**AI Partition** (~15 fields):
- `agentCoverageEnabled` (bool, default false) - AI agent data coverage
- `agentDataTypes` (string array) - session/convo/worktrees/logs/images/models
- `agentRecencyHours` (int, default 24) - agent data recency window
- `agentReserveHours` (int, default 2) - reserve for active agent data
- `aiAnalysisPerItem` (bool, default false) - AI categorize each cleanup item
- `aiExcludeProtected` (bool, default true) - never AI-suggest protected
- `skillIntegrationEnabled` (bool, default false) - sansheng-style skill detection
- `skillDetectedTools` (string array) - tools detected by skill
- `skillAutoReview` (bool, default false) - auto-review new habits
- `skillReviewWindowDays` (int, default 7) - review window for new habits
- `skillGrantDeleteAuth` (bool, default false) - grant delete auth after review
- `largeFileAIAnalysis` (bool, default false) - AI on large files
- `modelWeightDetection` (bool, default true) - detect model weights
- `sharingBlobDetection` (bool, default true) - detect shared blobs
- `aiAnalysisOfflineOnly` (bool, default true) - offline-first AI analysis

### 4.2 New Frontend Partitions UI

**Safety Partition**:
- Toggle switches for each protection category
- Path input fields for custom red lines
- Recency/reserve window sliders
- Budget configuration
- Preview of what's protected

**Performance Partition**:
- Auto scan enable/frequency selector
- Size tally on/off
- Large file threshold input
- Batch size and delay controls
- Disk snapshot management
- Performance reports toggle

**AI Partition**:
- Agent coverage enable/disable
- Data type checkboxes with recency/reserve
- AI per-item analysis enable/disable
- Skill integration toggle
- AI model/blob detection options
- Offline mode switch

---

## 5. Technical Specifications

### 5.1 Go Module Changes

**New packages needed**:
- `internal/core/sysmaint/` - system maintenance services (process, startup, uninstall)
- `internal/services/scheduler/` - scheduled scanning service
- `internal/services/aianalysis/` - per-item AI analysis
- `internal/services/skills/` - skill/large file detection

**Modified packages**:
- `internal/core/rule/` - expand risk categories or add sub-risk
- `internal/core/safety/` - expand protected paths, add VerdictNeedsReview
- `internal/policy/` - add Budget struct, verdict types
- `internal/services/settings.go` - expand Settings struct (~45 fields)
- `internal/app/` - wire new services on startup

### 5.2 Settings Migration v1 → v2

```go
// In LoadSettings, merge defaults over existing, mark as v2
func (s *SettingsService) LoadSettings() Settings {
    raw, err := os.ReadFile(s.path)
    if err != nil {
        return Settings{SettingsVersion: 1, ...defaults...}
    }
    var s Settings
    json.Unmarshal(raw, &s)
    // Ensure all new fields have defaults
    s.applyV2Defaults()
    s.SettingsVersion = 2
    return s
}
```

### 5.3 Safety Path Expansion

```go
// In internal/core/safety/protected.go, add:
var CloudDiskPaths = []string{
    "/Users/username/OneDrive",
    "/Users/username/Dropbox", 
    "/Users/username/Google Drive",
}

var SystemTreePaths = []string{
    "/System",
    "/System/Library",
    "/Library/System",
    "/Library/Extensions", // kexts
}

var UserDirRedLines = []string{
    "/Users/username/Library/Keychains",
    "/Users/username/Library/Group Containers/*/com.apple",
    "/Users/username/Library/Wallet",
}

// In Judge, check these lists with exact/prefix matching
```

### 5.4 Budget Enforcement

```go
// In Authorizer, add budget check after safety check
func (a *Authorizer) checkBudget(c *Candidate) bool {
    if a.budget.MaxItems > 0 && a.itemCount >= a.budget.MaxItems {
        return false
    }
    if a.budget.MaxBytes > 0 && a.freedBytes + c.Size > a.budget.MaxBytes {
        return false
    }
    if a.budget.MaxSensitive > 0 && c.Risk == rule.RiskSensitive && 
       a.sensitiveCount >= a.budget.MaxSensitive {
        return false
    }
    return true
}
```

### 5.5 AI Analysis Service (Optional)

```go
// Internal AI analysis - offline-first, no external API by default
type AIAnalysis struct {
    model    string     // which local model to use
    offline  bool       // use offline categorization
    cached   map[string]Result // cache results
}

func (a *AIAnalysis) Analyze(path string, info fs.FileInfo) (Risk, string) {
    // Use local classification rules first
    // Fall back to local LLM if available and offline=True
    // If no model or online required, return RiskUnknown with size only
}
```

### 5.6 Skills Integration (Sansheng-inspired)

```go
// Detect AI tools and their data patterns
type SkillDetector struct {
    tools map[string]ToolProfile
}

type ToolProfile struct {
    Name      string
    Folders   []string     // typical cache folders
    Patterns  []string     // file patterns
    Recency   time.Duration // recency window
    Safe      bool         // automatically safe
}

func (d *SkillDetector) Scan() []DetectedItem {
    // Scan known tool directories
    // Return items with: ID, Name, Size, Risk, Recovery, Tool, Project
    // Never preselect for deletion
    // Report new patterns for user review
}
```

---

## 6. Cross-Reference: How Each Reference Addresses the Gaps

| Gap | Cleanzo | MangoDisk | Purrge | Sansheng | LightC | DSH |
|---|---|---|---|---|---|---|
| **Risk model** | 5-level + unknown | Not explicit | 3-level safety | AI-aware categories | Safety indicators | PathGuard |
| **Trash policy** | Always trash | Always trash | User approval first | Preview + confirm | Recycle bin | Mandatory trash |
| **Identity guard** | TOCTOU + re-verify | Path validation | Running process guard | Preview before delete | Pre-check | PathGuard enforced |
| **Recency protection** | Similar concept | Not explicit | Recent items protected | Idle days tracking | Time-based | Not explicit |
| **Clone-aware** | ✅ reclaimTally | Not explicit | Not explicit | Not explicit | Not explicit | Not implemented |
| **Budget/accounting** | Not explicit | Not explicit | Not explicit | Not explicit | Not explicit | Not implemented |
| **History/records** | ✅ clean_history.go | Operation records | Not explicit | Triage scripts | Not explicit | ✅ operations.log |
| **Agent coverage** | ❌ only measure_only | ❌ not explicit | ✅ conversation history | ✅ AI tool recognition | ⚠️ not explicit | ⚠️ not explicit |
| **Protected expansion** | ✅ platform paths | ✅ system/db protect | ✅ settings/sign-in/skills | ✅ script-protected | ✅ registry protect | ✅ system protect |
| **Scheduler** | ❌ not explicit | ❌ not explicit | ❌ not explicit | ❌ not explicit | ❌ not explicit | ❌ not explicit |
| **AI per-item analysis** | ❌ not explicit | ❌ not explicit | ❌ not explicit | ⚠️ skill-based | ⚠️ not explicit | ❌ not explicit |
| **Skills integration** | ❌ not explicit | ❌ not explicit | ❌ not explicit | ✅ central feature | ⚠️ not explicit | ❌ not explicit |

---

## 7. Success Metrics

After integration, CachePal should achieve:

1. **✅ AI Agent Coverage**: Per-data-type optional coverage, default OFF, 3-layer protection (recency + reserve window + explicit switch)

2. **✅ Protected Paths**: Cloud disks + system trees + user dir red lines all enforced at domain layer

3. **✅ Budget Enforcement**: Per-run item/byte limits with graceful skip and reporting

4. **✅ Policy Verdict**: Sensitive items downgraded to "needs review" unless explicitly confirmed

5. **✅ Clean Batch Gate**: Reference checking with file:line evidence for code/config references

6. **✅ Services Layer**: Scheduler + AI analysis + skills detection, all default-off

7. **✅ Frontend**: 8 partitions (3 new: Safety/Performance/AI) with full configuration UI

8. **✅ Not Violating Constraints**: No hard deletes, no recycle bin clearing, no system optimization, no default preselection

9. **✅ Cross-Platform**: macOS primary with Windows/Linux parity for package manager and browser cache

10. **✅ Performance**: No noticeable overhead when features disabled; AI analysis offline-first with clear opt-in

---

## 8. References & Related

- **DESIGN.md** - Core design constraints (7 risk levels, trash-first, domain-enforced)
- **cache-cleanup-comparison.md** - Reference project analysis and source attribution
- **cache-cleanup-integration-design.md** - Previous integration decisions and P0-P3 items
- **sysmaint-design.md** - System maintenance module design (already M1-M6 implemented)
- **Reference projects**: cleanzo, mangodisk, purrge, sansheng-disk-cleanup, light-c, dsh-clean-mac, cx-clear
- **Agent SDK patterns**: how other projects structure AI tool detection and cleanup