import { useMemo, useState } from "react";
import {
  Bot,
  MessagesSquare,
  Folder,
  Cpu,
  ArrowUpDown,
  Clock,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { AgentStats } from "@/services/types";
import { useScanStore } from "@/stores/scanStore";
import { SizeText } from "@/components/SizeText";
import { RegenerabilityPill } from "@/components/pills";
import { formatDaysAgo } from "@/lib/format";

/** Sortable column keys. */
type SortKey = "name" | "session" | "cache" | "model" | "active";

const ICONS: Record<string, LucideIcon> = { Bot };

const FILTERS = [
  { key: "all", label: "全部", days: -1 },
  { key: "7", label: "7 天未活动", days: 7 },
  { key: "30", label: "30 天未活动", days: 30 },
] as const;

export function AgentsView({ onOpenAgent }: { onOpenAgent: (id: string) => void }) {
  const { summary } = useScanStore();
  const [sort, setSort] = useState<{ key: SortKey; asc: boolean }>({ key: "active", asc: true });
  const [filter, setFilter] = useState<string>("all");

  const agents = summary ? deriveAgents(summary) : [];

  const filtered = useMemo(() => {
    const maxDays = FILTERS.find((f) => f.key === filter)?.days ?? Number.MAX_SAFE_INTEGER;
    const rows = agents.filter((a) => a.lastActiveDaysAgo >= maxDays);
    const dir = sort.asc ? 1 : -1;
    return [...rows].sort((a, b) => {
      switch (sort.key) {
        case "name":
          return a.name.localeCompare(b.name) * dir;
        case "session":
          return ((a.sessionBytes ?? -1) - (b.sessionBytes ?? -1)) * dir;
        case "cache":
          return ((a.cacheBytes ?? -1) - (b.cacheBytes ?? -1)) * dir;
        case "model":
          return ((a.modelBytes ?? -1) - (b.modelBytes ?? -1)) * dir;
        case "active":
          return (a.lastActiveDaysAgo - b.lastActiveDaysAgo) * dir;
      }
    });
  }, [agents, sort, filter]);

  const toggleSort = (key: SortKey) =>
    setSort((s) => (s.key === key ? { key, asc: !s.asc } : { key, asc: key === "name" }));

  if (!summary) return <div className="flex flex-1 items-center justify-center text-text-muted">暂无数据</div>;

  return (
    <div className="flex-1 overflow-auto p-6">
      <div className="mb-4 flex items-center justify-between">
        <h1 className="text-xl font-semibold">AI Agents</h1>
        {/* Idle filter */}
        <div className="flex gap-1">
          {FILTERS.map((f) => (
            <button
              key={f.key}
              type="button"
              onClick={() => setFilter(f.key)}
              className={`focus-ring h-[var(--control-h)] rounded-md px-2.5 text-2xs font-medium ${
                filter === f.key ? "bg-accent-soft text-accent" : "text-text-secondary hover:bg-surface-2"
              }`}
            >
              {f.label}
            </button>
          ))}
        </div>
      </div>

      <div className="overflow-hidden rounded-lg border border-border">
        <table className="w-full text-sm">
          <thead>
            <tr className="bg-surface-2 text-xs text-text-muted">
              <th className="h-[var(--row-h)] pl-4 text-left font-medium">
                <button type="button" onClick={() => toggleSort("name")} className="focus-ring inline-flex items-center gap-1">
                  Agent <ArrowUpDown size={12} />
                </button>
              </th>
              <th className="h-[var(--row-h)] px-3 text-right font-medium">
                <button type="button" onClick={() => toggleSort("session")} className="focus-ring inline-flex items-center gap-1">
                  <MessagesSquare size={12} /> 会话
                </button>
              </th>
              <th className="h-[var(--row-h)] px-3 text-right font-medium">
                <button type="button" onClick={() => toggleSort("cache")} className="focus-ring inline-flex items-center gap-1">
                  <Folder size={12} /> 缓存
                </button>
              </th>
              <th className="h-[var(--row-h)] px-3 text-right font-medium">
                <button type="button" onClick={() => toggleSort("model")} className="focus-ring inline-flex items-center gap-1">
                  <Cpu size={12} /> 模型
                </button>
              </th>
              <th className="h-[var(--row-h)] px-3 text-right font-medium">
                <button type="button" onClick={() => toggleSort("active")} className="focus-ring inline-flex items-center gap-1">
                  <Clock size={12} /> 最近活动
                </button>
              </th>
              <th className="h-[var(--row-h)] px-3 text-right font-medium">风险</th>
            </tr>
          </thead>
          <tbody>
            {filtered.map((a) => {
              const Icon = ICONS[a.icon] ?? Bot;
              return (
                <tr
                  key={a.id}
                  onClick={() => onOpenAgent(a.id)}
                  className="cursor-pointer border-t border-border hover:bg-surface-2"
                >
                  <td className="h-[var(--row-h-lg)] pl-4">
                    <div className="flex items-center gap-2.5">
                      <Icon size={16} className="text-text-secondary" />
                      <span className="font-medium">{a.name}</span>
                    </div>
                  </td>
                  <td className="h-[var(--row-h-lg)] px-3 text-right tabular-nums text-text-secondary">
                    {a.sessionBytes === null ? <span className="text-text-muted">—</span> : <SizeText bytes={a.sessionBytes} />}
                  </td>
                  <td className="h-[var(--row-h-lg)] px-3 text-right tabular-nums">
                    {a.cacheBytes === null ? <span className="text-text-muted">—</span> : <SizeText bytes={a.cacheBytes} />}
                  </td>
                  <td className="h-[var(--row-h-lg)] px-3 text-right tabular-nums text-text-secondary">
                    {a.modelBytes === null ? <span className="text-text-muted">—</span> : <SizeText bytes={a.modelBytes} />}
                  </td>
                  <td className="h-[var(--row-h-lg)] px-3 text-right tabular-nums text-text-secondary">
                    {formatDaysAgo(a.lastActiveDaysAgo)}
                  </td>
                  <td className="h-[var(--row-h-lg)] px-3 text-right">
                    <RegenerabilityPill value={a.worstRegenerability} />
                  </td>
                </tr>
              );
            })}
            {filtered.length === 0 && (
              <tr>
                <td colSpan={6} className="h-24 text-center text-text-muted">
                  没有匹配当前筛选的 agent
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <p className="mt-3 text-xs text-text-muted">
        点击行进入该 agent 的扫描详情。闲置天数筛选用于按"多久没用过"而非单纯大小判断清理价值。
      </p>
    </div>
  );
}

/** Derive AgentStats from the scan summary (mirrors backend logic). */
function deriveAgents(summary: NonNullable<ReturnType<typeof useScanStore.getState>["summary"]>): AgentStats[] {
  return summary.sources
    .filter((s) => s.category === "agents")
    .map((s) => ({
      id: s.id,
      name: s.name,
      icon: s.icon,
      sessionBytes: sumKind(s, "session"),
      cacheBytes: sumKind(s, "cache"),
      modelBytes: sumKind(s, "model"),
      lastActiveDaysAgo: Math.min(...s.items.map((i) => i.lastUsedDaysAgo ?? Number.MAX_SAFE_INTEGER)),
      worstRegenerability: s.worstRegenerability,
    }));
}

function sumKind(s: { items: { kind: string; bytes: number }[] }, kind: string): number | null {
  const total = s.items.filter((i) => i.kind === kind).reduce((a, i) => a + i.bytes, 0);
  return total > 0 ? total : null;
}
