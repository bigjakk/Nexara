import type {
  PortalMachine,
  PortalBackup,
  PortalBackups,
  PortalOwnBackups,
  PortalMachineDetail,
  PortalMember,
  PortalRestore,
  PortalSnapshot,
  PortalSnapshots,
} from "@/types/api";

export const USAGE = {
  cpu: 0.25,
  memory_used: 1_073_741_824,
  memory_total: 4_294_967_296,
  disk_read_bps: 0,
  disk_write_bps: 2048,
  net_in_bps: 1024,
  net_out_bps: 512,
};

export const ALL_CONTROLS = [
  "control.start",
  "control.stop",
  "control.restart",
  "control.console",
];

export const machine = (over: Partial<PortalMachine> = {}): PortalMachine => ({
  id: "m1",
  name: "linux01",
  kind: "vm",
  state: "running",
  available: true,
  is_owner: true,
  permissions: ALL_CONTROLS,
  usage: USAGE,
  ...over,
});

export const detail = (
  over: Partial<PortalMachineDetail> = {},
): PortalMachineDetail => ({
  ...machine(),
  suspended: false,
  snapshot_limit: 3,
  memory_snapshots: false,
  restore: null,
  cpu_count: 2,
  memory_bytes: 4_294_967_296,
  disk_bytes: 34_359_738_368,
  uptime_seconds: 3600,
  os: "l26",
  history: [
    { t: "2026-12-15T10:00:00Z", cpu: 0.1, memory_used: 1 },
    { t: "2026-12-15T10:01:00Z", cpu: 0.3, memory_used: 2 },
  ],
  ...over,
});

export const ALL_PERMISSIONS = [
  ...ALL_CONTROLS,
  "snapshot.read",
  "snapshot.create",
  "snapshot.rollback",
  "snapshot.delete",
  "backup.read",
  "backup.create",
  "backup.restore",
  "backup.delete",
  "settings.password",
  "user.read",
  "user.create",
  "user.update",
  "user.delete",
  "activity.read",
];

export const snapshot = (
  over: Partial<PortalSnapshot> = {},
): PortalSnapshot => ({
  name: "portal-20261216-0412",
  description: "before the upgrade",
  created_at: "2026-12-16T04:12:00Z",
  memory: false,
  source: "portal",
  taken_by: "you",
  pending: false,
  can_delete: true,
  can_rollback: true,
  ...over,
});

export const snapshots = (
  items: PortalSnapshot[] = [snapshot()],
  over: Partial<PortalSnapshots> = {},
): PortalSnapshots => ({
  supported: true,
  limit: 3,
  used: items.filter((s) => s.source === "portal").length,
  memory_allowed: false,
  items,
  ...over,
});

export const member = (over: Partial<PortalMember> = {}): PortalMember => ({
  id: "u2",
  email: "alice@example.com",
  is_owner: false,
  is_you: false,
  status: "active",
  permissions: ["control.start", "snapshot.read", "snapshot.create"],
  can_manage: true,
  ...over,
});

export const backup = (over: Partial<PortalBackup> = {}): PortalBackup => ({
  id: "b1",
  time: "2026-12-15T02:00:00Z",
  size: 2_147_483_648,
  status: "available",
  ...over,
});

export const backups = (
  items: PortalBackup[] = [backup()],
  over: Partial<PortalBackups> = {},
): PortalBackups => ({
  backups: items,
  checking_count: 0,
  restores_left_today: 2,
  restore: null,
  ...over,
});

/** The listing's own_backups: available, none made yet, three kept, nothing running. */
export const ownBackups = (
  over: Partial<PortalOwnBackups> = {},
): PortalOwnBackups => ({
  available: true,
  count: 0,
  limit: 3,
  left_today: 3,
  running: null,
  held: false,
  last_failure: null,
  ...over,
});

export const restore = (over: Partial<PortalRestore> = {}): PortalRestore => ({
  state: "running",
  started_at: new Date().toISOString(),
  backup_time: "2026-12-15T02:00:00Z",
  outcome: "",
  attention: false,
  provider_told: true,
  ...over,
});
