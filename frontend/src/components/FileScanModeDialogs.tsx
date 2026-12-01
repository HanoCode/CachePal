import { useEffect, useState } from "react";
import { FolderPlus, HardDrive, X } from "lucide-react";
import { Button } from "@/components/Button";
import { Modal } from "@/components/Modal";
import { Select } from "@/components/controls";
import { fetchDiskVolumes, type DiskVolume } from "@/services/api";
import { formatBytes } from "@/lib/format";

/** 选择磁盘：卷列表来自真实挂载点；系统盘始终参与，其他盘可选。 */
export function VolumeScanDialog({
  open,
  onClose,
  onConfirm,
  t,
}: {
  open: boolean;
  onClose: () => void;
  onConfirm: (roots: string[]) => void;
  t: (key: string, params?: Record<string, string | number>) => string;
}) {
  const [volumes, setVolumes] = useState<DiskVolume[]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [loading, setLoading] = useState(false);
  const [denied, setDenied] = useState(false);

  useEffect(() => {
    if (!open) return;
    let active = true;
    setLoading(true);
    void fetchDiskVolumes()
      .then((dto) => {
        if (!active) return;
        setDenied(dto.denied);
        setVolumes(dto.volumes.filter((v) => !v.mountPoint.startsWith("/System/") && !v.mountPoint.startsWith("/dev")));
      })
      .catch(() => {
        if (active) setVolumes([]);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [open]);

  const system = volumes.find((v) => v.mountPoint === "/" || /^[A-Za-z]:[\\/]?$/.test(v.mountPoint));
  const others = volumes.filter((v) => v !== system);

  const toggle = (mount: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(mount)) next.delete(mount);
      else next.add(mount);
      return next;
    });
  };

  const confirm = () => {
    const roots = [...new Set([...(system ? [system.mountPoint] : []), ...selected])];
    onConfirm(roots);
  };

  return (
    <Modal open={open} onClose={onClose} label={t("选择要扫描的磁盘")} width={520}>
      <h2 className="text-lg font-semibold text-text">{t("选择要扫描的磁盘")}</h2>
      <p className="mt-1 text-xs text-text-secondary">{t("系统盘始终扫描；选择其他磁盘可查找更多开发文件")}</p>

      <div className="mt-4 space-y-1.5">
        {system && (
          <div className="flex items-center gap-3 rounded-lg border border-border bg-surface-2 px-3 py-2.5">
            <HardDrive size={16} className="shrink-0 text-accent" />
            <span className="min-w-0 flex-1 truncate text-sm text-text">{t("系统盘 · 始终扫描")}</span>
            <span className="tabular text-2xs text-text-muted">
              {t("可用 {size}", { size: formatBytes(system.availableBytes) })}
            </span>
          </div>
        )}
        {others.map((v) => {
          const checked = selected.has(v.mountPoint);
          return (
            <button
              key={v.mountPoint}
              type="button"
              onClick={() => toggle(v.mountPoint)}
              aria-pressed={checked}
              className="focus-ring interactive flex w-full items-center gap-3 rounded-lg border border-border px-3 py-2.5 text-left hover:bg-surface-2"
            >
              <span
                className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border ${checked ? "border-accent bg-accent text-white" : "border-border-strong bg-surface"}`}
              >
                {checked && <span className="text-2xs leading-none">✓</span>}
              </span>
              <HardDrive size={16} className="shrink-0 text-text-muted" />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm text-text">{v.name}</span>
                <span className="block truncate font-mono text-2xs text-text-muted" title={v.mountPoint}>{v.mountPoint}</span>
              </span>
              <span className="tabular shrink-0 text-2xs text-text-muted">
                {t("可用 {size}", { size: formatBytes(v.availableBytes) })}
              </span>
            </button>
          );
        })}
        {!loading && volumes.length === 0 && (
          <p className="rounded-lg border border-dashed border-border px-3 py-6 text-center text-xs text-text-muted">
            {denied ? t("磁盘空间分析未启用") : t("未发现可用磁盘")}
          </p>
        )}
      </div>

      <div className="mt-5 flex items-center justify-between gap-3">
        <span className="text-xs text-text-secondary">
          {selected.size > 0 ? t("已选择 {count} 个磁盘", { count: selected.size }) : t("仅扫描系统盘")}
        </span>
        <div className="flex gap-2">
          <Button onClick={onClose}>{t("取消")}</Button>
          <Button variant="primary" onClick={confirm} disabled={loading || volumes.length === 0}>
            {t("开始扫描")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

/** 自定义清理：用户指定目录 + 大小条件；目录选择复用系统原生对话框。 */
export function CustomScanDialog({
  open,
  onClose,
  roots,
  threshold,
  presets,
  unit,
  onThresholdChange,
  onAddRoot,
  onRemoveRoot,
  onConfirm,
  t,
}: {
  open: boolean;
  onClose: () => void;
  roots: string[];
  threshold: number;
  presets: number[];
  unit: string;
  onThresholdChange: (value: number) => void;
  onAddRoot: () => void;
  onRemoveRoot: (path: string) => void;
  onConfirm: () => void;
  t: (key: string, params?: Record<string, string | number>) => string;
}) {
  const options = presets.includes(threshold) ? presets : [threshold, ...presets];
  return (
    <Modal open={open} onClose={onClose} label={t("自定义清理")} width={520}>
      <h2 className="text-lg font-semibold text-text">{t("自定义清理")}</h2>
      <p className="mt-1 text-xs text-text-secondary">{t("设置扫描目录和文件大小条件")}</p>

      <div className="mt-5">
        <div className="mb-2 flex items-center justify-between">
          <span className="text-sm font-medium text-text">{t("扫描目录")}</span>
          <Button size="sm" icon={FolderPlus} onClick={onAddRoot}>
            {t("添加目录")}
          </Button>
        </div>
        {roots.length === 0 ? (
          <p className="rounded-lg border border-dashed border-border px-3 py-5 text-center text-xs text-text-muted">
            {t("请先添加扫描目录")}
          </p>
        ) : (
          <div className="max-h-48 space-y-1 overflow-auto">
            {roots.map((root) => (
              <div key={root} className="flex items-center gap-2 rounded-lg bg-surface-2 px-2.5 py-1.5">
                <span className="min-w-0 flex-1 truncate font-mono text-2xs text-text" title={root}>{root}</span>
                <button
                  type="button"
                  aria-label={t("移除")}
                  onClick={() => onRemoveRoot(root)}
                  className="focus-ring interactive rounded p-1 text-text-muted hover:text-text"
                >
                  <X size={13} />
                </button>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="mt-5 flex items-center justify-between gap-3">
        <span className="text-sm text-text">{t("最小文件大小")}</span>
        <Select
          value={String(threshold)}
          onChange={(v) => onThresholdChange(Number(v))}
          options={options.map((v) => ({ value: String(v), label: `${v} ${unit}` }))}
          label={t("最小文件大小")}
        />
      </div>

      <div className="mt-5 flex justify-end gap-2">
        <Button onClick={onClose}>{t("取消")}</Button>
        <Button variant="primary" onClick={onConfirm} disabled={roots.length === 0}>
          {t("开始扫描")}
        </Button>
      </div>
    </Modal>
  );
}
