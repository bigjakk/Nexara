import { useQuery } from "@tanstack/react-query";

import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";

/**
 * What the node pages read of a node's status, as Proxmox's Summary does
 * (pve-manager PVE/API2/Nodes.pm status): read live, none of it stored.
 * boot-info and current-kernel are absent from a node older than Proxmox VE 8.1.
 */
export interface NodeStatusResponse {
  kversion: string;
  ksm?: { shared: number };
  "boot-info"?: { mode: string; secureboot?: boolean };
  "current-kernel"?: {
    sysname: string;
    release: string;
    version: string;
    machine: string;
  };
}

/** A node's live status, read only while it is online. */
export function useNodeStatus(
  clusterId: string,
  nodeName: string,
  online: boolean,
) {
  const refetchInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "status"],
    queryFn: () =>
      apiClient.get<NodeStatusResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/status`,
      ),
    enabled: online && clusterId.length > 0 && nodeName.length > 0,
    refetchInterval,
  });
}
