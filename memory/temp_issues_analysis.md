# Issues Analysis from Screenshots and Code Review

## Issues Identified

### 1. Scan Process Visibility
**Question**: "怎么直接跳转到扫描后，没有扫描过程呢？" (How to jump to after scan without seeing the scan process?)

**Root cause**: The scan state machine goes `idle → scanning → done`, and when `summary` is null and state is "scanning", it shows `ScanProgressPanel`. However:
- The `ScanProgressPanel` renders scan effects (grid + magnifier) but may not show the actual per-rule progress well
- Progress events come from `Events.On("task:scan:progress")` but the UI may not update smoothly
- When scan completes with no sources, it goes directly to `done` state

**Affected files**:
- `frontend/src/stores/scanStore.ts` - progress event handling
- `frontend/src/components/TaskProgressPanel.tsx` - scan effects rendering
- `frontend/src/views/Dashboard.tsx` - scan state rendering

### 2. Rules Directory Details
**Question**: "规则目录需要显示规则明细" (Rules directory should show rule details)

**Root cause**: The Settings view's rules section only shows the customRulesDir path and an "Open" button, but doesn't list the actual TOML rule files in that directory.

**Affected files**:
- `frontend/src/views/SettingsView.tsx` - rules section (lines 295-319)
- Need to add directory listing of TOML files

### 3. About Page Tool Introduction
**Question**: "关于需要有工具的介绍" (About page needs tool introduction)

**Root cause**: The about page currently only shows:
- App name and version
- Tech stack (Wails v3 + React)
- Official website link

It doesn't explain the features/tools available in CachePal.

**Affected files**:
- `frontend/src/views/SettingsView.tsx` - about section (lines 437-461)
- Need to add feature/Tool introduction

### 4. Language Dropdown Issue
**Question**: Dropdown appears truncated/obscured in screenshot

**Root cause**: The `Select` component in `controls.tsx` may have positioning issues when the dropdown opens, or the options aren't properly constrained.

**Affected files**:
- `frontend/src/components/controls.tsx` - Select component
- Need to verify positioning and constrain options

### 5. Selection Component Feedback
**Question**: "点击后没有一点明显组件效果" (No obvious visual feedback when clicking)

**Root cause**: The selection/check state changes may not provide sufficient visual feedback:
- `SourceCard` uses `cardTint` for background coloring based on check state
- `TriStateCheckbox` provides three-state visual feedback
- But the overall selection flow may not clearly indicate what was selected

**Affected files**:
- `frontend/src/components/SourceCard.tsx` - card tinting based on check state
- `frontend/src/components/TriStateCheckbox.tsx` - tri-state checkbox
- `frontend/src/stores/selectionStore.ts` - selection state management

---