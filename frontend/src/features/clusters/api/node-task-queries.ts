import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";

/** A task of a node's own archive, as Proxmox's Task History lists it. */
export interface NodeTaskRow {
  upid: string;
  node: string;
  starttime: number;
  /** 0 while the task runs. */
  endtime: number;
  type: string;
  id: string;
  user: string;
  status: string;
}

export const NODE_TASK_PAGE_SIZE = 50;

/** Whether a listed task still runs: Proxmox marks it RUNNING, or gives it no end. */
export function isNodeTaskRunning(task: NodeTaskRow): boolean {
  return (
    task.status === "RUNNING" || (task.endtime === 0 && task.status === "")
  );
}

export interface NodeTaskFilters {
  since?: number | undefined;
  until?: number | undefined;
  typefilter?: string | undefined;
  userfilter?: string | undefined;
  vmid?: number | undefined;
  /** One of ok, warning, error, unknown. */
  statusfilter?: string | undefined;
  /** Running tasks too, not only the archive. */
  running?: boolean | undefined;
}

/**
 * One page of a node's task archive on Proxmox, newest first, with the total
 * the filters match. A change of filter or page keeps the rows on screen until
 * the next ones arrive.
 */
export function useNodeTaskPage(
  clusterId: string,
  nodeName: string,
  filters: NodeTaskFilters,
  start: number,
) {
  const idleInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "node-tasks", nodeName, filters, start],
    queryFn: () => {
      const params = new URLSearchParams({
        limit: String(NODE_TASK_PAGE_SIZE),
        start: String(start),
      });
      if (filters.since !== undefined) {
        params.set("since", String(filters.since));
      }
      if (filters.until !== undefined) {
        params.set("until", String(filters.until));
      }
      if (filters.typefilter) params.set("typefilter", filters.typefilter);
      if (filters.userfilter) params.set("userfilter", filters.userfilter);
      if (filters.vmid !== undefined) {
        params.set("vmid", String(filters.vmid));
      }
      if (filters.statusfilter) {
        params.set("statusfilter", filters.statusfilter);
      }
      if (filters.running) params.set("source", "all");
      return apiClient.page<NodeTaskRow>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/tasks?${params}`,
      );
    },
    placeholderData: keepPreviousData,
    // Quick while a listed task runs, so its end shows; otherwise the usual rate.
    refetchInterval: (query) =>
      query.state.data?.items.some(isNodeTaskRunning) ? 5_000 : idleInterval,
  });
}
