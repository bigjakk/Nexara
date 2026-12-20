import { useState } from "react";
import { useClusterStorage } from "@/features/clusters/api/cluster-queries";
import { useNodeStorageFormats } from "@/features/storage/api/storage-queries";
import { diskFormatChoices } from "@/features/storage/lib/disk-move";
import { useClusterNodes } from "@/features/clusters/api/cluster-queries";
import {
  useGuestFeature,
  useResourcePools,
  useSnapshots,
  useVM,
} from "../api/vm-queries";
import type { CloneRequest, ResourceKind } from "../types/vm";
import { contentAllows } from "@/features/storage/lib/content-types";
import { containerState } from "@/lib/guest-state";

export type CloneMode = "linked" | "full";

/** What a clone request carries besides the new guest's id, name and node. */
export type CloneOptions = Pick<
  CloneRequest,
  "full" | "storage" | "format" | "pool" | "snapname"
>;

export interface CloneSource {
  isCT: boolean;
  running: boolean;
  /** A template's clone is linked by default, as in Proxmox. */
  template: boolean;
  snapNames: string[];
  /** The snapshot to clone from; "" is the current state. */
  snapname: string;
  setSnapChoice: (name: string | null) => void;
  /** Storages that hold the guest's disks, as Proxmox's Clone window lists them. */
  storageOptions: string[];
  /** Linked or full: a choice for a template only, any other clone is full. */
  mode: CloneMode;
  setMode: (mode: CloneMode) => void;
  full: boolean;
  /** The full clone's storage; "" is the source's. */
  storage: string;
  setStorage: (storage: string) => void;
  /** Whether a format is chosen: a VM full clone onto a store that takes more than one. */
  formatOffered: boolean;
  /** The formats the store takes, as its node says (its type's until it does). */
  formatChoices: string[];
  /** The chosen format, else the store's default. */
  format: string;
  setFormat: (format: string) => void;
  pool: string;
  setPool: (pool: string) => void;
  poolOptions: string[];
  /** The request's mode, storage, format, pool and snapshot, each only when it applies. */
  options: CloneOptions;
  /**
   * Whether Proxmox allows this clone on `node`, by its feature check; a check
   * that failed or named no nodes allows every node.
   */
  nodeAllowed: (node: string) => boolean;
  reset: () => void;
}

/**
 * What a clone starts from and how, shared by Clone, Clone to template and
 * Deploy, as Proxmox's Clone window has it (window/Clone.js): Mode for a
 * template only, Linked by default; Target storage in full mode only; Format
 * for a VM's full clone onto a file store, qcow2 by default; Resource pool.
 * A running container clones only from a snapshot (the newest by default); a
 * stopped guest from its current state unless one is picked. Storage is
 * filtered on rootdir for a container, images for a VM. `template` is read
 * from the guest's row unless the caller knows it.
 */
export function useCloneSource(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  open: boolean,
  status?: string,
  template?: boolean,
): CloneSource {
  const isCT = kind === "ct";
  const running =
    isCT &&
    status !== undefined &&
    containerState(status.toLowerCase()) !== "stopped";
  const { data: guest } = useVM(clusterId, open ? resourceId : "", kind);
  const { data: clusterNodes } = useClusterNodes(open ? clusterId : "");
  const isTemplate = template ?? guest?.template === true;
  const { data: storageList } = useClusterStorage(clusterId);
  const { data: pools } = useResourcePools(open ? clusterId : "");
  // Proxmox's Clone window offers no snapshot of a template.
  const { data: snapshots } = useSnapshots(
    clusterId,
    open && template !== true ? resourceId : "",
    kind,
  );
  const [snapChoice, setSnapChoice] = useState<string | null>(null);
  const [modeChoice, setModeChoice] = useState<CloneMode | null>(null);
  const [storage, setStorage] = useState("");
  const [format, setFormat] = useState("");
  const [pool, setPool] = useState("");

  // Proxmox lists snapshots in no particular order: newest is by snap_time.
  const newest = snapshots?.reduce<(typeof snapshots)[number] | undefined>(
    (best, s) =>
      best === undefined || (s.snap_time ?? 0) > (best.snap_time ?? 0)
        ? s
        : best,
    undefined,
  );
  const snapNames = snapshots?.map((s) => s.name) ?? [];
  const snapname = isTemplate
    ? ""
    : (snapChoice ?? (running ? (newest?.name ?? "") : ""));

  // Deduplicate storage names (same pool may appear on multiple nodes)
  const usable =
    storageList?.filter(
      (s) =>
        s.active &&
        s.enabled &&
        contentAllows(s.content, isCT ? "ct-vol" : "vm-vol"),
    ) ?? [];
  const storageOptions = [...new Set(usable.map((s) => s.storage))].sort();

  const mode: CloneMode = isTemplate ? (modeChoice ?? "linked") : "full";
  const full = mode === "full";
  // Asked again when the mode or the snapshot changes, as window/Clone.js's
  // verifyFeature is.
  const { data: feature } = useGuestFeature(
    clusterId,
    resourceId,
    kind,
    full ? "copy" : "clone",
    snapname,
    open,
  );
  const allowedNodes = feature?.nodes;
  // The formats the store takes, as the guest's node reports them (Proxmox's
  // Clone window asks its target node; this asks the source's, which holds the
  // storages the full clone starts from).
  const nodeName =
    clusterNodes?.find((n) => n.id === guest?.node_id)?.name ?? "";
  const formatWanted = !isCT && full && storage !== "";
  const nodeStores = useNodeStorageFormats(
    clusterId,
    nodeName,
    "images",
    open && formatWanted,
  );
  const storeFormats = nodeStores.data?.find(
    (s) => s.storage === storage,
  )?.formats;
  const formatChoices = diskFormatChoices(
    usable.find((s) => s.storage === storage)?.type,
    storeFormats,
  );
  const formatOffered = formatWanted && formatChoices.length > 1;
  // The pick if the store takes it, else qcow2, raw, then the store's default
  // (DiskStorageSelector.js changeStorage).
  const effectiveFormat = formatChoices.includes(format)
    ? format
    : (["qcow2", "raw"].find((f) => formatChoices.includes(f)) ??
      (storeFormats !== undefined &&
      formatChoices.includes(storeFormats.default)
        ? storeFormats.default
        : formatChoices[0]) ??
      "");

  const options: CloneOptions = {
    ...(full ? { full: true } : {}),
    ...(full && storage !== "" ? { storage } : {}),
    ...(formatOffered ? { format: effectiveFormat } : {}),
    ...(pool !== "" ? { pool } : {}),
    ...(snapname !== "" ? { snapname } : {}),
  };

  return {
    isCT,
    running,
    template: isTemplate,
    snapNames,
    snapname,
    setSnapChoice,
    storageOptions,
    mode,
    setMode: setModeChoice,
    full,
    storage,
    setStorage,
    formatOffered,
    formatChoices,
    format: effectiveFormat,
    setFormat,
    pool,
    setPool,
    poolOptions: pools?.map((p) => p.poolid) ?? [],
    options,
    nodeAllowed: (node) =>
      allowedNodes === undefined || allowedNodes.includes(node),
    reset: () => {
      setSnapChoice(null);
      setModeChoice(null);
      setStorage("");
      setFormat("");
      setPool("");
    },
  };
}
