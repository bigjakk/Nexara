/** Which way a sync job copies: from a remote into this server, or out. */
export type SyncDirection = "pull" | "push";

/**
 * A sync job's configuration as PBS answers it (pbs-api-types SyncJobConfig),
 * under PBS's own names. Only `id`, `store` and `remote-store` are always
 * there; an option left at PBS's default is left out.
 */
export interface PBSSyncJobConfig {
  id: string;
  store: string;
  "remote-store": string;
  /** Absent for a local job, which syncs between two of the server's datastores. */
  remote?: string;
  /** "" or absent is the root namespace. */
  ns?: string;
  "remote-ns"?: string;
  "max-depth"?: number;
  owner?: string;
  "remove-vanished"?: boolean;
  "group-filter"?: string[];
  "transfer-last"?: number;
  "rate-in"?: string;
  "burst-in"?: string;
  "rate-out"?: string;
  "burst-out"?: string;
  schedule?: string;
  comment?: string;
  "sync-direction"?: SyncDirection;
  "resync-corrupt"?: boolean;
  "encrypted-only"?: boolean;
  "verified-only"?: boolean;
  "run-on-mount"?: boolean;
  "unmount-on-done"?: boolean;
  "worker-threads"?: number;
  /** A push job's key (PBS 4.1.9). */
  "active-encryption-key"?: string;
  /** A push job's associated keys, a pull job's decryption keys (PBS 4.1.9). */
  "associated-key"?: string[];
}

/** GET …/sync-jobs/:job_id: the job and the digest a change sends back. */
export interface PBSSyncJobRead {
  config: PBSSyncJobConfig;
  digest: string;
}

/** The options a change may clear (the route's delete list). */
export type SyncJobDeletable =
  | "remote"
  | "owner"
  | "comment"
  | "schedule"
  | "remove-vanished"
  | "group-filter"
  | "rate-in"
  | "burst-in"
  | "rate-out"
  | "burst-out"
  | "ns"
  | "remote-ns"
  | "max-depth"
  | "transfer-last"
  | "encrypted-only"
  | "verified-only"
  | "run-on-mount"
  | "unmount-on-done"
  | "worker-threads"
  | "active-encryption-key"
  | "associated-key";

/** The options a create or a change sets, under PBS's names. */
export type SyncJobOptions = Partial<
  Omit<PBSSyncJobConfig, "id" | "sync-direction">
>;

/** POST …/sync-jobs. */
export interface SyncJobCreate extends SyncJobOptions {
  store: string;
  "remote-store": string;
  /** Omitted, the server makes one as PBS's GUI does. */
  job_id?: string;
  /** Sent for push only: pull is PBS's default, and before 3.3 it knows no direction. */
  "sync-direction"?: "push";
}

/** PUT …/sync-jobs/:job_id: what moved, and what was cleared. */
export interface SyncJobChange extends SyncJobOptions {
  delete?: SyncJobDeletable[];
  digest?: string;
}

/** One of the server's remotes (never with its password). */
export interface PBSRemote {
  name: string;
  host: string;
  port?: number;
  "auth-id": string;
  fingerprint?: string;
  comment?: string;
}

/** One of a remote's datastores, as the server scans it. */
export interface PBSRemoteDatastore {
  store: string;
  comment?: string;
}

/** One of the backup groups a remote's datastore holds, as the server scans it. */
export interface PBSRemoteGroup {
  "backup-type": string;
  "backup-id": string;
  "last-backup": number;
  "backup-count": number;
  owner?: string;
}
