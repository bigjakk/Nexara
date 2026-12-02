import { formatBytes, formatBytesPerSecond } from "@/lib/format";
import { ioDelay } from "@/features/backup/lib/datastore-facts";
import type { PBSNodeRRDEntry } from "./types";

export const RRD_CFS = ["AVERAGE", "MAX"] as const;
export type RRDCf = (typeof RRD_CFS)[number];

/** A drawn series: the row key it reads and the label key (pbs-server:status.series). */
export interface ChartSeries {
  key: string;
  label: string;
}

/** One of Server Status's nine charts, in PBS's order (ServerStatus.js:213-277). */
export interface ServerChart {
  id: string;
  /** i18n key under pbs-server:status.charts. */
  title: string;
  series: readonly [ChartSeries] | readonly [ChartSeries, ChartSeries];
  format: (value: number) => string;
}

const percent = (v: number) => `${(v * 100).toFixed(1)}%`;
const plain = (v: number) => (v >= 100 ? v.toFixed(0) : v.toFixed(2));
const iops = (v: number) => (v < 100 ? v.toFixed(1) : v.toFixed(0));
const ms = (v: number) => `${v.toFixed(2)} ms`;

export const SERVER_CHARTS: readonly ServerChart[] = [
  {
    id: "cpu",
    title: "cpu",
    series: [
      { key: "cpu", label: "cpu" },
      { key: "iowait", label: "iowait" },
    ],
    format: percent,
  },
  {
    id: "load",
    title: "load",
    series: [{ key: "loadavg", label: "loadavg" }],
    format: plain,
  },
  {
    id: "memory",
    title: "memory",
    series: [
      { key: "memtotal", label: "total" },
      { key: "memused", label: "ram" },
    ],
    format: formatBytes,
  },
  {
    id: "swap",
    title: "swap",
    series: [
      { key: "swaptotal", label: "total" },
      { key: "swapused", label: "swap" },
    ],
    format: formatBytes,
  },
  {
    id: "network",
    title: "network",
    series: [
      { key: "netin", label: "in" },
      { key: "netout", label: "out" },
    ],
    format: formatBytesPerSecond,
  },
  {
    id: "disk",
    title: "disk",
    series: [
      { key: "total", label: "total" },
      { key: "used", label: "disk" },
    ],
    format: formatBytes,
  },
  {
    id: "transfer",
    title: "transfer",
    series: [
      { key: "read_bytes", label: "read" },
      { key: "write_bytes", label: "write" },
    ],
    format: formatBytesPerSecond,
  },
  {
    id: "iops",
    title: "iops",
    series: [
      { key: "read_ios", label: "read" },
      { key: "write_ios", label: "write" },
    ],
    format: iops,
  },
  {
    id: "delay",
    title: "delay",
    series: [{ key: "io_delay", label: "delay" }],
    format: ms,
  },
];

/** A chart row: the entry's values by key, the clock, and the root disk's IO delay. */
export type ChartRow = Record<string, number | null> & { time: number };

/** Rows for the charts; a value PBS lacks is null, so the line breaks instead of reading 0. */
export function chartRows(entries: readonly PBSNodeRRDEntry[]): ChartRow[] {
  return entries.map((entry) => ({
    ...(Object.fromEntries(
      Object.entries(entry).map(([key, value]) => [key, value ?? null]),
    ) as Record<string, number | null>),
    time: entry.time,
    io_delay: ioDelay(entry) ?? null,
  }));
}
