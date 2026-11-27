/**
 * Pure utility functions for parsing and building Proxmox VM config strings.
 * No React dependencies — safe for import in any context.
 */

import {
  isDefaultKeySegment,
  joinSegments,
  setSegment,
  splitSegments,
  type Segment,
} from "@/lib/property-string";

// ---------------------------------------------------------------------------
// Generic key=value helpers
// ---------------------------------------------------------------------------

const MAC_RE = /^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$/;

export function parseKVString(raw: string): Map<string, string> {
  const map = new Map<string, string>();
  if (!raw) return map;
  for (const segment of raw.split(",")) {
    const idx = segment.indexOf("=");
    if (idx === -1) {
      // bare value — store as key with empty value
      map.set(segment.trim(), "");
    } else {
      map.set(segment.slice(0, idx).trim(), segment.slice(idx + 1).trim());
    }
  }
  return map;
}

export function buildKVString(map: Map<string, string>): string {
  const parts: string[] = [];
  for (const [k, v] of map) {
    if (v === "") {
      parts.push(k);
    } else {
      parts.push(`${k}=${v}`);
    }
  }
  return parts.join(",");
}

// ---------------------------------------------------------------------------
// Property strings, edited in place
// ---------------------------------------------------------------------------
// The segment helpers every buildX below edits with (Segment, splitSegments,
// joinSegments, setSegment) live in @/lib/property-string, shared with the
// node options editor.

/**
 * pve-common's parse_boolean (src/PVE/JSONSchema.pm), which
 * parse_property_string applies to every boolean option: 1, on, yes and
 * true, in any case, are true; 0, off, no and false are false. Anything else
 * fails Proxmox's check_type there; it reads as off here.
 */
export function pveBoolean(value: string): boolean {
  return /^(1|on|yes|true)$/i.test(value);
}

/**
 * Proxmox's refusal of a write whose digest is not the config's: "checksum
 * mismatch (file change by other user?)" ($update_vm_api,
 * src/PVE/API2/Qemu.pm). The config changed since the tab read it.
 */
export function isStaleDigest(message: string): boolean {
  return /checksum mismatch/i.test(message);
}

// ---------------------------------------------------------------------------
// netN
// ---------------------------------------------------------------------------

/*
 * qemu-server's $net_fmt (src/PVE/QemuServer/Network.pm), transcribed:
 *
 *   model        the default_key, so a bare segment is the model. One of
 *                $nic_model_list: e1000, e1000-82540em, e1000-82544gc,
 *                e1000-82545em, e1000e, i82551, i82557b, i82559er, ne2k_isa,
 *                ne2k_pci, pcnet, rtl8139, virtio, vmxnet3.
 *   <model>=MAC  one alias per $nic_model_list entry (keyAlias model, alias
 *                macaddr): model and MAC in one segment. The form print_net
 *                writes.
 *   macaddr      the MAC, when it is not written through that shorthand.
 *   bridge       pve-bridge-id. Absent means user-mode (NAT) networking.
 *   queues       integer 0-64, "Number of packet queues to be used on the
 *                device": virtio-net multiqueue. print_netdev_full and
 *                print_netdevice_full (src/PVE/QemuServer.pm) use it only
 *                when the model is virtio, and ignore it on any other.
 *   rate         number >= 0: MB/s, fractional allowed.
 *   tag          integer 1-4094.
 *   trunks       "vlanid[;vlanid...]", each an id or an id-id range.
 *   mtu          integer 1-65520, VirtIO only; 1 means the bridge's MTU.
 *   firewall, link_down, host-tunnel
 *                booleans (see pveBoolean).
 *
 * The API re-prints every netN it is sent ($update_vm_api in
 * src/PVE/API2/Qemu.pm runs parse_net, then print_net), so a NIC written
 * through it reads back in print_property_string's order: the <model>=MAC
 * shorthand first, then the other options sorted by key. A NIC edited by
 * hand keeps whatever order it was written in.
 */

/**
 * $net_fmt's own keys. A key=value segment whose key is none of these and
 * whose value is a MAC is the <model>=MAC shorthand: matched on that shape
 * rather than against $nic_model_list, so a model Proxmox adds later still
 * reads as the model.
 */
const NET_FMT_KEYS = new Set([
  "model",
  "macaddr",
  "bridge",
  "queues",
  "rate",
  "tag",
  "trunks",
  "firewall",
  "link_down",
  "mtu",
  "host-tunnel",
]);

export interface ParsedNet {
  model: string;
  mac: string;
  bridge: string;
  firewall: boolean;
  vlanTag: string;
  rateLimit: string;
  mtu: string;
  /** queues=: virtio-net multiqueue, 1-64 in Proxmox's editor. */
  multiqueue: string;
  linkDown: boolean;
}

/**
 * The fields buildNet writes, each with the $net_fmt key that stores it, in
 * the order a new NIC's options are written.
 */
const NET_FIELDS = [
  ["bridge", "bridge"],
  ["firewall", "firewall"],
  ["tag", "vlanTag"],
  ["rate", "rateLimit"],
  ["mtu", "mtu"],
  ["queues", "multiqueue"],
  ["link_down", "linkDown"],
] as const;

function isNetModelShorthand(seg: Segment): boolean {
  return (
    seg.key !== null && !NET_FMT_KEYS.has(seg.key) && MAC_RE.test(seg.value)
  );
}

/** The segment naming the model: bare, model=, or <model>=MAC. */
function isNetModelSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "model") || isNetModelShorthand(seg);
}

/**
 * Parse a netN value, e.g.
 *   "virtio=02:00:00:00:00:01,bridge=vmbr0,firewall=1,tag=100"
 *   "virtio,bridge=vmbr0"
 *   "model=e1000,macaddr=02:00:00:00:00:01,bridge=vmbr0"
 * Options with no field here (trunks, host-tunnel, a key newer than the
 * transcription above) are not read; buildNet keeps them.
 */
export function parseNet(raw: string): ParsedNet {
  const result: ParsedNet = {
    model: "virtio",
    mac: "",
    bridge: "",
    firewall: false,
    vlanTag: "",
    rateLimit: "",
    mtu: "",
    multiqueue: "",
    linkDown: false,
  };
  for (const seg of splitSegments(raw)) {
    if (seg.key === null) {
      // A blank segment is skipped, as parse_property_string skips it.
      if (seg.value !== "") result.model = seg.value;
      continue;
    }
    if (isNetModelShorthand(seg)) {
      result.model = seg.key;
      result.mac = seg.value;
      continue;
    }
    switch (seg.key) {
      case "model":
        result.model = seg.value;
        break;
      case "macaddr":
        result.mac = seg.value;
        break;
      case "bridge":
        result.bridge = seg.value;
        break;
      case "firewall":
        result.firewall = pveBoolean(seg.value);
        break;
      case "tag":
        result.vlanTag = seg.value;
        break;
      case "rate":
        result.rateLimit = seg.value;
        break;
      case "mtu":
        result.mtu = seg.value;
        break;
      case "queues":
        result.multiqueue = seg.value;
        break;
      case "link_down":
        result.linkDown = pveBoolean(seg.value);
        break;
    }
  }
  return result;
}

/**
 * Build a netN value on `base`, the value as stored. Only an option whose
 * field differs from what `base` holds is rewritten, where it stands; every
 * other segment keeps its bytes and its position, including the options
 * this editor has no field for. So an untouched NIC rebuilds to exactly
 * `base`, and comparing the two is the dirty check. With no `base` it builds
 * a new NIC.
 */
export function buildNet(parsed: ParsedNet, base = ""): string {
  const was = parseNet(base);
  let segs = splitSegments(base);

  const modelSeg = segs.find(isNetModelSegment);
  // Where the MAC is written: inside the model's segment when that is the
  // model=MAC shorthand, or when there is neither a model segment nor a
  // macaddr= (a new NIC, written the way print_net writes one). Beside a bare
  // or model= model, it goes in macaddr=.
  const shorthand = modelSeg
    ? isNetModelShorthand(modelSeg)
    : !segs.some((s) => s.key === "macaddr");
  const macChanged = parsed.mac !== was.mac;
  // A stored value with no model is one Proxmox refuses: $net_fmt's model is
  // not optional, and pve-common's check_prop (src/PVE/JSONSchema.pm)
  // rejects a missing key that is not. It gains a model segment only when
  // the model, or a MAC with no macaddr= to hold it, is changed here; adding
  // one unasked would make an untouched NIC differ from what is stored.
  if (
    segs.length === 0 ||
    parsed.model !== was.model ||
    (shorthand && macChanged)
  ) {
    let text = parsed.model;
    if (shorthand && parsed.mac) text = `${parsed.model}=${parsed.mac}`;
    else if (modelSeg?.key === "model") text = `model=${parsed.model}`;
    segs = setSegment(segs, isNetModelSegment, text, "prepend");
  }
  if (!shorthand && macChanged) {
    segs = setSegment(
      segs,
      (s) => s.key === "macaddr",
      parsed.mac ? `macaddr=${parsed.mac}` : null,
    );
  }
  for (const [key, field] of NET_FIELDS) {
    const value = parsed[field];
    if (value === was[field]) continue;
    let text: string | null = null;
    if (value === true) text = `${key}=1`;
    else if (typeof value === "string" && value !== "")
      text = `${key}=${value}`;
    segs = setSegment(segs, (s) => s.key === key, text);
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// agent
// ---------------------------------------------------------------------------

/*
 * qemu-server's $agent_fmt (src/PVE/QemuServer/Agent.pm), transcribed:
 *
 *   enabled              boolean, default 0, and the default_key: "1" alone
 *                        is enabled=1, and so is "1,fstrim_cloned_disks=1".
 *   fstrim_cloned_disks  boolean, default 0.
 *   freeze-fs            boolean, default 1. freeze-fs-on-backup, its name
 *                        before qemu-server 9.1.5, and guest-fsfreeze are
 *                        aliases of it.
 *   sync-time-on-resume  boolean, default 0 (qemu-server 9.2.19).
 *   type                 virtio (the default) or isa.
 *
 * Booleans read as pveBoolean reads them. parse_guest_agent ignores every
 * other option while enabled is off, so turning the agent off keeps them:
 * turned back on, it is as it was.
 */

export interface ParsedAgent {
  enabled: boolean;
  fstrimClonedDisks: boolean;
  /** freeze-fs under any of its names: on unless set off. */
  freezeFs: boolean;
  syncTimeOnResume: boolean;
  /** The type as stored, "" for none (Proxmox's default, VirtIO). */
  type: string;
}

/** freeze-fs's names: its own, the one it had before 9.1.5, and an alias. */
const FREEZE_FS_KEYS = ["freeze-fs", "freeze-fs-on-backup", "guest-fsfreeze"];

function isFreezeFsSegment(seg: Segment): boolean {
  return seg.key !== null && FREEZE_FS_KEYS.includes(seg.key);
}

/** The segment holding enabled: bare ($agent_fmt's default_key) or enabled=. */
function isAgentEnabledSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "enabled");
}

/**
 * Parse agent, e.g. "1", "0", "1,fstrim_cloned_disks=1", "enabled=1,type=isa".
 * No agent line is enabled=0.
 */
export function parseAgent(raw: string): ParsedAgent {
  const result: ParsedAgent = {
    enabled: false,
    fstrimClonedDisks: false,
    freezeFs: true,
    syncTimeOnResume: false,
    type: "",
  };
  for (const seg of splitSegments(raw)) {
    if (isAgentEnabledSegment(seg)) result.enabled = pveBoolean(seg.value);
    else if (seg.key === "fstrim_cloned_disks")
      result.fstrimClonedDisks = pveBoolean(seg.value);
    else if (isFreezeFsSegment(seg)) result.freezeFs = pveBoolean(seg.value);
    else if (seg.key === "sync-time-on-resume")
      result.syncTimeOnResume = pveBoolean(seg.value);
    else if (seg.key === "type") result.type = seg.value;
  }
  return result;
}

/**
 * Build agent on `base` the way buildNet builds a NIC: only a changed option
 * is rewritten, where it stands, so an untouched value, no agent line
 * included, rebuilds to exactly `base`. enabled keeps the form it is stored
 * in, bare or enabled=; where there is none it goes first as enabled=, as a
 * new agent always has been written.
 *
 * As Proxmox's editor writes them: freeze-fs only when off, under the name it
 * is stored under, or `freezeFsKey` where it has none (freeze-fs-on-backup
 * for a node that may predate the rename, which later ones read as an
 * alias); sync-time-on-resume only when on; type gone for Default.
 */
export function buildAgent(
  parsed: ParsedAgent,
  base = "",
  freezeFsKey = "freeze-fs",
): string {
  const was = parseAgent(base);
  let segs = splitSegments(base);
  if (parsed.enabled !== was.enabled) {
    const bit = parsed.enabled ? "1" : "0";
    const bare = segs.find(isAgentEnabledSegment)?.key === null;
    segs = setSegment(
      segs,
      isAgentEnabledSegment,
      bare ? bit : `enabled=${bit}`,
      "prepend",
    );
  }
  if (parsed.fstrimClonedDisks !== was.fstrimClonedDisks) {
    segs = setSegment(
      segs,
      (s) => s.key === "fstrim_cloned_disks",
      parsed.fstrimClonedDisks ? "fstrim_cloned_disks=1" : null,
    );
  }
  if (parsed.freezeFs !== was.freezeFs) {
    const key = segs.find(isFreezeFsSegment)?.key ?? freezeFsKey;
    segs = setSegment(
      segs,
      isFreezeFsSegment,
      parsed.freezeFs ? null : `${key}=0`,
    );
  }
  if (parsed.syncTimeOnResume !== was.syncTimeOnResume) {
    segs = setSegment(
      segs,
      (s) => s.key === "sync-time-on-resume",
      parsed.syncTimeOnResume ? "sync-time-on-resume=1" : null,
    );
  }
  if (parsed.type !== was.type) {
    segs = setSegment(
      segs,
      (s) => s.key === "type",
      parsed.type ? `type=${parsed.type}` : null,
    );
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// vga
// ---------------------------------------------------------------------------

export interface ParsedVGA {
  /**
   * "" when the config names no type, which leaves the choice to Proxmox
   * when the VM starts (get_vga_properties, src/PVE/QemuServer.pm).
   */
  type: string;
  memory: string;
  /** clipboard=, "vnc" or "" (Proxmox picks by the display type). */
  clipboard: string;
}

/** The segment naming the type: bare ($vga_fmt's default_key) or type=. */
function isVgaTypeSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "type");
}

/**
 * Parse vga against qemu-server's $vga_fmt (src/PVE/QemuServer.pm), e.g.
 * "std", "qxl,memory=64", "std,clipboard=vnc". `type` is an optional
 * default_key, so "memory=32" alone is a valid value with no type. `memory`
 * is in MiB, 4 to 512; `clipboard` is vnc or absent (qemu-server 8.0.9).
 */
export function parseVGA(raw: string): ParsedVGA {
  const result: ParsedVGA = { type: "", memory: "", clipboard: "" };
  for (const seg of splitSegments(raw)) {
    if (isVgaTypeSegment(seg)) result.type = seg.value;
    else if (seg.key === "memory") result.memory = seg.value;
    else if (seg.key === "clipboard") result.clipboard = seg.value;
  }
  return result;
}

/**
 * Build vga on `base` the way buildNet builds a NIC: only a changed option
 * is rewritten, so an untouched value, no vga line included, rebuilds to
 * exactly `base`. "" means no vga line at all. A switch to a serial terminal
 * or none drops the VNC clipboard: qemu-server refuses it there
 * (assert_clipboard_config), and Proxmox's Display editor disables the field.
 */
export function buildVGA(parsed: ParsedVGA, base = ""): string {
  const was = parseVGA(base);
  const clipboard =
    parsed.type !== was.type && /^(serial\d|none)$/.test(parsed.type)
      ? ""
      : parsed.clipboard;
  let segs = splitSegments(base);
  if (parsed.type !== was.type) {
    let text: string | null = null;
    if (parsed.type) {
      text =
        segs.find(isVgaTypeSegment)?.key === "type"
          ? `type=${parsed.type}`
          : parsed.type;
    }
    segs = setSegment(segs, isVgaTypeSegment, text, "prepend");
  }
  if (parsed.memory !== was.memory) {
    segs = setSegment(
      segs,
      (s) => s.key === "memory",
      parsed.memory ? `memory=${parsed.memory}` : null,
    );
  }
  if (clipboard !== was.clipboard) {
    segs = setSegment(
      segs,
      (s) => s.key === "clipboard",
      clipboard ? `clipboard=${clipboard}` : null,
    );
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// boot order
// ---------------------------------------------------------------------------

/*
 * qemu-server's $boot_fmt (src/PVE/QemuServer.pm), transcribed: `order` is
 * "device[;device...]", split as pve-common's split_list splits it (on ";",
 * "," and whitespace); `legacy` is the deprecated default_key, a bare
 * [acdn]{1,4} such as "cdn" (floppy, disk, CD-ROM, network), or legacy=,
 * and is also what no boot line means. device_bootorder boots by the legacy
 * value whenever there is one, and by the order only without it, so a value
 * with a legacy part names no device here. (The format's own description
 * says the order overrides legacy; the code that boots the VM says not.
 * $update_vm_api writes a value with an order as the order alone, but
 * create_vm keeps what it is given, so a value with both comes from a create,
 * a restore or a hand edit.)
 */

/** The devices a boot value orders, e.g. "order=scsi0;ide2;net0". */
export function parseBootOrder(raw: string): string[] {
  const segs = splitSegments(raw);
  if (segs.some((s) => isDefaultKeySegment(s, "legacy"))) return [];
  const order = segs.find((s) => s.key === "order")?.value ?? "";
  return order.split(/[;,\s]+/).filter(Boolean);
}

/**
 * qemu-server's drive names in valid_drive_names order (src/PVE/QemuServer/
 * Drive.pm: 4 ide, 31 scsi, 16 virtio, 6 sata, then efidisk0 and tpmstate0),
 * the order foreach_volume walks a config in.
 */
const DRIVE_NAMES: readonly string[] = [
  ...Array.from({ length: 4 }, (_, i) => `ide${String(i)}`),
  ...Array.from({ length: 31 }, (_, i) => `scsi${String(i)}`),
  ...Array.from({ length: 16 }, (_, i) => `virtio${String(i)}`),
  ...Array.from({ length: 6 }, (_, i) => `sata${String(i)}`),
  "efidisk0",
  "tpmstate0",
];

/** $MAX_NETS in src/PVE/QemuServer.pm. */
const MAX_NETS = 32;

export interface BootDevices {
  /** The devices the VM boots from, in the order it tries them. */
  devices: string[];
  /**
   * The legacy [acdn] value they come from ("cdn" when there is no boot
   * line), or null for an order= value.
   */
  legacy: string | null;
}

/**
 * The devices a VM boots from, as device_bootorder reads its config. An
 * order= value names them. A legacy value, or no boot line at all (the
 * format's default, "cdn"), goes through bootorder_from_legacy: each letter
 * gets a rank by its place (100, 200, ...), and the drives are walked in
 * DRIVE_NAMES order: every CD-ROM but a cloud-init drive takes d's next rank,
 * any other drive c's, though only the one `bootdisk` names is booted; then
 * every NIC takes n's. Floppy (a) names nothing. Booted in rank order.
 */
export function bootDevices(config: Record<string, unknown>): BootDevices {
  const text = (v: unknown) =>
    typeof v === "string" ? v : typeof v === "number" ? String(v) : "";
  let legacy = "cdn";
  if (config["boot"] != null) {
    const raw = text(config["boot"]);
    const seg = splitSegments(raw).find((s) =>
      isDefaultKeySegment(s, "legacy"),
    );
    if (!seg) return { devices: parseBootOrder(raw), legacy: null };
    legacy = seg.value || legacy;
  }
  const rank = new Map<string, number>();
  for (let i = 0; i < legacy.length; i++) {
    rank.set(legacy.charAt(i), (i + 1) * 100);
  }
  const next = (letter: string): number | undefined => {
    const r = rank.get(letter);
    if (r !== undefined) rank.set(letter, r + 1);
    return r;
  };
  const ranked: Array<[string, number]> = [];
  for (const key of DRIVE_NAMES) {
    if (config[key] == null) continue;
    const drive = parseDriveMedia(text(config[key]));
    if (drive.cdrom && !isCloudInitVolume(drive.file)) {
      const r = next("d");
      if (r !== undefined) ranked.push([key, r]);
    } else {
      const r = next("c");
      if (r !== undefined && config["bootdisk"] === key) ranked.push([key, r]);
    }
  }
  for (let i = 0; i < MAX_NETS; i++) {
    const key = `net${String(i)}`;
    if (!config[key]) continue;
    const r = next("n");
    if (r !== undefined) ranked.push([key, r]);
  }
  ranked.sort((a, b) => a[1] - b[1]);
  return { devices: ranked.map(([key]) => key), legacy };
}

export function buildBootOrder(devices: string[]): string {
  if (devices.length === 0) return "";
  return `order=${devices.join(";")}`;
}

// ---------------------------------------------------------------------------
// machine
// ---------------------------------------------------------------------------

/*
 * qemu-server's $machine_fmt (src/PVE/QemuServer/Machine.pm), transcribed:
 * `type` is an optional default_key, so a bare segment is the machine type
 * ("q35", "pc-i440fx-9.2+pve1") and "viommu=virtio" alone is a valid value
 * naming none, which is the architecture's default machine (pc on x86_64,
 * default_machine_for_arch). viommu is intel or virtio (qemu-server 8.1.2);
 * aw-bits, enable-s3 and enable-s4 have no field here. buildMachine keeps all
 * three, but for one rule that spans them: assert_valid_machine_property
 * refuses an Intel vIOMMU on a type without q35 in it, aw-bits with no
 * vIOMMU, and an Intel one's aw-bits other than 39 or 48.
 */

export interface ParsedMachine {
  /** "" when the value names no type. */
  type: string;
  /** viommu=, or "". */
  viommu: string;
}

/** The segment naming the type: bare ($machine_fmt's default_key) or type=. */
function isMachineTypeSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "type");
}

export function parseMachine(raw: string): ParsedMachine {
  const result: ParsedMachine = { type: "", viommu: "" };
  for (const seg of splitSegments(raw)) {
    if (isMachineTypeSegment(seg)) result.type = seg.value;
    else if (seg.key === "viommu") result.viommu = seg.value;
  }
  return result;
}

/**
 * Build machine on `base` with `type` and `viommu` in place of what it names,
 * the way buildVGA changes a vga type: every other option keeps its bytes and
 * its position, so the same values rebuild to exactly `base`. The type keeps
 * the form it is stored in, bare or type=; added to a value naming none, it
 * goes first. An Intel vIOMMU is dropped beside a type without q35, which
 * Proxmox refuses (see dropsIntelViommu), and aw-bits with the vIOMMU or
 * where the new one does not take it.
 */
export function buildMachine(
  type: string,
  base = "",
  viommu = parseMachine(base).viommu,
): string {
  const was = parseMachine(base);
  const next = dropsIntelViommu(type, viommu) ? "" : viommu;
  if (type === was.type && next === was.viommu) return base;
  let segs = splitSegments(base);
  if (type !== was.type) {
    let text: string | null = null;
    if (type) {
      text =
        segs.find(isMachineTypeSegment)?.key === "type" ? `type=${type}` : type;
    }
    segs = setSegment(segs, isMachineTypeSegment, text, "prepend");
  }
  if (next !== was.viommu) {
    segs = setSegment(
      segs,
      (s) => s.key === "viommu",
      next ? `viommu=${next}` : null,
    );
    if (!next || (next === "intel" && !intelTakesAwBits(segs))) {
      segs = setSegment(segs, (s) => s.key === "aw-bits", null);
    }
  }
  return joinSegments(segs);
}

/**
 * Whether `viommu` cannot stay beside `type`: assert_valid_machine_property
 * wants q35 in the type of any value with viommu=intel, and aw-bits only
 * beside a vIOMMU.
 */
export function dropsIntelViommu(type: string, viommu: string): boolean {
  return viommu === "intel" && !type.includes("q35");
}

/**
 * assert_valid_machine_property: an Intel vIOMMU takes an address width of
 * 39 or 48 bits only, where a VirtIO one takes 32 to 64.
 */
function intelTakesAwBits(segs: Segment[]): boolean {
  const bits = Number(segs.find((s) => s.key === "aw-bits")?.value ?? 0);
  return !bits || bits === 39 || bits === 48;
}

/**
 * extract_version_parts (src/PVE/QemuServer/Machine.pm): a machine id's
 * major and minor version and its +pve revision, 0 where it has none.
 */
function machineVersionParts(id: string): [number, number, number] {
  const m =
    /^(?:pc(?:-i440fx|-q35)?|virt)-(\d+)\.(\d+)(?:\.(\d+))?(?:\+pve(\d+))?(?:\.pxe)?/.exec(
      id,
    );
  return m ? [Number(m[1]), Number(m[2]), Number(m[4] ?? 0)] : [0, 0, 0];
}

/**
 * machine_version_cmp (src/PVE/QemuServer/Machine.pm): above 0 when machine
 * `a` is the newer, below 0 when it is the older.
 */
export function compareMachineVersions(a: string, b: string): number {
  const [aMajor, aMinor, aPve] = machineVersionParts(a);
  const [bMajor, bMinor, bPve] = machineVersionParts(b);
  return aMajor - bMajor || aMinor - bMinor || aPve - bPve;
}

/**
 * A node's +pve machines, newest first, as Proxmox lists them from
 * qemu-server 9.0.17 (fix #6648). An older one sorted them as text, as the
 * machine selects did, which put 9.2+pve1 above 11.0+pve2.
 */
export function pveMachinesNewestFirst<T extends { id: string }>(
  machines: readonly T[],
): T[] {
  return machines
    .filter((m) => m.id.includes("+pve"))
    .sort((a, b) => compareMachineVersions(b.id, a.id));
}

/** A machine as Proxmox's Machine editor names its version: "q35 11.0+pve2". */
export function machineVersionLabel(m: {
  id: string;
  type: string;
  version?: string;
}): string {
  return m.version ? `${m.type} ${m.version}` : m.id;
}

// ---------------------------------------------------------------------------
// audio0
// ---------------------------------------------------------------------------

export interface ParsedAudio {
  device: string;
  driver: string;
}

/**
 * Parse audio0 field: "device=ich9-intel-hda,driver=spice". An absent driver
 * is spice, $audio_fmt's default (src/PVE/QemuServer.pm).
 */
export function parseAudio(raw: string): ParsedAudio {
  if (!raw) return { device: "", driver: "spice" };
  const kv = parseKVString(raw);
  return {
    device: kv.get("device") ?? "",
    driver: kv.get("driver") ?? "spice",
  };
}

/**
 * Build audio0 on `base` the way buildNet builds a NIC: only a changed
 * option is rewritten, so an untouched value rebuilds to exactly `base`. No
 * device means no audio0 at all ($audio_fmt requires one): "". A device
 * added where there was none is written with its driver spelled out.
 */
export function buildAudio(parsed: ParsedAudio, base = ""): string {
  if (!parsed.device) return "";
  if (!base)
    return `device=${parsed.device},driver=${parsed.driver || "spice"}`;
  const was = parseAudio(base);
  let segs = splitSegments(base);
  if (parsed.device !== was.device) {
    segs = setSegment(
      segs,
      (s) => s.key === "device",
      `device=${parsed.device}`,
    );
  }
  if (parsed.driver !== was.driver) {
    segs = setSegment(
      segs,
      (s) => s.key === "driver",
      parsed.driver ? `driver=${parsed.driver}` : null,
    );
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// startup order
// ---------------------------------------------------------------------------

/*
 * pve-common's pve-startup-order (pve_parse_startup_order,
 * src/PVE/JSONSchema.pm), the format of both qemu-server's and
 * pve-container's `startup`, transcribed: "[[order=]\d+][,up=\d+][,down=\d+]".
 * The order may stand bare, as "1,up=30"; the parts may come in any order,
 * and the last of a kind wins; blank parts are skipped. Nothing else is
 * accepted, an empty value included, so a startup cleared is a delete. Both
 * store the value as sent.
 */

export interface ParsedStartup {
  order: string;
  up: string;
  down: string;
}

/** The part holding the order: bare, or order=. */
function isStartupOrderSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "order");
}

export function parseStartup(raw: string): ParsedStartup {
  const result: ParsedStartup = { order: "", up: "", down: "" };
  for (const seg of splitSegments(raw)) {
    if (isStartupOrderSegment(seg)) result.order = seg.value;
    else if (seg.key === "up") result.up = seg.value;
    else if (seg.key === "down") result.down = seg.value;
  }
  return result;
}

/**
 * Build startup on `base` the way buildVGA builds vga: only a changed part
 * is rewritten, where it stands, the order in the form it is stored in, so
 * an untouched value rebuilds to exactly `base`. An order added goes first,
 * where the format's typetext puts it; "" is no startup at all.
 */
export function buildStartup(parsed: ParsedStartup, base = ""): string {
  const was = parseStartup(base);
  let segs = splitSegments(base);
  if (parsed.order !== was.order) {
    let text: string | null = null;
    if (parsed.order) {
      text =
        segs.find(isStartupOrderSegment)?.key === null
          ? parsed.order
          : `order=${parsed.order}`;
    }
    segs = setSegment(segs, isStartupOrderSegment, text, "prepend");
  }
  for (const key of ["up", "down"] as const) {
    if (parsed[key] === was[key]) continue;
    segs = setSegment(
      segs,
      (s) => s.key === key,
      parsed[key] ? `${key}=${parsed[key]}` : null,
    );
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// disk
// ---------------------------------------------------------------------------

export interface ParsedDisk {
  storage: string;
  volume: string;
  size: string;
  format: string;
  cache: string;
  discard: boolean;
  ssd: boolean;
  iothread: boolean;
}

/**
 * Parse a disk config string like:
 *   "local-lvm:vm-100-disk-0,size=32G,format=qcow2,cache=none,discard=on,ssd=1,iothread=1"
 *   "local-lvm:32"
 *   "none,media=cdrom" (empty CD drive)
 */
/**
 * Derive an image format from a volume id's file extension. Proxmox writes
 * file-based volumes as vm-100-disk-0.qcow2 / .raw / .vmdk and typically omits
 * a format= key, so the extension is the only record of what the image is.
 * Returns "" for extension-less volumes (LVM, ZFS, RBD), which are raw by
 * definition and take no format on a move.
 */
function formatFromVolume(volume: string): string {
  const match = /\.(qcow2|raw|vmdk)$/.exec(volume);
  return match?.[1] ?? "";
}

export function parseDisk(raw: string): ParsedDisk {
  const result: ParsedDisk = {
    storage: "",
    volume: "",
    size: "",
    format: "",
    cache: "",
    discard: false,
    ssd: false,
    iothread: false,
  };
  if (!raw) return result;

  const segments = raw.split(",");
  const first = segments[0] ?? "";

  // First segment is "storage:volume" or "storage:size" or "none"
  const colonIdx = first.indexOf(":");
  if (colonIdx !== -1) {
    result.storage = first.slice(0, colonIdx);
    result.volume = first;
  } else {
    result.volume = first;
  }

  // File-based storages encode the format in the volume's file extension and
  // usually omit format=, e.g. "nas:121/vm-121-disk-0.qcow2,size=81G".
  // An explicit format= below still wins. Block-backed volumes have no
  // extension and are always raw, which callers treat as "storage decides".
  result.format = formatFromVolume(result.volume);

  for (let i = 1; i < segments.length; i++) {
    const seg = segments[i] ?? "";
    const eqIdx = seg.indexOf("=");
    if (eqIdx === -1) continue;
    const key = seg.slice(0, eqIdx).trim();
    const val = seg.slice(eqIdx + 1).trim();

    switch (key) {
      case "size":
        result.size = val;
        break;
      case "format":
        result.format = val;
        break;
      case "cache":
        result.cache = val;
        break;
      case "discard":
        result.discard = val === "on";
        break;
      // Booleans in qemu-server's drive format (%ssd_fmt, %iothread_fmt in
      // src/PVE/QemuServer/Drive.pm); discard is the enum ignore|on.
      case "ssd":
        result.ssd = pveBoolean(val);
        break;
      case "iothread":
        result.iothread = pveBoolean(val);
        break;
    }
  }
  return result;
}

// ---------------------------------------------------------------------------
// CD/DVD drives
// ---------------------------------------------------------------------------

/*
 * qemu-server's drive format (%drivedesc_base, src/PVE/QemuServer/Drive.pm),
 * the part a CD/DVD drive's edit touches. `file` is the default_key, so a
 * bare segment is the drive's volume, and `volume` is an alias of it; on a
 * CD/DVD drive that is an ISO's volume id, "none" for no media, or "cdrom"
 * for the host's drive. `media` is cdrom or disk, disk when absent, and
 * drive_is_cdrom reads media=cdrom alone. Every other option (cache, aio,
 * size, ...) is the drive's own and is kept: create_disks
 * (src/PVE/API2/Qemu.pm) reads size= afresh from a new volume and drops it
 * for none and cdrom, so an old ISO's size does no harm.
 */

export interface ParsedDriveMedia {
  /** The drive's volume, however it is spelled. */
  file: string;
  /** media=cdrom: a CD/DVD drive. */
  cdrom: boolean;
}

/** The segment naming the volume: bare (the default_key), file= or volume=. */
function isDriveFileSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "file", "volume");
}

export function parseDriveMedia(raw: string): ParsedDriveMedia {
  const result: ParsedDriveMedia = { file: "", cdrom: false };
  for (const seg of splitSegments(raw)) {
    if (isDriveFileSegment(seg)) result.file = seg.value;
    else if (seg.key === "media") result.cdrom = seg.value === "cdrom";
  }
  return result;
}

/**
 * Whether a drive's volume is a cloud-init drive's: drive_is_cloudinit's
 * pattern (src/PVE/QemuServer/Drive.pm), its $QEMU_FORMAT_RE spelled out.
 */
export function isCloudInitVolume(file: string): boolean {
  return /[:/](?:vm-\d+-)?cloudinit(?:\.(?:raw|qcow|qcow2|qed|vmdk|cloop))?$/.test(
    file,
  );
}

/**
 * Build a CD/DVD drive holding `file`. On `base`, the drive as stored, only
 * the volume is rewritten, in the form it is stored in, so the same volume
 * rebuilds to exactly `base`. With no base it builds a new drive.
 */
export function buildCDROM(file: string, base = ""): string {
  if (!base) return `${file},media=cdrom`;
  if (file === parseDriveMedia(base).file) return base;
  const segs = splitSegments(base);
  const key = segs.find(isDriveFileSegment)?.key ?? null;
  const text = key === null ? file : `${key}=${file}`;
  return joinSegments(setSegment(segs, isDriveFileSegment, text, "prepend"));
}

// ---------------------------------------------------------------------------
// USB passthrough
// ---------------------------------------------------------------------------

/*
 * qemu-server's $usb_fmt (src/PVE/QemuServer/USB.pm), transcribed: `host` is
 * the default_key, so a segment with no "=" is the host — a vendor:product id,
 * a <bus>-<port> path, or "spice" in any case; `mapping` names a cluster
 * resource mapping instead of a host; `usb3` is a boolean. A usbN carries a
 * host or a mapping, never both.
 *
 * Only a mapping or spice can be written through an API token: qemu-server's
 * check_usb_perm (src/PVE/API2/Qemu.pm) lets nobody but root@pam set, change
 * or remove a usbN whose host is a real device. isRawUSBPassthrough names
 * those, so the panel can say so instead of offering a Remove that must fail.
 */
export interface ParsedUSB {
  host: string;
  mapping: string;
  usb3: boolean;
  spice: boolean;
}

export function parseUSB(raw: string): ParsedUSB {
  const parsed: ParsedUSB = {
    host: "",
    mapping: "",
    usb3: false,
    spice: false,
  };
  for (const s of splitSegments(raw)) {
    // A blank part is skipped, as parse_property_string skips it: "a,"
    // holds the host a, not an empty one.
    if (s.key === null && s.value === "") continue;
    if (s.key === null || s.key === "host") parsed.host = s.value;
    else if (s.key === "mapping") parsed.mapping = s.value;
    else if (s.key === "usb3") parsed.usb3 = pveBoolean(s.value);
  }
  if (/^spice$/i.test(parsed.host)) {
    parsed.host = "";
    parsed.spice = true;
  }
  return parsed;
}

/** The segment naming what a usbN passes: its host (bare or host=) or mapping=. */
function isUSBDeviceSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "host") || seg.key === "mapping";
}

/**
 * Writes spice, a mapping or a host — in that order of precedence, since a
 * usbN holds one — with usb3=1 after it when set. usb3 is kept for spice too:
 * qemu-server puts a spice redirection on the xHCI bus when it is set. On
 * `base`, the usbN as stored, only what changed is rewritten, where it stands.
 */
export function buildUSB(parsed: ParsedUSB, base = ""): string {
  const was = parseUSB(base);
  let segs = splitSegments(base);
  if (
    segs.length === 0 ||
    parsed.spice !== was.spice ||
    parsed.mapping !== was.mapping ||
    parsed.host !== was.host
  ) {
    const text = parsed.spice
      ? "spice"
      : parsed.mapping
        ? `mapping=${parsed.mapping}`
        : parsed.host
          ? `host=${parsed.host}`
          : null;
    segs = setSegment(segs, isUSBDeviceSegment, text, "prepend");
  }
  if (parsed.usb3 !== was.usb3) {
    segs = setSegment(
      segs,
      (s) => s.key === "usb3",
      parsed.usb3 ? "usb3=1" : null,
    );
  }
  return joinSegments(segs);
}

/** A real host device, which only root@pam may set, change or remove. */
export function isRawUSBPassthrough(parsed: ParsedUSB): boolean {
  return !parsed.spice && parsed.mapping === "" && parsed.host !== "";
}

// ---------------------------------------------------------------------------
// PCI passthrough
// ---------------------------------------------------------------------------

/*
 * qemu-server's hostpci format (src/PVE/QemuServer/PCI.pm), in part: `host`
 * is the default_key, so a segment with no "=" is the host address; `mapping`
 * names a cluster resource mapping instead (a hostpciN carries one of the
 * two); `pcie`, `rombar` and `x-vga` are booleans, rombar on unless "0";
 * `mdev` is a mediated device type; `romfile` a ROM image; vendor-id,
 * device-id, sub-vendor-id and sub-device-id override the IDs the guest
 * sees, each 0x and four hex digits. legacy-igd and driver are API-only.
 *
 * Only a mapping can be written through an API token: qemu-server's
 * check_hostpci_perm (src/PVE/API2/Qemu.pm) lets nobody but root@pam set,
 * change or remove a hostpciN naming a host device, nor one with a romfile.
 * isRootOnlyPCI names those, so the panel can say so instead of offering a
 * Remove that must fail.
 */
export interface ParsedPCI {
  host: string;
  mapping: string;
  pcie: boolean;
  rombar: boolean;
  xvga: boolean;
  mdev: string;
  romfile: string;
  vendorId: string;
  deviceId: string;
  subVendorId: string;
  subDeviceId: string;
}

/** The ID overrides, each with the key that stores it. */
export const PCI_ID_FIELDS = [
  ["vendor-id", "vendorId"],
  ["device-id", "deviceId"],
  ["sub-vendor-id", "subVendorId"],
  ["sub-device-id", "subDeviceId"],
] as const;

/** An ID override as qemu-server's pattern takes it: 0x and four hex digits. */
export const PCI_ID_RE = /^0x[0-9a-fA-F]{4}$/;

export function parsePCI(raw: string): ParsedPCI {
  const result: ParsedPCI = {
    host: "",
    mapping: "",
    pcie: false,
    rombar: true,
    xvga: false,
    mdev: "",
    romfile: "",
    vendorId: "",
    deviceId: "",
    subVendorId: "",
    subDeviceId: "",
  };
  for (const s of splitSegments(raw)) {
    // A blank part is skipped, as in parseUSB.
    if (s.key === null && s.value === "") continue;
    switch (s.key) {
      case null:
      case "host":
        result.host = s.value;
        break;
      case "mapping":
        result.mapping = s.value;
        break;
      case "pcie":
        result.pcie = pveBoolean(s.value);
        break;
      case "rombar":
        result.rombar = pveBoolean(s.value);
        break;
      case "x-vga":
        result.xvga = pveBoolean(s.value);
        break;
      case "mdev":
        result.mdev = s.value;
        break;
      case "romfile":
        result.romfile = s.value;
        break;
      default:
        for (const [key, field] of PCI_ID_FIELDS) {
          if (s.key === key) result[field] = s.value;
        }
    }
  }
  return result;
}

/** The segment naming what a hostpciN passes: its host (bare or host=) or mapping=. */
function isPCIDeviceSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "host") || seg.key === "mapping";
}

/**
 * Writes the mapping, or else the host, then the options that differ from
 * qemu-server's defaults. romfile is never written: only root@pam may set it.
 * On `base`, the hostpciN as stored, only what changed is rewritten, where it
 * stands, so legacy-igd, driver and the rest stay as they are.
 */
export function buildPCI(parsed: ParsedPCI, base = ""): string {
  const was = parsePCI(base);
  let segs = splitSegments(base);
  const set = (key: string, text: string | null) => {
    segs = setSegment(segs, (s) => s.key === key, text);
  };
  if (
    segs.length === 0 ||
    parsed.mapping !== was.mapping ||
    parsed.host !== was.host
  ) {
    const text = parsed.mapping
      ? `mapping=${parsed.mapping}`
      : parsed.host || null;
    segs = setSegment(segs, isPCIDeviceSegment, text, "prepend");
  }
  if (parsed.pcie !== was.pcie) set("pcie", parsed.pcie ? "pcie=1" : null);
  if (parsed.rombar !== was.rombar) {
    set("rombar", parsed.rombar ? null : "rombar=0");
  }
  if (parsed.xvga !== was.xvga) set("x-vga", parsed.xvga ? "x-vga=1" : null);
  if (parsed.mdev !== was.mdev) {
    set("mdev", parsed.mdev ? `mdev=${parsed.mdev}` : null);
  }
  for (const [key, field] of PCI_ID_FIELDS) {
    const value = parsed[field].trim();
    if (value !== was[field]) set(key, value ? `${key}=${value}` : null);
  }
  return joinSegments(segs);
}

/**
 * A hostpciN only root@pam may change or remove: one naming a host device —
 * check_hostpci_perm tests host before mapping, so a host decides even beside
 * a mapping — or one with a ROM file.
 */
export function isRootOnlyPCI(parsed: ParsedPCI): boolean {
  return parsed.host !== "" || parsed.romfile !== "";
}

// ---------------------------------------------------------------------------
// Serial port
// ---------------------------------------------------------------------------

export function parseSerial(raw: string): string {
  return raw.trim() || "socket";
}

export function buildSerial(value: string): string {
  return value.trim() || "socket";
}

// ---------------------------------------------------------------------------
// VirtIO RNG
// ---------------------------------------------------------------------------

/*
 * qemu-server's $rng_fmt (src/PVE/QemuServer/RNG.pm): `source` is the
 * default_key, so a bare segment is the source (/dev/urandom, /dev/random or
 * /dev/hwrng); max_bytes per period, default 1024, where 0 is no limit;
 * period in ms, default 1000.
 */
export interface ParsedRNG {
  source: string;
  /** max_bytes as stored: "" when absent (1024), "0" for no limit. */
  maxBytes: string;
  period: string;
}

function isRNGSourceSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "source");
}

export function parseRNG(raw: string): ParsedRNG {
  const parsed: ParsedRNG = {
    source: "/dev/urandom",
    maxBytes: "",
    period: "",
  };
  for (const seg of splitSegments(raw)) {
    if (isRNGSourceSegment(seg)) parsed.source = seg.value;
    else if (seg.key === "max_bytes") parsed.maxBytes = seg.value;
    else if (seg.key === "period") parsed.period = seg.value;
  }
  return parsed;
}

/** Whether a stored max_bytes turns the limit off: 0 does. */
export function rngUnlimited(parsed: ParsedRNG): boolean {
  return parsed.maxBytes !== "" && Number(parsed.maxBytes) === 0;
}

/**
 * Proxmox's RNG editor's fields (www/manager6/qemu/RNGEdit.js): Limit shows
 * max_bytes, 1024 when it is absent and empty for 0, as empty means no limit.
 */
export interface RNGFields {
  source: string;
  limit: string;
  period: string;
}

export function rngFields(raw: string): RNGFields {
  const parsed = parseRNG(raw);
  return {
    source: parsed.source,
    limit:
      parsed.maxBytes === ""
        ? "1024"
        : rngUnlimited(parsed)
          ? ""
          : parsed.maxBytes,
    period: parsed.period,
  };
}

/**
 * rng0 from the editor's fields, on `base` as stored: only a field that
 * changed is rewritten. An empty Limit writes max_bytes=0; 1024 with no
 * period is the default and writes none, as the editor does.
 */
export function buildRNG(fields: RNGFields, base = ""): string {
  const was = rngFields(base);
  let segs = splitSegments(base);
  if (segs.length === 0 || fields.source !== was.source) {
    const bare = segs.find(isRNGSourceSegment)?.key === null;
    const text = bare ? fields.source : `source=${fields.source}`;
    segs = setSegment(segs, isRNGSourceSegment, text, "prepend");
  }
  const limit = fields.limit.trim();
  const period = fields.period.trim();
  if (limit !== was.limit) {
    const text =
      limit === ""
        ? "max_bytes=0"
        : limit === "1024" && period === ""
          ? null
          : `max_bytes=${limit}`;
    segs = setSegment(segs, (s) => s.key === "max_bytes", text);
  }
  if (period !== was.period) {
    segs = setSegment(
      segs,
      (s) => s.key === "period",
      period ? `period=${period}` : null,
    );
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// VirtioFS share
// ---------------------------------------------------------------------------

/*
 * qemu-server's $virtiofs_fmt (src/PVE/QemuServer/Virtiofs.pm): `dirid` is
 * the default_key, so a bare segment is the directory mapping; cache is
 * auto (the default), always, metadata or never; direct-io, expose-xattr
 * and expose-acl are booleans, off by default. ACLs imply xattr support.
 */
export interface ParsedVirtioFS {
  dirid: string;
  /** "" is Default, which Proxmox runs as auto. */
  cache: string;
  directIo: boolean;
  xattr: boolean;
  acl: boolean;
}

function isVirtioFSDiridSegment(seg: Segment): boolean {
  return isDefaultKeySegment(seg, "dirid");
}

export function parseVirtioFS(raw: string): ParsedVirtioFS {
  const parsed: ParsedVirtioFS = {
    dirid: "",
    cache: "",
    directIo: false,
    xattr: false,
    acl: false,
  };
  for (const seg of splitSegments(raw)) {
    if (isVirtioFSDiridSegment(seg)) parsed.dirid = seg.value;
    else if (seg.key === "cache") parsed.cache = seg.value;
    else if (seg.key === "direct-io") parsed.directIo = pveBoolean(seg.value);
    else if (seg.key === "expose-xattr") parsed.xattr = pveBoolean(seg.value);
    else if (seg.key === "expose-acl") parsed.acl = pveBoolean(seg.value);
  }
  return parsed;
}

/**
 * A virtiofsN on `base` as stored, or a new one: only what changed is
 * rewritten. With ACLs on, xattr support is implied and not written, as
 * Proxmox's editor disables that box (www/manager6/qemu/VirtiofsEdit.js).
 */
export function buildVirtioFS(parsed: ParsedVirtioFS, base = ""): string {
  const was = parseVirtioFS(base);
  let segs = splitSegments(base);
  const set = (key: string, text: string | null) => {
    segs = setSegment(segs, (s) => s.key === key, text);
  };
  if (segs.length === 0 || parsed.dirid !== was.dirid) {
    const bare = segs.find(isVirtioFSDiridSegment)?.key === null;
    const text = bare ? parsed.dirid : `dirid=${parsed.dirid}`;
    segs = setSegment(segs, isVirtioFSDiridSegment, text, "prepend");
  }
  if (parsed.cache !== was.cache) {
    set("cache", parsed.cache ? `cache=${parsed.cache}` : null);
  }
  if (parsed.directIo !== was.directIo) {
    set("direct-io", parsed.directIo ? "direct-io=1" : null);
  }
  if (parsed.acl !== was.acl) {
    set("expose-acl", parsed.acl ? "expose-acl=1" : null);
  }
  if (!parsed.acl && parsed.xattr !== was.xattr) {
    set("expose-xattr", parsed.xattr ? "expose-xattr=1" : null);
  }
  return joinSegments(segs);
}

// ---------------------------------------------------------------------------
// EFI disk
// ---------------------------------------------------------------------------

export interface ParsedEFIDisk {
  volume: string;
  storage: string;
  efitype: string;
  preEnrolledKeys: boolean;
  /**
   * ms-cert (Drive.pm %efitype_fmt): the latest Microsoft UEFI certificates
   * Proxmox has enrolled, 2011 when absent; 2023k has all three of 2023.
   */
  msCert: string;
}

// efitype is 2m when absent, %efitype_fmt's default (Drive.pm): an EFI disk
// made before 4m existed, or by the API without one, is still 2m.
export function parseEFIDisk(raw: string): ParsedEFIDisk {
  if (!raw)
    return {
      volume: "",
      storage: "",
      efitype: "2m",
      preEnrolledKeys: false,
      msCert: "",
    };
  const segments = raw.split(",");
  const first = segments[0] ?? "";
  const colonIdx = first.indexOf(":");
  const result: ParsedEFIDisk = {
    volume: first,
    storage: colonIdx !== -1 ? first.slice(0, colonIdx) : "",
    efitype: "2m",
    preEnrolledKeys: false,
    msCert: "",
  };
  for (let i = 1; i < segments.length; i++) {
    const seg = segments[i] ?? "";
    const eqIdx = seg.indexOf("=");
    if (eqIdx === -1) continue;
    const key = seg.slice(0, eqIdx).trim();
    const val = seg.slice(eqIdx + 1).trim();
    switch (key) {
      case "efitype":
        result.efitype = val;
        break;
      case "pre-enrolled-keys":
        result.preEnrolledKeys = pveBoolean(val);
        break;
      case "ms-cert":
        result.msCert = val;
        break;
    }
  }
  return result;
}

/**
 * Whether Proxmox's Hardware view offers Enroll Updated Certificates for an
 * EFI disk (HardwareView.js): its keys are pre-enrolled, and the 2023
 * certificates are not all in yet.
 */
export function suggestsCertEnroll(parsed: ParsedEFIDisk): boolean {
  return parsed.preEnrolledKeys && parsed.msCert !== "2023k";
}

/**
 * efidisk0 with ms-cert=2023k, in place: a change to 2023k makes Proxmox
 * enroll the certificates into the EFI vars (drive_change,
 * src/PVE/QemuServer/OVMF.pm). Every other key keeps its bytes.
 */
export function withCert2023(raw: string): string {
  return joinSegments(
    setSegment(splitSegments(raw), (s) => s.key === "ms-cert", "ms-cert=2023k"),
  );
}

export function buildEFIDisk(parsed: ParsedEFIDisk): string {
  const parts: string[] = [parsed.volume || parsed.storage + ":1"];
  if (parsed.efitype) parts.push(`efitype=${parsed.efitype}`);
  if (parsed.preEnrolledKeys) parts.push("pre-enrolled-keys=1");
  return parts.join(",");
}

// ---------------------------------------------------------------------------
// TPM state
// ---------------------------------------------------------------------------

export interface ParsedTPMState {
  volume: string;
  storage: string;
  version: string;
}

export function parseTPMState(raw: string): ParsedTPMState {
  if (!raw) return { volume: "", storage: "", version: "v2.0" };
  const segments = raw.split(",");
  const first = segments[0] ?? "";
  const colonIdx = first.indexOf(":");
  const result: ParsedTPMState = {
    volume: first,
    storage: colonIdx !== -1 ? first.slice(0, colonIdx) : "",
    version: "v2.0",
  };
  for (let i = 1; i < segments.length; i++) {
    const seg = segments[i] ?? "";
    const eqIdx = seg.indexOf("=");
    if (eqIdx === -1) continue;
    const key = seg.slice(0, eqIdx).trim();
    const val = seg.slice(eqIdx + 1).trim();
    if (key === "version") result.version = val;
  }
  return result;
}

export function buildTPMState(parsed: ParsedTPMState): string {
  const parts: string[] = [parsed.volume || parsed.storage + ":1"];
  if (parsed.version) parts.push(`version=${parsed.version}`);
  return parts.join(",");
}

// ---------------------------------------------------------------------------
// cpu
// ---------------------------------------------------------------------------

/** Flag state in a Proxmox `flags=` list: forced on, forced off, or unset. */
export type CPUFlagState = "default" | "on" | "off";

export interface ParsedCPU {
  /** Bare CPU model, e.g. "host" or "x86-64-v2-AES". */
  model: string;
  /** Only flags explicitly present as +flag / -flag. */
  flags: Record<string, Exclude<CPUFlagState, "default">>;
  /**
   * Every other key=value segment (hidden, hv-vendor-id, phys-bits,
   * guest-phys-bits, level, reported-model), preserved verbatim so a
   * round-trip through the editor cannot drop options it has no UI for.
   */
  extra: Map<string, string>;
}

/**
 * Parse the `cpu` field. Proxmox accepts the model either bare or as
 * `cputype=`:
 *   "host"
 *   "cputype=host,flags=+nested-virt;-pcid"
 *   "x86-64-v2-AES,flags=+aes,hidden=1"
 *
 * The model is normalised to its bare form; `buildCPU` emits it the same way.
 */
export function parseCPU(raw: string): ParsedCPU {
  const parsed: ParsedCPU = { model: "", flags: {}, extra: new Map() };
  if (!raw.trim()) return parsed;

  for (const segment of raw.split(",")) {
    const seg = segment.trim();
    if (!seg) continue;
    const idx = seg.indexOf("=");
    if (idx === -1) {
      // Bare segment — the model in its short form.
      parsed.model = seg;
      continue;
    }
    const key = seg.slice(0, idx).trim();
    const value = seg.slice(idx + 1).trim();
    if (key === "cputype") {
      parsed.model = value;
    } else if (key === "flags") {
      for (const flag of value.split(";")) {
        const f = flag.trim();
        if (f.startsWith("+")) parsed.flags[f.slice(1)] = "on";
        else if (f.startsWith("-")) parsed.flags[f.slice(1)] = "off";
      }
    } else {
      parsed.extra.set(key, value);
    }
  }
  return parsed;
}

export function buildCPU(parsed: ParsedCPU): string {
  if (!parsed.model) return "";
  const parts = [parsed.model];
  // Sorted so an unchanged selection always rebuilds to the same string and
  // does not register as a pending change.
  const flagNames = Object.keys(parsed.flags).sort();
  const flags = flagNames.map(
    (n) => (parsed.flags[n] === "on" ? "+" : "-") + n,
  );
  if (flags.length > 0) parts.push(`flags=${flags.join(";")}`);
  for (const [k, v] of parsed.extra) parts.push(`${k}=${v}`);
  return parts.join(",");
}

/**
 * The model a config with no `cpu:` line runs: Proxmox's get_default_cpu_type
 * (kvm64). Create VM's own default for new guests is a different, newer model.
 */
export const DEFAULT_CPU_TYPE = "kvm64";

/** Canonical form of a raw `cpu` value, with the default model applied. */
export function normalizeCPU(raw: string): string {
  const parsed = parseCPU(raw);
  return buildCPU({ ...parsed, model: parsed.model || DEFAULT_CPU_TYPE });
}

// ---------------------------------------------------------------------------
// hotplug
// ---------------------------------------------------------------------------

/** The features Proxmox hotplugs when the option is absent (or `1`). */
const DEFAULT_HOTPLUG = ["network", "disk", "usb"];
const HOTPLUG_ORDER = ["network", "disk", "usb", "memory", "cpu"];

/**
 * The features a stored `hotplug` value enables: absent, empty or `1` is the
 * default set, `0` is none, anything else the comma list (unknown features
 * such as cloudinit kept).
 */
export function hotplugFeatures(raw: string): string[] {
  const v = raw.trim();
  if (v === "" || v === "1") return [...DEFAULT_HOTPLUG];
  if (v === "0") return [];
  return v.split(",").filter(Boolean);
}

/**
 * What to send for the ticked features: null when they match what the stored
 * value already enables, "0" when none, else the list in a fixed order with
 * unknown stored features kept.
 */
export function hotplugValue(ticked: string[], stored: string): string | null {
  const effective = hotplugFeatures(stored);
  const same =
    ticked.length === effective.length &&
    ticked.every((f) => effective.includes(f));
  if (same) return null;
  const kept = effective.filter(
    (f) => !HOTPLUG_ORDER.includes(f) && !ticked.includes(f),
  );
  const all = [...ticked, ...kept];
  if (all.length === 0) return "0";
  const known = HOTPLUG_ORDER.filter((f) => all.includes(f));
  return [...known, ...all.filter((f) => !HOTPLUG_ORDER.includes(f))].join(",");
}

// ---------------------------------------------------------------------------
// watchdog
// ---------------------------------------------------------------------------

export interface ParsedWatchdog {
  /** "" when no watchdog device is configured. */
  model: string;
  action: string;
}

/** PVE's watchdog_fmt marks `model` optional with this default. */
const DEFAULT_WATCHDOG_MODEL = "i6300esb";

/**
 * Parse watchdog: "i6300esb", "model=i6300esb,action=reset", or — since PVE
 * makes the model optional — "action=reset" alone, which still means a real
 * i6300ESB device. Reporting no model for that would tell the user the VM has
 * no watchdog when it has one, and hide the action behind a disabled control.
 */
export function parseWatchdog(raw: string): ParsedWatchdog {
  if (!raw.trim()) return { model: "", action: "" };
  let model = "";
  let action = "";
  for (const segment of raw.split(",")) {
    const seg = segment.trim();
    if (!seg) continue;
    const idx = seg.indexOf("=");
    if (idx === -1) {
      model = seg;
      continue;
    }
    const key = seg.slice(0, idx).trim();
    const value = seg.slice(idx + 1).trim();
    if (key === "model") model = value;
    else if (key === "action") action = value;
  }
  // A non-empty watchdog field always describes a device, so fill in the model
  // PVE would have used rather than reporting "none".
  return { model: model || DEFAULT_WATCHDOG_MODEL, action };
}

export function buildWatchdog(parsed: ParsedWatchdog): string {
  if (!parsed.model) return "";
  const parts = [`model=${parsed.model}`];
  if (parsed.action) parts.push(`action=${parsed.action}`);
  return parts.join(",");
}

// ---------------------------------------------------------------------------
// smbios1
// ---------------------------------------------------------------------------

/** The base64-encoded string fields of smbios1. `uuid` is never encoded. */
export const SMBIOS_TEXT_FIELDS = [
  "manufacturer",
  "product",
  "version",
  "serial",
  "sku",
  "family",
] as const;

export type SMBIOSTextField = (typeof SMBIOS_TEXT_FIELDS)[number];

export interface ParsedSMBIOS {
  uuid: string;
  /** Decoded plain text, keyed by field name. */
  values: Record<SMBIOSTextField, string>;
}

function decodeBase64(value: string): string {
  try {
    // Proxmox encodes UTF-8 bytes; atob yields latin1, so re-decode.
    const binary = atob(value);
    const bytes = Uint8Array.from(binary, (c) => c.charCodeAt(0));
    return new TextDecoder().decode(bytes);
  } catch {
    // Not decodable — show the raw value rather than losing it.
    return value;
  }
}

function encodeBase64(value: string): string {
  const bytes = new TextEncoder().encode(value);
  let binary = "";
  for (const b of bytes) binary += String.fromCharCode(b);
  return btoa(binary);
}

function emptySMBIOSValues(): Record<SMBIOSTextField, string> {
  return {
    manufacturer: "",
    product: "",
    version: "",
    serial: "",
    sku: "",
    family: "",
  };
}

/**
 * Parse smbios1. Values are base64 only when the string carries `base64=1` —
 * an older config may hold plain text that happens to look like base64, and
 * decoding that would turn "Dell" into mojibake.
 */
export function parseSMBIOS(raw: string): ParsedSMBIOS {
  const result: ParsedSMBIOS = { uuid: "", values: emptySMBIOSValues() };
  if (!raw.trim()) return result;

  const kv = parseKVString(raw);
  const isBase64 = pveBoolean(kv.get("base64") ?? "");
  result.uuid = kv.get("uuid") ?? "";
  for (const field of SMBIOS_TEXT_FIELDS) {
    const v = kv.get(field);
    if (v == null || v === "") continue;
    result.values[field] = isBase64 ? decodeBase64(v) : v;
  }
  return result;
}

/**
 * Build smbios1, always base64-encoding the text fields and flagging it.
 * Proxmox's own schema constrains those fields to the base64 alphabet, so a
 * plain value containing a space or comma is rejected outright; encoding
 * unconditionally is what its web UI does too.
 */
export function buildSMBIOS(parsed: ParsedSMBIOS): string {
  const parts: string[] = [];
  if (parsed.uuid) parts.push(`uuid=${parsed.uuid}`);
  let hasText = false;
  for (const field of SMBIOS_TEXT_FIELDS) {
    const v = parsed.values[field];
    if (!v) continue;
    parts.push(`${field}=${encodeBase64(v)}`);
    hasText = true;
  }
  if (parts.length === 0) return "";
  if (hasText) parts.push("base64=1");
  return parts.join(",");
}
