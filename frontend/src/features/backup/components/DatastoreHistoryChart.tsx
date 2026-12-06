import { useId } from "react";
import { useTranslation } from "react-i18next";
import {
  ResponsiveContainer,
  AreaChart,
  Area,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
} from "recharts";
import { DATA_COLOR } from "@/lib/chart-colors";
import {
  formatAxisDay,
  formatExactDateTime,
  formatPercent,
} from "@/lib/format";
import { usageHistorySeries } from "../lib/datastore-facts";
import type { PBSDatastoreStatus } from "../types/backup";
import { AXIS_TICK, TOOLTIP_CURSOR, TOOLTIP_STYLE } from "./chart-style";

/**
 * PBS's own month of usage for a datastore, as its Summary draws it: percent
 * of capacity, "Cache usage" for an S3 datastore. PBS bounds the series (one
 * sample per RRD step of a month), so it is drawn as it came, unanimated.
 */
export function DatastoreHistoryView({
  datastore: ds,
  s3,
}: {
  datastore: PBSDatastoreStatus;
  s3: boolean;
}) {
  const { t } = useTranslation("backup");
  const gradientId = useId();
  const rows = usageHistorySeries(ds);
  if (rows.length === 0) {
    return (
      <p className="grid h-64 place-items-center text-sm text-muted-foreground">
        {t("datastoreCounts.noHistory")}
      </p>
    );
  }
  const name = s3
    ? t("datastoreCounts.cacheUsage")
    : t("datastoreCounts.usage");
  return (
    <div className="h-64">
      <ResponsiveContainer width="100%" height="100%">
        <AreaChart
          data={rows}
          margin={{ top: 4, right: 16, bottom: 0, left: 0 }}
        >
          <defs>
            <linearGradient id={gradientId} x1="0" y1="0" x2="0" y2="1">
              <stop offset="5%" stopColor={DATA_COLOR} stopOpacity={0.25} />
              <stop offset="95%" stopColor={DATA_COLOR} stopOpacity={0} />
            </linearGradient>
          </defs>
          <CartesianGrid
            strokeDasharray="3 4"
            className="stroke-border"
            vertical={false}
          />
          <XAxis
            dataKey="timestamp"
            type="number"
            scale="time"
            domain={["dataMin", "dataMax"]}
            tickFormatter={formatAxisDay}
            minTickGap={56}
            tick={AXIS_TICK}
            axisLine={false}
            tickLine={false}
          />
          <YAxis
            domain={[0, 100]}
            tick={AXIS_TICK}
            tickFormatter={(v: number) => `${String(v)}%`}
            axisLine={false}
            tickLine={false}
            width={44}
          />
          <Tooltip
            labelFormatter={(label) => formatExactDateTime(Number(label))}
            formatter={(value: unknown) =>
              typeof value === "number" ? formatPercent(value) : "0"
            }
            cursor={TOOLTIP_CURSOR}
            contentStyle={TOOLTIP_STYLE}
          />
          <Area
            type="monotone"
            dataKey="percent"
            name={name}
            stroke={DATA_COLOR}
            strokeWidth={2}
            fill={`url(#${gradientId})`}
            isAnimationActive={false}
            activeDot={{ r: 3, strokeWidth: 0 }}
          />
        </AreaChart>
      </ResponsiveContainer>
    </div>
  );
}
