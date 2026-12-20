export type DRSMode = "disabled" | "advisory" | "automatic";

export type RuleType = "affinity" | "anti-affinity" | "pin" | "avoid";

export interface DRSWeights {
  cpu: number;
  memory: number;
}

export interface NativeCRSStatus {
  ha: string;
  auto_rebalance: boolean;
  threshold: number;
  hold_duration: number;
  margin: number;
  method: string;
  rebalance_on_start: boolean;
}

export interface DRSConfig {
  id: string;
  cluster_id: string;
  mode: DRSMode;
  enabled: boolean;
  weights: DRSWeights;
  imbalance_threshold: number;
  eval_interval_seconds: number;
  include_containers: boolean;
  /**
   * Pin the guests Veeam owns — worker appliances and, where it runs on the
   * cluster it protects, the VBR server — so DRS never migrates them. Defaults
   * to true.
   */
  exclude_veeam_workers: boolean;
  /** Minutes after a node boots during which DRS plans no move onto or off it. 0 = off. */
  boot_holdoff_minutes: number;
  created_at: string;
  updated_at: string;
  /** Proxmox native CRS state (PVE 9.2+); present when the cluster has CRS configured. */
  native_crs?: NativeCRSStatus;
}

export interface DRSConfigRequest {
  mode: DRSMode;
  weights: DRSWeights;
  imbalance_threshold: number;
  eval_interval_seconds: number;
  include_containers: boolean;
  exclude_veeam_workers: boolean;
  boot_holdoff_minutes: number;
}

export type RuleSource = "manual" | "ha";

export interface DRSRule {
  id: string;
  cluster_id: string;
  rule_type: RuleType;
  vm_ids: number[] | null;
  node_names: string[] | null;
  enabled: boolean;
  /** A Proxmox HA rule Proxmox finds infeasible: on, but left out of scheduling. */
  has_errors?: boolean;
  source: RuleSource;
  ha_rule_name?: string;
  created_at: string;
  updated_at: string;
}

export interface CreateRuleRequest {
  rule_type: RuleType;
  vm_ids: number[];
  node_names: string[];
  enabled: boolean;
}

export interface CreateHARuleRequest {
  rule_name: string;
  rule_type: RuleType;
  vm_ids: number[];
  node_names: string[];
  enabled: boolean;
}

export interface DRSRecommendation {
  vmid: number;
  vm_type: string;
  from: string;
  to: string;
  reason: string;
  improvement: number;
}

export interface NodeScore {
  node: string;
  score: number;
  cpu_load: number;
  mem_load: number;
}

/** A node DRS left out of planning because it booted less than the hold-off ago. */
export interface HeldNode {
  node: string;
  uptime_seconds: number;
  holdoff_seconds: number;
}

/** A node older than a guest's identity needs, which DRS moves no such guest to. */
export interface IdentityRefusedNode {
  node: string;
  version: string;
  required_version: string;
}

export interface EvaluateResponse {
  recommendations: DRSRecommendation[];
  count: number;
  node_scores: NodeScore[] | null;
  imbalance: number;
  threshold: number;
  held_nodes?: HeldNode[];
  /** Running VMs DRS left where they are because they have local disks. */
  local_disk_vmids?: number[];
  /** Guests automatic mode left where they are: their HA resource has Auto-Rebalance off. */
  auto_rebalance_off_vmids?: number[];
  /** Nodes no guest moves onto from a node at 9.2.33 or later. */
  identity_refused_nodes?: IdentityRefusedNode[];
  /** True when DRS automatic migrations were suppressed by Proxmox native CRS. */
  blocked?: boolean;
  block_reason?: string;
  /**
   * True when automatic mode queued an evaluation for the scheduler leader,
   * which owns the only executor. The leader re-plans against live state on
   * its next pass, so `recommendations` is the plan as of this response, not
   * a committed work list.
   */
  queued?: boolean;
}

export interface DRSHistoryEntry {
  id: string;
  cluster_id: string;
  source_node: string;
  target_node: string;
  vm_id: number;
  vm_type: string;
  reason: string;
  score_before: number;
  score_after: number;
  status: string;
  executed_at: string | null;
  created_at: string;
}
