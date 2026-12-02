import { useMutation, useQuery, type QueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";

/** A partition of a PBS disk (proxmox-backup's PartitionInfo, PBS's own names). */
export interface PBSPartition {
  name: string;
  /** unused, lvm, zfs, zfsreserved, efi, bios or filesystem. */
  used: string;
  mounted: boolean;
  filesystem: string | null;
  devpath: string | null;
  size: number | null;
  gpt: boolean;
  uuid: string | null;
}

/** One entry of PBS's disk list (DiskUsageInfo). */
export interface PBSDisk {
  name: string;
  /** unused, mounted, lvm, zfs, devicemapper, partitions or filesystem. */
  used: string;
  "disk-type": string;
  /** The S.M.A.R.T. verdict: passed, failed or unknown. */
  status: string;
  wearout: number | null;
  vendor: string | null;
  model: string | null;
  wwn: string | null;
  size: number;
  serial: string | null;
  /** Null unless the list was asked for partitions. */
  partitions: PBSPartition[] | null;
  devpath: string | null;
  gpt: boolean;
  rpm: number | null;
}

export interface PBSSmartAttribute {
  name: string;
  value: string;
  raw: string;
  id?: number;
  flags?: string;
  normalized?: number;
  worst?: number;
  threshold?: number;
}

export interface PBSSmartData {
  status: string;
  wearout: number | null;
  attributes: PBSSmartAttribute[];
}

/** Which of PBS's usage types the list keeps; omitted, every disk. */
export interface PBSDiskListOptions {
  includePartitions?: boolean;
  skipSmart?: boolean;
  usageType?: string;
}

/** The query key prefix of a server's disk reads: Disks, Directory and ZFS. */
export function pbsDisksKey(pbsId: string) {
  return [...pbsHostKey(pbsId), "disks"] as const;
}

/**
 * The server's local disks, read live (GET …/node/disks). Shared by the Disks
 * tab, the Directory and ZFS create dialogs (usageType "unused") and Add
 * Datastore's device picker. Read again on focus, as disks change under it.
 */
export function usePBSDisks(
  pbsId: string,
  opts: PBSDiskListOptions = {},
  enabled = true,
) {
  const { includePartitions, skipSmart, usageType } = opts;
  return useQuery({
    queryKey: [
      ...pbsDisksKey(pbsId),
      "list",
      { includePartitions, skipSmart, usageType },
    ],
    queryFn: () => {
      const q = new URLSearchParams();
      if (includePartitions) q.set("include_partitions", "true");
      if (skipSmart) q.set("skip_smart", "true");
      if (usageType) q.set("usage_type", usageType);
      return apiClient.list<PBSDisk>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks?${q}`,
      );
    },
    enabled: enabled && pbsId.length > 0,
    staleTime: 15_000,
    retry: false,
  });
}

export function usePBSDiskSMART(pbsId: string, disk: string) {
  return useQuery({
    queryKey: [...pbsDisksKey(pbsId), "smart", disk],
    queryFn: () =>
      apiClient.get<PBSSmartData>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/smart?disk=${disk}`,
      ),
    enabled: pbsId.length > 0 && disk.length > 0,
    retry: false,
  });
}

/** What every disk write answers: the task PBS started. */
export interface PBSStartedTask {
  upid: string;
}

/**
 * Refreshes what a finished disk task changed: the disk lists, and, for a
 * create that added a datastore, the server's datastores.
 */
export function refreshAfterDiskTask(client: QueryClient, pbsId: string) {
  void client.invalidateQueries({ queryKey: pbsDisksKey(pbsId) });
  void client.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
}

export function useInitPBSDiskGPT(pbsId: string) {
  return useMutation({
    mutationFn: (disk: string) =>
      apiClient.post<PBSStartedTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/initgpt`,
        { disk },
      ),
  });
}

export function useWipePBSDisk(pbsId: string) {
  return useMutation({
    mutationFn: (disk: string) =>
      apiClient.put<PBSStartedTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/wipedisk`,
        { disk },
      ),
  });
}
