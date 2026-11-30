import type { AgentStats, CleanRecord, ScanSummary, Settings } from "./types";
import { mockAgents, mockHistory, mockSummary } from "./mockData";

/**
 * Service boundary. Today backed by mocks; the Go TaskService bindings replace
 * the bodies behind the same signatures (DESIGN.md §8) — callers don't change.
 */

const delay = (ms: number) => new Promise((r) => setTimeout(r, ms));

export async function fetchScanSummary(): Promise<ScanSummary> {
  // Simulates the streaming scan completing. Real impl subscribes to
  // per-task Wails events and resolves when the backend signals done.
  await delay(700);
  return mockSummary;
}

export async function fetchAgents(): Promise<AgentStats[]> {
  await delay(200);
  return mockAgents;
}

export async function fetchHistory(): Promise<CleanRecord[]> {
  await delay(200);
  return mockHistory;
}

/** Fake per-item clean. Real impl invokes TaskService.Clean(itemIds). */
export async function cleanItems(itemIds: string[]): Promise<void> {
  await delay(400);
  void itemIds;
}

/* ── Settings ─────────────────────────────────────────────────────────────────── */

const SETTINGS_KEY = "cachepal.settings.v1";

export const defaultSettings: Settings = {
  language: "zh-CN",
  theme: "light",
  closeAction: "tray",

  defaultMethod: "trash",
  autoClean: false,
  autoCleanSchedule: "weekly",
  keepRecentDays: 30,

  notifyOnComplete: true,
  lowDiskThresholdGb: 20,

  customRulesDir: "~/.cachepal/rules",
  autoUpdateRules: true,

  confirmPolicy: "non-regenerable",
  scanSystemCaches: false,
};

/** Load settings; falls back to defaults and persists them. */
export async function loadSettings(): Promise<Settings> {
  await delay(150);
  try {
    const raw = localStorage.getItem(SETTINGS_KEY);
    if (raw) return { ...defaultSettings, ...JSON.parse(raw) };
  } catch {
    // ignore corrupt storage
  }
  return defaultSettings;
}

/** Persist settings. Real impl calls TaskService.SaveSettings(settings). */
export async function saveSettings(settings: Settings): Promise<void> {
  await delay(120);
  localStorage.setItem(SETTINGS_KEY, JSON.stringify(settings));
}
