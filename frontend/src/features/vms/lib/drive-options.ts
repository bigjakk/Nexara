/**
 * A hard disk's options as Proxmox's disk editor sets them, edited in place.
 *
 * pve-manager's www/manager6/qemu/HDEdit.js is one panel for the create
 * wizard, Add and Edit. What it sets, as qemu-server's drive formats define
 * it (%drivedesc_base and the per-bus additions, src/PVE/QemuServer/Drive.pm):
 *
 *   cache       none|writethrough|writeback|unsafe|directsync; Default
 *               deletes the key.
 *   aio         io_uring|native|threads; Default (io_uring) deletes it.
 *   discard     ignore|on; ticked writes on, unticked deletes it.
 *   iothread    boolean, SCSI and VirtIO Block only (%iothread_fmt).
 *   ssd         boolean, not VirtIO Block (%ssd_fmt).
 *   ro          boolean, SCSI and VirtIO Block only (%readonly_fmt).
 *   backup      boolean, on when absent: unticked writes backup=0.
 *   replicate   boolean, default 1: Skip replication writes replicate=0.
 *   mbps_rd, mbps_wr, mbps_rd_max, mbps_wr_max
 *               number, MB/s and MB; the editor's minimum is 1.
 *   iops_rd, iops_wr, iops_rd_max, iops_wr_max
 *               integer, ops/s and ops; the editor's minimum is 10.
 *               An empty limit deletes its key.
 *
 * A flag ticked is written as 1, as Nexara has always written it (the editor
 * writes "on"; both are true to Proxmox). Every other option keeps its bytes
 * and its place: serial, wwn, detect_zeroes, rerror/werror, shared,
 * snapshot, product/vendor, queues, scsiblock, the *_length burst lengths
 * and any key newer than this list, and an option left as it was. So a drive
 * left alone rebuilds to exactly what is stored.
 */

import {
  isDefaultKeySegment,
  joinSegments,
  setSegment,
  splitSegments,
} from "@/lib/property-string";
import i18n from "@/lib/i18n";
import { busTakes } from "./vm-config-constants";
import { pveBoolean } from "./vm-config-parsers";

/** The bandwidth limits, in the editor's order: its two columns, row by row. */
export const DRIVE_LIMITS = [
  {
    key: "mbps_rd",
    min: 1,
    step: 1,
    get label() {
      return i18n.t("vms:vmConfigConstants.readLimitMBs");
    },
  },
  {
    key: "mbps_rd_max",
    min: 1,
    step: 1,
    get label() {
      return i18n.t("vms:vmConfigConstants.readMaxBurstMB");
    },
  },
  {
    key: "mbps_wr",
    min: 1,
    step: 1,
    get label() {
      return i18n.t("vms:vmConfigConstants.writeLimitMBs");
    },
  },
  {
    key: "mbps_wr_max",
    min: 1,
    step: 1,
    get label() {
      return i18n.t("vms:vmConfigConstants.writeMaxBurstMB");
    },
  },
  {
    key: "iops_rd",
    min: 10,
    step: 10,
    get label() {
      return i18n.t("vms:vmConfigConstants.readLimitOps");
    },
  },
  {
    key: "iops_rd_max",
    min: 10,
    step: 10,
    get label() {
      return i18n.t("vms:vmConfigConstants.readMaxBurstOps");
    },
  },
  {
    key: "iops_wr",
    min: 10,
    step: 10,
    get label() {
      return i18n.t("vms:vmConfigConstants.writeLimitOps");
    },
  },
  {
    key: "iops_wr_max",
    min: 10,
    step: 10,
    get label() {
      return i18n.t("vms:vmConfigConstants.writeMaxBurstOps");
    },
  },
] as const;

export type DriveLimitKey = (typeof DRIVE_LIMITS)[number]["key"];

/** The Async IO choices; "" is Default, which Proxmox runs as io_uring. */
export const AIO_MODES = ["io_uring", "native", "threads"] as const;

export interface DriveOptions {
  cache: string;
  aio: string;
  discard: boolean;
  iothread: boolean;
  ssd: boolean;
  ro: boolean;
  backup: boolean;
  noReplicate: boolean;
  limits: Record<DriveLimitKey, string>;
}

function noLimits(): Record<DriveLimitKey, string> {
  return Object.fromEntries(DRIVE_LIMITS.map((l) => [l.key, ""])) as Record<
    DriveLimitKey,
    string
  >;
}

function isLimitKey(key: string): key is DriveLimitKey {
  return DRIVE_LIMITS.some((l) => l.key === key);
}

/** What a drive with none of these options set reads as. */
function unsetOptions(): DriveOptions {
  return {
    cache: "",
    aio: "",
    discard: false,
    iothread: false,
    ssd: false,
    ro: false,
    backup: true,
    noReplicate: false,
    limits: noLimits(),
  };
}

/**
 * A new disk's options as the editor starts them: IO thread on for VirtIO
 * Block, and for SCSI on virtio-scsi-single (its isVirtIO/isSCSISingle
 * binding), Backup on and the rest off.
 */
export function newDriveOptions(bus: string, scsihw: string): DriveOptions {
  return {
    ...unsetOptions(),
    iothread:
      bus === "virtio" || (bus === "scsi" && scsihw === "virtio-scsi-single"),
  };
}

export function parseDriveOptions(raw: string): DriveOptions {
  const opts = unsetOptions();
  for (const seg of splitSegments(raw)) {
    // The volume (the default_key, bare or as file= or volume=), or a blank
    // part, which parse_property_string skips.
    if (seg.key === null || isDefaultKeySegment(seg, "file", "volume")) {
      continue;
    }
    const v = seg.value;
    switch (seg.key) {
      case "cache":
        opts.cache = v;
        break;
      case "aio":
        opts.aio = v;
        break;
      case "discard":
        opts.discard = v === "on";
        break;
      case "iothread":
      case "ssd":
      case "ro":
        opts[seg.key] = pveBoolean(v);
        break;
      case "backup":
        opts.backup = pveBoolean(v);
        break;
      case "replicate":
        opts.noReplicate = !pveBoolean(v);
        break;
      default:
        if (isLimitKey(seg.key)) opts.limits[seg.key] = v;
    }
  }
  return opts;
}

/**
 * `opts` written on `base`, the drive as stored, or a new disk's volume
 * (`store01:32,format=qcow2`): each option that differs from what `base`
 * holds is rewritten where it stands, appended when absent, or removed. A
 * flag the bus does not take is left as `base` has it, so one ticked before
 * the bus was changed is not sent.
 */
export function buildDriveOptions(
  opts: DriveOptions,
  base: string,
  bus: string,
): string {
  const was = parseDriveOptions(base);
  let segs = splitSegments(base);
  const set = (key: string, text: string | null) => {
    segs = setSegment(segs, (s) => s.key === key, text);
  };
  if (opts.cache !== was.cache) {
    set("cache", opts.cache ? `cache=${opts.cache}` : null);
  }
  if (opts.aio !== was.aio) set("aio", opts.aio ? `aio=${opts.aio}` : null);
  if (opts.discard !== was.discard) {
    set("discard", opts.discard ? "discard=on" : null);
  }
  for (const flag of ["iothread", "ssd", "ro"] as const) {
    if (opts[flag] !== was[flag] && busTakes(bus, flag)) {
      set(flag, opts[flag] ? `${flag}=1` : null);
    }
  }
  if (opts.backup !== was.backup) {
    set("backup", opts.backup ? null : "backup=0");
  }
  if (opts.noReplicate !== was.noReplicate) {
    set("replicate", opts.noReplicate ? "replicate=0" : null);
  }
  for (const { key } of DRIVE_LIMITS) {
    const value = opts.limits[key].trim();
    if (value !== was.limits[key]) set(key, value ? `${key}=${value}` : null);
  }
  return joinSegments(segs);
}

/**
 * aio=native needs O_DIRECT, which a cache other than none or directsync
 * does not give, and QEMU then refuses to start the VM (aio_cmdline_option,
 * src/PVE/QemuServer/Drive.pm). Default is none on every store but btrfs.
 */
export function aioNativeNeedsDirectCache(opts: DriveOptions): boolean {
  return (
    opts.aio === "native" &&
    opts.cache !== "" &&
    opts.cache !== "none" &&
    opts.cache !== "directsync"
  );
}

/** What parse_drive refuses in a drive's limits; see driveLimitProblem. */
export interface DriveLimitProblem {
  /** The limit field to say it under, or null when neither key has one. */
  field: DriveLimitKey | null;
  /** "requires": `key` needs `other`; "beside": `key` beside the total `other`; "legacy": `key` beside its older spelling `other`. */
  kind: "requires" | "beside" | "legacy";
  key: string;
  other: string;
}

const LIMIT_REQUIRES = [
  ["mbps_max", "mbps"],
  ["mbps_rd_max", "mbps_rd"],
  ["mbps_wr_max", "mbps_wr"],
  ["bps_max_length", "mbps_max"],
  ["bps_rd_max_length", "mbps_rd_max"],
  ["bps_wr_max_length", "mbps_wr_max"],
  ["iops_max_length", "iops_max"],
  ["iops_rd_max_length", "iops_rd_max"],
  ["iops_wr_max_length", "iops_wr_max"],
] as const;

const LIMIT_BESIDE = [
  ["mbps_rd", "mbps"],
  ["mbps_wr", "mbps"],
  ["iops_rd", "iops"],
  ["iops_wr", "iops"],
] as const;

/**
 * The bytes-per-second keys parse_drive turns into their mbps* ones, written
 * as "%.3f": a string Perl reads as set even for 0.
 */
const LEGACY_BPS: Record<string, string> = {
  bps: "mbps",
  bps_rd: "mbps_rd",
  bps_wr: "mbps_wr",
};

/** The older spellings parse_drive reads as these keys. */
const LIMIT_ALIASES: Record<string, string> = {
  bps_rd_length: "bps_rd_max_length",
  bps_wr_length: "bps_wr_max_length",
  iops_rd_length: "iops_rd_max_length",
  iops_wr_length: "iops_wr_max_length",
};

/**
 * What parse_drive (src/PVE/QemuServer/Drive.pm) refuses in a drive's
 * limits, transcribed: a burst without its limit, a burst length without
 * its burst, and a read or write limit beside the total. Proxmox then
 * reports the whole drive as one it cannot parse, naming no field. Its
 * miops_* rules never match a key, so the iops bursts need nothing. A value
 * of "" or 0 is unset, as Perl reads it, but for a legacy bps* key.
 */
export function driveLimitProblem(drive: string): DriveLimitProblem | null {
  const segs = splitSegments(drive);
  const present = new Set(segs.map((s) => s.key));
  const fieldOf = (...keys: string[]) => keys.find(isLimitKey) ?? null;
  const set = new Set<string>();
  for (const seg of segs) {
    if (seg.key === null) continue;
    const legacy = LEGACY_BPS[seg.key];
    if (legacy !== undefined) {
      // Beside its mbps* key, whatever either holds, parse_drive refuses it.
      if (present.has(legacy)) {
        return {
          field: fieldOf(legacy),
          kind: "legacy",
          key: legacy,
          other: seg.key,
        };
      }
      set.add(legacy);
      continue;
    }
    if (seg.value === "" || seg.value === "0") continue;
    set.add(LIMIT_ALIASES[seg.key] ?? seg.key);
  }
  for (const [key, other] of LIMIT_REQUIRES) {
    if (set.has(key) && !set.has(other)) {
      return { field: fieldOf(key, other), kind: "requires", key, other };
    }
  }
  for (const [key, other] of LIMIT_BESIDE) {
    if (set.has(key) && set.has(other)) {
      return { field: fieldOf(key), kind: "beside", key, other };
    }
  }
  return null;
}

/** A limit problem as the dialogs say it, by the fields' own names. */
export function driveLimitProblemText(problem: DriveLimitProblem): string {
  const name = (key: string) =>
    DRIVE_LIMITS.find((l) => l.key === key)?.label ?? key;
  return i18n.t(
    problem.kind === "requires"
      ? "vms:vmConfigConstants.limitRequires"
      : problem.kind === "legacy"
        ? "vms:vmConfigConstants.limitBesideLegacy"
        : "vms:vmConfigConstants.limitBesideTotal",
    { key: name(problem.key), other: name(problem.other) },
  );
}
