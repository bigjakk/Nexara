export type MigrationStatus =
  "pending" | "checking" | "migrating" | "completed" | "failed" | "cancelled";

export type MigrationType = "intra-cluster" | "cross-cluster";

export type MigrationMode = "live" | "storage" | "both";

export type VMType = "qemu" | "lxc";

export type CheckSeverity = "pass" | "warn" | "fail";

export interface CheckResult {
  name: string;
  severity: CheckSeverity;
  message: string;
}

export interface PreFlightReport {
  checks: CheckResult[];
  passed: boolean;
}

export interface MigrationJob {
  id: string;
  source_cluster_id: string;
  target_cluster_id: string;
  source_node: string;
  target_node: string;
  vmid: number;
  vm_type: VMType;
  migration_type: MigrationType;
  migration_mode: MigrationMode;
  storage_map: Record<string, string>;
  network_map: Record<string, string>;
  online: boolean;
  bwlimit_kib: number;
  delete_source: boolean;
  target_vmid: number;
  target_storage: string;
  /** Target image format for storage moves; "" lets the storage decide. */
  disk_format: string;
  status: MigrationStatus;
  upid: string;
  progress: number;
  check_results: PreFlightReport | null;
  error_message: string;
  started_at: string | null;
  completed_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface CreateMigrationRequest {
  source_cluster_id: string;
  target_cluster_id: string;
  source_node: string;
  target_node: string;
  vmid: number;
  vm_type: VMType;
  migration_type: MigrationType;
  migration_mode: MigrationMode;
  storage_map: Record<string, string>;
  network_map: Record<string, string>;
  online: boolean;
  bwlimit_kib: number;
  delete_source: boolean;
  target_vmid: number;
  target_storage: string;
  /** Target image format for storage moves; "" lets the storage decide. */
  disk_format: string;
  /** A container's restart migration: seconds Proxmox waits for it to shut down; 0 leaves Proxmox's 180. */
  restart_timeout?: number;
  /** Within a cluster only; sent only when both nodes' Proxmox has it. */
  skip_config_check?: boolean;
  /** A running VM's conntrack state, within a cluster; sent only when both nodes report support. */
  with_conntrack_state?: boolean;
}

/** A volume of the guest on storage that is not shared. */
export interface MigrateLocalDisk {
  volid: string;
  cdrom: boolean;
  unused: boolean;
  /** A suspended state's volume: its target storage needs vm-state content. */
  vmstate?: boolean;
}

/** Why Proxmox refuses one node as the guest's target, as it reports it. */
export interface MigrateNodeRefusal {
  unavailable_storages?: string[];
  unavailable_resources?: string[];
  blocking_ha_resources?: { sid: string; cause: string }[];
  /** Proxmox VE 9.3: the node's version would drop the guest's identity. */
  guest_identity_unsupported?: { version: string; required_version: string };
}

/** What a migration of the guest would meet, from Proxmox's migration preconditions. */
export interface MigratePreconditions {
  running: boolean;
  /** The source node can carry a running VM's conntrack state. */
  has_dbus_vmstate?: boolean;
  local_disks: MigrateLocalDisk[];
  /** A migration now copies local disks of the running VM (with-local-disks). */
  moves_local_disks: boolean;
  not_allowed_nodes: Record<string, MigrateNodeRefusal>;
  /** A VM's allowed_nodes (null for a container): what Proxmox offers a stopped VM. */
  allowed_nodes?: string[] | null;
}
