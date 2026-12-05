import type { ReactNode } from "react";
import {
  ResponsiveContainer,
  AreaChart,
  Area,
  XAxis,
  YAxis,
  CartesianGrid,
  Tooltip,
} from "recharts";
import { Stat, StatStrip } from "@/components/page/StatStrip";
import { DATA_COLOR } from "@/lib/chart-colors";
import { usePBSDatastoreRRD } from "../api/backup-queries";
import { ioDelay } from "../lib/datastore-facts";
import type { PBSDatastoreRRDEntry } from "../types/backup";
import {
  formatAxisClock,
  formatAxisDay,
  formatBytes,
  formatBytesPerSecond,
} from "@/lib/format";
import {
  AXIS_TICK,
  SECOND_SERIES_COLOR,
  SECOND_SERIES_DASH,
  TOOLTIP_CURSOR,
  TOOLTIP_STYLE,
  unbroken,
} from "./chart-style";
import type { IOTimeframe } from "./datastore-timeframes";

function formatIOPS(value: number): string {
  if (value < 1) return value.toFixed(2);
  if (value < 100) return value.toFixed(1);
  if (value >= 1000) return `${(value / 1000).toFixed(1)}k`;
  return Math.round(value).toString();
}

function formatDelay(ms: number): string {
  return `${formatIOPS(ms)} ms`;
}

function formatTime(ts: number, timeframe: string): string {
  if (timeframe === "week" || timeframe === "month" || timeframe === "year") {
    return formatAxisDay(ts * 1000);
  }
  return formatAxisClock(ts * 1000);
}

interface DatastoreIOViewProps {
  pbsId: string;
  store: string;
  timeframe: IOTimeframe;
}

function computeAverages(entries: PBSDatastoreRRDEntry[]) {
  let readSum = 0;
  let writeSum = 0;
  let readIOSum = 0;
  let writeIOSum = 0;
  let count = 0;

  for (const e of entries) {
    if (
      e.read_bytes != null ||
      e.write_bytes != null ||
      e.read_ios != null ||
      e.write_ios != null
    ) {
      readSum += e.read_bytes ?? 0;
      writeSum += e.write_bytes ?? 0;
      readIOSum += e.read_ios ?? 0;
      writeIOSum += e.write_ios ?? 0;
      count++;
    }
  }

  if (count === 0) return null;

  return {
    avgReadBytes: readSum / count,
    avgWriteBytes: writeSum / count,
    avgReadIOs: readIOSum / count,
    avgWriteIOs: writeIOSum / count,
  };
}

interface IORow {
  time: string;
  readBytes: number;
  writeBytes: number;
  readIOs: number;
  writeIOs: number;
  /** Milliseconds; null for a sample without io_ticks. */
  ioDelay: number | null;
  /** An S3 datastore's series; 0 for a sample without them. */
  s3Down: number;
  s3Up: number;
  s3TotalDown: number;
  s3TotalUp: number;
  s3Get: number;
  s3Put: number;
  s3Post: number;
  s3Head: number;
  s3Delete: number;
}

/**
 * Read drawn solid in the data colour, write as a neutral dashed line. Without
 * writeKey the one series is drawn as read is, named by the title.
 */
function ReadWriteChart({
  title,
  data,
  readKey,
  writeKey,
  format,
  names = ["Read", "Write"],
}: {
  title: string;
  data: IORow[];
  readKey: keyof IORow;
  writeKey?: keyof IORow;
  format: (value: number) => string;
  /** What the two series are called, in the legend and the tooltip. */
  names?: readonly [string, string];
}) {
  return (
    <div className="min-w-0">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pb-2 text-xs text-muted-foreground">
        <span className="font-medium">{title}</span>
        {writeKey !== undefined && (
          <>
            <LegendKey solid>{names[0]}</LegendKey>
            <LegendKey>{names[1]}</LegendKey>
          </>
        )}
      </div>
      <div className="h-48">
        <ResponsiveContainer width="100%" height="100%">
          <AreaChart
            data={data}
            margin={{ top: 4, right: 16, bottom: 0, left: 0 }}
          >
            <CartesianGrid
              strokeDasharray="3 4"
              className="stroke-border"
              vertical={false}
            />
            <XAxis
              dataKey="time"
              tick={AXIS_TICK}
              axisLine={false}
              tickLine={false}
              minTickGap={32}
            />
            <YAxis
              tick={AXIS_TICK}
              tickFormatter={(v: number) => unbroken(format(v))}
              axisLine={false}
              tickLine={false}
              width={64}
            />
            <Tooltip
              formatter={(value: unknown, name: unknown) => [
                format(typeof value === "number" ? value : Number(value ?? 0)),
                typeof name === "string" ? name : "",
              ]}
              cursor={TOOLTIP_CURSOR}
              contentStyle={TOOLTIP_STYLE}
            />
            <Area
              type="monotone"
              dataKey={readKey}
              name={writeKey === undefined ? title : names[0]}
              stroke={DATA_COLOR}
              strokeWidth={2}
              fill={DATA_COLOR}
              fillOpacity={0.14}
              isAnimationActive={false}
              activeDot={{ r: 3, strokeWidth: 0 }}
            />
            {writeKey !== undefined && (
              <Area
                type="monotone"
                dataKey={writeKey}
                name={names[1]}
                stroke={SECOND_SERIES_COLOR}
                strokeWidth={1.5}
                strokeDasharray={SECOND_SERIES_DASH}
                fill="none"
                isAnimationActive={false}
                activeDot={{ r: 3, strokeWidth: 0 }}
              />
            )}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}

/** The five request kinds of PBS's "S3 API requests" chart, told apart by their dashes. */
const REQUEST_SERIES = [
  { key: "s3Get", name: "GET", dash: undefined },
  { key: "s3Put", name: "PUT", dash: SECOND_SERIES_DASH },
  { key: "s3Post", name: "POST", dash: "2 3" },
  { key: "s3Head", name: "HEAD", dash: "8 3 2 3" },
  { key: "s3Delete", name: "DELETE", dash: "1 4" },
] as const;

/** Requests PBS has made to the bucket since its counters were reset, by kind. */
function S3RequestsChart({ data }: { data: IORow[] }) {
  return (
    <div className="min-w-0">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pb-2 text-xs text-muted-foreground">
        <span className="font-medium">S3 API requests</span>
        {REQUEST_SERIES.map((s, i) => (
          <LegendKey key={s.key} solid={i === 0}>
            {s.name}
          </LegendKey>
        ))}
      </div>
      <div className="h-48">
        <ResponsiveContainer width="100%" height="100%">
          <AreaChart
            data={data}
            margin={{ top: 4, right: 16, bottom: 0, left: 0 }}
          >
            <CartesianGrid
              strokeDasharray="3 4"
              className="stroke-border"
              vertical={false}
            />
            <XAxis
              dataKey="time"
              tick={AXIS_TICK}
              axisLine={false}
              tickLine={false}
              minTickGap={32}
            />
            <YAxis
              tick={AXIS_TICK}
              tickFormatter={(v: number) => formatIOPS(v)}
              axisLine={false}
              tickLine={false}
              width={64}
            />
            <Tooltip cursor={TOOLTIP_CURSOR} contentStyle={TOOLTIP_STYLE} />
            {REQUEST_SERIES.map((s, i) => (
              <Area
                key={s.key}
                type="monotone"
                dataKey={s.key}
                name={s.name}
                stroke={i === 0 ? DATA_COLOR : SECOND_SERIES_COLOR}
                strokeWidth={i === 0 ? 2 : 1.5}
                {...(s.dash === undefined ? {} : { strokeDasharray: s.dash })}
                fill={i === 0 ? DATA_COLOR : "none"}
                fillOpacity={i === 0 ? 0.14 : 0}
                isAnimationActive={false}
                activeDot={{ r: 3, strokeWidth: 0 }}
              />
            ))}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </div>
  );
}

function LegendKey({
  solid = false,
  children,
}: {
  solid?: boolean;
  children: ReactNode;
}) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span
        aria-hidden="true"
        className={
          solid
            ? "h-0.5 w-3.5 rounded-full bg-data"
            : "w-3.5 border-t-2 border-dashed border-muted-foreground"
        }
      />
      {children}
    </span>
  );
}

/**
 * A datastore's read and write activity over a window, from the Proxmox
 * Backup Server's own RRD: the averages as one strip, then transfer rate and
 * IOPS side by side, and the IO delay once a sample has io_ticks, as PBS's
 * Summary shows it. The panel it sits in owns the window.
 */
export function DatastoreIOView({
  pbsId,
  store,
  timeframe,
}: DatastoreIOViewProps) {
  const {
    data: entries,
    isLoading,
    isError,
  } = usePBSDatastoreRRD(pbsId, store, timeframe);

  const rrdData = entries ?? [];
  if (rrdData.length === 0) {
    // A read that failed is not a server with nothing to report.
    return (
      <p className="grid h-48 place-items-center text-sm text-muted-foreground">
        {isLoading
          ? "Loading I/O..."
          : isError
            ? "I/O could not be loaded from the server."
            : "The server reported no I/O for this window."}
      </p>
    );
  }

  const avgs = computeAverages(rrdData);

  const chartData: IORow[] = rrdData.map((e) => ({
    time: formatTime(e.time, timeframe),
    readBytes: e.read_bytes ?? 0,
    writeBytes: e.write_bytes ?? 0,
    readIOs: e.read_ios ?? 0,
    writeIOs: e.write_ios ?? 0,
    ioDelay: ioDelay(e) ?? null,
    s3Down: e["s3/downloaded"] ?? 0,
    s3Up: e["s3/uploaded"] ?? 0,
    s3TotalDown: e["s3/total/downloaded"] ?? 0,
    s3TotalUp: e["s3/total/uploaded"] ?? 0,
    s3Get: e["s3/total/get"] ?? 0,
    s3Put: e["s3/total/put"] ?? 0,
    s3Post: e["s3/total/post"] ?? 0,
    s3Head: e["s3/total/head"] ?? 0,
    s3Delete: e["s3/total/delete"] ?? 0,
  }));
  // PBS draws the S3 charts for an S3 datastore, whose RRD alone holds the series.
  const hasS3 = rrdData.some(
    (e) => e["s3/total/get"] != null || e["s3/downloaded"] != null,
  );
  const hasDelay = rrdData.some((e) => e.io_ticks != null);

  return (
    <div className="space-y-5">
      {avgs && (
        // Pulled out to the panel's edges, as the strip above it runs.
        <StatStrip className="-mx-[18px]">
          <Stat
            label="Average read"
            value={formatBytesPerSecond(avgs.avgReadBytes)}
            tone={avgs.avgReadBytes === 0 ? "quiet" : "default"}
          />
          <Stat
            label="Average write"
            value={formatBytesPerSecond(avgs.avgWriteBytes)}
            tone={avgs.avgWriteBytes === 0 ? "quiet" : "default"}
          />
          <Stat
            label="Average read IOPS"
            value={formatIOPS(avgs.avgReadIOs)}
            tone={avgs.avgReadIOs === 0 ? "quiet" : "default"}
          />
          <Stat
            label="Average write IOPS"
            value={formatIOPS(avgs.avgWriteIOs)}
            tone={avgs.avgWriteIOs === 0 ? "quiet" : "default"}
          />
        </StatStrip>
      )}

      <div className="grid gap-6 sm:grid-cols-2">
        <ReadWriteChart
          title="Transfer rate"
          data={chartData}
          readKey="readBytes"
          writeKey="writeBytes"
          format={formatBytesPerSecond}
        />
        <ReadWriteChart
          title="IOPS"
          data={chartData}
          readKey="readIOs"
          writeKey="writeIOs"
          format={formatIOPS}
        />
        {hasDelay && (
          <ReadWriteChart
            title="IO delay"
            data={chartData}
            readKey="ioDelay"
            format={formatDelay}
          />
        )}
        {hasS3 && (
          <>
            <S3RequestsChart data={chartData} />
            <ReadWriteChart
              title="S3 API download/upload rate (bytes/second)"
              data={chartData}
              readKey="s3Down"
              writeKey="s3Up"
              names={["Download", "Upload"]}
              format={formatBytesPerSecond}
            />
            <ReadWriteChart
              title="S3 API total download/upload (bytes)"
              data={chartData}
              readKey="s3TotalDown"
              writeKey="s3TotalUp"
              names={["Download", "Upload"]}
              format={formatBytes}
            />
          </>
        )}
      </div>
    </div>
  );
}
