import type { StaffPortalRestore } from "@/types/api";

/**
 * Whether the restore removed its container, or may have. Until staff resolve
 * it, whatever is on the VMID is not the customer's, and resolving it hands
 * them the container that is there.
 */
export function isLost(
  kind: "vm" | "container",
  restore: StaffPortalRestore | undefined,
): boolean {
  return (
    kind === "container" &&
    (restore?.outcome === "failed_gone" ||
      restore?.outcome === "failed_unknown")
  );
}
