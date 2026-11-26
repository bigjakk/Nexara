export interface PBSDatastoreConfig {
  name: string;
  path?: string;
  comment?: string;
  "gc-schedule"?: string;
  "prune-schedule"?: string;
  "keep-last"?: number;
  "keep-hourly"?: number;
  "keep-daily"?: number;
  "keep-weekly"?: number;
  "keep-monthly"?: number;
  "keep-yearly"?: number;
  "notify-user"?: string;
  notify?: string;
  "verify-new"?: boolean;
  "maintenance-mode"?: string;
  /** PBS 3.x replacement for the notify/notify-user pair above. */
  "notification-mode"?: string;
}

/**
 * A datastore's garbage collection status, GET …/datastores/:store/gc: PBS's
 * own object. Every PBS gives the last run's figures; `store`, `schedule`,
 * `next-run` and the last run's outcome came with PBS 3.2, and each is absent
 * when there is none: no schedule, or no run yet.
 */
export interface PBSGCStatus {
  store?: string;
  /** The last run's task, or the running one's; null before any run. */
  upid: string | null;
  schedule?: string;
  /** Unix seconds. */
  "next-run"?: number;
  "last-run-endtime"?: number;
  /** "OK", "WARNINGS: n", an error, or "unknown"; absent while one runs. */
  "last-run-state"?: string;
  /** Seconds. */
  duration?: number;
  "index-file-count": number;
  "index-data-bytes": number;
  "disk-bytes": number;
  "disk-chunks": number;
  "removed-bytes": number;
  "removed-chunks": number;
  "pending-bytes": number;
  "pending-chunks": number;
  "removed-bad": number;
  "still-bad": number;
}
