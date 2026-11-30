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
    const settings = await loadSettings();
    set({ settings, loaded: true });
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
