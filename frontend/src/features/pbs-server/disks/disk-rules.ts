import type { PBSDisk, PBSPartition } from "./pbs-disks-queries";

/** A disk or partition row of the Disks tree. */
export interface DiskRow {
  /** The kernel's name, "sda" or "sda1": what initgpt and wipedisk take. */
  name: string;
  /** "/dev/sda"; the name when PBS gave none. */
  devpath: string;
  /** Set on a partition: the disk it belongs to. */
  parent: string | null;
  disk: PBSDisk;
  partition: PBSPartition | null;
}

/** Each disk, then its partitions, as PBS's tree (widget-toolkit DiskList.js onLoad). */
export function diskRows(disks: readonly PBSDisk[]): DiskRow[] {
  return disks.flatMap((disk) => [
    {
      name: disk.name,
      devpath: disk.devpath ?? disk.name,
      parent: null,
      disk,
      partition: null,
    },
    ...(disk.partitions ?? []).map((partition) => ({
      name: partition.name,
      devpath: partition.devpath ?? partition.name,
      parent: disk.devpath ?? disk.name,
      disk,
      partition,
    })),
  ]);
}

/** PBS offers Initialize Disk with GPT only for a whole disk it finds unused. */
export function canInitGpt(row: DiskRow): boolean {
  return row.partition === null && row.disk.used === "unused";
}

/**
 * Whether wiping the row would destroy something: the server's own rule for the
 * second permission (handlers.pbsDiskUnused). A disk is free only when unused
 * with no partitions, a partition when PBS finds nothing on it and it is not
 * mounted.
 */
export function wipeIsInUse(row: DiskRow): boolean {
  if (row.partition !== null) {
    return row.partition.used !== "unused" || row.partition.mounted;
  }
  return row.disk.used !== "unused" || (row.disk.partitions?.length ?? 0) > 0;
}

/** Proxmox's Wearout column: the endurance used, or null when the disk says none. */
export function wearoutUsed(wearout: number | null): string | null {
  if (wearout === null || !Number.isFinite(wearout)) return null;
  return `${String(Math.round((100 - wearout) * 100) / 100)}%`;
}
