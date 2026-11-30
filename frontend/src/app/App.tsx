import { useMemo, useState } from "react";
import {
  LayoutDashboard,
  Bot,
  History,
  Settings as SettingsIcon,
  ListChecks,
  Sun,
  Moon,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { useScanStore } from "@/stores/scanStore";
import { useSelectionStore } from "@/stores/selectionStore";
import { useTaskStore } from "@/stores/taskStore";
import { useTheme } from "@/lib/theme";
import type { CacheItem } from "@/services/types";
import { Dashboard } from "@/views/Dashboard";
import { CategoryScan } from "@/views/CategoryScan";
import { AgentsView } from "@/views/AgentsView";
import { HistoryView } from "@/views/HistoryView";
import { SettingsView } from "@/views/SettingsView";
import { Drawer } from "@/components/Drawer";
import { ProgressBar } from "@/components/ProgressBar";
import { Button } from "@/components/Button";
import { RegenerabilityPill, TypePill } from "@/components/pills";
import { SizeText } from "@/components/SizeText";
import { formatBytes } from "@/lib/format";

type View =
  | { name: "dashboard" }
  | { name: "agents" }
  | { name: "history" }
  | { name: "settings" }
  | { name: "source"; id: string };

const NAV: { key: string; label: string; icon: LucideIcon; view: View }[] = [
  { key: "dashboard", label: "概览", icon: LayoutDashboard, view: { name: "dashboard" } },
  { key: "agents", label: "AI Agents", icon: Bot, view: { name: "agents" } },
  { key: "history", label: "清理历史", icon: History, view: { name: "history" } },
  { key: "settings", label: "设置", icon: SettingsIcon, view: { name: "settings" } },
];

function Sidebar({ view, onNavigate }: { view: View; onNavigate: (v: View) => void }) {
  return (
    <nav className="flex w-52 shrink-0 flex-col gap-0.5 border-r border-border bg-surface p-2">
      {NAV.map(({ key, label, icon: Icon, view: target }) => {
        // "概览" stays active while drilling into a source (dashboard child view).
        const isActive =
          key === "dashboard"
            ? view.name === "dashboard" || view.name === "source"
            : view.name === key;
        return (
          <button
            key={key}
            type="button"
            onClick={() => onNavigate(target)}
            className={`focus-ring flex h-[var(--control-h-lg)] items-center gap-2 rounded-md px-3 text-sm ${
              isActive ? "bg-accent-soft text-accent" : "text-text-secondary hover:bg-surface-2 hover:text-text"
            }`}
          >
            <Icon size={16} />
            {label}
          </button>
        );
      })}
    </nav>
  );
}

/** Custom titlebar — the ONLY drag region (§0). Theme toggle lives here. */
function TitleBar({
  theme,
  onToggleTheme,
}: {
  theme: "light" | "dark";
  onToggleTheme: () => void;
}) {
  return (
    <div
      className="flex h-[var(--titlebar-h)] shrink-0 items-center gap-2 border-b border-border bg-surface px-4"
      style={{ ["--wails-draggable" as string]: "drag" }}
    >
      <span className="w-[62px]" aria-hidden="true" />
      <span className="text-md font-semibold">CachePal</span>
      <div className="flex-1" />
      <button
        type="button"
        onClick={onToggleTheme}
        aria-label={theme === "light" ? "切换到深色模式" : "切换到浅色模式"}
        title={theme === "light" ? "切换到深色模式" : "切换到浅色模式"}
        className="focus-ring flex h-[var(--control-h)] w-[var(--control-h)] items-center justify-center rounded-md text-text-secondary hover:bg-surface-2 hover:text-text"
      >
        {theme === "light" ? <Moon size={16} /> : <Sun size={16} />}
      </button>
    </div>
  );
}

export function App() {
  const [view, setView] = useState<View>({ name: "dashboard" });
  const [drawerOpen, setDrawerOpen] = useState(false);
  const { theme, toggle } = useTheme();

  const { summary } = useScanStore();
  const { selected, clear } = useSelectionStore();
  const task = useTaskStore();

  const source =
    view.name === "source" ? summary?.sources.find((s) => s.id === view.id) : undefined;

  const itemById = useMemo(() => {
    const m = new Map<string, CacheItem>();
    summary?.sources.forEach((s) => s.items.forEach((i) => m.set(i.id, i)));
    return m;
  }, [summary]);

  const selectedItems = useMemo(
    () => Array.from(selected).map((id) => itemById.get(id)).filter(Boolean) as CacheItem[],
    [selected, itemById],
  );
  const selectedBytes = selectedItems.reduce((a, i) => a + i.bytes, 0);
  const canClean = selected.size > 0 && task.phase !== "cleaning";

  return (
    <div className="flex h-full flex-col">
      <TitleBar theme={theme} onToggleTheme={toggle} />

      <div className="flex min-h-0 flex-1">
        <Sidebar view={view} onNavigate={setView} />

        <main className="flex min-w-0 flex-1 flex-col">
          {view.name === "dashboard" && (
            <Dashboard onOpenSource={(id) => setView({ name: "source", id })} />
          )}
          {view.name === "source" && (
            <CategoryScan source={source} onBack={() => setView({ name: "dashboard" })} />
          )}
          {view.name === "agents" && (
            <AgentsView onOpenAgent={(id) => setView({ name: "source", id })} />
          )}
          {view.name === "history" && <HistoryView />}
          {view.name === "settings" && <SettingsView />}
        </main>
      </div>

      <footer className="flex h-16 shrink-0 items-center gap-4 border-t border-border bg-surface px-5">
        {task.phase === "cleaning" ? (
          <div className="flex-1">
            <div className="mb-1 text-sm text-text-secondary">清理中 · {task.currentLabel}</div>
            <ProgressBar value={task.processed} max={task.total} />
          </div>
        ) : (
          <>
            <div className="flex-1 text-sm">
              {selected.size > 0 ? (
                <span>
                  已选 <span className="tabular">{selected.size}</span> 项 · 预计释放{" "}
                  <span className="tabular font-medium">{formatBytes(selectedBytes)}</span>
                </span>
              ) : (
                <span className="text-text-muted">未选择任何项</span>
              )}
            </div>
            <Button
              variant="secondary"
              icon={ListChecks}
              disabled={selected.size === 0}
              onClick={() => setDrawerOpen(true)}
            >
              查看清单
            </Button>
            <Button variant="primary" disabled={!canClean} onClick={() => setDrawerOpen(true)}>
              清理
            </Button>
          </>
        )}
      </footer>

      <Drawer open={drawerOpen} onClose={() => setDrawerOpen(false)} title="清理清单">
        <div className="mb-4 text-sm">
          共 <span className="tabular">{selectedItems.length}</span> 项 ·{" "}
          <span className="tabular font-medium">{formatBytes(selectedBytes)}</span>
        </div>

        {selectedItems.map((item) => (
          <div key={item.id} className="mb-2 rounded-md border border-border bg-surface-2 p-3">
            <div className="flex items-center justify-between">
              <span className="text-sm">{item.displayName}</span>
              <SizeText bytes={item.bytes} />
            </div>
            <div className="mt-1.5 flex items-center gap-1.5">
              <TypePill value={item.kind} />
              <RegenerabilityPill value={item.regenerability} />
            </div>
          </div>
        ))}

        {selectedItems.some((i) => i.regenerability !== "regenerable") && (
          <div className="mt-3 rounded-md border border-destructive bg-destructive-soft p-3 text-xs text-destructive">
            清单中包含需重新下载或不可恢复的项目，请逐项确认后再继续。
          </div>
        )}

        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setDrawerOpen(false)}>
            取消
          </Button>
          <Button
            variant="danger"
            onClick={async () => {
              setDrawerOpen(false);
              await task.runClean(Array.from(selected), (id) => itemById.get(id)?.displayName ?? id);
              clear();
            }}
          >
            确认清理
          </Button>
        </div>
      </Drawer>
    </div>
  );
}

export default App;
