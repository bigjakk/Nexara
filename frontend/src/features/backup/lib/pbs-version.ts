import { isPVEAtLeast, isPVEVersionKnown } from "@/lib/pve-version";
import { usePBSNodeStatus } from "../api/backup-queries";

/**
 * The first proxmox-backup-server package with each parameter or call, as
 * proxmox-backup's debian/changelog dates it. Compare a server's full version
 * (usePBSVersion) through pbsOffers.
 */
export const PBS_FEATURES = {
  /** Namespaces: their list, create and delete, and `ns` on the snapshot calls. */
  NAMESPACES: "2.2",
  /**
   * Prune jobs, and prune-datastore's max-depth: "add prune job config and
   * api" and "prune datastore: support max-depth" (2.2.2).
   */
  PRUNE_JOBS: "2.2.2",
  /** A datastore's full garbage collection status. */
  GC_STATUS: "3.2",
  /** A datastore's notification-mode. */
  NOTIFICATION_MODE: "3.2",
  /** A sync job's resync-corrupt ("fix #3786", 3.2.12, released as 3.3). */
  SYNC_RESYNC_CORRUPT: "3.2.12",
  /** A sync job's sync-direction push. */
  SYNC_PUSH: "3.3.0",
  /** A sync job's encrypted-only and verified-only ("fix #6072"). */
  SYNC_ENCRYPTED_VERIFIED_ONLY: "3.3.7",
  /** The tuning keys gc-atime-safety-check, gc-atime-cutoff and gc-cache-capacity. */
  GC_ATIME_TUNING: "3.3.7",
  /** A sync job's run-on-mount. */
  SYNC_RUN_ON_MOUNT: "4.0.4",
  /** A sync job's unmount-on-done. */
  SYNC_UNMOUNT_ON_DONE: "4.0.20",
  /** A verify job's read-threads and verify-threads ("… for jobs", 4.0.20). */
  VERIFY_JOB_THREADS: "4.0.20",
  /**
   * The same two on a one-off verify (POST /admin/datastore/{store}/verify).
   * The changelog dates them for jobs only, so this is the first version whose
   * source shows them there (src/api2/admin/datastore.rs verify).
   */
  VERIFY_THREADS: "4.2.14",
  /** The tuning keys default-verification-readers and -workers. */
  VERIFY_DEFAULTS: "4.0.22",
  /** A sync job's worker-threads ("fix #4182"). */
  SYNC_WORKER_THREADS: "4.1.8",
  /** A removable datastore's gc-on-unmount. */
  GC_ON_UNMOUNT: "4.1.8",
  /** move-group and move-namespace. */
  MOVE: "4.1.9",
  /** A datastore's max-snapshot-time-skew. */
  MAX_SNAPSHOT_TIME_SKEW: "4.2.9",
  /**
   * An unset datastore notification-mode means notification-system; before,
   * it meant legacy-sendmail, which 4.0.2's postinst wrote into every
   * datastore lacking one (migrate_config.rs
   * migrate_datastore_notification_mode_default).
   */
  NOTIFY_SYSTEM_DEFAULT: "4.0.2",
} as const;

/**
 * Whether to offer a PBS field or action: the server's version has it, or the
 * version is not known yet. PBS refuses a key it does not know and writes
 * nothing, so an unknown version offers everything.
 */
export function pbsOffers(version: string, floor: string): boolean {
  return !isPVEVersionKnown(version) || isPVEAtLeast(version, floor);
}

/**
 * The server's full version, "4.2.14" (`version` and `release` of PBS's
 * /version, through the node-status read), or "" until it answers.
 */
export function usePBSVersion(pbsId: string): string {
  const { data } = usePBSNodeStatus(pbsId);
  return data ? `${data.version}.${data.release}` : "";
}
