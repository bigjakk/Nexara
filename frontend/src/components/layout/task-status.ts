import type { AuditLogEntry } from "@/features/audit/api/audit-queries";

export interface ParsedDetails {
  upid?: string;
  node?: string;
  vmid?: number;
  [key: string]: unknown;
}

export function parseDetails(detailsStr: string): ParsedDetails {
  try {
    const parsed: unknown = JSON.parse(detailsStr);
    if (parsed && typeof parsed === "object") {
      return parsed as ParsedDetails;
    }
  } catch {
    // ignore
  }
  return {};
}

export type DerivedTaskStatus =
  "running" | "ok" | "failed" | "unknown" | "none";

/**
 * The exit texts that say a PBS task's outcome is not known rather than that it
 * failed: PBS's own "unknown" (it could not read the task's end), and Nexara's
 * "outcome unknown, check the server" (a refused certificate pin). Stored as a
 * failed row; shown as Unknown, never counted as an error. "vanished" (a read
 * PBS refused or garbled) is neither, and stays what it is.
 */
export function isUnknownExit(exitStatus: string): boolean {
  const s = exitStatus.trim();
  return s === "unknown" || s === "outcome unknown, check the server";
}

// isOkExit is the frontend mirror of Go's proxmox.TaskSucceeded — keep the two
// in lockstep. Proxmox emits "OK", "OK (with warnings)" and "WARNINGS: N" for
// successful tasks; everything else is a failure.
export function isOkExit(exitStatus: string): boolean {
  const s = exitStatus.trim().toUpperCase();
  return (
    s === "" || s === "OK" || s.startsWith("OK ") || s.startsWith("WARNINGS")
  );
}

/**
 * Resolves an activity row's task status. The server-authoritative
 * task_history status (entry.task_status) is the source of truth and wins
 * outright once it is terminal — a stale "running" left in a poller's cache
 * must never override a completed/failed server status (that was the
 * "stuck on running after the task finished" bug).
 *
 * The live poll is consulted only to make a *still-running* task flip to done
 * sooner than the next reconcile tick, and as a fallback for ingested external
 * Proxmox tasks that have no task_history row. Precedence:
 *   1. server task_history status, when terminal (completed / failed / stopped)
 *   2. live poll, while the server still reports running (flip-to-done early)
 *   3. live poll / status carried in the audit details, for entries with no
 *      task_history status (ingested external tasks)
 *   4. none (non-task audit entries)
 */
export function deriveTaskStatus(
  entry: Pick<AuditLogEntry, "task_status" | "task_exit_status">,
  details: ParsedDetails,
  polled: { status: string; exitStatus: string } | undefined,
): DerivedTaskStatus {
  switch (entry.task_status) {
    case "completed":
      return "ok";
    case "failed":
      return isUnknownExit(entry.task_exit_status ?? "") ? "unknown" : "failed";
    case "stopped":
      // Some writers (migration orchestrator, DRS) persist the raw Proxmox
      // "stopped" state rather than completed/failed; classify by exit status.
      return isOkExit(entry.task_exit_status ?? "") ? "ok" : "failed";
    case "running":
      // Server still reports running; a live poll may know it finished sooner.
      if (polled) {
        if (polled.status === "running") return "running";
        if (polled.status === "stopped")
          return isOkExit(polled.exitStatus) ? "ok" : "failed";
      }
      return "running";
    default:
      break;
  }
  // No task_history status (ingested external Proxmox task): use the live poll,
  // then the finished status carried in the audit details.
  if (polled) {
    if (polled.status === "running") return "running";
    if (polled.status === "stopped")
      return isOkExit(polled.exitStatus) ? "ok" : "failed";
  }
  if (
    details.upid &&
    typeof details["status"] === "string" &&
    details["status"] !== ""
  ) {
    // The collector records the status Proxmox's task list gave when it read
    // the task (collector/task_ingest.go), and for a task in flight that is
    // "RUNNING": not an exit status. It writes the task's row first, so with
    // no row (and none archived) the row was pruned: the task ended, and how
    // is not on record. Neither failed nor running, which nothing would poll.
    if (details["status"].trim().toUpperCase() === "RUNNING") return "none";
    return isOkExit(details["status"]) ? "ok" : "failed";
  }
  return "none";
}

/** A task status that has something to draw — `deriveTaskStatus` minus the
 *  "not a task at all" case. */
export type DisplayStatus = Exclude<DerivedTaskStatus, "none">;

/**
 * What each outcome is called on screen.
 *
 * One map, because two places say these words about the same task and their
 * agreement is load-bearing: the Tasks tables' Status badge, and the progress
 * cell's `completedLabel`, which exists precisely BECAUSE the Tasks tables
 * already say "Completed" next door and must not say it twice. Two spellings
 * of that string could drift apart without a single test noticing.
 */
export const STATUS_LABEL: Record<DisplayStatus, string> = {
  running: "Running",
  ok: "Completed",
  failed: "Failed",
  unknown: "Unknown",
};

/**
 * The fraction a progress cell draws, or null when there is none to draw.
 *
 * A finished task shows a full bar whatever it stored: Proxmox reports no
 * progress for most task types, so "completed" and "completed at 0%" are the
 * same row and only one of them is true. A failed task keeps the fraction it
 * reached, which is the useful part of a failed migration. Null means Proxmox
 * never reported one — the cell says so rather than drawing 0%, which would
 * read as "made no progress" instead of "we don't know".
 *
 * Mirrored by sort_progress in queries/tasks.sql, which orders the whole task
 * history on the same rule; the SQL cannot see `live`, so a running row's
 * ordering can trail its readout by up to one reconcile tick.
 */
export function displayProgress(
  display: DisplayStatus,
  stored: number | null,
  live: number | undefined,
): number | null {
  if (display === "ok") return 1;
  if (display === "running") return live ?? stored;
  return stored;
}
