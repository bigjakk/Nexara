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
 *   idmap        "passthrough", or "<u|g>:<ct>:<host>:<count>" maps joined by
 *                ";" (idmapProblem checks it as Proxmox does).
 *   shared       no field here: kept as stored.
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
  idmap: IdMap;
}

/** One ID map of a mount point: a range of container UIDs or GIDs, and the
 *  IDs on the disk they map to. */
export interface IdMapEntry {
  type: "u" | "g";
  ct: string;
  host: string;
  count: string;
}

/**
 * A mount point's idmap as Proxmox's ID Mapping field holds it
 * (lxc/IdMapField.js): Passthrough, or a row per map. The rows stay while
 * Passthrough is ticked, as the field keeps them to put back.
 */
export interface IdMap {
  passthrough: boolean;
  entries: IdMapEntry[];
}

export function parseIdMap(value: string): IdMap {
  if (value === "passthrough") return { passthrough: true, entries: [] };
  return {
    passthrough: false,
    entries:
      value === ""
        ? []
        : value.split(";").map((map) => {
            const [type, ct = "", host = "", count = ""] = map.split(":");
            return { type: type === "g" ? "g" : "u", ct, host, count };
          }),
  };
}

/** The idmap value of `idmap`, as the field builds it: a row with an empty
 *  cell is left out, so one being filled in does not go out as "u:::". */
export function buildIdMap(idmap: IdMap): string {
  if (idmap.passthrough) return "passthrough";
  return idmap.entries
    .filter((e) => e.ct !== "" && e.host !== "" && e.count !== "")
    .map((e) => `${e.type}:${e.ct}:${e.host}:${e.count}`)
    .join(";");
}

/** $rootfs_desc's idmap pattern (src/PVE/LXC/Config.pm), whole numbers only. */
const IDMAP =
  /^(?:passthrough|[ug]:[0-9]+:[0-9]+:[1-9][0-9]*(?:;[ug]:[0-9]+:[0-9]+:[1-9][0-9]*)*)$/;

/** Why Proxmox refuses an idmap: see idmapProblem. */
export type IdMapProblem =
  | { kind: "pattern" }
  | {
      kind: "overlap";
      type: "u" | "g";
      side: "container" | "host";
      id: number;
    };

/**
 * Why Proxmox refuses `idmap` as a mount point's, or null when it takes it:
 * the pattern above, then validate_id_maps (src/PVE/LXC.pm). That sorts each
 * type's maps by their first ID, on the container side and then on the host
 * side, and refuses the first one that starts inside the one before it.
 */
export function idmapProblem(idmap: IdMap): IdMapProblem | null {
  const value = buildIdMap(idmap);
  if (value === "") return null;
  if (!IDMAP.test(value)) return { kind: "pattern" };
  const maps = value === "passthrough" ? [] : value.split(";");
  for (const type of ["u", "g"] as const) {
    for (const side of ["container", "host"] as const) {
      const ranges = maps
        .map((map) => map.split(":"))
        .filter(([t]) => t === type)
        .map(([, ct, host, count]) => ({
          start: Number(side === "container" ? ct : host),
          count: Number(count),
        }))
        .sort((a, b) => a.start - b.start);
      for (let i = 1; i < ranges.length; i++) {
        const previous = ranges[i - 1];
        const current = ranges[i];
        if (
          previous &&
          current &&
          previous.start + previous.count > current.start
        ) {
          return { kind: "overlap", type, side, id: current.start };
        }
      }
    }
  }
  return null;
}

/** Whether Proxmox refuses `idmap` as a mount point's: empty is none. */
export function idmapRefused(idmap: IdMap): boolean {
  return idmapProblem(idmap) !== null;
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
    idmap: parseIdMap(value("idmap") ?? ""),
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
  const storedIdmap = segs.find((s) => s.key === "idmap")?.value ?? "";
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
  const idmap = buildIdMap(edit.idmap);
  put("idmap", idmap !== storedIdmap, idmap ? `idmap=${idmap}` : null);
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
  idmap: boolean;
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
    idmap: has(PVE_NODE_FEATURES.CT_MOUNT_IDMAP) || stored.has("idmap"),
  };
}

/** mp0 to mp255: pve-container's $MAX_MOUNT_POINTS. */
const MAX_MOUNT_POINTS = 256;

/** The mpN keys `taken` leaves free, lowest first. */
export function freeMountPointKeys(taken: ReadonlySet<string>): string[] {
  const free: string[] = [];
  for (let i = 0; i < MAX_MOUNT_POINTS; i++) {
    const key = `mp${String(i)}`;
    if (!taken.has(key)) free.push(key);
  }
  return free;
}

/**
 * A mount point a Save adds: a new volume of `size` GiB on `storage`, or the
 * volume an unusedN holds, attached again. Proxmox's Add Mount Point and
 * Attach (lxc/MPEdit.js) start it with Backup ticked.
 */
export interface NewMount {
  /** Its row's identity, while its mpN may change. */
  id: number;
  key: string;
  from: { storage: string; size: string } | { unused: string; volume: string };
  edit: MountPointEdit;
}

/** The volume `mount` names: a new one, "store01:8", or the unused one. */
export function newMountBase(mount: NewMount): string {
  return "storage" in mount.from
    ? `${mount.from.storage}:${mount.from.size.trim()}`
    : mount.from.volume;
}

/** What a Save sends for `mount`: "store01:8,mp=/data,backup=1", say. */
export function newMountValue(mount: NewMount): string {
  return buildMountPoint(mount.edit, newMountBase(mount));
}

/**
 * Whether a new volume of `size` GiB is one Proxmox's Add Mount Point
 * refuses: its Disk size takes 0.001 to 131072 (DiskStorageSelector.js), as
 * a number $NEW_DISK_RE reads.
 */
export function newVolumeSizeRefused(size: string): boolean {
  const text = size.trim();
  const gib = Number(text);
  return !/^\d+(\.\d+)?$/.test(text) || gib < 0.001 || gib > 131072;
}
