# Implementation Plan based on cache-cleanup-integration-design.md

## Overview
Following the design doc generated on 2026-12-01, this plan tracks the implementation status of all items from P0-P3.

## Current Status

### ✅ Already Implemented (from design doc §3)

| Section | Items |
|---------|-------|
| §3.1 AI agent coverage | agentDeepClean defaults false; AI analysis defaults false, provider=ollama when enabled |
| §3.9 Performance guard | PerfGate system functional |
| §3.11 Auto/scheduled clean | autoCleanLoop with scheduleDue, AutoCleanTime "03:00", AutoCleanRiskMax "safe" |
| §3.13 Security boundary | CloudSyncProtected, CustomProtectedNames/Exts, user dirs protected |
| §3.14 Time bucket histogram | timeBuckets already in settings/types/api |
| §3.15 Cleanzo experience | Four-elements explanation in types.ts |
| §7-8 Executed | agentDeepClean=false; AI analysis default off; auto clean RiskSafe only |

### ❌ Missing Implementations

| Category | Specific Items |
|----------|---------------|
| **Scheduler** | `internal/services/scheduler.go` - needs creation |
| **Settings fields** | userDirsProtected, allowUserDirsCleanup, cloud sync roots protection |
| **Frontend** | SettingsView.tsx: 3 new partitions (security/performance/AI) |
| **Rule/Kind** | Verify KindSnapshot/KindVersion integration with refcheck |
| **Safety** | User directory redlines (~/Documents, ~/Desktop, ~/Downloads) |

## Implementation Priority

1. **Create scheduler.go** - Core auto-clean scheduling
2. **Add missing settings fields** - user protection, cloud roots
3. **Expand SettingsView.tsx** - 3 new UI partitions
4. **Verify rule/Kind integration** - Ensure Kind rules work with refcheck
5. **User directory protection** - Add redlines and custom lists