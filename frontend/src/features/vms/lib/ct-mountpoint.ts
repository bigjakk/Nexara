import { isDefaultKeySegment, splitSegments } from "@/lib/property-string";
import { pveBoolean } from "./vm-config-parsers";

/*
 * pve-container's $rootfs_desc and $mp_desc (src/PVE/LXC/Config.pm),
 * transcribed:
 *
 *   volume       the default_key: a storage volume, a block device (/dev/…)
 *                or a host directory, which classify_mountpoint calls
 *                volume, device and bind.
 *   size         the volume's size, read only.
 *   acl, ro, quota
 *                booleans, off when absent.
 *   replicate    boolean, on when absent.
 *   backup       boolean, mpN only, off when absent.
 *   mp           the path inside the container, mpN only.
 */

/** classify_mountpoint (src/PVE/LXC/Config.pm). */
export type MountPointType = "volume" | "device" | "bind";

export interface CTMountPoint {
  volume: string;
  type: MountPointType;
  path: string;
  size: string;
  acl: boolean;
  /** backup= as stored. Whether Proxmox backs it up is isBackedUp's to say. */
  backup: boolean;
  quota: boolean;
  ro: boolean;
  replicate: boolean;
}

export function mountPointType(volume: string): MountPointType {
  if (!volume.startsWith("/")) return "volume";
  return volume.startsWith("/dev/") ? "device" : "bind";
}

export function parseMountPoint(raw: string): CTMountPoint {
  const segs = splitSegments(raw);
  const value = (key: string) => segs.find((s) => s.key === key)?.value;
  // Read as Proxmox reads a boolean (pveBoolean), or as `absent` when unset.
  const flag = (key: string, absent: boolean) => {
    const v = value(key);
    return v === undefined ? absent : pveBoolean(v);
  };
  const volume =
    segs.find((s) => isDefaultKeySegment(s, "volume"))?.value ?? "";
  return {
    volume,
    type: mountPointType(volume),
    path: value("mp") ?? "",
    size: value("size") ?? "",
    acl: flag("acl", false),
    backup: flag("backup", false),
    quota: flag("quota", false),
    ro: flag("ro", false),
    replicate: flag("replicate", true),
  };
}

/**
 * Whether vzdump backs the volume up: mountpoint_backup_enabled
 * (src/PVE/LXC/Config.pm). The root disk always; a mount point only when it
 * is a volume with backup on, so never a bind or device mount.
 */
export function isBackedUp(key: string, mp: CTMountPoint): boolean {
  if (key === "rootfs") return true;
  return mp.type === "volume" && mp.backup;
}
