# PureMac vs CachePal: Feature Comparison & Opportunities

## Overview

| Aspect | PureMac | CachePal |
|--------|---------|----------|
| **Primary Focus** | General Mac system maintenance & cleanup | Developer tooling & AI agent cache management |
| **Platform** | macOS-only | Cross-platform (macOS, Windows, Linux via Go) |
| **Architecture** | Swift/Native macOS | Go + Wails3 + React/TypeScript |
| **Target Users** | General Mac users, power users | Developers, AI tool users, power users |
| **Update Model** | App Store + Sparkle updates | GitHub releases, online update checks |

---

## PureMac Features That CachePal Can Learn From

### 1. Scheduled Scans with User Consent

**PureMac approach:**
- `SchedulerService` with `UserDefaults`-based config persistence
- Consent gating: `consentKey` checks before enabling scheduled scans
- `ScheduleConfig` struct with `isEnabled`, `interval`, `nextRunDate`
- `start()`/`stop()` methods managing a `Timer` on `RunLoop.main`
- Onboarding flow: checks `PureMac.OnboardingComplete` flag
- `setTrigger()` callback pattern for when scheduled scan fires

**CachePal opportunity:**
- Add scheduler/recurring scan capability
- User consent flow for recurring cleanup
- Config persistence across app launches
- Timer-based or cron-based recurring cleanup tasks

### 2. Full Disk Access (FDA) Detection & Request

**PureMac approach:**
- `FullDiskAccessManager` with real-file-probe technique
- Probes: `/Library/Application Support/com.apple.TCC/TCC.db`, `Safari/CloudTabs.db`, `Mail` library
- `canActuallyRead()` performs actual read syscall so OS registers the app
- Distinguishes from `isReadableFile`/`fileExists` which short-circuit before TCC fires
- Clear explanation of why FDA is needed (TCC-protected folders: `~/Library/Mail`, `~/Library/Safari`, `/Library/Application Support/com.apple.TCC`)

**CachePal opportunity:**
- Add FDA detection before aggressive cache cleaning
- FDA request UI explaining which folders would be accessible
- Graceful degradation when FDA not granted (skip certain clean operations)
- Educational tooltip about macOS security permissions

### 3. Performance Inspector with Startup Item Analysis

**PureMac approach:**
- `PerformanceStartupItem` struct with `label`, `program`, `arguments`, `sourceURL`, `domain`, `isDisabled`, `triggers`
- Three domains: `userAgent`, `systemAgent`, `systemDaemon`
- `PerformanceInspection` struct combining startup items, snapshots, and issues
- `PerformanceInspectorError` with meaningful error types
- Property list parsing for startup items
- `PerformanceSnapshot` with `timeMachine`, `systemUpdate`, `local` kinds

**CachePal opportunity:**
- Add startup item monitoring for developer tools
- Detect when Claude/Codex/Ollama agents are running
- Show system performance impact of cached data
- Guide users to close unnecessary processes before cleanup

### 4. Binary Thinner (Remove Unused Architectures)

**PureMac approach:**
- `BinaryThinner` class that removes unused macOS architectures from apps
- Part of the `CleaningEngine` pipeline
- Safe path checking, symlink detection, TOCTOU protection
- Shows before/after size savings

**CachePal opportunity:**
- Add binary thinning for downloaded developer tools
- Remove unused Swift/Go architectures from cached binaries
- Size optimization for cached build artifacts

### 5. Permission-Coordinated Cleaning

**PureMac approach:**
- `CleaningEngine` with multiple protection layers:
  - Allow-listed roots (symlink-resolved)
  - Binary thickness checks
  - Dev tool environment detection
  - SIP-protected path detection
  - Tool-busy detection (uv cache locked, Gradle running)
  - Admin-privileged second pass for root-owned items
  - `requiresAdmin` tracking for items needing elevated privileges

**CachePal opportunity:**
- Add similar protection layers for developer cache paths
- Detect when package managers (npm, pip, uv, Go) are running
- Admin privilege prompts for system-level cache paths
- "Requires admin" tracking for items needing sudo

### 6. Duplicate Photo Finder with Pixel Comparison

**PureMac approach:**
- Dedicated duplicate photo detection with pixel-level comparison
- Visual preview in results
- Selective deletion with preview

**CachePal opportunity:**
- Could add for completeness, though less critical for developer tools
- Maybe for finding duplicate downloaded assets, test fixtures, etc.

### 7. Smart Scan Categories

**PureMac approach:**
- System junk detection
- Large file identification
- Node module detection
- Universal binary detection
- Language file detection (localizations)

**CachePal opportunity:**
- Add developer-specific smart scan categories:
  - Cache size by type (agent cache, package manager, browser)
  - Language runtime caches (Python, Node, Ruby, Java)
  - Build artifact age detection
  - Stale dependency detection

### 8. Storage Explorer by Category

**PureMac approach:**
- Browser storage explorer
- Large file browser
- Category-based viewing

**CachePal opportunity:**
- Enhance existing storage visualization
- Add developer tool-specific categories
- Better size breakdown by cache type

### 9. Undo/Redo with Trash Integration

**PureMac approach:**
- Tracked trash moves with `TrackedTrashMove`
- `putBack()` recovery mechanism
- Distinguishes recoverable trash moves from irreversible removals
- Records `trashedPaths` for user recovery

**CachePal opportunity:**
- CachePal already has undo/redo, but PureMac's approach with `TrackedTrashMove` provides:
  - Better recovery tracking
  - Explicit distinction between trash and permanent deletion
  - Origin path preservation for put-back

### 10. Permission-Gated Cleaning Pipeline

**PureMac approach:**
- `pathAccepted` check via `isSafeToDelete(item:resolvedPath:)`
- Symlink safety checks
- Re-resolution before delete (TOCTOU protection)
- Unexpected symlink detection
- Large file handling differences

**CachePal opportunity:**
- Enhance existing safety checks
- Add more granular path acceptance logic
- Better TOCTOU protection for developer cache paths

---

## CachePal Features That PureMac Could Learn From

### 1. AI Agent Cache Management

**CachePal unique:**
- Dedicated Claude cache (`~/.cache/CachePal/Claude`)
- Codex cache management
- Ollama model cache
- Session-aware caching (separate caches per agent type)

**PureMac opportunity:**
- Add AI agent cache as a scan category
- Cache size breakdown by agent type
- One-click cache clearing for specific agents
- Model cache management for Ollama

### 2. Package Manager Cache

**CachePal unique:**
- npm cache detection and cleanup
- pip cache management
- uv cache handling
- Go build cache (`$GOPATH/pkg/mod`, `$GOCACHE`)

**PureMac opportunity:**
- Add package manager cache as scan category
- Size breakdown by package manager
- Safe cleanup with dependency verification

### 3. Process-Based Veto System

**CachePal unique:**
- `vetoByRunningProcesses` - don't clean when specific processes run
- Checks for running npm, pip, uv, Go builds, browsers
- Prevents data loss from interrupting active operations

**PureMac opportunity:**
- Add process veto for applications being used
- Don't clean Safari cache while Safari is running
- Don't clean Xcode derived data while building
- Don't clean Mail cache while Mail is downloading

### 4. Color-Coded Risk Assessment

**CachePal unique:**
- Green/amber/red risk ratings for each cleanable item
- Based on: system importance, user data presence, irreversibility
- UI color coding in the cleaning dashboard

**PureMac opportunity:**
- Add risk assessment to PureMac's cleaning items
- Green = safe to delete, Amber = needs confirmation, Red = critical
- User education on risk levels

### 5. Custom TOML Rules

**CachePal unique:**
- User-defined TOML rules for custom cleaning behavior
- Registry of rules: `npm.toml`, `pip.toml`, `uv.toml`, `go.toml`, `browsers.toml`, `agents.toml`, `_shared.toml`
- Rule engine for extensibility

**PureMac opportunity:**
- Add rule-based extensibility
- Users could define custom cleanup rules
- Plugin system for new cleanable categories

### 6. Cleaning History & Audit Trail

**CachePal unique:**
- Full cleaning history log
- Before/after size snapshots
- User can review what was cleaned and when
- Exportable reports

**PureMac opportunity:**
- Add cleaning history
- Show what was cleaned in previous runs
- Size recovered tracking over time
- Export cleaning reports

### 7. CLI Tools

**CachePal unique:**
- `cachepal scan` - scan for cache files
- `cachepal clean` - clean identified files
- `cachepal schema` - show rule schema
- `cachepal version` - check version
- Online update checking

**PureMac opportunity:**
- Add CLI equivalents for power users
- Scriptable cleanup operations
- Automation-friendly output formats

### 8. Wails3 Cross-Platform Bridge

**CachePal unique:**
- Go backend with React frontend
- Clean separation of concerns
- Go handles system operations, React handles UI
- Easy deployment via `wails3 build`

**PureMac opportunity:**
- PureMac is native macOS (Swift), but could benefit from:
  - CLI tools for automation
  - Scriptable interfaces
  - Cross-platform compatibility (some features could work on Linux too)

### 9. Online Update System

**CachePal unique:**
- Checks for updates on launch
- GitHub API for latest release
- Semantic versioning
- Optional auto-update

**PureMac opportunity:**
- PureMac likely has update mechanism, but CachePal's approach:
  - Online update checks
  - Release notes
  - Smooth update experience

### 10. Agent-Specific Cache Separation

**CachePal unique:**
- `agents.toml` separates Claude/Codex/Ollama caches
- Session-aware: different caches for different conversations/users
- AI-specific metadata in cache files

**PureMac opportunity:**
- Less relevant for general Mac care, but could add:
  - User-specific cache management
  - Multi-user support
  - Session tracking

---

## Technical Architecture Comparison

### PureMac Architecture

```
PureMac/
├── Services/
│   ├── SchedulerService.swift      # Timer-based scheduling
│   ├── FullDiskAccessManager.swift # FDA detection
│   ├── PerformanceInspector.swift # Startup item analysis
│   ├── CleaningEngine.swift        # Core cleaning pipeline
│   ├── BinaryThinner.swift         # Architecture removal
│   └── ... (15+ service files)
├── Models/                         # Data models
├── Views/                          # SwiftUI views
├── Managers/                       # Coordination logic
└── Core/                           # Foundation logic
```

**Key patterns:**
- `@MainActor` for SwiftUI state management
- `Published` properties with `didSet` observers
- `async`/`await` for background operations
- Combine reactive programming (in SchedulerService)
- Error handling with `LocalizedError`
- UserDefaults persistence for config

### CachePal Architecture

```
CachePal/
├── main.go                         # Entry point
├── internal/
│   ├── app/                        # Wails app setup
│   ├── core/                       # Domain logic
│   │   ├── rule/                   # TOML rules, registry
│   │   ├── scan/                   # Scanner implementation
│   │   └── clean/                  # Executor + hooks
│   ├── safety/                     # Protection boundaries
│   └── services/                   # Business logic
├── frontend/                       # React + TypeScript + Vite
│   ├── src/views/                  # UI components
│   └── ...
└── go.mod / go.sum                 # Go module deps
```

**Key patterns:**
- Go services via Wails3 bridge
- TOML-based rule configuration
- Candidate/Plan DTO pattern for scan results
- Hook system for cleanup behaviors
- Color-coded risk assessment
- Undo/redo with trash tracking
- CLI tools embedded in binary
- Online update checks

---

## Integration Opportunities

### What CachePal Could Import from PureMac

1. **Scheduled recycling** - Add recurring cleanup tasks with user consent
2. **FDA-aware cleaning** - Better macOS permission handling before aggressive operations
3. **Process veto system** - Don't clean when developer tools are running
4. **Binary thinning** - Remove unused architectures from cached binaries
5. **Risk assessment framework** - Color-coded safety ratings
6. **Tracked trash moves** - Better undo/redo with origin tracking
7. **Property list parsing** - For reading system config files

### What PureMac Could Import from CachePal

1. **Agent cache management** - AI-specific cache categories and clearing
2. **Package manager integration** - npm/pip/uv/Go cache handling
3. **Process-aware operations** - Veto when processes are running
4. **Custom rule system** - TOML-based extensibility
5. **Cleaning history** - Audit trail and size tracking
6. **CLI tools** - Scriptable operations for automation
7. **Cross-platform some features** - Linux/WINDOWS adaptations

---

## Summary Table: Key Differentiators

| Feature | PureMac | CachePal | Verdict |
|---------|---------|----------|---------|
| **Scheduled scans** | ✅ Timer-based with consent | ❌ (could add) | PureMac leads |
| **FDA detection** | ✅ Real-file probing | ⚠️ Basic only | PureMac leads |
| **Process veto** | ⚠️ Limited | ✅ Comprehensive | CachePal leads |
| **Risk assessment** | ⚠️ Basic | ✅ Color-coded | CachePal leads |
| **Binary thinning** | ✅ Architecture removal | ❌ (could add) | PureMac leads |
| **AI agent cache** | ❌ | ✅ Claude/Codex/Ollama | CachePal leads |
| **Package manager cache** | ❌ | ✅ npm/pip/uv/Go | CachePal leads |
| **Cleaning history** | ⚠️ Limited | ✅ Full history | CachePal leads |
| **Custom rules** | ❌ | ✅ TOML-based | CachePal leads |
| **CLI tools** | ❌ | ✅ scan/clean/schema/version | CachePal leads |
| **Cross-platform** | macOS only | ✅ macOS/Windows/Linux | CachePal leads |
| **Undo/redo** | ✅ Tracked trash moves | ✅ Undo/redo | Both good |
| **Rule engine** | ❌ | ✅ TOML registry | CachePal leads |

---

## Recommendations for CachePal

### High-Impact Additions (Low Effort)

1. **Add FDA detection** before aggressive cache cleaning - PureMac's approach of real-file probing is superior to simple `fileExists` checks
2. **Process veto system** - Borrow CachePal's process-checking pattern, add PureMac's real-file probing
3. **Scheduled cleanup** - Implement consent-based recurring tasks like PureMac's SchedulerService
4. **Risk assessment framework** - Adopt color-coded ratings, enhance with PureMac's safety checks

### Medium-Impact Additions (Medium Effort)

5. **Binary thinning** - Remove unused architectures from cached build binaries
6. **Tracked trash moves** - Improve undo/redo with origin path preservation
7. **Property list parsing** - For reading system config files (hibernate, pagefile, etc.)
8. **CLI tools** - Add scan/clean/version commands for automation

### Lower-Impact Additions (Higher Effort)

9. **AI agent cache categories** - Less critical for general-purpose tool
10. **Full rule engine** - TOML-based extensibility, unless plugin system desired
11. **Cleaning history export** - Nice to have, but lower priority
12. **Cross-platform adaptation** - Significant effort, but valuable long-term

---

## Conclusion

PureMac and CachePal represent complementary approaches to Mac system care:

- **PureMac** excels at **system-level operations**: FDA detection, scheduled tasks, binary thinning, process-aware cleaning, and macOS security integration. Its strength is in safe, permission-aware system maintenance.

- **CachePal** excels at **developer-tool-focused cache management**: AI agent caches, package manager caches, process-aware operations, color-coded risk, and cross-platform support. Its strength is in developer workflow optimization.

**The ideal hybrid** would combine:
- PureMac's FDA detection and process veto with CachePal's agent cache management
- PureMac's scheduled scanning with CachePal's risk assessment
- PureMac's binary thinning with CachePal's package manager integration
- Both's undo/redo systems with enhanced tracking

The most valuable additions for CachePal would be FDA detection (safety), process veto (effectiveness), and scheduled scanning (automation) — all borrowed from PureMac's proven patterns.