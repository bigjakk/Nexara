import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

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

/** One entry of PBS's directory list (DatastoreMountInfo). */
export interface PBSDirectoryMount {
  /** The mount unit's path, or "datastore config" for a removable datastore. */
  unitfile: string;
  name: string;
  path: string;
  device: string;
  removable: boolean;
  filesystem: string | null;
  options: string | null;
}

/** One entry of PBS's ZFS pool list (ZpoolListItem). */
export interface PBSZpool {
  name: string;
  health: string;
  size: number;
  alloc: number;
  free: number;
  frag: number;
  dedup: number;
}

/** One device of a pool's tree: a vdev (mirror, raidz) or a disk, which is a leaf. */
export interface PBSZpoolVDev {
  name: string;
  state: string | null;
  read: number | null;
  write: number | null;
  cksum: number | null;
  msg: string | null;
  leaf: boolean;
  children: PBSZpoolVDev[] | null;
}

/** `zpool status` of one pool and its device tree (zpool_details). */
export interface PBSZpoolDetail {
  name: string;
  state: string | null;
  scan: string | null;
  status: string | null;
  action: string | null;
  errors: string | null;
  children: PBSZpoolVDev[] | null;
}

export function usePBSDirectories(pbsId: string) {
  return useQuery({
    queryKey: [...pbsDisksKey(pbsId), "directory"],
    queryFn: () =>
      apiClient.list<PBSDirectoryMount>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/directory`,
      ),
    enabled: pbsId.length > 0,
    staleTime: 15_000,
    retry: false,
  });
}

/** PBS's Create: Directory (window/CreateDirectory.js); sent only what is set. */
export interface CreatePBSDirectoryRequest {
  name: string;
  disk: string;
  filesystem?: "ext4" | "xfs";
  add_datastore?: boolean;
  removable_datastore?: boolean;
}

export function useCreatePBSDirectory(pbsId: string) {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: CreatePBSDirectoryRequest) =>
      apiClient.post<PBSStartedTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/directory`,
        body,
      ),
  });
}

export function useDeletePBSDirectory(pbsId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (name: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/directory/${name}`,
      ),
    // PBS removes the mount unit before it unmounts, so a refusal can still have
    // changed the list: read it again however the request ends.
    onSettled: () => {
      refreshAfterDiskTask(queryClient, pbsId);
    },
  });
}

export function usePBSZpools(pbsId: string) {
  return useQuery({
    queryKey: [...pbsDisksKey(pbsId), "zfs"],
    queryFn: () =>
      apiClient.list<PBSZpool>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/zfs`,
      ),
    enabled: pbsId.length > 0,
    staleTime: 15_000,
    retry: false,
  });
}

export function usePBSZpoolDetail(pbsId: string, name: string) {
  return useQuery({
    queryKey: [...pbsDisksKey(pbsId), "zfs", name],
    queryFn: () =>
      apiClient.get<PBSZpoolDetail>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/zfs/${name}`,
      ),
    enabled: pbsId.length > 0 && name.length > 0,
    retry: false,
  });
}

/** PBS's Create: ZFS (window/ZFSCreate.js); sent only what is set. */
export interface CreatePBSZpoolRequest {
  name: string;
  devices: string[];
  raidlevel: string;
  ashift?: number;
  compression?: string;
  recordsize?: string;
  add_datastore?: boolean;
}

export function useCreatePBSZpool(pbsId: string) {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: CreatePBSZpoolRequest) =>
      apiClient.post<PBSStartedTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node/disks/zfs`,
        body,
      ),
  });
}
