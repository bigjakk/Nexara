import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import { ApiClientError, apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { SortDirection } from "@/hooks/useTableSort";
import type {
  TaskStatusResponse,
  VMActionResponse,
} from "@/features/vms/types/vm";
import type { TaskSortKey } from "../lib/task-columns";
import { downloadTaskLog } from "../lib/task-log-download";
import { useRefreshInterval } from "@/lib/refresh-interval";

/** A row from the reconciled task_history table (server-authoritative status). */
export interface TaskRecord {
  id: string;
  cluster_id: string;
  upid: string;
  description: string;
  status: string;
  exit_status: string;
  node: string;
  task_type: string;
  source: string;
  /** Who filed a row whose source is "filed" (POST /api/v1/tasks). */
  filed_by?: string;
  progress: number | null;
  /** Guest VMID parsed from the UPID at insert; absent for non-guest tasks. */
  vmid?: number;
  started_at: string;
  finished_at: string | null;
  /** A task on a Proxmox Backup Server has no cluster (cluster_id is empty):
   *  its server stands in the cluster's place. */
  pbs_server_id?: string;
  pbs_server_name?: string;
}

/** Server-side bound on the ?vmids= list (maxVmidsFilter in
 * internal/api/handlers/tasks.go) — requests above it are rejected with 400,
 * so callers must not fire them. */
export const MAX_TASK_VMIDS_FILTER = 500;

interface TaskListParams {
  limit: number;
  offset: number;
  clusterId?: string | undefined;
  status?: string | undefined;
  /** Server-side ordering. See TaskSortKey in ../lib/task-columns — the server
   * rejects anything off its whitelist with a 400, so these are not free-form.
   * Sorting is server-side because the table pages 50 rows out of a history
   * that runs to thousands; ordering the delivered page would only reshuffle
   * what is already on screen. */
  sort: TaskSortKey;
  order: SortDirection;
  /** Server-side guest filter (task_history.vmid). Never pass an empty array —
   * the server treats an absent param as "no filter"; gate with `enabled`. */
  vmids?: number[] | undefined;
  enabled?: boolean | undefined;
}

/**
 * useTasks backs the Tasks page. Server-side cluster + status + vmids
 * filtering with offset pagination (mirrors useAuditLog). The queryKey is
 * prefixed with "tasks" so a WS task_created/task_update event can invalidate
 * every page/filter combination at once (see useEventInvalidation).
 */
export function useTasks({
  limit,
  offset,
  clusterId,
  status,
  sort,
  order,
  vmids,
  enabled,
}: TaskListParams) {
  // Sorted so semantically-equal sets share a cache entry.
  const vmidsKey =
    vmids && vmids.length > 0 ? [...vmids].sort((a, b) => a - b).join(",") : "";

  const params = new URLSearchParams();
  params.set("limit", String(limit));
  params.set("offset", String(offset));
  if (clusterId) params.set("cluster_id", clusterId);
  if (status) params.set("status", status);
  if (vmidsKey) params.set("vmids", vmidsKey);
  params.set("sort", sort);
  params.set("order", order);

  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: [
      "tasks",
      limit,
      offset,
      clusterId,
      status,
      sort,
      order,
      vmidsKey,
    ],
    queryFn: () => apiClient.page<TaskRecord>(apiPath`/api/v1/tasks?${params}`),
    enabled: enabled ?? true,
    // Keep the previous page's rows (and, crucially, its `total`) visible
    // while the next page loads — consumers derive page counts from `total`,
    // which would otherwise collapse to 0 during every page transition.
    placeholderData: (prev) => prev,
    refetchInterval, // WS events invalidate immediately; this is a fallback
  });
}

// --- One task's status and log, which every view of a task reads ---

export function useTaskStatus(clusterId: string, upid: string | null) {
  return useQuery({
    queryKey: ["clusters", clusterId, "tasks", upid],
    queryFn: () =>
      apiClient.get<TaskStatusResponse>(
        apiPath`/api/v1/clusters/${clusterId}/tasks/${upid ?? ""}`,
      ),
    enabled: upid !== null && upid.length > 0 && clusterId.length > 0,
    refetchInterval: (query) => {
      const data = query.state.data;
      if (data && data.status === "stopped") return false;
      // A caller who may not view tasks is refused every read: asking again changes nothing.
      const error = query.state.error;
      if (error instanceof ApiClientError && error.status === 403) return false;
      return 3_000; // fast polling for smooth progress bars; WS events also trigger invalidation
    },
  });
}

export interface TaskLogLine {
  n: number;
  t: string;
}

/**
 * A task's log, 5000 lines at most. start skips that many lines first, as
 * Proxmox's own start does: a guest's History reads its part of a backup job's
 * log, which can begin past the first 5000.
 */
export function useTaskLog(
  clusterId: string | null,
  upid: string | null,
  enabled: boolean,
  start = 0,
): UseQueryResult<TaskLogLine[]> {
  return useQuery({
    queryKey: ["task-log", clusterId, upid, start],
    queryFn: () => {
      const params = new URLSearchParams();
      if (start > 0) params.set("start", String(start));
      return apiClient.list<TaskLogLine>(
        apiPath`/api/v1/clusters/${clusterId ?? ""}/tasks/${upid ?? ""}/log?${params}`,
      );
    },
    enabled: enabled && !!clusterId && !!upid,
    staleTime: 60_000,
  });
}

/**
 * Saves a stopped task's whole log as a file, as Proxmox's task viewer
 * Download does (lib/task-log-download.ts). A failure is the mutation cache's
 * one toast.
 */
export function useDownloadTaskLog() {
  return useMutation({
    mutationFn: ({ clusterId, upid }: { clusterId: string; upid: string }) =>
      downloadTaskLog(clusterId, upid),
  });
}

/**
 * Stops a running task, as Proxmox's task viewer does. A failure is the
 * mutation cache's one toast: Proxmox refuses a task its token did not start,
 * and the server says so.
 */
export function useStopTask() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ clusterId, upid }: { clusterId: string; upid: string }) =>
      apiClient.post<VMActionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/tasks/${upid}/stop`,
      ),
    onSuccess: (_data, { clusterId, upid }) => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "tasks", upid],
      });
      void queryClient.invalidateQueries({ queryKey: ["tasks"] });
      void queryClient.invalidateQueries({ queryKey: ["recent-activity"] });
    },
  });
}
