import i18n from "@/lib/i18n";
import type { UpsDevice, UpsEvent, UpsEventKind, UpsMetricPoint } from "../types/ups";

export type UpsTone = "ok" | "warn" | "err" | "idle";

export interface UpsLabel {
  label: string;
  tone: UpsTone;
}

type StatusInput = Pick<
  UpsDevice,
  "state" | "reachability" | "reading_stale" | "server_enabled" | "flags" | "server_rolling_update"
>;

/**
 * The status chip for a UPS. Reachability is checked first: a UPS Nexara
 * could not read shows that, never its last known state, because a stale
 * "Online" in an outage is the one wrong answer that matters. The state
 * itself is the server's, derived the way upsmon reads ups.status.
 */
export function upsStatus(d: StatusInput): UpsLabel {
  if (!d.server_enabled) return { label: i18n.t("power:upsState.pollingOff"), tone: "idle" };
  if (d.reachability === "unknown") return { label: i18n.t("power:upsState.waiting"), tone: "idle" };
  if (d.reachability === "unreachable") {
    // Down for a rolling update of its NUT server's node, not lost.
    return { label: d.server_rolling_update === true ? i18n.t("power:upsState.rollingUpdate") : i18n.t("power:upsState.unreachable"), tone: "idle" };
  }
  // Before the reading's age: a driver that is down leaves the last reading
  // where it was, so it goes stale while upsd still answers.
  if (d.reachability === "driver_down") return { label: i18n.t("power:upsState.driverDown"), tone: "idle" };
  if (d.reachability === "stale") return { label: i18n.t("power:upsState.dataStale"), tone: "idle" };
  // Read fine last time, but nothing since: the poller stopped reading.
  if (d.reading_stale) return { label: i18n.t("power:upsState.noRecentReading"), tone: "idle" };
  switch (d.state) {
    case "low_battery":
      return {
        label: d.flags.includes("FSD") ? i18n.t("power:upsState.shuttingDown") : i18n.t("power:upsState.lowBattery"),
        tone: "err",
      };
    case "on_battery":
      return { label: i18n.t("power:upsState.onBattery"), tone: "warn" };
    case "online":
      return { label: i18n.t("power:upsState.online"), tone: "ok" };
    case "off":
      return { label: i18n.t("power:upsState.off"), tone: "idle" };
    default:
      return { label: i18n.t("power:upsState.unknown"), tone: "idle" };
  }
}

/**
 * On battery by a reading Nexara can use: the OB flag, never the low_battery
 * state alone, which FSD on mains power (a shutdown test, or power back
 * mid-shutdown) also lands in. A UPS it cannot read is not on battery here.
 */
export function upsOnBattery(d: Pick<UpsDevice, "state" | "flags">): boolean {
  return d.state !== "unknown" && d.flags.includes("OB");
}

/**
 * Spans of buckets in which the UPS was on battery, as [from, to] timestamps.
 * Each span runs to the END of its last bucket, so an outage inside a single
 * bucket still has a width to shade.
 */
export function onBatteryRuns(points: UpsMetricPoint[], bucketMs: number): [number, number][] {
  const runs: [number, number][] = [];
  let start: number | null = null;
  let last = 0;
  for (const p of points) {
    if (p.on_battery === true) {
      start ??= p.timestamp;
      last = p.timestamp;
    } else if (start !== null) {
      runs.push([start, last + bucketMs]);
      start = null;
    }
  }
  if (start !== null) runs.push([start, last + bucketMs]);
  return runs;
}

/** Each flag's power:upsFlags key and tone. */
const FLAG_LABELS: Record<string, { key: string; tone: UpsTone }> = {
  RB: { key: "replaceBattery", tone: "warn" },
  OVER: { key: "overload", tone: "err" },
  BYPASS: { key: "bypass", tone: "warn" },
  ALARM: { key: "alarm", tone: "warn" },
  CAL: { key: "calibrating", tone: "idle" },
  TRIM: { key: "trimmingVoltage", tone: "idle" },
  BOOST: { key: "boostingVoltage", tone: "idle" },
  CHRG: { key: "charging", tone: "idle" },
  DISCHRG: { key: "discharging", tone: "idle" },
  HB: { key: "highBattery", tone: "idle" },
  LB: { key: "lowBattery", tone: "warn" },
};

/**
 * Chips for the flags the status chip does not already say. OL, OB, FSD and
 * OFF are the state; LB is too when the state is low_battery. An unknown flag
 * is shown as upsd sent it rather than dropped.
 */
export function upsFlagChips(d: Pick<UpsDevice, "state" | "flags">): UpsLabel[] {
  const covered = new Set(["OL", "OB", "FSD", "OFF"]);
  if (d.state === "low_battery") covered.add("LB");
  return d.flags
    .filter((f) => !covered.has(f))
    .map((f) => {
      const flag = FLAG_LABELS[f];
      return flag === undefined ? { label: f, tone: "idle" } : { label: i18n.t(`power:upsFlags.${flag.key}`), tone: flag.tone };
    });
}

/** Seconds as "24 min", "9m 40s" or "1h 05m". */
export function formatRuntime(seconds: number | null | undefined): string {
  if (seconds == null || !Number.isFinite(seconds)) return "—";
  const s = Math.max(0, Math.round(seconds));
  if (s >= 3600) {
    return `${String(Math.floor(s / 3600))}h ${String(Math.floor((s % 3600) / 60)).padStart(2, "0")}m`;
  }
  if (s >= 600) return `${String(Math.round(s / 60))} min`;
  if (s >= 60) return `${String(Math.floor(s / 60))}m ${String(s % 60).padStart(2, "0")}s`;
  return `${String(s)}s`;
}

/** Watts, marked "≈" when the server estimated them from load x nominal. */
export function formatWatts(w: number | null, estimated: boolean): string {
  if (w == null) return "—";
  return `${estimated ? "≈" : ""}${String(Math.round(w))} W`;
}

/** Each event kind's power:upsEvents key. */
const EVENT_LABELS: Record<UpsEventKind, string> = {
  on_battery: "powerOutage",
  low_battery: "lowBattery",
  overload: "overload",
  bypass: "onBypass",
  voltage_correction: "voltageCorrection",
  replace_battery: "batteryNeedsReplacing",
  unreachable: "lostContact",
  stale: "noFreshData",
  self_test: "selfTest",
};

/** Whether a string is one of the power-event kinds, as a History entry's
 *  action carries it. Not Object.hasOwn, which is newer than the browsers the
 *  build targets. */
export function isUpsEventKind(kind: string): kind is UpsEventKind {
  return Object.prototype.hasOwnProperty.call(EVENT_LABELS, kind);
}

export function eventLabel(e: Pick<UpsEvent, "kind" | "details">): string {
  if (e.kind === "self_test" && e.details.result) {
    return i18n.t("power:upsEvents.selfTestResult", { result: e.details.result });
  }
  // FSD opens a low-battery episode whatever the line power, as upsmon reads it.
  if (e.kind === "low_battery" && /\bFSD\b/.test(e.details.status ?? "")) {
    return i18n.t("power:upsEvents.forcedShutdown");
  }
  return i18n.t(`power:upsEvents.${EVENT_LABELS[e.kind]}`);
}

export function eventTone(e: Pick<UpsEvent, "kind" | "details">): UpsTone {
  switch (e.kind) {
    case "low_battery":
    case "overload":
      return "err";
    case "on_battery":
    case "bypass":
    case "replace_battery":
      return "warn";
    case "self_test":
      return /passed/i.test(e.details.result ?? "") ? "ok" : "warn";
    default:
      return "idle";
  }
}

/**
 * How long an event lasted, "ongoing · 6m 40s" while it is open, and "—" for
 * a point event. An end Nexara did not see because contact was lost is marked
 * "≤": the episode ended at some point before it was closed. One closed
 * because Nexara stopped watching (polling turned off, the UPS no longer
 * listed) is marked "≥": it was still going then.
 */
export function eventDuration(
  e: Pick<UpsEvent, "started_at" | "ended_at" | "end_observed" | "kind"> & {
    details?: Pick<UpsEvent["details"], "ended_by">;
  },
  now: number,
): string {
  if (e.kind === "self_test") return "—";
  const start = Date.parse(e.started_at);
  if (e.ended_at === null) return i18n.t("power:upsEvents.ongoingFor", { span: formatRuntime((now - start) / 1000) });
  const span = formatRuntime((Date.parse(e.ended_at) - start) / 1000);
  if (e.details?.ended_by !== undefined) return `≥ ${span}`;
  return e.end_observed ? span : `≤ ${span}`;
}

/** The Ended field: when, and if Nexara did not see it, why not. */
export function eventEnded(e: Pick<UpsEvent, "ended_at" | "end_observed" | "details">, at: string): string {
  if (e.ended_at === null) return i18n.t("power:upsEvents.ongoing");
  switch (e.details.ended_by) {
    case "polling_off":
      return i18n.t("power:upsEvents.notSeenPollingOff", { at });
    case "removed":
      return i18n.t("power:upsEvents.notSeenRemoved", { at });
  }
  return e.end_observed ? at : i18n.t("power:upsEvents.byNotSeen", { at });
}
