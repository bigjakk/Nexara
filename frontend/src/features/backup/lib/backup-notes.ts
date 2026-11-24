import type { BackupCoverageEntry } from "../types/backup";

/** A note's text is the backup namespace's key, with its count. */
export interface CoverageNote {
  tone: "bad" | "warn";
  key: "coverageRunsFailed" | "coverageInNoJob";
  count?: number;
}

/**
 * What Coverage and a guest's Backups tab add to its freshness: that its last
 * runs failed, whatever else protects it, and that no Proxmox VE backup job
 * covers a guest with no backup or a stale one. A guest protected some other
 * way, by Veeam say, is not expected to be in a Proxmox VE job.
 */
export function coverageNotes(
  entry: Pick<
    BackupCoverageEntry,
    "coverage_status" | "in_backup_job" | "failed_runs"
  >,
): CoverageNote[] {
  if (entry.coverage_status === "not_eligible") return [];
  const notes: CoverageNote[] = [];
  if (entry.failed_runs > 0) {
    notes.push({
      tone: "bad",
      key: "coverageRunsFailed",
      count: entry.failed_runs,
    });
  }
  if (
    entry.in_backup_job === false &&
    (entry.coverage_status === "none" || entry.coverage_status === "stale")
  ) {
    notes.push({ tone: "warn", key: "coverageInNoJob" });
  }
  return notes;
}
