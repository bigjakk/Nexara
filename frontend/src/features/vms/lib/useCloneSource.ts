import { useState } from "react";
import { useClusterStorage } from "@/features/clusters/api/cluster-queries";
import { useSnapshots } from "../api/vm-queries";
import type { ResourceKind } from "../types/vm";

export interface CloneSource {
  isCT: boolean;
  running: boolean;
  snapNames: string[];
  /** The snapshot to clone from; "" is the current state. */
  snapname: string;
  setSnapChoice: (name: string | null) => void;
  /** Storages that hold the guest's disks, as Proxmox's Clone window lists them. */
  storageOptions: string[];
}

/**
 * What a clone starts from, shared by Clone and Clone to template. A running
 * container clones only from a snapshot (the newest by default); a stopped
 * one from its current state unless one is picked. Storage is filtered on
 * rootdir for a container, images for a VM.
 */
export function useCloneSource(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  open: boolean,
  status?: string,
): CloneSource {
  const isCT = kind === "ct";
  const running =
    isCT && status !== undefined && status.toLowerCase() !== "stopped";
  const { data: storageList } = useClusterStorage(clusterId);
  const { data: snapshots } = useSnapshots(
    clusterId,
    open && isCT ? resourceId : "",
    kind,
  );
  const [snapChoice, setSnapChoice] = useState<string | null>(null);

  // Proxmox lists snapshots in no particular order: newest is by snap_time.
  const newest = snapshots?.reduce<(typeof snapshots)[number] | undefined>(
    (best, s) =>
      best === undefined || (s.snap_time ?? 0) > (best.snap_time ?? 0)
        ? s
        : best,
    undefined,
  );
  const snapNames = snapshots?.map((s) => s.name) ?? [];
  const snapname = snapChoice ?? (running ? (newest?.name ?? "") : "");

  // Deduplicate storage names (same pool may appear on multiple nodes)
  const storageOptions = storageList
    ? [
        ...new Set(
          storageList
            .filter(
              (s) =>
                s.active &&
                s.enabled &&
                s.content.includes(isCT ? "rootdir" : "images"),
            )
            .map((s) => s.storage),
        ),
      ].sort()
    : [];

  return {
    isCT,
    running,
    snapNames,
    snapname,
    setSnapChoice,
    storageOptions,
  };
}
