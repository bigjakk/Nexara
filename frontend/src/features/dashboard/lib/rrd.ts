import { PALETTE_BLUE } from "@/lib/chart-colors";

/** Proxmox's rrddata timeframes, as its GUI offers them (decade is node-only and left out). */
export const RRD_TIMEFRAMES = ["hour", "day", "week", "month", "year"] as const;
export type RRDTimeframe = (typeof RRD_TIMEFRAMES)[number];

export const RRD_CONSOLIDATIONS = ["AVERAGE", "MAX"] as const;
export type RRDConsolidation = (typeof RRD_CONSOLIDATIONS)[number];

/** One step of an rrddata answer: `time` (epoch seconds) and the numeric series Proxmox holds. */
export type RRDStep = Record<string, number>;

export type RRDUnit = "percent" | "bytes" | "rate" | "number";

export interface RRDSeriesSpec {
  /** The series name in Proxmox's answer. */
  key: string;
  label: string;
  /** Multiplier applied to the raw value: Proxmox's cpu and iowait are fractions. */
  scale?: number;
}

/** One chart: a title, the series it draws and how its values read. */
export interface RRDChartSpec {
  id: string;
  title: string;
  unit: RRDUnit;
  series: readonly RRDSeriesSpec[];
}

/** Fixed several-series palette: told apart from one another, none a state colour. */
export const RRD_SERIES_COLORS: readonly string[] = [
  PALETTE_BLUE,
  "hsl(190 70% 45%)",
  "hsl(265 60% 65%)",
  "hsl(var(--muted-foreground))",
];

/** The palette entry for the i-th series, cycling through RRD_SERIES_COLORS. */
export function rrdSeriesColor(i: number): string {
  return RRD_SERIES_COLORS[i % RRD_SERIES_COLORS.length] ?? PALETTE_BLUE;
}

/** node/Summary.js:160-292, without the pressure charts Nexara draws itself. */
export const NODE_RRD_CHARTS: readonly RRDChartSpec[] = [
  {
    id: "cpu",
    title: "CPU usage",
    unit: "percent",
    series: [
      { key: "cpu", label: "CPU usage", scale: 100 },
      { key: "iowait", label: "IO delay", scale: 100 },
    ],
  },
  {
    id: "load",
    title: "Server load",
    unit: "number",
    series: [{ key: "loadavg", label: "Load average" }],
  },
  {
    id: "memory",
    title: "Memory",
    unit: "bytes",
    series: [
      { key: "memtotal", label: "Total" },
      { key: "memused", label: "Used" },
      { key: "arcsize", label: "ZFS ARC" },
      { key: "memavailable", label: "Available" },
    ],
  },
  {
    id: "network",
    title: "Network traffic",
    unit: "rate",
    series: [
      { key: "netin", label: "In" },
      { key: "netout", label: "Out" },
    ],
  },
];

/** panel/GuestSummary.js:94-165; Host memory is a QEMU series. */
export function guestRRDCharts(isVM: boolean): readonly RRDChartSpec[] {
  return [
    {
      id: "cpu",
      title: "CPU usage",
      unit: "percent",
      series: [{ key: "cpu", label: "CPU usage", scale: 100 }],
    },
    {
      id: "memory",
      title: "Memory",
      unit: "bytes",
      series: [
        { key: "maxmem", label: "Total" },
        { key: "mem", label: "Used" },
        ...(isVM ? [{ key: "memhost", label: "Host memory" }] : []),
      ],
    },
    {
      id: "network",
      title: "Network traffic",
      unit: "rate",
      series: [
        { key: "netin", label: "In" },
        { key: "netout", label: "Out" },
      ],
    },
    {
      id: "disk",
      title: "Disk IO",
      unit: "rate",
      series: [
        { key: "diskread", label: "Read" },
        { key: "diskwrite", label: "Write" },
      ],
    },
  ];
}

/** storage/Summary.js:38 (Usage): the pool's size and what is used of it. */
export const STORAGE_RRD_CHARTS: readonly RRDChartSpec[] = [
  {
    id: "usage",
    title: "Usage",
    unit: "bytes",
    series: [
      { key: "total", label: "Total" },
      { key: "used", label: "Used" },
    ],
  },
];

export type RRDRow = { timestamp: number } & Record<string, number | null>;

/**
 * Proxmox's steps as chart rows: milliseconds, each of the chart's series scaled
 * and null where Proxmox left it out for that step.
 */
export function rrdRows(
  steps: readonly RRDStep[],
  chart: RRDChartSpec,
): RRDRow[] {
  return steps.map((step) => {
    const row: RRDRow = { timestamp: (step["time"] ?? 0) * 1000 };
    for (const s of chart.series) {
      const v = step[s.key];
      row[s.key] = v === undefined ? null : v * (s.scale ?? 1);
    }
    return row;
  });
}

/** Whether any step holds a value for any series of the chart. */
export function rrdHasData(rows: readonly RRDRow[], chart: RRDChartSpec) {
  return rows.some((r) => chart.series.some((s) => r[s.key] !== null));
}
