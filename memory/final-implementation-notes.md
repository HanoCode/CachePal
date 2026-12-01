# Final Implementation Notes - Based on cache-cleanup-integration-design.md

## What's Already Working (from design doc header: "P0–P3 已实施")

### Backend (§3)
- ✅ Risk model with Selectable/DefaultSelected
- ✅ 4 risk tiers: Safe/Sensitive/Protected/Unknown
- ✅ AI analysis: defaults false, provider=ollama when enabled
- ✅ Auto-clean: autoClean=false, autoCleanRiskMax=safe only
- ✅ Performance gate: PerfGate with configurable thresholds
- ✅ Policy bounds: PolicyMaxItems, PolicyMaxBytesMB, PolicyMaxSensitive
- ✅ Size accounting: SizeAccounting ("reclaimable")
- ✅ MinItemMB filter
- ✅ RefCheckEnabled/RefCheckScope
- ✅ CloudSyncProtected + CustomProtectedNames/Exts
- ✅ UserDirsProtected + AllowUserDirsCleanup
- ✅ AgentDeepClean defaults false
- ✅ TimeBuckets: [0,1,3,7,14,30,90,180,365]
- ✅ KeepRecentDays
- ✅ AutoCleanTime default "03:00"
- ✅ AutoCleanSchedule default "weekly"
- ✅ AutoCleanRequireIdle default true

### Frontend types (§8)
- ✅ types.ts mirrors backend Settings DTO
- ✅ Explanation type with 4 elements (Risk, reversible, Guide, MeasureOnly)
- ✅ defaultChecked per risk kind
- ✅ guide field for official command
- ✅ explanation field for four-element display

### Settings persistence (§8)
- ✅ SettingsVersion migration v1→v2
- ✅ Legacy scan categories migration
- ✅ All new fields have json tags

## What's Missing or Needs Sync

### 1. Frontend SettingsView.tsx
The SettingsView.tsx has sections: general, cleaning, ai, notifications, rules, sysmaint, advanced
But the design doc's new settings fields are not all exposed as UI controls:
- ⚠️ `UserDirsProtected` / `AllowUserDirsCleanup` - settings exist but no UI toggle
- ⚠️ `AutoCleanSchedule` - has binding in models.ts but SettingsView only shows autoCleanTime
- ⚠️ `PerfGate` / `PolicyMaxItems` etc. - some may already be in advanced/sysmaint

### 2. Four-elements display in UI
The design doc §3.15 specifies: "每个候选项显示恢复方式（回收站 / 官方命令 / 不可恢复）"
This maps to: Risk + reversible Guide + MeasureOnly status
The types have this but the UI display may not render all four elements per candidate.

### 3. Rule kinds integration
The design mentions KindSnapshot/KindVersion which already exist in rule.go
But need to verify they properly interact with refcheck and the cleaning pipeline.

### 4. scheduler.go removed
The scheduler I tried to create was duplicate - the existing autoCleanLoop in auto_clean.go already handles scheduling per design doc §3.11 timing logic.

## Recommended Next Steps

1. **Wire up UserDirsProtected in SettingsView** - Add a partition or toggle
2. **Ensure four-elements display in RuleItem/SourceCard** - Risk tier + Guide + reversible status  
3. **Sync frontend types.ts with all backend settings fields** - Verify every field in settings.go has corresponding type in types.ts
4. **Verify autoCleanRiskMax enforcement** - Design says "只允许 RiskSafe" for auto-clean; ensure the logic is correct
5. **Run full build** - `go build ./...` and `npm run build` to ensure everything compiles

## Key Alignment Points

| Design Doc Field | Backend (settings.go) | Frontend (types.ts) | Frontend (SettingsView) |
|---|---|---|---|
| AutoCleanTime | ✅ string "03:00" | ✅ string | ✅ bound at line 288 |
| AutoCleanRiskMax | ✅ "safe" | ✅ "safe" | ⚠️ not in UI |
| AutoCleanSchedule | ✅ "weekly" | ✅ string | ⚠️ only time picker |
| PerfGate | ✅ bool true | ✅ bool | Likely in advanced/sysmaint |
| PolicyMaxItems | ✅ int 0 | ✅ int | Likely in advanced/sysmaint |
| UserDirsProtected | ✅ bool true | Need verify | ❌ missing UI |
| AllowUserDirsCleanup | ✅ bool false | Need verify | ❌ missing UI |
| TimeBuckets | ✅ []int default | ✅ number[] | In advanced perhaps |
| AIExplain | ✅ bool false | ✅ bool | ✅ in AI section |
| AIProvider | ✅ "ollama" | ✅ string | ✅ in AI section |
| RefCheckEnabled | ✅ bool true | ✅ bool | May be in advanced |
| SizeAccounting | ✅ "reclaimable" | Need verify | ❌ missing |
| minItemMB | ✅ int | ✅ number | In cleaning section perhaps |