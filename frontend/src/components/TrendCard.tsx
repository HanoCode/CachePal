import { useEffect, useState } from "react";
import { TrendingUp } from "lucide-react";
import { fetchScanTrend } from "@/services/api";
import { formatBytes } from "@/lib/format";
import { useT } from "@/lib/i18n";

interface GrowthRow {
  id: string;
  category: string;
  deltaBytes: number;
  windowDays: number;
  stale: boolean;
  label: string;
}

interface TrendPayload {
  enabled: boolean;
  growth7: GrowthRow[];
  growth30: GrowthRow[];
  apfs: { supported: boolean; count: number; hint: string };
}

/** 扫描趋势卡：只在设置开启时展示 7/30 天增长榜；全只读，不提供删除入口。 */
export function TrendCard() {
  const t = useT();
  const [trend, setTrend] = useState<TrendPayload | null>(null);
  const [window, setWindow] = useState<7 | 30>(7);

  useEffect(() => {
    let alive = true;
    void fetchScanTrend()
      .then((d) => {
        if (alive) setTrend(d as unknown as TrendPayload);
      })
      .catch(() => {
        /* 趋势读取失败不影响概览 */
      });
    return () => {
      alive = false;
    };
  }, []);

  if (!trend || !trend.enabled) return null;
  const rows = (window === 7 ? trend.growth7 : trend.growth30).slice(0, 6);

  return (
    <div className="card p-4">
      <div className="flex items-center gap-2">
        <TrendingUp size={15} className="text-accent" />
        <span className="text-sm font-medium">{t("增长榜")}</span>
        <div className="ml-auto flex gap-1">
          {([7, 30] as const).map((d) => (
            <button
              key={d}
              type="button"
              onClick={() => setWindow(d)}
              className={`focus-ring rounded px-2 py-0.5 text-2xs ${
                window === d ? "bg-accent-soft text-accent" : "text-text-muted"
              }`}
            >
              {t("{n} 天", { n: d })}
            </button>
          ))}
        </div>
      </div>
      {rows.length === 0 ? (
        <p className="mt-2 text-xs text-text-muted">{t("尚无足够扫描记录")}</p>
      ) : (
        <ul className="mt-3 space-y-1.5">
          {rows.map((r) => (
            <li key={r.id} className="flex items-center gap-2 text-xs">
              <span className="min-w-0 flex-1 truncate text-text-secondary" title={r.label}>
                {r.label}
                {r.stale && <span className="ml-1 text-text-muted">({t("失效规则")})</span>}
              </span>
              <span className={r.deltaBytes > 0 ? "text-destructive" : "text-regenerable"}>
                {r.deltaBytes > 0 ? "+" : ""}
                {formatBytes(Math.abs(r.deltaBytes))}
              </span>
            </li>
          ))}
        </ul>
      )}
      {trend.apfs.supported && trend.apfs.count > 0 && (
        <p className="mt-3 border-t border-border pt-2 text-2xs text-text-muted">
          {t(trend.apfs.hint || "存在 APFS 本地快照，实际可回收空间可能小于显示值")}
        </p>
      )}
    </div>
  );
}
