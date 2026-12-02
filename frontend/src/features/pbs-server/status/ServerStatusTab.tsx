import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { Panel } from "@/components/page/Panel";
import { Segmented } from "@/components/ui/segmented";
import { Skeleton } from "@/components/ui/skeleton";
import { DATA_COLOR } from "@/lib/chart-colors";
import { formatAxisClock, formatAxisDay } from "@/lib/format";
import {
  AXIS_TICK,
  SECOND_SERIES_COLOR,
  SECOND_SERIES_DASH,
  TOOLTIP_CURSOR,
  TOOLTIP_STYLE,
  unbroken,
} from "@/features/backup/components/chart-style";
import { IO_TIMEFRAMES } from "@/features/backup/components/datastore-timeframes";
import { PBSPrivilegeNotice } from "../components/PBSPrivilegeNotice";
import { useServerRRD } from "./status-queries";
import {
  RRD_CFS,
  SERVER_CHARTS,
  chartRows,
  type ServerChart,
} from "./server-charts";
import { loadRRDChoice, saveRRDChoice, type RRDChoice } from "./rrd-choice";

function axisTime(ts: number, timeframe: string): string {
  return timeframe === "hour" || timeframe === "day"
    ? formatAxisClock(ts * 1000)
    : formatAxisDay(ts * 1000);
}

function Chart({
  chart,
  rows,
  timeframe,
}: {
  chart: ServerChart;
  rows: ReturnType<typeof chartRows>;
  timeframe: string;
}) {
  const { t } = useTranslation("pbs-server");
  const [first, second] = chart.series;
  return (
    <Panel title={t(`status.charts.${chart.title}`)}>
      <div className="h-48 px-2 pb-3" data-testid={`rrd-chart-${chart.id}`}>
        <ResponsiveContainer width="100%" height="100%">
          <AreaChart
            data={rows}
            margin={{ top: 4, right: 12, bottom: 0, left: 0 }}
          >
            <CartesianGrid
              strokeDasharray="3 4"
              className="stroke-border"
              vertical={false}
            />
            <XAxis
              dataKey="time"
              tick={AXIS_TICK}
              tickFormatter={(v: number) => axisTime(v, timeframe)}
              axisLine={false}
              tickLine={false}
              minTickGap={32}
            />
            <YAxis
              tick={AXIS_TICK}
              tickFormatter={(v: number) => unbroken(chart.format(v))}
              axisLine={false}
              tickLine={false}
              width={72}
            />
            <Tooltip
              labelFormatter={(v: unknown) => axisTime(Number(v), timeframe)}
              formatter={(value: unknown, name: unknown) => [
                chart.format(Number(value ?? 0)),
                typeof name === "string" ? name : "",
              ]}
              cursor={TOOLTIP_CURSOR}
              contentStyle={TOOLTIP_STYLE}
            />
            <Area
              type="monotone"
              dataKey={first.key}
              name={t(`status.series.${first.label}`)}
              stroke={DATA_COLOR}
              strokeWidth={2}
              fill={DATA_COLOR}
              fillOpacity={0.14}
              isAnimationActive={false}
              connectNulls={false}
            />
            {second !== undefined && (
              <Area
                type="monotone"
                dataKey={second.key}
                name={t(`status.series.${second.label}`)}
                stroke={SECOND_SERIES_COLOR}
                strokeWidth={1.5}
                strokeDasharray={SECOND_SERIES_DASH}
                fill="none"
                isAnimationActive={false}
                connectNulls={false}
              />
            )}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </Panel>
  );
}

/**
 * The server's own charts, as PBS's Server Status draws them: nine charts over
 * a window (Hour to Year) and Average or Maximum, kept in this browser.
 */
export function ServerStatusTab({ pbsId }: { pbsId: string }) {
  const { t } = useTranslation("pbs-server");
  const [choice, setChoice] = useState<RRDChoice>(loadRRDChoice);
  const { data, isLoading, error } = useServerRRD(
    pbsId,
    choice.timeframe,
    choice.cf,
  );
  const rows = useMemo(() => chartRows(data ?? []), [data]);
  const update = (next: RRDChoice) => {
    setChoice(next);
    saveRRDChoice(next);
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Segmented
          aria-label={t("status.window")}
          value={choice.timeframe}
          onValueChange={(timeframe) => {
            update({ ...choice, timeframe });
          }}
          options={IO_TIMEFRAMES}
        />
        <Segmented
          aria-label={t("status.consolidation")}
          value={choice.cf}
          onValueChange={(cf) => {
            update({ ...choice, cf });
          }}
          options={RRD_CFS.map((cf) => ({
            value: cf,
            label: t(`status.cf.${cf}`),
          }))}
        />
      </div>
      <PBSPrivilegeNotice error={error} />
      {isLoading && <Skeleton className="h-64 w-full" />}
      {data !== undefined && data.length === 0 && (
        <p className="text-sm text-muted-foreground">{t("status.noData")}</p>
      )}
      {data !== undefined && data.length > 0 && (
        <div className="grid gap-4 lg:grid-cols-2">
          {SERVER_CHARTS.map((chart) => (
            <Chart
              key={chart.id}
              chart={chart}
              rows={rows}
              timeframe={choice.timeframe}
            />
          ))}
        </div>
      )}
    </div>
  );
}
