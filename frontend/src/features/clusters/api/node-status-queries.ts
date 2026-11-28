import { useQuery } from "@tanstack/react-query";

import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";
import type { NodeTimeResponse } from "./cluster-queries";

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

/**
 * A node's subscription as GET …/subscription answers it: Proxmox's read
 * without the key, server ID and signature, which are never returned.
 * checktime is in unix seconds.
 */
export interface NodeSubscriptionResponse {
  status: string;
  level?: string;
  message?: string;
  productname?: string;
  sockets?: number;
  checktime?: number;
  nextduedate?: string;
  regdate?: string;
  url?: string;
}

/** A node's subscription, read live while it is online. */
export function useNodeSubscription(
  clusterId: string,
  nodeName: string,
  online: boolean,
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "subscription"],
    queryFn: () =>
      apiClient.get<NodeSubscriptionResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/subscription`,
      ),
    enabled: online && clusterId.length > 0 && nodeName.length > 0,
  });
}

/**
 * A node's time read for the System panel's Server time, polled. It is the
 * query the timezone editor reads (useNodeTime), so the two share one read and
 * the clock follows a time zone saved from here.
 */
export function useNodeClock(
  clusterId: string,
  nodeName: string,
  online: boolean,
) {
  const refetchInterval = useRefreshInterval(10_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "nodes", nodeName, "time"],
    queryFn: () =>
      apiClient.get<NodeTimeResponse>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/time`,
      ),
    enabled: online && clusterId.length > 0 && nodeName.length > 0,
    refetchInterval,
  });
}
