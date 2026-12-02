import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Check,
  ChevronLeft,
  ChevronRight,
  Download,
  FolderOpen,
  Link2,
  Pencil,
  RefreshCw,
  RotateCcw,
  Save,
  ScrollText,
  Store,
  Upload,
} from "lucide-react";
import {
  chooseRulePackFile,
  downloadRulePack,
  fetchRemotePacks,
  fetchRuleStats,
  fetchRules,
  importLocalRulePack,
  openPath,
  resetBuiltinRuleEdit,
  saveBuiltinRuleEdit,
  setRulePackEnabled,
  uninstallRulePack,
  type RemotePackInfo,
  type RuleInfo,
  type RuleStatsReport,
} from "@/services/api";
import { useSettingsStore } from "@/stores/settingsStore";
import { useT } from "@/lib/i18n";
import { showToast } from "@/stores/toastStore";
import { formatBytes, formatCount } from "@/lib/format";
import { Button } from "@/components/Button";
import { Drawer } from "@/components/Drawer";
import { ToolPageShell } from "@/components/ToolPageShell";
import { ToolEmptyState } from "@/components/FileScanIntro";
import { UnderlineTabs } from "@/components/UnderlineTabs";
import { Select, Switch, TextField } from "@/components/controls";
import { Modal } from "@/components/Modal";

type StoreTab = "builtin" | "remote";
type RuleTab = "all" | "builtin" | "custom" | "pack";
type RuleDraft = {
  id: string;
  name: string;
  impact: string;
  category: string;
  risk: string;
  paths: string;
};

function draftFrom(rule: RuleInfo): RuleDraft {
  return {
    id: rule.id,
    name: rule.name,
    impact: rule.impact,
    category: rule.category,
    risk: rule.risk,
    paths: rule.paths.join("\n"),
  };
}

/** 规则商店：内置规则浏览/编辑；远程商店为后续扩展位。 */
export function RuleStoreView() {
  const t = useT();
  const settings = useSettingsStore((s) => s.settings);
  const [rules, setRules] = useState<RuleInfo[] | null>(null);
  const [stats, setStats] = useState<RuleStatsReport | null>(null);
  const [error, setError] = useState("");
  const [storeTab, setStoreTab] = useState<StoreTab>("builtin");
  const [tab, setTab] = useState<RuleTab>("all");
  const [category, setCategory] = useState("all");
  const [query, setQuery] = useState("");
  const [pageSize, setPageSize] = useState(20);
  const [page, setPage] = useState(1);
  const [statsOpen, setStatsOpen] = useState(false);
  const [remotePacks, setRemotePacks] = useState<RemotePackInfo[] | null>(null);
  const [remoteError, setRemoteError] = useState("");
  const [remoteBusy, setRemoteBusy] = useState("");
  const [remoteDetail, setRemoteDetail] = useState<RemotePackInfo | null>(null);
  const [uninstallConfirm, setUninstallConfirm] = useState<RemotePackInfo | null>(null);
  const [storeUrlOpen, setStoreUrlOpen] = useState(false);
  const [storeUrlDraft, setStoreUrlDraft] = useState("");
  const [detailId, setDetailId] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState<RuleDraft | null>(null);

  const load = useCallback(async () => {
    setError("");
    try {
      const [list, report] = await Promise.all([fetchRules(), fetchRuleStats()]);
      setRules(list);
      setStats(report);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const loadRemote = useCallback(async (refresh = false) => {
    setRemoteError("");
    try {
      setRemotePacks(await fetchRemotePacks(refresh));
    } catch (e) {
      setRemoteError(e instanceof Error ? e.message : String(e));
    }
  }, []);

  useEffect(() => {
    if (storeTab === "remote" && remotePacks === null) void loadRemote();
  }, [storeTab, remotePacks, loadRemote]);

  useEffect(() => {
    setPage(1);
  }, [tab, category, query, pageSize]);

  const categories = useMemo(
    () => Array.from(new Set((rules ?? []).map((r) => r.category))).sort(),
    [rules],
  );
  const builtinCount = rules?.filter((r) => r.source === "builtin").length ?? 0;
  const customCount = rules?.filter((r) => r.source === "custom").length ?? 0;
  const packCount = rules?.filter((r) => r.source === "pack").length ?? 0;
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return (rules ?? []).filter((r) => {
      if (tab !== "all" && r.source !== tab) return false;
      if (category !== "all" && r.category !== category) return false;
      if (!q) return true;
      return `${r.name} ${r.id} ${r.category} ${r.impact}`.toLowerCase().includes(q);
    });
  }, [rules, tab, category, query]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize));
  const currentPage = Math.min(page, totalPages);
  const paged = filtered.slice((currentPage - 1) * pageSize, currentPage * pageSize);
  const statsById = new Map((stats?.rules ?? []).map((s) => [s.ruleId, s]));
  const rankedStats = [...(stats?.rules ?? [])]
    .filter((s) => s.hits > 0)
    .sort((a, b) => b.lastBytes - a.lastBytes || b.hits - a.hits);
  const detail = rules?.find((r) => r.id === detailId) ?? null;
  const detailStat = detail ? statsById.get(detail.id) : undefined;
  const canEdit = !!detail && detail.source === "builtin" && settings.allowBuiltinRuleEdit;

  const riskOptions = [
    { value: "protected", label: t("保护") },
    { value: "sensitive", label: t("敏感") },
    { value: "regret", label: t("后悔") },
    { value: "confirm", label: t("确认") },
    { value: "safe", label: t("安全") },
    { value: "unknown", label: t("未知") },
    { value: "measure_only", label: t("仅测量") },
  ];
  const riskLabel = (value: string) =>
    riskOptions.find((o) => o.value === value)?.label ?? value;

  const openDetail = (rule: RuleInfo) => {
    setDetailId(rule.id);
    setDraft(draftFrom(rule));
    setEditing(false);
  };

  const saveEdit = async () => {
    if (!draft) return;
    const msg = await saveBuiltinRuleEdit({
      ...draft,
      paths: draft.paths.split(/\r?\n/).map((p) => p.trim()).filter(Boolean),
    });
    if (msg) {
      showToast(msg, "error");
      return;
    }
    showToast(t("规则修改已保存"));
    setEditing(false);
    await load();
  };

  const resetEdit = async () => {
    if (!draft) return;
    const msg = await resetBuiltinRuleEdit(draft.id);
    if (msg) {
      showToast(msg, "error");
      return;
    }
    showToast(t("已恢复内置规则"));
    setEditing(false);
    await load();
  };

  const openCustomDir = async () => {
    const err = await openPath(settings.customRulesDir);
    if (err) showToast(err, "error");
  };

  /** 行内开关：切换规则是否参与扫描（写/删 ignoredRuleIds，与原设置页同一字段）。 */
  const toggleRuleIgnored = (id: string, ignored: boolean) => {
    const next = ignored
      ? settings.ignoredRuleIds.filter((x) => x !== id)
      : [...settings.ignoredRuleIds, id];
    useSettingsStore.getState().update("ignoredRuleIds", next);
  };

  const runPackAction = async (id: string, action: () => Promise<string>, ok: string) => {
    setRemoteBusy(id);
    try {
      const msg = await action();
      if (msg) showToast(msg, "error");
      else {
        showToast(t(ok));
        setRemoteDetail(null);
        setUninstallConfirm(null);
        await loadRemote(true);
        await load();
      }
    } finally {
      setRemoteBusy("");
    }
  };

  const importPack = async () => {
    const path = await chooseRulePackFile();
    if (!path) return;
    const msg = await importLocalRulePack(path);
    if (msg) showToast(msg, "error");
    else {
      showToast(t("规则包已导入"));
      await loadRemote(true);
      await load();
    }
  };

  return (
    <ToolPageShell
      title={t("规则商店")}
      subtitle={t("浏览内置规则与本机自定义规则；远程商店将在后续版本开放。")}
      actions={
        <Button size="sm" icon={RefreshCw} onClick={() => (storeTab === "remote" ? void loadRemote(true) : void load())}>
          {t("刷新")}
        </Button>
      }
      toolbar={
        <UnderlineTabs
          label={t("规则商店分类")}
          value={storeTab}
          onChange={(key) => setStoreTab(key as StoreTab)}
          items={[
            { key: "builtin", label: t("内置") },
            { key: "remote", label: t("远程商店") },
          ]}
        />
      }
      divided={false}
      footer={<>
        <div className="flex min-w-0 items-center gap-3">
          <span className="text-xs text-text-muted">
            {storeTab === "remote"
              ? t("{n} 个规则包 · 已安装 {installed} 个", { n: remotePacks?.length ?? 0, installed: remotePacks?.filter((p) => p.installed).length ?? 0 })
              : t("共 {total} 条规则 · 当前显示 {shown} 条", { total: rules?.length ?? 0, shown: filtered.length })}
          </span>
          {storeTab === "remote" && (
            <span className="hidden text-xs text-text-muted sm:inline">
              {t("远程规则只含路径与引导，不会自动执行命令。")}
            </span>
          )}
        </div>
        <div className="flex items-center gap-3">
          {storeTab === "builtin" && filtered.length > 0 && (
            <div className="flex items-center gap-2 text-xs text-text-muted">
              <label className="flex items-center gap-2">
                {t("每页")}
                <Select
                  value={String(pageSize)}
                  onChange={(v) => setPageSize(Number(v))}
                  options={[10, 20, 50, 100].map((n) => ({ value: String(n), label: String(n) }))}
                  label={t("每页显示数量")}
                />
                {t("条")}
              </label>
              <div className="flex items-center gap-2">
                <span className="tabular-nums">{(currentPage - 1) * pageSize + 1}-{Math.min(currentPage * pageSize, filtered.length)} / {filtered.length}</span>
                <Button variant="ghost" size="sm" icon={ChevronLeft} disabled={currentPage <= 1} onClick={() => setPage(currentPage - 1)} aria-label={t("上一页")} />
                <span className="tabular-nums">{currentPage} / {totalPages}</span>
                <Button variant="ghost" size="sm" icon={ChevronRight} disabled={currentPage >= totalPages} onClick={() => setPage(currentPage + 1)} aria-label={t("下一页")} />
              </div>
            </div>
          )}
          <div className="flex items-center gap-2">
            <Button size="sm" icon={FolderOpen} onClick={() => void openCustomDir()}>{t("自定义规则目录")}</Button>
            <Button size="sm" icon={ScrollText} onClick={() => setStatsOpen(true)}>{t("规则命中率")}</Button>
          </div>
        </div>
      </>}
    >
      {storeTab === "builtin" ? (
        <>
          <div className="mb-5 grid grid-cols-2 gap-4">
            <section className="card h-full rounded-xl border border-border p-4">
              <div className="mb-3 flex items-center gap-2 text-sm font-medium">
                <FolderOpen size={16} className="text-accent" />
                {t("自定义规则")}
              </div>
              <div className="flex items-center gap-2">
                <code className="min-w-0 flex-1 truncate rounded bg-surface-2 px-2 py-1 font-mono text-2xs text-text-secondary">
                  {settings.customRulesDir}
                </code>
                <Button size="sm" icon={FolderOpen} onClick={() => void openCustomDir()}>
                  {t("打开")}
                </Button>
              </div>
              <p className="mt-3 text-xs text-text-muted">
                {t("把 .toml 规则文件放进目录即可生效；同 ID 的内置规则优先。")}
              </p>
            </section>

            <button
              type="button"
              onClick={() => setStatsOpen(true)}
              aria-label={`${t("规则命中率")} · ${t("查看详情")}`}
              className="focus-ring interactive card flex h-full flex-col items-stretch gap-3 rounded-xl border border-border px-4 py-3 text-left hover:bg-surface-2/40"
            >
              <span className="flex items-center gap-2 text-sm font-medium">
                <ScrollText size={16} className="shrink-0 text-accent" />
                {t("规则命中率")}
              </span>
              <span className="min-w-0 flex-1 text-xs text-text-muted">
                {t("基于 {n} 次 GUI 扫描的本地累计统计", { n: formatCount(stats?.totalScans ?? 0) })}
              </span>
              <span className="flex items-center gap-1 text-xs text-text-secondary">
                {t("查看详情")}
                <ChevronRight size={14} className="text-text-muted" aria-hidden="true" />
              </span>
            </button>
          </div>

          <section className="card overflow-hidden rounded-xl border border-border">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-2.5">
              <UnderlineTabs
                label={t("规则来源")}
                value={tab}
                onChange={(key) => setTab(key as RuleTab)}
                items={[
                  { key: "all", label: `${t("全部")} ${rules?.length ?? 0}` },
                  { key: "builtin", label: `${t("内置")} ${builtinCount}` },
                  { key: "custom", label: `${t("自定义")} ${customCount}` },
                  { key: "pack", label: `${t("远程包")} ${packCount}` },
                ]}
              />
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  value={category}
                  onChange={setCategory}
                  options={[
                    { value: "all", label: t("全部分类") },
                    ...categories.map((c) => ({ value: c, label: c })),
                  ]}
                  label={t("按分类筛选")}
                />
                <TextField
                  value={query}
                  onChange={setQuery}
                  label={t("搜索规则")}
                  placeholder={t("名称 / ID / 分类")}
                  className="w-48"
                />
              </div>
            </div>

            {error && <div className="px-4 py-3 text-xs text-destructive">{t("加载失败")}：{error}</div>}
            {!error && rules === null && <div className="px-4 py-8 text-center text-xs text-text-muted">{t("加载中…")}</div>}
            {!error && rules !== null && paged.length === 0 && (
              <div className="px-4 py-10 text-center text-sm text-text-muted">{t("没有匹配的规则")}</div>
            )}

            {paged.map((r) => {
              const ignored = settings.ignoredRuleIds.includes(r.id);
              return (
                <div
                  key={r.id}
                  className="flex w-full items-center gap-3 border-b border-border px-4 py-3 transition-colors last:border-b-0 hover:bg-surface-2/40"
                >
                  <button
                    type="button"
                    onClick={() => openDetail(r)}
                    aria-label={`${t("查看详情")} ${r.name}`}
                    className="focus-ring interactive flex min-w-0 flex-1 items-start gap-3 text-left"
                  >
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-sm font-medium">{r.name}</span>
                        {ignored && (
                          <span className="shrink-0 rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">{t("已忽略")}</span>
                        )}
                        <span className="shrink-0 rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">
                          {r.source === "custom" ? t("自定义") : r.source === "pack" ? t("远程包") : t("内置")}
                          {r.modified ? ` · ${t("已修改")}` : ""}
                        </span>
                        <span className="shrink-0 rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">{r.category}</span>
                      </span>
                      <span className="mt-1 block truncate text-xs text-text-secondary">
                        {r.impact || t("暂无简介")}
                      </span>
                    </span>
                  </button>
                  <Switch
                    checked={!ignored}
                    onChange={() => toggleRuleIgnored(r.id, ignored)}
                    label={`${r.name} ${t("参与扫描")}`}
                  />
                </div>
              );
            })}

          </section>
        </>
      ) : (
        <section className="card overflow-hidden rounded-xl border border-border">
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-2.5">
            <div className="flex items-center gap-2 text-sm font-medium">
              <Store size={15} className="text-accent" />
              {t("远程商店")}
              <span className="text-2xs text-text-muted">{remotePacks?.length ?? 0}</span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                icon={Link2}
                onClick={() => { setStoreUrlDraft(settings.ruleStoreURL); setStoreUrlOpen(true); }}
              >
                {t("清单地址")}
              </Button>
              <Button size="sm" icon={Upload} onClick={() => void importPack()}>{t("导入本地包")}</Button>
              <Button size="sm" icon={RefreshCw} onClick={() => void loadRemote(true)}>{t("刷新")}</Button>
            </div>
          </div>
          {!settings.ruleStoreURL && (
            <p className="border-b border-border bg-surface-2/40 px-4 py-2.5 text-xs text-text-muted">
              {t("未设置规则清单地址，当前显示本地缓存或内置清单。点击右上角「清单地址」可快速设置。")}
            </p>
          )}
          {remoteError && <div className="px-4 py-3 text-xs text-destructive">{t("加载失败")}：{remoteError}</div>}
          {!remoteError && remotePacks === null && (
            <div className="px-4 py-8 text-center text-xs text-text-muted">{t("加载中…")}</div>
          )}
          {!remoteError && remotePacks?.length === 0 && (
            <ToolEmptyState
              kind="tool"
              title={t("暂无远程规则包")}
              description={
                settings.ruleStoreURL
                  ? t("清单里还没有规则包，可刷新重试，或先导入本地规则包。")
                  : t("未设置规则清单地址，设置后可拉取远程规则包；也可以先导入本地规则包。")
              }
              action={
                <>
                  {!settings.ruleStoreURL && (
                    <Button
                      variant="primary"
                      icon={Link2}
                      onClick={() => { setStoreUrlDraft(settings.ruleStoreURL); setStoreUrlOpen(true); }}
                    >
                      {t("设置清单地址")}
                    </Button>
                  )}
                  <Button variant={!settings.ruleStoreURL ? "secondary" : "primary"} icon={RefreshCw} onClick={() => void loadRemote(true)}>
                    {t("刷新")}
                  </Button>
                  <Button variant="secondary" icon={Upload} onClick={() => void importPack()}>{t("导入本地包")}</Button>
                </>
              }
            />
          )}
          {remotePacks?.map((p) => (
            <button
              key={p.id}
              type="button"
              onClick={() => setRemoteDetail(p)}
              className="focus-ring interactive flex w-full items-start gap-3 border-b border-border px-4 py-3 text-left last:border-b-0 hover:bg-surface-2/40"
            >
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-sm font-medium">{p.name}</span>
                  <code className="shrink-0 rounded bg-surface-2 px-1.5 py-0.5 font-mono text-2xs text-text-muted">v{p.version}</code>
                  {p.installed && (
                    <span className="shrink-0 rounded bg-accent-soft px-1.5 py-0.5 text-2xs text-accent">
                      {p.enabled ? t("已安装") : t("已停用")}
                    </span>
                  )}
                  {p.updateAvailable && (
                    <span className="shrink-0 rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-accent">{t("有更新")}</span>
                  )}
                </span>
                <span className="mt-1 block truncate text-xs text-text-secondary">{p.description}</span>
                <span className="mt-1 block text-2xs text-text-muted">
                  {p.author ? `${p.author} · ` : ""}{p.ruleCount} {t("条规则")}
                </span>
              </span>
              <ChevronRight size={15} className="mt-1 shrink-0 text-text-muted" aria-hidden="true" />
            </button>
          ))}
        </section>
      )}

      <Modal
        open={statsOpen}
        onClose={() => setStatsOpen(false)}
        label={t("规则命中率")}
        width={520}
      >
        <div className="space-y-4">
          <h2 className="text-sm font-semibold">{t("规则命中率")}</h2>
          <p className="text-xs leading-relaxed text-text-secondary">
            {t("基于 {n} 次 GUI 扫描的本地累计统计。命中 = 规则实际量到内容，不受临时尺寸筛选影响；CLI / MCP 的临时扫描不计入分母。", { n: formatCount(stats?.totalScans ?? 0) })}
          </p>
          {rankedStats.length > 0 ? (
            <div className="space-y-2">
              {rankedStats.map((s) => (
                <div key={s.ruleId} className="flex items-center gap-3 text-xs">
                  <span className="min-w-0 flex-1 truncate text-text-secondary">
                    {s.name || s.ruleId}
                  </span>
                  <span className="shrink-0 tabular-nums text-text-muted">
                    {s.hits}/{s.scans} · {Math.round(s.hitRate * 100)}%
                  </span>
                  <span className="w-20 shrink-0 text-right tabular-nums text-text-secondary">
                    {formatBytes(s.lastBytes)}
                  </span>
                </div>
              ))}
            </div>
          ) : (
            <p className="text-xs text-text-muted">{t("还没有可统计的扫描命中，先运行一次扫描。")}</p>
          )}
        </div>
      </Modal>

      <Modal
        open={storeUrlOpen}
        onClose={() => setStoreUrlOpen(false)}
        label={t("设置规则清单地址")}
        width={520}
      >
        <div className="space-y-4">
          <h2 className="text-sm font-semibold">{t("设置规则清单地址")}</h2>
          <TextField
            value={storeUrlDraft}
            onChange={setStoreUrlDraft}
            label={t("规则清单地址")}
            placeholder="https://example.com/rules/registry.json"
            className="w-full"
          />
          <p className="text-xs text-text-muted">
            {t("填入 registry.json 的 http(s) 地址；留空时使用本地缓存或内置空清单。")}
          </p>
          <div className="flex justify-end gap-2">
            <Button size="sm" onClick={() => setStoreUrlOpen(false)}>{t("取消")}</Button>
            <Button
              size="sm"
              variant="primary"
              icon={Save}
              onClick={() => {
                useSettingsStore.getState().update("ruleStoreURL", storeUrlDraft.trim());
                setStoreUrlOpen(false);
                showToast(t("规则清单地址已保存"));
                void loadRemote(true);
              }}
            >
              {t("保存")}
            </Button>
          </div>
        </div>
      </Modal>

      <Drawer
        open={detail !== null}
        onClose={() => { setDetailId(null); setEditing(false); }}
        title={t("规则详情")}
      >        {detail && (
          <div className="space-y-5">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold">{detail.name}</h2>
                <span className="rounded bg-surface-2 px-1.5 py-0.5 text-2xs text-text-muted">
                  {detail.source === "custom" ? t("自定义") : detail.source === "pack" ? t("远程包") : t("内置")}
                  {detail.modified ? ` · ${t("已修改")}` : ""}
                </span>
              </div>
              <p className="mt-2 text-xs leading-relaxed text-text-secondary">
                {detail.impact || t("暂无简介")}
              </p>
              {detail.impactWarning && (
                <p className="mt-2 rounded-lg bg-destructive-soft px-3 py-2 text-xs text-destructive">
                  ⚠ {detail.impactWarning}
                </p>
              )}
            </div>

            <div>
              <h3 className="mb-2 text-xs font-medium text-text-muted">{t("基本信息")}</h3>
              <dl className="space-y-2 text-xs">
                <div className="flex justify-between gap-3"><dt className="text-text-muted">ID</dt><dd className="break-all text-right font-mono text-text-secondary">{detail.id}</dd></div>
                <div className="flex items-center justify-between gap-3">
                  <dt className="text-text-muted">{t("参与扫描")}</dt>
                  <dd>
                    <Switch
                      checked={!settings.ignoredRuleIds.includes(detail.id)}
                      onChange={() => toggleRuleIgnored(detail.id, settings.ignoredRuleIds.includes(detail.id))}
                      label={`${detail.name} ${t("参与扫描")}`}
                    />
                  </dd>
                </div>
                <div className="flex justify-between gap-3"><dt className="text-text-muted">{t("分类")}</dt><dd className="text-text-secondary">{detail.category}</dd></div>
                <div className="flex justify-between gap-3"><dt className="text-text-muted">{t("风险")}</dt><dd className="text-text-secondary">{riskLabel(detail.risk)}</dd></div>
                <div className="flex justify-between gap-3"><dt className="text-text-muted">{t("命中")}</dt><dd className="text-text-secondary">{detailStat ? `${detailStat.hits}/${detailStat.scans} · ${Math.round(detailStat.hitRate * 100)}% · ${formatBytes(detailStat.lastBytes)}` : t("暂无统计")}</dd></div>
              </dl>
            </div>

            <div>
              <h3 className="mb-2 text-xs font-medium text-text-muted">{t("路径范围")}</h3>
              {detail.paths.length > 0 ? (
                <div className="space-y-1.5">
                  {detail.paths.map((p) => (
                    <code key={p} className="block break-all rounded bg-surface-2 px-2.5 py-2 font-mono text-2xs text-text-secondary">{p}</code>
                  ))}
                </div>
              ) : (
                <p className="text-xs text-text-muted">{t("该规则没有路径范围")}</p>
              )}
            </div>

            {detail.guide.length > 0 && (
              <div>
                <h3 className="mb-2 text-xs font-medium text-text-muted">{t("官方命令")}</h3>
                <div className="space-y-1.5">
                  {detail.guide.map((g) => (
                    <code key={g} className="block break-all rounded bg-surface-2 px-2.5 py-2 font-mono text-2xs text-text-secondary">{g}</code>
                  ))}
                </div>
              </div>
            )}

            {detail.noPathDelete && (
              <p className="rounded-lg bg-surface-2 px-3 py-2 text-xs text-text-secondary">
                {t("该规则禁止按路径删除，仅提供官方命令引导。")}
              </p>
            )}

            {detail.source === "builtin" && (
              <div className="border-t border-border pt-4">
                <div className="flex items-center justify-between gap-3">
                  <h3 className="text-xs font-medium text-text-muted">{t("内置规则编辑")}</h3>
                  {canEdit && !editing && (
                    <Button size="sm" icon={Pencil} onClick={() => setEditing(true)}>{t("编辑")}</Button>
                  )}
                </div>
                {!settings.allowBuiltinRuleEdit && (
                  <p className="mt-2 text-xs text-text-muted">
                    {t("在设置 → 高级中开启「允许修改内置规则」后可编辑常用字段。")}
                  </p>
                )}
                {settings.allowBuiltinRuleEdit && !editing && (
                  <p className="mt-2 text-xs text-text-muted">
                    {detail.modified
                      ? t("当前使用本地覆盖；点击下方按钮可恢复内置原样。")
                      : t("当前为内置原样。")}
                  </p>
                )}
                {canEdit && editing && draft && (
                  <div className="mt-3 space-y-3">
                    <label className="block">
                      <span className="mb-1 block text-2xs text-text-muted">{t("名称")}</span>
                      <TextField value={draft.name} onChange={(v) => setDraft({ ...draft, name: v })} label={t("名称")} className="w-full" />
                    </label>
                    <label className="block">
                      <span className="mb-1 block text-2xs text-text-muted">{t("简介")}</span>
                      <TextField value={draft.impact} onChange={(v) => setDraft({ ...draft, impact: v })} label={t("简介")} className="w-full" />
                    </label>
                    <div className="flex gap-2">
                      <label className="min-w-0 flex-1">
                        <span className="mb-1 block text-2xs text-text-muted">{t("分类")}</span>
                        <Select
                          value={draft.category}
                          onChange={(v) => setDraft({ ...draft, category: v })}
                          options={Array.from(new Set([draft.category, ...categories])).map((c) => ({ value: c, label: c }))}
                          label={t("分类")}
                        />
                      </label>
                      <label className="min-w-0 flex-1">
                        <span className="mb-1 block text-2xs text-text-muted">{t("风险")}</span>
                        <Select
                          value={draft.risk}
                          onChange={(v) => setDraft({ ...draft, risk: v })}
                          options={riskOptions}
                          label={t("风险")}
                        />
                      </label>
                    </div>
                    <label className="block">
                      <span className="mb-1 block text-2xs text-text-muted">{t("路径（每行一条）")}</span>
                      <textarea
                        aria-label={t("路径（每行一条）")}
                        value={draft.paths}
                        onChange={(e) => setDraft({ ...draft, paths: e.target.value })}
                        rows={5}
                        className="focus-ring interactive w-full resize-y rounded-lg border border-border bg-surface px-3 py-2 font-mono text-2xs text-text shadow-sm"
                      />
                    </label>
                    <div className="flex flex-wrap justify-end gap-2">
                      {detail.modified && (
                        <Button size="sm" icon={RotateCcw} onClick={() => void resetEdit()}>{t("恢复内置")}</Button>
                      )}
                      <Button size="sm" onClick={() => setEditing(false)}>{t("取消")}</Button>
                      <Button size="sm" variant="primary" icon={Save} onClick={() => void saveEdit()}>{t("保存")}</Button>
                    </div>
                  </div>
                )}
                {settings.allowBuiltinRuleEdit && !editing && detail.modified && (
                  <div className="mt-3 flex justify-end">
                    <Button size="sm" icon={RotateCcw} onClick={() => void resetEdit()}>{t("恢复内置")}</Button>
                  </div>
                )}
              </div>
            )}
          </div>
        )}
      </Drawer>

      <Drawer
        open={remoteDetail !== null}
        onClose={() => setRemoteDetail(null)}
        title={t("规则包详情")}
      >
        {remoteDetail && (
          <div className="space-y-5">
            <div>
              <div className="flex flex-wrap items-center gap-2">
                <h2 className="text-base font-semibold">{remoteDetail.name}</h2>
                <code className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-2xs text-text-muted">v{remoteDetail.version}</code>
              </div>
              <p className="mt-2 text-xs leading-relaxed text-text-secondary">
                {remoteDetail.description || t("暂无简介")}
              </p>
            </div>
            <dl className="space-y-2 text-xs">
              <div className="flex justify-between gap-3"><dt className="text-text-muted">ID</dt><dd className="break-all text-right font-mono text-text-secondary">{remoteDetail.id}</dd></div>
              <div className="flex justify-between gap-3"><dt className="text-text-muted">{t("作者")}</dt><dd className="text-text-secondary">{remoteDetail.author || "—"}</dd></div>
              <div className="flex justify-between gap-3"><dt className="text-text-muted">{t("规则数量")}</dt><dd className="text-text-secondary">{remoteDetail.ruleCount}</dd></div>
              <div className="flex justify-between gap-3"><dt className="text-text-muted">{t("本机状态")}</dt><dd className="text-text-secondary">
                {remoteDetail.installed ? `${t("已安装")} v${remoteDetail.installedVersion}${remoteDetail.enabled ? "" : ` · ${t("已停用")}`}` : t("未安装")}
              </dd></div>
            </dl>
            <p className="rounded-lg bg-surface-2 px-3 py-2 text-xs text-text-secondary">
              {t("远程规则只含路径与引导，禁止自动执行命令；覆盖内置规则需先在设置中开启「允许修改内置规则」。")}
            </p>
            <div className="flex flex-wrap justify-end gap-2 border-t border-border pt-4">
              {remoteDetail.installed && (
                <>
                  <Button size="sm" icon={RotateCcw} onClick={() => setUninstallConfirm(remoteDetail)}>{t("卸载")}</Button>
                  <Button size="sm" icon={Check} onClick={() => void runPackAction(remoteDetail.id, () => setRulePackEnabled(remoteDetail.id, !remoteDetail.enabled), remoteDetail.enabled ? "规则包已停用" : "规则包已启用")}>
                    {remoteDetail.enabled ? t("停用") : t("启用")}
                  </Button>
                </>
              )}
              {(!remoteDetail.installed || remoteDetail.updateAvailable) && (
                <Button
                  size="sm"
                  variant="primary"
                  icon={Download}
                  spinning={remoteBusy === remoteDetail.id}
                  disabled={!!remoteBusy}
                  onClick={() => void runPackAction(remoteDetail.id, () => downloadRulePack(remoteDetail.id), remoteDetail.installed ? "规则包已更新" : "规则包已安装")}
                >
                  {remoteDetail.installed ? t("更新") : t("安装")}
                </Button>
              )}
            </div>
          </div>
        )}
      </Drawer>

      <Modal
        open={uninstallConfirm !== null}
        onClose={() => setUninstallConfirm(null)}
        label={t("卸载规则包")}
      >
        <div className="space-y-4">
          <h2 className="text-sm font-semibold">{t("卸载规则包")}</h2>
          <p className="text-xs leading-relaxed text-text-secondary">
            {t("确定卸载")} {uninstallConfirm?.name}？{t("卸载后该规则包的规则不再参与扫描。")}
          </p>
          <div className="flex justify-end gap-2">
            <Button size="sm" onClick={() => setUninstallConfirm(null)}>{t("取消")}</Button>
            <Button
              size="sm"
              variant="danger"
              icon={RotateCcw}
              disabled={!uninstallConfirm}
              onClick={() => {
                if (uninstallConfirm) void runPackAction(uninstallConfirm.id, () => uninstallRulePack(uninstallConfirm.id), "规则包已卸载");
              }}
            >
              {t("卸载")}
            </Button>
          </div>
        </div>
      </Modal>
    </ToolPageShell>
  );
}
