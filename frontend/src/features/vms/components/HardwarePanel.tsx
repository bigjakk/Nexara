import { use, useCallback, useEffect, useRef, useState, useMemo } from "react";
import { useTranslation, Trans } from "react-i18next";
import { useQueryClient } from "@tanstack/react-query";
import {
  AlertTriangle,
  ChevronDown,
  Plus,
  Trash2,
  ArrowUp,
  ArrowDown,
  HardDrive,
  Network,
  Disc,
  Download,
  Usb,
  Cpu,
  Terminal,
  Dice1,
  FolderOpen,
  Key,
  Shield,
  Monitor,
  Pencil,
  type LucideIcon,
} from "lucide-react";
import { cn } from "@/lib/utils";
import { formatBytes } from "@/lib/format";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { Panel } from "@/components/page/Panel";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import {
  useVMConfig,
  useVMPending,
  useSetVMConfig,
  useResizeDisk,
  useDetachDisk,
  useNodeUSBDevices,
  useNodePCIDevices,
  type NodePCIDevice,
  type NodeUSBDevice,
} from "../api/vm-queries";
import {
  useClusterStorage,
  useStorageContent,
} from "@/features/storage/api/storage-queries";
import { useNodeBridges } from "@/features/clusters/api/cluster-queries";
import { MoveDiskDialog } from "@/features/storage/components/DiskActions";
import {
  AddDeviceMenu,
  AddPCIDialog,
  AddRNGDialog,
  AddUSBDialog,
  AddVirtioFSDialog,
} from "./hardware/AddDeviceMenu";
import { DriveOptionsFields } from "./hardware/DriveOptionsFields";
import {
  PendingMarker,
  PendingNote,
  RevertButton,
} from "./hardware/PendingChange";
import { RowsReadOnlyContext } from "./hardware/read-only";
import { usePermissions } from "@/hooks/usePermissions";
import {
  Check,
  Checks,
  DeviceList,
  DeviceRow,
  DisclosureRow,
  Field,
  FieldGrid,
  Group,
  GroupList,
  IconAction,
  PendingBadge,
  SaveBar,
} from "./hardware/HardwareRows";
import {
  clearSaveBarClass,
  fieldInputClass,
  fieldSelectClass,
} from "./hardware/field-classes";
import {
  cpuTypes as fallbackCpuTypes,
  cpuFlags as fallbackCpuFlags,
  watchdogModels,
  watchdogActions,
  keyboardLayouts,
  scsiControllers,
  netModels,
  vgaTypes,
  biosOptions,
  machineTypes as fallbackMachineTypes,
  busTakes,
  diskFormatFor,
  diskFormatOptions,
  diskFormatToSend,
  diskFormatsForStorageType,
  osTypes,
  audioDevices,
} from "../lib/vm-config-constants";
import {
  DRIVE_LIMITS,
  buildDriveOptions,
  driveLimitProblem,
  newDriveOptions,
  parseDriveOptions,
  type DriveOptions,
} from "../lib/drive-options";
import {
  useCluster,
  useClusterNodes,
  useCPUModels,
  useCPUFlags,
  useMachineTypes,
} from "@/features/clusters/api/cluster-queries";
import {
  isNodePVEAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_FEATURES,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import {
  parseNet,
  buildNet,
  parseAgent,
  buildAgent,
  parseVGA,
  buildVGA,
  parseDisk,
  parseDriveMedia,
  buildCDROM,
  isCloudInitVolume,
  parseAudio,
  buildAudio,
  parseStartup,
  buildStartup,
  bootDevices,
  buildBootOrder,
  parseMachine,
  buildMachine,
  dropsIntelViommu,
  parseUSB,
  isRawUSBPassthrough,
  parsePCI,
  isRootOnlyPCI,
  parseRNG,
  rngUnlimited,
  parseVirtioFS,
  parseEFIDisk,
  suggestsCertEnroll,
  withCert2023,
  parseTPMState,
  parseCPU,
  buildCPU,
  DEFAULT_CPU_TYPE,
  normalizeCPU,
  hotplugFeatures,
  hotplugValue,
  parseWatchdog,
  buildWatchdog,
  parseSMBIOS,
  buildSMBIOS,
  SMBIOS_TEXT_FIELDS,
  isStaleDigest,
  parseKVString,
  pveBoolean,
  pveMachinesNewestFirst,
  machineVersionLabel,
} from "../lib/vm-config-parsers";
import { isDefaultKeySegment, splitSegments } from "@/lib/property-string";
import {
  changesAmong,
  pendingChanges,
  revertFields,
  type PendingChange,
} from "../lib/pending-config";
import { cleanDeviceText } from "@/features/mappings/lib/usb-mapping";
import { pciDeviceLabel } from "@/features/mappings/lib/pci-mapping";
import type {
  CPUFlagState,
  ParsedNet,
  SMBIOSTextField,
} from "../lib/vm-config-parsers";
import type { VMConfig } from "../types/vm";
import { describeError } from "@/lib/api-error";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import { checkInteger, checkMacAddress } from "@/lib/field-checks";
import i18n from "@/lib/i18n";

const DISK_KEY_RE = /^(scsi|ide|sata|virtio|efidisk|tpmstate|unused)\d+$/;

/**
 * The drives a boot order may name: verify_bootdev (src/PVE/QemuServer.pm)
 * refuses an EFI disk or a TPM state there. It takes usbN and hostpciN too,
 * which the boot list does not offer.
 */
const BOOT_DISK_KEY_RE = /^(scsi|ide|sata|virtio)\d+$/;

/**
 * The keys each group of the tab shows, for the changes Proxmox has queued
 * until the VM next starts. Memory and Processor are Proxmox's own multiKey
 * rows (www/manager6/qemu/HardwareView.js); a device row has its one key.
 */
const PENDING_GROUP_KEYS = {
  processor: [
    "sockets",
    "cores",
    "cpu",
    "numa",
    "vcpus",
    "cpulimit",
    "cpuunits",
    "affinity",
  ],
  memory: ["memory", "balloon", "shares", "allow-ksm"],
  guest: ["ostype", "agent", "tablet", "localtime"],
  virtualization: ["kvm", "acpi", "hotplug"],
  startup: ["onboot", "protection", "startup"],
  clock: ["startdate", "keyboard", "tdf"],
  migration: ["vmstatestorage", "migrate_downtime", "migrate_speed"],
  power: ["reboot", "freeze", "watchdog"],
  smbios: ["smbios1"],
  display: ["vga", "audio0"],
  firmware: ["bios", "machine", "scsihw"],
  boot: ["boot"],
  meta: ["description", "tags"],
} as const;

/** The device keys each list of the tab holds, for a removal Proxmox has queued. */
const PENDING_DEVICE_RE = {
  firmware: /^(efidisk|tpmstate)\d+$/,
  net: /^net\d+$/,
  other: /^((usb|hostpci|serial|virtiofs)\d+|rng0)$/,
};

/**
 * The memory a config without a memory line runs with: $memory_fmt's
 * `current` default of 512 MiB, which parse_memory returns for an undefined
 * value (src/PVE/QemuServer/Memory.pm).
 */
const DEFAULT_MEMORY = 512;

/**
 * The machine a config naming no machine type runs as: qemu-server's default
 * for x86_64 (default_machine_for_arch, src/PVE/QemuServer/Machine.pm).
 */
const DEFAULT_MACHINE = "pc";

/**
 * The machine type a stored machine value runs: the one it names, or the
 * default.
 */
function machineTypeOf(stored: string): string {
  return parseMachine(stored).type || DEFAULT_MACHINE;
}

/**
 * What a config setting no SCSI controller or OS type runs as: the defaults
 * of qemu-server's scsihw and ostype options ($confdesc,
 * src/PVE/QemuServer.pm).
 */
const DEFAULT_SCSIHW = "lsi";
const DEFAULT_OSTYPE = "other";

/**
 * The machine value Save sends for the type and vIOMMU picked: the stored
 * value itself while both are what it runs, the default for a value naming
 * none included, or else that value with only what changed replaced.
 */
function machineFor(type: string, viommu: string, stored: string): string {
  const kept =
    type === machineTypeOf(stored) ? parseMachine(stored).type : type;
  return buildMachine(kept, stored, viommu);
}

/** All smbios1 text fields blank — the shape parseSMBIOS/buildSMBIOS expect. */
function emptySmbios(): Record<SMBIOSTextField, string> {
  return {
    manufacturer: "",
    product: "",
    version: "",
    serial: "",
    sku: "",
    family: "",
  };
}

const diskBusTypes = [
  {
    value: "scsi",
    get label() {
      return i18n.t("vms:hardwarePanel.scsi");
    },
    max: 30,
  },
  {
    value: "virtio",
    get label() {
      return i18n.t("vms:hardwarePanel.virtIOBlock");
    },
    max: 15,
  },
  {
    value: "sata",
    get label() {
      return i18n.t("vms:hardwarePanel.sata");
    },
    max: 5,
  },
  {
    value: "ide",
    get label() {
      return i18n.t("vms:hardwarePanel.ide");
    },
    max: 3,
  },
] as const;

interface HardwarePanelProps {
  clusterId: string;
  vmId: string;
  vmStatus: string;
  nodeName: string;
}

/**
 * A raw usbN host as the node knows it: "Product (1234:5678)" for a
 * vendor:product id, "Product (1-2)" for a port, or the host alone when the
 * node lists nothing there. qemu-server takes the id with or without 0x
 * ($USB_ID_RE, src/PVE/QemuServer/USB.pm); the node lists it without.
 */
function usbHostLabel(
  host: string,
  devices: NodeUSBDevice[] | undefined,
): string {
  const id = host.toLowerCase().replace(/0x/g, "");
  const match = devices?.find(
    (d) =>
      `${d.vendid}:${d.prodid}` === id ||
      `${String(d.busnum)}-${d.usbpath}` === host,
  );
  // The device names itself, so its text is cleaned before it is shown.
  const name =
    cleanDeviceText(match?.product ?? "") ||
    cleanDeviceText(match?.manufacturer ?? "");
  return name ? `${name} (${host})` : host;
}

/**
 * A raw hostpciN host as the node knows it: "Device (0000:01:00.0)", or the
 * host alone when the node lists nothing there. qemu-server takes the domain
 * as optional ("01:00.0" is 0000:01:00.0) and the function too — the whole
 * device, named here after function 0.
 */
function pciHostLabel(
  host: string,
  devices: NodePCIDevice[] | undefined,
): string {
  const full = host.split(":").length === 2 ? `0000:${host}` : host;
  const record = /\.[0-9a-f]$/i.test(full) ? full : `${full}.0`;
  const match = devices?.find((d) => d.id === record.toLowerCase());
  return match ? `${pciDeviceLabel(match)} (${host})` : host;
}

function str(val: unknown): string {
  if (val == null) return "";
  if (typeof val === "string") return val;
  if (typeof val === "number" || typeof val === "boolean") return String(val);
  return JSON.stringify(val);
}

function num(val: unknown): number {
  if (val == null) return 0;
  const n = Number(val);
  return Number.isNaN(n) ? 0 : n;
}

function bool01(val: unknown): boolean {
  return Number(val) === 1;
}

/**
 * localtime as the tab picks it, as Proxmox's Options does: "" for its
 * default, on for a Windows OS type (Cfg2Cmd/Timer.pm), else "1" or "0".
 */
function localtimeChoice(config: VMConfig): string {
  const value = config["localtime"];
  if (value == null) return "";
  return pveBoolean(str(value)) ? "1" : "0";
}

/** A property string's default key: "snp" in "snp,no-debug=1" or "type=snp". */
function defaultKeyOf(raw: string, key: string): string {
  return (
    splitSegments(raw).find((s) => isDefaultKeySegment(s, key))?.value ?? ""
  );
}

/*
 * The settings only root@pam may change ($check_vm_modify_config_perm,
 * src/PVE/API2/Qemu.pm), rendered as Proxmox's Options and Hardware views
 * render them (qemu/Options.js, qemu/Architecture.js, Utils.js).
 */
const SEV_TYPES: Record<string, string> = {
  std: "AMD SEV",
  es: "AMD SEV-ES",
  snp: "AMD SEV-SNP",
};

function describeSev(raw: string): string {
  const name = SEV_TYPES[defaultKeyOf(raw, "type")];
  return name ? `${name} (${raw})` : raw;
}

function describeTdx(raw: string): string {
  return defaultKeyOf(raw, "type") === "tdx" ? `Intel (${raw})` : raw;
}

function describeSpice(raw: string): string {
  const kv = parseKVString(raw);
  const parts: string[] = [];
  if (pveBoolean(kv.get("foldersharing") ?? "")) {
    parts.push(i18n.t("vms:hardwarePanel.spiceFolderSharing"));
  }
  const streaming = kv.get("videostreaming");
  if (streaming === "all" || streaming === "filter") {
    parts.push(
      i18n.t("vms:hardwarePanel.spiceVideoStreaming", { mode: streaming }),
    );
  }
  return parts.length > 0
    ? parts.join(", ")
    : i18n.t("vms:hardwarePanel.none");
}

function describeArch(raw: string): string {
  if (raw === "" || raw === "x86_64") {
    return i18n.t("vms:hardwarePanel.archX86");
  }
  if (raw === "aarch64") return i18n.t("vms:hardwarePanel.archArm");
  return i18n.t("vms:hardwarePanel.archUnknown");
}

/** A setting only root@pam may change: shown, never an edit. */
function RootOnlyField({
  label,
  value,
  note = false,
}: {
  label: string;
  value: string;
  /** Say under it who may change it, where its group does not. */
  note?: boolean;
}) {
  const { t } = useTranslation("vms");
  return (
    <Field
      label={label}
      note={
        note && (
          <p className="mt-1 text-[12.5px] text-muted-foreground">
            {t("hardwarePanel.onlyRootCanChangeIt")}
          </p>
        )
      }
    >
      <Input readOnly value={value} className={fieldInputClass} />
    </Field>
  );
}

/**
 * One NIC's state: every field parseNet reads. Save rebuilds each NIC on its
 * stored value (buildNet): an untouched NIC is not sent, and an edited one
 * keeps every option this panel does not edit exactly as stored.
 */
type NICEdit = ParsedNet;

/** Multiqueue as $net_fmt takes it: queues, an integer from 0 to 64. */
function checkQueues(text: string) {
  return checkInteger(text, 0, 64);
}

/** A NIC as Save writes it: the MAC as its check reads it, trimmed. */
function savedNic(nic: NICEdit): NICEdit {
  const mac = checkMacAddress(nic.mac);
  return {
    ...nic,
    mac: mac.ok ? mac.value : nic.mac,
    multiqueue: nic.multiqueue.trim(),
  };
}

/**
 * A <select> whose configured value may not be in the option list — an
 * inactive storage, a keyboard layout Proxmox added later. Without this, a
 * controlled select whose value matches no option shows its FIRST option
 * (react-dom's updateOptions selects the first one not disabled), often the
 * "" one ("Automatic"/"None"), while state still holds the real value; one
 * click then silently reassigns it. The option is built from `value`: pass
 * the STORED value and it stays in the list after another pick, so it can be
 * picked back.
 */
function CurrentValueOption({
  value,
  known,
}: {
  value: string;
  known: string[];
}) {
  const { t } = useTranslation("vms");
  if (!value || known.includes(value)) return null;
  return (
    <option value={value}>{t("hardwarePanel.valueCurrent", { value })}</option>
  );
}

/** The hotplug option's values, as the tab names them. */
const HOTPLUG_LABELS = {
  get network() {
    return i18n.t("vms:hardwarePanel.hotplugNetwork");
  },
  get disk() {
    return i18n.t("vms:hardwarePanel.hotplugDisk");
  },
  get usb() {
    return i18n.t("vms:hardwarePanel.hotplugUsb");
  },
  get memory() {
    return i18n.t("vms:hardwarePanel.hotplugMemory");
  },
  get cpu() {
    return i18n.t("vms:hardwarePanel.hotplugCpu");
  },
} as const;

const SMBIOS_LABELS: Record<SMBIOSTextField, string> = {
  get manufacturer() {
    return i18n.t("vms:hardwarePanel.smbiosManufacturer");
  },
  get product() {
    return i18n.t("vms:hardwarePanel.smbiosProduct");
  },
  get version() {
    return i18n.t("vms:hardwarePanel.smbiosVersion");
  },
  get serial() {
    return i18n.t("vms:hardwarePanel.smbiosSerial");
  },
  get sku() {
    return i18n.t("vms:hardwarePanel.smbiosSku");
  },
  get family() {
    return i18n.t("vms:hardwarePanel.smbiosFamily");
  },
};

/** Returns a human-readable label for a bootable device key. */
function bootDeviceLabel(
  key: string,
  config: VMConfig,
): { label: string; type: "disk" | "cdrom" | "net" | "other" } {
  if (/^net\d+$/.test(key)) {
    const raw = str(config[key]);
    const bridge = raw.match(/bridge=([^,]+)/)?.[1] ?? "";
    return {
      label: bridge
        ? i18n.t("vms:hardwarePanel.bootNetworkBridge", { key, bridge })
        : i18n.t("vms:hardwarePanel.bootNetwork", { key }),
      type: "net",
    };
  }
  const val = str(config[key]);
  const drive = parseDriveMedia(val);
  if (drive.cdrom) {
    const iso = drive.file;
    return {
      label:
        iso && iso !== "none"
          ? i18n.t("vms:hardwarePanel.bootCdromIso", { key, iso })
          : i18n.t("vms:hardwarePanel.bootCdromEmpty", { key }),
      type: "cdrom",
    };
  }
  if (DISK_KEY_RE.test(key)) {
    const storage = val.split(":")[0] ?? "";
    const size = val.match(/size=([^,]+)/)?.[1] ?? "";
    return {
      label: storage
        ? size
          ? i18n.t("vms:hardwarePanel.bootDiskStorageSize", {
              key,
              storage,
              size,
            })
          : i18n.t("vms:hardwarePanel.bootDiskStorage", { key, storage })
        : size
          ? i18n.t("vms:hardwarePanel.bootDiskSize", { key, size })
          : i18n.t("vms:hardwarePanel.bootDisk", { key }),
      type: "disk",
    };
  }
  return { label: key, type: "other" };
}

/** The icon and name of the device a key holds, its value now telling a drive's kind. */
function deviceLook(
  key: string,
  current: string,
): { icon: LucideIcon; title: string } {
  const named = (icon: LucideIcon, name: string) => ({
    icon,
    title: i18n.t(`vms:hardwarePanel.${name}`),
  });
  if (/^net\d+$/.test(key)) return named(Network, "networkDevice");
  if (/^usb\d+$/.test(key)) return named(Usb, "usbDevice");
  if (/^hostpci\d+$/.test(key)) return named(Cpu, "pciDevice");
  if (/^serial\d+$/.test(key)) return named(Terminal, "serialPort");
  if (key === "rng0") return named(Dice1, "virtIORNG");
  if (/^virtiofs\d+$/.test(key)) return named(FolderOpen, "virtioFSShare");
  if (key.startsWith("efidisk")) return named(Key, "efiDisk");
  if (key.startsWith("tpmstate")) return named(Shield, "tpmState");
  const drive = parseDriveMedia(current);
  if (drive.cdrom && isCloudInitVolume(drive.file))
    return named(Monitor, "cloudInitDrive");
  if (drive.cdrom) return named(Disc, "cdDvdDrive");
  return named(HardDrive, "hardDisk");
}

/** Per-disk editable options tracked in local state. */
interface DiskEdit {
  options: DriveOptions;
  newSize: string;
}

/** The bus a drive key is on: scsi0 is on scsi. */
function busOf(key: string): string {
  return key.replace(/\d+$/, "");
}

/** A disk's options as its row sums them up: what differs from a bare disk. */
function driveOptionChips(o: DriveOptions, bus: string): string[] {
  const chips: string[] = [];
  const say = (key: string, values: Record<string, string> = {}) =>
    chips.push(i18n.t(`vms:hardwarePanel.${key}`, values));
  if (o.cache) say("cacheCache", { cache: o.cache });
  if (o.aio) say("aioMode", { aio: o.aio });
  if (o.discard) say("discard");
  if (o.ssd && busTakes(bus, "ssd")) say("ssdEmulation");
  if (o.iothread && busTakes(bus, "iothread")) say("ioThread");
  if (o.ro && busTakes(bus, "ro")) say("readOnlyChip");
  if (!o.backup) say("notInBackups");
  if (o.noReplicate) say("skipsReplication");
  if (DRIVE_LIMITS.some((l) => o.limits[l.key].trim() !== "")) {
    say("ioLimited");
  }
  return chips;
}

/**
 * A role without manage:vm, which the config route takes, sees the tab
 * read-only.
 */
export function HardwarePanel(props: HardwarePanelProps) {
  const { hasPermission } = usePermissions();
  return (
    <RowsReadOnlyContext value={!hasPermission("manage", "vm")}>
      <HardwarePanelBody {...props} />
    </RowsReadOnlyContext>
  );
}

function HardwarePanelBody({
  clusterId,
  vmId,
  vmStatus,
  nodeName,
}: HardwarePanelProps) {
  const { t } = useTranslation("vms");
  const readOnly = use(RowsReadOnlyContext);
  const { data: config, isLoading } = useVMConfig(clusterId, vmId);
  const setConfigMutation = useSetVMConfig();
  const resizeMutation = useResizeDisk();
  // The panel shows a failed save or resize in its save bar, and a delete's in
  // its dialog; one that lands after either has gone is toasted instead. One
  // Save can resize several disks over one mutation, so their failures are
  // kept here rather than read from its state, which holds only the last.
  const settle = useSaveOutcome();
  // A resize follows the config write, from its onSuccess or onLateSuccess,
  // so it has an instance of its own.
  const settleResize = useSaveOutcome();
  const [resizeErrors, setResizeErrors] = useState<string[]>([]);
  // A stale digest is answered by reading the config again, when the
  // operator asks: the query is kept 5 minutes, and nothing refreshes it
  // after a refused Save.
  const queryClient = useQueryClient();
  const reloadConfig = () => {
    setConfigMutation.reset();
    void queryClient.invalidateQueries({
      queryKey: ["clusters", clusterId, "vms", vmId, "config"],
    });
  };

  // What Proxmox has queued for the VM's next start. The config read above,
  // with the queue applied, stays what the fields edit; these mark it. Revert
  // drops a queued change, its own write, and the config read again after it
  // re-reads every field, so it asks first while there are unsaved edits.
  const { data: queuedRows } = useVMPending(
    clusterId,
    vmId,
    str(config?.["digest"]),
  );
  const queued = useMemo(() => pendingChanges(queuedRows), [queuedRows]);
  // A device whose removal is queued holds its slot until then: Proxmox's
  // Add menu counts it, so an add here must not take it either.
  const queuedRemovalKeys = useMemo(
    () => [...queued.values()].filter((c) => c.removal).map((c) => c.key),
    [queued],
  );
  const revertMutation = useSetVMConfig();
  const settleRevert = useSaveOutcome();
  const [revertAsked, setRevertAsked] = useState<
    readonly PendingChange[] | null
  >(null);

  // Removing an unusedN key DESTROYS the volume it holds, if this VM owns it:
  // Proxmox frees it on the spot, where removing a live drive only parks its
  // volume as unusedN. So it is not staged for Save with the reversible edits.
  // It is confirmed, then sent at once through the detach route, whose audit
  // row names the volume the key held.
  const detachDisk = useDetachDisk();
  const [unusedToDelete, setUnusedToDelete] = useState<{
    key: string;
    volume: string;
  } | null>(null);
  const settleDelete = useSaveOutcome(unusedToDelete?.key ?? null);

  // Removing a cloud-init drive frees its volume, where removing an ISO drive
  // only empties a slot (vmconfig_register_unused_drive,
  // src/PVE/QemuServer.pm). So it is staged like the other removals, but only
  // once this confirmation says so.
  const [cloudInitToRemove, setCloudInitToRemove] = useState<{
    key: string;
    volume: string;
  } | null>(null);
  // Where focus goes once that confirmation stages the removal: the Remove
  // button that opened it is gone, replaced by the row's Undo.
  const cdromList = useRef<HTMLDivElement>(null);

  // Which device rows have their editor open, and whether the rarely used
  // options are showing. Display only: closing a row keeps what was typed.
  const [openRows, setOpenRows] = useState<Set<string>>(new Set());
  const [advancedOpen, setAdvancedOpen] = useState(false);

  // What this cluster's Proxmox VE lets an API token add or change: an RNG
  // and a VirtioFS share from 8.4. A release not known yet is offered both.
  const { data: cluster } = useCluster(clusterId);
  const pveRelease = cluster?.pve_version ?? "";
  const offersFrom = (min: string) =>
    !isPVEVersionKnown(pveRelease) || isPVEAtLeast(pveRelease, min);
  const offersRng = offersFrom(PVE_FEATURES.RNG_FOR_TOKENS);
  const offersVirtiofs = offersFrom(PVE_FEATURES.VIRTIOFS);
  // Enroll Updated Certificates is the node's: pve-manager 9.1.7 offers it.
  const { data: clusterNodes } = useClusterNodes(clusterId);
  const nodeVersion =
    clusterNodes?.find((n) => n.name === nodeName)?.pve_version ?? "";
  const offersCertEnroll =
    !isPVEVersionKnown(nodePVEVersion(nodeVersion)) ||
    isNodePVEAtLeast(nodeVersion, PVE_NODE_FEATURES.EFI_MS_CERT_2023);
  // The agent's freeze-fs goes under that name only to a node known to have
  // it (qemu-server's rename, pve-manager 9.1.7); every node reads its older
  // name, freeze-fs-on-backup. Sync time on resume is the node's from 9.2.33.
  const nodeVersionKnown = isPVEVersionKnown(nodePVEVersion(nodeVersion));
  const freezeFsKey =
    nodeVersionKnown &&
    isNodePVEAtLeast(nodeVersion, PVE_NODE_FEATURES.AGENT_FREEZE_FS)
      ? "freeze-fs"
      : "freeze-fs-on-backup";
  const nodeOffersSyncTime =
    !nodeVersionKnown ||
    isNodePVEAtLeast(nodeVersion, PVE_NODE_FEATURES.AGENT_SYNC_TIME_ON_RESUME);
  // Asked first: it is staged once the BitLocker warning is read.
  const [certEnrollAsked, setCertEnrollAsked] = useState(false);

  // USB/PCI device listing from node
  const { data: usbDevices } = useNodeUSBDevices(clusterId, nodeName);
  const { data: pciDevices } = useNodePCIDevices(clusterId, nodeName);
  const { data: bridges } = useNodeBridges(clusterId, nodeName);
  const bridgeNames = useMemo(
    () => bridges?.map((b) => b.iface) ?? [],
    [bridges],
  );

  // Dynamic CPU models from Proxmox
  const { data: rawCpuModels } = useCPUModels(clusterId, nodeName);
  const cpuTypes = useMemo(() => {
    if (!rawCpuModels || rawCpuModels.length === 0)
      return fallbackCpuTypes.map((t) => t);
    return [...rawCpuModels]
      .sort((a, b) => {
        if (a.custom !== b.custom) return a.custom ? -1 : 1;
        return a.name.localeCompare(b.name);
      })
      .map((m) => m.name);
  }, [rawCpuModels]);

  // Dynamic CPU flags from Proxmox. Falls back to the built-in list when the
  // cluster predates the cpu-flags endpoint (handler returns an empty list).
  const { data: rawCpuFlags } = useCPUFlags(clusterId, nodeName);
  const cpuFlagList = useMemo(() => {
    if (!rawCpuFlags || rawCpuFlags.length === 0)
      // Fallback list: nothing is known about per-node support, which is not
      // the same as knowing no node supports the flag — hence null.
      return fallbackCpuFlags.map((f) => ({
        name: f.name,
        description: f.description,
        supportedOn: null as string[] | null,
      }));
    // Deliberately not re-sorted. Proxmox hoists nested-virt to the front and
    // pushes flags no node supports to the back (query_available_cpu_flags);
    // sorting by name here would throw both signals away.
    return rawCpuFlags.map((f) => ({
      name: f.name,
      description: f.description ?? "",
      supportedOn: f.supported_on,
    }));
  }, [rawCpuFlags]);

  // Dynamic machine types from Proxmox
  const { data: rawMachineTypes } = useMachineTypes(clusterId, nodeName);
  const machineTypes = useMemo(() => {
    if (!rawMachineTypes || rawMachineTypes.length === 0) {
      return [...fallbackMachineTypes];
    }
    // Newest first, each named by its version, as Proxmox's Machine editor.
    const pveTypes = pveMachinesNewestFirst(rawMachineTypes);
    const result: { value: string; label: string }[] = [];
    const q35pve = pveTypes.find((mt) => mt.id.includes("q35"));
    const i440pve = pveTypes.find((mt) => mt.id.includes("i440fx"));
    if (q35pve)
      result.push({
        value: q35pve.id,
        label: t("hardwarePanel.idRecommended", {
          id: machineVersionLabel(q35pve),
        }),
      });
    if (i440pve)
      result.push({ value: i440pve.id, label: machineVersionLabel(i440pve) });
    for (const mt of pveTypes) {
      if (mt.id !== q35pve?.id && mt.id !== i440pve?.id) {
        result.push({ value: mt.id, label: machineVersionLabel(mt) });
      }
    }
    result.push({ value: "q35", label: t("hardwarePanel.q35Generic") });
    result.push({ value: "pc", label: t("hardwarePanel.i440fxGeneric") });
    return result;
  }, [rawMachineTypes, t]);

  // --- Original config snapshot for diff comparison ---
  const [original, setOriginal] = useState<VMConfig | null>(null);

  // --- Generic device state for new device types ---
  const [pendingDeviceAdds, setPendingDeviceAdds] = useState<
    Record<string, string>
  >({});
  const [deviceRemovals, setDeviceRemovals] = useState<Set<string>>(new Set());
  // Devices edited in their dialogs (USB, RNG, VirtioFS, ...): the new value,
  // built on the stored one, by key. The row says Edited and offers Undo.
  const [deviceEdits, setDeviceEdits] = useState<Record<string, string>>({});
  const [editingDevice, setEditingDevice] = useState<string | null>(null);

  // --- Multi-NIC state ---
  const [nicEdits, setNicEdits] = useState<Record<string, NICEdit>>({});

  // --- CPU ---
  const [cores, setCores] = useState("1");
  const [sockets, setSockets] = useState("1");
  const [cpuType, setCpuType] = useState(DEFAULT_CPU_TYPE);
  // Only explicitly-set flags live here; anything absent is Proxmox's default.
  const [cpuFlagStates, setCpuFlagStates] = useState<
    Record<string, Exclude<CPUFlagState, "default">>
  >({});
  // cpu= options with no UI (hidden, phys-bits, hv-vendor-id, …), carried
  // through untouched so editing the model or a flag cannot drop them.
  const [cpuExtra, setCpuExtra] = useState<Map<string, string>>(new Map());

  const setCpuFlagCount = Object.keys(cpuFlagStates).length;

  // A flag the config sets but Proxmox no longer lists still needs a control,
  // or saving any other CPU change would silently strip it. Derived from the
  // loaded config rather than current state, so setting such a flag back to
  // Default does not make its own row disappear mid-edit.
  const cpuFlagRows = useMemo(() => {
    const known = new Set(cpuFlagList.map((f) => f.name));
    const extras = Object.keys(parseCPU(str(original?.["cpu"] ?? "")).flags)
      .filter((n) => !known.has(n))
      .sort()
      .map((name) => ({
        name,
        description: "",
        supportedOn: null as string[] | null,
      }));
    return [...cpuFlagList, ...extras];
  }, [cpuFlagList, original]);
  const [numa, setNuma] = useState(false);
  const [cpulimit, setCpulimit] = useState("");
  const [vcpus, setVcpus] = useState("");
  const [cpuunits, setCpuunits] = useState("");

  // --- Memory ---
  const [memory, setMemory] = useState(String(DEFAULT_MEMORY));
  // memory is a $memory_fmt property string whose `current` is required, so
  // qemu-server refuses "" (and the whole Save with it); deleted, it reads as
  // the format's default of 512 MiB (Memory.pm parse_memory). Neither is what
  // a cleared field means, so a Save waits until it has a value.
  const memoryMissing = memory === "";
  const [balloon, setBalloon] = useState("");
  const [shares, setShares] = useState("");
  const [allowKsm, setAllowKsm] = useState(true);

  // --- System ---
  const [bios, setBios] = useState("seabios");
  const [machine, setMachine] = useState(DEFAULT_MACHINE);
  const [viommu, setViommu] = useState("");
  const [scsihw, setScsihw] = useState(DEFAULT_SCSIHW);
  const [agentEnabled, setAgentEnabled] = useState(false);
  const [agentFstrim, setAgentFstrim] = useState(false);
  const [agentFreezeFs, setAgentFreezeFs] = useState(true);
  const [agentSyncTime, setAgentSyncTime] = useState(false);
  const [agentType, setAgentType] = useState("");
  const [kvmEnabled, setKvmEnabled] = useState(true);
  const [acpi, setAcpi] = useState(true);

  // --- Boot / Options ---
  const [onboot, setOnboot] = useState(false);
  const [tablet, setTablet] = useState(true);
  const [hotplug, setHotplug] = useState<string[]>([]);
  const [bootOrder, setBootOrder] = useState<
    Array<{ device: string; enabled: boolean }>
  >([]);
  const [ostype, setOstype] = useState(DEFAULT_OSTYPE);
  const [protection, setProtection] = useState(false);
  const [localtime, setLocaltime] = useState("");
  const [startupOrder, setStartupOrder] = useState("");
  const [startupUp, setStartupUp] = useState("");
  const [startupDown, setStartupDown] = useState("");
  const [freeze, setFreeze] = useState(false);
  const [reboot, setReboot] = useState(true);
  const [tdf, setTdf] = useState(false);
  const [startdate, setStartdate] = useState("");
  const [keyboard, setKeyboard] = useState("");
  const [vmstatestorage, setVmstatestorage] = useState("");
  const [migrateDowntime, setMigrateDowntime] = useState("");
  const [migrateSpeed, setMigrateSpeed] = useState("");
  const [watchdogModel, setWatchdogModel] = useState("");
  const [watchdogAction, setWatchdogAction] = useState("");
  const [smbiosUuid, setSmbiosUuid] = useState("");
  const [smbios, setSmbios] =
    useState<Record<SMBIOSTextField, string>>(emptySmbios);

  // --- Network is handled by nicEdits state ---

  // --- Display ---
  // "" is no type set: no vga line, or one with only other options
  // (memory=32, clipboard=vnc). Proxmox picks the type; shown as "Default".
  const [vgaType, setVgaType] = useState("");
  const [vgaMemory, setVgaMemory] = useState("");
  const [vgaClipboard, setVgaClipboard] = useState("");
  const [audioDevice, setAudioDevice] = useState("");
  const [audioDriver, setAudioDriver] = useState("spice");

  // The values as STORED behind every select's "(current)" option. Taken
  // from the loaded config, not the edit state, as cpuFlagRows is: picking
  // another value then leaves the stored one in the list, so it can be
  // picked back. Each is read the way the populate effect reads it.
  const storedNics = useMemo(() => {
    const nics: Record<string, ParsedNet> = {};
    for (const [key, val] of Object.entries(original ?? {})) {
      if (/^net\d+$/.test(key)) nics[key] = parseNet(str(val));
    }
    return nics;
  }, [original]);
  // A MAC or Multiqueue typed that Proxmox refuses (pve_verify_mac_addr:
  // unicast, with colons; queues 0-64) holds Save, as Proxmox would refuse
  // the whole write.
  const nicInvalid = Object.entries(nicEdits).some(([key, nic]) => {
    if (deviceRemovals.has(key)) return false;
    const stored = storedNics[key];
    return (
      (nic.mac !== (stored?.mac ?? "") && !checkMacAddress(nic.mac).ok) ||
      (nic.multiqueue !== (stored?.multiqueue ?? "") &&
        !checkQueues(nic.multiqueue).ok)
    );
  });
  const storedVga = useMemo(
    () => parseVGA(str(original?.["vga"] ?? "")),
    [original],
  );
  const storedVgaType = storedVga.type;
  // A display memory Proxmox refuses ($vga_fmt: an integer from 4 to 512)
  // holds Save, as Proxmox would refuse the whole write.
  const vgaMemoryInvalid =
    vgaMemory !== storedVga.memory && !checkInteger(vgaMemory, 4, 512).ok;
  const storedSelects = useMemo(() => {
    const wd = parseWatchdog(str(original?.["watchdog"] ?? ""));
    return {
      ostype: str(original?.["ostype"] ?? DEFAULT_OSTYPE),
      cpuType: parseCPU(str(original?.["cpu"] ?? "")).model || DEFAULT_CPU_TYPE,
      bios: str(original?.["bios"] ?? "seabios"),
      audio: parseAudio(str(original?.["audio0"] ?? "")).device,
      machine: machineTypeOf(str(original?.["machine"] ?? "")),
      scsihw: str(original?.["scsihw"] ?? DEFAULT_SCSIHW),
      keyboard: str(original?.["keyboard"] ?? ""),
      vmstatestorage: str(original?.["vmstatestorage"] ?? ""),
      watchdogModel: wd.model,
      watchdogAction: wd.action,
    };
  }, [original]);

  // --- CD/DVD (all devices with media=cdrom) ---
  const [cdromEdits, setCdromEdits] = useState<Record<string, string>>({});
  const [cdromStorageId, setCdromStorageId] = useState("");

  // --- Meta ---
  const [description, setDescription] = useState("");
  const [tags, setTags] = useState("");

  // --- Disk edits (keyed by device name e.g. "scsi0") ---
  const [diskEdits, setDiskEdits] = useState<Record<string, DiskEdit>>({});
  // --- Disks pending removal ---
  const [disksToRemove, setDisksToRemove] = useState<Set<string>>(new Set());
  // --- Add-disk form ---
  const [showAddDisk, setShowAddDisk] = useState(false);
  const [addDiskBus, setAddDiskBus] = useState("scsi");
  const [addDiskStorage, setAddDiskStorage] = useState("");
  const [addDiskSize, setAddDiskSize] = useState("32");
  const [addDiskFormat, setAddDiskFormat] = useState("qcow2");
  const [addDiskOptions, setAddDiskOptions] = useState<DriveOptions>(() =>
    newDriveOptions("scsi", DEFAULT_SCSIHW),
  );
  // An unused disk's Attach, one at a time: a bus and the options a new disk
  // starts from, as Proxmox's disk editor attaches one (HDEdit.js).
  const [attachOpen, setAttachOpen] = useState<string | null>(null);
  const [attachBus, setAttachBus] = useState("scsi");
  const [attachOptions, setAttachOptions] = useState<DriveOptions>(() =>
    newDriveOptions("scsi", DEFAULT_SCSIHW),
  );
  // --- Pending new disks to add on save ---
  const [pendingNewDisks, setPendingNewDisks] = useState<
    Array<{
      key: string;
      storage: string;
      size: string;
      format: string;
      bus: string;
      options: DriveOptions;
    }>
  >([]);

  const { data: storages } = useClusterStorage(clusterId);

  // Filter storages that support disk images, deduplicated by storage name
  const diskStorages = useMemo(() => {
    if (!storages) return [];
    const seen = new Set<string>();
    return storages.filter((s) => {
      if (!s.content.includes("images") || !s.enabled || !s.active)
        return false;
      if (seen.has(s.storage)) return false;
      seen.add(s.storage);
      return true;
    });
  }, [storages]);
  // The new disk's store type decides the formats it offers and sends: qcow2
  // sent to thin LVM, RBD or ZFS was refused ("unsupported format 'qcow2'").
  const addDiskType = diskStorages.find(
    (s) => s.storage === addDiskStorage,
  )?.type;
  const addDiskFormats = diskFormatsForStorageType(addDiskType);
  const addDiskProblem = driveLimitProblem(
    buildDriveOptions(addDiskOptions, "", addDiskBus),
  );

  // Filter storages that support ISO content, deduplicated by storage name
  const isoStorages = useMemo(() => {
    if (!storages) return [];
    const seen = new Set<string>();
    return storages.filter((s) => {
      if (!s.content.includes("iso") || !s.enabled || !s.active) return false;
      if (seen.has(s.storage)) return false;
      seen.add(s.storage);
      return true;
    });
  }, [storages]);

  // Fetch ISO content from the selected storage
  const { data: isoContent } = useStorageContent(clusterId, cdromStorageId);
  const isoFiles = useMemo(() => {
    if (!isoContent) return [];
    return isoContent.filter((item) => item.content === "iso");
  }, [isoContent]);

  // Auto-select ISO storage: prefer the one matching a mounted ISO, else first available
  useEffect(() => {
    if (isoStorages.length === 0) return;
    if (cdromStorageId) return;
    // If an ISO is mounted (e.g. "local:iso/ubuntu.iso"), match by storage name prefix
    const mountedIso = Object.values(cdromEdits).find(
      (v) => v !== "none" && v.includes(":"),
    );
    if (mountedIso) {
      const storageName = mountedIso.split(":")[0];
      const match = isoStorages.find((s) => s.storage === storageName);
      if (match) {
        setCdromStorageId(match.id);
        return;
      }
    }
    setCdromStorageId(isoStorages[0]?.id ?? "");
  }, [isoStorages, cdromStorageId, cdromEdits]);

  function updateDiskEdit(key: string, partial: Partial<DiskEdit>) {
    setDiskEdits((prev) => ({
      ...prev,
      [key]: {
        ...(prev[key] ?? {
          options: parseDriveOptions(str(original?.[key] ?? "")),
          newSize: "",
        }),
        ...partial,
      },
    }));
  }

  /** Opens Add disk on Proxmox's create defaults for the bus picked. */
  function openAddDisk() {
    setAddDiskOptions(newDriveOptions(addDiskBus, scsihw));
    setShowAddDisk(true);
  }

  // The IO thread default follows the bus, as Proxmox's editor binds it.
  function pickAddDiskBus(bus: string) {
    setAddDiskBus(bus);
    setAddDiskOptions((prev) => ({
      ...prev,
      iothread: newDriveOptions(bus, scsihw).iothread,
    }));
  }

  function findNextDiskIndex(bus: string): number {
    const busInfo = diskBusTypes.find((b) => b.value === bus);
    const maxIdx = busInfo?.max ?? 15;
    const usedIndices = new Set<number>();
    // From existing config
    if (config) {
      for (const key of Object.keys(config)) {
        if (key.startsWith(bus)) {
          const idx = parseInt(key.slice(bus.length), 10);
          if (!Number.isNaN(idx)) usedIndices.add(idx);
        }
      }
    }
    // From everything staged: all three land in one fields map on Save. And
    // a drive whose removal Proxmox has queued, which still holds its slot.
    const stagedKeys = [
      ...pendingNewDisks.map((d) => d.key),
      ...Object.keys(pendingDeviceAdds),
      ...Object.keys(cdromEdits),
      ...queuedRemovalKeys,
    ];
    for (const key of stagedKeys) {
      if (key.startsWith(bus)) {
        const idx = parseInt(key.slice(bus.length), 10);
        if (!Number.isNaN(idx)) usedIndices.add(idx);
      }
    }
    for (let i = 0; i <= maxIdx; i++) {
      if (!usedIndices.has(i) && !disksToRemove.has(`${bus}${String(i)}`))
        return i;
    }
    return maxIdx;
  }

  function handleAddDisk() {
    const idx = findNextDiskIndex(addDiskBus);
    const key = `${addDiskBus}${String(idx)}`;
    setPendingNewDisks((prev) => [
      ...prev,
      {
        key,
        storage: addDiskStorage,
        size: addDiskSize,
        format: diskFormatToSend(addDiskType, addDiskFormat) ?? "",
        bus: addDiskBus,
        options: addDiskOptions,
      },
    ]);
    setShowAddDisk(false);
    setAddDiskSize("32");
    setAddDiskFormat("qcow2");
  }

  function toggleAttach(key: string) {
    if (attachOpen === key) {
      setAttachOpen(null);
      return;
    }
    setAttachBus("scsi");
    setAttachOptions(newDriveOptions("scsi", scsihw));
    setAttachOpen(key);
  }

  function pickAttachBus(bus: string) {
    setAttachBus(bus);
    setAttachOptions((prev) => ({
      ...prev,
      iothread: newDriveOptions(bus, scsihw).iothread,
    }));
  }

  // Staged as a drive on the bus's next free slot; Save writes it, and
  // Proxmox takes the unusedN off once its volume is a drive's.
  function handleAttach(volume: string) {
    const key = `${attachBus}${String(findNextDiskIndex(attachBus))}`;
    setPendingDeviceAdds((prev) => ({
      ...prev,
      [key]: buildDriveOptions(attachOptions, volume, attachBus),
    }));
    setAttachOpen(null);
  }

  function handleRemoveDisk(key: string) {
    setDisksToRemove((prev) => new Set(prev).add(key));
  }

  function handleUndoRemoveDisk(key: string) {
    setDisksToRemove((prev) => {
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  }

  function handleRemovePendingDisk(key: string) {
    setPendingNewDisks((prev) => prev.filter((d) => d.key !== key));
  }

  function openUnusedDelete(key: string, volume: string) {
    // A failure left over from the last attempt belongs to that one. Cleared
    // here, on the way in, so it holds however the dialog was last closed.
    detachDisk.reset();
    setUnusedToDelete({ key, volume });
  }

  function closeUnusedDelete() {
    setUnusedToDelete(null);
  }

  // The staged changes: disks and devices marked for removal, and new ones
  // waiting for Save. The populate effect below re-reads every field when the
  // config changes, and clears these with them: left in place across a disk
  // move, which changes the config when it finishes, or a change made
  // elsewhere, a later Save would apply them without the edits that went with
  // them. A Save and an unused-disk delete clear them too, as soon as they
  // succeed, through this one list, so the two cannot drift apart.
  const clearStagedChanges = useCallback(() => {
    setDisksToRemove(new Set());
    setPendingNewDisks([]);
    setPendingDeviceAdds({});
    setDeviceRemovals(new Set());
    setDeviceEdits({});
    // A dialog open on the config that went would build on the wrong value.
    setEditingDevice(null);
    setAttachOpen(null);
  }, []);

  // Populate fields from config, and drop what was staged on the last one
  useEffect(() => {
    if (!config) return;
    setOriginal(config);
    clearStagedChanges();

    // CPU
    setCores(str(config["cores"] ?? 1));
    setSockets(str(config["sockets"] ?? 1));
    const parsedCPU = parseCPU(str(config["cpu"] ?? ""));
    setCpuType(parsedCPU.model || DEFAULT_CPU_TYPE);
    setCpuFlagStates(parsedCPU.flags);
    setCpuExtra(parsedCPU.extra);
    setNuma(bool01(config["numa"]));
    setCpulimit(config["cpulimit"] != null ? str(config["cpulimit"]) : "");
    setVcpus(config["vcpus"] != null ? str(config["vcpus"]) : "");
    setCpuunits(config["cpuunits"] != null ? str(config["cpuunits"]) : "");

    // Memory
    setMemory(str(config["memory"] ?? DEFAULT_MEMORY));
    setBalloon(config["balloon"] != null ? str(config["balloon"]) : "");
    setShares(config["shares"] != null ? str(config["shares"]) : "");
    setAllowKsm(
      config["allow-ksm"] != null ? bool01(config["allow-ksm"]) : true,
    );

    // System
    setBios(str(config["bios"] ?? "seabios"));
    // The type alone: viommu= and the rest are kept from the stored value.
    setMachine(machineTypeOf(str(config["machine"] ?? "")));
    setViommu(parseMachine(str(config["machine"] ?? "")).viommu);
    setScsihw(str(config["scsihw"] ?? DEFAULT_SCSIHW));
    const agent = parseAgent(str(config["agent"] ?? ""));
    setAgentEnabled(agent.enabled);
    setAgentFstrim(agent.fstrimClonedDisks);
    setAgentFreezeFs(agent.freezeFs);
    setAgentSyncTime(agent.syncTimeOnResume);
    setAgentType(agent.type);
    setKvmEnabled(config["kvm"] != null ? bool01(config["kvm"]) : true);
    setAcpi(config["acpi"] != null ? bool01(config["acpi"]) : true);

    // Initialize disk edits from config
    const edits: Record<string, DiskEdit> = {};
    for (const [key, val] of Object.entries(config)) {
      if (
        DISK_KEY_RE.test(key) &&
        !key.startsWith("efidisk") &&
        !key.startsWith("tpmstate") &&
        !key.startsWith("unused")
      ) {
        edits[key] = { options: parseDriveOptions(str(val)), newSize: "" };
      }
    }
    setDiskEdits(edits);

    // Boot / Options
    setOnboot(bool01(config["onboot"]));
    setTablet(config["tablet"] != null ? bool01(config["tablet"]) : true);
    setHotplug(hotplugFeatures(str(config["hotplug"] ?? "")));
    setOstype(str(config["ostype"] ?? DEFAULT_OSTYPE));
    setProtection(bool01(config["protection"]));
    setLocaltime(localtimeChoice(config));
    // Only devices the VM has: Proxmox refuses an order naming one it does
    // not (see bootToSend), and boots by the rest.
    // A legacy boot value (boot: cdn), or none, is read as Proxmox boots by
    // it, so it shows what boots; it is rewritten only when the order is.
    const booted = bootDevices(config).devices.filter((d) => config[d] != null);
    // Build full boot order: enabled devices first (in order), then all other bootable devices (disabled)
    const enabledSet = new Set(booted);
    const allBootable: string[] = [];
    for (const key of Object.keys(config)) {
      if (BOOT_DISK_KEY_RE.test(key)) allBootable.push(key);
      else if (/^net\d+$/.test(key)) allBootable.push(key);
    }
    allBootable.sort((a, b) => a.localeCompare(b));
    const ordered: Array<{ device: string; enabled: boolean }> = [];
    // First: enabled devices in their configured order
    for (const d of booted) {
      ordered.push({ device: d, enabled: true });
    }
    // Then: remaining bootable devices not in boot order (disabled)
    for (const d of allBootable) {
      if (!enabledSet.has(d)) {
        ordered.push({ device: d, enabled: false });
      }
    }
    setBootOrder(ordered);
    const startup = parseStartup(str(config["startup"] ?? ""));
    setStartupOrder(startup.order);
    setStartupUp(startup.up);
    setStartupDown(startup.down);
    setFreeze(bool01(config["freeze"]));
    setReboot(config["reboot"] != null ? bool01(config["reboot"]) : true);
    setTdf(bool01(config["tdf"]));
    setStartdate(str(config["startdate"] ?? ""));
    setKeyboard(str(config["keyboard"] ?? ""));
    setVmstatestorage(str(config["vmstatestorage"] ?? ""));
    setMigrateDowntime(
      config["migrate_downtime"] != null ? str(config["migrate_downtime"]) : "",
    );
    setMigrateSpeed(
      config["migrate_speed"] != null ? str(config["migrate_speed"]) : "",
    );
    const wd = parseWatchdog(str(config["watchdog"] ?? ""));
    setWatchdogModel(wd.model);
    setWatchdogAction(wd.action);
    const sm = parseSMBIOS(str(config["smbios1"] ?? ""));
    setSmbiosUuid(sm.uuid);
    setSmbios({ ...sm.values });

    // Network (multi-NIC)
    const nics: Record<string, NICEdit> = {};
    for (const [cfgKey, cfgVal] of Object.entries(config)) {
      if (/^net\d+$/.test(cfgKey)) nics[cfgKey] = parseNet(str(cfgVal));
    }
    setNicEdits(nics);

    // Display
    const vga = parseVGA(str(config["vga"] ?? ""));
    setVgaType(vga.type);
    setVgaMemory(vga.memory);
    setVgaClipboard(vga.clipboard);
    const audio = parseAudio(str(config["audio0"] ?? ""));
    setAudioDevice(audio.device);
    setAudioDriver(audio.driver);

    // CD/DVD — scan all config keys for media=cdrom (ide*, sata*, etc.),
    // each by the volume it holds ("none" for no media).
    const newCdromEdits: Record<string, string> = {};
    for (const [cfgKey, cfgVal] of Object.entries(config)) {
      if (!DISK_KEY_RE.test(cfgKey)) continue;
      const drive = parseDriveMedia(str(cfgVal));
      if (drive.cdrom) newCdromEdits[cfgKey] = drive.file;
    }
    setCdromEdits(newCdromEdits);

    // Meta
    setDescription(str(config["description"] ?? ""));
    setTags(str(config["tags"] ?? ""));
  }, [config, clearStagedChanges]);

  // Discover disk keys from config (exclude any CD-ROM device)
  const diskEntries = useMemo(() => {
    if (!config) return [];
    return Object.entries(config)
      .filter(([key, val]) => {
        if (!DISK_KEY_RE.test(key)) return false;
        // Exclude CD/DVD drives on any bus
        return !parseDriveMedia(str(val)).cdrom;
      })
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([key, val]) => ({ key, parsed: parseDisk(str(val)) }));
  }, [config]);

  // Discover all NIC keys from config
  const nicKeys = useMemo(() => {
    if (!config) return [];
    return Object.keys(config)
      .filter((key) => /^net\d+$/.test(key))
      .sort((a, b) => a.localeCompare(b));
  }, [config]);

  // Discover USB, PCI, Serial, RNG, VirtioFS devices from config
  const usbKeys = useMemo(
    () =>
      !config
        ? []
        : Object.keys(config)
            .filter((k) => /^usb\d+$/.test(k))
            .sort(),
    [config],
  );
  const pciKeys = useMemo(
    () =>
      !config
        ? []
        : Object.keys(config)
            .filter((k) => /^hostpci\d+$/.test(k))
            .sort(),
    [config],
  );
  const serialKeys = useMemo(
    () =>
      !config
        ? []
        : Object.keys(config)
            .filter((k) => /^serial\d+$/.test(k))
            .sort(),
    [config],
  );
  const virtiofsKeys = useMemo(
    () =>
      !config
        ? []
        : Object.keys(config)
            .filter((k) => /^virtiofs\d+$/.test(k))
            .sort(),
    [config],
  );

  const isRunning = vmStatus.toLowerCase() === "running";

  /** Under a NIC's MAC: why Proxmox refuses it, or what changing it does. */
  function macNote(key: string, nic: NICEdit) {
    if (nic.mac === (storedNics[key]?.mac ?? "")) return null;
    const check = checkMacAddress(nic.mac);
    return check.ok ? (
      <p className="mt-1 text-[12.5px] text-amber-700 dark:text-amber-400">
        {t("hardwarePanel.macChanged")}
      </p>
    ) : (
      <p className="mt-1 text-[12.5px] text-destructive">{check.error}</p>
    );
  }

  /** Under a NIC's Multiqueue: why Proxmox refuses it. */
  function queuesNote(key: string, nic: NICEdit) {
    if (nic.multiqueue === (storedNics[key]?.multiqueue ?? "")) return null;
    const check = checkQueues(nic.multiqueue);
    return check.ok ? null : (
      <p className="mt-1 text-[12.5px] text-destructive">{check.error}</p>
    );
  }

  function updateNicEdit(key: string, partial: Partial<NICEdit>) {
    setNicEdits((prev) => ({
      ...prev,
      [key]: { ...(prev[key] ?? parseNet("")), ...partial },
    }));
  }

  function handleAddDevice(key: string, value: string) {
    setPendingDeviceAdds((prev) => ({ ...prev, [key]: value }));
  }

  function handleAddCDROM(key: string, isoVolid: string) {
    setCdromEdits((prev) => ({ ...prev, [key]: isoVolid }));
  }

  // A stored drive stays listed, marked for removal until Save as a disk
  // is; one added since is dropped.
  function handleRemoveCDROM(key: string) {
    if (original?.[key] != null) {
      setDeviceRemovals((prev) => new Set(prev).add(key));
      return;
    }
    setCdromEdits((prev) => {
      const next = { ...prev };
      // eslint-disable-next-line @typescript-eslint/no-dynamic-delete
      delete next[key];
      return next;
    });
  }

  // An edit from a device's dialog: staged for Save, and dropped when it
  // comes back to what is stored.
  function stageDeviceEdit(key: string, value: string) {
    setDeviceEdits((prev) => {
      const next = Object.fromEntries(
        Object.entries(prev).filter(([k]) => k !== key),
      );
      if (value !== str(original?.[key] ?? "")) next[key] = value;
      return next;
    });
  }

  function handleRemoveDevice(key: string) {
    setDeviceRemovals((prev) => new Set(prev).add(key));
  }

  function handleUndoRemoveDevice(key: string) {
    setDeviceRemovals((prev) => {
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  }

  function handleCancelPendingDevice(key: string) {
    setPendingDeviceAdds((prev) => {
      return Object.fromEntries(
        Object.entries(prev).filter(([k]) => k !== key),
      );
    });
  }

  function handleSave() {
    if (
      !original ||
      memoryMissing ||
      nicInvalid ||
      limitsInvalid ||
      vgaMemoryInvalid
    )
      return;
    setResizeErrors([]);
    const fields: Record<string, string> = {};
    const deleteFields: string[] = [];

    // CPU. Cores and sockets are optional integers (default 1) that
    // qemu-server's schema refuses empty, and the whole write with it, so one
    // cleared is deleted and reads back as 1.
    if (cores !== str(original["cores"] ?? 1)) {
      if (cores) fields["cores"] = cores;
      else deleteFields.push("cores");
    }
    if (sockets !== str(original["sockets"] ?? 1)) {
      if (sockets) fields["sockets"] = sockets;
      else deleteFields.push("sockets");
    }
    const newCPU = buildCPU({
      model: cpuType,
      flags: cpuFlagStates,
      extra: cpuExtra,
    });
    if (newCPU !== normalizeCPU(str(original["cpu"] ?? "")))
      fields["cpu"] = newCPU;
    const origNuma = bool01(original["numa"]);
    if (numa !== origNuma) fields["numa"] = numa ? "1" : "0";
    const origCpulimit =
      original["cpulimit"] != null ? str(original["cpulimit"]) : "";
    if (cpulimit !== origCpulimit) fields["cpulimit"] = cpulimit || "0";
    const origCpuunits =
      original["cpuunits"] != null ? str(original["cpuunits"]) : "";
    if (cpuunits !== origCpuunits) {
      if (cpuunits) {
        fields["cpuunits"] = cpuunits;
      } else {
        deleteFields.push("cpuunits");
      }
    }

    // Memory
    if (memory !== str(original["memory"] ?? DEFAULT_MEMORY))
      fields["memory"] = memory;
    const origBalloon =
      original["balloon"] != null ? str(original["balloon"]) : "";
    if (balloon !== origBalloon) {
      // Empty means "no minimum" = delete the key; balloon=0 removes the device.
      if (balloon) fields["balloon"] = balloon;
      else deleteFields.push("balloon");
    }
    const origShares =
      original["shares"] != null ? str(original["shares"]) : "";
    if (shares !== origShares) {
      if (shares) {
        fields["shares"] = shares;
      } else {
        deleteFields.push("shares");
      }
    }

    // System. The machine and the agent are among the optionalScalars.
    if (bios !== str(original["bios"] ?? "seabios")) fields["bios"] = bios;
    if (scsihw !== str(original["scsihw"] ?? DEFAULT_SCSIHW))
      fields["scsihw"] = scsihw;
    const origKvm = original["kvm"] != null ? bool01(original["kvm"]) : true;
    if (kvmEnabled !== origKvm) fields["kvm"] = kvmEnabled ? "1" : "0";
    const origAcpi = original["acpi"] != null ? bool01(original["acpi"]) : true;
    if (acpi !== origAcpi) fields["acpi"] = acpi ? "1" : "0";

    // Disk options via SetVMConfig, rebuilt in place on the stored drive
    // (lib/drive-options): only what was edited is rewritten.
    // A disk marked for removal is only deleted, never also set: Proxmox
    // refuses a key that is both ("you can't use '-scsi0' and -delete scsi0'
    // at the same time", $update_vm_api in src/PVE/API2/Qemu.pm), and the
    // whole Save fails with it.
    for (const [key, edit] of Object.entries(diskEdits)) {
      if (disksToRemove.has(key)) continue;
      const origRaw = str(original[key] ?? "");
      const newVal = buildDriveOptions(edit.options, origRaw, busOf(key));
      if (newVal !== origRaw) fields[key] = newVal;
    }

    // Boot / Options
    const origOnboot = bool01(original["onboot"]);
    if (onboot !== origOnboot) fields["onboot"] = onboot ? "1" : "0";
    const origTablet =
      original["tablet"] != null ? bool01(original["tablet"]) : true;
    if (tablet !== origTablet) fields["tablet"] = tablet ? "1" : "0";
    const hotplugOut = hotplugValue(hotplug, str(original["hotplug"] ?? ""));
    if (hotplugOut !== null) fields["hotplug"] = hotplugOut;
    if (ostype !== str(original["ostype"] ?? DEFAULT_OSTYPE))
      fields["ostype"] = ostype;
    const origProtection = bool01(original["protection"]);
    if (protection !== origProtection)
      fields["protection"] = protection ? "1" : "0";
    for (const f of optionalScalars) {
      if (f.value === f.was) continue;
      if (f.value) fields[f.key] = f.value;
      else deleteFields.push(f.key);
    }
    for (const b of optionalBooleans) {
      if (b.value !== b.was) fields[b.key] = b.value ? "1" : "0";
    }
    // Boot order: see bootToSend.
    if (bootToSend !== null) fields["boot"] = bootToSend;
    // Startup order, rebuilt on the stored value: a bare order stays.
    const origStartupStr = str(original["startup"] ?? "");
    const newStartup = buildStartup(
      { order: startupOrder, up: startupUp, down: startupDown },
      origStartupStr,
    );
    if (newStartup !== origStartupStr) {
      if (newStartup) {
        fields["startup"] = newStartup;
      } else {
        deleteFields.push("startup");
      }
    }

    // Network (multi-NIC). Each NIC is rebuilt on its stored value, so an
    // untouched one comes back identical and is not sent, and an edited one
    // changes only the options edited here. A NIC marked for removal is only
    // deleted, for the reason a removed disk is.
    for (const [nicKey, nic] of Object.entries(nicEdits)) {
      if (deviceRemovals.has(nicKey)) continue;
      const origVal = str(original[nicKey] ?? "");
      const newVal = buildNet(savedNic(nic), origVal);
      if (newVal !== origVal) fields[nicKey] = newVal;
    }

    // Generic device additions
    for (const [key, val] of Object.entries(pendingDeviceAdds)) {
      fields[key] = val;
    }

    // Generic device removals
    for (const key of deviceRemovals) {
      deleteFields.push(key);
    }

    // Device edits, each built on its stored value. One marked for removal
    // is only deleted, for the reason a disk is.
    for (const [key, val] of Object.entries(deviceEdits)) {
      if (!deviceRemovals.has(key)) fields[key] = val;
    }

    // Display. Rebuilt on the stored values like the NICs. With no vga line
    // nothing is written until a type is picked. Default drops the type, and
    // the whole line when nothing else is left on it.
    const origVga = str(original["vga"] ?? "");
    const newVga = buildVGA(
      { type: vgaType, memory: vgaMemory, clipboard: vgaClipboard },
      origVga,
    );
    if (newVga !== origVga) {
      if (newVga) {
        fields["vga"] = newVga;
      } else {
        deleteFields.push("vga");
      }
    }
    const origAudio = str(original["audio0"] ?? "");
    const newAudio = buildAudio(
      { device: audioDevice, driver: audioDriver },
      origAudio,
    );
    if (newAudio !== origAudio) {
      if (newAudio) {
        fields["audio0"] = newAudio;
      } else {
        deleteFields.push("audio0");
      }
    }

    // CD/DVD drives (all media=cdrom devices), each rebuilt on its stored
    // value like the NICs: a new ISO keeps the drive's other options.
    for (const [key, isoVal] of Object.entries(cdromEdits)) {
      if (deviceRemovals.has(key)) continue;
      const origRaw = str(original[key] ?? "");
      const newVal = buildCDROM(isoVal, origRaw);
      if (newVal !== origRaw) fields[key] = newVal;
    }

    // Meta
    if (description !== str(original["description"] ?? ""))
      fields["description"] = description;
    if (tags !== str(original["tags"] ?? "")) fields["tags"] = tags;

    // Disk removals
    for (const diskKey of disksToRemove) {
      deleteFields.push(diskKey);
    }

    // New disks
    for (const newDisk of pendingNewDisks) {
      let volume = `${newDisk.storage}:${newDisk.size}`;
      if (newDisk.format) volume += `,format=${newDisk.format}`;
      fields[newDisk.key] = buildDriveOptions(
        newDisk.options,
        volume,
        newDisk.bus,
      );
    }

    // Combine delete fields
    if (deleteFields.length > 0) {
      const existing = fields["delete"] ?? "";
      const all = existing
        ? `${existing},${deleteFields.join(",")}`
        : deleteFields.join(",");
      fields["delete"] = all;
    }

    // Handle disk resizes via the separate resize API. Not for a disk this
    // same Save removes: the resize is its own request, raced by the delete.
    // While the disk is still in the config it grows a volume the operator
    // is detaching, which Proxmox cannot shrink back ("shrinking disks is not
    // supported"); once the delete has taken it out, it fails ("disk 'scsi0'
    // does not exist", resize_vm in src/PVE/API2/Qemu.pm) beside a Save that
    // succeeded. They go once the config write has succeeded: a resize
    // changes the digest that write is checked against.
    const resizes = Object.entries(diskEdits).filter(
      ([key, edit]) => edit.newSize !== "" && !disksToRemove.has(key),
    );
    const sendResizes = () => {
      for (const [key, edit] of resizes) {
        settleResize(
          resizeMutation.mutateAsync({
            clusterId,
            vmId,
            disk: key,
            size: edit.newSize,
          }),
          {
            action: t("hardwarePanel.resizingDiskKey", { key }),
            onError: (err) => {
              const msg =
                describeError(err) || t("hardwarePanel.theRequestFailed");
              setResizeErrors((prev) => [...prev, `${key}: ${msg}`]);
            },
          },
        );
      }
    };

    if (Object.keys(fields).length === 0) {
      sendResizes();
      return;
    }

    // The digest of the config every value above was read from, as Proxmox's
    // own editors send it: a config changed since is refused ("checksum
    // mismatch") rather than overwritten with this copy.
    const digest = str(original["digest"]);
    if (digest) fields["digest"] = digest;

    settle(setConfigMutation.mutateAsync({ clusterId, vmId, fields }), {
      action: t("hardwarePanel.savingTheHardwareSettings"),
      // Clear pending state after successful save
      onSuccess: () => {
        clearStagedChanges();
        sendResizes();
      },
      // Asked for all the same: a tab switch unmounts the panel.
      onLateSuccess: sendResizes,
      onError: () => undefined, // shown in the save bar from the mutation's state
    });
  }

  /**
   * Optional scalar options: one description of each, consumed by both the
   * pending-change diff in handleSave and the dirty check in hasChanges.
   * Those two are otherwise hand-maintained twins, and a field added to one
   * but not the other either never saves or never marks the panel dirty.
   * An empty value means "clear it", which Proxmox expresses as a delete.
   */
  const optionalScalars = useMemo(() => {
    if (!original) return [];
    const o = (k: string) => (original[k] != null ? str(original[k]) : "");
    return [
      { key: "vcpus", value: vcpus, was: o("vcpus") },
      { key: "startdate", value: startdate, was: o("startdate") },
      { key: "keyboard", value: keyboard, was: o("keyboard") },
      // Default deletes it, as Proxmox's Options does.
      { key: "localtime", value: localtime, was: localtimeChoice(original) },
      {
        key: "vmstatestorage",
        value: vmstatestorage,
        was: o("vmstatestorage"),
      },
      {
        key: "migrate_downtime",
        value: migrateDowntime,
        was: o("migrate_downtime"),
      },
      { key: "migrate_speed", value: migrateSpeed, was: o("migrate_speed") },
      {
        key: "watchdog",
        value: buildWatchdog({ model: watchdogModel, action: watchdogAction }),
        was: buildWatchdog(parseWatchdog(o("watchdog"))),
      },
      {
        key: "smbios1",
        value: buildSMBIOS({ uuid: smbiosUuid, values: smbios }),
        was: buildSMBIOS(parseSMBIOS(o("smbios1"))),
      },
      // These two are rebuilt on what is stored, keeping every option the
      // panel has no control for, and are never empty once changed.
      {
        key: "machine",
        value: machineFor(machine, viommu, o("machine")),
        was: o("machine"),
      },
      {
        key: "agent",
        // The agent's options are edits only while it is on: their controls
        // are shown only then, and Proxmox ignores them otherwise.
        value: buildAgent(
          agentEnabled
            ? {
                enabled: true,
                fstrimClonedDisks: agentFstrim,
                freezeFs: agentFreezeFs,
                syncTimeOnResume: agentSyncTime,
                type: agentType,
              }
            : { ...parseAgent(o("agent")), enabled: false },
          o("agent"),
          freezeFsKey,
        ),
        was: o("agent"),
      },
    ];
  }, [
    original,
    vcpus,
    startdate,
    keyboard,
    localtime,
    vmstatestorage,
    migrateDowntime,
    migrateSpeed,
    watchdogModel,
    watchdogAction,
    smbiosUuid,
    smbios,
    machine,
    viommu,
    agentEnabled,
    agentFstrim,
    agentFreezeFs,
    agentSyncTime,
    agentType,
    freezeFsKey,
  ]);

  /**
   * The SMBIOS UUID as loaded. Changing or clearing it changes the guest's
   * SMBIOS UUID on next boot, which can deactivate Windows and — because
   * Veeam's Proxmox objectId IS the smbios1 uuid (see internal/veeam
   * inventory) — silently drops the guest out of Nexara's own backup
   * correlation. Warn before that lands rather than hiding it.
   */
  const originalSmbiosUuid = useMemo(
    () => parseSMBIOS(str(original?.["smbios1"] ?? "")).uuid,
    [original],
  );
  const smbiosUuidChanged =
    originalSmbiosUuid !== "" && smbiosUuid !== originalSmbiosUuid;

  /** Booleans Proxmox defaults to a specific value when the key is absent. */
  const optionalBooleans = useMemo(() => {
    if (!original) return [];
    const ob = (k: string, dflt: boolean) =>
      original[k] != null ? bool01(original[k]) : dflt;
    return [
      { key: "freeze", value: freeze, was: ob("freeze", false) },
      { key: "reboot", value: reboot, was: ob("reboot", true) },
      { key: "tdf", value: tdf, was: ob("tdf", false) },
      { key: "allow-ksm", value: allowKsm, was: ob("allow-ksm", true) },
    ];
  }, [original, freeze, reboot, tdf, allowKsm]);

  /**
   * The `boot` value Save sends, or null when it sends none: the ticked
   * devices less every device this same Save removes, or the VM does not
   * have. Proxmox refuses a boot order that names a device the config lacks
   * or the request also deletes ("invalid bootorder: device ... does not
   * exist'", in $update_vm_api, src/PVE/API2/Qemu.pm), and it refuses it
   * late. That function writes each delete to the VM's pending changes first,
   * then the other options one at a time in hash order, and dies on reaching
   * boot before applying any of it. The removal, and whichever options came
   * before boot, stay pending and apply at the next start (vm_start_nolock
   * calls vmconfig_apply_pending, src/PVE/QemuServer.pm) or with the next
   * write that succeeds, after the request has reported an error.
   *
   * It is compared with the stored order less the same devices, because
   * that is what Proxmox makes of the stored order when no boot is sent: its
   * delete loop drops each deleted device from it ("remove from bootorder if
   * necessary"). So removing a ticked device sends no boot of its own. A
   * device the VM lacks it keeps, and boots by the rest (device_bootorder):
   * left out of both, an order naming one is not sent just to drop it.
   */
  // The legacy value the stored boot order comes from, or null (bootDevices).
  const legacyBoot = useMemo(
    () => (original ? bootDevices(original).legacy : null),
    [original],
  );

  const bootToSend = useMemo(() => {
    if (!original) return null;
    const kept = (device: string) =>
      original[device] != null &&
      !disksToRemove.has(device) &&
      !deviceRemovals.has(device);
    const stored = bootDevices(original).devices.filter(kept);
    const enabled = bootOrder
      .filter((b) => b.enabled && kept(b.device))
      .map((b) => b.device);
    return enabled.join(";") === stored.join(";")
      ? null
      : buildBootOrder(enabled);
  }, [original, bootOrder, disksToRemove, deviceRemovals]);

  // A disk whose limits Proxmox refuses (driveLimitProblem) holds Save: the
  // whole write would fail on a drive it cannot parse.
  const limitsInvalid = Object.entries(diskEdits).some(
    ([key, edit]) =>
      !disksToRemove.has(key) &&
      driveLimitProblem(
        buildDriveOptions(edit.options, str(original?.[key] ?? ""), busOf(key)),
      ) !== null,
  );

  const hasChanges = useMemo(() => {
    if (!original) return false;
    if (cores !== str(original["cores"] ?? 1)) return true;
    if (sockets !== str(original["sockets"] ?? 1)) return true;
    if (
      buildCPU({ model: cpuType, flags: cpuFlagStates, extra: cpuExtra }) !==
      normalizeCPU(str(original["cpu"] ?? ""))
    )
      return true;
    if (numa !== bool01(original["numa"])) return true;
    if (
      cpulimit !==
      (original["cpulimit"] != null ? str(original["cpulimit"]) : "")
    )
      return true;
    if (
      cpuunits !==
      (original["cpuunits"] != null ? str(original["cpuunits"]) : "")
    )
      return true;
    if (memory !== str(original["memory"] ?? DEFAULT_MEMORY)) return true;
    if (
      balloon !== (original["balloon"] != null ? str(original["balloon"]) : "")
    )
      return true;
    if (shares !== (original["shares"] != null ? str(original["shares"]) : ""))
      return true;
    if (bios !== str(original["bios"] ?? "seabios")) return true;
    if (scsihw !== str(original["scsihw"] ?? DEFAULT_SCSIHW)) return true;
    if (
      kvmEnabled !== (original["kvm"] != null ? bool01(original["kvm"]) : true)
    )
      return true;
    if (acpi !== (original["acpi"] != null ? bool01(original["acpi"]) : true))
      return true;
    if (onboot !== bool01(original["onboot"])) return true;
    if (
      tablet !==
      (original["tablet"] != null ? bool01(original["tablet"]) : true)
    )
      return true;
    if (hotplugValue(hotplug, str(original["hotplug"] ?? "")) !== null)
      return true;
    if (ostype !== str(original["ostype"] ?? DEFAULT_OSTYPE)) return true;
    if (protection !== bool01(original["protection"])) return true;
    if (optionalScalars.some((f) => f.value !== f.was)) return true;
    if (optionalBooleans.some((b) => b.value !== b.was)) return true;
    if (bootToSend !== null) return true;
    const origStartup = str(original["startup"] ?? "");
    if (
      buildStartup(
        { order: startupOrder, up: startupUp, down: startupDown },
        origStartup,
      ) !== origStartup
    )
      return true;
    // Multi-NIC changes, compared as handleSave compares them
    for (const [nicKey, nic] of Object.entries(nicEdits)) {
      const origNic = str(original[nicKey] ?? "");
      if (buildNet(savedNic(nic), origNic) !== origNic) return true;
    }
    // Generic device changes
    if (Object.keys(pendingDeviceAdds).length > 0) return true;
    if (deviceRemovals.size > 0) return true;
    if (Object.keys(deviceEdits).length > 0) return true;
    const origVga = str(original["vga"] ?? "");
    if (
      buildVGA(
        { type: vgaType, memory: vgaMemory, clipboard: vgaClipboard },
        origVga,
      ) !== origVga
    )
      return true;
    const origAudio = str(original["audio0"] ?? "");
    if (
      buildAudio({ device: audioDevice, driver: audioDriver }, origAudio) !==
      origAudio
    )
      return true;
    // CD/DVD drives, compared as handleSave compares them
    for (const [key, isoVal] of Object.entries(cdromEdits)) {
      if (deviceRemovals.has(key)) continue;
      const origRaw = str(original[key] ?? "");
      if (buildCDROM(isoVal, origRaw) !== origRaw) return true;
    }
    if (description !== str(original["description"] ?? "")) return true;
    if (tags !== str(original["tags"] ?? "")) return true;
    for (const [key, edit] of Object.entries(diskEdits)) {
      if (edit.newSize) return true;
      const origRaw = str(original[key] ?? "");
      if (buildDriveOptions(edit.options, origRaw, busOf(key)) !== origRaw)
        return true;
    }
    if (disksToRemove.size > 0) return true;
    if (pendingNewDisks.length > 0) return true;
    return false;
  }, [
    original,
    cores,
    sockets,
    cpuType,
    cpuFlagStates,
    cpuExtra,
    numa,
    cpulimit,
    cpuunits,
    memory,
    balloon,
    shares,
    bios,
    scsihw,
    kvmEnabled,
    acpi,
    onboot,
    tablet,
    hotplug,
    ostype,
    protection,
    optionalScalars,
    optionalBooleans,
    bootToSend,
    startupOrder,
    startupUp,
    startupDown,
    nicEdits,
    vgaType,
    vgaMemory,
    vgaClipboard,
    audioDevice,
    audioDriver,
    cdromEdits,
    description,
    tags,
    diskEdits,
    disksToRemove,
    pendingNewDisks,
    pendingDeviceAdds,
    deviceRemovals,
    deviceEdits,
  ]);

  // Revert as Proxmox's sends it: the keys alone. Held while a Save or another
  // Revert is out, which it would race.
  const revertBusy = setConfigMutation.isPending || revertMutation.isPending;
  function sendRevert(changes: readonly PendingChange[]) {
    setRevertAsked(null);
    settleRevert(
      revertMutation.mutateAsync({
        clusterId,
        vmId,
        fields: revertFields(changes),
      }),
      {
        action: t("pendingChange.revertingKeys", {
          keys: changes.map((c) => c.key).join(", "),
        }),
        onError: () => undefined, // shown in the save bar from the mutation's state
      },
    );
  }
  function askRevert(changes: readonly PendingChange[]) {
    revertMutation.reset();
    if (hasChanges) setRevertAsked(changes);
    else sendRevert(changes);
  }

  if (isLoading) {
    return <Skeleton className="h-96 w-full" />;
  }

  if (!config) {
    return (
      <Panel>
        <p className="text-sm text-muted-foreground">
          {t("hardwarePanel.unableToLoadVMConfiguration")}
        </p>
      </Panel>
    );
  }

  function toggleRow(key: string) {
    setOpenRows((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  // How the panels below split what the config holds. Display only: Save
  // reads none of these.
  const totalVcpus = num(cores) * num(sockets);
  const hardDisks = diskEntries.filter(
    ({ key }) => !/^(efidisk|tpmstate|unused)/.test(key),
  );
  const firmwareDisks = diskEntries.filter(({ key }) =>
    /^(efidisk|tpmstate)/.test(key),
  );
  const unusedDisks = diskEntries.filter(({ key }) => key.startsWith("unused"));
  const cdromEntries = Object.entries(cdromEdits).sort(([a], [b]) =>
    a.localeCompare(b),
  );
  const pendingOf = (re: RegExp) =>
    Object.entries(pendingDeviceAdds).filter(([k]) => re.test(k));
  /** The drive a staged add attaches `volume` as: an unused disk's Attach. */
  const attachedDriveOf = (volume: string) =>
    Object.entries(pendingDeviceAdds).find(
      ([k, v]) => BOOT_DISK_KEY_RE.test(k) && parseDisk(v).volume === volume,
    )?.[0];
  const unusedVolumes = new Set(
    diskEntries
      .filter(({ key }) => key.startsWith("unused"))
      .map(({ key, parsed }) => parsed.volume || str(config[key] ?? "")),
  );
  // Staged adds with no list of their own kind: an EFI disk, a TPM state, a
  // cloud-init drive. All are drives, so they wait among the disks; a staged
  // Attach shows on its unused disk's row instead.
  const pendingDrives = Object.entries(pendingDeviceAdds).filter(
    ([k, v]) =>
      !/^(net|usb|hostpci|serial|virtiofs)\d+$/.test(k) &&
      k !== "rng0" &&
      !unusedVolumes.has(parseDisk(v).volume),
  );
  const hasOtherDevices =
    usbKeys.length > 0 ||
    pciKeys.length > 0 ||
    serialKeys.length > 0 ||
    virtiofsKeys.length > 0 ||
    config["rng0"] != null ||
    pendingDeviceAdds["rng0"] != null ||
    pendingOf(/^(usb|hostpci|serial|virtiofs)\d+$/).length > 0 ||
    queuedRemovalKeys.some(
      (k) => PENDING_DEVICE_RE.other.test(k) && config[k] == null,
    );
  const otherDeviceCount =
    usbKeys.length +
    pciKeys.length +
    serialKeys.length +
    virtiofsKeys.length +
    (config["rng0"] != null ? 1 : 0);
  const bootEnabled = bootOrder.filter((b) => b.enabled).length;
  /** "1 vCPU", "2 hard disks": a count with its noun, from hardwarePanel.count. */
  const plural = (n: number, noun: string) =>
    t(`hardwarePanel.count.${noun}`, { count: n });

  const undoButton = (onClick: () => void) => (
    <Button variant="ghost" size="sm" className="h-7 px-2" onClick={onClick}>
      {t("hardwarePanel.undo")}
    </Button>
  );
  const cancelButton = (onClick: () => void) => (
    <Button variant="ghost" size="sm" className="h-7 px-2" onClick={onClick}>
      {t("hardwarePanel.cancel")}
    </Button>
  );
  const removedMarker = (
    <PendingBadge>{t("hardwarePanel.markedForRemoval")}</PendingBadge>
  );
  /** A device's value with its staged edit, if it has one. */
  const deviceValue = (key: string) => deviceEdits[key] ?? str(config[key]);
  const editedMarker = (key: string) =>
    deviceEdits[key] !== undefined ? (
      <PendingBadge>{t("hardwarePanel.edited")}</PendingBadge>
    ) : null;
  /** Undo for a staged edit, and the pencil that opens the device's dialog. */
  const editActions = (key: string) => (
    <>
      {deviceEdits[key] !== undefined &&
        undoButton(() => {
          stageDeviceEdit(key, str(config[key]));
        })}
      <IconAction
        label={t("hardwareRows.editName", { name: key })}
        icon={Pencil}
        onClick={() => {
          setEditingDevice(key);
        }}
      />
    </>
  );
  /** A staged add of one kind, as rows after the devices of that kind. */
  const pendingRows = (re: RegExp, icon: LucideIcon, title: string) =>
    pendingOf(re).map(([key, val]) => (
      <DeviceRow
        key={key}
        name={key}
        icon={icon}
        title={title}
        marker={<PendingBadge>{t("hardwarePanel.addedOnSave")}</PendingBadge>}
        summary={<span className="break-all font-mono">{val}</span>}
        actions={cancelButton(() => {
          handleCancelPendingDevice(key);
        })}
      />
    ));
  /** A group's queued changes, with their values now and next, and Revert. */
  const queuedNote = (keys: readonly string[]) => (
    <PendingNote
      changes={changesAmong(queued, keys)}
      disabled={revertBusy}
      onRevert={askRevert}
    />
  );
  /** A device row's marker for its queued change, if it has one. */
  const queuedMarker = (key: string) => (
    <PendingMarker change={queued.get(key)} />
  );
  /** Revert for a device row's queued change, if it has one. */
  const revertAction = (key: string) => {
    const change = queued.get(key);
    return change ? (
      <RevertButton
        label={t("pendingChange.revertKeys", { keys: key })}
        disabled={revertBusy}
        onRevert={() => {
          askRevert([change]);
        }}
      />
    ) : null;
  };
  /**
   * The devices of one list whose removal Proxmox has queued: gone from the
   * config read with the queue applied, so drawn here, struck, from their
   * values now.
   */
  const queuedRemovals = (match: (key: string, current: string) => boolean) =>
    [...queued.values()]
      .filter(
        (c) =>
          c.removal && config[c.key] == null && match(c.key, c.current ?? ""),
      )
      .sort((a, b) => a.key.localeCompare(b.key));
  const queuedRemovalRows = (
    match: (key: string, current: string) => boolean,
  ) =>
    queuedRemovals(match).map((c) => {
      const { icon, title } = deviceLook(c.key, c.current ?? "");
      return (
        <DeviceRow
          key={c.key}
          name={c.key}
          icon={icon}
          title={title}
          struck
          marker={<PendingMarker change={c} />}
          summary={
            c.current ? (
              <span className="break-all font-mono">{c.current}</span>
            ) : undefined
          }
          actions={revertAction(c.key)}
        />
      );
    });
  const isDiskDrive = (key: string, current: string) =>
    BOOT_DISK_KEY_RE.test(key) && !parseDriveMedia(current).cdrom;
  const isCDDrive = (key: string, current: string) =>
    BOOT_DISK_KEY_RE.test(key) && parseDriveMedia(current).cdrom;
  const isFirmwareDisk = (key: string) => PENDING_DEVICE_RE.firmware.test(key);
  const isNIC = (key: string) => PENDING_DEVICE_RE.net.test(key);
  const isOtherDevice = (key: string) => PENDING_DEVICE_RE.other.test(key);

  return (
    <div className={cn("space-y-4", clearSaveBarClass)}>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <p className="min-w-0 flex-[1_1_18rem] text-sm text-muted-foreground">
          {t(
            isRunning
              ? "hardwarePanel.summaryRunning"
              : "hardwarePanel.summary",
            {
              vcpus: plural(totalVcpus, "vcpu"),
              memory: formatBytes(num(memory) * 1024 * 1024),
              disks: plural(hardDisks.length, "hardDisk"),
              nics: plural(nicKeys.length, "networkDevice"),
            },
          )}
        </p>
        {/* Add device: the tab's one primary action. */}
        {!readOnly && (
          <AddDeviceMenu
            // Staged adds count as taken — devices, and CD/DVD drives, which are
            // staged separately — so two added before a Save land in two slots
            // rather than the second replacing the first. The machine type is the
            // staged one too: it is saved in the same write as a device added
            // now, and PCIe is offered by it. A device whose removal Proxmox has
            // queued counts too: it holds its slot until the VM next starts.
            config={{
              ...Object.fromEntries(
                queuedRemovalKeys.map((k) => [
                  k,
                  queued.get(k)?.current ?? true,
                ]),
              ),
              ...config,
              ...Object.fromEntries(pendingNewDisks.map((d) => [d.key, true])),
              ...pendingDeviceAdds,
              ...cdromEdits,
              machine,
              bios,
            }}
            clusterId={clusterId}
            nodeName={nodeName}
            pveRelease={pveRelease}
            nodePveVersion={nodeVersion}
            diskStorages={diskStorages.map((s) => ({
              storage: s.storage,
              type: s.type,
              id: s.id,
            }))}
            usbDevices={usbDevices}
            pciDevices={pciDevices}
            bridges={bridgeNames}
            isoFiles={isoFiles}
            onAddDevice={handleAddDevice}
            onAddCDROM={handleAddCDROM}
            onAddDisk={openAddDisk}
          />
        )}
      </div>

      {/* Two columns that fold into one: what the VM is made of on the left,
          how it is shown and started on the right. */}
      <div className="flex flex-wrap items-start gap-4">
        <div className="flex min-w-0 flex-[3_1_520px] flex-col gap-4">
          <Panel
            flush
            title={t("hardwarePanel.processorAndMemory")}
            aside={t("hardwarePanel.vcpusAndMemory", {
              vcpus: plural(totalVcpus, "vcpu"),
              memory: formatBytes(num(memory) * 1024 * 1024),
            })}
          >
            <GroupList>
              <Group
                title={t("hardwarePanel.processor")}
                summary={t("hardwarePanel.socketsOfCores", {
                  sockets: plural(num(sockets), "socket"),
                  cores: plural(num(cores), "core"),
                })}
              >
                {queuedNote(PENDING_GROUP_KEYS.processor)}
                <FieldGrid>
                  <Field label={t("hardwarePanel.sockets")}>
                    <Input
                      type="number"
                      min={1}
                      value={sockets}
                      onChange={(e) => {
                        setSockets(e.target.value);
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.cores")}>
                    <Input
                      type="number"
                      min={1}
                      value={cores}
                      onChange={(e) => {
                        setCores(e.target.value);
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.cpuType")}>
                    <select
                      className={fieldSelectClass}
                      value={cpuType}
                      onChange={(e) => {
                        setCpuType(e.target.value);
                      }}
                    >
                      <CurrentValueOption
                        value={storedSelects.cpuType}
                        known={cpuTypes}
                      />
                      {cpuTypes.map((t) => (
                        <option key={t} value={t}>
                          {t}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field label={t("hardwarePanel.cpuLimit")}>
                    <Input
                      type="number"
                      min={0}
                      max={128}
                      step={0.1}
                      value={cpulimit}
                      onChange={(e) => {
                        setCpulimit(e.target.value);
                      }}
                      placeholder={t("hardwarePanel.zeroNone")}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.cpuUnits")}>
                    <Input
                      type="number"
                      min={1}
                      max={262144}
                      value={cpuunits}
                      onChange={(e) => {
                        setCpuunits(e.target.value);
                      }}
                      placeholder="100"
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.hotplugVCPUs")}>
                    <Input
                      type="number"
                      min={1}
                      max={Math.max(1, totalVcpus)}
                      value={vcpus}
                      onChange={(e) => {
                        setVcpus(e.target.value);
                      }}
                      placeholder={t("hardwarePanel.allTotalVcpus", {
                        totalVcpus: String(totalVcpus),
                      })}
                      className={fieldInputClass}
                    />
                  </Field>
                  {/* Proxmox's Processors and vCPU Architecture rows show them when set. */}
                  {original?.["affinity"] != null && (
                    <RootOnlyField
                      label={t("hardwarePanel.cpuAffinity")}
                      value={str(original["affinity"])}
                      note
                    />
                  )}
                  {original?.["arch"] != null && (
                    <RootOnlyField
                      label={t("hardwarePanel.vcpuArchitecture")}
                      value={describeArch(str(original["arch"]))}
                      note
                    />
                  )}
                </FieldGrid>
                <Checks>
                  <Check
                    id="hw-numa"
                    label={t("hardwarePanel.numa")}
                    checked={numa}
                    onCheckedChange={(v) => {
                      setNuma(v === true);
                    }}
                  />
                </Checks>

                <details className="group">
                  <summary className="flex cursor-pointer list-none items-center gap-1.5 text-[13px] font-medium text-muted-foreground hover:text-foreground [&::-webkit-details-marker]:hidden">
                    <ChevronDown
                      aria-hidden="true"
                      className="h-3.5 w-3.5 -rotate-90 transition-transform group-open:rotate-0"
                    />
                    {t("hardwarePanel.cpuFlags")}
                    {setCpuFlagCount > 0 && (
                      <span className="font-normal">
                        {t("hardwarePanel.setCpuFlagCountSet", {
                          setCpuFlagCount,
                        })}
                      </span>
                    )}
                  </summary>
                  <div className="mt-2 divide-y">
                    {cpuFlagRows.map((flag) => {
                      const state = cpuFlagStates[flag.name] ?? "default";
                      // Three outcomes, not two: null is "Proxmox did not say"
                      // (old cluster or the fallback list), an empty list is
                      // "checked, and no node supports it", and a list without this
                      // node is "supported in the cluster, but not here".
                      const support:
                        "unknown" | "nowhere" | "elsewhere" | "here" =
                        flag.supportedOn === null
                          ? "unknown"
                          : flag.supportedOn.length === 0
                            ? "nowhere"
                            : flag.supportedOn.includes(nodeName)
                              ? "here"
                              : "elsewhere";
                      return (
                        <div key={flag.name} className="space-y-0.5 py-2">
                          {/* Name and control share one row; the description spans
                              the full width beneath, so a long one does not squeeze
                              the name into a one-word-per-line column. */}
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                              <code className="text-[12.5px]">{flag.name}</code>
                              {support === "elsewhere" && (
                                <span
                                  className="text-xs text-amber-700 dark:text-amber-400"
                                  title={t(
                                    "hardwarePanel.notSupportedOnNodeNameAvailable",
                                    {
                                      nodeName,
                                      supportedOn: (
                                        flag.supportedOn ?? []
                                      ).join(", "),
                                    },
                                  )}
                                >
                                  {t("hardwarePanel.unsupportedHere")}
                                </span>
                              )}
                              {support === "nowhere" && (
                                <span
                                  className="text-xs text-red-700 dark:text-red-400"
                                  title={t(
                                    "hardwarePanel.noNodeInThisCluster",
                                    { name: flag.name },
                                  )}
                                >
                                  {t("hardwarePanel.unsupportedOnAnyNode")}
                                </span>
                              )}
                            </div>
                            <select
                              // cn(), not concatenation: the shared class carries
                              // w-full, and only tailwind-merge lets w-24 win.
                              className={cn(fieldSelectClass, "w-24 shrink-0")}
                              value={state}
                              disabled={readOnly}
                              aria-label={t("hardwarePanel.nameCPUFlag", {
                                name: flag.name,
                              })}
                              onChange={(e) => {
                                const v = e.target.value as CPUFlagState;
                                setCpuFlagStates((prev) => {
                                  // Rebuilt by filter rather than delete: "default"
                                  // means absent from flags=, not a stored value.
                                  const next = Object.fromEntries(
                                    Object.entries(prev).filter(
                                      ([name]) => name !== flag.name,
                                    ),
                                  );
                                  if (v !== "default") next[flag.name] = v;
                                  return next;
                                });
                              }}
                            >
                              <option value="default">
                                {t("hardwarePanel.default")}
                              </option>
                              <option value="on">
                                {t("hardwarePanel.on")}
                              </option>
                              <option value="off">
                                {t("hardwarePanel.off")}
                              </option>
                            </select>
                          </div>
                          {flag.description && (
                            <p className="text-xs leading-snug text-muted-foreground">
                              {flag.description}
                            </p>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </details>
              </Group>

              <Group
                title={t("hardwarePanel.memory")}
                summary={formatBytes(num(memory) * 1024 * 1024)}
              >
                {queuedNote(PENDING_GROUP_KEYS.memory)}
                <FieldGrid>
                  <Field
                    label={t("hardwarePanel.memoryMiB")}
                    note={
                      memoryMissing && (
                        <p className="mt-1 text-[12.5px] text-destructive">
                          {t("hardwarePanel.proxmoxCannotTakeAnEmpty")}
                        </p>
                      )
                    }
                  >
                    <Input
                      type="number"
                      min={64}
                      step={64}
                      value={memory}
                      onChange={(e) => {
                        setMemory(e.target.value);
                      }}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.balloonMinimumMiB")}>
                    <Input
                      type="number"
                      min={0}
                      step={64}
                      value={balloon}
                      onChange={(e) => {
                        setBalloon(e.target.value);
                      }}
                      placeholder={t("hardwarePanel.balloonMinPlaceholder")}
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.ballooningShares")}>
                    <Input
                      type="number"
                      min={0}
                      max={50000}
                      value={shares}
                      onChange={(e) => {
                        setShares(e.target.value);
                      }}
                      placeholder={t("hardwarePanel.cpuUnitsDefault")}
                      className={fieldInputClass}
                    />
                  </Field>
                </FieldGrid>
                {/* A token may set it from qemu-server 9.0.30, released as 9.1. */}
                {offersFrom(PVE_FEATURES.ALLOW_KSM) && (
                  <Checks>
                    <Check
                      id="hw-allow-ksm"
                      label={t("hardwarePanel.allowKSMPageMerging")}
                      checked={allowKsm}
                      onCheckedChange={(v) => {
                        setAllowKsm(v === true);
                      }}
                    />
                  </Checks>
                )}
              </Group>
            </GroupList>
          </Panel>

          <Panel
            flush
            title={t("hardwarePanel.disks")}
            aside={t("hardwarePanel.disksAndDrives", {
              disks: plural(hardDisks.length, "hardDisk"),
              drives: plural(cdromEntries.length, "cdDvdDrive"),
            })}
            actions={
              showAddDisk || readOnly ? undefined : (
                <Button
                  variant="outline"
                  size="sm"
                  className="gap-1.5"
                  onClick={openAddDisk}
                >
                  <Plus className="h-3.5 w-3.5" /> {t("hardwarePanel.addDisk")}
                </Button>
              )
            }
          >
            {diskEntries.length === 0 &&
              pendingNewDisks.length === 0 &&
              queuedRemovals(isDiskDrive).length === 0 && (
                <p className="border-t px-[18px] py-3 text-sm text-muted-foreground">
                  {t("hardwarePanel.noDisksConfigured")}
                </p>
              )}
            <DeviceList>
              {hardDisks.map(({ key, parsed }) => {
                if (disksToRemove.has(key)) {
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={HardDrive}
                      title={t("hardwarePanel.hardDisk")}
                      struck
                      marker={removedMarker}
                      summary={
                        <>
                          <span>{parsed.size || "--"}</span>
                          {parsed.storage && (
                            <span>
                              {t("hardwarePanel.onStorage", {
                                storage: parsed.storage,
                              })}
                            </span>
                          )}
                        </>
                      }
                      actions={undoButton(() => {
                        handleUndoRemoveDisk(key);
                      })}
                    />
                  );
                }
                const storedRaw = str(config[key]);
                const storedOptions = parseDriveOptions(storedRaw);
                const edit = diskEdits[key] ?? {
                  options: storedOptions,
                  newSize: "",
                };
                const bus = busOf(key);
                const built = buildDriveOptions(edit.options, storedRaw, bus);
                const edited = edit.newSize !== "" || built !== storedRaw;
                // Proxmox's Hardware tab holds Move and Resize on a disk with a
                // queued change (HardwareView.js): a move rewrites only the
                // current drive, and the queued value would bring the old
                // volume back at the next start.
                const held = queued.has(key);
                return (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={HardDrive}
                    title={t("hardwarePanel.hardDisk")}
                    marker={
                      <>
                        {edited && (
                          <PendingBadge>
                            {t("hardwarePanel.edited")}
                          </PendingBadge>
                        )}
                        {queuedMarker(key)}
                      </>
                    }
                    summary={
                      <>
                        <span>{parsed.size || "--"}</span>
                        <span>{parsed.format || "raw"}</span>
                        {parsed.storage && (
                          <span>
                            {t("hardwarePanel.onStorage", {
                              storage: parsed.storage,
                            })}
                          </span>
                        )}
                        {edit.newSize && (
                          <span>
                            {t("hardwarePanel.resizeToNewSize", {
                              newSize: edit.newSize,
                            })}
                          </span>
                        )}
                        {driveOptionChips(edit.options, bus).map((chip) => (
                          <span key={chip}>{chip}</span>
                        ))}
                      </>
                    }
                    open={openRows.has(key)}
                    onToggle={() => {
                      toggleRow(key);
                    }}
                    actions={
                      <>
                        {revertAction(key)}
                        <fieldset
                          disabled={held}
                          title={
                            held ? t("pendingChange.moveResizeWait") : undefined
                          }
                          className="min-w-0"
                        >
                          <MoveDiskDialog
                            clusterId={clusterId}
                            vmId={vmId}
                            diskName={key}
                            storageOptions={diskStorages.map((s) => ({
                              storage: s.storage,
                              type: s.type,
                            }))}
                            currentStorage={parsed.storage}
                            currentFormat={parsed.format}
                          />
                        </fieldset>
                        <IconAction
                          label={t("hardwarePanel.removeKey", { key })}
                          icon={Trash2}
                          destructive
                          onClick={() => {
                            handleRemoveDisk(key);
                          }}
                        />
                      </>
                    }
                    editor={
                      <DriveOptionsFields
                        idPrefix={`hw-disk-${key}`}
                        bus={bus}
                        value={edit.options}
                        stored={storedOptions}
                        running={isRunning}
                        problem={driveLimitProblem(built)}
                        onChange={(options) => {
                          updateDiskEdit(key, { options });
                        }}
                        lead={
                          <Field
                            label={t("hardwarePanel.resizeTo")}
                            note={
                              held && (
                                <p className="mt-1 text-[12.5px] leading-snug text-muted-foreground">
                                  {t("pendingChange.moveResizeWait")}
                                </p>
                              )
                            }
                          >
                            <Input
                              type="text"
                              disabled={held}
                              value={edit.newSize}
                              onChange={(e) => {
                                updateDiskEdit(key, {
                                  newSize: e.target.value,
                                });
                              }}
                              placeholder={parsed.size || "e.g. 64G"}
                              className={fieldInputClass}
                            />
                          </Field>
                        }
                      />
                    }
                  />
                );
              })}
              {pendingNewDisks.map((d) => (
                <DeviceRow
                  key={d.key}
                  name={d.key}
                  icon={HardDrive}
                  title={t("hardwarePanel.hardDisk")}
                  marker={
                    <PendingBadge>
                      {t("hardwarePanel.createdOnSave")}
                    </PendingBadge>
                  }
                  summary={
                    <>
                      <span>{d.size}G</span>
                      {d.format && <span>{d.format}</span>}
                      <span>
                        {t("hardwarePanel.onStorage", { storage: d.storage })}
                      </span>
                      {driveOptionChips(d.options, d.bus).map((chip) => (
                        <span key={chip}>{chip}</span>
                      ))}
                    </>
                  }
                  actions={cancelButton(() => {
                    handleRemovePendingDisk(d.key);
                  })}
                />
              ))}
              {queuedRemovalRows(isDiskDrive)}
            </DeviceList>

            {showAddDisk && (
              <div className="border-t px-[18px] py-4">
                <p className="mb-3 text-sm font-medium">
                  {t("hardwarePanel.newHardDisk")}
                </p>
                <div className="space-y-3">
                  <DriveOptionsFields
                    idPrefix="hw-add-disk"
                    bus={addDiskBus}
                    value={addDiskOptions}
                    problem={addDiskProblem}
                    onChange={setAddDiskOptions}
                    lead={
                      <>
                        <Field label={t("hardwarePanel.bus")}>
                          <select
                            className={fieldSelectClass}
                            value={addDiskBus}
                            onChange={(e) => {
                              pickAddDiskBus(e.target.value);
                            }}
                          >
                            {diskBusTypes.map((b) => (
                              <option key={b.value} value={b.value}>
                                {b.label}
                              </option>
                            ))}
                          </select>
                        </Field>
                        <Field label={t("hardwarePanel.storage")}>
                          <select
                            className={fieldSelectClass}
                            value={addDiskStorage}
                            onChange={(e) => {
                              setAddDiskStorage(e.target.value);
                            }}
                          >
                            <option value="">
                              {t("hardwarePanel.select")}
                            </option>
                            {diskStorages.map((s) => (
                              <option key={s.id} value={s.storage}>
                                {s.storage} ({s.type})
                              </option>
                            ))}
                          </select>
                        </Field>
                        <Field label={t("hardwarePanel.sizeGiB")}>
                          <Input
                            type="number"
                            min={1}
                            className={fieldInputClass}
                            value={addDiskSize}
                            onChange={(e) => {
                              setAddDiskSize(e.target.value);
                            }}
                          />
                        </Field>
                        <Field label={t("hardwarePanel.format")}>
                          <select
                            className={fieldSelectClass}
                            value={diskFormatFor(addDiskType, addDiskFormat)}
                            disabled={addDiskFormats.length === 1}
                            onChange={(e) => {
                              setAddDiskFormat(e.target.value);
                            }}
                          >
                            {diskFormatOptions(addDiskType).map((f) => (
                              <option key={f.value} value={f.value}>
                                {f.label}
                              </option>
                            ))}
                          </select>
                        </Field>
                      </>
                    }
                  />
                </div>
                <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-2">
                  <div className="ml-auto flex gap-2">
                    <Button
                      variant="ghost"
                      size="sm"
                      onClick={() => {
                        setShowAddDisk(false);
                      }}
                    >
                      {t("hardwarePanel.cancel")}
                    </Button>
                    <Button
                      variant="secondary"
                      size="sm"
                      className="gap-1.5"
                      onClick={handleAddDisk}
                      disabled={
                        !addDiskStorage ||
                        !addDiskSize ||
                        addDiskProblem !== null
                      }
                    >
                      <Plus className="h-3.5 w-3.5" /> {t("hardwarePanel.add")}
                    </Button>
                  </div>
                </div>
              </div>
            )}

            <div
              ref={cdromList}
              role="region"
              aria-label={t("hardwarePanel.cdDVDDrives")}
              tabIndex={-1}
              className="outline-none"
            >
              <DeviceList>
                {cdromEntries.map(([key, isoVal]) => {
                  // A cloud-init drive holds the volume Proxmox generates, not
                  // an ISO: picking one would free it, as removing it does.
                  const cloudInit = isCloudInitVolume(isoVal);
                  const title = cloudInit
                    ? t("hardwarePanel.cloudInitDrive")
                    : t("hardwarePanel.cdDvdDrive");
                  const icon = cloudInit ? Monitor : Disc;
                  if (deviceRemovals.has(key)) {
                    return (
                      <DeviceRow
                        key={key}
                        name={key}
                        icon={icon}
                        title={title}
                        struck
                        marker={removedMarker}
                        actions={undoButton(() => {
                          handleUndoRemoveDevice(key);
                        })}
                      />
                    );
                  }
                  const stored = original?.[key];
                  const edited =
                    stored != null &&
                    buildCDROM(isoVal, str(stored)) !== str(stored);
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={icon}
                      title={title}
                      marker={
                        <>
                          {stored == null ? (
                            <PendingBadge>
                              {t("hardwarePanel.addedOnSave")}
                            </PendingBadge>
                          ) : edited ? (
                            <PendingBadge>
                              {t("hardwarePanel.edited")}
                            </PendingBadge>
                          ) : null}
                          {queuedMarker(key)}
                        </>
                      }
                      // A read-only tab has no media picker to show it in.
                      summary={
                        cloudInit || readOnly ? (
                          <span className="break-all font-mono">
                            {isoVal === "none"
                              ? t("hardwarePanel.noMediaEmptyDrive")
                              : isoVal}
                          </span>
                        ) : undefined
                      }
                      actions={
                        <>
                          {revertAction(key)}
                          {!cloudInit && (
                            <select
                              className={cn(
                                fieldSelectClass,
                                "w-64 max-w-full",
                              )}
                              aria-label={t("hardwarePanel.mediaInKey", {
                                key,
                              })}
                              value={isoVal}
                              onChange={(e) => {
                                setCdromEdits((prev) => ({
                                  ...prev,
                                  [key]: e.target.value,
                                }));
                              }}
                            >
                              <option value="none">
                                {t("hardwarePanel.noMediaEmptyDrive")}
                              </option>
                              {isoVal !== "none" &&
                                !isoFiles.some(
                                  (iso) => iso.volid === isoVal,
                                ) && (
                                  <option value={isoVal}>
                                    {t("hardwarePanel.isoValCurrent", {
                                      isoVal,
                                    })}
                                  </option>
                                )}
                              {isoFiles.map((iso) => (
                                <option key={iso.volid} value={iso.volid}>
                                  {iso.volid}
                                </option>
                              ))}
                            </select>
                          )}
                          <IconAction
                            label={t("hardwarePanel.removeKey", { key })}
                            icon={Trash2}
                            destructive
                            onClick={() => {
                              if (cloudInit) {
                                setCloudInitToRemove({ key, volume: isoVal });
                              } else {
                                handleRemoveCDROM(key);
                              }
                            }}
                          />
                        </>
                      }
                    />
                  );
                })}
                {queuedRemovalRows(isCDDrive)}
              </DeviceList>
              {!readOnly &&
                isoStorages.length > 1 &&
                cdromEntries.length > 0 && (
                  <label className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t px-[18px] py-2.5 pl-[44px] text-[12.5px] text-muted-foreground">
                    {t("hardwarePanel.listISOImagesFrom")}
                    <select
                      className={cn(fieldSelectClass, "w-48")}
                      value={cdromStorageId}
                      onChange={(e) => {
                        setCdromStorageId(e.target.value);
                      }}
                    >
                      {isoStorages.map((s) => (
                        <option key={s.id} value={s.id}>
                          {s.storage}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
            </div>

            <DeviceList>
              {firmwareDisks.map(({ key }) => {
                // Staged like any other device removal, so marked like one.
                if (deviceRemovals.has(key)) {
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={key.startsWith("efidisk") ? Key : Shield}
                      title={
                        key.startsWith("efidisk")
                          ? t("hardwarePanel.efiDisk")
                          : t("hardwarePanel.tpmState")
                      }
                      struck
                      marker={removedMarker}
                      actions={undoButton(() => {
                        handleUndoRemoveDevice(key);
                      })}
                    />
                  );
                }
                if (key.startsWith("efidisk")) {
                  const efi = parseEFIDisk(deviceValue(key));
                  // Not while a change of it waits, here or in Proxmox's
                  // queue, as Proxmox's Hardware tab offers it.
                  const enrollOffered =
                    offersCertEnroll &&
                    deviceEdits[key] === undefined &&
                    !queued.has(key) &&
                    suggestsCertEnroll(parseEFIDisk(str(config[key])));
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={Key}
                      title={t("hardwarePanel.efiDisk")}
                      marker={
                        <>
                          {editedMarker(key)}
                          {queuedMarker(key)}
                        </>
                      }
                      summary={
                        <>
                          <span>
                            {t("hardwarePanel.onStorage", {
                              storage: efi.storage,
                            })}
                          </span>
                          <span>{efi.efitype}</span>
                          {efi.preEnrolledKeys && (
                            <span>
                              {t("hardwarePanel.secureBootKeysEnrolled")}
                            </span>
                          )}
                          {efi.msCert === "2023k" && (
                            <span>{t("hardwarePanel.certificates2023")}</span>
                          )}
                        </>
                      }
                      actions={
                        <>
                          {revertAction(key)}
                          {deviceEdits[key] !== undefined &&
                            undoButton(() => {
                              stageDeviceEdit(key, str(config[key]));
                            })}
                          {enrollOffered && (
                            <Button
                              variant="ghost"
                              size="sm"
                              className="h-7 px-2"
                              onClick={() => {
                                setCertEnrollAsked(true);
                              }}
                            >
                              {t("hardwarePanel.enrollUpdatedCertificates")}
                            </Button>
                          )}
                          <IconAction
                            label={t("hardwarePanel.removeKey", { key })}
                            icon={Trash2}
                            destructive
                            onClick={() => {
                              handleRemoveDevice(key);
                            }}
                          />
                        </>
                      }
                    />
                  );
                }
                const tpm = parseTPMState(str(config[key]));
                return (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={Shield}
                    title={t("hardwarePanel.tpmState")}
                    marker={queuedMarker(key)}
                    summary={
                      <>
                        <span>
                          {t("hardwarePanel.onStorage", {
                            storage: tpm.storage,
                          })}
                        </span>
                        <span>{tpm.version}</span>
                      </>
                    }
                    actions={
                      <>
                        {revertAction(key)}
                        <IconAction
                          label={t("hardwarePanel.removeKey", { key })}
                          icon={Trash2}
                          destructive
                          onClick={() => {
                            handleRemoveDevice(key);
                          }}
                        />
                      </>
                    }
                  />
                );
              })}
              {unusedDisks.map(({ key, parsed }) => {
                // Never staged, so never "marked for removal": the Remove
                // button asks first and then deletes (see unusedToDelete).
                const volume = parsed.volume || str(config[key] ?? "");
                const attachedAs = attachedDriveOf(volume);
                if (attachedAs !== undefined) {
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={HardDrive}
                      title={t("hardwarePanel.detachedDisk")}
                      marker={
                        <PendingBadge>
                          {t("hardwarePanel.attachedOnSaveAs", {
                            drive: attachedAs,
                          })}
                        </PendingBadge>
                      }
                      summary={
                        <span className="break-all font-mono">{volume}</span>
                      }
                      actions={cancelButton(() => {
                        handleCancelPendingDevice(attachedAs);
                      })}
                    />
                  );
                }
                const attachProblem = driveLimitProblem(
                  buildDriveOptions(attachOptions, "", attachBus),
                );
                return (
                  <DeviceRow
                    key={key}
                    name={key}
                    icon={HardDrive}
                    title={t("hardwarePanel.detachedDisk")}
                    marker={
                      <Badge variant="warning">
                        {t("hardwarePanel.unused")}
                      </Badge>
                    }
                    summary={
                      <>
                        <span className="break-all font-mono">{volume}</span>
                        <span>{t("hardwarePanel.stillTakesSpaceOnIts")}</span>
                      </>
                    }
                    open={attachOpen === key}
                    onToggle={() => {
                      toggleAttach(key);
                    }}
                    editLabel={t("hardwarePanel.attachKey", { key })}
                    editor={
                      <>
                        <DriveOptionsFields
                          idPrefix={`hw-attach-${key}`}
                          bus={attachBus}
                          value={attachOptions}
                          problem={attachProblem}
                          onChange={setAttachOptions}
                          lead={
                            <Field label={t("hardwarePanel.bus")}>
                              <select
                                className={fieldSelectClass}
                                value={attachBus}
                                onChange={(e) => {
                                  pickAttachBus(e.target.value);
                                }}
                              >
                                {diskBusTypes.map((b) => (
                                  <option key={b.value} value={b.value}>
                                    {b.label}
                                  </option>
                                ))}
                              </select>
                            </Field>
                          }
                        />
                        <div className="flex justify-end">
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={attachProblem !== null}
                            onClick={() => {
                              handleAttach(volume);
                            }}
                          >
                            {t("hardwarePanel.attach")}
                          </Button>
                        </div>
                      </>
                    }
                    actions={
                      <IconAction
                        label={t("hardwarePanel.removeKey", { key })}
                        icon={Trash2}
                        destructive
                        onClick={() => {
                          openUnusedDelete(key, volume);
                        }}
                      />
                    }
                  />
                );
              })}
              {config["vmstate"] != null && (
                // A hibernated VM's saved RAM: like an unusedN, Remove frees
                // the volume, so it asks first and is sent at once.
                <DeviceRow
                  name="vmstate"
                  icon={Download}
                  title={t("hardwarePanel.hibernationVMState")}
                  summary={
                    <span className="break-all font-mono">
                      {str(config["vmstate"])}
                    </span>
                  }
                  actions={
                    <IconAction
                      label={t("hardwarePanel.removeKey", { key: "vmstate" })}
                      icon={Trash2}
                      destructive
                      onClick={() => {
                        openUnusedDelete("vmstate", str(config["vmstate"]));
                      }}
                    />
                  }
                />
              )}
              {queuedRemovalRows(isFirmwareDisk)}
              {pendingDrives.map(([key, val]) => (
                <DeviceRow
                  key={key}
                  name={key}
                  icon={
                    key.startsWith("efidisk")
                      ? Key
                      : key.startsWith("tpmstate")
                        ? Shield
                        : isCloudInitVolume(val)
                          ? Monitor
                          : HardDrive
                  }
                  title={
                    key.startsWith("efidisk")
                      ? t("hardwarePanel.efiDisk")
                      : key.startsWith("tpmstate")
                        ? t("hardwarePanel.tpmState")
                        : isCloudInitVolume(val)
                          ? t("hardwarePanel.cloudInitDrive")
                          : t("hardwarePanel.drive")
                  }
                  marker={
                    <PendingBadge>
                      {t("hardwarePanel.addedOnSave")}
                    </PendingBadge>
                  }
                  summary={<span className="break-all font-mono">{val}</span>}
                  actions={cancelButton(() => {
                    handleCancelPendingDevice(key);
                  })}
                />
              ))}
            </DeviceList>
          </Panel>

          <Panel
            flush
            title={t("hardwarePanel.network")}
            aside={plural(nicKeys.length, "device")}
          >
            {nicKeys.length === 0 && queuedRemovals(isNIC).length === 0 && (
              <p className="border-t px-[18px] py-3 text-sm text-muted-foreground">
                {t("hardwarePanel.noNetworkDevicesConfigured")}
              </p>
            )}
            <DeviceList>
              {nicKeys.map((nicKey) => {
                const nic = nicEdits[nicKey];
                if (!nic) return null;
                if (deviceRemovals.has(nicKey)) {
                  return (
                    <DeviceRow
                      key={nicKey}
                      name={nicKey}
                      icon={Network}
                      title={t("hardwarePanel.networkDevice")}
                      struck
                      marker={removedMarker}
                      actions={undoButton(() => {
                        handleUndoRemoveDevice(nicKey);
                      })}
                    />
                  );
                }
                const stored = str(original?.[nicKey] ?? "");
                const edited = buildNet(savedNic(nic), stored) !== stored;
                return (
                  <DeviceRow
                    key={nicKey}
                    name={nicKey}
                    icon={Network}
                    title={t("hardwarePanel.networkDevice")}
                    marker={
                      <>
                        {edited && (
                          <PendingBadge>
                            {t("hardwarePanel.edited")}
                          </PendingBadge>
                        )}
                        {queuedMarker(nicKey)}
                      </>
                    }
                    summary={
                      <>
                        <span>
                          {netModels.find((m) => m.value === nic.model)
                            ?.label ?? nic.model}
                        </span>
                        <span>
                          {nic.bridge
                            ? t("hardwarePanel.onBridge", {
                                bridge: nic.bridge,
                              })
                            : t("hardwarePanel.noBridgeNAT")}
                        </span>
                        {nic.vlanTag && (
                          <span>
                            {t("hardwarePanel.vlanVlanTag", {
                              vlanTag: nic.vlanTag,
                            })}
                          </span>
                        )}
                        {nic.mac && (
                          <span className="font-mono">{nic.mac}</span>
                        )}
                        {nic.firewall && (
                          <span>{t("hardwarePanel.firewallOn")}</span>
                        )}
                        {nic.linkDown && (
                          <span>{t("hardwarePanel.disconnected")}</span>
                        )}
                      </>
                    }
                    open={openRows.has(nicKey)}
                    onToggle={() => {
                      toggleRow(nicKey);
                    }}
                    actions={
                      <>
                        {revertAction(nicKey)}
                        <IconAction
                          label={t("hardwarePanel.removeNicKey", { nicKey })}
                          icon={Trash2}
                          destructive
                          onClick={() => {
                            handleRemoveDevice(nicKey);
                          }}
                        />
                      </>
                    }
                    editor={
                      <>
                        <FieldGrid>
                          <Field label={t("hardwarePanel.model")}>
                            <select
                              className={fieldSelectClass}
                              value={nic.model}
                              onChange={(e) => {
                                updateNicEdit(nicKey, {
                                  model: e.target.value,
                                });
                              }}
                            >
                              <CurrentValueOption
                                value={storedNics[nicKey]?.model ?? ""}
                                known={netModels.map((m) => m.value)}
                              />
                              {netModels.map((m) => (
                                <option key={m.value} value={m.value}>
                                  {m.label}
                                </option>
                              ))}
                            </select>
                          </Field>
                          <Field
                            label={t("hardwarePanel.macAddress")}
                            className="col-span-2"
                            note={macNote(nicKey, nic)}
                          >
                            <Input
                              value={nic.mac}
                              onChange={(e) => {
                                updateNicEdit(nicKey, { mac: e.target.value });
                              }}
                              placeholder="auto"
                              className={cn(fieldInputClass, "font-mono")}
                            />
                          </Field>
                          <Field label={t("hardwarePanel.bridge")}>
                            {bridgeNames.length > 0 ? (
                              <select
                                className={fieldSelectClass}
                                value={nic.bridge}
                                onChange={(e) => {
                                  updateNicEdit(nicKey, {
                                    bridge: e.target.value,
                                  });
                                }}
                              >
                                {/* No bridge is qemu's user-mode network,
                                    NATed, with its own DHCP and DNS ($net_fmt's
                                    bridge, src/PVE/QemuServer/Network.pm). */}
                                <option value="">
                                  {t("hardwarePanel.noBridgeNAT2")}
                                </option>
                                <CurrentValueOption
                                  value={storedNics[nicKey]?.bridge ?? ""}
                                  known={bridgeNames}
                                />
                                {/* One typed before the list arrived, neither
                                    listed nor stored, which the select would
                                    otherwise show as its first option. */}
                                {nic.bridge &&
                                  nic.bridge !== storedNics[nicKey]?.bridge &&
                                  !bridgeNames.includes(nic.bridge) && (
                                    <option value={nic.bridge}>
                                      {nic.bridge}
                                    </option>
                                  )}
                                {bridgeNames.map((b) => (
                                  <option key={b} value={b}>
                                    {b}
                                  </option>
                                ))}
                              </select>
                            ) : (
                              <Input
                                value={nic.bridge}
                                onChange={(e) => {
                                  updateNicEdit(nicKey, {
                                    bridge: e.target.value,
                                  });
                                }}
                                placeholder="vmbr0"
                                className={fieldInputClass}
                              />
                            )}
                          </Field>
                          <Field label={t("hardwarePanel.vlanTag")}>
                            <Input
                              type="number"
                              min={1}
                              max={4094}
                              value={nic.vlanTag}
                              onChange={(e) => {
                                updateNicEdit(nicKey, {
                                  vlanTag: e.target.value,
                                });
                              }}
                              placeholder={t("hardwarePanel.none")}
                              className={fieldInputClass}
                            />
                          </Field>
                          <Field label={t("hardwarePanel.rateLimitMBS")}>
                            <Input
                              type="number"
                              min={0}
                              value={nic.rateLimit}
                              onChange={(e) => {
                                updateNicEdit(nicKey, {
                                  rateLimit: e.target.value,
                                });
                              }}
                              placeholder={t("hardwarePanel.unlimited")}
                              className={fieldInputClass}
                            />
                          </Field>
                          <Field
                            label={t("hardwarePanel.multiqueue")}
                            note={queuesNote(nicKey, nic)}
                          >
                            <Input
                              type="number"
                              min={0}
                              max={64}
                              value={nic.multiqueue}
                              onChange={(e) => {
                                updateNicEdit(nicKey, {
                                  multiqueue: e.target.value,
                                });
                              }}
                              className={fieldInputClass}
                            />
                          </Field>
                          <Field label={t("hardwarePanel.mtu")}>
                            <Input
                              type="number"
                              min={0}
                              value={nic.mtu}
                              onChange={(e) => {
                                updateNicEdit(nicKey, { mtu: e.target.value });
                              }}
                              placeholder={t("hardwarePanel.default")}
                              className={fieldInputClass}
                            />
                          </Field>
                        </FieldGrid>
                        <Checks>
                          <Check
                            id={`hw-${nicKey}-fw`}
                            label={t("hardwarePanel.firewall")}
                            checked={nic.firewall}
                            onCheckedChange={(v) => {
                              updateNicEdit(nicKey, { firewall: v === true });
                            }}
                          />
                          <Check
                            id={`hw-${nicKey}-linkdown`}
                            label={t("hardwarePanel.disconnect")}
                            checked={nic.linkDown}
                            onCheckedChange={(v) => {
                              updateNicEdit(nicKey, { linkDown: v === true });
                            }}
                          />
                        </Checks>
                      </>
                    }
                  />
                );
              })}
              {pendingRows(
                /^net\d+$/,
                Network,
                t("hardwarePanel.networkDevice"),
              )}
              {queuedRemovalRows(isNIC)}
            </DeviceList>
          </Panel>

          {hasOtherDevices && (
            <Panel
              flush
              title={t("hardwarePanel.otherDevices")}
              aside={plural(otherDeviceCount, "device")}
            >
              <DeviceList>
                {usbKeys.map((key) => {
                  const parsed = parseUSB(deviceValue(key));
                  if (deviceRemovals.has(key)) {
                    return (
                      <DeviceRow
                        key={key}
                        name={key}
                        icon={Usb}
                        title={t("hardwarePanel.usbDevice")}
                        struck
                        marker={removedMarker}
                        actions={undoButton(() => {
                          handleUndoRemoveDevice(key);
                        })}
                      />
                    );
                  }
                  // qemu-server's check_usb_perm refuses to change or delete a
                  // raw host passthrough for anyone but root@pam, and a Nexara
                  // token never is — so a Remove would fail, and take the rest of
                  // the Save down with it. The row says why in its place, as text:
                  // a disabled button's title never shows (Button takes no pointer
                  // events when disabled).
                  const rootOnly = isRawUSBPassthrough(
                    parseUSB(str(config[key])),
                  );
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={Usb}
                      title={t("hardwarePanel.usbDevice")}
                      marker={
                        <>
                          {editedMarker(key)}
                          {queuedMarker(key)}
                        </>
                      }
                      summary={
                        <>
                          {parsed.spice ? (
                            <span>{t("hardwarePanel.spiceRedirection")}</span>
                          ) : parsed.mapping ? (
                            <>
                              <span>{t("hardwarePanel.mapped")}</span>
                              <span className="font-mono">
                                {parsed.mapping}
                              </span>
                            </>
                          ) : (
                            <span>{usbHostLabel(parsed.host, usbDevices)}</span>
                          )}
                          {parsed.usb3 && (
                            <span>{t("hardwarePanel.usb3")}</span>
                          )}
                          {rootOnly && (
                            <span>
                              {t("hardwarePanel.passedThroughDirectlyOnlyRoot")}
                            </span>
                          )}
                        </>
                      }
                      actions={
                        rootOnly ? (
                          (revertAction(key) ?? undefined)
                        ) : (
                          <>
                            {revertAction(key)}
                            {editActions(key)}
                            <IconAction
                              label={t("hardwarePanel.removeKey", { key })}
                              icon={Trash2}
                              destructive
                              onClick={() => {
                                handleRemoveDevice(key);
                              }}
                            />
                          </>
                        )
                      }
                    />
                  );
                })}
                {pendingRows(/^usb\d+$/, Usb, t("hardwarePanel.usbDevice"))}

                {pciKeys.map((key) => {
                  const parsed = parsePCI(deviceValue(key));
                  if (deviceRemovals.has(key)) {
                    return (
                      <DeviceRow
                        key={key}
                        name={key}
                        icon={Cpu}
                        title={t("hardwarePanel.pciDevice")}
                        struck
                        marker={removedMarker}
                        actions={undoButton(() => {
                          handleUndoRemoveDevice(key);
                        })}
                      />
                    );
                  }
                  // check_hostpci_perm refuses to change or delete a host
                  // device, or a romfile, for anyone but root@pam — the USB rows'
                  // reason, and said the same way.
                  const rootOnly = isRootOnlyPCI(parsePCI(str(config[key])));
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={Cpu}
                      title={t("hardwarePanel.pciDevice")}
                      marker={
                        <>
                          {editedMarker(key)}
                          {queuedMarker(key)}
                        </>
                      }
                      summary={
                        <>
                          {parsed.mapping ? (
                            <>
                              <span>{t("hardwarePanel.mapped")}</span>
                              <span className="font-mono">
                                {parsed.mapping}
                              </span>
                            </>
                          ) : (
                            <span>{pciHostLabel(parsed.host, pciDevices)}</span>
                          )}
                          {parsed.pcie && (
                            <span>{t("hardwarePanel.pCIe")}</span>
                          )}
                          {parsed.xvga && <span>x-vga</span>}
                          {rootOnly && (
                            <span>
                              {parsed.host
                                ? t(
                                    "hardwarePanel.passedThroughDirectlyOnlyRoot",
                                  )
                                : t("hardwarePanel.usesAROMFileOnly")}
                            </span>
                          )}
                        </>
                      }
                      actions={
                        rootOnly ? (
                          (revertAction(key) ?? undefined)
                        ) : (
                          <>
                            {revertAction(key)}
                            {editActions(key)}
                            <IconAction
                              label={t("hardwarePanel.removeKey", { key })}
                              icon={Trash2}
                              destructive
                              onClick={() => {
                                handleRemoveDevice(key);
                              }}
                            />
                          </>
                        )
                      }
                    />
                  );
                })}
                {pendingRows(/^hostpci\d+$/, Cpu, t("hardwarePanel.pciDevice"))}

                {serialKeys.map((key) => {
                  const val = str(config[key]);
                  // $update_vm_api (src/PVE/API2/Qemu.pm) lets nobody but
                  // root@pam delete a serialN that is not a socket: the USB rows'
                  // reason, said the same way.
                  const rootOnly = val !== "socket";
                  if (deviceRemovals.has(key)) {
                    return (
                      <DeviceRow
                        key={key}
                        name={key}
                        icon={Terminal}
                        title={t("hardwarePanel.serialPort")}
                        struck
                        marker={removedMarker}
                        actions={undoButton(() => {
                          handleUndoRemoveDevice(key);
                        })}
                      />
                    );
                  }
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={Terminal}
                      title={t("hardwarePanel.serialPort")}
                      marker={queuedMarker(key)}
                      summary={
                        <>
                          <span className="font-mono">{val}</span>
                          {rootOnly && (
                            <span>
                              {t("hardwarePanel.aHostSerialPortOnly")}
                            </span>
                          )}
                        </>
                      }
                      actions={
                        rootOnly ? (
                          (revertAction(key) ?? undefined)
                        ) : (
                          <>
                            {revertAction(key)}
                            <IconAction
                              label={t("hardwarePanel.removeKey", { key })}
                              icon={Trash2}
                              destructive
                              onClick={() => {
                                handleRemoveDevice(key);
                              }}
                            />
                          </>
                        )
                      }
                    />
                  );
                })}
                {pendingRows(
                  /^serial\d+$/,
                  Terminal,
                  t("hardwarePanel.serialPort"),
                )}

                {config["rng0"] != null && !deviceRemovals.has("rng0") ? (
                  (() => {
                    const rng = parseRNG(deviceValue("rng0"));
                    return (
                      <DeviceRow
                        name="rng0"
                        icon={Dice1}
                        title={t("hardwarePanel.virtIORNG")}
                        marker={
                          <>
                            {editedMarker("rng0")}
                            {queuedMarker("rng0")}
                          </>
                        }
                        summary={
                          <>
                            <span className="font-mono">{rng.source}</span>
                            {rngUnlimited(rng) && (
                              <span>{t("hardwarePanel.noLimit")}</span>
                            )}
                            {rng.maxBytes && !rngUnlimited(rng) && (
                              <span>
                                {t("hardwarePanel.atMostMaxBytesBytes", {
                                  maxBytes: rng.maxBytes,
                                })}
                              </span>
                            )}
                            {rng.period && (
                              <span>
                                {t("hardwarePanel.everyPeriodMs", {
                                  period: rng.period,
                                })}
                              </span>
                            )}
                          </>
                        }
                        actions={
                          <>
                            {revertAction("rng0")}
                            {offersRng && editActions("rng0")}
                            <IconAction
                              label={t("hardwarePanel.removeRng0")}
                              icon={Trash2}
                              destructive
                              onClick={() => {
                                handleRemoveDevice("rng0");
                              }}
                            />
                          </>
                        }
                      />
                    );
                  })()
                ) : deviceRemovals.has("rng0") ? (
                  <DeviceRow
                    name="rng0"
                    icon={Dice1}
                    title={t("hardwarePanel.virtIORNG")}
                    struck
                    marker={removedMarker}
                    actions={undoButton(() => {
                      handleUndoRemoveDevice("rng0");
                    })}
                  />
                ) : pendingDeviceAdds["rng0"] ? (
                  <DeviceRow
                    name="rng0"
                    icon={Dice1}
                    title={t("hardwarePanel.virtIORNG")}
                    marker={
                      <PendingBadge>
                        {t("hardwarePanel.addedOnSave")}
                      </PendingBadge>
                    }
                    summary={
                      <span className="break-all font-mono">
                        {pendingDeviceAdds["rng0"]}
                      </span>
                    }
                    actions={cancelButton(() => {
                      handleCancelPendingDevice("rng0");
                    })}
                  />
                ) : null}

                {virtiofsKeys.map((key) => {
                  const parsed = parseVirtioFS(deviceValue(key));
                  if (deviceRemovals.has(key)) {
                    return (
                      <DeviceRow
                        key={key}
                        name={key}
                        icon={FolderOpen}
                        title={t("hardwarePanel.virtioFSShare")}
                        struck
                        marker={removedMarker}
                        actions={undoButton(() => {
                          handleUndoRemoveDevice(key);
                        })}
                      />
                    );
                  }
                  return (
                    <DeviceRow
                      key={key}
                      name={key}
                      icon={FolderOpen}
                      title={t("hardwarePanel.virtioFSShare")}
                      marker={
                        <>
                          {editedMarker(key)}
                          {queuedMarker(key)}
                        </>
                      }
                      summary={
                        <>
                          <span className="font-mono">{parsed.dirid}</span>
                          {parsed.cache && (
                            <span>
                              {t("hardwarePanel.cacheCache", {
                                cache: parsed.cache,
                              })}
                            </span>
                          )}
                          {parsed.acl ? (
                            <span>{t("hardwarePanel.posixAcls")}</span>
                          ) : (
                            parsed.xattr && (
                              <span>{t("hardwarePanel.xattr")}</span>
                            )
                          )}
                          {parsed.directIo && (
                            <span>{t("hardwarePanel.directIO")}</span>
                          )}
                        </>
                      }
                      actions={
                        <>
                          {revertAction(key)}
                          {offersVirtiofs && editActions(key)}
                          <IconAction
                            label={t("hardwarePanel.removeKey", { key })}
                            icon={Trash2}
                            destructive
                            onClick={() => {
                              handleRemoveDevice(key);
                            }}
                          />
                        </>
                      }
                    />
                  );
                })}
                {pendingRows(
                  /^virtiofs\d+$/,
                  FolderOpen,
                  t("hardwarePanel.virtiofsShare"),
                )}
                {queuedRemovalRows(isOtherDevice)}
              </DeviceList>
            </Panel>
          )}

          <Panel flush title={t("hardwarePanel.options")}>
            <GroupList>
              <Group title={t("hardwarePanel.guest")}>
                {queuedNote(PENDING_GROUP_KEYS.guest)}
                <FieldGrid>
                  <Field
                    label={t("hardwarePanel.osType")}
                    className="col-span-2"
                  >
                    <select
                      className={fieldSelectClass}
                      value={ostype}
                      onChange={(e) => {
                        setOstype(e.target.value);
                      }}
                    >
                      <CurrentValueOption
                        value={storedSelects.ostype}
                        known={osTypes.map((o) => o.value)}
                      />
                      {osTypes.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field label={t("hardwarePanel.localTimeForRTC")}>
                    <select
                      className={fieldSelectClass}
                      value={localtime}
                      onChange={(e) => {
                        setLocaltime(e.target.value);
                      }}
                    >
                      <option value="">
                        {t("hardwarePanel.localTimeDefault")}
                      </option>
                      <option value="1">{t("hardwarePanel.yes")}</option>
                      <option value="0">{t("hardwarePanel.no")}</option>
                    </select>
                  </Field>
                </FieldGrid>
                <Checks>
                  <Check
                    id="hw-agent"
                    label={t("hardwarePanel.agent")}
                    checked={agentEnabled}
                    onCheckedChange={(v) => {
                      setAgentEnabled(v === true);
                    }}
                  />
                  {agentEnabled && (
                    <Check
                      id="hw-agent-fstrim"
                      label={t("hardwarePanel.fstrim")}
                      checked={agentFstrim}
                      onCheckedChange={(v) => {
                        setAgentFstrim(v === true);
                      }}
                    />
                  )}
                  {agentEnabled && (
                    <Check
                      id="hw-agent-freeze-fs"
                      label={t("hardwarePanel.agentFreezeFs")}
                      checked={agentFreezeFs}
                      onCheckedChange={(v) => {
                        setAgentFreezeFs(v === true);
                      }}
                    />
                  )}
                  {agentEnabled &&
                    (nodeOffersSyncTime ||
                      parseAgent(str(original?.["agent"] ?? ""))
                        .syncTimeOnResume) && (
                      <Check
                        id="hw-agent-sync-time"
                        label={t("hardwarePanel.agentSyncTime")}
                        checked={agentSyncTime}
                        onCheckedChange={(v) => {
                          setAgentSyncTime(v === true);
                        }}
                      />
                    )}
                  <Check
                    id="hw-tablet"
                    label={t("hardwarePanel.tablet")}
                    checked={tablet}
                    onCheckedChange={(v) => {
                      setTablet(v === true);
                    }}
                  />
                </Checks>
                {agentEnabled && !agentFreezeFs && (
                  <p className="text-[12.5px] text-amber-700 dark:text-amber-400">
                    {t("hardwarePanel.agentFreezeFsOff")}
                  </p>
                )}
                {agentEnabled && (
                  <FieldGrid>
                    <Field label={t("hardwarePanel.agentType")}>
                      <select
                        className={fieldSelectClass}
                        value={agentType}
                        onChange={(e) => {
                          setAgentType(e.target.value);
                        }}
                      >
                        <option value="">
                          {t("hardwarePanel.agentTypeDefault")}
                        </option>
                        <option value="virtio">VirtIO</option>
                        <option value="isa">ISA</option>
                      </select>
                    </Field>
                  </FieldGrid>
                )}
              </Group>

              <Group title={t("hardwarePanel.virtualization")}>
                {queuedNote(PENDING_GROUP_KEYS.virtualization)}
                <Checks>
                  <Check
                    id="hw-kvm"
                    label={t("hardwarePanel.kvm")}
                    checked={kvmEnabled}
                    onCheckedChange={(v) => {
                      setKvmEnabled(v === true);
                    }}
                  />
                  <Check
                    id="hw-acpi"
                    label={t("hardwarePanel.acpi")}
                    checked={acpi}
                    onCheckedChange={(v) => {
                      setAcpi(v === true);
                    }}
                  />
                </Checks>
                <div className="space-y-1.5">
                  <p className="text-[12.5px] text-muted-foreground">
                    {t("hardwarePanel.hotplug")}
                  </p>
                  <Checks>
                    {(["network", "disk", "usb", "memory", "cpu"] as const).map(
                      (opt) => {
                        const parts = hotplug;
                        const checked = parts.includes(opt);
                        return (
                          <Check
                            key={opt}
                            id={`hp-${opt}`}
                            label={HOTPLUG_LABELS[opt]}
                            checked={checked}
                            onCheckedChange={(v) => {
                              const next =
                                v === true
                                  ? [...parts, opt]
                                  : parts.filter((p) => p !== opt);
                              setHotplug(next);
                            }}
                          />
                        );
                      },
                    )}
                  </Checks>
                </div>
              </Group>

              <Group
                title={t("hardwarePanel.startup")}
                summary={
                  onboot
                    ? t("hardwarePanel.startsWithTheNode")
                    : t("hardwarePanel.startedByHand")
                }
              >
                {queuedNote(PENDING_GROUP_KEYS.startup)}
                <Checks>
                  <Check
                    id="hw-onboot"
                    label={t("hardwarePanel.startAtBoot")}
                    checked={onboot}
                    onCheckedChange={(v) => {
                      setOnboot(v === true);
                    }}
                  />
                  <Check
                    id="hw-protection"
                    label={t("hardwarePanel.protection")}
                    checked={protection}
                    onCheckedChange={(v) => {
                      setProtection(v === true);
                    }}
                  />
                </Checks>
                <FieldGrid>
                  <Field label={t("hardwarePanel.startupOrder")}>
                    <Input
                      type="number"
                      min={0}
                      value={startupOrder}
                      onChange={(e) => {
                        setStartupOrder(e.target.value);
                      }}
                      placeholder="#"
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.upDelayS")}>
                    <Input
                      type="number"
                      min={0}
                      value={startupUp}
                      onChange={(e) => {
                        setStartupUp(e.target.value);
                      }}
                      placeholder="0"
                      className={fieldInputClass}
                    />
                  </Field>
                  <Field label={t("hardwarePanel.downDelayS")}>
                    <Input
                      type="number"
                      min={0}
                      value={startupDown}
                      onChange={(e) => {
                        setStartupDown(e.target.value);
                      }}
                      placeholder="0"
                      className={fieldInputClass}
                    />
                  </Field>
                </FieldGrid>
              </Group>
            </GroupList>

            <DisclosureRow
              open={advancedOpen}
              onToggle={() => {
                setAdvancedOpen((open) => !open);
              }}
            >
              {t("hardwarePanel.advancedOptions")}
            </DisclosureRow>
            {advancedOpen && (
              <GroupList>
                <Group title={t("hardwarePanel.clockAndKeyboard")}>
                  {queuedNote(PENDING_GROUP_KEYS.clock)}
                  <FieldGrid>
                    <Field label={t("hardwarePanel.rtcStartDate")}>
                      <Input
                        value={startdate}
                        onChange={(e) => {
                          setStartdate(e.target.value);
                        }}
                        placeholder="now"
                        className={fieldInputClass}
                      />
                    </Field>
                    <Field label={t("hardwarePanel.keyboardLayout")}>
                      <select
                        className={fieldSelectClass}
                        value={keyboard}
                        onChange={(e) => {
                          setKeyboard(e.target.value);
                        }}
                      >
                        <option value="">
                          {t("hardwarePanel.defaultGuestHandled")}
                        </option>
                        <CurrentValueOption
                          value={storedSelects.keyboard}
                          known={keyboardLayouts}
                        />
                        {keyboardLayouts.map((k) => (
                          <option key={k} value={k}>
                            {k}
                          </option>
                        ))}
                      </select>
                    </Field>
                  </FieldGrid>
                  <Checks>
                    <Check
                      id="hw-tdf"
                      label={t("hardwarePanel.timeDriftFix")}
                      checked={tdf}
                      onCheckedChange={(v) => {
                        setTdf(v === true);
                      }}
                    />
                  </Checks>
                </Group>

                <Group title={t("hardwarePanel.migrationAndSavedState")}>
                  {queuedNote(PENDING_GROUP_KEYS.migration)}
                  <FieldGrid>
                    <Field
                      label={t("hardwarePanel.vmStateStorage")}
                      className="col-span-2"
                    >
                      <select
                        className={fieldSelectClass}
                        value={vmstatestorage}
                        onChange={(e) => {
                          setVmstatestorage(e.target.value);
                        }}
                      >
                        <option value="">{t("hardwarePanel.automatic")}</option>
                        <CurrentValueOption
                          value={storedSelects.vmstatestorage}
                          known={diskStorages.map((st) => st.storage)}
                        />
                        {diskStorages.map((st) => (
                          <option key={st.id} value={st.storage}>
                            {st.storage} ({st.type})
                          </option>
                        ))}
                      </select>
                    </Field>
                    <Field label={t("hardwarePanel.migrateDowntimeS")}>
                      <Input
                        type="number"
                        min={0}
                        step={0.1}
                        value={migrateDowntime}
                        onChange={(e) => {
                          setMigrateDowntime(e.target.value);
                        }}
                        placeholder={t("hardwarePanel.migrateDowntimeDefault")}
                        className={fieldInputClass}
                      />
                    </Field>
                    <Field label={t("hardwarePanel.migrateSpeedMBS")}>
                      <Input
                        type="number"
                        min={0}
                        value={migrateSpeed}
                        onChange={(e) => {
                          setMigrateSpeed(e.target.value);
                        }}
                        placeholder={t("hardwarePanel.zeroUnlimited")}
                        className={fieldInputClass}
                      />
                    </Field>
                  </FieldGrid>
                </Group>

                <Group title={t("hardwarePanel.powerAndWatchdog")}>
                  {queuedNote(PENDING_GROUP_KEYS.power)}
                  <Checks>
                    <Check
                      id="hw-reboot"
                      label={t("hardwarePanel.allowReboot")}
                      checked={reboot}
                      onCheckedChange={(v) => {
                        setReboot(v === true);
                      }}
                    />
                    <Check
                      id="hw-freeze"
                      label={t("hardwarePanel.freezeCPUAtStartup")}
                      checked={freeze}
                      onCheckedChange={(v) => {
                        setFreeze(v === true);
                      }}
                    />
                  </Checks>
                  <FieldGrid>
                    <Field label={t("hardwarePanel.watchdogDevice")}>
                      <select
                        className={fieldSelectClass}
                        value={watchdogModel}
                        aria-label={t("hardwarePanel.watchdogDevice")}
                        onChange={(e) => {
                          setWatchdogModel(e.target.value);
                        }}
                      >
                        <option value="">{t("hardwarePanel.none")}</option>
                        <CurrentValueOption
                          value={storedSelects.watchdogModel}
                          known={watchdogModels.map((m) => m.value)}
                        />
                        {watchdogModels.map((m) => (
                          <option key={m.value} value={m.value}>
                            {m.label}
                          </option>
                        ))}
                      </select>
                    </Field>
                    <Field label={t("hardwarePanel.watchdogAction")}>
                      <select
                        className={fieldSelectClass}
                        value={watchdogAction}
                        aria-label={t("hardwarePanel.watchdogAction")}
                        disabled={!watchdogModel}
                        onChange={(e) => {
                          setWatchdogAction(e.target.value);
                        }}
                      >
                        <CurrentValueOption
                          value={storedSelects.watchdogAction}
                          known={watchdogActions.map((a) => a.value)}
                        />
                        {watchdogActions.map((a) => (
                          <option key={a.value} value={a.value}>
                            {a.label}
                          </option>
                        ))}
                      </select>
                    </Field>
                  </FieldGrid>
                </Group>

                <Group
                  title={t("hardwarePanel.smbios")}
                  summary={t("hardwarePanel.type1WhatTheGuest")}
                >
                  {queuedNote(PENDING_GROUP_KEYS.smbios)}
                  <Field
                    label={t("hardwarePanel.uuid")}
                    note={
                      smbiosUuidChanged && (
                        <p className="mt-1.5 flex items-start gap-1.5 text-[12.5px] leading-snug text-amber-700 dark:text-amber-400">
                          <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                          <span>
                            {smbiosUuid
                              ? t("hardwarePanel.changingTheSMBIOSUUID")
                              : t("hardwarePanel.clearingThisRemovesTheSMBIOS")}
                          </span>
                        </p>
                      )
                    }
                  >
                    <Input
                      value={smbiosUuid}
                      onChange={(e) => {
                        setSmbiosUuid(e.target.value);
                      }}
                      placeholder={
                        originalSmbiosUuid
                          ? originalSmbiosUuid
                          : t("hardwarePanel.autoGeneratedOnFirstBoot")
                      }
                      className={cn(fieldInputClass, "font-mono")}
                    />
                  </Field>
                  <FieldGrid>
                    {SMBIOS_TEXT_FIELDS.map((field) => (
                      <Field key={field} label={SMBIOS_LABELS[field]}>
                        <Input
                          value={smbios[field]}
                          onChange={(e) => {
                            setSmbios((prev) => ({
                              ...prev,
                              [field]: e.target.value,
                            }));
                          }}
                          className={fieldInputClass}
                        />
                      </Field>
                    ))}
                  </FieldGrid>
                </Group>

                {/* Rows of Proxmox's Options that no API token may set. */}
                <Group
                  title={t("hardwarePanel.rootOnlySettings")}
                  summary={t("hardwarePanel.onlyRootCanChangeThese")}
                >
                  <FieldGrid>
                    <RootOnlyField
                      label={t("hardwarePanel.spiceEnhancements")}
                      value={describeSpice(
                        str(original?.["spice_enhancements"] ?? ""),
                      )}
                    />
                    <RootOnlyField
                      label={t("hardwarePanel.amdSev")}
                      value={
                        original?.["amd-sev"] != null
                          ? describeSev(str(original["amd-sev"]))
                          : t("hardwarePanel.defaultDisabled")
                      }
                    />
                    <RootOnlyField
                      label={t("hardwarePanel.intelTdx")}
                      value={
                        original?.["intel-tdx"] != null
                          ? describeTdx(str(original["intel-tdx"]))
                          : t("hardwarePanel.defaultDisabled")
                      }
                    />
                    {original?.["hookscript"] != null && (
                      <RootOnlyField
                        label={t("hardwarePanel.hookscript")}
                        value={str(original["hookscript"])}
                      />
                    )}
                  </FieldGrid>
                </Group>
              </GroupList>
            )}
          </Panel>
        </div>

        <div className="flex min-w-0 flex-[2_1_340px] flex-col gap-4">
          <Panel flush title={t("hardwarePanel.displayAndBoot")}>
            <GroupList>
              <Group title={t("hardwarePanel.display")}>
                {queuedNote(PENDING_GROUP_KEYS.display)}
                <FieldGrid>
                  <Field label={t("hardwarePanel.graphicsCard")}>
                    <select
                      className={fieldSelectClass}
                      value={vgaType}
                      onChange={(e) => {
                        setVgaType(e.target.value);
                      }}
                    >
                      {/* No type set: no vga line, or one with only other options
                          (memory=32, clipboard=vnc). qemu-server picks the type
                          when the VM starts (get_vga_properties,
                          src/PVE/QemuServer.pm): virtio on aarch64; cirrus for
                          ostype w2k, wxp and w2k3 and, on a machine version below
                          2.9, for every guest but Windows Vista/2008 and newer; std
                          otherwise. Not always std, so it is not shown as std:
                          Proxmox's own GUI calls it "Default" too (kvm_vga_drivers,
                          pve-manager www/manager6/Utils.js). */}
                      <option value="">{t("hardwarePanel.default")}</option>
                      <CurrentValueOption
                        value={storedVgaType}
                        known={vgaTypes.map((v) => v.value)}
                      />
                      {vgaTypes.map((v) => (
                        <option key={v.value} value={v.value}>
                          {v.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {/* Proxmox's Display editor: memory and clipboard for any
                      type with a screen, not a serial terminal or none. */}
                  {!/^(serial\d|none)$/.test(vgaType) && (
                    <Field
                      label={t("hardwarePanel.displayMemoryMiB")}
                      note={
                        vgaMemoryInvalid && (
                          <p className="mt-1 text-[12.5px] text-destructive">
                            {t("hardwarePanel.displayMemoryRange")}
                          </p>
                        )
                      }
                    >
                      <Input
                        type="number"
                        min={4}
                        max={512}
                        step={4}
                        value={vgaMemory}
                        onChange={(e) => {
                          setVgaMemory(e.target.value);
                        }}
                        placeholder={t("hardwarePanel.default")}
                        className={fieldInputClass}
                      />
                    </Field>
                  )}
                  {!/^(serial\d|none)$/.test(vgaType) &&
                    (offersFrom(PVE_FEATURES.VGA_CLIPBOARD) ||
                      storedVga.clipboard !== "") && (
                      <Field
                        label={t("hardwarePanel.clipboard")}
                        note={
                          vgaClipboard === "vnc" && (
                            <p className="mt-1 text-[12.5px] leading-snug text-muted-foreground">
                              {t("hardwarePanel.vncClipboardHint")}
                            </p>
                          )
                        }
                      >
                        <select
                          className={fieldSelectClass}
                          value={vgaClipboard}
                          onChange={(e) => {
                            setVgaClipboard(e.target.value);
                          }}
                        >
                          <option value="">{t("hardwarePanel.default")}</option>
                          <option value="vnc">VNC</option>
                        </select>
                      </Field>
                    )}
                  <Field label={t("hardwarePanel.audio")}>
                    <select
                      className={fieldSelectClass}
                      value={audioDevice}
                      onChange={(e) => {
                        setAudioDevice(e.target.value);
                      }}
                    >
                      <CurrentValueOption
                        value={storedSelects.audio}
                        known={audioDevices.map((a) => a.value)}
                      />
                      {audioDevices.map((a) => (
                        <option key={a.value} value={a.value}>
                          {a.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {audioDevice !== "" && (
                    <Field label={t("hardwarePanel.audioDriver")}>
                      <select
                        className={fieldSelectClass}
                        value={audioDriver}
                        onChange={(e) => {
                          setAudioDriver(e.target.value);
                        }}
                      >
                        <option value="spice">SPICE</option>
                        <option value="none">
                          {t("hardwarePanel.audioDriverNone")}
                        </option>
                      </select>
                    </Field>
                  )}
                </FieldGrid>
              </Group>

              <Group title={t("hardwarePanel.firmwareAndChipset")}>
                {queuedNote(PENDING_GROUP_KEYS.firmware)}
                <FieldGrid>
                  <Field label={t("hardwarePanel.bios")}>
                    <select
                      className={fieldSelectClass}
                      value={bios}
                      onChange={(e) => {
                        setBios(e.target.value);
                      }}
                    >
                      <CurrentValueOption
                        value={storedSelects.bios}
                        known={biosOptions.map((o) => o.value)}
                      />
                      {biosOptions.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <Field
                    label={t("hardwarePanel.machine")}
                    note={
                      /* Saved, buildMachine takes it off: Proxmox refuses an
                         Intel vIOMMU beside a type without q35 in it. */
                      dropsIntelViommu(machine, viommu) && (
                        <p className="mt-1.5 text-[12.5px] leading-snug text-amber-700 dark:text-amber-400">
                          {t("hardwarePanel.thisVMSIntelVIOMMU")}
                        </p>
                      )
                    }
                  >
                    <select
                      className={fieldSelectClass}
                      value={machine}
                      onChange={(e) => {
                        setMachine(e.target.value);
                      }}
                    >
                      <CurrentValueOption
                        value={storedSelects.machine}
                        known={machineTypes.map((o) => o.value)}
                      />
                      {machineTypes.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  {/* Proxmox's Machine editor: Intel on q35 only. */}
                  {(offersFrom(PVE_FEATURES.MACHINE_VIOMMU) ||
                    parseMachine(str(original?.["machine"] ?? "")).viommu !==
                      "") && (
                    <Field label={t("hardwarePanel.viommu")}>
                      <select
                        className={fieldSelectClass}
                        value={viommu}
                        onChange={(e) => {
                          setViommu(e.target.value);
                        }}
                      >
                        <option value="">
                          {t("hardwarePanel.viommuNone")}
                        </option>
                        <option
                          value="intel"
                          disabled={
                            !machine.includes("q35") && viommu !== "intel"
                          }
                        >
                          {t("hardwarePanel.viommuIntel")}
                        </option>
                        <option value="virtio">VirtIO</option>
                      </select>
                    </Field>
                  )}
                  <Field
                    label={t("hardwarePanel.scsiController")}
                    className="col-span-full"
                  >
                    <select
                      className={fieldSelectClass}
                      value={scsihw}
                      onChange={(e) => {
                        setScsihw(e.target.value);
                      }}
                    >
                      <CurrentValueOption
                        value={storedSelects.scsihw}
                        known={scsiControllers.map((o) => o.value)}
                      />
                      {scsiControllers.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </Field>
                </FieldGrid>
              </Group>

              <Group
                title={t("hardwarePanel.bootOrder")}
                summary={
                  bootOrder.length === 0
                    ? undefined
                    : t("hardwarePanel.bootTried", {
                        enabled: String(bootEnabled),
                        devices: plural(bootOrder.length, "device"),
                      })
                }
              >
                {queuedNote(PENDING_GROUP_KEYS.boot)}
                {bootOrder.length === 0 && (
                  <p className="text-sm text-muted-foreground">
                    {t("hardwarePanel.noBootableDevices")}
                  </p>
                )}
                {legacyBoot !== null && bootOrder.length > 0 && (
                  <p className="pb-1 text-[12.5px] text-muted-foreground">
                    {original?.["boot"] == null
                      ? t("bootLegacyDefault")
                      : t("bootLegacy", { value: legacyBoot })}
                  </p>
                )}
                <ol className="-mx-1.5 space-y-0.5">
                  {bootOrder.map((entry, idx) => {
                    const info = bootDeviceLabel(entry.device, config);
                    const DeviceIcon =
                      info.type === "net"
                        ? Network
                        : info.type === "cdrom"
                          ? Disc
                          : HardDrive;
                    return (
                      <li
                        key={entry.device}
                        className={cn(
                          "flex items-center gap-2 rounded-md px-1.5 py-1 text-sm",
                          !entry.enabled && "text-muted-foreground",
                        )}
                      >
                        <Checkbox
                          id={`boot-${entry.device}`}
                          disabled={readOnly}
                          checked={entry.enabled}
                          onCheckedChange={(v) => {
                            setBootOrder((prev) =>
                              prev.map((b, i) =>
                                i === idx ? { ...b, enabled: v === true } : b,
                              ),
                            );
                          }}
                        />
                        <DeviceIcon className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                        <span className="min-w-0 flex-1 truncate">
                          {info.label}
                        </span>
                        <span className="shrink-0 text-xs tabular-nums text-muted-foreground">
                          {String(idx + 1)}
                        </span>
                        <IconAction
                          label={t("hardwarePanel.moveLabelEarlierInThe", {
                            label: info.label,
                          })}
                          icon={ArrowUp}
                          className="h-6 w-6"
                          disabled={readOnly || idx === 0}
                          onClick={() => {
                            setBootOrder((prev) => {
                              const next = [...prev];
                              const a = next[idx];
                              const b = next[idx - 1];
                              if (a && b) {
                                next[idx] = b;
                                next[idx - 1] = a;
                              }
                              return next;
                            });
                          }}
                        />
                        <IconAction
                          label={t("hardwarePanel.moveLabelLaterInThe", {
                            label: info.label,
                          })}
                          icon={ArrowDown}
                          className="h-6 w-6"
                          disabled={readOnly || idx === bootOrder.length - 1}
                          onClick={() => {
                            setBootOrder((prev) => {
                              const next = [...prev];
                              const a = next[idx];
                              const b = next[idx + 1];
                              if (a && b) {
                                next[idx] = b;
                                next[idx + 1] = a;
                              }
                              return next;
                            });
                          }}
                        />
                      </li>
                    );
                  })}
                </ol>
              </Group>
            </GroupList>
          </Panel>

          <Panel title={t("hardwarePanel.descriptionAndTags")}>
            <div className="space-y-3">
              {queuedNote(PENDING_GROUP_KEYS.meta)}
              <Field label={t("hardwarePanel.description")}>
                <textarea
                  value={description}
                  onChange={(e) => {
                    setDescription(e.target.value);
                  }}
                  rows={3}
                  className="flex w-full rounded-md border border-input bg-transparent px-2.5 py-1.5 text-sm placeholder:text-muted-foreground focus-visible:outline-hidden focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
                />
              </Field>
              <Field label={t("hardwarePanel.tags")}>
                <Input
                  value={tags}
                  onChange={(e) => {
                    setTags(e.target.value);
                  }}
                  placeholder={t("hardwarePanel.semicolonSeparated")}
                  className={fieldInputClass}
                />
              </Field>
            </div>
          </Panel>
        </div>
      </div>

      {editingDevice !== null &&
        config[editingDevice] != null &&
        (() => {
          const key = editingDevice;
          const stored = str(config[key]);
          const edit = { key, value: deviceValue(key), stored };
          const close = () => {
            setEditingDevice(null);
          };
          if (key === "rng0") {
            return (
              <AddRNGDialog
                edit={edit}
                onAdd={stageDeviceEdit}
                onClose={close}
              />
            );
          }
          if (/^hostpci\d+$/.test(key)) {
            return (
              <AddPCIDialog
                // The machine type staged, as Add device is given it.
                config={{ ...config, machine }}
                edit={edit}
                clusterId={clusterId}
                nodeName={nodeName}
                devices={pciDevices}
                onAdd={stageDeviceEdit}
                onClose={close}
              />
            );
          }
          if (/^virtiofs\d+$/.test(key)) {
            return (
              <AddVirtioFSDialog
                config={config}
                edit={edit}
                onAdd={stageDeviceEdit}
                onClose={close}
              />
            );
          }
          return (
            <AddUSBDialog
              config={config}
              edit={edit}
              clusterId={clusterId}
              nodeName={nodeName}
              devices={usbDevices}
              onAdd={stageDeviceEdit}
              onClose={close}
            />
          );
        })()}

      <AlertDialog
        open={revertAsked !== null}
        onOpenChange={(open) => {
          if (!open) setRevertAsked(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("pendingChange.revertTitle", {
                keys: (revertAsked ?? []).map((c) => c.key).join(", "),
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t("pendingChange.unsavedEditsAreLost")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("hardwarePanel.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (revertAsked) sendRevert(revertAsked);
              }}
            >
              {t("pendingChange.revert")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={certEnrollAsked} onOpenChange={setCertEnrollAsked}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("hardwarePanel.enrollUpdatedCertificatesTitle")}
            </AlertDialogTitle>
            <AlertDialogDescription>
              <Trans
                t={t}
                i18nKey="hardwarePanel.enrollUpdatedCertificatesBody"
                components={{ code: <code className="font-mono" /> }}
              />
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("hardwarePanel.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                stageDeviceEdit(
                  "efidisk0",
                  withCert2023(str(config["efidisk0"])),
                );
              }}
            >
              {t("hardwarePanel.enroll")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Held open while the delete is in flight: Cancel cannot un-send it,
          and closing would hide whether it worked. That also keeps one
          delete in flight at a time, so a second mutate() cannot detach the
          first one's onSuccess. */}
      <AlertDialog
        open={unusedToDelete !== null}
        onOpenChange={(open) => {
          if (!open && !detachDisk.isPending) closeUnusedDelete();
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {unusedToDelete?.key === "vmstate"
                ? t("hardwarePanel.removeVMStateTitle")
                : t("hardwarePanel.deleteUnusedDiskKey", {
                    key: unusedToDelete?.key,
                  })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              <Trans
                t={t}
                i18nKey={
                  unusedToDelete?.key === "vmstate"
                    ? "hardwarePanel.vmStateLost"
                    : "hardwarePanel.thisWillPermanentlyDeleteSpan"
                }
                components={{
                  volume: (
                    <span className="font-mono font-semibold">
                      {unusedToDelete?.volume}
                    </span>
                  ),
                }}
              />
            </AlertDialogDescription>
          </AlertDialogHeader>
          {/* Always shown, not gated on hasChanges: the sentence costs
              nothing when there is nothing to lose, and a warning that is
              always there is simpler than one that depends on a check. */}
          <p className="text-sm text-amber-700 dark:text-amber-400">
            {t("hardwarePanel.deletingReloadsThisVMS")}
          </p>
          {detachDisk.isError && (
            <p className="text-sm text-destructive">
              {detachDisk.error.message}
            </p>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={detachDisk.isPending}>
              {t("hardwarePanel.cancel")}
            </AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              disabled={detachDisk.isPending}
              onClick={(e) => {
                // Stays open until the outcome is known: success closes it,
                // a failure stays on screen.
                e.preventDefault();
                if (!unusedToDelete) return;
                settleDelete(
                  detachDisk.mutateAsync({
                    clusterId,
                    vmId,
                    disk: unusedToDelete.key,
                  }),
                  {
                    action:
                      unusedToDelete.key === "vmstate"
                        ? t("hardwarePanel.removingVMState")
                        : t("hardwarePanel.deletingUnusedDiskKey", {
                            key: unusedToDelete.key,
                          }),
                    onSuccess: () => {
                      // The delete changed the config, so the refetch
                      // re-populates every field and the unsaved edits are
                      // gone, as the dialog said. The staged changes go at
                      // once, as the populate effect drops them when that
                      // refetch lands, so none is sent in between.
                      clearStagedChanges();
                      closeUnusedDelete();
                    },
                    onError: () => undefined, // shown below from the mutation's state
                  },
                );
              }}
            >
              {detachDisk.isPending
                ? t("hardwarePanel.deleting")
                : unusedToDelete?.key === "vmstate"
                  ? t("hardwarePanel.removeVMState")
                  : t("hardwarePanel.deleteDisk")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={cloudInitToRemove !== null}
        onOpenChange={(open) => {
          if (!open) setCloudInitToRemove(null);
        }}
      >
        <AlertDialogContent fallbackFocus={() => cdromList.current}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t("hardwarePanel.removeCloudInitDriveKey", {
                key: cloudInitToRemove?.key,
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              <Trans
                t={t}
                i18nKey="hardwarePanel.whenTheRemovalAppliesOn"
                components={{
                  volume: (
                    <span className="font-mono font-semibold">
                      {cloudInitToRemove?.volume}
                    </span>
                  ),
                }}
              />
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("hardwarePanel.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              onClick={() => {
                if (cloudInitToRemove) handleRemoveCDROM(cloudInitToRemove.key);
              }}
            >
              {t("hardwarePanel.removeDrive")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <SaveBar
        dirty={hasChanges}
        saving={setConfigMutation.isPending}
        disabled={
          !hasChanges ||
          memoryMissing ||
          nicInvalid ||
          limitsInvalid ||
          vgaMemoryInvalid ||
          setConfigMutation.isPending
        }
        onSave={handleSave}
        hideIdle={
          setConfigMutation.isError ||
          setConfigMutation.isSuccess ||
          revertMutation.isError ||
          resizeErrors.length > 0 ||
          resizeMutation.isSuccess
        }
      >
        {revertMutation.isError && (
          <span className="text-destructive">
            {t("pendingChange.revertFailed", {
              message: revertMutation.error.message,
            })}
          </span>
        )}
        {setConfigMutation.isError && (
          <span className="text-destructive">
            {setConfigMutation.error.message}
            {isStaleDigest(setConfigMutation.error.message) && (
              <>
                {` ${t("hardwarePanel.reloadAndSaveAgain")} `}
                <Button
                  variant="outline"
                  size="sm"
                  className="ml-1 h-7 px-2"
                  onClick={reloadConfig}
                >
                  {t("hardwarePanel.reload")}
                </Button>
              </>
            )}
          </span>
        )}
        {setConfigMutation.isSuccess && (
          <span className="text-muted-foreground">
            {isRunning
              ? t("hardwarePanel.savedSomeChangesNeedARestart")
              : t("hardwarePanel.saved")}
          </span>
        )}
        {resizeErrors.map((msg, i) => (
          <span key={i} className="text-destructive">
            {t("hardwarePanel.resizeFailedMsg", { msg })}
          </span>
        ))}
        {resizeMutation.isSuccess && (
          <span className="text-muted-foreground">
            {t("hardwarePanel.diskResizedSuccessfully")}
          </span>
        )}
        {limitsInvalid && (
          <span className="text-destructive">
            {t("hardwarePanel.limitsInvalidSoSave")}
          </span>
        )}
        {/* Said here too: the Memory field may be a screen away from Save. */}
        {memoryMissing && (
          <span className="text-destructive">
            {t("hardwarePanel.memoryIsEmptySoSave")}
          </span>
        )}
        {nicInvalid && (
          <span className="text-destructive">
            {t("hardwarePanel.nicInvalidSoSave")}
          </span>
        )}
        {vgaMemoryInvalid && (
          <span className="text-destructive">
            {t("hardwarePanel.displayMemoryInvalidSoSave")}
          </span>
        )}
      </SaveBar>
    </div>
  );
}
