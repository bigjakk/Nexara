import { useEffect, useMemo, useState, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  CheckField,
  Field,
  FieldGrid,
  FormSection,
  NativeSelect,
  TextArea,
} from "@/components/page/Field";
import { PropertyList, PropertyRow } from "@/components/page/Panel";
import { Wizard, type WizardStep } from "@/components/page/Wizard";
import { cn } from "@/lib/utils";
import {
  useClusterNodes,
  useClusterStorage,
  useNodeBridges,
  useClusterVMs,
  useMachineTypes,
  useCPUModels,
  useCluster,
} from "@/features/clusters/api/cluster-queries";
import {
  useNodeStorageFormats,
  useStorageContent,
} from "@/features/storage/api/storage-queries";
import {
  useClusterVMIDs,
  useSuggestedVMID,
  useCreateVM,
  useResourcePools,
} from "../api/vm-queries";
import { useFileNewGuest } from "../api/folder-queries";
import { usePrefillOnOpen } from "@/hooks/usePrefillOnOpen";
import { useSaveOutcome } from "@/hooks/useSaveOutcome";
import {
  isNodePVEAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_FEATURES,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";
import { usePermissions } from "@/hooks/usePermissions";
import { apiClient, sessionScope } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { NodeResponse, VMFolder, VMResponse } from "@/types/api";
import { TaskProgressBanner } from "./TaskProgressBanner";
import {
  osTypes,
  cpuTypes as fallbackCpuTypes,
  scsiControllers,
  netModels,
  diskFormatFor,
  diskFormatOptions,
  diskFormatSummary,
  diskFormatToSend,
  busTakes,
  cacheModes,
  diskBusTypes,
  osDefaults,
  isWindowsOS,
  vgaTypes,
  tpmVersions,
} from "../lib/vm-config-constants";
import {
  AIO_MODES,
  DRIVE_LIMITS,
  aioNativeNeedsDirectCache,
  buildDriveOptions,
  driveLimitProblem,
  driveLimitProblemText,
  newDriveOptions,
  type DriveLimitProblem,
  type DriveOptions,
} from "../lib/drive-options";
import { filterStorageByContent } from "../lib/storage-filter";
import {
  buildCPU,
  machineVersionLabel,
  pveMachinesNewestFirst,
} from "../lib/vm-config-parsers";
import { CPUFlagsField, type CPUFlagStates } from "./hardware/CPUFlagsField";
import { cloudInitBuses } from "./hardware/AddDeviceMenu";

/**
 * The SCSI controller the wizard starts on: that of the OS it starts on
 * (l26), as Proxmox's OS panel applies the OS defaults when first drawn. The
 * disks' IO thread default follows it.
 */
const INITIAL_SCSIHW = osDefaults["l26"]?.scsihw ?? "virtio-scsi-single";

/** A disk's limit problem, under the field it concerns. */
function limitError(
  problem: DriveLimitProblem | null | undefined,
  key: string,
): string | undefined {
  return problem?.field === key ? driveLimitProblemText(problem) : undefined;
}

interface CreateVMDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  clusterId: string;
  /** The folder whose menu opened the dialog: the new VM is filed into it. */
  folder?: Pick<VMFolder, "id" | "name"> | null;
}

interface DiskEntry {
  id: number;
  bus: "scsi" | "ide" | "sata" | "virtio";
  size: string;
  storage: string;
  format: string;
  options: DriveOptions;
}

type Step =
  | "general"
  | "os"
  | "system"
  | "disks"
  | "cpu"
  | "memory"
  | "network"
  | "cloudinit"
  | "confirm";

const steps: readonly WizardStep<Step>[] = [
  {
    id: "general",
    label: "General",
    hint: "What the VM is called and where it runs.",
  },
  {
    id: "os",
    label: "OS",
    hint: "The guest operating system and the media it installs from.",
  },
  {
    id: "system",
    label: "System",
    hint: "Firmware, machine type and the controller the disks attach to.",
  },
  { id: "disks", label: "Disks", hint: "The drives the VM starts with." },
  { id: "cpu", label: "CPU", hint: "The virtual processors the guest sees." },
  {
    id: "memory",
    label: "Memory",
    hint: "How much RAM the guest gets, and whether it can hand some back.",
  },
  { id: "network", label: "Network", hint: "The VM's first network card." },
  {
    id: "cloudinit",
    label: "Cloud-init",
    hint: "Optional. First-boot settings for images that support cloud-init.",
  },
  {
    id: "confirm",
    label: "Review",
    hint: "Check the settings, then create the VM.",
  },
];

export function CreateVMDialog({
  open,
  onOpenChange,
  clusterId,
  folder = null,
}: CreateVMDialogProps) {
  const { t } = useTranslation("vms");
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const fileNewGuest = useFileNewGuest();
  const { data: nodes } = useClusterNodes(clusterId);
  const { data: storageList, isPending: storagePending } =
    useClusterStorage(clusterId);
  const { data: usedVMIDs } = useClusterVMIDs(clusterId);
  const { data: clusterVMs } = useClusterVMs(clusterId);
  const { data: resourcePools } = useResourcePools(clusterId);
  const createMutation = useCreateVM();
  const settle = useSaveOutcome(open);
  const pollTimerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const safetyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Which look for a created VM is current. A closed dialog, or the next
  // create, ends the last one: its poll and timeout must not act on what the
  // dialog holds now (they wiped a second VM's wizard and went to the first).
  const searchRef = useRef(0);

  const [node, setNode] = useState("");
  // The stores that hold disk images on the chosen node: one only another
  // node has would be refused at create (see filterStorageByContent).
  const imageStorageOptions = useMemo(
    () =>
      filterStorageByContent(storageList, "vm-vol", nodes, node).map(
        (s) => s.storage,
      ),
    [storageList, nodes, node],
  );

  // Each store's type, for the disk formats it takes.
  const storageTypes = useMemo(
    () => new Map((storageList ?? []).map((s) => [s.storage, s.type])),
    [storageList],
  );
  // A TPM state in a format other than raw: the node's, from pve-manager
  // 9.0.13 (qemu-server 9.0.26), as Proxmox's wizard offers it. A node not
  // picked yet, or one whose version is not known, is offered it.
  const nodeVersion = nodes?.find((n) => n.name === node)?.pve_version ?? "";
  const offersTpmFormat =
    !isPVEVersionKnown(nodePVEVersion(nodeVersion)) ||
    isNodePVEAtLeast(nodeVersion, PVE_NODE_FEATURES.TPM_FORMAT);
  // Allow KSM is a token's to set from qemu-server 9.0.30, released as 9.1;
  // an older cluster refuses the whole create. One not known is offered it.
  const { data: cluster } = useCluster(clusterId);
  const pveRelease = cluster?.pve_version ?? "";
  const offersKsm =
    !isPVEVersionKnown(pveRelease) ||
    isPVEAtLeast(pveRelease, PVE_FEATURES.ALLOW_KSM);

  // A disk, EFI disk or TPM state left without a store was not sent at all, so
  // the VM was made without it ("Default" meant nothing to Proxmox). One left
  // unset goes to the first store that holds images, as Proxmox's wizard does.
  // A pick the node does not have falls back too, so a select always shows
  // the store that will be sent.
  const firstImageStore = imageStorageOptions[0] ?? "";
  const storeOf = (picked: string) =>
    imageStorageOptions.includes(picked) ? picked : firstImageStore;
  const noImageStore = !storagePending && imageStorageOptions.length === 0;
  const diskStoreType = (disk: DiskEntry) =>
    storageTypes.get(storeOf(disk.storage));
  // What the node says each store takes for a new disk; until it answers, the
  // store's type decides (the helpers' fallback).
  const { data: nodeStores } = useNodeStorageFormats(
    clusterId,
    node,
    "images",
    node !== "",
  );
  const storeFormats = (store: string) =>
    nodeStores?.find((s) => s.storage === store)?.formats;
  const diskStoreFormats = (disk: DiskEntry) =>
    storeFormats(storeOf(disk.storage));

  /** The format a disk gets: its choice if its store takes it, else raw. */
  function effectiveFormat(disk: DiskEntry): string {
    return diskFormatFor(
      diskStoreType(disk),
      disk.format,
      diskStoreFormats(disk),
    );
  }

  // ISO stores on the chosen node, by row id (content is read through it): an
  // image listed from another node's own store is not there at create.
  const isoStoragePools = useMemo(
    () => filterStorageByContent(storageList, "iso", nodes, node),
    [storageList, nodes, node],
  );

  // Best available node: sort by available resources (total - allocated)
  const bestNode = useMemo(() => {
    if (!nodes || nodes.length === 0) return "";
    if (!clusterVMs) return "";

    // Calculate allocated CPU/mem per node
    const allocated = new Map<string, { cpu: number; mem: number }>();
    for (const vm of clusterVMs) {
      // Find which node this VM belongs to
      const nodeEntry = nodes.find((n: NodeResponse) => n.id === vm.node_id);
      if (!nodeEntry) continue;
      const existing = allocated.get(nodeEntry.name) ?? { cpu: 0, mem: 0 };
      existing.cpu += vm.cpu_count;
      existing.mem += vm.mem_total;
      allocated.set(nodeEntry.name, existing);
    }

    // Score nodes by remaining headroom (weighted: 50% CPU, 50% memory)
    let best = nodes[0];
    let bestScore = -1;
    for (const n of nodes) {
      if (n.status !== "online") continue;
      const alloc = allocated.get(n.name) ?? { cpu: 0, mem: 0 };
      const cpuFree =
        n.cpu_count > 0 ? (n.cpu_count - alloc.cpu) / n.cpu_count : 0;
      const memFree =
        n.mem_total > 0 ? (n.mem_total - alloc.mem) / n.mem_total : 0;
      const score = cpuFree * 0.5 + memFree * 0.5;
      if (score > bestScore) {
        bestScore = score;
        best = n;
      }
    }
    return best?.name ?? "";
  }, [nodes, clusterVMs]);

  const suggestedVMID = useSuggestedVMID(clusterId, open, usedVMIDs);

  // --- State ---
  const [step, setStep] = useState<Step>("general");
  const [upid, setUpid] = useState<string | null>(null);

  // General
  const [vmid, setVmid] = useState("");
  const [name, setName] = useState("");
  const [pool, setPool] = useState("");
  const [tags, setTags] = useState("");
  const [description, setDescription] = useState("");

  // OS
  const [ostype, setOstype] = useState("l26");
  const [isoStorageId, setIsoStorageId] = useState(""); // UUID for API call
  const [isoImage, setIsoImage] = useState("");

  // System
  const [bios, setBios] = useState("seabios");
  // "" is Proxmox's Default machine, which the create leaves to it.
  const [machine, setMachine] = useState("");
  const [scsihw, setScsihw] = useState(INITIAL_SCSIHW);
  const [agentEnabled, setAgentEnabled] = useState(true);
  const [agentFstrim, setAgentFstrim] = useState(true);
  const [efiDisk, setEfiDisk] = useState(false);
  const [efiStorage, setEfiStorage] = useState("");
  const [tpmEnabled, setTpmEnabled] = useState(false);
  const [tpmStorage, setTpmStorage] = useState("");
  const [tpmFormat, setTpmFormat] = useState("");
  // Proxmox's wizard fields beside these, each sent only when set: its
  // Graphic card ("" Default), Pre-Enroll keys (ticked) and TPM Version.
  const [vga, setVga] = useState("");
  const [efiPreEnrolled, setEfiPreEnrolled] = useState(true);
  const [tpmVersion, setTpmVersion] = useState("v2.0");

  // Disks — array of disk entries, on Proxmox's create defaults
  const [disks, setDisks] = useState<DiskEntry[]>(() => [
    {
      id: 1,
      bus: "scsi",
      size: "32",
      storage: "",
      format: "",
      options: newDriveOptions("scsi", scsihw),
    },
  ]);

  /**
   * A disk on `bus` once the SCSI controller is `nextScsihw`: IO thread back
   * on Proxmox's default when either moved, as its editor binds it.
   */
  function rebound(
    disk: DiskEntry,
    bus: DiskEntry["bus"],
    nextScsihw: string,
  ): DiskEntry {
    if (bus === disk.bus && (bus !== "scsi" || nextScsihw === scsihw)) {
      return disk;
    }
    const iothread = newDriveOptions(bus, nextScsihw).iothread;
    return { ...disk, bus, options: { ...disk.options, iothread } };
  }

  function pickScsihw(next: string) {
    setDisks((prev) => prev.map((d) => rebound(d, d.bus, next)));
    setScsihw(next);
  }
  const [nextDiskId, setNextDiskId] = useState(2);
  // What Proxmox refuses in each disk's limits, which holds Next.
  const diskLimitProblems = disks.map((d) =>
    driveLimitProblem(buildDriveOptions(d.options, "", d.bus)),
  );

  // VirtIO drivers ISO (Windows only)
  const [virtioDrivers, setVirtioDrivers] = useState(false);
  const [virtioIsoStorageId, setVirtioIsoStorageId] = useState("");
  const [virtioIsoImage, setVirtioIsoImage] = useState("");

  // CPU
  const [cores, setCores] = useState("2");
  const [sockets, setSockets] = useState("1");
  const [cpuType, setCpuType] = useState("x86-64-v2-AES");
  const [numa, setNuma] = useState(false);
  const [vcpus, setVcpus] = useState("");
  const [cpulimit, setCpulimit] = useState("");
  const [cpuunits, setCpuunits] = useState("");
  const [cpuFlags, setCpuFlags] = useState<CPUFlagStates>({});

  // Memory
  const [memory, setMemory] = useState("2048");
  // Set once the Memory field is typed in: an OS change then leaves it alone.
  const [memoryTouched, setMemoryTouched] = useState(false);
  const [balloonEnabled, setBalloonEnabled] = useState(true);
  const [balloonMin, setBalloonMin] = useState("");
  const [shares, setShares] = useState("");
  const [allowKsm, setAllowKsm] = useState(true);

  // Network
  const [noNetwork, setNoNetwork] = useState(false);
  const [bridge, setBridge] = useState("vmbr0");
  const [netModel, setNetModel] = useState("virtio");
  const [vlan, setVlan] = useState("");
  const [firewall, setFirewall] = useState(true);
  const [rateLimit, setRateLimit] = useState("");
  const [macAddress, setMacAddress] = useState("");
  const [mtu, setMtu] = useState("");
  const [multiqueue, setMultiqueue] = useState("");

  // Start/shutdown order, Proxmox's `startup` (General, advanced)
  const [startOrder, setStartOrder] = useState("");
  const [startUp, setStartUp] = useState("");
  const [startDown, setStartDown] = useState("");

  // Cloud-Init
  // null: ticked once a cloud-init field is filled, as nothing else adds the drive.
  const [ciDriveTick, setCiDriveTick] = useState<boolean | null>(null);
  const [ciStorage, setCiStorage] = useState("");
  const [ciuser, setCiuser] = useState("");
  const [cipassword, setCipassword] = useState("");
  const [sshkeys, setSshkeys] = useState("");
  const [ipconfig0, setIpconfig0] = useState("");
  const [nameserver, setNameserver] = useState("");
  const [searchdomain, setSearchdomain] = useState("");

  // Confirm
  const [startAfter, setStartAfter] = useState(false);
  // The server holds a create's start to what the power route needs (execute
  // on the kind), so the tick is offered only to a holder, as RestoreDialog's.
  const { canExecute } = usePermissions();
  const canStart = canExecute("vm");
  const [onboot, setOnboot] = useState(false);

  // A pick the chosen node does not have counts as none, and its image with it.
  // Content is read through the picked row.
  const isoStore = isoStoragePools.some((p) => p.id === isoStorageId)
    ? isoStorageId
    : "";
  const isoPicked = isoStore ? isoImage : "";
  const virtioStore = isoStoragePools.some((p) => p.id === virtioIsoStorageId)
    ? virtioIsoStorageId
    : "";
  const virtioPicked = virtioStore ? virtioIsoImage : "";
  const ciFilled = [
    ciuser,
    cipassword,
    sshkeys,
    ipconfig0,
    nameserver,
    searchdomain,
  ].some((v) => v !== "");
  const ciSlotFree = cloudInitSlot() !== "" && firstImageStore !== "";
  const ciDrive = (ciDriveTick ?? ciFilled) && ciSlotFree;
  const { data: isoContent } = useStorageContent(clusterId, isoStore);
  const isoList = useMemo(
    () =>
      isoContent ? isoContent.filter((item) => item.content === "iso") : [],
    [isoContent],
  );

  // Fetch VirtIO drivers ISO content
  const { data: virtioIsoContent } = useStorageContent(clusterId, virtioStore);
  const virtioIsoList = useMemo(
    () =>
      virtioIsoContent
        ? virtioIsoContent.filter((item) => item.content === "iso")
        : [],
    [virtioIsoContent],
  );

  // Fetch network bridges for the selected node
  const { data: bridges } = useNodeBridges(clusterId, node);

  // Fetch CPU models for the selected node
  const { data: rawCpuModels } = useCPUModels(clusterId, node);
  const cpuTypeOptions = useMemo(() => {
    if (!rawCpuModels || rawCpuModels.length === 0) {
      return fallbackCpuTypes.map((t) => t);
    }
    // Sort: custom first, then by name
    return [...rawCpuModels]
      .sort((a, b) => {
        if (a.custom !== b.custom) return a.custom ? -1 : 1;
        return a.name.localeCompare(b.name);
      })
      .map((m) => m.name);
  }, [rawCpuModels]);

  // Fetch machine types for the selected node
  const { data: rawMachineTypes } = useMachineTypes(clusterId, node);
  // Proxmox's wizard offers its Default (i440fx) and q35, neither pinned to a
  // version (qemu/SystemEdit.js, form/QemuMachineSelector.js); a version is
  // sent only when one is picked. "" is the Default, which sends nothing.
  const machineOptions = useMemo(() => {
    const result = [
      { value: "", label: "Default (i440fx)" },
      { value: "q35", label: "q35" },
    ];
    // The +pve variants newest first, each named by its version, as
    // Proxmox's Machine editor lists them.
    for (const mt of pveMachinesNewestFirst(rawMachineTypes ?? [])) {
      result.push({ value: mt.id, label: machineVersionLabel(mt) });
    }
    return result;
  }, [rawMachineTypes]);

  usePrefillOnOpen(open, suggestedVMID?.toString(), vmid, setVmid);
  // Initialize the node on open — use best available node
  useEffect(() => {
    if (open && node === "" && bestNode) {
      setNode(bestNode);
    }
  }, [open, bestNode, node]);

  // When bridges load, default to first active bridge
  useEffect(() => {
    if (bridges && bridges.length > 0 && bridge === "vmbr0") {
      const activeBridge = bridges.find((b) => b.active);
      if (activeBridge) {
        setBridge(activeBridge.iface);
      }
    }
  }, [bridges, bridge]);

  // Apply OS-type defaults when ostype changes
  function applyOSDefaults(newOstype: string) {
    const defaults = osDefaults[newOstype] ?? osDefaults["other"];
    if (!defaults) return;

    // Disk bus — update first disk only — and the SCSI controller, which the
    // disks' IO thread default follows. Proxmox's empty one (w2k, wxp) is its
    // default, lsi ($confdesc scsihw): sent, as the API sends virtio-scsi-pci
    // for none.
    const nextScsihw = defaults.scsihw || "lsi";
    setDisks((prev) =>
      prev.map((d, i) =>
        rebound(d, i === 0 ? defaults.diskBus : d.bus, nextScsihw),
      ),
    );

    // Network model
    setNetModel(defaults.netModel);

    // SCSI controller
    setScsihw(nextScsihw);

    // BIOS
    setBios(defaults.bios);

    // Machine: q35 for Windows 11, which qemu-server pins to the node's
    // newest version on create (check_and_pin_machine_string), else the
    // Default, as Proxmox's wizard (qemu/OSDefaults.js).
    setMachine(defaults.machineBase === "q35" ? "q35" : "");

    // Memory: the wizard's 4096 MiB for Windows 11, else 2048
    // (qemu/MemoryEdit.js setMemory).
    if (!memoryTouched) setMemory(newOstype === "win11" ? "4096" : "2048");

    // EFI disk
    setEfiDisk(defaults.efiDisk);

    // TPM
    setTpmEnabled(defaults.tpm);

    // VirtIO drivers — reset when switching away from Windows
    if (!isWindowsOS(newOstype)) {
      setVirtioDrivers(false);
      setVirtioIsoStorageId("");
      setVirtioIsoImage("");
    }
  }

  /** Ends the current look for a created VM. */
  function stopSearch() {
    searchRef.current += 1;
    if (pollTimerRef.current) clearInterval(pollTimerRef.current);
    pollTimerRef.current = null;
    if (safetyTimerRef.current) clearTimeout(safetyTimerRef.current);
    safetyTimerRef.current = null;
  }

  // Cleanup poll timer on unmount
  useEffect(() => {
    return () => {
      if (pollTimerRef.current) clearInterval(pollTimerRef.current);
      if (safetyTimerRef.current) clearTimeout(safetyTimerRef.current);
    };
  }, []);

  const isDuplicate = usedVMIDs ? usedVMIDs.has(Number(vmid)) : false;
  const totalCores = Math.max(1, Number(cores) * Number(sockets));
  // Proxmox takes shares only with ballooning down to below the memory.
  const sharesApply =
    balloonEnabled &&
    balloonMin !== "" &&
    Number(balloonMin) !== Number(memory);
  const stepIdx = steps.findIndex((s) => s.id === step);
  const isWindows = isWindowsOS(ostype);

  // Disk management helpers
  function addDisk() {
    setDisks((prev) => {
      // With none left, the bus the OS defaults (or the VirtIO ISO) give a
      // first disk: a Windows guest without VirtIO drivers sees no SCSI disk.
      const bus =
        prev[0]?.bus ??
        (virtioDrivers
          ? "scsi"
          : ((osDefaults[ostype] ?? osDefaults["other"])?.diskBus ?? "scsi"));
      return [
        ...prev,
        {
          id: nextDiskId,
          bus,
          size: "32",
          storage: prev[0]?.storage ?? "",
          format: "",
          options: newDriveOptions(bus, scsihw),
        },
      ];
    });
    setNextDiskId((n) => n + 1);
  }

  function removeDisk(id: number) {
    setDisks((prev) => prev.filter((d) => d.id !== id));
  }

  function updateDisk(id: number, changes: Partial<DiskEntry>) {
    setDisks((prev) =>
      prev.map((d) => (d.id === id ? { ...d, ...changes } : d)),
    );
  }

  function updateOptions(disk: DiskEntry, changes: Partial<DriveOptions>) {
    updateDisk(disk.id, { options: { ...disk.options, ...changes } });
  }

  // Build disk string for Proxmox
  function buildDiskString(disk: DiskEntry): string {
    const store = storeOf(disk.storage);
    if (!store || !disk.size) return "";
    let volume = `${store}:${disk.size}`;
    const format = diskFormatToSend(
      diskStoreType(disk),
      disk.format,
      diskStoreFormats(disk),
    );
    if (format) volume += `,format=${format}`;
    return buildDriveOptions(disk.options, volume, disk.bus);
  }

  // Assign device names (e.g. scsi0, scsi1, ide0) — skipping IDE slots used by ISOs
  function assignDiskDeviceNames(): { name: string; disk: DiskEntry }[] {
    const counters: Record<string, number> = {
      scsi: 0,
      ide: 0,
      sata: 0,
      virtio: 0,
    };
    const result: { name: string; disk: DiskEntry }[] = [];
    for (const disk of disks) {
      let idx = counters[disk.bus] ?? 0;
      // Skip IDE slots reserved for ISOs
      if (disk.bus === "ide") {
        while (idx === 2 || (idx === 3 && virtioDrivers)) {
          idx++;
        }
      }
      result.push({ name: `${disk.bus}${String(idx)}`, disk });
      counters[disk.bus] = idx + 1;
    }
    return result;
  }

  // The cloud-init drive's slot: the first of the Hardware tab's buses the
  // wizard leaves free ("" when none is).
  function cloudInitSlot(): string {
    const taken = new Set(assignDiskDeviceNames().map((d) => d.name));
    if (isoPicked) taken.add("ide2");
    if (virtioDrivers && virtioPicked) taken.add("ide3");
    return cloudInitBuses.find((b) => !taken.has(b.value))?.value ?? "";
  }

  function buildNet0(): string {
    const parts: string[] = [];
    if (macAddress) {
      parts.push(`${netModel}=${macAddress}`);
    } else {
      parts.push(netModel);
    }
    parts.push(`bridge=${bridge}`);
    if (firewall) parts.push("firewall=1");
    if (vlan) parts.push(`tag=${vlan}`);
    if (rateLimit) parts.push(`rate=${rateLimit}`);
    if (mtu) parts.push(`mtu=${mtu}`);
    if (multiqueue) parts.push(`queues=${multiqueue}`);
    return parts.join(",");
  }

  function buildAgent(): string {
    if (!agentEnabled) return "";
    const parts = ["enabled=1"];
    if (agentFstrim) parts.push("fstrim_cloned_disks=1");
    return parts.join(",");
  }

  function buildEfiDisk0(): string {
    const store = storeOf(efiStorage);
    if (!efiDisk || !store) return "";
    const format = diskFormatToSend(
      storageTypes.get(store),
      "",
      storeFormats(store),
    );
    const formatPart = format ? `,format=${format}` : "";
    const keys = efiPreEnrolled ? ",pre-enrolled-keys=1" : "";
    return `${store}:1${formatPart},efitype=4m${keys}`;
  }

  function buildTpmState0(): string {
    const store = storeOf(tpmStorage);
    if (!tpmEnabled || !store) return "";
    const format = offersTpmFormat
      ? diskFormatToSend(
          storageTypes.get(store),
          tpmFormat,
          storeFormats(store),
        )
      : undefined;
    return `${store}:1${format ? `,format=${format}` : ""},version=${tpmVersion}`;
  }

  function handleSubmit() {
    // Assign device names and build disk strings
    const diskAssignments = assignDiskDeviceNames();
    const extra: Record<string, string> = {};

    // Put first disk in the primary scsi0 field if it's scsi, otherwise in extra
    let primaryDiskField: string | undefined;
    for (const { name: devName, disk } of diskAssignments) {
      const diskStr = buildDiskString(disk);
      if (!diskStr) continue;
      if (devName === "scsi0") {
        primaryDiskField = diskStr;
      } else {
        extra[devName] = diskStr;
      }
    }

    // OS ISO on ide2
    const ide2 = isoPicked ? `${isoPicked},media=cdrom` : "";

    // VirtIO drivers ISO on ide3
    if (virtioDrivers && virtioPicked) {
      extra["ide3"] = `${virtioPicked},media=cdrom`;
    }

    // Build boot order from disk device names
    const bootDevices: string[] = [];
    if (diskAssignments.length > 0 && diskAssignments[0]) {
      bootDevices.push(diskAssignments[0].name);
    }
    bootDevices.push("ide2");
    if (!noNetwork) bootDevices.push("net0");
    const bootOrder = `order=${bootDevices.join(";")}`;

    // Proxmox's other wizard fields, sent only when set: a CPU limit of 0
    // and 100 CPU units are its defaults (delete_if_default, ProcessorEdit.js),
    // shares count only beside a minimum below the memory (MemoryEdit.js),
    // and a serial terminal for display needs its port (SystemEdit.js).
    if (vcpus) extra["vcpus"] = vcpus;
    if (cpulimit && Number(cpulimit) !== 0) extra["cpulimit"] = cpulimit;
    if (cpuunits && cpuunits !== "100") extra["cpuunits"] = cpuunits;
    if (sharesApply && shares) extra["shares"] = shares;
    if (offersKsm && !allowKsm) extra["allow-ksm"] = "0";
    if (/^serial\d$/.test(vga)) extra[vga] = "socket";
    // Start/shutdown order: only the parts given.
    const startup = [
      startOrder ? `order=${startOrder}` : "",
      startUp ? `up=${startUp}` : "",
      startDown ? `down=${startDown}` : "",
    ].filter((part) => part !== "");
    if (startup.length > 0) extra["startup"] = startup.join(",");
    // The cloud-init drive, as the Hardware tab adds it.
    const ciSlot = cloudInitSlot();
    if (ciDrive && ciSlot !== "") {
      extra[ciSlot] = `${storeOf(ciStorage)}:cloudinit`;
    }

    const body: import("../types/vm").CreateVMRequest = {
      vmid: Number(vmid),
      name,
      node,
      cores: Number(cores),
      sockets: Number(sockets),
      memory: Number(memory),
      ostype,
      boot: bootOrder,
      start: startAfter && canStart,
    };
    if (primaryDiskField) body.scsi0 = primaryDiskField;
    if (ide2) body.ide2 = ide2;
    if (!noNetwork) body.net0 = buildNet0();
    if (Object.keys(extra).length > 0) body.extra = extra;

    // System
    if (bios !== "seabios") body.bios = bios;
    if (machine) body.machine = machine;
    body.scsihw = scsihw;
    if (vga) body.vga = vga;
    const efi = buildEfiDisk0();
    if (efi) body.efidisk0 = efi;
    const tpm = buildTpmState0();
    if (tpm) body.tpmstate0 = tpm;
    const ag = buildAgent();
    if (ag) body.agent = ag;
    // CPU
    if (cpuType !== "kvm64" || Object.keys(cpuFlags).length > 0) {
      body.cpu = buildCPU({
        model: cpuType,
        flags: cpuFlags,
        extra: new Map(),
      });
    }
    if (numa) body.numa = true;
    // Memory
    if (!balloonEnabled) {
      body.balloon = 0;
    } else if (balloonMin) {
      body.balloon = Number(balloonMin);
    }
    // Boot / Options
    if (onboot) body.onboot = true;
    body.hotplug = "network,disk,usb";
    // Cloud-Init
    if (ciuser) body.ciuser = ciuser;
    if (cipassword) body.cipassword = cipassword;
    // Proxmox takes this field urlencoded, as its own GUI sends it.
    if (sshkeys) body.sshkeys = encodeURIComponent(sshkeys);
    if (ipconfig0) body.ipconfig0 = ipconfig0;
    if (nameserver) body.nameserver = nameserver;
    if (searchdomain) body.searchdomain = searchdomain;
    // Meta
    if (description) body.description = description;
    if (tags) body.tags = tags;
    if (pool) body.pool = pool;

    // From a folder's menu, the VM is filed once its task has made it,
    // open or closed as the dialog is by then.
    const file = (data: { upid: string }) => {
      if (folder) fileNewGuest(clusterId, data.upid, Number(vmid), folder);
    };
    settle(createMutation.mutateAsync({ clusterId, body }), {
      action: `Creating VM ${name || vmid}`,
      onSuccess: (data) => {
        setUpid(data.upid);
        file(data);
      },
      onLateSuccess: file,
      onError: () => undefined, // shown below from the mutation's state
    });
  }

  function handleClose() {
    stopSearch();
    setStep("general");
    setUpid(null);
    setVmid("");
    setName("");
    setNode("");
    setPool("");
    setTags("");
    setDescription("");
    setOstype("l26");
    setIsoStorageId("");
    setIsoImage("");
    setBios("seabios");
    setMachine("");
    setScsihw(INITIAL_SCSIHW);
    setAgentEnabled(true);
    setAgentFstrim(true);
    setEfiDisk(false);
    setEfiStorage("");
    setTpmEnabled(false);
    setTpmStorage("");
    setTpmFormat("qcow2");
    setVga("");
    setEfiPreEnrolled(true);
    setTpmVersion("v2.0");
    setDisks([
      {
        id: 1,
        bus: "scsi",
        size: "32",
        storage: "",
        format: "",
        options: newDriveOptions("scsi", INITIAL_SCSIHW),
      },
    ]);
    setNextDiskId(2);
    setVirtioDrivers(false);
    setVirtioIsoStorageId("");
    setVirtioIsoImage("");
    setCores("2");
    setSockets("1");
    setCpuType("x86-64-v2-AES");
    setNuma(false);
    setVcpus("");
    setCpulimit("");
    setCpuunits("");
    setCpuFlags({});
    setStartOrder("");
    setStartUp("");
    setStartDown("");
    setCiDriveTick(null);
    setCiStorage("");
    setMemory("2048");
    setMemoryTouched(false);
    setBalloonEnabled(true);
    setBalloonMin("");
    setShares("");
    setAllowKsm(true);
    setNoNetwork(false);
    setBridge("vmbr0");
    setNetModel("virtio");
    setVlan("");
    setFirewall(true);
    setRateLimit("");
    setMacAddress("");
    setMtu("");
    setMultiqueue("");
    setCiuser("");
    setCipassword("");
    setSshkeys("");
    setIpconfig0("");
    setNameserver("");
    setSearchdomain("");
    setStartAfter(false);
    setOnboot(false);
    createMutation.reset();
    onOpenChange(false);
  }

  /**
   * Whether a step's fields are complete. Next, the step list and Create hold
   * at the first one that is not, so no disk the dialog shows is left out.
   */
  function stepComplete(id: Step): boolean {
    switch (id) {
      case "general":
        return Number(vmid) > 0 && node !== "";
      case "system":
        return (
          (!efiDisk || storeOf(efiStorage) !== "") &&
          (!tpmEnabled || storeOf(tpmStorage) !== "")
        );
      case "disks":
        return (
          disks.every((d) => storeOf(d.storage) !== "" && Number(d.size) > 0) &&
          diskLimitProblems.every((p) => p === null)
        );
      case "cpu":
        return Number(cores) > 0;
      case "memory":
        return Number(memory) > 0;
      default:
        return true;
    }
  }
  const canProceed = stepComplete(step);
  const firstIncomplete = steps.findIndex((s) => !stepComplete(s.id));
  const canGoTo = (id: Step) =>
    firstIncomplete < 0 ||
    steps.findIndex((s) => s.id === id) <= firstIncomplete;

  const diskDevices = assignDiskDeviceNames();
  const osLabel = osTypes.find((o) => o.value === ostype)?.label ?? ostype;
  const machineLabel =
    machineOptions.find((mt) => mt.value === machine)?.label ?? machine;
  /** The Review step's way back to the step a group of settings came from. */
  const editStep = (target: Step) => (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      className="h-6 px-2 text-primary hover:text-primary"
      aria-label={`Edit ${steps.find((s) => s.id === target)?.label ?? target}`}
      onClick={() => {
        setStep(target);
      }}
    >
      Edit
    </Button>
  );

  return (
    <Dialog open={open} onOpenChange={handleClose}>
      <DialogContent
        className={cn(
          "flex max-h-[85vh] flex-col gap-0 overflow-hidden p-0",
          upid ? "max-w-lg" : "h-[640px] max-w-3xl",
        )}
      >
        <DialogHeader className="border-b px-5 py-4 pr-12 sm:px-6">
          <DialogTitle>Create virtual machine</DialogTitle>
          {/* What is being built so far, so the header reads as its identity. */}
          <DialogDescription>
            VM {vmid || "—"}
            {name ? `, ${name}` : ""}
            {node ? `, on ${node}` : ""}
            {folder ? `, in ${folder.name}` : ""}
          </DialogDescription>
        </DialogHeader>

        {upid ? (
          <div className="px-5 py-5 sm:px-6">
            <TaskProgressBanner
              clusterId={clusterId}
              upid={upid}
              onComplete={(success) => {
                stopSearch();
                // A failed create stays open on the banner, which says why;
                // there is no VM to look for.
                if (!success) return;
                // After task completes, poll for the new VM record and navigate to it
                const search = searchRef.current;
                const createdVmid = Number(vmid);
                // The session that created it. A look at the list that is already
                // out when it ends is answered all the same, and what it finds is
                // that session's VM: navigating then goes through whoever is signed
                // in next, and a protected route carries the page as returnTo.
                const ended = sessionScope();
                const pollForVM = () => {
                  void queryClient
                    .invalidateQueries({
                      queryKey: ["clusters", clusterId, "vms"],
                    })
                    .then(() =>
                      apiClient.list<VMResponse>(
                        apiPath`/api/v1/clusters/${clusterId}/vms`,
                      ),
                    )
                    .then((vms) => {
                      if (ended() || search !== searchRef.current) return;
                      const found = vms.find((v) => v.vmid === createdVmid);
                      if (found) {
                        // Reset as well as close: the dialog is mounted once,
                        // in AppShell, and kept the task, so the next Create
                        // VM opened on it and went to this VM again.
                        handleClose();
                        void navigate(`/inventory/vm/${clusterId}/${found.id}`);
                      }
                    })
                    .catch(() => {
                      // ignore, will retry
                    });
                };
                // First attempt immediately, then poll every 3s
                pollForVM();
                pollTimerRef.current = setInterval(pollForVM, 3000);
                // Safety: stop polling after 30s and just close
                safetyTimerRef.current = setTimeout(() => {
                  if (search === searchRef.current) handleClose();
                }, 30000);
              }}
              description={`Create VM ${name || vmid}`}
            />
          </div>
        ) : (
          <Wizard
            steps={steps}
            current={step}
            onStepChange={setStep}
            canGoTo={canGoTo}
            notice={
              createMutation.isError ? (
                <p className="text-sm text-destructive">
                  {createMutation.error.message}
                </p>
              ) : (
                noImageStore &&
                (step === "system" ||
                  step === "disks" ||
                  step === "confirm") && (
                  <p className="text-sm text-muted-foreground">
                    No storage for disk images is available on{" "}
                    {node || "this cluster"}, so the VM can only be made without
                    a disk, an EFI disk or a TPM state.
                  </p>
                )
              )
            }
            footer={
              <>
                <Button
                  type="button"
                  variant="ghost"
                  className="mr-auto"
                  onClick={handleClose}
                >
                  Cancel
                </Button>
                {stepIdx > 0 && (
                  <Button
                    type="button"
                    variant="outline"
                    onClick={() => {
                      const prev = steps[stepIdx - 1];
                      if (prev) setStep(prev.id);
                    }}
                  >
                    Back
                  </Button>
                )}
                {step !== "confirm" ? (
                  <Button
                    type="button"
                    disabled={!canProceed}
                    onClick={() => {
                      const next = steps[stepIdx + 1];
                      if (next) setStep(next.id);
                    }}
                  >
                    Next
                  </Button>
                ) : (
                  <Button
                    type="button"
                    disabled={createMutation.isPending || firstIncomplete >= 0}
                    onClick={handleSubmit}
                  >
                    {createMutation.isPending ? "Creating..." : "Create VM"}
                  </Button>
                )}
              </>
            }
          >
            {/* === GENERAL === */}
            {step === "general" && (
              <FieldGrid>
                <Field
                  label="VMID"
                  htmlFor="vm-vmid"
                  warning={isDuplicate && "VMID may already be in use"}
                >
                  <Input
                    id="vm-vmid"
                    type="number"
                    min={1}
                    value={vmid}
                    onChange={(e) => {
                      setVmid(e.target.value);
                    }}
                  />
                </Field>
                <Field label="Name" htmlFor="vm-name">
                  <Input
                    id="vm-name"
                    value={name}
                    onChange={(e) => {
                      setName(e.target.value);
                    }}
                    placeholder="my-vm"
                  />
                </Field>
                <Field label="Node" htmlFor="vm-node">
                  <NativeSelect
                    id="vm-node"
                    value={node}
                    onChange={(e) => {
                      setNode(e.target.value);
                      setBridge("vmbr0"); // reset bridge when node changes
                    }}
                  >
                    <option value="">Select node</option>
                    {nodes?.map((n) => (
                      <option key={n.id} value={n.name}>
                        {n.name}
                        {n.name === bestNode ? " (best available)" : ""}
                        {n.status !== "online" ? " [offline]" : ""}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="Resource pool" htmlFor="vm-pool">
                  <NativeSelect
                    id="vm-pool"
                    value={pool}
                    onChange={(e) => {
                      setPool(e.target.value);
                    }}
                  >
                    <option value="">None</option>
                    {resourcePools?.map((p) => (
                      <option key={p.poolid} value={p.poolid}>
                        {p.poolid}
                        {p.comment ? ` — ${p.comment}` : ""}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                <Field
                  label="Tags"
                  htmlFor="vm-tags"
                  hint="Separated by semicolons."
                  className="sm:col-span-2"
                >
                  <Input
                    id="vm-tags"
                    value={tags}
                    onChange={(e) => {
                      setTags(e.target.value);
                    }}
                    placeholder="tag1;tag2;tag3"
                  />
                </Field>
                <Field
                  label="Description"
                  htmlFor="vm-description"
                  className="sm:col-span-2"
                >
                  <TextArea
                    id="vm-description"
                    value={description}
                    onChange={(e) => {
                      setDescription(e.target.value);
                    }}
                    placeholder="Optional description"
                    rows={2}
                  />
                </Field>
                <details className="group sm:col-span-2">
                  <summary className="cursor-pointer text-[13px] font-medium text-muted-foreground hover:text-foreground">
                    Advanced
                  </summary>
                  <FieldGrid className="mt-3">
                    <Field
                      label="Start/shutdown order"
                      htmlFor="vm-start-order"
                      hint="Lower starts first. Setting it needs Sys.Modify on /."
                    >
                      <Input
                        id="vm-start-order"
                        type="text"
                        inputMode="numeric"
                        value={startOrder}
                        onChange={(e) => {
                          setStartOrder(e.target.value.replace(/\D/g, ""));
                        }}
                        placeholder="any"
                      />
                    </Field>
                    <Field label="Startup delay (s)" htmlFor="vm-start-up">
                      <Input
                        id="vm-start-up"
                        type="text"
                        inputMode="numeric"
                        value={startUp}
                        onChange={(e) => {
                          setStartUp(e.target.value.replace(/\D/g, ""));
                        }}
                        placeholder="default"
                      />
                    </Field>
                    <Field label="Shutdown timeout (s)" htmlFor="vm-start-down">
                      <Input
                        id="vm-start-down"
                        type="text"
                        inputMode="numeric"
                        value={startDown}
                        onChange={(e) => {
                          setStartDown(e.target.value.replace(/\D/g, ""));
                        }}
                        placeholder="default"
                      />
                    </Field>
                  </FieldGrid>
                </details>
              </FieldGrid>
            )}

            {/* === OS === */}
            {step === "os" && (
              <FieldGrid>
                <Field
                  label="OS type"
                  htmlFor="vm-ostype"
                  hint="Sets the defaults for the disk bus, network card and firmware on the steps that follow."
                  className="sm:col-span-2"
                >
                  <NativeSelect
                    id="vm-ostype"
                    value={ostype}
                    onChange={(e) => {
                      const newOstype = e.target.value;
                      setOstype(newOstype);
                      applyOSDefaults(newOstype);
                    }}
                  >
                    {osTypes.map((o) => (
                      <option key={o.value} value={o.value}>
                        {o.label}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="ISO storage" htmlFor="vm-iso-storage">
                  <NativeSelect
                    id="vm-iso-storage"
                    value={isoStore}
                    onChange={(e) => {
                      const selectedId = e.target.value;
                      setIsoStorageId(selectedId);
                      setIsoImage("");
                    }}
                  >
                    <option value="">Do not use any media</option>
                    {isoStoragePools.map((p) => (
                      <option key={p.id} value={p.id}>
                        {p.storage}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="ISO image" htmlFor="vm-iso-image">
                  <NativeSelect
                    id="vm-iso-image"
                    value={isoPicked}
                    onChange={(e) => {
                      setIsoImage(e.target.value);
                    }}
                    disabled={!isoStore}
                  >
                    <option value="">
                      {isoStore
                        ? isoList.length === 0
                          ? "No ISOs found"
                          : "Select ISO"
                        : "Select storage first"}
                    </option>
                    {isoList.map((iso) => (
                      <option key={iso.volid} value={iso.volid}>
                        {iso.volid.split("/").pop()}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                {/* VirtIO Drivers ISO — shown for Windows OS types */}
                {isWindows && (
                  <FormSection title="VirtIO drivers" className="sm:col-span-2">
                    <CheckField
                      id="virtio-drivers"
                      label="Add a second drive with the VirtIO drivers ISO"
                      hint="Also sets the disk bus to SCSI and the network card to VirtIO, which perform best on Windows."
                      checked={virtioDrivers}
                      onCheckedChange={(checked) => {
                        setVirtioDrivers(checked);
                        if (checked) {
                          // VirtIO drivers: recommend scsi bus + virtio NIC
                          setDisks((prev) => {
                            const first = prev[0];
                            if (!first) return prev;
                            return [
                              { ...first, bus: "scsi" as const },
                              ...prev.slice(1),
                            ];
                          });
                          setNetModel("virtio");
                        } else {
                          // Restore OS defaults for bus and NIC
                          const defaults =
                            osDefaults[ostype] ?? osDefaults["other"];
                          if (defaults) {
                            setDisks((prev) => {
                              const first = prev[0];
                              if (!first) return prev;
                              return [
                                { ...first, bus: defaults.diskBus },
                                ...prev.slice(1),
                              ];
                            });
                            setNetModel(defaults.netModel);
                          }
                          setVirtioIsoStorageId("");
                          setVirtioIsoImage("");
                        }
                      }}
                    />
                    {virtioDrivers && (
                      <FieldGrid>
                        <Field
                          label="VirtIO ISO storage"
                          htmlFor="vm-virtio-storage"
                        >
                          <NativeSelect
                            id="vm-virtio-storage"
                            value={virtioStore}
                            onChange={(e) => {
                              setVirtioIsoStorageId(e.target.value);
                              setVirtioIsoImage("");
                            }}
                          >
                            <option value="">Select storage</option>
                            {isoStoragePools.map((p) => (
                              <option key={p.id} value={p.id}>
                                {p.storage}
                              </option>
                            ))}
                          </NativeSelect>
                        </Field>
                        <Field
                          label="VirtIO drivers ISO"
                          htmlFor="vm-virtio-image"
                        >
                          <NativeSelect
                            id="vm-virtio-image"
                            value={virtioPicked}
                            onChange={(e) => {
                              setVirtioIsoImage(e.target.value);
                            }}
                            disabled={!virtioStore}
                          >
                            <option value="">
                              {virtioStore
                                ? virtioIsoList.length === 0
                                  ? "No ISOs found"
                                  : "Select VirtIO ISO"
                                : "Select storage first"}
                            </option>
                            {virtioIsoList.map((iso) => (
                              <option key={iso.volid} value={iso.volid}>
                                {iso.volid.split("/").pop()}
                              </option>
                            ))}
                          </NativeSelect>
                        </Field>
                      </FieldGrid>
                    )}
                  </FormSection>
                )}
              </FieldGrid>
            )}

            {/* === SYSTEM === */}
            {step === "system" && (
              <div className="space-y-4">
                <FieldGrid>
                  <Field label="BIOS" htmlFor="vm-bios">
                    <NativeSelect
                      id="vm-bios"
                      value={bios}
                      onChange={(e) => {
                        setBios(e.target.value);
                        // The machine stays as it is, as in Proxmox's wizard.
                        setEfiDisk(e.target.value === "ovmf");
                      }}
                    >
                      <option value="seabios">SeaBIOS (default)</option>
                      <option value="ovmf">OVMF (UEFI)</option>
                    </NativeSelect>
                  </Field>
                  <Field label="Machine type" htmlFor="vm-machine">
                    <NativeSelect
                      id="vm-machine"
                      value={machine}
                      onChange={(e) => {
                        setMachine(e.target.value);
                      }}
                    >
                      {machineOptions.map((mt) => (
                        <option key={mt.value} value={mt.value}>
                          {mt.label}
                        </option>
                      ))}
                    </NativeSelect>
                  </Field>
                  <Field label="SCSI controller" htmlFor="vm-scsihw">
                    <NativeSelect
                      id="vm-scsihw"
                      value={scsihw}
                      onChange={(e) => {
                        pickScsihw(e.target.value);
                      }}
                    >
                      {scsiControllers.map((sc) => (
                        <option key={sc.value} value={sc.value}>
                          {sc.label}
                        </option>
                      ))}
                    </NativeSelect>
                  </Field>
                  <Field label="Graphic card" htmlFor="vm-vga">
                    <NativeSelect
                      id="vm-vga"
                      value={vga}
                      onChange={(e) => {
                        setVga(e.target.value);
                      }}
                    >
                      <option value="">Default</option>
                      {vgaTypes.map((v) => (
                        <option key={v.value} value={v.value}>
                          {v.label}
                        </option>
                      ))}
                    </NativeSelect>
                  </Field>
                  {efiDisk && (
                    <Field
                      label="EFI disk storage"
                      htmlFor="vm-efi-storage"
                      hint="UEFI keeps its settings on a small disk of its own."
                    >
                      <NativeSelect
                        id="vm-efi-storage"
                        value={storeOf(efiStorage)}
                        onChange={(e) => {
                          setEfiStorage(e.target.value);
                        }}
                      >
                        <option value="" disabled>
                          Select storage
                        </option>
                        {imageStorageOptions.map((s) => (
                          <option key={s} value={s}>
                            {s}
                          </option>
                        ))}
                      </NativeSelect>
                    </Field>
                  )}
                  {efiDisk && (
                    <CheckField
                      id="efi-pre-enrolled"
                      label="Pre-Enroll keys"
                      hint="Starts the EFI disk with the distribution and Microsoft Secure Boot keys enrolled."
                      checked={efiPreEnrolled}
                      onCheckedChange={setEfiPreEnrolled}
                      className="sm:col-span-2"
                    />
                  )}
                </FieldGrid>
                <FormSection title="QEMU guest agent">
                  <div className="space-y-3">
                    <CheckField
                      id="agent-enabled"
                      label="Enable the guest agent"
                      hint="The agent has to be installed inside the guest as well."
                      checked={agentEnabled}
                      onCheckedChange={setAgentEnabled}
                    />
                    {agentEnabled && (
                      <CheckField
                        id="agent-fstrim"
                        label="TRIM on clone"
                        hint="Runs fstrim in the guest after a disk is moved or the VM is migrated."
                        checked={agentFstrim}
                        onCheckedChange={setAgentFstrim}
                      />
                    )}
                  </div>
                </FormSection>
                <FormSection title="TPM">
                  <CheckField
                    id="tpm-enabled"
                    label="Add TPM"
                    checked={tpmEnabled}
                    onCheckedChange={setTpmEnabled}
                  />
                  {tpmEnabled && (
                    <Field label="TPM storage" htmlFor="vm-tpm-storage">
                      <NativeSelect
                        id="vm-tpm-storage"
                        value={storeOf(tpmStorage)}
                        onChange={(e) => {
                          setTpmStorage(e.target.value);
                        }}
                      >
                        <option value="" disabled>
                          Select storage for TPM
                        </option>
                        {imageStorageOptions.map((s) => (
                          <option key={s} value={s}>
                            {s}
                          </option>
                        ))}
                      </NativeSelect>
                    </Field>
                  )}
                  {tpmEnabled && (
                    <Field label="TPM version" htmlFor="vm-tpm-version">
                      <NativeSelect
                        id="vm-tpm-version"
                        value={tpmVersion}
                        onChange={(e) => {
                          setTpmVersion(e.target.value);
                        }}
                      >
                        {tpmVersions.map((v) => (
                          <option key={v.value} value={v.value}>
                            {v.label}
                          </option>
                        ))}
                      </NativeSelect>
                    </Field>
                  )}
                  {tpmEnabled && offersTpmFormat && (
                    <Field label="TPM format" htmlFor="vm-tpm-format">
                      <NativeSelect
                        id="vm-tpm-format"
                        value={diskFormatFor(
                          storageTypes.get(storeOf(tpmStorage)),
                          tpmFormat,
                          storeFormats(storeOf(tpmStorage)),
                        )}
                        disabled={
                          diskFormatOptions(
                            storageTypes.get(storeOf(tpmStorage)),
                            storeFormats(storeOf(tpmStorage)),
                          ).length === 1
                        }
                        onChange={(e) => {
                          setTpmFormat(e.target.value);
                        }}
                      >
                        {diskFormatOptions(
                          storageTypes.get(storeOf(tpmStorage)),
                          storeFormats(storeOf(tpmStorage)),
                        ).map((f) => (
                          <option key={f.value} value={f.value}>
                            {f.label}
                          </option>
                        ))}
                      </NativeSelect>
                    </Field>
                  )}
                </FormSection>
              </div>
            )}

            {/* === DISKS === */}
            {step === "disks" && (
              <div className="space-y-4">
                {disks.map((disk, idx) => (
                  <FormSection
                    key={disk.id}
                    title={`Disk ${String(idx + 1)}`}
                    aside={
                      <span className="font-mono">
                        {diskDevices[idx]?.name}
                      </span>
                    }
                    action={
                      // The last one too: a VM without a disk is a choice
                      // (PXE, or a disk attached later).
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        className="h-6 px-2 text-muted-foreground"
                        aria-label={`Remove disk ${String(idx + 1)}`}
                        onClick={() => {
                          removeDisk(disk.id);
                        }}
                      >
                        Remove
                      </Button>
                    }
                  >
                    <FieldGrid>
                      <Field
                        label="Storage"
                        htmlFor={`vm-disk-storage-${String(disk.id)}`}
                      >
                        <NativeSelect
                          id={`vm-disk-storage-${String(disk.id)}`}
                          value={storeOf(disk.storage)}
                          onChange={(e) => {
                            updateDisk(disk.id, { storage: e.target.value });
                          }}
                        >
                          <option value="" disabled>
                            Select storage
                          </option>
                          {imageStorageOptions.map((s) => (
                            <option key={s} value={s}>
                              {s}
                            </option>
                          ))}
                        </NativeSelect>
                      </Field>
                      <Field
                        label="Size (GiB)"
                        htmlFor={`vm-disk-size-${String(disk.id)}`}
                      >
                        <Input
                          id={`vm-disk-size-${String(disk.id)}`}
                          type="number"
                          min={1}
                          value={disk.size}
                          onChange={(e) => {
                            updateDisk(disk.id, { size: e.target.value });
                          }}
                        />
                      </Field>
                      <Field
                        label="Bus type"
                        htmlFor={`vm-disk-bus-${String(disk.id)}`}
                      >
                        <NativeSelect
                          id={`vm-disk-bus-${String(disk.id)}`}
                          value={disk.bus}
                          onChange={(e) => {
                            const bus = e.target.value as DiskEntry["bus"];
                            setDisks((prev) =>
                              prev.map((d) =>
                                d.id === disk.id ? rebound(d, bus, scsihw) : d,
                              ),
                            );
                          }}
                        >
                          {diskBusTypes.map((bt) => (
                            <option key={bt.value} value={bt.value}>
                              {bt.label}
                            </option>
                          ))}
                        </NativeSelect>
                      </Field>
                      <Field
                        label="Format"
                        htmlFor={`vm-disk-format-${String(disk.id)}`}
                      >
                        <NativeSelect
                          id={`vm-disk-format-${String(disk.id)}`}
                          value={effectiveFormat(disk)}
                          disabled={
                            diskFormatOptions(
                              diskStoreType(disk),
                              diskStoreFormats(disk),
                            ).length === 1
                          }
                          onChange={(e) => {
                            updateDisk(disk.id, { format: e.target.value });
                          }}
                        >
                          {diskFormatOptions(
                            diskStoreType(disk),
                            diskStoreFormats(disk),
                          ).map((f) => (
                            <option key={f.value} value={f.value}>
                              {f.label}
                            </option>
                          ))}
                        </NativeSelect>
                      </Field>
                      <Field
                        label="Cache"
                        htmlFor={`vm-disk-cache-${String(disk.id)}`}
                      >
                        <NativeSelect
                          id={`vm-disk-cache-${String(disk.id)}`}
                          value={disk.options.cache}
                          onChange={(e) => {
                            updateOptions(disk, { cache: e.target.value });
                          }}
                        >
                          <option value="">Default</option>
                          {cacheModes.map((cm) => (
                            <option key={cm.value} value={cm.value}>
                              {cm.label}
                            </option>
                          ))}
                        </NativeSelect>
                      </Field>
                      <Field
                        label="Async IO"
                        htmlFor={`vm-disk-aio-${String(disk.id)}`}
                        warning={
                          aioNativeNeedsDirectCache(disk.options)
                            ? "QEMU will not start the VM with native Async IO and this cache mode: pick No cache or Direct sync."
                            : undefined
                        }
                      >
                        <NativeSelect
                          id={`vm-disk-aio-${String(disk.id)}`}
                          value={disk.options.aio}
                          onChange={(e) => {
                            updateOptions(disk, { aio: e.target.value });
                          }}
                        >
                          <option value="">Default (io_uring)</option>
                          {AIO_MODES.map((mode) => (
                            <option key={mode} value={mode}>
                              {mode}
                            </option>
                          ))}
                        </NativeSelect>
                      </Field>
                      <Field label="Options" className="col-span-full">
                        <div className="flex min-h-9 flex-wrap items-center gap-x-5 gap-y-2">
                          {(
                            [
                              ["discard", "TRIM", true],
                              ["ssd", "SSD", busTakes(disk.bus, "ssd")],
                              [
                                "iothread",
                                "IO thread",
                                busTakes(disk.bus, "iothread"),
                              ],
                              ["ro", "Read-only", busTakes(disk.bus, "ro")],
                            ] as const
                          ).map(([flag, label, takes]) => (
                            <CheckField
                              key={flag}
                              id={`${flag}-${String(disk.id)}`}
                              label={label}
                              checked={disk.options[flag] && takes}
                              disabled={!takes}
                              onCheckedChange={(checked) => {
                                updateOptions(disk, { [flag]: checked });
                              }}
                            />
                          ))}
                          <CheckField
                            id={`backup-${String(disk.id)}`}
                            label="Backup"
                            checked={disk.options.backup}
                            onCheckedChange={(checked) => {
                              updateOptions(disk, { backup: checked });
                            }}
                          />
                          <CheckField
                            id={`noreplicate-${String(disk.id)}`}
                            label="Skip replication"
                            checked={disk.options.noReplicate}
                            onCheckedChange={(checked) => {
                              updateOptions(disk, { noReplicate: checked });
                            }}
                          />
                        </div>
                      </Field>
                    </FieldGrid>
                    <details className="group">
                      <summary className="cursor-pointer text-[13px] font-medium text-muted-foreground hover:text-foreground">
                        Bandwidth limits
                      </summary>
                      <FieldGrid className="mt-3">
                        {DRIVE_LIMITS.map((limit) => (
                          <Field
                            key={limit.key}
                            label={limit.label}
                            htmlFor={`vm-disk-${limit.key}-${String(disk.id)}`}
                            error={limitError(
                              diskLimitProblems[idx],
                              limit.key,
                            )}
                          >
                            <Input
                              id={`vm-disk-${limit.key}-${String(disk.id)}`}
                              type="number"
                              min={limit.min}
                              step={limit.step}
                              value={disk.options.limits[limit.key]}
                              placeholder={
                                limit.key.endsWith("_max")
                                  ? "default"
                                  : "unlimited"
                              }
                              onChange={(e) => {
                                updateOptions(disk, {
                                  limits: {
                                    ...disk.options.limits,
                                    [limit.key]: e.target.value,
                                  },
                                });
                              }}
                            />
                          </Field>
                        ))}
                      </FieldGrid>
                    </details>
                  </FormSection>
                ))}
                <div className="border-t pt-4">
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="gap-1.5"
                    onClick={addDisk}
                  >
                    <Plus />
                    Add disk
                  </Button>
                </div>
              </div>
            )}

            {/* === CPU === */}
            {step === "cpu" && (
              <FieldGrid>
                <Field label="Sockets" htmlFor="vm-sockets">
                  <Input
                    id="vm-sockets"
                    type="number"
                    min={1}
                    value={sockets}
                    onChange={(e) => {
                      setSockets(e.target.value);
                    }}
                  />
                </Field>
                <Field
                  label="Cores"
                  htmlFor="vm-cores"
                  hint={`${String(Number(cores) * Number(sockets))} vCPUs in total.`}
                >
                  <Input
                    id="vm-cores"
                    type="number"
                    min={1}
                    value={cores}
                    onChange={(e) => {
                      setCores(e.target.value);
                    }}
                  />
                </Field>
                <Field
                  label="CPU type"
                  htmlFor="vm-cputype"
                  className="sm:col-span-2"
                >
                  <NativeSelect
                    id="vm-cputype"
                    value={cpuType}
                    onChange={(e) => {
                      setCpuType(e.target.value);
                    }}
                  >
                    {cpuTypeOptions.map((ct) => (
                      <option key={ct} value={ct}>
                        {ct}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="VCPUs" htmlFor="vm-vcpus">
                  <Input
                    id="vm-vcpus"
                    type="number"
                    min={1}
                    max={totalCores}
                    value={vcpus}
                    onChange={(e) => {
                      setVcpus(e.target.value);
                    }}
                    placeholder={String(totalCores)}
                  />
                </Field>
                <Field label="CPU limit" htmlFor="vm-cpulimit">
                  <Input
                    id="vm-cpulimit"
                    type="number"
                    min={0}
                    max={128}
                    step={0.1}
                    value={cpulimit}
                    onChange={(e) => {
                      setCpulimit(e.target.value);
                    }}
                    placeholder="Unlimited"
                  />
                </Field>
                <Field label="CPU units" htmlFor="vm-cpuunits">
                  <Input
                    id="vm-cpuunits"
                    type="number"
                    min={1}
                    max={262144}
                    value={cpuunits}
                    onChange={(e) => {
                      setCpuunits(e.target.value);
                    }}
                    placeholder="100"
                  />
                </Field>
                <CheckField
                  id="numa"
                  label="Enable NUMA"
                  checked={numa}
                  onCheckedChange={setNuma}
                  className="sm:col-span-2"
                />
                <div className="sm:col-span-2">
                  <CPUFlagsField
                    clusterId={clusterId}
                    nodeName={node}
                    states={cpuFlags}
                    onChange={setCpuFlags}
                  />
                </div>
              </FieldGrid>
            )}

            {/* === MEMORY === */}
            {step === "memory" && (
              <FieldGrid>
                <Field
                  label="Memory (MiB)"
                  htmlFor="vm-memory"
                  hint={`${(Number(memory) / 1024).toFixed(1)} GiB`}
                >
                  <Input
                    id="vm-memory"
                    type="number"
                    min={64}
                    step={128}
                    value={memory}
                    onChange={(e) => {
                      setMemory(e.target.value);
                      setMemoryTouched(true);
                    }}
                  />
                </Field>
                {balloonEnabled && (
                  <Field
                    label="Minimum memory (MiB)"
                    htmlFor="vm-balloon-min"
                    hint="What ballooning may shrink the guest down to."
                  >
                    <Input
                      id="vm-balloon-min"
                      type="number"
                      min={0}
                      value={balloonMin}
                      onChange={(e) => {
                        setBalloonMin(e.target.value);
                      }}
                      placeholder="Same as max"
                    />
                  </Field>
                )}
                {balloonEnabled && (
                  <Field
                    label="Shares"
                    htmlFor="vm-shares"
                    hint="Used with a minimum below the memory."
                  >
                    <Input
                      id="vm-shares"
                      type="number"
                      min={0}
                      max={50000}
                      value={shares}
                      disabled={!sharesApply}
                      onChange={(e) => {
                        setShares(e.target.value);
                      }}
                      placeholder="Default (1000)"
                    />
                  </Field>
                )}
                <CheckField
                  id="balloon-enabled"
                  label="Ballooning"
                  hint="Lets the host take back memory the guest is not using."
                  checked={balloonEnabled}
                  onCheckedChange={setBalloonEnabled}
                  className="sm:col-span-2"
                />
                {offersKsm && (
                  <CheckField
                    id="allow-ksm"
                    label="Allow KSM"
                    hint="Lets the host merge the guest's identical memory pages."
                    checked={allowKsm}
                    onCheckedChange={setAllowKsm}
                    className="sm:col-span-2"
                  />
                )}
              </FieldGrid>
            )}

            {/* === NETWORK === */}
            {step === "network" && (
              <FieldGrid>
                {/* Proxmox's: the card's fields stay, disabled. */}
                <CheckField
                  id="no-network"
                  label="No network device"
                  checked={noNetwork}
                  onCheckedChange={setNoNetwork}
                  className="sm:col-span-2"
                />
                <Field label="Model" htmlFor="vm-net-model">
                  <NativeSelect
                    id="vm-net-model"
                    disabled={noNetwork}
                    value={netModel}
                    onChange={(e) => {
                      setNetModel(e.target.value);
                    }}
                  >
                    {netModels.map((nm) => (
                      <option key={nm.value} value={nm.value}>
                        {nm.label}
                      </option>
                    ))}
                  </NativeSelect>
                </Field>
                <Field label="Bridge" htmlFor="vm-bridge">
                  <NativeSelect
                    id="vm-bridge"
                    disabled={noNetwork}
                    value={bridge}
                    onChange={(e) => {
                      setBridge(e.target.value);
                    }}
                  >
                    {bridges && bridges.length > 0 ? (
                      bridges.map((b) => (
                        <option key={b.iface} value={b.iface}>
                          {b.iface}
                          {b.cidr ? ` (${b.cidr})` : ""}
                          {!b.active ? " [inactive]" : ""}
                        </option>
                      ))
                    ) : (
                      <option value="vmbr0">vmbr0</option>
                    )}
                  </NativeSelect>
                </Field>
                <Field label="VLAN tag" htmlFor="vm-vlan">
                  <Input
                    id="vm-vlan"
                    disabled={noNetwork}
                    type="number"
                    min={1}
                    max={4094}
                    value={vlan}
                    onChange={(e) => {
                      setVlan(e.target.value);
                    }}
                    placeholder="None"
                  />
                </Field>
                <Field label="Rate limit (MB/s)" htmlFor="vm-rate">
                  <Input
                    id="vm-rate"
                    disabled={noNetwork}
                    type="number"
                    min={0}
                    value={rateLimit}
                    onChange={(e) => {
                      setRateLimit(e.target.value);
                    }}
                    placeholder="Unlimited"
                  />
                </Field>
                <Field label="MAC address" htmlFor="vm-mac">
                  <Input
                    id="vm-mac"
                    disabled={noNetwork}
                    value={macAddress}
                    onChange={(e) => {
                      setMacAddress(e.target.value);
                    }}
                    placeholder="Auto-generated"
                  />
                </Field>
                <Field label="MTU" htmlFor="vm-mtu">
                  <Input
                    id="vm-mtu"
                    disabled={noNetwork}
                    type="number"
                    min={68}
                    max={65520}
                    value={mtu}
                    onChange={(e) => {
                      setMtu(e.target.value);
                    }}
                    placeholder="Default"
                  />
                </Field>
                <Field label="Multiqueue" htmlFor="vm-multiqueue">
                  <Input
                    id="vm-multiqueue"
                    disabled={noNetwork}
                    type="number"
                    min={0}
                    max={64}
                    value={multiqueue}
                    onChange={(e) => {
                      setMultiqueue(e.target.value);
                    }}
                    placeholder="Disabled"
                  />
                </Field>
                <CheckField
                  id="firewall"
                  disabled={noNetwork}
                  label="Firewall"
                  hint="Applies the guest's firewall rules to this card."
                  checked={firewall}
                  onCheckedChange={setFirewall}
                  className="sm:col-span-2"
                />
              </FieldGrid>
            )}

            {/* === CLOUD-INIT === */}
            {step === "cloudinit" && (
              <FieldGrid>
                <div className="sm:col-span-2">
                  <CheckField
                    id="vm-ci-drive"
                    label="Add cloud-init drive"
                    hint={
                      ciSlotFree
                        ? "The settings reach the guest only through this drive."
                        : "No free bus or storage for the drive."
                    }
                    checked={ciDrive}
                    disabled={!ciSlotFree}
                    onCheckedChange={setCiDriveTick}
                  />
                </div>
                {ciDrive && (
                  <Field label="Drive storage" htmlFor="vm-ci-storage">
                    <NativeSelect
                      id="vm-ci-storage"
                      value={storeOf(ciStorage)}
                      onChange={(e) => {
                        setCiStorage(e.target.value);
                      }}
                    >
                      {imageStorageOptions.map((s) => (
                        <option key={s} value={s}>
                          {s}
                        </option>
                      ))}
                    </NativeSelect>
                  </Field>
                )}
                <Field label="User" htmlFor="vm-ciuser">
                  <Input
                    id="vm-ciuser"
                    value={ciuser}
                    onChange={(e) => {
                      setCiuser(e.target.value);
                    }}
                    placeholder="root"
                  />
                </Field>
                <Field label="Password" htmlFor="vm-cipassword">
                  <Input
                    id="vm-cipassword"
                    type="password"
                    value={cipassword}
                    onChange={(e) => {
                      setCipassword(e.target.value);
                    }}
                    placeholder="Optional"
                  />
                </Field>
                <Field
                  label="SSH public keys"
                  htmlFor="vm-sshkeys"
                  hint="One key per line."
                  className="sm:col-span-2"
                >
                  <TextArea
                    id="vm-sshkeys"
                    value={sshkeys}
                    onChange={(e) => {
                      setSshkeys(e.target.value);
                    }}
                    className="min-h-[80px] font-mono"
                    placeholder="ssh-rsa AAAA..."
                    rows={3}
                  />
                </Field>
                <Field
                  label="IP config (ipconfig0)"
                  htmlFor="vm-ipconfig0"
                  className="sm:col-span-2"
                >
                  <Input
                    id="vm-ipconfig0"
                    value={ipconfig0}
                    onChange={(e) => {
                      setIpconfig0(e.target.value);
                    }}
                    placeholder="ip=dhcp or ip=192.0.2.10/24,gw=192.0.2.1"
                  />
                </Field>
                <Field label="DNS server" htmlFor="vm-nameserver">
                  <Input
                    id="vm-nameserver"
                    value={nameserver}
                    onChange={(e) => {
                      setNameserver(e.target.value);
                    }}
                    placeholder="192.0.2.53"
                  />
                </Field>
                <Field label="Search domain" htmlFor="vm-searchdomain">
                  <Input
                    id="vm-searchdomain"
                    value={searchdomain}
                    onChange={(e) => {
                      setSearchdomain(e.target.value);
                    }}
                    placeholder="example.com"
                  />
                </Field>
              </FieldGrid>
            )}

            {/* === REVIEW === */}
            {step === "confirm" && (
              <div className="space-y-4">
                <div className="flex flex-wrap gap-x-6 gap-y-2">
                  <CheckField
                    id="start-after"
                    label="Start after creation"
                    checked={startAfter && canStart}
                    disabled={!canStart}
                    hint={
                      canStart
                        ? undefined
                        : t("startNeedsExecute", { permission: "execute:vm" })
                    }
                    onCheckedChange={setStartAfter}
                  />
                  <CheckField
                    id="onboot"
                    label="Start on boot"
                    checked={onboot}
                    onCheckedChange={setOnboot}
                  />
                </div>
                <FormSection title="General" action={editStep("general")}>
                  <PropertyList>
                    <PropertyRow label="VMID">{vmid}</PropertyRow>
                    <PropertyRow label="Name">{name || "—"}</PropertyRow>
                    <PropertyRow label="Node">{node}</PropertyRow>
                    {pool && <PropertyRow label="Pool">{pool}</PropertyRow>}
                    {tags && <PropertyRow label="Tags">{tags}</PropertyRow>}
                    {(startOrder || startUp || startDown) && (
                      <PropertyRow label="Start/shutdown">
                        {[
                          startOrder ? `order ${startOrder}` : "",
                          startUp ? `up ${startUp} s` : "",
                          startDown ? `down ${startDown} s` : "",
                        ]
                          .filter((part) => part !== "")
                          .join(", ")}
                      </PropertyRow>
                    )}
                  </PropertyList>
                </FormSection>
                <FormSection title="Operating system" action={editStep("os")}>
                  <PropertyList>
                    <PropertyRow label="OS type">{osLabel}</PropertyRow>
                    {isoPicked && (
                      <PropertyRow label="ISO">
                        {isoPicked.split("/").pop()}
                      </PropertyRow>
                    )}
                    {virtioDrivers && virtioPicked && (
                      <PropertyRow label="VirtIO ISO">
                        {virtioPicked.split("/").pop()}
                      </PropertyRow>
                    )}
                  </PropertyList>
                </FormSection>
                <FormSection title="System" action={editStep("system")}>
                  <PropertyList>
                    <PropertyRow label="BIOS">
                      {bios === "ovmf" ? "OVMF (UEFI)" : "SeaBIOS"}
                    </PropertyRow>
                    <PropertyRow label="Machine type">
                      {machineLabel}
                    </PropertyRow>
                    <PropertyRow label="SCSI controller">
                      {scsiControllers.find((sc) => sc.value === scsihw)
                        ?.label ?? scsihw}
                    </PropertyRow>
                    {agentEnabled && (
                      <PropertyRow label="Guest agent">
                        Enabled{agentFstrim ? ", TRIM on clone" : ""}
                      </PropertyRow>
                    )}
                    {vga && (
                      <PropertyRow label="Graphic card">
                        {vgaTypes.find((v) => v.value === vga)?.label ?? vga}
                      </PropertyRow>
                    )}
                    {efiDisk && (
                      <PropertyRow label="EFI disk">
                        {storeOf(efiStorage)}
                        {efiPreEnrolled ? ", keys pre-enrolled" : ""}
                      </PropertyRow>
                    )}
                    {tpmEnabled && (
                      <PropertyRow label="TPM">
                        {tpmVersion} on {storeOf(tpmStorage)}
                      </PropertyRow>
                    )}
                  </PropertyList>
                </FormSection>
                <FormSection title="Disks" action={editStep("disks")}>
                  <PropertyList>
                    {disks.length === 0 && (
                      <PropertyRow label="Disks">None</PropertyRow>
                    )}
                    {disks.map((disk, idx) => (
                      <PropertyRow
                        key={disk.id}
                        label={
                          <span className="font-mono text-[12.5px]">
                            {diskDevices[idx]?.name ?? `disk${String(idx)}`}
                          </span>
                        }
                      >
                        {disk.size} GiB
                        {` on ${storeOf(disk.storage)}`} (
                        {diskFormatSummary(
                          diskStoreType(disk),
                          disk.format,
                          diskStoreFormats(disk),
                        )}
                        ){disk.options.discard ? ", TRIM" : ""}
                        {disk.options.ssd && busTakes(disk.bus, "ssd")
                          ? ", SSD"
                          : ""}
                        {disk.options.iothread && busTakes(disk.bus, "iothread")
                          ? ", IO thread"
                          : ""}
                        {disk.options.ro && busTakes(disk.bus, "ro")
                          ? ", read-only"
                          : ""}
                        {disk.options.backup ? "" : ", not in backups"}
                        {disk.options.noReplicate ? ", skips replication" : ""}
                      </PropertyRow>
                    ))}
                  </PropertyList>
                </FormSection>
                <FormSection title="CPU and memory" action={editStep("cpu")}>
                  <PropertyList>
                    <PropertyRow label="CPU">
                      {cores} {Number(cores) === 1 ? "core" : "cores"} ×{" "}
                      {sockets} {Number(sockets) === 1 ? "socket" : "sockets"},{" "}
                      {cpuType}
                      {Object.entries(cpuFlags)
                        .map(([n, v]) => ` ${v === "on" ? "+" : "-"}${n}`)
                        .join("")}
                      {numa ? ", NUMA" : ""}
                      {vcpus ? `, ${vcpus} vCPUs at start` : ""}
                      {cpulimit && Number(cpulimit) !== 0
                        ? `, limit ${cpulimit}`
                        : ""}
                      {cpuunits && cpuunits !== "100"
                        ? `, ${cpuunits} CPU units`
                        : ""}
                    </PropertyRow>
                    <PropertyRow label="Memory">
                      {memory} MiB
                      {balloonEnabled
                        ? balloonMin
                          ? `, ballooning down to ${balloonMin} MiB`
                          : ", ballooning on"
                        : ", ballooning off"}
                      {sharesApply && shares ? `, shares ${shares}` : ""}
                      {offersKsm && !allowKsm ? ", KSM off" : ""}
                    </PropertyRow>
                  </PropertyList>
                </FormSection>
                <FormSection title="Network" action={editStep("network")}>
                  <PropertyList>
                    {noNetwork ? (
                      <PropertyRow label="Card">None</PropertyRow>
                    ) : (
                      <PropertyRow label="Card">
                        {netModels.find((nm) => nm.value === netModel)?.label ??
                          netModel}{" "}
                        on {bridge}
                        {vlan ? `, VLAN ${vlan}` : ""}
                        {firewall ? ", firewall" : ""}
                        {rateLimit ? `, ${rateLimit} MB/s` : ""}
                      </PropertyRow>
                    )}
                    {ciDrive && (
                      <PropertyRow label="Cloud-init drive">
                        {cloudInitSlot()} on {storeOf(ciStorage)}
                      </PropertyRow>
                    )}
                    {(ciuser || sshkeys || ipconfig0) && (
                      <PropertyRow label="Cloud-init">
                        {[
                          ciuser ? `user ${ciuser}` : "",
                          sshkeys ? "SSH keys" : "",
                          ipconfig0,
                        ]
                          .filter((part) => part !== "")
                          .join(", ")}
                      </PropertyRow>
                    )}
                  </PropertyList>
                </FormSection>
              </div>
            )}
          </Wizard>
        )}
      </DialogContent>
    </Dialog>
  );
}
