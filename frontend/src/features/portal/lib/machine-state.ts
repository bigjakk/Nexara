import type { PortalMachine, PortalMachineDetail } from "@/types/api";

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

/** Why the machine can be looked at but not changed, or null when it can. */
export function readOnlyReason(
  machine: Pick<PortalMachineDetail, "available" | "state" | "suspended">,
): "suspended" | "review" | "unavailable" | null {
  if (machine.suspended) return "suspended";
  if (machine.state === "review") return "review";
  if (!machine.available) return "unavailable";
  return null;
}
