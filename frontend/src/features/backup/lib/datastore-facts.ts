import type { PBSTypeCounts } from "../api/pbs-datastore-admin-queries";
import type {
  PBSDatastoreMetric,
  PBSDatastoreRRDEntry,
  PBSDatastoreStatus,
  PBSSnapshot,
  PBSVerifyJob,
} from "../types/backup";
import type { PBSGCStatus } from "../types/pbs-datastore";
import { pbsUpidStart, type PBSTaskOutcome } from "./pbs-live-tasks";
import { pbsGroupKey } from "./pbs-namespace";
import { formatRunDuration } from "./verify-job";

// What the overview says about one datastore, derived from what the page
// already reads: its snapshots, its garbage collection status, its verify jobs
// and a week of usage samples.

export type RunTone = "ok" | "warn" | "bad" | "idle" | "unknown";

/**
 * How a PBS job's last-run-state reads. PBS words success "OK", a finish with
 * warnings "WARNINGS: n" and a failure by its error; a job that has never run
 * reports nothing.
 */
export function runStateTone(state: string): RunTone {
  if (state === "") return "idle";
  if (state === "unknown") return "unknown";
  if (state.toUpperCase() === "OK") return "ok";
  return state.startsWith("WARNINGS") ? "warn" : "bad";
}

// An unknown result outranks an OK one: a job that may have failed is not clean.
const TONE_RANK: Record<RunTone, number> = {
  idle: 0,
  ok: 1,
  unknown: 2,
  warn: 3,
  bad: 4,
};

export interface SnapshotFacts {
  count: number;
  /**
   * Distinct backup groups the snapshots belong to: a VM or a container in one
   * namespace, as PBS keeps one group per namespace.
   */
  guests: number;
  verified: number;
}

export function snapshotFacts(
  snapshots: readonly PBSSnapshot[],
  store: string,
): SnapshotFacts {
  const mine = snapshots.filter((s) => s.datastore === store);
  return {
    count: mine.length,
    guests: new Set(mine.map(pbsGroupKey)).size,
    verified: mine.filter((s) => s.verified).length,
  };
}

export interface LastRun {
  outcome: PBSTaskOutcome;
  /** Unix seconds: when it ended, or began if it is still running. */
  at: number;
}

const RUN_OUTCOME: Record<RunTone, PBSTaskOutcome | null> = {
  ok: "ok",
  warn: "warning",
  bad: "failed",
  unknown: "unknown",
  idle: null,
};

/**
 * The datastore's last garbage collection, from its GC status: how the last
 * run ended and when, or the one running now, a task with no outcome yet. Null
 * when none has run, and before PBS 3.2, whose status names no outcome and no
 * store (the job status that names an outcome always names its store).
 */
export function lastGarbageCollection(gc: PBSGCStatus): LastRun | null {
  const state = gc["last-run-state"];
  const ended = gc["last-run-endtime"];
  if (state !== undefined && ended !== undefined) {
    const outcome = RUN_OUTCOME[runStateTone(state)];
    return outcome === null ? null : { outcome, at: ended };
  }
  const started = gc.upid === null ? undefined : pbsUpidStart(gc.upid);
  if (gc.store === undefined || started === undefined) return null;
  return { outcome: "running", at: started };
}

/**
 * The deduplication factor of the last garbage collection, as PBS's Summary
 * reckons it (Utils.js calculate_dedup_factor): the data its indexes refer to
 * over what that takes on disk, 1 for an empty disk. Null before any run.
 */
export function dedupFactor(gc: PBSGCStatus): number | null {
  if (gc.upid === null) return null;
  return gc["disk-bytes"] > 0 ? gc["index-data-bytes"] / gc["disk-bytes"] : 1;
}

export interface FullEstimate {
  /** PBS's words: Full, Not enough data, Never, or "in <duration>". */
  text: string;
  /** Seconds until then, for the last; null for the other three. */
  inSeconds: number | null;
}

/**
 * PBS's Estimated Full for a datastore it sized (Utils.js render_estimate):
 * Full with nothing free, Not enough data without an estimate (PBS makes one
 * from seven samples up), Never for a time not ahead (0 is PBS's flat trend),
 * else how long until then, as PBS words a duration.
 */
export function estimatedFull(
  ds: PBSDatastoreStatus,
  nowSeconds: number,
): FullEstimate {
  if (ds.avail === 0) return { text: "Full", inSeconds: null };
  const estimate = ds["estimated-full-date"];
  if (estimate === undefined) {
    return { text: "Not enough data", inSeconds: null };
  }
  const left = estimate - nowSeconds;
  if (!(left > 0)) return { text: "Never", inSeconds: null };
  return { text: `in ${formatRunDuration(left)}`, inSeconds: left };
}

/**
 * A datastore's IO delay in milliseconds, as PBS's Summary reckons it from an
 * RRD sample (www/datastore/Summary.js io_delay): the time spent on I/O over
 * the operations, 0 without any, and none for a sample without io_ticks. The
 * server's own RRD (ServerStatus.js) has the same three fields.
 */
export function ioDelay(
  entry: Pick<PBSDatastoreRRDEntry, "io_ticks" | "read_ios" | "write_ios">,
): number | undefined {
  if (entry.io_ticks == null) return undefined;
  const ios = (entry.read_ios ?? 0) + (entry.write_ios ?? 0);
  return ios === 0 ? 0 : (entry.io_ticks * 1000) / ios;
}

export interface VerifyFacts {
  jobs: number;
  /** The jobs' schedules, or "" when none of them is scheduled. */
  schedule: string;
  /** The worst last run across the jobs. */
  tone: RunTone;
}

export function verifyFacts(
  jobs: readonly PBSVerifyJob[],
  store: string,
): VerifyFacts {
  const mine = jobs.filter((j) => j.store === store);
  const schedules = [
    ...new Set(mine.map((j) => j.schedule).filter((s) => s !== "")),
  ];
  const tone = mine
    .map((j) => runStateTone(j.last_run_state))
    .reduce<RunTone>((a, b) => (TONE_RANK[b] > TONE_RANK[a] ? b : a), "idle");
  return { jobs: mine.length, schedule: schedules.join(", "), tone };
}

export interface ForecastPoint {
  timestamp: number;
  used: number | null;
  forecast: number | null;
  total: number | null;
}

export interface CapacityForecast {
  /** A week of usage, then the projection. Empty with too few samples. */
  points: ForecastPoint[];
  /** When the trend reaches capacity, if it does within the horizon. */
  fullDate: Date | null;
  totalCapacity: number;
}

function linearRegression(
  points: { x: number; y: number }[],
): { slope: number; intercept: number } | null {
  const n = points.length;
  if (n < 2) return null;

  let sumX = 0,
    sumY = 0,
    sumXY = 0,
    sumXX = 0;
  for (const p of points) {
    sumX += p.x;
    sumY += p.y;
    sumXY += p.x * p.y;
    sumXX += p.x * p.x;
  }

  const denom = n * sumXX - sumX * sumX;
  if (denom === 0) return null;

  const slope = (n * sumXY - sumX * sumY) / denom;
  const intercept = (sumY - slope * sumX) / n;

  return { slope, intercept };
}

/** How far ahead the trend is projected. */
export const FORECAST_HORIZON_DAYS = 90;

/**
 * A straight line through the datastore's usage samples, projected forward in
 * six-hour steps until it reaches capacity or the horizon.
 */
export function capacityForecast(
  metrics: readonly PBSDatastoreMetric[],
  store: string,
): CapacityForecast {
  // A sample with no capacity (stored as zeros before PBS's missing sizes were
  // skipped) would pull the trend through an empty disk.
  const storeMetrics = metrics.filter(
    (m) => m.datastore === store && m.total > 0,
  );
  if (storeMetrics.length < 3) {
    return { points: [], fullDate: null, totalCapacity: 0 };
  }

  // Capacity as of the latest sample.
  const latestTotal = storeMetrics[storeMetrics.length - 1]?.total ?? 0;

  const reg = linearRegression(
    storeMetrics.map((m) => ({ x: new Date(m.time).getTime(), y: m.used })),
  );

  const points: ForecastPoint[] = storeMetrics.map((m) => ({
    timestamp: new Date(m.time).getTime(),
    used: m.used,
    forecast: null,
    total: latestTotal,
  }));

  let fullDate: Date | null = null;

  if (reg && reg.slope > 0) {
    const lastTs = points[points.length - 1]?.timestamp ?? Date.now();
    const maxForecastMs = FORECAST_HORIZON_DAYS * 24 * 3600 * 1000;
    const stepMs = 6 * 3600 * 1000;

    // The last sample is also where the projection starts.
    const lastEntry = points[points.length - 1];
    if (lastEntry) {
      points[points.length - 1] = {
        ...lastEntry,
        forecast: reg.slope * lastTs + reg.intercept,
      };
    }

    for (let t = lastTs + stepMs; t <= lastTs + maxForecastMs; t += stepMs) {
      const projected = reg.slope * t + reg.intercept;
      if (projected >= latestTotal) {
        fullDate = new Date(t);
        points.push({
          timestamp: t,
          used: null,
          forecast: latestTotal,
          total: latestTotal,
        });
        break;
      }
      points.push({
        timestamp: t,
        used: null,
        forecast: projected,
        total: latestTotal,
      });
    }
  }

  return { points, fullDate, totalCapacity: latestTotal };
}

/**
 * The groups holding snapshots, over every backup type PBS counted, and the
 * types in PBS's Summary order (VM, CT, Host) with Other last; a type PBS left
 * out is left out here.
 */
export function backupGroupFacts(
  counts: Partial<Record<"ct" | "host" | "vm" | "other", PBSTypeCounts>>,
): {
  total: number;
  byType: { type: "vm" | "ct" | "host" | "other"; groups: number }[];
} {
  const byType = (["vm", "ct", "host", "other"] as const)
    .map((type) => ({ type, groups: counts[type]?.groups ?? 0 }))
    .filter((c) => c.groups > 0);
  return { total: byType.reduce((n, c) => n + c.groups, 0), byType };
}

/** One sample of PBS's own month of usage. */
export interface UsageHistoryPoint {
  /** Milliseconds since the epoch. */
  timestamp: number;
  /** Used over total, in percent. */
  percent: number;
}

/**
 * PBS's month of usage as its Summary draws it (DataStoreListSummary.js): a
 * sample every `history-delta` seconds from `history-start`, a null carried
 * over from the last value (none before the first sample). PBS keeps used over total, so the
 * chart is a percent whatever the capacity was when each sample was taken.
 */
export function usageHistorySeries(
  ds: Pick<PBSDatastoreStatus, "history" | "history-start" | "history-delta">,
): UsageHistoryPoint[] {
  const start = ds["history-start"];
  const delta = ds["history-delta"];
  if (ds.history === undefined || start === undefined || delta === undefined) {
    return [];
  }
  // A null before the first sample is no usage yet, not 0%: the series starts
  // at the first sample. After it a null carries the last value, as PBS does.
  const points: UsageHistoryPoint[] = [];
  let last: number | null = null;
  ds.history.forEach((value, i) => {
    if (value !== null) last = value;
    if (last !== null) {
      points.push({
        timestamp: (start + i * delta) * 1000,
        percent: last * 100,
      });
    }
  });
  return points;
}
