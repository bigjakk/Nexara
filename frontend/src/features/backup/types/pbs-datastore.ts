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
  "notification-mode"?: NotificationMode;
  /** A property string of PBS's tuning options; unset is every default. */
  tuning?: string;
  /** An S3 datastore's `type=s3,client=…,bucket=…` (PBS 4.0); set at creation. */
  backend?: string;
  /** A removable datastore's filesystem UUID (PBS 3.3); set at creation. */
  "backing-device"?: string;
  /** Collect a removable datastore's garbage before unmounting it (4.1.8). */
  "gc-on-unmount"?: boolean;
  /** A time span such as "5m" (PBS 4.2.9); unset is a minute. */
  "max-snapshot-time-skew"?: string;
  /** An S3 datastore's request and traffic limits, `s3-get=1000,s3-upload=10GiB` (PBS 4.1.7). */
  "notification-thresholds"?: string;
  /** When PBS zeroes the counters those limits are compared with (PBS 4.1.7). */
  "counter-reset-schedule"?: string;
  /**
   * The digest of PBS's configuration file, read with it. A change sends it
   * back, and PBS refuses the change if the file has changed since.
   */
  digest?: string;
}

/** How PBS tells of a datastore's jobs; unset is notification-system. */
export type NotificationMode = "legacy-sendmail" | "notification-system";

/** The datastore options the Configuration card edits, in PBS's spelling. */
export type DatastoreOptionKey =
  | "comment"
  | "gc-schedule"
  | "verify-new"
  | "notify"
  | "notify-user"
  | "notification-mode"
  | "maintenance-mode"
  | "tuning"
  | "gc-on-unmount"
  | "max-snapshot-time-skew"
  | "notification-thresholds"
  | "counter-reset-schedule";

/**
 * PUT …/datastores/:store/config: only the options it names are sent, delete
 * clears some, and digest is the read's, so PBS refuses a change made from a
 * read that is no longer current (409).
 */
export interface DatastoreOptionsUpdate {
  comment?: string;
  "gc-schedule"?: string;
  "verify-new"?: boolean;
  notify?: string;
  "notify-user"?: string;
  "notification-mode"?: NotificationMode;
  "maintenance-mode"?: string;
  tuning?: string;
  "gc-on-unmount"?: boolean;
  "max-snapshot-time-skew"?: string;
  "notification-thresholds"?: string;
  "counter-reset-schedule"?: string;
  delete?: DatastoreOptionKey[];
  digest?: string;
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
