import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams, type ApiPath } from "@/lib/api-path";
import type { RRDConsolidation, RRDStep, RRDTimeframe } from "../lib/rrd";

/** Where a Proxmox RRD history is read from: any route that answers rrddata items. */
export interface RRDSource {
  /** Identifies the object; the timeframe and consolidation are appended. */
  queryKey: readonly unknown[];
  path: (timeframe: RRDTimeframe, cf: RRDConsolidation) => ApiPath;
}

/** Proxmox's own RRD history; read only while `enabled`. */
export function useRRDData(
  source: RRDSource,
  timeframe: RRDTimeframe,
  cf: RRDConsolidation,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [...source.queryKey, "rrddata", timeframe, cf],
    queryFn: () => apiClient.list<RRDStep>(source.path(timeframe, cf)),
    enabled,
    staleTime: 60_000,
    // As Proxmox's GUI: every 30 s while open, never on a cluster event.
    refetchInterval: enabled ? 30_000 : false,
  });
}

/** A node's history, by Proxmox node name. */
export function nodeRRDSource(clusterId: string, nodeName: string): RRDSource {
  return {
    // Outside the ["clusters", ...] prefixes the event invalidation refetches.
    queryKey: ["proxmox-rrd", clusterId, "nodes", nodeName],
    path: (timeframe, cf) =>
      apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/rrddata?${queryParams({ timeframe, cf })}`,
  };
}

/** A guest's history, by its Nexara id; a container has its own route. */
export function guestRRDSource(
  clusterId: string,
  guestId: string,
  isVM: boolean,
): RRDSource {
  const kind = isVM ? "vms" : "containers";
  return {
    queryKey: ["proxmox-rrd", clusterId, kind, guestId],
    path: (timeframe, cf) =>
      apiPath`/api/v1/clusters/${clusterId}/${kind}/${guestId}/rrddata?${queryParams({ timeframe, cf })}`,
  };
}

/** A storage's history, by its Nexara row id. */
export function storageRRDSource(
  clusterId: string,
  storageId: string,
): RRDSource {
  return {
    queryKey: ["proxmox-rrd", clusterId, "storage", storageId],
    path: (timeframe, cf) =>
      apiPath`/api/v1/clusters/${clusterId}/storage/${storageId}/rrddata?${queryParams({ timeframe, cf })}`,
  };
}
