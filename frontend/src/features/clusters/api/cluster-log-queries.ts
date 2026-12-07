import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";

/** One line of the cluster log, Proxmox's clog. */
export interface ClusterLogEntry {
  id?: string;
  uid: number;
  /** Unix seconds. */
  time: number;
  /** Syslog priority: 3 and below is an error. */
  pri: number;
  tag: string;
  pid: number;
  node: string;
  user: string;
  msg: string;
}

export const CLUSTER_LOG_ENTRIES = 500;

/** The cluster log, polled as Proxmox's own panel is. */
export function useClusterLog(clusterId: string) {
  const refetchInterval = useRefreshInterval(10_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "cluster-log"],
    queryFn: () =>
      apiClient.list<ClusterLogEntry>(
        apiPath`/api/v1/clusters/${clusterId}/log?max=${String(CLUSTER_LOG_ENTRIES)}`,
      ),
    enabled: clusterId !== "",
    refetchInterval,
  });
}
