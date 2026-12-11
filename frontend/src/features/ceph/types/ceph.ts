import type { CephHealthCheckItem } from "@/types/api";

export type { CephHealthCheckItem };

export interface CephStatus {
  health: CephHealth;
  pgmap: CephPGMap;
  osdmap: CephOSDMap;
  monmap: CephMonMap;
  /** Monitors in quorum, by name. */
  quorum_names: string[];
  /** The active manager and the standbys; absent with no manager. */
  mgrmap?: CephMgrMap;
  /** Each metadata server that holds a rank; absent with no file system. */
  fsmap?: CephFSMap;
}

export interface CephMgrMap {
  active_name: string;
  standbys: string[];
}

export interface CephFSMap {
  by_rank: { name: string; rank: number; status: string }[];
}

/** One monitor, manager or metadata server of Ceph's metadata. */
export interface CephMetaDaemon {
  /** `name@host`, Proxmox's key. */
  id: string;
  name: string;
  host: string;
  addr?: string;
  ceph_version?: string;
  ceph_version_short?: string;
  service: boolean;
}

export interface CephMetaOSD {
  id: number;
  host?: string;
  ceph_version?: string;
  ceph_version_short?: string;
  objectstore?: string;
}

/** The Ceph version installed on one node. */
export interface CephMetaNode {
  name: string;
  version?: string;
  parts: string[];
  buildcommit?: string;
}

/** GET /ceph/metadata: Proxmox's Services panel data. */
export interface CephMetadata {
  mon: CephMetaDaemon[];
  mgr: CephMetaDaemon[];
  mds: CephMetaDaemon[];
  osd: CephMetaOSD[];
  nodes: CephMetaNode[];
}

export interface CephHealth {
  status: string;
  /** Per-issue detail explaining the status (empty when healthy). */
  checks: CephHealthCheckItem[];
  /** Ceph's health mutes; a muted check is in checks too, marked. */
  mutes?: CephHealthMute[];
}

/** One of Ceph's health mutes (ceph health mute). */
export interface CephHealthMute {
  code: string;
  summary?: string;
  /** When the mute ends; absent for none. */
  ttl?: string;
  /** Kept when the check gets worse. */
  sticky: boolean;
}

export interface CephPGMap {
  bytes_used: number;
  bytes_avail: number;
  bytes_total: number;
  read_bytes_sec: number;
  write_bytes_sec: number;
  read_op_per_sec: number;
  write_op_per_sec: number;
  num_pgs: number;
  /** Each PG state Ceph reports ("active+clean") with how many PGs are in it. */
  pgs_by_state?: CephPGStateCount[];
  /** The objects to recover, out of every copy (unfound: every object), and the
   *  recovery rates; each absent while Ceph reports none. */
  degraded_objects?: number;
  degraded_total?: number;
  misplaced_objects?: number;
  misplaced_total?: number;
  unfound_objects?: number;
  unfound_total?: number;
  recovering_bytes_per_sec?: number;
  recovering_objects_per_sec?: number;
}

export interface CephPGStateCount {
  state_name: string;
  count: number;
}

export interface CephOSDMap {
  num_osds: number;
  num_up_osds: number;
  num_in_osds: number;
  full: boolean;
  nearfull: boolean;
}

export interface CephMonMap {
  num_mons: number;
}

export interface CephOSD {
  id: number;
  name: string;
  host: string;
  up: number;
  in: number;
  status: string;
  crush_weight: number;
  /** The rest of Proxmox's OSD tree, each absent when Proxmox has none. */
  device_class?: string;
  /** "bluestore" or "filestore". */
  osdtype?: string;
  blfsdev?: string;
  dbdev?: string;
  waldev?: string;
  reweight?: number;
  pgs?: number;
  /** Bytes. */
  total_space?: number;
  bytes_used?: number;
  /** 0–100. */
  percent_used?: number;
  apply_latency_ms?: number;
  commit_latency_ms?: number;
  ceph_version?: string;
  /** "19.2.3". */
  ceph_version_short?: string;
  /** The Ceph version installed on the OSD's host. */
  host_version?: string;
}

/** OSD lifecycle actions. `in`/`out` are CRUSH membership changes applied
 *  immediately; `start`/`stop`/`restart` control the daemon and return a task. */
export type CephOSDAction = "in" | "out" | "start" | "stop" | "restart";

export interface CephPoolConstraint {
  pool_name: string;
  size: number;
  min_size: number;
}

export type CephPreflightSeverity = "ok" | "warning" | "critical";

/** Advisory redundancy assessment for an OSD action. Never blocks the action —
 *  it shows what the action costs so the operator can decide. */
export interface CephOSDPreflight {
  osd_id: number;
  action: CephOSDAction;
  disruptive: boolean;
  severity: CephPreflightSeverity;
  osds_total: number;
  osds_serving: number;
  osds_serving_after: number;
  hosts_serving: number;
  hosts_serving_after: number;
  max_pool_size: number;
  max_pool_min_size: number;
  pools: CephPoolConstraint[];
  warnings: string[];
  /** Ceph's own verdict on stopping the OSD; present for stop and restart. */
  ceph_safety?: CephSafetyReport;
}

/** What asking Ceph "is it safe to stop this OSD" came to. */
export interface CephSafetyReport {
  /** False when no question was put: the OSD is already down. */
  asked: boolean;
  safe: boolean;
  /** Ceph's text, the reason an action is not safe. */
  status?: string;
  /** Set when Ceph could not be asked. */
  error?: string;
}

export interface CephOSDActionResponse {
  status: string;
  osd: string;
  action: CephOSDAction;
  node?: string;
  /** Present only for daemon actions, which Proxmox runs as a task. */
  upid?: string;
}

export interface CephPool {
  pool_name: string;
  pool: number;
  size: number;
  min_size: number;
  pg_num: number;
  pg_autoscale_mode: string;
  /** The rule's id; crush_rule_name is its name. */
  crush_rule: number;
  bytes_used: number;
  percent_used: number;
  /** "replicated", "erasure" or "unknown". */
  type?: string;
  crush_rule_name?: string;
  pg_num_min?: number;
  /** The autoscaler's optimal PG count. */
  pg_num_final?: number;
  /** Bytes. */
  target_size?: number;
  target_size_ratio?: number;
  /** Ceph's applications on the pool, `{"rbd": {}}`. */
  application_metadata?: Record<string, unknown>;
}

/** One pool's settings, as its status read has them (Proxmox's Edit window). */
export interface CephPoolStatus {
  name: string;
  id: number;
  size: number;
  min_size: number;
  pg_num: number;
  pg_num_min?: number;
  pgp_num: number;
  crush_rule_name?: string;
  pg_autoscale_mode?: string;
  /** Bytes. */
  target_size?: number;
  target_size_ratio?: number;
}

/** A pool edit: only the keys to change. */
export interface UpdatePoolRequest {
  size?: number;
  min_size?: number;
  pg_num?: number;
  pg_num_min?: number;
  pg_autoscale_mode?: string;
  crush_rule_name?: string;
  /** Bytes, or with a K/M/G/T unit; "0" clears it. */
  target_size?: string;
  /** 0 clears it. */
  target_size_ratio?: number;
}

export interface CephMon {
  name: string;
  addr: string;
  host: string;
  rank: number;
  quorum: boolean;
  /** "running" (in the quorum), "stopped" or "unknown". */
  state?: string;
  ceph_version?: string;
  ceph_version_short?: string;
  /** Its systemd unit is enabled on the host. */
  service: boolean;
  /** Its data directory exists on the host. */
  direxists: boolean;
}

/** The Ceph daemons a service action addresses one at a time; the route's segment. */
export type CephServiceKind = "monitors" | "managers" | "mds";

export type CephServiceAction = "start" | "stop" | "restart" | "destroy";

export interface CephServiceActionResponse {
  status: string;
  /** "mon.pve-01". */
  service: string;
  action: CephServiceAction | "create";
  node?: string;
  upid?: string;
}

export interface CephMgr {
  name: string;
  addr: string;
  host: string;
  /** "active" or "standby"; "stopped" or "unknown" when Ceph does not see it. */
  state?: string;
  ceph_version?: string;
  ceph_version_short?: string;
  service: boolean;
  direxists: boolean;
}

export interface CephMDS extends CephMgr {
  /** -1 for a standby; absent for a daemon Ceph does not see. */
  rank?: number;
  standby_replay: boolean;
  /** The file system it serves; absent for a standby. */
  fs_name?: string;
}

export interface CephFS {
  name: string;
  metadata_pool: string;
  /** The first data pool; data_pools has them all (Proxmox VE 9.2+). */
  data_pool: string;
  metadata_pool_id?: number;
  data_pools?: string[];
  data_pool_ids?: number[];
}

/** The answer to a CephFS create or destroy: a dispatched Proxmox task. */
export interface CephFSActionResponse {
  status: string;
  name: string;
  node: string;
  upid: string;
}

export interface CephCrushRule {
  name: string;
}

/**
 * Returned by pool create and delete. Proxmox runs both in a background worker,
 * so the response only means the task was dispatched — the pool does not exist
 * (or still exists) at the moment it arrives. `upid` is the handle on the real
 * outcome, and the task shows up in the activity feed.
 */
export interface CephPoolActionResponse {
  status: string;
  name: string;
  node: string;
  upid: string;
}

export interface CreatePoolRequest {
  name: string;
  size: number;
  min_size?: number;
  pg_num: number;
  application?: string;
  crush_rule_name?: string;
  pg_autoscale_mode?: string;
  /** Also add an RBD storage of the pool's name. */
  add_storages?: boolean;
  pg_num_min?: number;
  /** Bytes, or with a K/M/G/T unit. */
  target_size?: string;
  target_size_ratio?: number;
}

/** The cluster's default pool size and min. size; null where none is set. */
export interface CephPoolDefaults {
  size: number | null;
  min_size: number | null;
}

export interface CephClusterMetric {
  time: string;
  cluster_id: string;
  health_status: string;
  osds_total: number;
  osds_up: number;
  osds_in: number;
  pgs_total: number;
  bytes_used: number;
  bytes_avail: number;
  bytes_total: number;
  read_ops_sec: number;
  write_ops_sec: number;
  read_bytes_sec: number;
  write_bytes_sec: number;
}

/** One entry of Proxmox's global OSD flag list. */
export interface CephFlag {
  name: string;
  description: string;
  value: boolean;
}

export interface CephFlagsResponse {
  flags: CephFlag[];
  /** Present only for a caller who may view rolling updates. */
  rolling_update_running?: boolean;
}

/** GET .../osds/:id/metadata, as Proxmox's OSD details window reads it. */
export interface CephOSDDetails {
  osd: {
    hostname: string;
    id: number;
    mem_usage: number;
    osd_data: string;
    osd_objectstore: string;
    /** Absent while the OSD's unit is down. */
    pid?: number;
    version: string;
    front_addr: string;
    back_addr: string;
    hb_front_addr: string;
    hb_back_addr: string;
    /** Only Proxmox 9.1.18 and later says. */
    encrypted?: boolean;
  };
  devices: CephOSDDevice[];
}

export type CephOSDDeviceType = "block" | "db" | "wal";

export interface CephOSDDevice {
  device: CephOSDDeviceType;
  dev_node: string;
  physical_device: string;
  size: number;
  support_discard: boolean;
  type: string;
}

/** GET .../osds/:id/lv-info: the logical volume behind one device. */
export interface CephOSDLVInfo {
  creation_time: string;
  lv_name: string;
  lv_path: string;
  lv_size: number;
  lv_uuid: string;
  vg_name: string;
}

/** One option of Ceph's configuration database (`ceph config dump`). */
export interface CephConfigEntry {
  section: string;
  name: string;
  /** Empty when masked: a credential's value never leaves the server. */
  value: string;
  level?: string;
  can_update_at_runtime: boolean;
  /** A placement such as `host:pve-01` or `class:ssd`; absent for none. */
  mask?: string;
  /** The value was hidden (empty) or had a URL's credentials removed. */
  masked: boolean;
}

/** ceph.conf or the CRUSH map as text, credentials already masked. */
export interface CephConfigText {
  text: string;
}

/** One page of a node's Ceph cluster log (/var/log/ceph/ceph.log). */
export interface CephLogResponse {
  node: string;
  lines: { n: number; t: string }[];
  total: number;
}
