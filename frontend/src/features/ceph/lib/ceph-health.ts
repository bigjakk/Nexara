// Shared helpers for mapping Ceph health status strings to UI severity, labels,
// colors, and for aggregating health across clusters. Keeping this in one place
// keeps the badge, dashboard card, sidebar dot, and global indicator consistent.

import type { HealthSeverity } from "@/types/api";
import type { CephPGMap, CephPGStateCount } from "../types/ceph";

export type CephSeverity = "ok" | "warn" | "err" | "unknown";

/** Maps a Ceph status string (HEALTH_OK/WARN/ERR) to a severity bucket. */
export function cephSeverity(status: string | undefined | null): CephSeverity {
  switch (status) {
    case "HEALTH_OK":
      return "ok";
    case "HEALTH_WARN":
      return "warn";
    case "HEALTH_ERR":
      return "err";
    default:
      return "unknown";
  }
}

/** Human-readable label for a Ceph status string. */
export function cephHealthLabel(status: string | undefined | null): string {
  switch (status) {
    case "HEALTH_OK":
      return "Healthy";
    case "HEALTH_WARN":
      return "Warning";
    case "HEALTH_ERR":
      return "Error";
    default:
      return status || "Unknown";
  }
}

const severityRank: Record<CephSeverity, number> = {
  err: 3,
  warn: 2,
  unknown: 1,
  ok: 0,
};

/** Returns the more severe of two severities. */
export function worseSeverity(a: CephSeverity, b: CephSeverity): CephSeverity {
  return severityRank[a] >= severityRank[b] ? a : b;
}

/** True when a severity represents an actionable problem (warn or err). */
export function isProblem(sev: CephSeverity): boolean {
  return sev === "warn" || sev === "err";
}

/** Tailwind classes for a severity status dot. */
export const severityDotClass: Record<CephSeverity, string> = {
  err: "bg-red-500 shadow-[0_0_8px_2px] shadow-red-500/40",
  warn: "bg-amber-500 shadow-[0_0_8px_2px] shadow-amber-500/40",
  unknown: "bg-muted-foreground/50",
  ok: "bg-emerald-500",
};

/** Tailwind text color for a severity. */
export const severityTextClass: Record<CephSeverity, string> = {
  err: "text-red-600 dark:text-red-400",
  warn: "text-amber-600 dark:text-amber-400",
  unknown: "text-muted-foreground",
  ok: "text-emerald-600 dark:text-emerald-400",
};

/** Worst severity across a set of health issues; "ok" when there are none. */
export function worstIssueSeverity(
  issues: { severity: HealthSeverity }[],
): CephSeverity {
  if (issues.some((i) => i.severity === "err")) return "err";
  if (issues.some((i) => i.severity === "warn")) return "warn";
  return "ok";
}

/**
 * How far a PG state is from serving cleanly: 2 when it is not active (I/O to
 * it stops), 1 when active but not clean (degraded, recovering, remapped…),
 * 0 when both. Ceph joins a PG's flags with "+".
 */
function pgStateRank(state: string): number {
  const flags = state.split("+");
  if (!flags.includes("active")) return 2;
  if (!flags.includes("clean")) return 1;
  return 0;
}

/**
 * The PG states as a severity and the states to name: none when every PG is
 * active and clean, otherwise every state, worst first, then the larger count.
 */
export function pgStateSummary(states: readonly CephPGStateCount[]): {
  severity: CephSeverity;
  states: CephPGStateCount[];
} {
  const sorted = [...states].sort(
    (a, b) =>
      pgStateRank(b.state_name) - pgStateRank(a.state_name) ||
      b.count - a.count,
  );
  const first = sorted[0];
  const worst = first === undefined ? 0 : pgStateRank(first.state_name);
  if (worst === 0) return { severity: "ok", states: [] };
  return { severity: worst === 2 ? "err" : "warn", states: sorted };
}

/** What Proxmox takes one object to be, to reckon the time left: 4 MiB. */
const RECOVERY_OBJECT_BYTES = 4 * 1024 * 1024;

/**
 * Recovery as Proxmox's Status panel works it out (ceph/Status.js): the share
 * of the objects to recover that are healthy again, the speed, and the time
 * left at 4 MiB an object (none without a speed); null while there is nothing
 * to recover.
 */
export function recoveryProgress(pgmap: CephPGMap): {
  percent: number;
  bytesPerSec: number;
  secondsLeft: number | undefined;
} | null {
  const unhealthy =
    (pgmap.degraded_objects ?? 0) +
    (pgmap.misplaced_objects ?? 0) +
    (pgmap.unfound_objects ?? 0);
  if (pgmap.recovering_objects_per_sec === undefined && unhealthy === 0)
    return null;
  // Proxmox's order, a zero passed over: misplaced, unfound, degraded.
  const total =
    pgmap.misplaced_total || pgmap.unfound_total || pgmap.degraded_total || 0;
  if (total === 0) return null;
  const speed = pgmap.recovering_bytes_per_sec ?? 0;
  return {
    percent: ((total - unhealthy) / total) * 100,
    bytesPerSec: speed,
    secondsLeft:
      speed > 0 ? unhealthy / (speed / RECOVERY_OBJECT_BYTES) : undefined,
  };
}
