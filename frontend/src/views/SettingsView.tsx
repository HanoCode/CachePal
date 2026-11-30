import { useEffect, useState } from "react";
import {
  Settings2,
  Eraser,
  Bell,
  ScrollText,
  SlidersHorizontal,
  RotateCcw,
  Folder,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { Settings } from "@/services/types";
import { useSettingsStore } from "@/stores/settingsStore";
import { useUpdateStore } from "@/stores/updateStore";
import { Button } from "@/components/Button";
import { NumberField, Segmented, Select, Switch } from "@/components/controls";

const SECTIONS: { key: string; label: string; icon: LucideIcon }[] = [
  { key: "general", label: "通用", icon: Settings2 },
  { key: "cleaning", label: "清理", icon: Eraser },
  { key: "notifications", label: "通知", icon: Bell },
  { key: "rules", label: "规则", icon: ScrollText },
  { key: "advanced", label: "高级", icon: SlidersHorizontal },
];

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
  const { settings, loaded, load, update, reset } = useSettingsStore();
  const [section, setSection] = useState("general");
  // 版本号来自后端（构建时通过 -ldflags 注入），未取到前显示占位。
  const version = useUpdateStore((s) => s.status?.current) || "…";

  useEffect(() => {
    if (!loaded) void load();
  }, [loaded, load]);

  if (!loaded) {
    return <div className="flex flex-1 items-center justify-center text-text-muted">加载设置…</div>;
  }

  const set = <K extends keyof Settings>(key: K) => (v: Settings[K]) => update(key, v);

  return (
    <div className="flex min-h-0 flex-1">
      {/* Secondary nav */}
      <nav className="flex w-44 shrink-0 flex-col gap-0.5 border-r border-border p-3">
        {SECTIONS.map(({ key, label, icon: Icon }) => (
          <button
            key={key}
            type="button"
            onClick={() => setSection(key)}
            className={`focus-ring interactive flex h-[var(--control-h-lg)] items-center gap-2 rounded-lg px-3 text-sm ${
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
      <div className="flex-1 overflow-auto p-6">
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
                <Row title="自动更新内置规则" description="保持 agent 与工具缓存路径规则为最新">
                  <Switch
                    checked={settings.autoUpdateRules}
                    onChange={set("autoUpdateRules")}
                    label="自动更新内置规则"
                  />
                </Row>
              </Card>
            </>
          )}

          {/* ── 高级 ────────────────────────────────────────────────────────── */}
          {section === "advanced" && (
            <>
              <h1 className="mb-5 text-xl font-semibold">高级</h1>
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
                  title="扫描系统级缓存"
                  description="包含系统应用缓存，部分项需要管理员权限"
                >
                  <Switch
                    checked={settings.scanSystemCaches}
                    onChange={set("scanSystemCaches")}
                    label="扫描系统级缓存"
                  />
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
