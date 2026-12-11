import { reportsNoCeph } from "@/features/clusters/lib/ceph-absent";
import { retryUnlessClientError } from "@/lib/query-client";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type {
  CephStatus,
  CephFlagsResponse,
  CephOSD,
  CephOSDAction,
  CephOSDActionResponse,
  CephOSDDetails,
  CephOSDDeviceType,
  CephOSDLVInfo,
  CephOSDPreflight,
  CephPool,
  CephPoolActionResponse,
  CephPoolDefaults,
  CephPoolStatus,
  CephMon,
  CephMgr,
  CephMetadata,
  CephMDS,
  CephServiceAction,
  CephServiceActionResponse,
  CephServiceKind,
  CephFS,
  CephFSActionResponse,
  CephConfigEntry,
  CephConfigText,
  CephLogResponse,
  CephCrushRule,
  CephClusterMetric,
  CreatePoolRequest,
  UpdatePoolRequest,
} from "../types/ceph";
import { useRefreshInterval } from "@/lib/refresh-interval";

// --- Live Proxmox data ---

export function useCephStatus(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "status"],
    queryFn: () =>
      apiClient.get<CephStatus>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/status`,
      ),
    enabled: clusterId.length > 0,
    // "This cluster has no Ceph" is Proxmox's settled answer, relayed as a
    // 502: asking again, at once or every minute, only repeated it, and each
    // time the browser logged a failed request on the cluster's page.
    retry: (failureCount, error) =>
      !reportsNoCeph(error) && retryUnlessClientError(failureCount, error),
    refetchInterval: (query) =>
      reportsNoCeph(query.state.error) ? false : refetchInterval,
  });
}

export function useCephOSDs(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "osds"],
    queryFn: () =>
      apiClient.list<CephOSD>(apiPath`/api/v1/clusters/${clusterId}/ceph/osds`),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

/**
 * `fresh` reads the list again whenever a consumer mounts, for a picker that
 * must not offer a pool destroyed since the list was cached.
 */
export function useCephPools(clusterId: string, fresh = false) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    ...(fresh ? { staleTime: 0 } : {}),
    queryKey: ["clusters", clusterId, "ceph", "pools"],
    queryFn: () =>
      apiClient.list<CephPool>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/pools`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

/**
 * One pool's settings, read afresh whenever a dialog asks: the pool Edit
 * dialog works out its change against this read, never a cached one.
 */
export function useCephPoolStatus(clusterId: string, poolName: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "pools", poolName, "status"],
    queryFn: () =>
      apiClient.get<CephPoolStatus>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/pools/${poolName}/status`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 0,
    gcTime: 0,
  });
}

/**
 * The cluster's default pool size and min. size, read as the Create dialog
 * opens, as Proxmox's does; not retried, since the dialog has its own fallback.
 */
export function useCephPoolDefaults(clusterId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "pool-defaults"],
    queryFn: () =>
      apiClient.get<CephPoolDefaults>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/pool-defaults`,
      ),
    enabled: enabled && clusterId.length > 0,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}

export function useCephMonitors(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "monitors"],
    queryFn: () =>
      apiClient.list<CephMon>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/monitors`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

/** Ceph's metadata, the Services panel's versions and hosts. */
export function useCephMetadata(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "metadata"],
    queryFn: () =>
      apiClient.get<CephMetadata>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/metadata`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

export function useCephManagers(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "managers"],
    queryFn: () =>
      apiClient.list<CephMgr>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/managers`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

export function useCephMDS(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "mds"],
    queryFn: () =>
      apiClient.list<CephMDS>(apiPath`/api/v1/clusters/${clusterId}/ceph/mds`),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

export function useCephFS(clusterId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "fs"],
    queryFn: () =>
      apiClient.list<CephFS>(apiPath`/api/v1/clusters/${clusterId}/ceph/fs`),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

export function useCephCrushRules(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "rules"],
    queryFn: () =>
      apiClient.list<CephCrushRule>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/rules`,
      ),
    enabled: clusterId.length > 0,
  });
}

// --- DB metrics ---

export function useCephMetrics(clusterId: string, timeframe: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "metrics", timeframe],
    queryFn: () =>
      apiClient.list<CephClusterMetric>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/metrics?timeframe=${timeframe}`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

// --- Mutations ---

interface CreatePoolParams {
  clusterId: string;
  body: CreatePoolRequest;
}

export function useCreateCephPool() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, body }: CreatePoolParams) =>
      apiClient.post<CephPoolActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/pools`,
        body,
      ),
    onSuccess: (_data, variables) => {
      invalidatePoolsAfterSettle(queryClient, variables.clusterId);
    },
  });
}

interface UpdatePoolParams {
  clusterId: string;
  poolName: string;
  body: UpdatePoolRequest;
}

export function useUpdateCephPool() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, poolName, body }: UpdatePoolParams) =>
      apiClient.put<CephPoolActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/pools/${poolName}`,
        body,
      ),
    onSuccess: (_data, variables) => {
      invalidatePoolsAfterSettle(queryClient, variables.clusterId);
    },
  });
}

/**
 * Refetches the pool list twice: once now, and once after the Proxmox worker
 * has had time to finish. Pool create and delete are dispatched as tasks, so
 * the immediate refetch still reads pre-task state — on its own it shows a
 * freshly created pool as absent, and a deleted one as still present, until
 * the 60s poll catches up.
 */
function invalidatePoolsAfterSettle(
  queryClient: ReturnType<typeof useQueryClient>,
  clusterId: string,
) {
  const invalidate = () =>
    queryClient.invalidateQueries({
      queryKey: ["clusters", clusterId, "ceph", "pools"],
    });
  void invalidate();
  setTimeout(() => void invalidate(), POOL_SETTLE_MS);
}

/** Roughly how long Proxmox takes to create, change or destroy a Ceph pool. */
const POOL_SETTLE_MS = 5000;

/**
 * Fetches the redundancy assessment for an OSD action. Kept out of the cache
 * (staleTime 0) because it is read at the moment the operator opens the confirm
 * dialog and a stale up/in count is exactly what it exists to prevent.
 */
export function useCephOSDPreflight(
  clusterId: string,
  osdId: number,
  action: CephOSDAction,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      "ceph",
      "osds",
      osdId,
      "preflight",
      action,
    ],
    queryFn: () =>
      apiClient.get<CephOSDPreflight>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/osds/${osdId}/preflight?action=${action}`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}

/** One OSD's details, read from its own host when the dialog opens. */
export function useCephOSDDetails(clusterId: string, osdId: number) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "osds", osdId, "metadata"],
    queryFn: () =>
      apiClient.get<CephOSDDetails>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/osds/${osdId}/metadata`,
      ),
    staleTime: 0,
    retry: false,
  });
}

/** The logical volume behind one device, read on request. */
export function useCephOSDLVInfo(
  clusterId: string,
  osdId: number,
  device: CephOSDDeviceType,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "osds", osdId, "lv-info", device],
    queryFn: () =>
      apiClient.get<CephOSDLVInfo>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/osds/${osdId}/lv-info?type=${device}`,
      ),
    enabled,
    staleTime: 0,
    retry: false,
  });
}

interface OSDScrubParams {
  clusterId: string;
  osdId: number;
  deep: boolean;
}

/** Scrub one OSD; Proxmox answers at once and the scrub runs in Ceph. */
export function useCephOSDScrub() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, osdId, deep }: OSDScrubParams) =>
      apiClient.post<CephOSDActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/osds/${osdId}/scrub`,
        deep ? { deep: true } : {},
      ),
  });
}

interface OSDActionParams {
  clusterId: string;
  osdId: number;
  action: CephOSDAction;
  /** Stop and restart only: go ahead although Ceph says it is not safe, or could not be asked. */
  overrideCephSafety?: boolean;
}

export function useCephOSDAction() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      osdId,
      action,
      overrideCephSafety,
    }: OSDActionParams) =>
      apiClient.post<CephOSDActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/osds/${osdId}/${action}`,
        overrideCephSafety === true ? { override_ceph_safety: true } : {},
      ),
    onSuccess: (data, variables) => {
      const invalidate = () =>
        queryClient.invalidateQueries({
          queryKey: ["clusters", variables.clusterId, "ceph"],
        });

      // Membership changes are applied by the time the request returns.
      void invalidate();

      // Daemon actions only return a dispatched UPID, so the refetch above
      // still reads pre-action state. Without a second pass the row keeps its
      // stale Up badge until the 60s poll and the menu re-offers the action
      // that is already in flight — an easy way to dispatch a second stop.
      if (data.upid !== undefined && data.upid !== "") {
        setTimeout(() => void invalidate(), DAEMON_SETTLE_MS);
      }
    },
  });
}

interface ServiceActionParams {
  clusterId: string;
  kind: CephServiceKind;
  name: string;
  action: CephServiceAction;
  /** Stop, restart or destroy of a monitor or metadata server: go ahead although Ceph says it is not safe. */
  overrideCephSafety?: boolean;
}

/**
 * Start, stop, restart or destroy one monitor, manager or metadata server.
 * Destroy is a DELETE, whose override travels in the query as DELETE's do.
 */
export function useCephServiceAction() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      kind,
      name,
      action,
      overrideCephSafety,
    }: ServiceActionParams) =>
      action === "destroy"
        ? apiClient.delete<CephServiceActionResponse>(
            apiPath`/api/v1/clusters/${clusterId}/ceph/${kind}/${name}?${queryParams(
              { override_ceph_safety: overrideCephSafety ? "true" : undefined },
            )}`,
          )
        : apiClient.post<CephServiceActionResponse>(
            apiPath`/api/v1/clusters/${clusterId}/ceph/${kind}/${name}/${action}`,
            overrideCephSafety === true ? { override_ceph_safety: true } : {},
          ),
    onSuccess: (_data, variables) => {
      const invalidate = () =>
        queryClient.invalidateQueries({
          queryKey: ["clusters", variables.clusterId, "ceph"],
        });
      // The answer is a dispatched task: read again once the daemon has settled.
      void invalidate();
      setTimeout(() => void invalidate(), DAEMON_SETTLE_MS);
    },
  });
}

interface CreateServiceParams {
  clusterId: string;
  kind: CephServiceKind;
  /** The node the daemon is made on. */
  node: string;
  /** A metadata server's id; the others take the node's name. */
  name?: string | undefined;
}

/** Create a monitor, manager or metadata server on a node. */
export function useCreateCephService() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, kind, node, name }: CreateServiceParams) =>
      apiClient.post<CephServiceActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/${kind}`,
        name === undefined ? { node } : { node, name },
      ),
    onSuccess: (_data, variables) => {
      const invalidate = () =>
        queryClient.invalidateQueries({
          queryKey: ["clusters", variables.clusterId, "ceph"],
        });
      void invalidate();
      setTimeout(() => void invalidate(), DAEMON_SETTLE_MS);
    },
  });
}

/** Roughly how long a Ceph OSD daemon takes to report its new state. */
const DAEMON_SETTLE_MS = 5000;

interface DeletePoolParams {
  clusterId: string;
  poolName: string;
  /** Also remove the storages Proxmox manages for the pool, as its Destroy does. */
  removeStorages: boolean;
}

export function useDeleteCephPool() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, poolName, removeStorages }: DeletePoolParams) => {
      // Sent only when ticked; Proxmox's own default is 0.
      const flags = queryParams({
        remove_storages: removeStorages ? 1 : undefined,
      });
      return apiClient.delete<CephPoolActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/pools/${poolName}?${flags}`,
      );
    },
    onSuccess: (_data, variables) => {
      invalidatePoolsAfterSettle(queryClient, variables.clusterId);
    },
  });
}

// --- Health-check mutes ---

interface HealthMuteParams {
  clusterId: string;
  code: string;
  /** false unmutes; ttl and sticky then stay unsent. */
  value: boolean;
  ttl?: string;
  sticky?: boolean;
}

export function useCephHealthMute() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, code, value, ttl, sticky }: HealthMuteParams) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/ceph/health-mute/${code}`,
        value
          ? {
              value,
              ...(ttl !== undefined && ttl !== "" ? { ttl } : {}),
              ...(sticky === true ? { sticky } : {}),
            }
          : { value },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "ceph", "status"],
      });
    },
  });
}

// --- Global OSD flags ---

/** Read afresh whenever the Global flags dialog opens: it works out its change against this read. */
export function useCephFlags(clusterId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "flags"],
    queryFn: () =>
      apiClient.get<CephFlagsResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/flags`,
      ),
    enabled: enabled && clusterId.length > 0,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });
}

interface SetFlagsParams {
  clusterId: string;
  /** Only the flags to change, each to the state asked for. */
  flags: Record<string, boolean>;
}

export function useSetCephFlags() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, flags }: SetFlagsParams) =>
      apiClient.put<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/flags`,
        flags,
      ),
    onSuccess: (_data, variables) => {
      const invalidate = () =>
        queryClient.invalidateQueries({
          queryKey: ["clusters", variables.clusterId, "ceph"],
        });
      void invalidate();
      // Proxmox applies the flags in a worker; read the status again after it.
      setTimeout(() => void invalidate(), DAEMON_SETTLE_MS);
    },
  });
}

// --- Rolling restart ---

export type CephBulkType = "mon" | "mgr" | "mds" | "osd";

interface BulkRestartParams {
  clusterId: string;
  type: CephBulkType;
  /** A node's name restarts that node's OSDs only; absent is cluster-wide. */
  node?: string | undefined;
  dryRun: boolean;
  force: boolean;
  onlyOutdated: boolean;
}

/** Proxmox's rolling restart: the plan only for a dry run, else the daemons in turn. */
export function useCephBulkRestart() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      type,
      node,
      dryRun,
      force,
      onlyOutdated,
    }: BulkRestartParams) => {
      // Only what is set is sent: the server leaves an omitted flag at Proxmox's default.
      // dry_run is always sent: the server refuses a body that leaves it out.
      const flags = {
        dry_run: dryRun,
        ...(force ? { force: true } : {}),
        ...(onlyOutdated ? { only_outdated: true } : {}),
      };
      return node === undefined
        ? apiClient.post<{ upid: string }>(
            apiPath`/api/v1/clusters/${clusterId}/ceph/restart-bulk`,
            { service_type: type, ...flags },
          )
        : apiClient.post<{ upid: string }>(
            apiPath`/api/v1/clusters/${clusterId}/ceph/nodes/${node}/restart-bulk`,
            flags,
          );
    },
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "ceph"],
      });
    },
  });
}

// --- Configuration (the server masks credentials) ---

export function useCephConfigRaw(clusterId: string, enabled = true) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "config", "raw"],
    queryFn: () =>
      apiClient.get<CephConfigText>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/config/raw`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}

export function useCephConfigDB(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "config", "db"],
    queryFn: () =>
      apiClient.list<CephConfigEntry>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/config/db`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCephCrushMap(clusterId: string, enabled = true) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "crush"],
    queryFn: () =>
      apiClient.get<CephConfigText>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/crush`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}

/** One page of the Ceph log; `start` undefined asks for the newest page. */
export function useCephLog(
  clusterId: string,
  params: {
    node?: string | undefined;
    start?: number | undefined;
    limit: number;
  },
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ceph", "log", params],
    queryFn: () =>
      apiClient.get<CephLogResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/log?${queryParams(params)}`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 30_000,
    placeholderData: (prev) => prev,
  });
}

interface CreateFSParams {
  clusterId: string;
  /** Proxmox's default, cephfs, when blank. */
  name: string;
  pgNum: number;
  addStorage: boolean;
}

/** Create a CephFS: its pools, then (ticked) a storage of the same name. */
export function useCreateCephFS() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ clusterId, name, pgNum, addStorage }: CreateFSParams) =>
      apiClient.post<CephFSActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/ceph/fs`,
        {
          ...(name === "" ? {} : { name }),
          pg_num: pgNum,
          "add-storage": addStorage,
        },
      ),
    onSuccess: (_data, variables) => {
      // A task: its pools and metadata server settle a while after the answer.
      const invalidate = () =>
        queryClient.invalidateQueries({
          queryKey: ["clusters", variables.clusterId, "ceph"],
        });
      void invalidate();
      setTimeout(() => void invalidate(), POOL_SETTLE_MS);
    },
  });
}
