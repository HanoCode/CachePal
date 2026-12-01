import { useEffect, useState } from "react";
import { useScrollFade } from "@/lib/useScrollFade";
import {
  Settings2,
  Eraser,
  Bell,
  ScrollText,
  SlidersHorizontal,
  RotateCcw,
  Folder,
  Bot,
  ChevronLeft,
  ChevronRight,
  Wrench,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { Settings, SourceCategory } from "@/services/types";
import { ALL_SCAN_CATEGORIES, DEFAULT_SCAN_CATEGORIES } from "@/services/types";
import { CATEGORY_META, categoryLabel } from "@/lib/vendors";
import { useT } from "@/lib/i18n";
import { useSettingsStore } from "@/stores/settingsStore";
import { fetchRules, type RuleInfo } from "@/services/api";
import { useUpdateStore } from "@/stores/updateStore";
import { Button } from "@/components/Button";
import { NumberField, Segmented, Select, Switch } from "@/components/controls";

const SECTIONS: { key: string; label: string; icon: LucideIcon }[] = [
  { key: "general", label: "通用", icon: Settings2 },
  { key: "cleaning", label: "清理", icon: Eraser },
  { key: "ai", label: "AI 工具", icon: Bot },
  { key: "notifications", label: "通知", icon: Bell },
  { key: "rules", label: "规则", icon: ScrollText },
  { key: "advanced", label: "高级", icon: SlidersHorizontal },
  { key: "sysmaint", label: "系统维护", icon: Wrench },
];

/** 扫描分类说明文案的键；渲染时交给 t()，语言切换即时生效。 */
const CATEGORY_HELP_KEY: Record<SourceCategory, string> = {
  agent: "AI Agent 日志、运行缓存与本地模型（模型仅测量）",
  devtool: "IDE / 编辑器缓存（VS Code、Cursor、JetBrains）",
  devenv: "包管理器与构建缓存（npm、Go、Rust 等）",
  browser: "Chrome / Edge / Firefox 浏览器缓存",
  system: "系统目录缓存，部分项需管理员权限",
  social: "微信 / QQ / 钉钉 / 飞书等聊天工具的缓存",
  office: "WPS / Office / 邮件客户端等办公应用的缓存",
  game: "Steam / Epic 等游戏平台与游戏缓存",
  diagnostic: "图标 / 预览 / 字体缓存诊断修复，不是空间清理；默认关闭",
  other: "自定义规则与未归类缓存",
};
const SCAN_CATEGORY_OPTIONS = [...ALL_SCAN_CATEGORIES].sort(
  (a, b) => CATEGORY_META[a].order - CATEGORY_META[b].order,
);

/** A labeled row: title + description on the left, control on the right. */
function Row({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children: React.ReactNode;
}) {
  return (
    <div className="flex min-h-[var(--row-h-lg)] items-center justify-between gap-6 px-5 py-3.5">
      <div className="min-w-0 flex-1">
        <div className="text-md">{title}</div>
        {description && <div className="mt-0.5 text-xs text-text-muted">{description}</div>}
      </div>
      <div className="shrink-0">{children}</div>
    </div>
  );
}

/** Card with a section title above a bordered control group (SkillHub style:
    white card, hairline border, soft shadow, rounded-xl group). */
function Card({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="mb-6">
      <h2 className="mb-2 px-1 text-sm font-medium text-text-secondary">{title}</h2>
      <div className="card divide-y divide-border overflow-hidden rounded-xl">
        {children}
      </div>
    </section>
  );
}

export function SettingsView() {
  const scrollRef = useScrollFade<HTMLDivElement>();
  const { settings, loaded, load, update, reset } = useSettingsStore();
  const t = useT();
  const [section, setSection] = useState("general");
  const [newIgnore, setNewIgnore] = useState("");
  // 规则明细：进入规则页时加载一次，只读。
  const [rules, setRules] = useState<RuleInfo[] | null>(null);
  const [rulesError, setRulesError] = useState<string | null>(null);
  const [rulesPageSize, setRulesPageSize] = useState(20);
  const [rulesPage, setRulesPage] = useState(1);
  useEffect(() => {
    if (section !== "rules" || rules !== null) return;
    let cancelled = false;
    fetchRules()
      .then((list) => {
        if (!cancelled) setRules(list);
      })
      .catch((e) => {
        if (!cancelled) setRulesError(String(e));
      });
    return () => {
      cancelled = true;
    };
  }, [section, rules]);
  // 版本号来自后端（构建时通过 -ldflags 注入），未取到前显示占位。
  const version = useUpdateStore((s) => s.status?.current) || "…";

  useEffect(() => {
    if (!loaded) void load();
  }, [loaded, load]);

  if (!loaded) {
    return <div className="flex flex-1 items-center justify-center text-text-muted">加载设置…</div>;
  }

  const set = <K extends keyof Settings>(key: K) => (v: Settings[K]) => update(key, v);

  const ruleCount = rules?.length ?? 0;
  const rulesTotalPages = Math.max(1, Math.ceil(ruleCount / rulesPageSize));
  const rulesCurrentPage = Math.min(rulesPage, rulesTotalPages);
  const pagedRules = rules?.slice((rulesCurrentPage - 1) * rulesPageSize, rulesCurrentPage * rulesPageSize) ?? [];

  const selectedCategories = settings.scanCategories?.length ? settings.scanCategories : ALL_SCAN_CATEGORIES;
  const toggleCategory = (key: SourceCategory, checked: boolean) => {
    const next = checked
      ? ALL_SCAN_CATEGORIES.filter((c) => c === key || selectedCategories.includes(c))
      : selectedCategories.filter((c) => c !== key);
    // 后端把空数组视为「不限制」，UI 必须至少保留一类，避免误回到全类型扫描。
    if (next.length === 0) return;
    update("scanCategories", next);
  };

  return (
    <div className="flex min-h-0 flex-1">
      {/* Secondary nav */}
      <nav className="flex w-44 shrink-0 flex-col gap-0.5 border-r border-border p-3">
        {SECTIONS.map(({ key, label, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setSection(key)}
            className={`icon-tilt focus-ring interactive flex h-[var(--control-h-lg)] items-center gap-2 rounded-lg px-3 text-sm ${
              section === key
                ? "bg-accent-soft font-medium text-accent"
                : "text-text-secondary hover:bg-surface-2 hover:text-text"
            }`}
          >
            <Icon size={15} />
            {label}
          </button>
        ))}
        <div className="flex-1" />
        <Button variant="ghost" icon={RotateCcw} size="sm" onClick={reset}>
          恢复默认
        </Button>
      </nav>

      {/* Panel（在模态弹窗内随容器宽度自适应） */}
      <div ref={scrollRef} className="scroll-fade flex-1 overflow-auto p-6">
        <div className="mx-auto max-w-[560px]">
          {/* ── 通用 ────────────────────────────────────────────────────────── */}
          {section === "general" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">通用</h1>
              <Card title="外观">
                <Row title="主题" description="选择浅色或深色外观，跟随系统会自动切换">
                  <Segmented
                    label="主题"
                    value={settings.theme}
                    onChange={set("theme")}
                    options={[
                      { value: "light", label: "浅色" },
                      { value: "dark", label: "深色" },
                      { value: "system", label: "跟随系统" },
                    ]}
                  />
                </Row>
                <Row title="语言" description="界面显示语言，更改后立即生效">
                  <Select
                    label="语言"
                    value={settings.language}
                    onChange={set("language")}
                    options={[
                      { value: "zh-CN", label: "简体中文" },
                      { value: "en", label: "English" },
                    ]}
                  />
                </Row>
              </Card>
              <Card title="更新">
                <Row title="自动检查更新" description="每天检查一次新版本，发现后自动下载，重启即可更新">
                  <Switch
                    checked={settings.autoCheckUpdates}
                    onChange={set("autoCheckUpdates")}
                    label="自动检查更新"
                  />
                </Row>
              </Card>
              <Card title="窗口">
                <Row title="点击关闭按钮时" description="关闭窗口是隐藏到托盘还是退出应用">
                  <Segmented
                    label="关闭行为"
                    value={settings.closeAction}
                    onChange={set("closeAction")}
                    options={[
                      { value: "tray", label: "最小化到托盘" },
                      { value: "quit", label: "退出" },
                    ]}
                  />
                </Row>
              </Card>
            </>
          )}

          {/* ── 清理 ────────────────────────────────────────────────────────── */}
          {section === "cleaning" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">清理</h1>
              <Card title="默认行为">
                <Row title="默认删除方式" description="永久删除不可恢复，建议默认用废纸篓（§3.3）">
                  <Select
                    label="默认删除方式"
                    value={settings.defaultMethod}
                    onChange={set("defaultMethod")}
                    options={[
                      { value: "trash", label: "移到废纸篓" },
                      { value: "permanent", label: "永久删除" },
                    ]}
                  />
                </Row>
                <Row
                  title="保留最近使用项"
                  description="最近 N 天内使用过的缓存不会被推荐清理"
                >
                  <NumberField
                    label="保留天数"
                    value={settings.keepRecentDays}
                    onChange={set("keepRecentDays")}
                    unit="天"
                    min={0}
                    max={365}
                  />
                </Row>
                <Row
                  title="扫描历史记录数"
                  description="每次扫描都记录到清理历史页底部，0 = 不记录"
                >
                  <NumberField
                    label="扫描历史记录数"
                    value={settings.scanHistoryCount}
                    onChange={set("scanHistoryCount")}
                    unit="条"
                    min={0}
                    max={50}
                  />
                </Row>
                <Row
                  title="扫描趋势差分"
                  description="默认关；开启后只读持久化每次扫描的大小，在概览展示 7/30 天增长榜，不自动删除"
                >
                  <Switch
                    checked={settings.scanTrendEnabled}
                    onChange={set("scanTrendEnabled")}
                    label="扫描趋势差分"
                  />
                </Row>
              </Card>
              <Card title="自动清理">
                <Row title="启用定时清理" description="按计划自动清理可再生缓存项，不会触碰会话数据">
                  <Switch
                    checked={settings.autoClean}
                    onChange={set("autoClean")}
                    label="启用定时清理"
                  />
                </Row>
                {settings.autoClean && (
                  <Row title="清理频率">
                    <Select
                      label="清理频率"
                      value={settings.autoCleanSchedule}
                      onChange={set("autoCleanSchedule")}
                      options={[
                        { value: "daily", label: "每天" },
                        { value: "weekly", label: "每周" },
                        { value: "monthly", label: "每月" },
                      ]}
                    />
                  </Row>
                )}
              </Card>
            </>
          )}

          {/* ── AI 工具 ─────────────────────────────────────────────────────── */}
          {section === "ai" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">AI 工具</h1>
              <Card title="会话归档删除">
                <Row
                  title="启用会话归档"
                  description="超出保留期的会话先 gzip 归档到冷目录，原件删除仍走回收站；归档目录不会被任何规则扫描。默认关"
                >
                  <Switch
                    checked={settings.sessionArchiveEnabled}
                    onChange={set("sessionArchiveEnabled")}
                    label="启用会话归档"
                  />
                </Row>
                {settings.sessionArchiveEnabled && (
                  <>
                    <Row title="最大保留天数" description="会话创建超过该天数才可能归档；Codex 默认 14 天，其他 30 天">
                      <NumberField
                        label="最大保留天数"
                        value={settings.sessionArchiveMaxAgeDays}
                        onChange={set("sessionArchiveMaxAgeDays")}
                        unit="天"
                        min={7}
                        max={365}
                      />
                    </Row>
                    <Row title="不活跃天数" description="会话最后活动超过该天数才归档，与保留天数同时满足">
                      <NumberField
                        label="不活跃天数"
                        value={settings.sessionArchiveMaxInactivityDays}
                        onChange={set("sessionArchiveMaxInactivityDays")}
                        unit="天"
                        min={1}
                        max={365}
                      />
                    </Row>
                    <Row title="每工具保留会话数" description="超出数量时归档最旧的会话">
                      <NumberField
                        label="每工具保留会话数"
                        value={settings.sessionArchiveMaxSessionsPerAgent}
                        onChange={set("sessionArchiveMaxSessionsPerAgent")}
                        unit="个"
                        min={1}
                        max={200}
                      />
                    </Row>
                  </>
                )}
              </Card>
              <Card title="技能管理">
                <Row title="启用技能管理" description="在侧栏「技能」页列出各 AI 工具技能目录中的技能，支持移除（进回收站）">
                  <Switch
                    checked={settings.skillsManagement}
                    onChange={set("skillsManagement")}
                    label="启用技能管理"
                  />
                </Row>
                {settings.skillsManagement && (
                  <>
                    <Row
                      title="久未使用窗口"
                      description="技能清单按调用证据判断「久未使用」的最短天数；窗口过短容易误判"
                    >
                      <NumberField
                        label="久未使用窗口"
                        value={settings.skillIdleWindowDays}
                        onChange={set("skillIdleWindowDays")}
                        unit="天"
                        min={7}
                        max={365}
                      />
                    </Row>
                    <div className="border-t border-border px-5 py-3.5">
                      <div className="text-sm">扫描目录</div>
                      <div className="mt-0.5 text-xs text-text-secondary">
                        以下目录的直接子项会被识别为技能（~ 表示用户主目录）
                      </div>
                      <ul className="mt-2 space-y-1">
                        {(settings.skillDirs ?? []).map((d) => (
                          <li key={d}>
                            <code className="rounded bg-surface-2 px-2 py-1 font-mono text-2xs text-text-secondary">
                              {d}
                            </code>
                          </li>
                        ))}
                      </ul>
                    </div>
                  </>
                )}
              </Card>
            </>
          )}

          {/* ── 通知 ────────────────────────────────────────────────────────── */}
          {section === "notifications" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">通知</h1>
              <Card title="系统通知">
                <Row title="清理完成后通知" description="后台清理结束或任务失败时弹出系统通知">
                  <Switch
                    checked={settings.notifyOnComplete}
                    onChange={set("notifyOnComplete")}
                    label="清理完成后通知"
                  />
                </Row>
                <Row title="低磁盘提醒阈值" description="可用空间低于该值时提醒扫描">
                  <NumberField
                    label="低磁盘阈值"
                    value={settings.lowDiskThresholdGb}
                    onChange={set("lowDiskThresholdGb")}
                    unit="GB"
                    min={1}
                    max={500}
                  />
                </Row>
              </Card>
            </>
          )}

          {/* ── 规则 ────────────────────────────────────────────────────────── */}
          {section === "rules" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">规则</h1>
              <Card title="扫描规则">
                <Row title="自定义规则目录" description="放置自定义扫描规则的目录（每个 JSON 一条规则）">
                  <div className="flex items-center gap-2">
                    <code className="rounded bg-surface-2 px-2 py-1 font-mono text-2xs text-text-secondary">
                      {settings.customRulesDir}
                    </code>
                    <Button variant="secondary" icon={Folder} size="sm">
                      打开
                    </Button>
                  </div>
                </Row>
              </Card>
              <Card title={rules ? `规则明细（${rules.length} 条）` : "规则明细"}>
                {rulesError && (
                  <div className="px-5 py-3.5 text-xs text-text-muted">加载失败：{rulesError}</div>
                )}
                {!rulesError && rules === null && (
                  <div className="px-5 py-3.5 text-xs text-text-muted">加载中…</div>
                )}
                {pagedRules.map((r) => (
                  <div key={r.id} className="border-t border-border px-5 py-3 first:border-t-0">
                    <div className="flex items-center justify-between gap-3">
                      <span className="text-md">{r.name}</span>
                      <code className="font-mono text-2xs text-text-muted">{r.id}</code>
                    </div>
                    {r.impact && <div className="mt-0.5 text-xs text-text-secondary">{r.impact}</div>}
                    <div className="mt-1 text-2xs text-text-muted">分类：{r.category}</div>
                    {r.paths.length > 0 && (
                      <ul className="mt-1 space-y-0.5">
                        {r.paths.map((p) => (
                          <li key={p}>
                            <code className="font-mono text-2xs text-text-secondary">{p}</code>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                ))}
              </Card>
              {rules && ruleCount > 0 && (
                <div className="-mt-4 mb-6 flex flex-wrap items-center justify-between gap-3 text-xs text-text-muted">
                  <label className="flex items-center gap-2">
                    每页
                    <select
                      value={rulesPageSize}
                      onChange={(e) => {
                        setRulesPageSize(Number(e.target.value));
                        setRulesPage(1);
                      }}
                      className="focus-ring h-[var(--control-h)] rounded-lg border border-border bg-surface-2 px-2 text-xs text-text"
                      aria-label="每页显示数量"
                    >
                      {[10, 20, 50, 100].map((n) => (
                        <option key={n} value={n}>
                          {n}
                        </option>
                      ))}
                    </select>
                    条
                  </label>
                  <div className="flex items-center gap-2">
                    <span>
                      {(rulesCurrentPage - 1) * rulesPageSize + 1}-
                      {Math.min(rulesCurrentPage * rulesPageSize, ruleCount)} / {ruleCount}
                    </span>
                    <Button
                      variant="ghost"
                      size="sm"
                      icon={ChevronLeft}
                      disabled={rulesCurrentPage <= 1}
                      onClick={() => setRulesPage(rulesCurrentPage - 1)}
                      aria-label="上一页"
                    />
                    <span>
                      {rulesCurrentPage} / {rulesTotalPages}
                    </span>
                    <Button
                      variant="ghost"
                      size="sm"
                      icon={ChevronRight}
                      disabled={rulesCurrentPage >= rulesTotalPages}
                      onClick={() => setRulesPage(rulesCurrentPage + 1)}
                      aria-label="下一页"
                    />
                  </div>
                </div>
              )}
            </>
          )}

          {/* ── 高级 ────────────────────────────────────────────────────────── */}
          {section === "sysmaint" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">系统维护</h1>
              <div className="mb-4 rounded-lg border border-border bg-surface-2 px-4 py-3 text-xs text-text-secondary">
                这些功能不参与主清理流程，删除一律进回收站；引导类操作只提供官方命令，不会代为执行。全部默认关闭。
              </div>
              <Card title="菜单栏仪表盘">
                <Row title="托盘显示磁盘余量" description="托盘菜单每秒展示磁盘可用空间与占用条，仅文案变化时刷新，空闲零开销">
                  <Switch
                    checked={settings.sysmaintMetrics}
                    onChange={set("sysmaintMetrics")}
                    label="托盘显示磁盘余量"
                  />
                </Row>
              </Card>
              <Card title="进程与启动项">
                <Row title="进程管理" description="列出正在运行的进程，可结束当前用户的进程；结束 AI agent 进程前会额外确认">
                  <Switch
                    checked={settings.sysmaintProcess}
                    onChange={set("sysmaintProcess")}
                    label="启用进程管理"
                  />
                </Row>
                <Row title="开机启动项" description="列出用户级开机启动项，可禁用/启用（macOS）；Windows 为只读查看">
                  <Switch
                    checked={settings.sysmaintStartup}
                    onChange={set("sysmaintStartup")}
                    label="启用启动项管理"
                  />
                </Row>
              </Card>
              <Card title="应用与系统">
                <Row title="应用卸载" description="应用本体 + 12 类残留一并列清单，勾选后进回收站；系统应用不可卸载">
                  <Switch
                    checked={settings.sysmaintUninstall}
                    onChange={set("sysmaintUninstall")}
                    label="启用应用卸载"
                  />
                </Row>
                <Row title="注册表清理（Windows）" description="只扫文件关联残留，铁证条件全部满足才列出；删除前自动导出 .reg 备份">
                  <Switch
                    checked={settings.sysmaintRegistry}
                    onChange={set("sysmaintRegistry")}
                    label="启用注册表清理"
                  />
                </Row>
                <Row title="系统瘦身（Windows）" description="测量休眠文件与 WinSxS 占用，只提供官方命令（powercfg / DISM），不代为执行">
                  <Switch
                    checked={settings.sysmaintSlim}
                    onChange={set("sysmaintSlim")}
                    label="启用系统瘦身"
                  />
                </Row>
              </Card>
            </>
          )}

          {section === "advanced" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">高级</h1>
              <Card title="应用卸载残留">
                <Row
                  title="启用残留扫描"
                  description="默认关；只列出卸载后遗留的目录，按风险分档，全部默认不勾，Group Containers 等仅审核"
                >
                  <Switch
                    checked={settings.appResidueEnabled}
                    onChange={set("appResidueEnabled")}
                    label="启用残留扫描"
                  />
                </Row>
              </Card>
              <Card title="确认与安全">
                <Row
                  title="清理确认策略"
                  description="控制点击清理前是否弹出清单确认（§3.3）"
                >
                  <Select
                    label="确认策略"
                    value={settings.confirmPolicy}
                    onChange={set("confirmPolicy")}
                    options={[
                      { value: "always", label: "每次都确认" },
                      { value: "non-regenerable", label: "仅不可再生项确认" },
                      { value: "never", label: "不再询问" },
                    ]}
                  />
                </Row>
              </Card>
              <Card title="扫描范围">
                <Row
                  title="扫描的缓存分类"
                  description="未勾选的分类不参与扫描，至少保留一个"
                >
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => update("scanCategories", [...DEFAULT_SCAN_CATEGORIES])}
                  >
                    恢复默认分类
                  </Button>
                </Row>
                {SCAN_CATEGORY_OPTIONS.map((key) => (
                  <Row key={key} title={categoryLabel(key)} description={t(CATEGORY_HELP_KEY[key])}>
                    <Switch
                      checked={selectedCategories.includes(key)}
                      onChange={(v) => toggleCategory(key, v)}
                      label={`${categoryLabel(key)}扫描分类`}
                    />
                  </Row>
                ))}
                <Row
                  title="扫描系统级缓存"
                  description="需先勾选「系统」分类，再开启此开关扫描需管理员权限的目录"
                >
                  <Switch
                    checked={settings.scanSystemCaches}
                    onChange={set("scanSystemCaches")}
                    label="扫描系统级缓存"
                  />
                </Row>
              </Card>
              <Card title="不再清理的项目">
                {settings.ignoredRuleIds.length === 0 ? (
                  <div className="px-5 py-3.5 text-xs text-text-muted">暂无忽略项</div>
                ) : (
                  settings.ignoredRuleIds.map((id) => (
                    <Row key={id} title={id} description="该规则不再出现在扫描结果中">
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() =>
                          update(
                            "ignoredRuleIds",
                            settings.ignoredRuleIds.filter((x) => x !== id),
                          )
                        }
                      >
                        恢复
                      </Button>
                    </Row>
                  ))
                )}
                <Row title="添加规则 ID" description="输入规则 ID 后不再扫描该项">
                  <div className="flex gap-2">
                    <input
                      value={newIgnore}
                      onChange={(e) => setNewIgnore(e.target.value)}
                      placeholder="例如 npm-cache"
                      className="focus-ring h-[var(--control-h)] rounded-lg border border-border bg-surface px-2 text-2xs"
                    />
                    <Button
                      variant="secondary"
                      size="sm"
                      disabled={!newIgnore.trim()}
                      onClick={() => {
                        const id = newIgnore.trim();
                        if (!settings.ignoredRuleIds.includes(id)) {
                          update("ignoredRuleIds", [...settings.ignoredRuleIds, id]);
                        }
                        setNewIgnore("");
                      }}
                    >
                      添加
                    </Button>
                  </div>
                </Row>
              </Card>
              <p className="text-xs text-text-muted">
                关于 CachePal · 版本 {version}（Wails3 + React）。确认策略不会作用于不可恢复的会话数据——这类数据永远需要二次确认。
              </p>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
