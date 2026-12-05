import type { VMResponse } from "@/types/api";

/** A VM bus a disk can be reassigned onto, with its highest index (qemu-server's drive limits). */
export const REASSIGN_VM_BUSES = [
  { bus: "scsi", max: 30 },
  { bus: "sata", max: 5 },
  { bus: "virtio", max: 15 },
  { bus: "ide", max: 3 },
  { bus: "unused", max: 255 },
] as const;

/** A container key family a volume can be reassigned onto (mpN, unusedN: 0 to 255). */
export const REASSIGN_CT_TYPES = [
  { bus: "mp", max: 255 },
  { bus: "unused", max: 255 },
] as const;

/** The lowest index of `bus` the target's config does not use, or null when every slot is taken. */
export function freeIndex(
  config: Record<string, unknown> | undefined,
  bus: string,
  max: number,
): number | null {
  for (let i = 0; i <= max; i++) {
    if (!config || !(`${bus}${String(i)}` in config)) return i;
  }
  return null;
}

/** Proxmox's target filter (GuestDiskReassign.js): same kind, same node, not the guest itself, no template. */
export function reassignTargets(
  guests: readonly VMResponse[] | undefined,
  self: { id: string; nodeId: string },
  type: "qemu" | "lxc",
): VMResponse[] {
  return (guests ?? [])
    .filter(
      (g) =>
        g.type === type &&
        g.node_id === self.nodeId &&
        g.id !== self.id &&
        !g.template,
    )
    .sort((a, b) => a.vmid - b.vmid);
}
