import { useState } from "react";
import { Download, ShieldAlert, Trash2 } from "lucide-react";
import { toolTabClass } from "@/components/ToolPageShell";
import { useT } from "@/lib/i18n";
import { AppUpdatesView } from "@/views/AppUpdatesView";
import { UninstallView } from "@/views/UninstallView";
import { ResiduesView } from "@/views/ResiduesView";

type Tab = "uninstall" | "residues" | "updates";

/** 应用管理：保留原有卸载能力，并新增「扫描应用 → 检查更新 → 更新」。 */
export function AppManagementView() {
  const [tab, setTab] = useState<Tab>("uninstall");
  const t = useT();

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex shrink-0 items-center gap-1 border-b border-border bg-surface px-6 py-2.5">
        <button type="button" onClick={() => setTab("uninstall")} className={toolTabClass(tab === "uninstall")}>
          <Trash2 size={14} className="mr-1.5 inline" />{t("卸载")}
        </button>
        <button type="button" onClick={() => setTab("residues")} className={toolTabClass(tab === "residues")}>
          <ShieldAlert size={14} className="mr-1.5 inline" />{t("残留")}
        </button>
        <button type="button" onClick={() => setTab("updates")} className={toolTabClass(tab === "updates")}>
          <Download size={14} className="mr-1.5 inline" />{t("更新")}
        </button>
      </div>
      {tab === "uninstall" ? <UninstallView /> : tab === "residues" ? <ResiduesView /> : <AppUpdatesView />}
    </div>
  );
}
