import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useRefreshInterval } from "@/lib/refresh-interval";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { TaskLogLine } from "@/features/tasks/api/tasks-queries";

export interface ReplicationJob {
  id: string;
  type: string;
  source?: string;
  target: string;
  guest: number;
  schedule?: string;
  rate?: string;
  comment?: string;
  disable?: number;
  /** Replicated without freezing the guest's filesystems (API-only). */
  "skip-freeze-fs"?: boolean;
  remove_job?: string;
  status_known?: boolean;
  error?: string;
  duration?: number;
  fail_count?: number;
  last_sync?: number;
  last_try?: number;
  next_sync?: number;
  /** The running sync's process, while one runs. */
  pid?: number;
  vmtype?: string;
  jobnum?: number;
  /** replication.cfg's, on a single job's read only. */
  digest?: string;
  [key: string]: unknown;
}

/** The settings an edit clears with Proxmox's delete. */
export type ReplicationDeletable = "rate" | "comment" | "schedule" | "disable";

/** What an edit sends: the settings it changed, and the read's digest. */
export interface ReplicationJobChange {
  schedule?: string;
  rate?: string;
  comment?: string;
  disable?: number;
  delete?: ReplicationDeletable[];
  digest?: string;
}

export function useReplicationJobs(clusterId: string) {
  // Re-read while a sync runs, as Proxmox's view does every 3 s
  // (grid/Replication.js), so a finished one stops reading Syncing; only
  // Nexara's own writes refresh the list otherwise.
  const whileSyncing = useRefreshInterval(3000);
  return useQuery({
    queryKey: ["clusters", clusterId, "replication"],
    queryFn: () =>
      apiClient.list<ReplicationJob>(
        apiPath`/api/v1/clusters/${clusterId}/replication`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval: (query) =>
      query.state.data?.some((job) => (job.pid ?? 0) > 0)
        ? whileSyncing
        : false,
  });
}

/**
 * One job, read live from Proxmox, again as its editor opens: the digest its
 * save sends is that read's.
 */
export function useReplicationJob(clusterId: string, jobId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "replication", jobId],
    queryFn: () =>
      apiClient.get<ReplicationJob>(
        apiPath`/api/v1/clusters/${clusterId}/replication/${jobId}`,
      ),
    enabled: clusterId.length > 0 && jobId.length > 0,
    staleTime: 0,
  });
}

export function useCreateReplicationJob(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: {
      id: string;
      type: string;
      target: string;
      schedule?: string;
      rate?: string;
      comment?: string;
      disable?: number;
    }) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/replication`, data),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "replication"],
      });
    },
  });
}

export function useUpdateReplicationJob(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ id, ...data }: { id: string } & ReplicationJobChange) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/replication/${id}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "replication"],
      });
    },
  });
}

export function useDeleteReplicationJob(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/replication/${id}`,
      ),
    // Also after a refusal: a 404 says the list is out of date.
    onSettled: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "replication"],
      });
    },
  });
}

export function useTriggerReplication(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, node }: { id: string; node: string }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/replication/${id}/trigger?node=${node}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({
        queryKey: ["clusters", clusterId, "replication"],
      });
    },
  });
}

/** How many lines of a job's log the Log dialog reads: the last ones. */
const LOG_LINES = 500;

/**
 * A job's log on the node that runs it, which holds the last run only: its
 * last LOG_LINES lines, a longer log read again from where they start, every
 * 2 s while shown.
 */
export function useReplicationLog(
  clusterId: string,
  jobId: string,
  node: string,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "replication", jobId, "log", node],
    queryFn: async () => {
      const first = await apiClient.page<TaskLogLine>(
        apiPath`/api/v1/clusters/${clusterId}/replication/${jobId}/log?node=${node}&limit=${LOG_LINES}`,
      );
      if (first.total <= first.items.length) return first;
      return apiClient.page<TaskLogLine>(
        apiPath`/api/v1/clusters/${clusterId}/replication/${jobId}/log?node=${node}&start=${first.total - LOG_LINES}&limit=${LOG_LINES}`,
      );
    },
    enabled: clusterId.length > 0 && jobId.length > 0 && node.length > 0,
    // A log tail: its rate is how the dialog works, not a list's refresh.
    refetchInterval: 2000,
  });
}
