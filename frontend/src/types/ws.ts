// Client -> Server message types
export type WsClientMessageType = "subscribe" | "unsubscribe" | "ping";

// Server -> Client message types
export type WsServerMessageType =
  | "welcome"
  | "subscribed"
  | "data"
  | "error"
  | "pong";

/** Message sent from the client to the WebSocket server. */
export interface WsOutgoingMessage {
  type: WsClientMessageType;
  channels?: string[];
}

/** Message received from the WebSocket server. */
export interface WsIncomingMessage {
  type: WsServerMessageType;
  channel?: string;
  message?: string;
  payload?: unknown;
}

// --- Metric payload types (mirrors internal/collector/publisher.go) ---

export interface NodeMetricSnapshot {
  node_id: string;
  cpu_usage: number;
  mem_used: number;
  mem_total: number;
  disk_read: number;
  disk_write: number;
  net_in: number;
  net_out: number;
  /** Bytes-per-second rates derived server-side from the prior cycle. */
  disk_read_bps: number;
  disk_write_bps: number;
  net_in_bps: number;
  net_out_bps: number;
}

export interface VmMetricSnapshot {
  vm_id: string;
  cpu_usage: number;
  mem_used: number;
  mem_total: number;
  disk_read: number;
  disk_write: number;
  net_in: number;
  net_out: number;
  /** Bytes-per-second rates derived server-side from the prior cycle. */
  disk_read_bps: number;
  disk_write_bps: number;
  net_in_bps: number;
  net_out_bps: number;
}

export interface ClusterMetricSummary {
  cluster_id: string;
  collected_at: string;
  node_count: number;
  vm_count: number;
  nodes: NodeMetricSnapshot[];
  vms: VmMetricSnapshot[];
}

// --- Frontend-only metric types ---

export type WsConnectionState =
  | "disconnected"
  | "connecting"
  | "connected"
  | "reconnecting";

/** A single aggregated data point for time-series charts. */
export interface MetricDataPoint {
  timestamp: number;
  cpuPercent: number;
  memPercent: number;
  diskReadBps: number;
  diskWriteBps: number;
  netInBps: number;
  netOutBps: number;
}

/**
 * A point of a chart series: a live tick, or a sample from stored history.
 * History is null where nothing was measured — no sample was taken, or a
 * counter fell or went unreported — so a chart breaks its line there instead
 * of plotting a zero that would read as a stall.
 */
export interface MetricSeriesPoint {
  timestamp: number;
  cpuPercent: number | null;
  memPercent: number | null;
  diskReadBps: number | null;
  diskWriteBps: number | null;
  netInBps: number | null;
  netOutBps: number | null;
}

/** Per-VM live metric snapshot (CPU/mem percent + disk/net rates). */
export interface VmLiveMetric {
  /** When the collector took the sample (ms), as stamped on stored history. */
  collectedAt: number;
  cpuPercent: number;
  memPercent: number;
  diskReadBps: number;
  diskWriteBps: number;
  netInBps: number;
  netOutBps: number;
}

/** Aggregated live metrics for a single cluster. */
export interface AggregatedMetrics {
  cpuPercent: number;
  memPercent: number;
  memUsed: number;
  memTotal: number;
  diskReadBps: number;
  diskWriteBps: number;
  netInBps: number;
  netOutBps: number;
  nodeCount: number;
  vmCount: number;
  history: MetricDataPoint[];
  topConsumers: TopConsumer[];
  /** Live metrics for ALL VMs in the cluster, keyed by VM UUID. */
  vmMetrics: Map<string, VmLiveMetric>;
  /** Live metrics for ALL nodes in the cluster, keyed by node UUID. */
  nodeMetrics: Map<string, VmLiveMetric>;
}

/** A VM ranked by resource consumption. */
export interface TopConsumer {
  vmId: string;
  cpuPercent: number;
  memPercent: number;
  memUsed: number;
  memTotal: number;
}

// --- Event-driven invalidation types ---

export type EventKind =
  | "task_created"
  | "task_update"
  | "audit_entry"
  | "vm_state_change"
  | "inventory_change"
  | "migration_update"
  | "drs_action"
  | "pbs_change"
  | "ups_change"
  | "cve_scan"
  | "alert_fired"
  | "alert_state_change"
  | "rolling_update"
  | "ha_change"
  | "pool_change"
  | "replication_change"
  | "acme_change"
  | "snapshot_change"
  | "access_change"
  | "schedule_change"
  | "report_generated"
  | "apt_repo_change"
  | "vm_import"
  | "veeam_change"
  | "backup_archive_change";

/** Event pushed from the backend through the WS pipeline. */
export interface NexaraEvent {
  kind: EventKind;
  cluster_id?: string;
  resource_type?: string;
  resource_id?: string;
  action?: string;
  /**
   * Non-OK completion reason set by the backend when an action with a
   * background lifecycle (e.g. a Proxmox task) exits with a failure
   * status. Present iff the action failed. See `ClusterEventWithError`
   * in `internal/events/publisher.go`. Desktop currently only uses this
   * field via optional chaining in event consumers — the main effect is
   * that TypeScript is happy when handlers inspect `event.error`.
   */
  error?: string;
  timestamp: string;
}
