import type {
  PortalMachine,
  PortalMachineDetail,
  PortalRestore,
  PortalRestoreState,
} from "@/types/api";

export type StateTone = "healthy" | "secondary" | "warning" | "outline";

/** The key under `state.` and the badge for a machine's state. */
export function stateOf(
  machine: Pick<PortalMachine, "state"> & { suspended?: boolean },
): { key: string; tone: StateTone } {
  if (machine.suspended === true) {
    return { key: "providerSuspended", tone: "warning" };
  }
  switch (machine.state) {
    case "running":
      return { key: "running", tone: "healthy" };
    case "stopped":
      return { key: "stopped", tone: "secondary" };
    case "paused":
    case "suspended":
      return { key: machine.state, tone: "outline" };
    case "unavailable":
      return { key: "unavailable", tone: "warning" };
    case "review":
      return { key: "review", tone: "warning" };
    default:
      return { key: "unknown", tone: "outline" };
  }
}

const OPEN_RESTORE: readonly PortalRestoreState[] = [
  "checking",
  "dispatching",
  "running",
  "finalizing",
];

/** Whether a restore is still under way (done and failed have ended). */
export function restoreIsOpen(restore: PortalRestore | null | undefined) {
  return restore != null && OPEN_RESTORE.includes(restore.state);
}

/** Staff hold the machine after a restore: power, rollback and restores wait (the console does not). */
export function heldForProvider(restore: PortalRestore | null | undefined) {
  return restore?.attention === true;
}

/** Why the machine can be looked at but not changed, or null when it can. */
export function readOnlyReason(
  machine: Pick<PortalMachineDetail, "available" | "state" | "suspended"> & {
    restore?: PortalRestore | null;
  },
): "suspended" | "restoring" | "review" | "unavailable" | null {
  if (machine.suspended) return "suspended";
  if (restoreIsOpen(machine.restore)) return "restoring";
  if (machine.state === "review") return "review";
  if (!machine.available) return "unavailable";
  return null;
}
