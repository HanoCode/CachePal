import { create } from "zustand";
import type { Settings } from "@/services/types";
import { defaultSettings, loadSettings, saveSettings } from "@/services/api";

/**
 * Settings store. Loads once on mount, applies optimistic updates and persists
 * each change. The backend is the eventual source of truth; for now we mirror
 * to localStorage via the service layer.
 */
interface SettingsStore {
  settings: Settings;
  loaded: boolean;
  load: () => Promise<void>;
  update: <K extends keyof Settings>(key: K, value: Settings[K]) => void;
  reset: () => void;
}

export const useSettingsStore = create<SettingsStore>((set, get) => ({
  settings: defaultSettings,
  loaded: false,

  load: async () => {
    const loaded = (await loadSettings()) ?? {};
    // 旧版/残缺 settings.json 可能缺字段；合并默认值，避免 undefined 让控件静默失效。
    set({ settings: { ...defaultSettings, ...loaded }, loaded: true });
  },

  update: (key, value) => {
    const next = { ...get().settings, [key]: value };
    set({ settings: next });
    void saveSettings(next);
  },

  reset: () => {
    set({ settings: defaultSettings });
    void saveSettings(defaultSettings);
  },
}));
