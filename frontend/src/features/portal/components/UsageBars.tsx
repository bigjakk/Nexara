import { useTranslation } from "react-i18next";
import { Sparkline } from "@/components/Sparkline";
import { formatBytes, formatBytesPerSecond } from "@/lib/format";
import type { PortalHistoryPoint, PortalUsage } from "@/types/api";

function Bar({
  label,
  fraction,
  text,
}: {
  label: string;
  fraction: number;
  text: string;
}) {
  const pct = Math.round(Math.min(1, Math.max(0, fraction)) * 100);
  return (
    <div>
      <div className="mb-1 flex items-baseline justify-between text-xs">
        <span className="text-muted-foreground">{label}</span>
        <span className="tabular-nums">{text}</span>
      </div>
      <div
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
        className="h-1.5 overflow-hidden rounded-full bg-muted"
      >
        <div
          className="h-full rounded-full bg-primary"
          style={{ width: `${String(pct)}%` }}
        />
      </div>
    </div>
  );
}

/** CPU and memory as bars; nothing but a plain note when there are no numbers. */
export function UsageBars({ usage }: { usage: PortalUsage | null }) {
  const { t } = useTranslation("portal");
  if (usage === null) {
    return <p className="text-xs text-muted-foreground">{t("usage.none")}</p>;
  }
  const memory =
    usage.memory_total > 0 ? usage.memory_used / usage.memory_total : 0;
  return (
    <div className="space-y-2.5">
      <Bar
        label={t("usage.cpu")}
        fraction={usage.cpu}
        text={`${String(Math.round(usage.cpu * 100))}%`}
      />
      <Bar
        label={t("usage.memory")}
        fraction={memory}
        text={`${formatBytes(usage.memory_used)} / ${formatBytes(usage.memory_total)}`}
      />
    </div>
  );
}

/** The last hour's CPU as a trend; nothing until there are two points. */
export function CpuHistory({ history }: { history: PortalHistoryPoint[] }) {
  const { t } = useTranslation("portal");
  if (history.length < 2) return null;
  return (
    <div>
      <div className="mb-1 text-xs text-muted-foreground">
        {t("usage.history")}
      </div>
      <Sparkline
        points={history.map((p) => p.cpu)}
        min={0}
        max={1}
        className="h-12 w-full text-primary"
      />
    </div>
  );
}

export function UsageRates({ usage }: { usage: PortalUsage }) {
  const { t } = useTranslation("portal");
  const rows: [string, number][] = [
    [t("usage.diskRead"), usage.disk_read_bps],
    [t("usage.diskWrite"), usage.disk_write_bps],
    [t("usage.netIn"), usage.net_in_bps],
    [t("usage.netOut"), usage.net_out_bps],
  ];
  return (
    <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-xs">
      {rows.map(([label, value]) => (
        <div key={label} className="flex justify-between gap-2">
          <dt className="text-muted-foreground">{label}</dt>
          <dd className="tabular-nums">{formatBytesPerSecond(value)}</dd>
        </div>
      ))}
    </dl>
  );
}
