import { useCallback } from "react";
import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient, apiFetch } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { ZFSPoolDetail } from "@/components/zfs/ZFSDetailDialog";
import type { HostRef } from "@/lib/host-ref";
import {
  hostJournalPath,
  hostNamed,
  hostQueryKey,
  hostServiceActionPath,
  hostServicesPath,
  hostSyslogPath,
  useStableHost,
} from "@/lib/host-api";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  ClusterResponse,
  NodeResponse,
  NodeDiskResponse,
  NodeNetworkInterfaceResponse,
  NodePCIDeviceResponse,
  StorageResponse,
  VMResponse,
} from "@/types/api";
import { useRefreshInterval } from "@/lib/refresh-interval";
import {
  readFirewallLog,
  type FirewallLogPage,
} from "@/features/networks/api/firewall-extra-queries";
import { serviceUnit, type JournalRecords } from "../lib/journal";

export function useCluster(id: string) {
  return useQuery({
    queryKey: ["clusters", id],
    queryFn: () =>
      apiClient.get<ClusterResponse>(apiPath`/api/v1/clusters/${id}`),
    enabled: id.length > 0,
  });
}

/**
 * Accepts the corosync cluster name a cluster's API URL now answers with
 * (the cluster_name_changed issue). The dialog that sends it shows the
 * failure, a 409 for a name that is no longer the one reported included.
 */
export function useAcceptClusterName(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (clusterName: string) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/accept-cluster-name`,
        { cluster_name: clusterName },
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters"] });
    },
  });
}

export function useClusterNodes(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes"],
    queryFn: () =>
      apiClient.list<NodeResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useClusterStorage(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "storage"],
    queryFn: () =>
      apiClient.list<StorageResponse>(
        apiPath`/api/v1/clusters/${clusterId}/storage`,
      ),
    enabled: clusterId.length > 0,
  });
}

export interface BridgeResponse {
  iface: string;
  active: boolean;
  address?: string;
  cidr?: string;
}

export function useNodeBridges(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "bridges"],
    queryFn: () =>
      apiClient.list<BridgeResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/bridges`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export interface MachineTypeResponse {
  id: string;
  type: string;
  /** With its +pve revision: "11.0+pve2". */
  version: string;
  /** A +pve revision's notable changes. */
  changes?: string;
}

export function useMachineTypes(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "machine-types"],
    queryFn: () =>
      apiClient.list<MachineTypeResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/machine-types`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    staleTime: 300_000,
  });
}

export interface CPUModelResponse {
  name: string;
  vendor: string;
  custom: boolean;
  /** One of Proxmox's own profiles (x86-64-v2 to -v4), no QEMU CPU type. */
  abstract: boolean;
}

export function useCPUModels(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "cpu-models"],
    queryFn: () =>
      apiClient.list<CPUModelResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/cpu-models`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    staleTime: 300_000,
  });
}

export interface CPUFlagResponse {
  name: string;
  description?: string;
  /**
   * Cluster nodes on which the flag is usable. An empty array means Proxmox
   * checked and no node supports it; null means Proxmox did not report it.
   */
  supported_on: string[] | null;
}

export function useCPUFlags(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "cpu-flags"],
    queryFn: () =>
      apiClient.list<CPUFlagResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/cpu-flags`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    staleTime: 300_000,
  });
}

/** The disks the collector last stored for a node. */
export function useNodeDisks(
  clusterId: string,
  nodeId: string,
  enabled = true,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeId, "disks"],
    queryFn: () =>
      apiClient.list<NodeDiskResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeId}/disks`,
      ),
    enabled: enabled && clusterId.length > 0 && nodeId.length > 0,
  });
}

export function useNodeNetworkInterfaces(clusterId: string, nodeId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeId, "network-interfaces"],
    queryFn: () =>
      apiClient.list<NodeNetworkInterfaceResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeId}/network-interfaces`,
      ),
    enabled: clusterId.length > 0 && nodeId.length > 0,
  });
}

export function useNodePCIDevices(clusterId: string, nodeId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeId, "pci-devices"],
    queryFn: () =>
      apiClient.list<NodePCIDeviceResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeId}/pci-devices`,
      ),
    enabled: clusterId.length > 0 && nodeId.length > 0,
  });
}

// --- Node Disk Management ---

export interface DiskSMARTResponse {
  health: string;
  type: string;
  text: string;
  attributes?: SMARTAttributeResponse[];
}

export interface SMARTAttributeResponse {
  id: number;
  name: string;
  value: number;
  worst: number;
  threshold: number;
  raw: string;
  flags: string;
}

export interface ZFSPoolResponse {
  name: string;
  size: number;
  alloc: number;
  free: number;
  frag: number;
  dedup: number;
  health: string;
}

export interface LVMVolumeGroupResponse {
  name: string;
  size: number;
  free: number;
  pv_count: number;
  lv_count: number;
  pvs: LVMPhysicalVolumeResponse[];
}

/** One physical volume of a volume group; sizes in bytes. */
export interface LVMPhysicalVolumeResponse {
  name: string;
  size: number;
  free: number;
}

export interface LVMThinPoolResponse {
  lv: string;
  vg: string;
  lv_size: number;
  used: number;
  metadata_size: number;
  metadata_used: number;
  data_percent: number;
}

/** A disk, or a partition naming its disk in parent, read from Proxmox. */
export interface LiveDiskResponse {
  dev_path: string;
  model: string;
  serial: string;
  size: number;
  disk_type: string;
  health: string;
  /** The drive's endurance left in %, or "N/A". */
  wearout: string;
  gpt: number;
  /** What uses it ("LVM", "ZFS", "partitions", a filesystem…); "" for unused. */
  used: string;
  rpm: number;
  vendor: string;
  wwn: string;
  mounted: boolean;
  /** -1 for a disk that is not a Ceph OSD. */
  osdid: number;
  osdid_list: number[];
  transport: string;
  by_id_link: string;
  /** A partition's disk; "" for a disk. */
  parent: string;
  /** How many Ceph journals, DBs and WALs it holds. */
  journals: number;
  db: number;
  wal: number;
}

/**
 * A node's disks with their partitions, read live as Proxmox's Disks view
 * reads them.
 */
export function useLiveDisks(
  clusterId: string,
  nodeName: string,
  enabled = true,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "disks", "live"],
    queryFn: () =>
      apiClient.list<LiveDiskResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/list?include-partitions=1`,
      ),
    enabled: enabled && clusterId.length > 0 && nodeName.length > 0,
  });
}

/**
 * What a disk create form may build on, read as Proxmox's disk pickers read
 * it: the unused disks and the unused partitions.
 */
export function useUnusedDisks(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      "nodes",
      nodeName,
      "disks",
      "live",
      "unused",
    ],
    queryFn: () =>
      apiClient.list<LiveDiskResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/list?type=unused&include-partitions=1&skipsmart=1`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useDiskSMART(
  clusterId: string,
  nodeName: string,
  disk: string,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      "nodes",
      nodeName,
      "disks",
      "smart",
      disk,
    ],
    queryFn: () =>
      apiClient.get<DiskSMARTResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/smart?disk=${disk}`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0 && disk.length > 0,
  });
}

export function useNodeZFSPools(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "disks", "zfs"],
    queryFn: () =>
      apiClient.list<ZFSPoolResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/zfs`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

/** GET …/disks/zfs/{name}: `zpool status` and the vdev tree. */
export function useNodeZFSPoolDetail(
  clusterId: string,
  nodeName: string,
  pool: string,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "disks", "zfs", pool],
    queryFn: () =>
      apiClient.get<ZFSPoolDetail>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/zfs/${pool}`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0 && pool.length > 0,
    retry: false,
  });
}

// Everything read from a node's disks: a create or destroy changes each disk's
// Usage and GPT and the create pickers' unused lists, not only its own list.
const disksKey = (clusterId: string, nodeName: string) =>
  ["clusters", clusterId, "nodes", nodeName, "disks"] as const;

export function useCreateZFSPool(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: {
      name: string;
      raidlevel: string;
      devices: string;
      compression?: string;
      ashift?: number;
      "draid-config"?: string;
      add_storage?: boolean;
    }) =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/zfs`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useDeleteZFSPool(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: {
      poolName: string;
      cleanupDisks?: boolean;
      cleanupConfig?: boolean;
    }) => {
      const qp = new URLSearchParams();
      if (params.cleanupDisks) qp.set("cleanup-disks", "true");
      if (params.cleanupConfig) qp.set("cleanup-config", "true");
      return apiClient.delete<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/zfs/${params.poolName}?${qp}`,
      );
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useNodeLVM(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "disks", "lvm"],
    queryFn: () =>
      apiClient.list<LVMVolumeGroupResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/lvm`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useCreateLVM(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: {
      name: string;
      device: string;
      add_storage?: boolean;
    }) =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/lvm`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useDeleteLVM(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: {
      name: string;
      cleanupDisks?: boolean;
      cleanupConfig?: boolean;
    }) => {
      const qp = new URLSearchParams();
      if (params.cleanupDisks) qp.set("cleanup-disks", "true");
      if (params.cleanupConfig) qp.set("cleanup-config", "true");
      return apiClient.delete<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/lvm/${params.name}?${qp}`,
      );
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useNodeLVMThin(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "disks", "lvmthin"],
    queryFn: () =>
      apiClient.list<LVMThinPoolResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/lvmthin`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useCreateLVMThin(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: {
      name: string;
      device: string;
      add_storage?: boolean;
    }) =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/lvmthin`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useDeleteLVMThin(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: {
      lv: string;
      vg: string;
      cleanupDisks?: boolean;
      cleanupConfig?: boolean;
    }) => {
      const qp = new URLSearchParams();
      qp.set("volume-group", params.vg);
      if (params.cleanupDisks) qp.set("cleanup-disks", "true");
      if (params.cleanupConfig) qp.set("cleanup-config", "true");
      return apiClient.delete<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/lvmthin/${params.lv}?${qp}`,
      );
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export interface DirectoryEntryResponse {
  path: string;
  device: string;
  type: string;
  options: string;
  unitfile: string;
}

export function useNodeDirectories(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "disks", "directory"],
    queryFn: () =>
      apiClient.list<DirectoryEntryResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/directory`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useCreateDirectory(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (params: {
      name: string;
      device: string;
      filesystem: string;
      add_storage?: boolean | undefined;
    }) =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/directory`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useDeleteDirectory(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: {
      name: string;
      cleanupDisks?: boolean;
      cleanupConfig?: boolean;
    }) => {
      const qp = new URLSearchParams();
      if (params.cleanupDisks) qp.set("cleanup-disks", "true");
      if (params.cleanupConfig) qp.set("cleanup-config", "true");
      return apiClient.delete<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/directory/${params.name}?${qp}`,
      );
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: disksKey(clusterId, nodeName),
      });
    },
  });
}

export function useInitializeGPT(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (disk: string) =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/disks/initgpt`,
        { disk },
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}

// --- Node Bulk Operations ---

export interface EvacuateMigration {
  vmid: number;
  name: string;
  type: string;
  target_node: string;
  upid: string;
  error?: string;
}

export interface EvacuateResponse {
  status: string;
  migrations: EvacuateMigration[];
  message?: string;
}

export function useEvacuateNode(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (params: {
      target_node?: string | undefined;
      with_local_disks: boolean;
    }) =>
      apiClient.post<EvacuateResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/evacuate`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId],
      });
    },
  });
}

// --- Node Firewall ---

/** A node's firewall log through the node's log route; see useFirewallLog. */
export function useNodeFirewallLog(
  clusterId: string,
  nodeName: string,
  page: FirewallLogPage,
  live: boolean,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      "nodes",
      nodeName,
      "firewall",
      "log",
      page,
    ],
    queryFn: () =>
      readFirewallLog(
        (params) =>
          apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/firewall/log?${params}`,
        page,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
    refetchInterval: live ? 10_000 : false,
    placeholderData: (prev) => prev,
  });
}

// --- Node Services ---

export interface NodeServiceResponse {
  service: string;
  name: string;
  desc: string;
  state: string;
  /** systemd's unit file state ("enabled", "masked", …), "not-found" when not installed. */
  "unit-state"?: string;
  /** systemd's ActiveState. */
  "active-state"?: string;
}

export function useNodeServices(host: HostRef) {
  return useQuery({
    queryKey: hostQueryKey(host, "services"),
    queryFn: () => apiClient.list<NodeServiceResponse>(hostServicesPath(host)),
    enabled: hostNamed(host),
  });
}

export function useServiceAction(host: HostRef) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ service, action }: { service: string; action: string }) =>
      apiClient.post<{ status: string; upid: string }>(
        hostServiceActionPath(host, service, action),
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: hostQueryKey(host, "services"),
      });
    },
  });
}

// --- Node Syslog ---

export interface SyslogEntryResponse {
  n: number;
  t: string;
}

/**
 * One structured read of a node's journal (pve-manager 9.2.4), as `query` asks.
 * Keyed outside ["clusters", …], which inventory events invalidate: a read is
 * a page the view builds on, and is read again only when `key` changes.
 */
export function useNodeJournal(
  host: HostRef,
  key: readonly unknown[],
  query: () => URLSearchParams,
) {
  return useQuery({
    queryKey: journalKey(host, ...key),
    queryFn: () =>
      apiClient.get<JournalRecords>(hostJournalPath(host, query())),
    enabled: hostNamed(host),
    // A read is a page the view keeps: it follows and pages on from it itself.
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

/**
 * The choices the journal's filters offer, read beside the log so that it never
 * waits for them, and left out when they cannot be read: the identifiers
 * present, and the host's installed services as the units.
 *
 * Never the journal's own list of units (units=1). It holds a session-N.scope
 * for every SSH login the journal goes back to, tens of thousands on a cluster
 * node, and listing them passes the 30 s Proxmox gives a request.
 */
export function useJournalChoices(host: HostRef): {
  identifiers: string[];
  units: string[];
} {
  const once = {
    enabled: hostNamed(host),
    staleTime: Infinity,
    gcTime: 0,
    refetchOnWindowFocus: false,
    retry: false,
  };
  const identifiers = useQuery({
    ...once,
    queryKey: journalKey(host, "identifiers"),
    queryFn: () =>
      apiClient.get<JournalRecords>(
        hostJournalPath(
          host,
          new URLSearchParams({
            structured: "1",
            lastentries: "1",
            identifiers: "1",
          }),
        ),
      ),
  });
  const services = useQuery({
    ...once,
    queryKey: journalKey(host, "services"),
    queryFn: () => apiClient.list<NodeServiceResponse>(hostServicesPath(host)),
  });
  return {
    identifiers: identifiers.data?.identifiers ?? [],
    units: (services.data ?? [])
      .filter((s) => s["unit-state"] !== "not-found")
      .map((s) => serviceUnit(s.service)),
  };
}

/**
 * The journal's query key. A node's sits outside ["clusters", …], which
 * inventory events invalidate; a PBS server's under pbsHostKey already is.
 */
function journalKey(host: HostRef, ...rest: readonly unknown[]) {
  return host.kind === "pve-node"
    ? ["node-journal", host.clusterId, host.node, ...rest]
    : hostQueryKey(host, "journal", ...rest);
}

/**
 * The further reads the journal view makes as it follows the newest lines and
 * pages back, one at a time.
 */
export function useNodeJournalReader(host: HostRef) {
  const queryClient = useQueryClient();
  const stable = useStableHost(host);
  return useCallback(
    (query: URLSearchParams) =>
      queryClient.query({
        queryKey: journalKey(stable, "read", query.toString()),
        queryFn: () =>
          apiClient.get<JournalRecords>(hostJournalPath(stable, query)),
        staleTime: 0,
        gcTime: 0,
      }),
    [queryClient, stable],
  );
}

export function useNodeSyslog(
  host: HostRef,
  params?: {
    start?: number | undefined;
    limit?: number | undefined;
    service?: string | undefined;
    since?: string | undefined;
    until?: string | undefined;
  },
) {
  const searchParams = new URLSearchParams();
  if (params?.start !== undefined)
    searchParams.set("start", String(params.start));
  if (params?.limit !== undefined)
    searchParams.set("limit", String(params.limit));
  if (params?.service) searchParams.set("service", params.service);
  if (params?.since) searchParams.set("since", params.since);
  if (params?.until) searchParams.set("until", params.until);

  return useQuery({
    queryKey: hostQueryKey(host, "syslog", params),
    queryFn: () =>
      apiClient.page<SyslogEntryResponse>(hostSyslogPath(host, searchParams)),
    enabled: hostNamed(host),
    staleTime: 30_000,
    placeholderData: (prev) => prev,
  });
}

// --- Node DNS/Time/Power Management ---

export interface NodeDNSResponse {
  search: string;
  dns1: string;
  dns2: string;
  dns3: string;
}

export interface NodeTimeResponse {
  timezone: string;
  time: number;
  localtime: number;
}

/**
 * The mutation key of a node's save of one of its settings, "dns" or "time". The
 * node page reads it (useIsMutating) to hold Edit while one is pending: the
 * dialog that made the save can be dismissed with the write still in flight, and
 * a read made before it lands is a read of the old setting.
 */
export function nodeSettingSaveKey(
  clusterId: string,
  nodeName: string,
  setting: "dns" | "time",
) {
  return ["clusters", clusterId, "nodes", nodeName, setting, "save"] as const;
}

/**
 * Reads a node's live DNS settings: what the node holds now, where the node
 * list's own DNS fields are the collector's stored copy.
 */
export function useNodeDNS(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "dns"],
    queryFn: () =>
      apiClient.get<NodeDNSResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/dns`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useSetNodeDNS(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationKey: nodeSettingSaveKey(clusterId, nodeName, "dns"),
    mutationFn: (params: {
      search: string;
      dns1: string;
      dns2: string;
      dns3: string;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/dns`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes", nodeName, "dns"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}

/**
 * Reads a node's timezone and clock from the node itself. The timezone the node
 * list carries is the collector's stored copy of it: empty when the collector's
 * last read of the node failed, and behind a change until its next sync. This
 * is what the node has now.
 */
export function useNodeTime(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "time"],
    queryFn: () =>
      apiClient.get<NodeTimeResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/time`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

export function useSetNodeTimezone(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationKey: nodeSettingSaveKey(clusterId, nodeName, "time"),
    mutationFn: (params: { timezone: string }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/time`,
        params,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes", nodeName, "time"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}

/**
 * `errorsShownByCaller`: the caller shows a failure itself and settles it
 * through useSaveOutcome, so the app's error toast stays out of it. Left
 * false, the toast reports it.
 */
export function useShutdownNode(
  clusterId: string,
  nodeName: string,
  errorsShownByCaller = false,
) {
  const queryClient = useQueryClient();
  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: () =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/shutdown`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}

export function useRebootNode(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: () =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/reboot`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}

/**
 * Enter (enable=true) or exit (enable=false) HA node maintenance via SSH.
 * `errorsShownByCaller` as for useShutdownNode.
 */
export function useSetNodeMaintenance(
  clusterId: string,
  nodeName: string,
  errorsShownByCaller = false,
) {
  const queryClient = useQueryClient();
  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: (enable: boolean) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/maintenance`,
        { enable },
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}

/** The cluster's containers (view:container), the same rows as the guest list's. */
export function useClusterContainers(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "containers"],
    queryFn: () =>
      apiClient.list<VMResponse>(
        apiPath`/api/v1/clusters/${clusterId}/containers`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

export function useClusterVMs(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "vms"],
    queryFn: () =>
      apiClient.list<VMResponse>(apiPath`/api/v1/clusters/${clusterId}/vms`),
    enabled: clusterId.length > 0,
    refetchInterval, // WS events handle immediate updates
  });
}

/** Result of asking the server to re-verify and re-pin a cluster certificate. */
export interface VerifyCertificateResult {
  fingerprint: string;
  updated: boolean;
  message: string;
}

/**
 * Re-pins a cluster to the certificate its endpoint currently serves.
 *
 * The server refuses unless a live TLS handshake and the cluster's own report
 * of that node agree, so this is a one-click repair for a rotated certificate
 * rather than a blanket "trust whatever is there" — see VerifyCertificate in
 * internal/api/handlers/clusters.go.
 */
export function useVerifyClusterCertificate(clusterId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.post<VerifyCertificateResult>(
        apiPath`/api/v1/clusters/${clusterId}/verify-certificate`,
        {},
      ),
    onSuccess: () => {
      // The cluster row carries the health issue that drives the banner, so
      // refetching is what makes the warning disappear once it is repaired.
      void queryClient.invalidateQueries({ queryKey: ["clusters"] });
    },
  });
}

/**
 * Filename the server asked us to save a download as.
 *
 * Only the plain `filename="..."` form is read, because that is the only form
 * our handlers emit. Anything else falls back to the caller's own name rather
 * than letting a response header pick a name on disk — the server already
 * sanitises it, and this is the cheap second check.
 */
function filenameFromDisposition(header: string | null): string {
  if (!header) return "";
  const name = /filename="([^"]+)"/.exec(header)?.[1] ?? "";
  if (
    !name ||
    name.includes("/") ||
    name.includes("\\") ||
    name.includes("..")
  ) {
    return "";
  }
  return name;
}

/**
 * Downloads a node's `pvereport` support bundle and hands it to the browser.
 *
 * A mutation rather than a query: it is an imperative action with a side
 * effect (a file lands in Downloads), it is expensive enough that Proxmox
 * takes tens of seconds to assemble one, and caching the result would pin
 * megabytes of text in memory for no benefit.
 *
 * apiClient is bypassed deliberately — it decodes JSON, and this endpoint
 * answers with plain text plus the Content-Disposition that names the file.
 */
export function useDownloadNodeReport(clusterId: string, nodeName: string) {
  return useMutation({
    mutationFn: async () => {
      const res = await apiFetch(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/report`,
        { credentials: "same-origin" },
      );
      if (!res.ok) {
        throw new Error(
          res.status === 403
            ? "You do not have permission to download this report."
            : `Failed to generate the report (HTTP ${String(res.status)}).`,
        );
      }

      const blob = await res.blob();
      const link = document.createElement("a");
      link.href = URL.createObjectURL(blob);
      link.download =
        filenameFromDisposition(res.headers.get("Content-Disposition")) ||
        `nexara-report-${nodeName}.txt`;
      link.click();
      URL.revokeObjectURL(link.href);
    },
  });
}

/** One temperature the node's kernel exposes, as read from its hwmon tree. */
export interface NodeSensorReading {
  /** hwmon chip name, e.g. "coretemp" or "nvme". */
  chip: string;
  /** hwmon directory, e.g. "hwmon2" — the only thing separating two devices
   * that share a chip name, which is normal for multiple NVMe drives. */
  device: string;
  /** Stable identity within the device, e.g. "temp1". Shown when the kernel
   * publishes no label for the sensor. */
  key: string;
  label: string;
  temp_c: number;
  /** tempN_max, when the driver publishes a usable one. */
  high_c?: number;
  /** tempN_crit, when the driver publishes a usable one. */
  crit_c?: number;
}

export interface NodeSensorsResponse {
  items: NodeSensorReading[];
  total: number;
  /** False when the node could not be read at all; `reason` then says why and
   * what to do about it. True with an empty `items` is the other outcome — the
   * node was read and simply exposes no temperature sensors. */
  available: boolean;
  reason?: string;
}

/**
 * Reads a node's hardware temperatures.
 *
 * apiClient.get, not .list: the payload is the standard {items,total} envelope
 * plus the availability fields, and .list would throw those away.
 *
 * The poll matches the server's 60s cache exactly, so an open node page costs
 * at most one SSH session per minute however many people are watching it.
 * TanStack pauses the interval when the tab loses focus, which is what keeps a
 * forgotten background tab from doing this all night.
 */
export function useNodeSensors(
  clusterId: string,
  nodeName: string,
  enabled = true,
) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "sensors"],
    queryFn: () =>
      apiClient.get<NodeSensorsResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/sensors`,
      ),
    enabled: enabled && clusterId.length > 0 && nodeName.length > 0,
    staleTime: 60_000,
    refetchInterval,
  });
}

/** One memory socket as the node's firmware describes it (dmidecode type 17). */
export interface NodeMemoryModule {
  locator: string;
  bank_locator?: string;
  /** 0 when the socket is empty. */
  size_bytes: number;
  type?: string;
  form_factor?: string;
  /** The module's rated speed. */
  speed_mts?: number;
  /** The speed the board runs it at. */
  configured_speed_mts?: number;
  manufacturer?: string;
  part_number?: string;
  rank?: number;
}

export interface NodeMemoryModulesResponse {
  items: NodeMemoryModule[];
  total: number;
  /** "never" before the first read, else what the newest attempt found. A
   * failed attempt keeps the last good read, so read_at and items can sit
   * beside "unavailable" or "error", with reason saying what went wrong. */
  status: "never" | "ok" | "unavailable" | "error";
  reason?: string;
  attempted_at?: string;
  read_at?: string;
  installed_bytes: number;
  slots_used: number;
  slots_total: number;
  /** The firmware's own figure, which boards often misstate. */
  max_capacity_bytes: number;
  ecc?: string;
  /** The memory the node's kernel reports. A firmware table listing less is
   * incomplete: a virtual node's hot-plugged memory is in no DIMM table. */
  node_mem_total: number;
  /** Whether the server reads nodes daily; when false only Read now does. */
  auto_read: boolean;
}

const nodeMemoryKey = (clusterId: string, nodeName: string) => [
  "clusters",
  clusterId,
  "nodes",
  nodeName,
  "memory-modules",
];

/**
 * A node's last memory DIMM read. Fetching it never dials the node: the server
 * reads each node daily and on Read now. apiClient.get, not .list: the envelope
 * carries the read's summary and state on top of the items.
 */
export function useNodeMemoryModules(clusterId: string, nodeName: string) {
  return useQuery({
    queryKey: nodeMemoryKey(clusterId, nodeName),
    queryFn: () =>
      apiClient.get<NodeMemoryModulesResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/memory-modules`,
      ),
    enabled: clusterId.length > 0 && nodeName.length > 0,
  });
}

/** Reads the node's memory layout now, over SSH as root, and stores it. */
export function useRefreshNodeMemoryModules(
  clusterId: string,
  nodeName: string,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.post<NodeMemoryModulesResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/memory-modules/refresh`,
      ),
    onSuccess: (data) => {
      queryClient.setQueryData(nodeMemoryKey(clusterId, nodeName), data);
    },
  });
}
