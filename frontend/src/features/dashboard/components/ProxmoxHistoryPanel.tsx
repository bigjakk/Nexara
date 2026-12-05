import { useState, type ReactNode } from "react";
import { ChevronDown, ChevronRight } from "lucide-react";
import {
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { Panel } from "@/components/page/Panel";
import { Button } from "@/components/ui/button";
import { QueryStateNotice } from "@/components/QueryStateNotice";
import { Segmented } from "@/components/ui/segmented";
import {
  formatBytes,
  formatBytesPerSecond,
  formatPercent,
  formatTimestampLong,
  formatTimestampShort,
} from "@/lib/format";
import { useRRDData, type RRDSource } from "../api/rrd-queries";
import {
  RRD_CONSOLIDATIONS,
  rrdSeriesColor,
  RRD_TIMEFRAMES,
  rrdHasData,
  rrdRows,
  type RRDChartSpec,
  type RRDConsolidation,
  type RRDStep,
  type RRDTimeframe,
  type RRDUnit,
} from "../lib/rrd";
import { timeAxisProps } from "./time-axis";

const TIMEFRAME_LABELS: Record<RRDTimeframe, string> = {
  hour: "Hour",
  day: "Day",
  week: "Week",
  month: "Month",
  year: "Year",
};

const CONSOLIDATION_LABELS: Record<RRDConsolidation, string> = {
  AVERAGE: "Average",
  MAX: "Maximum",
};

function formatValue(unit: RRDUnit, v: number): string {
  switch (unit) {
    case "percent":
      return formatPercent(v);
    case "bytes":
      return formatBytes(v);
    case "rate":
      return formatBytesPerSecond(v);
    case "number":
      return v.toFixed(2);
  }
}

function RRDChart({
  chart,
  steps,
  timeframe,
}: {
  chart: RRDChartSpec;
  steps: readonly RRDStep[];
  timeframe: RRDTimeframe;
}) {
  const rows = rrdRows(steps, chart);
  const stamp =
    timeframe === "hour" || timeframe === "day"
      ? formatTimestampShort
      : formatTimestampLong;
  return (
    <div className="min-w-0" data-testid={`rrd-chart-${chart.id}`}>
      <div className="mb-1 text-sm text-muted-foreground">{chart.title}</div>
      <div className="h-44">
        {rrdHasData(rows, chart) ? (
          <ResponsiveContainer width="100%" height="100%">
            <LineChart
              data={rows}
              margin={{ top: 4, right: 8, bottom: 0, left: 0 }}
            >
              <CartesianGrid
                strokeDasharray="3 4"
                className="stroke-border"
                vertical={false}
              />
              <XAxis {...timeAxisProps()} tickFormatter={stamp} />
              <YAxis
                tickFormatter={(v: number) => formatValue(chart.unit, v)}
                tick={{ fontSize: 10, fill: "hsl(var(--muted-foreground))" }}
                axisLine={false}
                tickLine={false}
                width={64}
              />
              <Tooltip
                labelFormatter={(l: ReactNode) => stamp(Number(l))}
                formatter={(
                  value: unknown,
                  name: unknown,
                ): [string, string] => [
                  typeof value === "number"
                    ? formatValue(chart.unit, value)
                    : "—",
                  String(name),
                ]}
                contentStyle={{
                  backgroundColor: "hsl(var(--popover))",
                  border: "1px solid hsl(var(--border))",
                  borderRadius: "8px",
                  fontSize: "12px",
                }}
              />
              {chart.series.length > 1 && (
                <Legend wrapperStyle={{ fontSize: 11 }} />
              )}
              {chart.series.map((s, i) => (
                <Line
                  key={s.key}
                  type="monotone"
                  dataKey={s.key}
                  name={s.label}
                  stroke={rrdSeriesColor(i)}
                  strokeWidth={1.5}
                  dot={false}
                  isAnimationActive={false}
                />
              ))}
            </LineChart>
          </ResponsiveContainer>
        ) : (
          <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
            No data in this range.
          </div>
        )}
      </div>
    </div>
  );
}

/**
 * Proxmox's own RRD history, as its Summary page charts it. Collapsed until
 * opened, and nothing is read before: it is a view of history Nexara did not
 * collect. Generic over where the steps come from (`source`) and which series
 * to draw (`charts`).
 */
export function ProxmoxHistoryPanel({
  source,
  charts,
  title = "History from Proxmox",
}: {
  source: RRDSource;
  charts: readonly RRDChartSpec[];
  title?: string;
}) {
  const [open, setOpen] = useState(false);
  const [timeframe, setTimeframe] = useState<RRDTimeframe>("hour");
  const [cf, setCf] = useState<RRDConsolidation>("AVERAGE");
  const query = useRRDData(source, timeframe, cf, open);
  const data = query.data;
  return (
    <Panel
      title={title}
      actions={
        <Button
          variant="ghost"
          size="sm"
          aria-expanded={open}
          onClick={() => {
            setOpen((o) => !o);
          }}
        >
          {open ? (
            <ChevronDown className="mr-1 h-4 w-4" />
          ) : (
            <ChevronRight className="mr-1 h-4 w-4" />
          )}
          {open ? "Hide" : "Show"}
        </Button>
      }
    >
      {open && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-3">
            <Segmented
              aria-label="Timeframe"
              value={timeframe}
              onValueChange={setTimeframe}
              options={RRD_TIMEFRAMES.map((t) => ({
                value: t,
                label: TIMEFRAME_LABELS[t],
              }))}
            />
            <Segmented
              aria-label="Consolidation"
              value={cf}
              onValueChange={setCf}
              options={RRD_CONSOLIDATIONS.map((c) => ({
                value: c,
                label: CONSOLIDATION_LABELS[c],
              }))}
            />
          </div>
          {data === undefined ? (
            <QueryStateNotice
              query={query}
              subject="Proxmox's history"
              empty="Proxmox has no history for this range."
              skeletonClassName="h-44 w-full"
            />
          ) : (
            <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
              {charts.map((chart) => (
                <RRDChart
                  key={chart.id}
                  chart={chart}
                  steps={data}
                  timeframe={timeframe}
                />
              ))}
            </div>
          )}
        </div>
      )}
    </Panel>
  );
}
