import type { PortalMachine, PortalMachineDetail } from "@/types/api";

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
