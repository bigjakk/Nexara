import {
  keepPreviousData,
  useQuery,
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";
import { toast } from "sonner";
import { apiClient, sessionScope, type ListResponse } from "@/lib/api-client";
import { apiPath, keepColons, queryParams } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { pbsTaskLogQueryOptions } from "./pbs-task-queries";
import {
  describeBackupJobRun,
  normalizeBackupJobRun,
  type BackupJobRunWire,
} from "../lib/backup-job-run";
import type {
  BackupArchiveRef,
  BackupCoverageEntry,
  BackupDefaults,
  BackupJob,
  BackupJobParams,
  BackupJobRunResult,
  BackupJobVolumeTree,
  ChangeBackupOwnerRequest,
  CreateVeeamServerRequest,
  DeleteSnapshotRequest,
  GuestPVEArchives,
  PBSDatastore,
  PBSDatastoreMetric,
  PBSDatastoreRRDEntry,
  PBSNodeStatusResponse,
  PBSDatastoreStatus,
  PBSPruneJob,
  PBSPruneRequest,
  PBSPruneResult,
  PBSServer,
  PBSSnapshot,
  PBSSyncJob,
  PBSTask,
  PBSVerifyJob,
  PVEBackupArchiveListed,
  PVEBackupStorage,
  ProtectSnapshotRequest,
  PruneExecution,
  PruneMark,
  PruneRequest,
  RestoreArchiveRequest,
  RestoreRequest,
  ScheduleEvent,
  SnapshotIdentityRef,
  TriggerBackupRequest,
  UpdateSnapshotNotesRequest,
  UpdateVeeamServerRequest,
  VeeamBackupObject,
  VeeamGuestProtection,
  VeeamInfrastructureGuest,
  VeeamJob,
  VeeamOrphanedObject,
  VeeamCluster,
  VeeamProbeResult,
  VeeamRepository,
  VeeamRepositoryMetric,
  VeeamRestorePoint,
  VeeamServer,
  VeeamSession,
  VeeamSessionLogRecord,
  VeeamTaskSession,
} from "../types/backup";
import { useRefreshInterval } from "@/lib/refresh-interval";

// --- PBS Server Queries ---

export function usePBSServers(enabled = true) {
  return useQuery({
    queryKey: ["pbs-servers"],
    queryFn: () => apiClient.list<PBSServer>(apiPath`/api/v1/pbs-servers`),
    enabled,
  });
}

// --- Datastore Queries (live proxy) ---

export function usePBSDatastores(pbsId: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores"],
    queryFn: () =>
      apiClient.list<PBSDatastore>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores`,
      ),
    enabled: pbsId.length > 0,
  });
}

export function usePBSDatastoreStatus(pbsId: string) {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", "status"],
    queryFn: () =>
      apiClient.list<PBSDatastoreStatus>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/status`,
      ),
    enabled: pbsId.length > 0,
    refetchInterval,
  });
}

// --- Snapshot Queries (DB-backed) ---

export function usePBSSnapshots(
  pbsId: string,
  datastore?: string,
  enabled = true,
) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "snapshots", datastore ?? "all"],
    queryFn: () =>
      apiClient.list<PBSSnapshot>(
        apiPath`/api/v1/pbs-servers/${pbsId}/snapshots?${queryParams({ datastore: datastore || undefined })}`,
      ),
    enabled: enabled && pbsId.length > 0,
  });
}

// --- Snapshot by Backup ID (cross-server, for VM detail pages) ---

/** A guest's backups, and whether the cluster's storages could be read. */
export interface GuestBackups {
  items: PBSSnapshot[];
  total: number;
  /**
   * The cluster's storages could not be read from Proxmox, so these are the
   * snapshots on the PBS servers attached to the cluster, unchecked.
   */
  storage_unread?: boolean;
}

/**
 * A guest's PBS snapshots: PBS groups them by VMID alone, so the server keeps
 * only those on a datastore one of this cluster's PBS storages reads.
 */
export function usePBSSnapshotsByBackupID(clusterId: string, backupId: string) {
  return useQuery({
    queryKey: ["pbs-snapshots", clusterId, backupId],
    queryFn: () =>
      apiClient.get<GuestBackups>(
        apiPath`/api/v1/clusters/${clusterId}/pbs-snapshots?backup_id=${backupId}`,
      ),
    enabled: clusterId.length > 0 && backupId.length > 0,
  });
}

// --- Sync Job Queries (DB-backed) ---

export function usePBSSyncJobs(pbsId: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "sync-jobs"],
    queryFn: () =>
      apiClient.list<PBSSyncJob>(
        apiPath`/api/v1/pbs-servers/${pbsId}/sync-jobs`,
      ),
    enabled: pbsId.length > 0,
  });
}

// --- Verify Job Queries (DB-backed) ---

export function usePBSVerifyJobs(pbsId: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "verify-jobs"],
    queryFn: () =>
      apiClient.list<PBSVerifyJob>(
        apiPath`/api/v1/pbs-servers/${pbsId}/verify-jobs`,
      ),
    enabled: pbsId.length > 0,
  });
}

// --- Task Queries (live proxy) ---

export function usePBSTasks(pbsId: string) {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "tasks"],
    queryFn: () =>
      apiClient.list<PBSTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks?limit=${PBS_TASK_PAGE_SIZE}`,
      ),
    enabled: pbsId.length > 0,
    refetchInterval, // WS pbs_change events handle real-time; this is a fallback
  });
}

/** How many tasks one page of the Tasks screen asks PBS for. */
export const PBS_TASK_PAGE_SIZE = 50;

/** What PBS filters its task list by; every field is sent only when set. */
export interface PBSTaskFilters {
  /** Unix seconds. */
  since?: number | undefined;
  until?: number | undefined;
  store?: string | undefined;
  typefilter?: string | undefined;
  userfilter?: string | undefined;
  /** One of ok, warning, error and unknown. */
  statusfilter?: string | undefined;
  running?: boolean | undefined;
}

/** One page of the server's tasks, filtered and paged by PBS itself. `total`
 *  is PBS's paging figure, so more rows exist while it is above the offset plus
 *  the rows shown. */
export function usePBSTaskPage(
  pbsId: string,
  filters: PBSTaskFilters,
  start: number,
) {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "tasks", "page", filters, start],
    queryFn: () =>
      apiClient.page<PBSTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks?${queryParams({
          limit: PBS_TASK_PAGE_SIZE,
          start: start > 0 ? start : undefined,
          since: filters.since,
          until: filters.until,
          store: filters.store,
          typefilter: filters.typefilter,
          userfilter: filters.userfilter,
          statusfilter: filters.statusfilter,
          running: filters.running ? "1" : undefined,
        })}`,
      ),
    enabled: pbsId.length > 0,
    placeholderData: keepPreviousData,
    refetchInterval,
  });
}

/** Stop a running PBS task. PBS lets the token stop only its own tasks unless
 *  it holds Sys.Modify on /system/tasks, and the failure toast says so. */
export function useStopPBSTask() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ pbsId, upid }: { pbsId: string; upid: string }) =>
      apiClient.post<{ upid: string; status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks/${upid}/stop`,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "tasks"],
      });
    },
  });
}

/** The PBS server's version and, when its token may see it, its host status. */
export function usePBSNodeStatus(pbsId: string) {
  const refetchInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "node-status"],
    queryFn: () =>
      apiClient.get<PBSNodeStatusResponse>(
        apiPath`/api/v1/pbs-servers/${pbsId}/node-status`,
      ),
    enabled: pbsId.length > 0,
    refetchInterval,
  });
}

// --- Metric Queries (DB-backed) ---

export function usePBSDatastoreMetrics(
  pbsId: string,
  timeframe: string = "latest",
) {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "metrics", timeframe],
    queryFn: () =>
      apiClient.list<PBSDatastoreMetric>(
        apiPath`/api/v1/pbs-servers/${pbsId}/metrics?timeframe=${timeframe}`,
      ),
    enabled: pbsId.length > 0,
    refetchInterval: timeframe === "latest" ? refetchInterval : false,
  });
}

// --- Datastore RRD (live proxy) ---

export function usePBSDatastoreRRD(
  pbsId: string,
  store: string,
  timeframe: string = "hour",
  cf: string = "AVERAGE",
) {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "rrd", timeframe, cf],
    queryFn: () =>
      apiClient.list<PBSDatastoreRRDEntry>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/rrd?timeframe=${timeframe}&cf=${cf}`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
    refetchInterval,
  });
}

// --- Mutations ---

/**
 * A snapshot or group action's request names its namespace only when it is not
 * the root, the namespace PBS takes when none is named.
 */
function namingNamespace<T extends { ns?: string }>(body: T): T {
  if (body.ns !== undefined && body.ns !== "") return body;
  const rest = { ...body };
  delete rest.ns;
  return rest;
}

export function useTriggerGC() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ pbsId, store }: { pbsId: string; store: string }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/gc`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "tasks"],
      });
    },
  });
}

/**
 * `errorsShownByCaller`: the caller shows a failure itself and settles it
 * through useSaveOutcome, so the app's error toast stays out of it. Left
 * false, the toast reports it.
 */
export function useDeleteSnapshot(errorsShownByCaller = false) {
  const queryClient = useQueryClient();

  return useMutation({
    ...(errorsShownByCaller ? errorsHandledLocally : {}),
    mutationFn: ({
      pbsId,
      store,
      body,
    }: {
      pbsId: string;
      store: string;
      body: DeleteSnapshotRequest;
    }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/snapshots`,
        namingNamespace(body),
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "snapshots"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "tasks"],
      });
      void queryClient.invalidateQueries({
        queryKey: ["pbs-snapshots"],
      });
    },
  });
}

export function useRunSyncJob() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ pbsId, jobId }: { pbsId: string; jobId: string }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/sync-jobs/${jobId}/run`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "tasks"],
      });
    },
  });
}

export function useRunVerifyJob() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ pbsId, jobId }: { pbsId: string; jobId: string }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/verify-jobs/${jobId}/run`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "tasks"],
      });
    },
  });
}

export function useRestoreBackup() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      body,
    }: {
      clusterId: string;
      body: RestoreRequest;
    }) =>
      apiClient.post<{ upid: string; status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/restore`,
        body,
      ),
  });
}

interface CreatePBSServerRequest {
  name: string;
  api_url: string;
  token_id: string;
  token_secret: string;
  tls_fingerprint: string;
  cluster_id: string | null;
  allow_private_address?: boolean;
}

export function useCreatePBSServer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (req: CreatePBSServerRequest) =>
      apiClient.post<PBSServer>(apiPath`/api/v1/pbs-servers`, req),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["pbs-servers"] });
    },
  });
}

export function useDeletePBSServer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (pbsId: string) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["pbs-servers"] });
    },
  });
}

interface UpdatePBSServerRequest {
  name?: string;
  api_url?: string;
  token_id?: string;
  token_secret?: string;
  tls_fingerprint?: string;
  cluster_id?: string;
  allow_private_address?: boolean;
}

export function useUpdatePBSServer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    // `id` is destructured OUT of the payload on purpose, not for tidiness:
    // the endpoint declares it as a PATH parameter, so the server rejects it
    // in the body with "id: must be sent in the request path". The edit
    // dialog builds its object with `id` included, so passing the whole
    // thing through would 400 every PBS edit.
    mutationFn: ({ id, ...body }: UpdatePBSServerRequest & { id: string }) =>
      apiClient.put<PBSServer>(apiPath`/api/v1/pbs-servers/${id}`, body),
    onSuccess: (_server, { id }) => {
      void queryClient.invalidateQueries({ queryKey: ["pbs-servers"] });
      // A fixed secret clears "Not authenticated" at once.
      void queryClient.invalidateQueries({ queryKey: pbsHostKey(id) });
    },
  });
}

// --- Phase 1: Snapshot Management ---

/**
 * Gives a backup group to another user or API token, so a storage signing in
 * as it can add to the group.
 */
export function useChangeBackupOwner() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      body,
    }: {
      pbsId: string;
      store: string;
      body: ChangeBackupOwnerRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/groups/owner`,
        namingNamespace(body),
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "snapshots"],
      });
      void queryClient.invalidateQueries({ queryKey: ["pbs-snapshots"] });
    },
  });
}

export function useProtectSnapshot() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      pbsId,
      store,
      body,
    }: {
      pbsId: string;
      store: string;
      body: ProtectSnapshotRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/snapshots/protect`,
        namingNamespace(body),
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "snapshots"],
      });
    },
  });
}

/**
 * A snapshot's whole note. The snapshot list's comment is only its first line,
 * so an editor must start from this, read fresh each time it opens.
 */
export function useSnapshotNotes(
  pbsId: string,
  store: string,
  snap: {
    ns?: string;
    backup_type: string;
    backup_id: string;
    backup_time: number;
  },
) {
  const ns = snap.ns ?? "";
  return useQuery({
    queryKey: [
      "pbs-servers",
      pbsId,
      "snapshot-notes",
      store,
      ns,
      snap.backup_type,
      snap.backup_id,
      snap.backup_time,
    ],
    queryFn: () =>
      apiClient.get<{ comment: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/snapshots/notes?${queryParams({ ns: ns === "" ? undefined : ns, backup_type: snap.backup_type, backup_id: snap.backup_id, backup_time: String(snap.backup_time) })}`,
      ),
    staleTime: 0,
    gcTime: 0,
    enabled: pbsId.length > 0 && store.length > 0,
  });
}

export function useUpdateSnapshotNotes() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      body,
    }: {
      pbsId: string;
      store: string;
      body: UpdateSnapshotNotesRequest;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/snapshots/notes`,
        namingNamespace(body),
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", variables.pbsId, "snapshots"],
      });
    },
  });
}

/** A task's log lines; `total` is the log's whole line count, above the lines
 *  when the log was cut to its last page. */
export function usePBSTaskLog(pbsId: string, upid: string) {
  return useQuery(pbsTaskLogQueryOptions(pbsId, upid));
}

// --- Phase 2: Backup Jobs ---

export function useTriggerBackup() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      body,
    }: {
      clusterId: string;
      body: TriggerBackupRequest;
    }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup`,
        body,
      ),
  });
}

/**
 * What vzdump on the node would use for a backup to the storage, read from
 * Proxmox for each storage a Back up now dialog picks, as Proxmox's own does.
 */
export function useBackupDefaults(
  clusterId: string,
  node: string,
  storage: string,
) {
  return useQuery({
    queryKey: ["backup-defaults", clusterId, node, storage],
    queryFn: () =>
      apiClient.get<BackupDefaults>(
        apiPath`/api/v1/clusters/${clusterId}/backup/defaults?${queryParams({ node, storage })}`,
      ),
    enabled: clusterId !== "" && node !== "" && storage !== "",
    staleTime: 0,
    gcTime: 0,
  });
}

export function useBackupJobs(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "backup-jobs"],
    queryFn: () =>
      apiClient.list<BackupJob>(
        apiPath`/api/v1/clusters/${clusterId}/backup-jobs`,
      ),
    enabled: clusterId.length > 0,
  });
}

/** A job's guests and disks with Proxmox's reasons, read while its Job Detail is open. */
export function useBackupJobVolumes(
  clusterId: string,
  jobId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "backup-jobs", jobId, "volumes"],
    queryFn: () =>
      apiClient.get<BackupJobVolumeTree>(
        apiPath`/api/v1/clusters/${clusterId}/backup-jobs/${keepColons(jobId)}/included-volumes`,
      ),
    enabled: enabled && clusterId !== "" && jobId !== "",
    staleTime: 0,
  });
}

/**
 * The backup jobs that cover one guest, enabled or not, by Proxmox's own rule.
 * Under the cluster's job list key, so a job's change reads it again.
 */
export function useGuestBackupJobs(clusterId: string, vmid: number) {
  return useQuery({
    queryKey: ["clusters", clusterId, "backup-jobs", { vmid }],
    queryFn: () =>
      apiClient.list<BackupJob>(
        apiPath`/api/v1/clusters/${clusterId}/backup-jobs?${queryParams({ vmid })}`,
      ),
    enabled: clusterId.length > 0 && vmid > 0,
    staleTime: 60_000,
  });
}

/** What the Schedule Simulator asked: the schedule and how many times. */
export interface ScheduleAsked {
  schedule: string;
  iterations: number;
}

/**
 * When a schedule fires next, from Proxmox, for the Schedule Simulator: read
 * once one is asked (null until then), and never kept.
 */
export function useScheduleAnalysis(
  clusterId: string,
  asked: ScheduleAsked | null,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "schedule-analyze", asked],
    queryFn: () =>
      apiClient.list<ScheduleEvent>(
        apiPath`/api/v1/clusters/${clusterId}/jobs/schedule-analyze?${queryParams({ schedule: asked?.schedule, iterations: asked?.iterations })}`,
      ),
    enabled: clusterId !== "" && asked !== null,
    staleTime: 0,
    gcTime: 0,
  });
}

export function useCreateBackupJob() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      body,
    }: {
      clusterId: string;
      body: BackupJobParams;
    }) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-jobs`,
        body,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "backup-jobs"],
      });
    },
  });
}

export function useUpdateBackupJob() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      jobId,
      body,
    }: {
      clusterId: string;
      jobId: string;
      body: BackupJobParams;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-jobs/${keepColons(jobId)}`,
        body,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "backup-jobs"],
      });
    },
  });
}

export function useDeleteBackupJob() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ clusterId, jobId }: { clusterId: string; jobId: string }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-jobs/${keepColons(jobId)}`,
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "backup-jobs"],
      });
    },
  });
}

/**
 * Runs a backup job now. The server sends the job to vzdump on each node it
 * runs on, so a 200 can carry failures and unconfirmed nodes beside the tasks
 * that started; each outcome gets its own toast (describeBackupJobRun), and the
 * tasks themselves reach the task list through the server's task events. A run
 * that confirmed no task because a node failed answers an error status, which
 * the global mutation-error toast (lib/query-client.ts) shows — the message
 * names every node and why — so no onError is defined here.
 *
 * The toasts are for the session that started the run, and only while it is the
 * current one. TanStack calls onSuccess whenever the answer lands, after the
 * page is gone and a sign-out with it, and these toasts name the job and the
 * nodes it ran on, and a toast raised after the session ended is shown to
 * whoever is signed in by then. `onMutate` takes the session as the run is
 * submitted and hands it to onSuccess as its context; a run whose session cannot
 * be told is treated as ended, as the other hook-level sites treat one.
 */
export function useRunBackupJob() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: async ({
      clusterId,
      jobId,
    }: {
      clusterId: string;
      jobId: string;
    }): Promise<BackupJobRunResult> =>
      normalizeBackupJobRun(
        await apiClient.post<BackupJobRunWire | null>(
          apiPath`/api/v1/clusters/${clusterId}/backup-jobs/${keepColons(jobId)}/run`,
        ),
      ),
    onMutate: () => sessionScope(),
    // TanStack types the context as always there for onSuccess, and it is once
    // onMutate has run; the parameter says what a run that skipped it would give,
    // so that one is treated as ended and not left to throw.
    onSuccess: (result, variables, ended: (() => boolean) | undefined) => {
      if (ended !== undefined && !ended()) {
        for (const notice of describeBackupJobRun(variables.jobId, result)) {
          if (notice.description != null) {
            toast[notice.level](notice.message, {
              description: notice.description,
            });
          } else {
            toast[notice.level](notice.message);
          }
        }
      }
      void queryClient.invalidateQueries({
        queryKey: ["clusters", variables.clusterId, "backup-jobs"],
      });
    },
  });
}

// --- Phase 3: Prune ---

export function usePruneDatastore() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      pbsId,
      store,
      body,
    }: {
      pbsId: string;
      store: string;
      body: PBSPruneRequest;
    }) =>
      // The server answers with the collection envelope, not a bare array.
      apiClient
        .post<ListResponse<PBSPruneResult>>(
          apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/prune`,
          namingNamespace(body),
        )
        .then((res) => res.items),
    onSuccess: (_data, variables) => {
      if (!variables.body.dry_run) {
        void queryClient.invalidateQueries({
          queryKey: ["pbs-servers", variables.pbsId, "snapshots"],
        });
        void queryClient.invalidateQueries({
          queryKey: ["pbs-servers", variables.pbsId, "tasks"],
        });
      }
    },
  });
}

// --- Datastore Config ---

export { useDatastoreConfig } from "./pbs-datastore-queries";

// --- Prune Jobs ---

/**
 * Prune jobs for one datastore.
 *
 * Separate from useDatastoreConfig because PBS keeps prune schedules outside
 * datastore.cfg; reading only the datastore's own config is what made the
 * config card report "Prune Schedule: Not set" on a datastore that prunes
 * daily.
 *
 * One fetch of the whole job list, narrowed with `select`, rather than a
 * per-store request: the overview renders a card per datastore, and the
 * endpoint reads every job from PBS whatever the filter, so keying on `store`
 * would issue N identical round-trips for N datastores. The API's ?store= is
 * kept for external callers.
 */
export function usePruneJobs(pbsId: string, store: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "prune-jobs"],
    queryFn: () =>
      apiClient.list<PBSPruneJob>(
        apiPath`/api/v1/pbs-servers/${pbsId}/prune-jobs`,
      ),
    select: (jobs: PBSPruneJob[]) => jobs.filter((j) => j.store === store),
    enabled: pbsId.length > 0 && store.length > 0,
    staleTime: 120_000,
  });
}

// --- Backup Coverage ---

export function useBackupCoverage() {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["backup-coverage"],
    queryFn: () =>
      apiClient.list<BackupCoverageEntry>(apiPath`/api/v1/backup-coverage`),
    staleTime: 60_000,
    refetchInterval,
  });
}

/**
 * One guest's coverage across every provider: the Coverage report's own
 * computation, narrowed to the guest, so the tab and the report cannot
 * disagree. Null for a guest the report does not list (a template). Under the
 * "backup-coverage" prefix, so whatever refreshes the report refreshes this.
 */
export function useGuestBackupCoverage(clusterId: string, vmid: number) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["backup-coverage", clusterId, vmid],
    queryFn: async () => {
      const entries = await apiClient.list<BackupCoverageEntry>(
        apiPath`/api/v1/backup-coverage?cluster_id=${clusterId}&vmid=${String(vmid)}`,
      );
      return entries[0] ?? null;
    },
    enabled: clusterId.length > 0 && vmid > 0,
    refetchInterval,
  });
}

// --- Proxmox VE's own backups (the collector's archive inventory) ---

/** One guest's archives on its cluster's backup storages, and the listings. */
export function useGuestPVEArchives(clusterId: string, vmid: number) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["backup-archives", clusterId, vmid],
    queryFn: () =>
      apiClient.get<GuestPVEArchives>(
        apiPath`/api/v1/clusters/${clusterId}/backup-archives?vmid=${String(vmid)}`,
      ),
    enabled: clusterId.length > 0 && vmid > 0,
    refetchInterval,
  });
}

/** Every archive on the clusters the caller can see, for the Backup page. */
export function usePVEBackupArchives() {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["backup-archives", "all"],
    queryFn: () =>
      apiClient.list<PVEBackupArchiveListed>(apiPath`/api/v1/backup-archives`),
    staleTime: 60_000,
    refetchInterval,
  });
}

/** Every list the archive inventory feeds, read again. */
function invalidateArchives(queryClient: QueryClient) {
  for (const queryKey of [
    ["backup-archives"],
    ["backup-storages"],
    ["backup-coverage"],
  ]) {
    void queryClient.invalidateQueries({ queryKey });
  }
}

export function useRestoreBackupArchive() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      body,
    }: {
      clusterId: string;
      body: RestoreArchiveRequest;
    }) =>
      apiClient.post<{ upid: string; status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-archives/restore`,
        body,
      ),
  });
}

/**
 * Deletes an archive as a task, confirmed first with nothing left open, so a
 * failure is the app's toast. The row goes once the collector re-lists the
 * storage after the task.
 */
export function useDeleteBackupArchive() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, volid, node }: BackupArchiveRef) =>
      apiClient.delete<{ upid: string; status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-archives`,
        { volid, node },
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["recent-activity"] });
    },
  });
}

/**
 * An archive's whole note. The lists carry its first line only, so an editor
 * must start from this, read fresh each time it opens.
 */
export function useBackupArchiveNotes(ref: BackupArchiveRef) {
  return useQuery({
    queryKey: ["backup-archive-notes", ref.clusterId, ref.node, ref.volid],
    queryFn: () =>
      apiClient.get<{ notes: string }>(
        apiPath`/api/v1/clusters/${ref.clusterId}/backup-archives/notes?${queryParams({ volid: ref.volid, node: ref.node })}`,
      ),
    staleTime: 0,
    gcTime: 0,
  });
}

/** A prune's dry run, asked for from its dialog, which shows a failure itself. */
export function usePreviewPrune() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      req,
    }: {
      clusterId: string;
      req: PruneRequest;
    }) =>
      apiClient.list<PruneMark>(
        apiPath`/api/v1/clusters/${clusterId}/backup-archives/prune?${queryParams({ ...req })}`,
      ),
  });
}

/**
 * The prune as a task. Its archives leave the lists once the collector lists
 * the storage again after the task.
 */
export function usePruneBackups() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      req,
    }: {
      clusterId: string;
      req: PruneExecution;
    }) =>
      apiClient.delete<{ upid: string; status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-archives/prune`,
        req,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["recent-activity"] });
    },
  });
}

/** The guest configuration a backup holds, read from Proxmox each time it opens. */
export function useBackupArchiveConfig(ref: BackupArchiveRef, enabled = true) {
  return useQuery({
    queryKey: ["backup-archive-config", ref.clusterId, ref.node, ref.volid],
    queryFn: () =>
      apiClient.get<{ config: string }>(
        apiPath`/api/v1/clusters/${ref.clusterId}/backup-archives/config?${queryParams({ volid: ref.volid, node: ref.node })}`,
      ),
    enabled,
    staleTime: 0,
    gcTime: 0,
  });
}

/**
 * The uid of the guest a PBS snapshot is a backup of (null when it has none),
 * read from Proxmox through the storage a restore on ref.targetNode reads it
 * through.
 */
export function useSnapshotIdentity(
  ref: SnapshotIdentityRef,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["pbs-snapshot-identity", ref],
    queryFn: () =>
      apiClient.get<{ uid: string | null }>(
        apiPath`/api/v1/clusters/${ref.clusterId}/pbs-snapshots/identity?${queryParams(
          {
            pbs_server_id: ref.pbsServerId,
            datastore: ref.datastore,
            ns: ref.ns === "" ? undefined : ref.ns,
            backup_type: ref.backupType,
            backup_id: ref.backupId,
            backup_time: ref.backupTime,
            target_node: ref.targetNode,
          },
        )}`,
      ),
    enabled,
    staleTime: 0,
    gcTime: 0,
  });
}

export function useUpdateBackupArchiveNotes() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ ref, notes }: { ref: BackupArchiveRef; notes: string }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${ref.clusterId}/backup-archives/notes`,
        { volid: ref.volid, node: ref.node, notes },
      ),
    onSuccess: () => {
      invalidateArchives(queryClient);
    },
  });
}

/** A menu action with nothing open: a failure is the app's toast. */
export function useSetBackupArchiveProtected() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      ref,
      protected: isProtected,
    }: {
      ref: BackupArchiveRef;
      protected: boolean;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${ref.clusterId}/backup-archives/protected`,
        { volid: ref.volid, node: ref.node, protected: isProtected },
      ),
    onSuccess: () => {
      invalidateArchives(queryClient);
    },
  });
}

/**
 * Lists a cluster's backup storages now. The server waits up to 45 seconds
 * and answers "listing" when the pass outlives that; it ends on its own, and
 * its event updates the lists.
 */
export function useRefreshBackupArchives() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (clusterId: string) =>
      apiClient.post<{ status: "listed" | "listing"; changed?: boolean }>(
        apiPath`/api/v1/clusters/${clusterId}/backup-archives/refresh`,
      ),
    onSuccess: () => {
      invalidateArchives(queryClient);
    },
  });
}

/** Every backup storage listing on the clusters the caller can see. */
export function usePVEBackupStorages() {
  const refetchInterval = useRefreshInterval(120_000);
  return useQuery({
    queryKey: ["backup-storages"],
    queryFn: () =>
      apiClient.list<PVEBackupStorage>(apiPath`/api/v1/backup-storages`),
    staleTime: 60_000,
    refetchInterval,
  });
}

// --- Veeam Backup & Replication ---
//
// The Veeam server registry is global-scope (one VBR can protect several
// Proxmox clusters), so there is no per-cluster variant of these.

export function useVeeamServers() {
  return useQuery({
    queryKey: ["veeam-servers"],
    queryFn: () => apiClient.list<VeeamServer>(apiPath`/api/v1/veeam-servers`),
  });
}

export function useCreateVeeamServer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (req: CreateVeeamServerRequest) =>
      apiClient.post<VeeamServer>(apiPath`/api/v1/veeam-servers`, req),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["veeam-servers"] });
    },
  });
}

export function useUpdateVeeamServer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ id, ...body }: UpdateVeeamServerRequest & { id: string }) =>
      apiClient.put<VeeamServer>(apiPath`/api/v1/veeam-servers/${id}`, body),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["veeam-servers"] });
    },
  });
}

export function useDeleteVeeamServer() {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (id: string) =>
      apiClient.delete<never>(apiPath`/api/v1/veeam-servers/${id}`),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["veeam-servers"] });
    },
  });
}

/**
 * Tests a registered server's stored connection. Deliberately a mutation
 * rather than a query: it makes an outbound authenticated call and must only
 * run when the operator asks, never on mount or on a window refocus.
 */
export function useTestVeeamServer() {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (id: string) =>
      apiClient.post<VeeamProbeResult>(
        apiPath`/api/v1/veeam-servers/${id}/test`,
      ),
  });
}

export function useVeeamRepositories(serverId: string) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "repositories"],
    queryFn: () =>
      apiClient.list<VeeamRepository>(
        apiPath`/api/v1/veeam-servers/${serverId}/repositories`,
      ),
    enabled: serverId.length > 0,
  });
}

export function useVeeamRepositoryMetrics(
  serverId: string,
  repositoryVeeamId: string,
  range = "7d",
) {
  return useQuery({
    queryKey: [
      "veeam-servers",
      serverId,
      "repositories",
      repositoryVeeamId,
      "metrics",
      range,
    ],
    queryFn: () =>
      apiClient.list<VeeamRepositoryMetric>(
        apiPath`/api/v1/veeam-servers/${serverId}/repositories/${repositoryVeeamId}/metrics?range=${range}`,
      ),
    enabled: serverId.length > 0 && repositoryVeeamId.length > 0,
  });
}

export function useVeeamJobs(serverId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["veeam-servers", serverId, "jobs"],
    queryFn: () =>
      apiClient.list<VeeamJob>(apiPath`/api/v1/veeam-servers/${serverId}/jobs`),
    enabled: serverId.length > 0,
    // A running job's progress moves; the collector refreshes job state on
    // its own cadence, so this only has to keep the page roughly current.
    refetchInterval,
  });
}

/**
 * The server's recent runs, or, with a job, that job's: its newest, however
 * many other jobs have run since — which the server-wide list, cut at its
 * newest few hundred, cannot promise of a job that seldom runs.
 */
export function useVeeamSessions(serverId: string, jobId?: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: [
      "veeam-servers",
      serverId,
      "sessions",
      ...(jobId === undefined ? [] : [{ job: jobId }]),
    ],
    queryFn: () =>
      apiClient.list<VeeamSession>(
        jobId === undefined
          ? apiPath`/api/v1/veeam-servers/${serverId}/sessions`
          : apiPath`/api/v1/veeam-servers/${serverId}/sessions?job_id=${jobId}`,
      ),
    enabled: serverId.length > 0 && jobId !== "",
    refetchInterval,
  });
}

export function useVeeamBackupObjects(serverId: string) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "backup-objects"],
    queryFn: () =>
      apiClient.list<VeeamBackupObject>(
        apiPath`/api/v1/veeam-servers/${serverId}/backup-objects`,
      ),
    enabled: serverId.length > 0,
  });
}

export function useVeeamRestorePoints(serverId: string, objectId: string) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "backup-objects", objectId, "points"],
    queryFn: () =>
      apiClient.list<VeeamRestorePoint>(
        apiPath`/api/v1/veeam-servers/${serverId}/backup-objects/${objectId}/restore-points`,
      ),
    enabled: serverId.length > 0 && objectId.length > 0,
  });
}

/**
 * The Proxmox clusters a Veeam server protects, as its inventory names them,
 * with the Nexara cluster each is mapped to.
 */
export function useVeeamClusters(serverId: string) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "clusters"],
    queryFn: () =>
      apiClient.list<VeeamCluster>(
        apiPath`/api/v1/veeam-servers/${serverId}/clusters`,
      ),
    enabled: serverId.length > 0,
  });
}

/**
 * Attaches one of a server's Veeam clusters to a Nexara cluster, or detaches
 * it with a null cluster; `notManaged` detaches it as one this install does
 * not manage.
 *
 * Invalidates every listing for the server, not just the cluster one: the
 * mapping is what makes jobs, sessions, backup objects and coverage
 * attributable, so all of them change meaning the moment it does.
 */
export function useMapVeeamCluster(serverId: string) {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      veeamClusterId,
      clusterId,
      notManaged = false,
    }: {
      veeamClusterId: string;
      clusterId: string | null;
      notManaged?: boolean;
    }) =>
      apiClient.put<VeeamCluster>(
        apiPath`/api/v1/veeam-servers/${serverId}/clusters/${veeamClusterId}`,
        { cluster_id: clusterId, not_managed: notManaged },
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["veeam-servers"] });
      void queryClient.invalidateQueries({ queryKey: ["backup-coverage"] });
      // A mapping changes protection for every guest on the cluster at once,
      // so every VM detail card is now wrong.
      void queryClient.invalidateQueries({
        queryKey: ["veeam-guest-protection"],
      });
    },
  });
}

/** The guests belonging to the Veeam deployment itself. */
export function useVeeamInfrastructure(serverId: string) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "infrastructure"],
    queryFn: () =>
      apiClient.list<VeeamInfrastructureGuest>(
        apiPath`/api/v1/veeam-servers/${serverId}/infrastructure`,
      ),
    enabled: serverId.length > 0,
  });
}

/** Backup objects whose platform is mapped but which match no guest on it. */
export function useVeeamOrphanedObjects(serverId: string) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "orphaned-objects"],
    queryFn: () =>
      apiClient.list<VeeamOrphanedObject>(
        apiPath`/api/v1/veeam-servers/${serverId}/orphaned-objects`,
      ),
    enabled: serverId.length > 0,
  });
}

/**
 * Pins a backup object to a guest, or clears the pin with nulls.
 *
 * The escape hatch for what automatic resolution cannot know. The guest must
 * be on the cluster the object's platform is mapped to — a Veeam platformId is
 * one Proxmox connection, so its objects cannot belong anywhere else.
 */
export function useMapVeeamBackupObject(serverId: string) {
  const queryClient = useQueryClient();

  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      objectId,
      clusterId,
      vmid,
    }: {
      objectId: string;
      clusterId: string | null;
      vmid: number | null;
    }) =>
      apiClient.put<{ id: string; match_method: string }>(
        apiPath`/api/v1/veeam-servers/${serverId}/backup-objects/${objectId}/guest`,
        { cluster_id: clusterId, vmid },
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["veeam-servers"] });
      void queryClient.invalidateQueries({ queryKey: ["backup-coverage"] });
      // The whole point of a manual map is that a guest's VM detail card
      // starts showing the backup. Without this it would go on saying there
      // is none until the five-minute staleTime expired, and read exactly
      // like a mapping that had silently failed.
      void queryClient.invalidateQueries({
        queryKey: ["veeam-guest-protection"],
      });
    },
  });
}

/**
 * Veeam job control.
 *
 * Every one of these is ASYNC on the Veeam side: a 2xx means Veeam accepted
 * the request, not that the job has started or stopped. The lab job took ~30s
 * to reach Stopped after its stop returned — so the invalidation below is what
 * begins showing the real state, and the button must not claim the action is
 * complete.
 */
interface VeeamJobStartResult {
  started: boolean;
  session_id?: string;
  state?: string;
  /**
   * Present for either outcome that is not a plain "a run started": the job
   * had no objects to process (started false), or Veeam accepted the request
   * but reported no run to track (started true, no session_id).
   */
  message?: string;
}

interface VeeamJobStopResult {
  /** Always true on a 2xx — a stop Veeam accepted is a stop in progress. */
  stopping: boolean;
  /** Absent only when Veeam reported no run and the job had no last known one. */
  session_id?: string;
  state?: string;
}

/**
 * Invalidates everything a control action can have changed.
 *
 * Broad on purpose. A start creates a session, moves the job's status, and
 * will eventually move coverage and the per-guest protection cards — and the
 * operator's next question after clicking is always "did it take", which a
 * stale table answers wrongly.
 */
function useVeeamControlInvalidation() {
  const queryClient = useQueryClient();
  return () => {
    void queryClient.invalidateQueries({ queryKey: ["veeam-servers"] });
    void queryClient.invalidateQueries({
      queryKey: ["veeam-guest-protection"],
    });
  };
}

export function useStartVeeamJob(serverId: string) {
  const invalidate = useVeeamControlInvalidation();
  return useMutation({
    mutationFn: (jobVeeamId: string) =>
      apiClient.post<VeeamJobStartResult>(
        apiPath`/api/v1/veeam-servers/${serverId}/jobs/${jobVeeamId}/start`,
      ),
    onSuccess: invalidate,
  });
}

export function useStopVeeamJob(serverId: string) {
  const invalidate = useVeeamControlInvalidation();
  return useMutation({
    mutationFn: (jobVeeamId: string) =>
      apiClient.post<VeeamJobStopResult>(
        apiPath`/api/v1/veeam-servers/${serverId}/jobs/${jobVeeamId}/stop`,
      ),
    onSuccess: invalidate,
  });
}

/**
 * Enables or disables a job's schedule.
 *
 * The stored job row keeps its old status until the next collector poll —
 * veeam_jobs mirrors what Veeam reports and the server deliberately does not
 * write a status Veeam has not confirmed — so the refetch this triggers may
 * still show the previous value for a cycle.
 */
export function useSetVeeamJobEnabled(serverId: string) {
  const invalidate = useVeeamControlInvalidation();
  return useMutation({
    mutationFn: ({
      jobVeeamId,
      enabled,
    }: {
      jobVeeamId: string;
      enabled: boolean;
    }) =>
      apiClient.post<{ enabled: boolean }>(
        apiPath`/api/v1/veeam-servers/${serverId}/jobs/${jobVeeamId}/${enabled ? "enable" : "disable"}`,
      ),
    onSuccess: invalidate,
  });
}

export function useStopVeeamSession(serverId: string) {
  const invalidate = useVeeamControlInvalidation();
  return useMutation({
    mutationFn: (sessionVeeamId: string) =>
      apiClient.post<{ stopping: boolean }>(
        apiPath`/api/v1/veeam-servers/${serverId}/sessions/${sessionVeeamId}/stop`,
      ),
    onSuccess: invalidate,
  });
}

/**
 * One session's log, read live from Veeam rather than from Nexara's tables.
 *
 * AN EMPTY RESULT IS NORMAL for a stopped run: Veeam keeps no records at all
 * for a killed session. The caller must say so, because "the log is empty" and
 * "we could not fetch the log" look identical otherwise.
 *
 * Fetched only when a row is expanded — each call costs a fresh logon against
 * the Veeam server, so this must never be eager.
 */
export function useVeeamSessionLogs(
  serverId: string,
  sessionVeeamId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "sessions", sessionVeeamId, "logs"],
    queryFn: () =>
      apiClient.list<VeeamSessionLogRecord>(
        apiPath`/api/v1/veeam-servers/${serverId}/sessions/${sessionVeeamId}/logs`,
      ),
    enabled: enabled && serverId.length > 0 && sessionVeeamId.length > 0,
    // A finished session's log does not change, and a caller without
    // view:veeam on the cluster gets a 403 that retrying cannot fix.
    staleTime: 5 * 60_000,
    retry: false,
  });
}

/**
 * The per-guest breakdown of one run.
 *
 * AN EMPTY RESULT IS TWO DIFFERENT FACTS. Veeam reports no task rows for a run
 * still in flight — they appear as tasks finish — and none for a finished run
 * it kept no detail for. The caller knows which from the run's own state, and
 * must say so: "not reported yet" and "no detail" read identically otherwise.
 *
 * Fetched only when a row is expanded — each call costs a fresh logon against
 * the Veeam server, so this must never be eager.
 */
export function useVeeamSessionTasks(
  serverId: string,
  sessionVeeamId: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["veeam-servers", serverId, "sessions", sessionVeeamId, "tasks"],
    queryFn: () =>
      apiClient.list<VeeamTaskSession>(
        apiPath`/api/v1/veeam-servers/${serverId}/sessions/${sessionVeeamId}/tasks`,
      ),
    enabled: enabled && serverId.length > 0 && sessionVeeamId.length > 0,
    // A finished run's breakdown does not change, and a caller without
    // view:veeam on the cluster gets a 403 that retrying cannot fix.
    staleTime: 5 * 60_000,
    retry: false,
  });
}

/**
 * One guest's Veeam protection, for the VM detail page.
 *
 * Takes the guest's UUID like every sibling route; the server resolves it to
 * the stable (cluster_id, vmid) identity for the lookup.
 */
export function useVeeamGuestProtection(clusterId: string, vmId: string) {
  return useQuery({
    // Its own prefix rather than nesting under ["clusters"], so the two
    // mapping mutations can invalidate exactly this and nothing else. Nested
    // under the cluster key they would either miss it — leaving the card
    // claiming "no Veeam data" for the five-minute staleTime after a
    // successful map — or force a refetch of every cluster-scoped query.
    queryKey: ["veeam-guest-protection", clusterId, vmId],
    queryFn: () =>
      apiClient.get<VeeamGuestProtection>(
        apiPath`/api/v1/clusters/${clusterId}/vms/${vmId}/veeam`,
      ),
    enabled: clusterId.length > 0 && vmId.length > 0,
    // A viewer without view:veeam on this cluster gets a 403, and a guest
    // Veeam has never seen is a perfectly ordinary answer — neither is worth
    // retrying.
    retry: false,
  });
}
