import { isPVEAtLeast, isPVEVersionKnown } from "@/lib/pve-version";
import { usePBSProbe } from "@/features/pbs-server/api/pbs-server-queries";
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
  /** A sync job's transfer-last ("partial fix #3701", changelog 2.4.2-1). */
  SYNC_TRANSFER_LAST: "2.4.2",
  /** A sync job pulling from a local datastore ("pull: add support for pulling from local datastore", 3.0.5-1). */
  SYNC_LOCAL: "3.0.5",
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
   * API schema was seen with them there (a PBS 4.0.22 server's apidoc).
   */
  VERIFY_THREADS: "4.0.22",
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
  /** /config/notifications (proxmox-backup changelog 3.2.0-1). */
  NOTIFICATIONS: "3.2",
  /** webhook endpoints (proxmox-backup changelog 3.2.13, debian/changelog:1878). */
  NOTIFY_WEBHOOK: "3.2.13",
  /** a matcher's expression, nested matchers (changelog 4.2.10). */
  NOTIFY_MATCH_EXPRESSION: "4.2.10",
  /** access-log, provisional: wired at source HEAD, in no changelog entry up to 4.2.14-1. */
  ACCESS_LOG: "4.2.15",
  /** apt history, termlog and changelogs, provisional as ACCESS_LOG. */
  APT_HISTORY: "4.2.15",
  /** journal filters (changelog 4.2.3 "api: journal: adopt proxmox-syslog-api"). */
  JOURNAL_FILTERS: "4.2.3",
  /**
   * apt/update-changelogs, provisional as ACCESS_LOG: proxmox-apt-history 0.1.0 brought it with the history calls, and the
   * 4.2.14-1 changelog names none of them.
   */
  UPDATE_CHANGELOGS: "4.2.15",
  /** GET /nodes/{node}/identity (changelog 4.1.10). */
  IDENTITY: "4.1.10",
  /** /config/access/ad (changelog 3.2.1). */
  AD_REALM: "3.2.1",
  /** /config/access/{pam,pbs} (changelog 3.3.7). */
  SIMPLE_REALM_CONFIG: "3.3.7",
  /** token PUT regenerate (changelog 3.3.7). */
  TOKEN_REGENERATE: "3.3.7",
  /** OpenID audiences (changelog 4.2.1). */
  OPENID_AUDIENCES: "4.2.1",
  /** node consent-text (changelog 3.2.12). */
  CONSENT_TEXT: "3.2.12",
  /** node location (changelog 4.2.1). */
  NODE_LOCATION: "4.2.1",
  /** eab_kid and eab_hmac_key (changelog 3.1.3). */
  ACME_EAB: "3.1.3",
  /** PUT disks/wipedisk (changelog 3.1.0). */
  WIPE_DISK: "3.1.0",
  /** DELETE disks/directory/{name} (3.0.5). */
  DIRECTORY_DELETE: "3.0.5",
  /** reuse-datastore (3.2.9). */
  REUSE_DATASTORE: "3.2.9",
  /** removable-datastore and backing-device (3.2.12). */
  REMOVABLE_DATASTORE: "3.2.12",
  /** /config/s3 and a datastore's backend (changelog 4.0.4). */
  S3_BACKEND: "4.0.4",
  /** list-buckets and store-prefix (changelog 4.0.8). */
  S3_LIST_BUCKETS: "4.0.8",
  /** provider-quirks (changelog 4.0.10). */
  S3_PROVIDER_QUIRKS: "4.0.10",
  /** The delete-objects-via-delete-object quirk (changelog 4.1.6). */
  S3_DELETE_OBJECTS_QUIRK: "4.1.6",
  /** S3 rate-in/out and burst-in/out (changelog 4.0.21). */
  S3_RATE_LIMITS: "4.0.21",
  /** a traffic rule's users (changelog 4.0.21). */
  TRAFFIC_USERS: "4.0.21",
  /** termproxy for API tokens (changelog 4.0.20). */
  SHELL_FOR_TOKENS: "4.0.20",
  /** s3-statistics, notification-thresholds, counter reset (changelog 4.1.7). */
  S3_STATISTICS: "4.1.7",
  /** limit-active-requests and limit-passive-requests (changelog 4.2.4). */
  S3_REQUEST_LIMITS: "4.2.4",
  /** use-node-proxy (changelog 4.2.4). */
  S3_NODE_PROXY: "4.2.4",
  /** VLAN create (changelog 3.2.1). */
  NETWORK_VLAN: "3.2.1",
  /** method=auto (changelog 4.2.7). */
  NETWORK_AUTO_METHOD: "4.2.7",
  /** ZFS recordsize (changelog 4.2.11). */
  ZFS_RECORD_SIZE: "4.2.11",
  /** A remote's node-proxy option (changelog 4.1.6-1 "fix #3723: api: remote: optionally use node proxy config"). */
  REMOTE_NODE_PROXY: "4.1.6",
  /** /config/encryption-keys (changelog 4.1.9-1: a new 'encryption-keys' section-config plus CRUD API). */
  ENCRYPTION_KEYS: "4.1.9",
  /** A datastore's notes, provisional: pbs-api-types 1.0.23-1 (2026-11-15) and Notes.js at source HEAD, past the 4.2.14-1 block, which does not name it. */
  DATASTORE_NOTES: "4.2.15",
  /** GET /status/metrics, the pull metrics (changelog 3.2.8-1). */
  PULL_METRICS: "3.2.8",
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
 * /version, through the node-status read), or "" until it answers. A role
 * without view:backup is refused node-status; the probe, which view:pbs may
 * read, carries the same version, so it is read once node-status fails.
 */
export function usePBSVersion(pbsId: string): string {
  const { data, isError } = usePBSNodeStatus(pbsId);
  const probe = usePBSProbe(pbsId, isError);
  if (data) return `${data.version}.${data.release}`;
  return probe.data?.version ?? "";
}
