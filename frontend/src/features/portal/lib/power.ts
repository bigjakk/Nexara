import type { PortalMachineDetail } from "@/types/api";

export type PowerAction =
  "start" | "startFresh" | "shutdown" | "forceOff" | "restart" | "reset";

interface PowerDef {
  action: PowerAction;
  /** The portal permission that allows it. */
  permission: string;
  /** The route's last segment. */
  route: "start" | "stop" | "restart";
  body?: { fresh: boolean } | { force: boolean } | { hard: boolean };
  confirm: boolean;
  showWhen: (state: string, kind: "vm" | "container") => boolean;
}

const on = (s: string) => s === "running";

export const POWER_ACTIONS: readonly PowerDef[] = [
  {
    action: "start",
    permission: "control.start",
    route: "start",
    confirm: false,
    // Start also resumes a paused VM.
    showWhen: (s) => s === "stopped" || s === "paused" || s === "suspended",
  },
  {
    action: "startFresh",
    permission: "control.start",
    route: "start",
    body: { fresh: true },
    confirm: true,
    // Boots a suspended container afresh, losing the state it was suspended
    // in, for when its resume fails.
    showWhen: (s, k) => s === "suspended" && k === "container",
  },
  {
    action: "shutdown",
    permission: "control.stop",
    route: "stop",
    body: { force: false },
    confirm: true,
    showWhen: on,
  },
  {
    action: "forceOff",
    permission: "control.stop",
    route: "stop",
    body: { force: true },
    confirm: true,
    // A suspended container is already off: its checkpoint is on disk.
    showWhen: (s, k) =>
      on(s) || ((s === "paused" || s === "suspended") && k === "vm"),
  },
  {
    action: "restart",
    permission: "control.restart",
    route: "restart",
    body: { hard: false },
    confirm: true,
    showWhen: on,
  },
  {
    action: "reset",
    permission: "control.restart",
    route: "restart",
    body: { hard: true },
    confirm: true,
    // Reset is a VM's only.
    showWhen: (s, k) => on(s) && k === "vm",
  },
];

export function powerDef(action: PowerAction): PowerDef {
  const def = POWER_ACTIONS.find((d) => d.action === action);
  if (def === undefined) throw new Error(`unknown power action ${action}`);
  return def;
}

/** The actions this person holds and this state offers; none while read-only. */
export function offeredActions(
  machine: Pick<PortalMachineDetail, "state" | "kind" | "permissions">,
  readOnly: boolean,
): PowerDef[] {
  if (readOnly) return [];
  return POWER_ACTIONS.filter(
    (d) =>
      machine.permissions.includes(d.permission) &&
      d.showWhen(machine.state, machine.kind),
  );
}

/** What the machine's own numbers must show before a request counts as done. */
export interface Before {
  state: string;
  uptime: number | undefined;
}

/**
 * Whether the machine has done what was asked. A restart keeps the state
 * "running", so it counts once the uptime went back or the machine was seen
 * down and came up again.
 */
export function isSettled(
  action: PowerAction,
  before: Before,
  now: Pick<PortalMachineDetail, "state"> & { uptime_seconds?: number },
  sawDown: boolean,
): boolean {
  switch (action) {
    case "start":
    case "startFresh":
      return now.state === "running";
    case "shutdown":
    case "forceOff":
      return now.state === "stopped";
    case "reset":
      // A VM reset keeps the process, its uptime and its status: nothing to
      // watch, so it counts as done on the 202.
      return true;
    case "restart":
      if (now.state !== "running") return false;
      if (sawDown) return true;
      return (
        before.uptime !== undefined &&
        now.uptime_seconds !== undefined &&
        now.uptime_seconds < before.uptime
      );
  }
}

/** How long a request is waited for, and how often the machine is read meanwhile. */
export const POWER_WAIT_MS = 2 * 60 * 1000;
export const POWER_POLL_MS = 2_000;
