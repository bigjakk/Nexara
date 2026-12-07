import type { PBSGCStatus } from "./pbs-datastore";

export interface PBSServer {
  id: string;
  name: string;
  api_url: string;
  token_id: string;
  tls_fingerprint: string;
  cluster_id: string | null;
  /** The id PBS reports for itself (4.1.10 and later); "" or absent until the collector has read it. */
  instance_id?: string;
  created_at: string;
  updated_at: string;
}

/**
 * One of a PBS server's datastores, as GET /pbs-servers/:id/datastores lists
 * it: PBS's DataStoreListItem, which carries no path.
 */
export interface PBSDatastore {
  /** The datastore's name: PBS's /admin/datastore calls it `store`. */
  store: string;
  /** The first line of its notes. */
  comment?: string;
  /** mounted or notmounted for a removable datastore, nonremovable for any other (PBS 3.3). */
  "mount-status"?: string;
  /** The maintenance mode as stored, type=…[,message="…"]; absent for none. */
  maintenance?: string;
  /** filesystem or s3 (PBS 4.0). */
  "backend-type"?: string;
}

export interface PBSDatastoreStatus {
  store: string;
  /** Null (all three) for a datastore PBS cannot size. */
  total: number | null;
  used: number | null;
  avail: number | null;
  /** PBS's own reason it could not read the datastore. */
  error?: string;
  /** E.g. "notmounted" for a removable datastore. */
  "mount-status"?: string;
  /**
   * A month of usage, used over total, a sample every `history-delta` seconds
   * from `history-start` (Unix seconds), null where PBS's RRD holds none.
   */
  history?: (number | null)[];
  "history-start"?: number;
  "history-delta"?: number;
  /**
   * When PBS's regression over at least seven of those samples reaches full,
   * Unix seconds; 0 or a time already past is never. Absent: not enough data.
   */
  "estimated-full-date"?: number;
  /** The last garbage collection's figures, the chunks still marked bad among them. */
  "gc-status"?: PBSGCStatus;
  /** filesystem or s3 (PBS 4.0). */
  "backend-type"?: string;
}

export interface PBSSnapshot {
  id: string;
  pbs_server_id: string;
  datastore: string;
  backup_type: string;
  backup_id: string;
  backup_time: number;
  size: number;
  verified: boolean;
  protected: boolean;
  comment: string;
  owner: string;
  last_seen_at: string;
  created_at: string;
  updated_at: string;
  /** The PBS namespace, its levels joined by "/"; "" is the root. */
  ns: string;
  /** PBS's last verification, "ok" or "failed"; "" when never verified. */
  verify_state: string;
  /** none, mixed, sign-only or encrypt, as PBS's Content view sums the archives; "" until read. */
  crypt_mode: string;
}

/** One archive of a snapshot as PBS lists it; no size for one its manifest lacks. */
export interface PBSSnapshotFile {
  filename: string;
  "crypt-mode"?: string;
  size?: number;
}

/**
 * A snapshot as GET …/datastores/:store/groups/snapshots reads it live, in
 * PBS's shape: its files, and the fingerprint of the key that encrypted or
 * signed it, which the collected snapshots do not keep.
 */
export interface PBSGroupSnapshot {
  "backup-type": string;
  "backup-id": string;
  "backup-time": number;
  size?: number;
  files?: PBSSnapshotFile[];
  /** 32 bytes in hex joined by ":". */
  fingerprint?: string;
}

export interface PBSSyncJob {
  id: string;
  pbs_server_id: string;
  job_id: string;
  store: string;
  remote: string;
  remote_store: string;
  schedule: string;
  last_run_state: string;
  next_run: number;
  comment: string;
  last_seen_at: string;
  created_at: string;
  updated_at: string;
  /** The whole job as PBS answers it, in PBS's key names, less its run state; `{}` until a PBS pass read it. */
  config: Record<string, unknown>;
  /** Unix seconds; 0 when it never ran. */
  last_run_endtime: number;
  last_run_upid: string;
}

export interface PBSVerifyJob {
  id: string;
  pbs_server_id: string;
  job_id: string;
  store: string;
  schedule: string;
  last_run_state: string;
  comment: string;
  last_seen_at: string;
  created_at: string;
  updated_at: string;
  /** As on PBSSyncJob. */
  config: Record<string, unknown>;
  last_run_endtime: number;
  last_run_upid: string;
  next_run: number;
}

export interface PBSTask {
  upid: string;
  node: string;
  pid: number;
  starttime: number;
  endtime?: number;
  status?: string;
  worker_type: string;
  user: string;
}

/** A PBS server's node status, from GET /nodes/localhost/status. */
export interface PBSNodeStatus {
  /** CPU usage as a fraction of 1, and the share of time spent waiting on IO. */
  cpu: number;
  wait: number;
  memory: { total: number; used: number; free: number };
  swap: { total: number; used: number; free: number };
  root: { total: number; used: number; avail: number };
  uptime: number;
  loadavg: number[];
  kversion: string;
  /** PBS 3.1 and later. */
  "current-kernel"?: {
    sysname: string;
    release: string;
    version: string;
    machine: string;
  };
  cpuinfo: { model: string; sockets: number; cpus: number };
  info: { fingerprint: string };
  /** PBS 3.1 and later. */
  "boot-info"?: { mode: string; secureboot: boolean };
}

/** The PBS version, which any token reads, and the status only Sys.Audit on
 *  /system/status does. */
export interface PBSNodeStatusResponse {
  /** major.minor, with the patch level as `release`: 4.2 and 14 is 4.2.14. */
  version: string;
  release: string;
  repoid: string;
  status: PBSNodeStatus | null;
  status_refused: boolean;
}

export interface PBSTaskStatus {
  upid: string;
  status: string;
  exitstatus?: string;
  type: string;
  starttime: number;
  endtime?: number;
}

export interface PBSDatastoreMetric {
  time: string;
  pbs_server_id: string;
  datastore: string;
  total: number;
  used: number;
  avail: number;
}

export interface PBSDatastoreRRDEntry {
  time: number;
  total?: number | null;
  used?: number | null;
  available?: number | null;
  read_bytes?: number | null;
  write_bytes?: number | null;
  read_ios?: number | null;
  write_ios?: number | null;
  io_ticks?: number | null;
  /** An S3 datastore's series (PBS 4.1.7): bytes per second, then totals since the counters were reset. */
  "s3/uploaded"?: number | null;
  "s3/downloaded"?: number | null;
  "s3/total/uploaded"?: number | null;
  "s3/total/downloaded"?: number | null;
  "s3/total/get"?: number | null;
  "s3/total/put"?: number | null;
  "s3/total/post"?: number | null;
  "s3/total/head"?: number | null;
  "s3/total/delete"?: number | null;
}

/**
 * The options of Proxmox's Restore window that both restore routes take, each
 * sent only when set.
 */
export interface RestoreOptions {
  /** KiB/s; 0 lifts every limit. */
  bwlimit?: number;
  /** A VM backup on PBS only; start_after_restore is not sent with it. */
  live_restore?: boolean;
  /** A container only; omitted keeps the backup's privilege level. */
  unprivileged?: boolean;
  /** A container's hostname. */
  name?: string;
  memory?: number;
  cores?: number;
  /** A VM only. */
  sockets?: number;
}

export interface RestoreRequest extends RestoreOptions {
  pbs_server_id: string;
  /** The snapshot's namespace; sent only when it is not the root. */
  ns?: string;
  backup_type: string;
  backup_id: string;
  backup_time: number;
  datastore: string;
  target_node: string;
  vmid: number;
  storage?: string;
  force?: boolean;
  unique?: boolean;
  start_after_restore?: boolean;
  /** Overwrite a guest whose uid differs from the backup's. Sent only when set. */
  allow_identity_mismatch?: boolean;
}

/** A PBS snapshot, and the node to read its guest's uid through. */
export interface SnapshotIdentityRef {
  clusterId: string;
  pbsServerId: string;
  datastore: string;
  /** "" for the root namespace. */
  ns: string;
  backupType: string;
  backupId: string;
  backupTime: number;
  targetNode: string;
}

/*
 * The snapshot and group actions name the snapshot's namespace in ns; "" or
 * none is the root, which the hooks leave out of the request.
 */
export interface DeleteSnapshotRequest {
  ns?: string;
  backup_type: string;
  backup_id: string;
  backup_time: number;
}

/** Body of PUT /pbs-servers/:id/datastores/:store/groups/owner. */
export interface ChangeBackupOwnerRequest {
  ns?: string;
  backup_type: string;
  backup_id: string;
  /** A PBS user (user@realm) or API token (user@realm!token). */
  owner: string;
}

export interface ProtectSnapshotRequest {
  ns?: string;
  backup_type: string;
  backup_id: string;
  backup_time: number;
  protected: boolean;
}

export interface UpdateSnapshotNotesRequest {
  ns?: string;
  backup_type: string;
  backup_id: string;
  backup_time: number;
  comment: string;
}

export interface PBSTaskLogEntry {
  n: number;
  t: string;
}

export interface PBSPruneRequest {
  ns?: string;
  backup_type: string;
  backup_id: string;
  dry_run: boolean;
  keep_last: number;
  keep_hourly: number;
  keep_daily: number;
  keep_weekly: number;
  keep_monthly: number;
  keep_yearly: number;
}

export interface PBSPruneResult {
  "backup-type": string;
  "backup-id": string;
  "backup-time": number;
  keep: boolean;
  protected?: boolean;
}

/** One disk of a job's guest: whether the backup takes it, and Proxmox's reason. */
export interface BackupJobVolume {
  id: string;
  name: string;
  included: boolean;
  reason?: string;
}

/** A guest a job covers; `unknown` is one removed but not purged. */
export interface BackupJobVolumeGuest {
  id: number;
  type: "qemu" | "lxc" | "unknown";
  name?: string;
  children?: BackupJobVolume[];
}

export interface BackupJobVolumeTree {
  children: BackupJobVolumeGuest[];
}

export interface BackupJob {
  id: string;
  enabled?: number;
  type: string;
  schedule?: string;
  storage?: string;
  node?: string;
  vmid?: string;
  /** 1 when the job backs up every guest (PVE's "all" selection mode). */
  all?: number;
  /** VMIDs skipped by an all-guests job. */
  exclude?: string;
  /** Resource pool whose members the job backs up. */
  pool?: string;
  mode?: string;
  compress?: string;
  mailnotification?: string;
  mailto?: string;
  "next-run"?: number;
  comment?: string;
  /** Absent is Proxmox's "auto": sendmail when mailto is set, else the notification system. */
  "notification-mode"?: string;
  /** One line: `\n` stands for a line break and `\\` for a backslash. */
  "notes-template"?: string;
  bwlimit?: number;
  zstd?: number;
  "repeat-missed"?: boolean;
  "pbs-change-detection-mode"?: string;
  /**
   * The three property strings, read back parsed: each key's value as text
   * ("3", "1"). Absent retention means the storage's.
   */
  "prune-backups"?: BackupJobPropertyObject;
  fleecing?: BackupJobPropertyObject;
  performance?: BackupJobPropertyObject;
  /** The options Proxmox's job editor does not show (backupJobOtherOptions). */
  "exclude-path"?: string[];
  ionice?: number;
  lockwait?: number;
  stopwait?: number;
  pigz?: number;
  stdexcludes?: boolean;
  protected?: boolean;
  /** false: the job's runs prune nothing. Absent is Proxmox's default, true. */
  remove?: boolean;
  quiet?: boolean;
  stop?: boolean;
  tmpdir?: string;
  dumpdir?: string;
  script?: string;
}

/** A backup job's property string as the API reads it back, key by key. */
export type BackupJobPropertyObject = Readonly<Record<string, string>>;

/** One time a schedule fires (GET /clusters/:id/jobs/schedule-analyze). */
export interface ScheduleEvent {
  /** UNIX seconds. */
  timestamp: number;
  /** Proxmox's text of it in UTC. */
  utc: string;
}

/** One vzdump task a backup job run started. */
export interface BackupJobRunTask {
  node: string;
  upid: string;
}

/** One node of a backup job run that did not start a backup, and why. */
export interface BackupJobRunError {
  node: string;
  message: string;
}

/**
 * What POST …/backup-jobs/:job_id/run answers when a task started or no node
 * failed. The run is one vzdump request per node, so it can half-succeed:
 * `errors` and `unconfirmed` may sit beside started `tasks`. When no task was
 * confirmed and a node failed, the server answers an error status instead.
 */
export interface BackupJobRunResult {
  tasks: BackupJobRunTask[];
  /** Nodes where vzdump found none of the job's guests and started nothing. */
  skipped: string[];
  /** Nodes where no backup started, for certain: offline, or refused. */
  errors: BackupJobRunError[];
  /**
   * Nodes whose answer did not say whether a backup started — one may be
   * running, so the task list is the place to look before running again.
   */
  unconfirmed: BackupJobRunError[];
  /**
   * The job's stop flag: vzdump then stops any backup already running on every
   * node that answered with a task or with nothing to back up, and possibly on
   * a node refused afterwards — so a skipped node is not one where nothing
   * happened.
   */
  stops_running_backups: boolean;
}

export interface TriggerBackupRequest {
  vmid: string;
  storage?: string;
  mode?: string;
  compress?: string;
  /** false keeps the guest's older backups; omitted leaves vzdump's default, which prunes. */
  remove?: boolean;
  node: string;
  /** Proxmox's own options, by Proxmox's names; each sent only when set. */
  protected?: boolean;
  /** Escaped onto one line (escapeNotesTemplate). */
  "notes-template"?: string;
  "notification-mode"?: "notification-system" | "legacy-sendmail" | "none";
  mailto?: string;
  "pbs-change-detection-mode"?: "legacy" | "data" | "metadata";
}

/**
 * What vzdump on a node would use for a backup to a storage, from
 * GET /clusters/{id}/backup/defaults; a key Proxmox did not send is absent.
 */
export interface BackupDefaults {
  storage?: string;
  mode?: string;
  "notification-mode"?: string;
  mailto?: string;
  "notes-template"?: string;
  "prune-backups"?: string;
}

/**
 * A prune job from GET /api/v1/pbs-servers/:id/prune-jobs.
 *
 * Prune is NOT part of a datastore's own config on any supported PBS — 2.2
 * moved it into datastore-independent jobs — so a datastore can prune daily
 * while its config reports no prune-schedule at all.
 */
export interface PBSPruneJob {
  id: string;
  store: string;
  schedule?: string;
  comment?: string;
  /** PBS's own spelling: the job is disabled when true. */
  disable?: boolean;
  ns?: string;
  "max-depth"?: number;
  "keep-last"?: number;
  "keep-hourly"?: number;
  "keep-daily"?: number;
  "keep-weekly"?: number;
  "keep-monthly"?: number;
  "keep-yearly"?: number;
  "last-run-state"?: string;
  /** Unix seconds; absent when the job has never run. */
  "last-run-endtime"?: number;
  "last-run-upid"?: string;
  "next-run"?: number;
}

export type { PBSDatastoreConfig } from "./pbs-datastore";

/**
 * Which of PBS and Veeam protect a guest. Superseded by `providers`, which
 * also names Proxmox VE: a guest only Proxmox VE backs up reads "none" here.
 */
export type BackupProtection =
  "both" | "veeam" | "pbs" | "none" | "not_eligible";

/** A backup provider as the API names it, in `providers`. */
export type BackupProviderId = "pbs" | "pve" | "veeam";

/**
 * Why a guest is not a backup target at all. Templates never appear in the
 * coverage report, so they are not represented here.
 */
export type BackupEligibility =
  "eligible" | "veeam_worker" | "veeam_backup_server";

/** The Veeam side of one guest's protection. Absent when no Veeam data applies. */
export interface VeeamCoverage {
  protected: boolean;
  latest_restore_point: string | null;
  restore_point_count: number;
  restore_point_bytes: number;
  /**
   * How the guest was tied to its Veeam backup. "name" is a guess and must be
   * flagged as such — a rebuilt host reuses its name.
   */
  match_method: "smbios" | "name" | "manual" | "none";
  /** Verdict on the NEWEST restore point only. */
  malware_status: string;
  last_run_failed: boolean;
}

export interface BackupCoverageEntry {
  vmid: number;
  name: string;
  type: string;
  status: string;
  /** A running VM's halted QEMU state (VMResponse.run_state), if any. */
  run_state?: string;
  cluster_id: string;
  cluster_name: string;
  /** PBS figures. A Veeam-only guest has null/0 here and is still protected. */
  latest_backup: number | null;
  backup_count: number;
  /** Freshness across every provider the caller can see. */
  coverage_status: "recent" | "stale" | "none" | "not_eligible";
  eligibility: BackupEligibility;
  /** False for LXC containers, which Veeam cannot back up. PBS still can. */
  veeam_capable: boolean;
  veeam: VeeamCoverage | null;
  /**
   * Veeam was asked about the guest and answered: a Veeam server protects its
   * cluster. With veeam null, Veeam holds nothing of it.
   */
  veeam_checked: boolean;
  /** The archives Proxmox VE lists on the cluster's backup storages. */
  pve: PVECoverage | null;
  /** Every provider holding a restore point, in the order pbs, pve, veeam. */
  providers: BackupProviderId[];
  protection: BackupProtection;
  /**
   * Whether an enabled Proxmox VE backup job covers the guest, by Proxmox's
   * own rule; null when the cluster's jobs could not be read.
   */
  in_backup_job: boolean | null;
  /** The guest's newest backup run that ended, from a job or a one-off backup. */
  last_run: BackupRun | null;
  /** How many of the guest's newest runs failed, one after another. */
  failed_runs: number;
}

/** A prune of one guest's backups on one storage, as the prune routes take it. */
export interface PruneRequest {
  storage: string;
  /** "" for a shared storage. */
  node: string;
  vmid: number;
  type: "qemu" | "lxc";
  /** None sent: the storage's own retention. Every one 0: keep everything. */
  keep_last?: number;
  keep_hourly?: number;
  keep_daily?: number;
  keep_weekly?: number;
  keep_monthly?: number;
  keep_yearly?: number;
}

/** A prune as sent: with the volids its preview marked remove. */
export interface PruneExecution extends PruneRequest {
  expect_remove: string[];
}

/** What a prune would do to one backup it considers. */
export interface PruneMark {
  volid: string;
  /** Unix seconds. */
  ctime: number;
  /** renamed: a backup Proxmox will not touch, its name not vzdump's. */
  mark: "keep" | "remove" | "protected" | "renamed";
  type: string;
  vmid: number;
}

/** One backup run of a guest that ended. */
export interface BackupRun {
  status: "completed" | "failed";
  finished_at: string;
}

/** The Proxmox VE side of one guest's protection. */
export interface PVECoverage {
  archive_count: number;
  /** Unix seconds. */
  latest_archive: number;
  archive_bytes: number;
  storages: string[];
}

/**
 * A backup Proxmox VE lists on one of the cluster's backup storages, as the
 * collector last listed it: a vzdump archive on NFS, SMB, directory or CephFS
 * storage, or a snapshot on a PBS storage whose server Nexara does not read.
 */
export interface PVEBackupArchive {
  cluster_id: string;
  storage: string;
  /** "" for a shared storage; the node whose local storage holds it. */
  node: string;
  storage_type: string;
  volid: string;
  vmid: number | null;
  guest_type: "qemu" | "lxc" | "";
  /** vma.zst, tar.zst, pbs-vm, ... */
  format: string;
  size: number;
  /** Unix seconds. */
  ctime: number;
  notes: string;
  protected: boolean;
  /** PBS storages only: "ok" or "failed"; "" otherwise. */
  verify_state: "ok" | "failed" | "";
  encrypted: boolean;
}

/** An archive as the action routes name it. */
export interface BackupArchiveRef {
  clusterId: string;
  volid: string;
  /** "" for a shared storage. */
  node: string;
}

/** The body of POST /clusters/{id}/backup-archives/restore. */
export interface RestoreArchiveRequest extends RestoreOptions {
  volid: string;
  node: string;
  backup_type: "vm" | "ct";
  target_node: string;
  vmid: number;
  target_storage?: string;
  force: boolean;
  unique: boolean;
  start_after_restore: boolean;
  /** Overwrite a guest whose uid differs from the backup's. Sent only when set. */
  allow_identity_mismatch?: boolean;
}

/** An archive on the Backup page's list, with its cluster and guest. */
export interface PVEBackupArchiveListed extends PVEBackupArchive {
  cluster_name: string;
  /** Null when no guest holds the archive's VMID on its cluster. */
  guest_name: string | null;
}

/**
 * One listing the collector makes: a shared storage once per cluster (node
 * ""), a local one once per node, and how the last one went.
 */
export interface PVEBackupListing {
  cluster_id: string;
  storage: string;
  node: string;
  storage_type: string;
  /**
   * listed: the last listing worked; unreadable: it failed (error says why)
   * and the archives are the last good listing's; registered_pbs: a PBS
   * storage whose server Nexara reads, shown under PBS instead.
   */
  state: "listed" | "unreadable" | "registered_pbs";
  /**
   * What Nexara's API token may see there. Proxmox leaves out, without an
   * error, every backup the token may not read.
   */
  visibility: "all" | "partial" | "none" | "unknown";
  read_node: string;
  error: string;
  listed_at: string | null;
  checked_at: string;
}

/** A listing with what it holds, for the Backup page. */
export interface PVEBackupStorage extends PVEBackupListing {
  cluster_name: string;
  archive_count: number;
  guest_count: number;
  total_size: number;
  /** Unix seconds; 0 when it holds none. */
  newest_ctime: number;
}

/** GET /clusters/:id/backup-archives: one guest's archives and the listings. */
export interface GuestPVEArchives {
  items: PVEBackupArchive[];
  total: number;
  listings: PVEBackupListing[];
}

/** A job create or update. There is no type: Proxmox takes none. */
export interface BackupJobParams {
  enabled?: number;
  schedule?: string;
  storage?: string;
  node?: string;
  vmid?: string;
  all?: number;
  exclude?: string;
  pool?: string;
  mode?: string;
  compress?: string;
  mailnotification?: string;
  mailto?: string;
  comment?: string;
  "notification-mode"?: string;
  "notes-template"?: string;
  "prune-backups"?: string;
  fleecing?: string;
  performance?: string;
  bwlimit?: number;
  zstd?: number;
  "repeat-missed"?: number;
  "pbs-change-detection-mode"?: string;
  /** Create only: the new job's id. */
  job_id?: string;
  /** Update only: the options to clear. */
  delete?: string[];
}

// --- Veeam Backup & Replication ---

export interface VeeamServer {
  id: string;
  name: string;
  base_url: string;
  username: string;
  /** Negotiated x-api-version, e.g. "1.3-rev2". */
  api_revision: string;
  /** VBR build, e.g. "13.1.0.411". */
  product_version: string;
  license_edition: string;
  tls_fingerprint: string;
  verify_tls: boolean;
  enabled: boolean;
  last_sync_at: string | null;
  last_sync_error: string;
  created_at: string;
  updated_at: string;
}

/** One Proxmox connection as Veeam's licence reports it. */
export interface VeeamProxmoxCluster {
  name: string;
  vm_count: number;
}

/**
 * Result of a connection test. Carries no credential, so it is safe to render
 * in full. `warnings` are conditions worth showing that do not stop the server
 * being registered — a non-Enterprise-Plus licence, or no Proxmox workloads.
 */
export interface VeeamProbeResult {
  api_revision: string;
  server_name: string;
  build_version: string;
  platform: string;
  license_edition: string;
  license_status: string;
  license_type: string;
  licensed_to: string;
  license_expiration: string;
  proxmox_clusters: VeeamProxmoxCluster[];
  warnings: string[];
}

export interface CreateVeeamServerRequest {
  name: string;
  base_url: string;
  username: string;
  password: string;
  tls_fingerprint?: string;
  verify_tls?: boolean;
  allow_private_address?: boolean;
}

export interface UpdateVeeamServerRequest {
  name?: string;
  base_url?: string;
  username?: string;
  password?: string;
  tls_fingerprint?: string;
  verify_tls?: boolean;
  enabled?: boolean;
  allow_private_address?: boolean;
}

export interface VeeamRepository {
  id: string;
  veeam_id: string;
  name: string;
  type: string;
  host_name: string;
  path: string;
  capacity_bytes: number;
  free_bytes: number;
  used_bytes: number;
  is_online: boolean;
  is_out_of_date: boolean;
  last_seen_at: string;
}

export interface VeeamRepositoryMetric {
  time: string;
  capacity_bytes: number;
  free_bytes: number;
  used_bytes: number;
}

export interface VeeamJob {
  id: string;
  veeam_id: string;
  name: string;
  job_type: string;
  workload: string;
  description: string;
  status: string;
  last_result: string;
  last_run: string | null;
  next_run: string | null;
  next_run_policy: string;
  repository_name: string;
  /** Veeam's count of what the job includes: a resource pool is one. */
  objects_count: number;
  /** The guests the last finished run processed; null until one is counted. */
  guests_count: number | null;
  progress_percent: number;
  /** Veeam's own bottleneck analysis: Source/Target/Network/Proxy/NotDefined. */
  bottleneck: string;
  /** Pre-formatted by Veeam ("00:18:27"); there is no machine-readable form. */
  duration: string;
  processing_rate: string;
  processed_size: number;
  read_size: number;
  transferred_size: number;
  /** Null until an operator maps this job's Veeam platform to a cluster. */
  cluster_id: string | null;
  last_seen_at: string;
  /**
   * The job's live run, derived from its sessions — empty when none is in
   * flight.
   *
   * `status` is only as fresh as the last inventory pass (minutes), while a
   * run started from Nexara exists immediately, so this is what decides
   * whether to offer Stop. Without it the button that undoes the thing the
   * operator just did was missing for a whole interval.
   */
  running_session_id: string;
  running_session_state: string;
  /**
   * The job's most recent run as Veeam reports it, refreshed by the inventory
   * pass. Stale for a job started since that pass — prefer running_session_id
   * — but it is the only handle on the latest run of a job that is not
   * currently running. Empty when the job has never run.
   */
  last_session_id: string;
}

export interface VeeamSession {
  id: string;
  veeam_id: string;
  name: string;
  state: string;
  result: string;
  result_message: string;
  algorithm: string;
  bottleneck: string;
  duration: string;
  processing_rate: string;
  processed_size: number;
  read_size: number;
  transferred_size: number;
  progress_percent: number;
  creation_time: string;
  end_time: string | null;
  initiated_by: string;
  /**
   * True when Nexara STARTED this run. Provenance only — never a reason to
   * discount a failure, because a run Nexara started can fail for real.
   */
  nexara_initiated: boolean;
  /**
   * True when Nexara asked this run to stop.
   *
   * Veeam records a cancelled run as result "Failed" with is_canceled false
   * and an empty log, so this flag is the only thing that distinguishes an
   * operator's stop from a genuine failure — and only for stops made from
   * Nexara. One made from the Veeam console stays indistinguishable.
   */
  nexara_stopped: boolean;
  cluster_id: string | null;
  /** Veeam's id of the job the run belongs to; null for a run that names none. */
  job_veeam_id: string | null;
}

/**
 * One guest's outcome inside a run.
 *
 * The per-guest breakdown Veeam's console shows and its plain listings do not:
 * which guest in a job failed, and when.
 */
export interface VeeamTaskSession {
  id: string;
  name: string;
  /** The GUEST's own state and result, not the run's. */
  state: string;
  result: string;
  result_message: string;
  algorithm: string;
  duration: string;
  processed_size: number;
  transferred_size: number;
  creation_time: string | null;
  end_time: string | null;
  /**
   * The Nexara guest this task processed, when the name resolves to exactly
   * one. Null otherwise — a task session carries no uuid, so the link is
   * inherited from the backup object of the same name or not made at all.
   */
  cluster_id: string | null;
  vmid: number | null;
}

/** One line of a Veeam session log, read live from the server. */
export interface VeeamSessionLogRecord {
  id: number;
  /** None | Succeeded | Warning | Failed. */
  status: string;
  start_time: string | null;
  update_time: string | null;
  title: string;
  description: string;
}

export interface VeeamBackupObject {
  id: string;
  veeam_object_id: string;
  /** Veeam's objectId, which for Proxmox is the guest's smbios1 uuid. */
  smbios_uuid: string;
  name: string;
  object_type: string;
  restore_points_count: number;
  size_bytes: number;
  last_run_failed: boolean;
  cluster_id: string | null;
  last_seen_at: string;
}

/**
 * One Proxmox cluster as a Veeam server's inventory names it. Veeam's own
 * platformId cannot tell clusters apart (every Proxmox cluster on a server
 * shares it), so each one Veeam lists gets a row of its own, mapped to a Nexara
 * cluster. The mapping is load-bearing for authorization: until it exists,
 * that cluster's backups, jobs and runs are visible only to a holder of global
 * view:veeam.
 */
export interface VeeamCluster {
  id: string;
  /** Veeam's id for the cluster; "platform:<id>" for a placeholder. */
  veeam_ref: string;
  /**
   * The row carrying the mapping from before Nexara could tell Veeam's
   * clusters apart. It holds the backups no evidence has placed yet, and goes
   * once it holds none.
   */
  is_placeholder: boolean;
  /** The cluster's name in Veeam, its corosync name. */
  name: string;
  cluster_id: string | null;
  cluster_name: string;
  /** The cluster holding the most of its guests by VMID and name; a hint only. */
  suggested_cluster_id: string | null;
  suggested_cluster_name: string;
  suggestion_matches: number;
  /** Guests Veeam's inventory lists in it. */
  inventory_guests: number;
  /**
   * An operator marked this unmapped Veeam cluster as one this install does
   * not manage, so nobody is asked to map it. Never true on a mapped row or an
   * earlier mapping.
   */
  not_managed: boolean;
  /** Guests whose backups are placed on it. */
  object_count: number;
  last_seen_at: string;
}

/** A guest belonging to the Veeam deployment rather than to the workload. */
export interface VeeamInfrastructureGuest {
  id: string;
  veeam_ref: string;
  role: "worker" | "backup_server";
  name: string;
  /** The Proxmox node a worker was deployed to, or "This server". */
  host_name: string;
  is_disabled: boolean;
  /** Workers are powered off between runs; false is the healthy state. */
  is_online: boolean;
  cluster_id: string | null;
  cluster_name: string;
  vmid: number | null;
  guest_name: string;
  last_seen_at: string;
}

/**
 * A backup object whose Veeam cluster IS mapped to a cluster but which matches no
 * guest on it — a deleted VM, a template whose name was reused under a new
 * uuid, a host rebuilt in place. Restore points held for a machine that no
 * longer exists in the form that was backed up.
 */
export interface VeeamOrphanedObject {
  id: string;
  veeam_object_id: string;
  smbios_uuid: string;
  name: string;
  object_type: string;
  /** The Proxmox cluster as Veeam names it, the one its backups were placed in. */
  veeam_cluster_name: string;
  cluster_id: string | null;
  cluster_name: string;
  restore_points_count: number;
  restore_point_bytes: number;
  latest_restore_point: string | null;
  size_bytes: number;
  last_run_failed: boolean;
  last_seen_at: string;
}

/** One guest's Veeam protection, for the VM detail card. */
export interface VeeamGuestProtection {
  protected: boolean;
  latest_restore_point: string | null;
  malware_status: string;
  object_count: number;
  restore_point_count: number;
  restore_point_bytes: number;
  match_method: "smbios" | "name" | "manual" | "none";
  last_run_failed: boolean;
  restore_points: VeeamGuestRestorePoint[];
}

export interface VeeamGuestRestorePoint {
  id: string;
  veeam_id: string;
  name: string;
  point_type: string;
  malware_status: string;
  guest_os_family: string;
  creation_time: string;
  size_bytes: number;
  supports_flr: boolean;
  /** The guest's own name in Veeam, the same on every point. */
  object_name: string;
  /** The Veeam backup the point sits in; "" until that backup is listed. */
  backup_name: string;
  /** Where that backup is stored; "" when not known. */
  repository_name: string;
}

export interface VeeamRestorePoint {
  id: string;
  veeam_id: string;
  name: string;
  point_type: string;
  malware_status: string;
  guest_os_family: string;
  creation_time: string;
  size_bytes: number;
  supports_flr: boolean;
}
