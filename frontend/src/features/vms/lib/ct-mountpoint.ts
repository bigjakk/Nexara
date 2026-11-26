import {
  isDefaultKeySegment,
  joinSegments,
  setSegment,
  splitSegments,
} from "@/lib/property-string";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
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
 *   mountoptions "opt;opt": discard, lazytime, noatime, nodev, noexec, nosuid.
 *   keepattrs    boolean, mpN only, off when absent.
 *   idmap, shared
 *                no field here: kept as stored.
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

/** pve-container's $NEW_DISK_RE: a volume Proxmox has yet to allocate. */
const NEW_VOLUME = /^[^:\s]+:\d+(\.\d+)?$/;

/** Whether `volume` is a new one, "store01:8", not yet allocated. */
export function isNewVolume(volume: string): boolean {
  return NEW_VOLUME.test(volume);
}

/** Proxmox's mount options, in its editor's order (lxc/MPEdit.js). */
const MOUNT_OPTIONS = [
  "discard",
  "lazytime",
  "noatime",
  "nodev",
  "noexec",
  "nosuid",
] as const;

/** The mount options the editor offers `key`: not nodev or noexec on rootfs. */
export function mountOptionsFor(key: string): string[] {
  return MOUNT_OPTIONS.filter(
    (o) => key !== "rootfs" || (o !== "nodev" && o !== "noexec"),
  );
}

/**
 * What the Edit fields of a rootfs or mpN set (lxc/MPEdit.js). The volume,
 * its size, shared and any key without a field are not here, and
 * buildMountPoint keeps them as stored.
 */
export interface MountPointEdit {
  /** mp, mpN only. */
  path: string;
  /** mpN only. */
  backup: boolean;
  quota: boolean;
  /** mpN only. */
  ro: boolean;
  /** "" is the editor's Default, the key absent. */
  acl: "" | "1" | "0";
  /** replicate=0. */
  skipReplication: boolean;
  mountoptions: string[];
  /** mpN only. */
  keepattrs: boolean;
}

export function readMountPointEdit(raw: string): MountPointEdit {
  const segs = splitSegments(raw);
  const value = (key: string) => segs.find((s) => s.key === key)?.value;
  const on = (key: string) => pveBoolean(value(key) ?? "");
  const acl = value("acl");
  const replicate = value("replicate");
  return {
    path: value("mp") ?? "",
    backup: on("backup"),
    quota: on("quota"),
    ro: on("ro"),
    acl: acl === undefined ? "" : pveBoolean(acl) ? "1" : "0",
    skipReplication: replicate !== undefined && !pveBoolean(replicate),
    mountoptions: (value("mountoptions") ?? "")
      .split(";")
      .filter((o) => o !== ""),
    keepattrs: on("keepattrs"),
  };
}

/**
 * Build a rootfs or mpN on `base`, the value as stored, as Proxmox's editor
 * writes one (MPEdit.js onGetValues): a box ticked writes key=1, only Skip
 * replication and ACLs Disabled write a 0, and a box unticked, ACLs Default,
 * no mount option or an empty path removes its key. Only a field that differs
 * from what `base` holds is rewritten, where it stands, a key new to the value
 * appended in the editor's order, so an untouched value rebuilds to exactly
 * `base`, its volume and every key without a field kept.
 */
export function buildMountPoint(edit: MountPointEdit, base: string): string {
  const was = readMountPointEdit(base);
  let segs = splitSegments(base);
  const put = (key: string, changed: boolean, text: string | null) => {
    if (changed) segs = setSegment(segs, (s) => s.key === key, text);
  };
  const flag = (key: "backup" | "quota" | "ro" | "keepattrs") => {
    put(key, edit[key] !== was[key], edit[key] ? `${key}=1` : null);
  };
  put("mp", edit.path !== was.path, edit.path ? `mp=${edit.path}` : null);
  const options = edit.mountoptions.join(";");
  put(
    "mountoptions",
    edit.mountoptions.length !== was.mountoptions.length ||
      edit.mountoptions.some((o) => !was.mountoptions.includes(o)),
    options ? `mountoptions=${options}` : null,
  );
  flag("backup");
  flag("quota");
  flag("ro");
  put("acl", edit.acl !== was.acl, edit.acl ? `acl=${edit.acl}` : null);
  put(
    "replicate",
    edit.skipReplication !== was.skipReplication,
    edit.skipReplication ? "replicate=0" : null,
  );
  flag("keepattrs");
  return joinSegments(segs);
}

/**
 * Why Proxmox refuses `path` as a mount point's, or null: verify_lxc_mp_string
 * (src/PVE/LXC/Config.pm) refuses a /./ or /../ in it, one at its end and a
 * ../ at its start; a comma would end the value early; and the editor needs one.
 */
export function mountPathProblem(
  path: string,
): "missing" | "comma" | "dots" | null {
  if (path === "") return "missing";
  if (path.includes(",")) return "comma";
  if (/\/\.\.?(\/|$)/.test(path) || path.startsWith("../")) return "dots";
  return null;
}

/**
 * The fields Proxmox's editor shows only from a pve-manager version on
 * (PVE_NODE_FEATURES.CT_MOUNT_*): each when the node has that version or its
 * version is not known, and whenever `base` already uses it.
 */
export interface MountPointOffers {
  discard: boolean;
  keepattrs: boolean;
}

export function mountPointOffers(
  nodePveVersion: string,
  base: string,
): MountPointOffers {
  const version = nodePVEVersion(nodePveVersion);
  const has = (floor: string) =>
    !isPVEVersionKnown(version) || isPVEAtLeast(version, floor);
  const stored = new Set(splitSegments(base).map((s) => s.key));
  return {
    discard:
      has(PVE_NODE_FEATURES.CT_MOUNT_DISCARD) ||
      readMountPointEdit(base).mountoptions.includes("discard"),
    keepattrs:
      has(PVE_NODE_FEATURES.CT_MOUNT_KEEPATTRS) || stored.has("keepattrs"),
  };
}
