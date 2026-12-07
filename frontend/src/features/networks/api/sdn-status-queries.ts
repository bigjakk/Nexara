import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

export interface SDNStatusZone {
  zone: string;
  status: string;
}

export interface SDNStatusNode {
  node: string;
  zones: SDNStatusZone[];
  error?: string;
  offline?: boolean;
}

export interface SDNZoneContentVNet {
  vnet: string;
  status?: string;
  statusmsg?: string;
}

export interface SDNBridgePort {
  name: string;
  vmid?: number;
  index?: string;
  primary_vlan?: number;
  vlans?: string[];
}

export interface SDNBridge {
  name: string;
  /** Proxmox sends the ip-link value: 1 or "1" when VLAN-aware. */
  vlan_filtering: string | number;
  ports: SDNBridgePort[];
}

export interface SDNIPVRFRoute {
  ip: string;
  metric: number;
  protocol: string;
  nexthops: string[];
}

export interface SDNMACVRFRoute {
  ip: string;
  mac: string;
  nexthop: string;
}

// Status is live, so each read is made afresh and not kept.
const LIVE = { gcTime: 0, staleTime: 0 } as const;

/** Each node's zone statuses; an unreadable node carries an error. */
export function useSDNStatus(clusterId: string) {
  return useQuery({
    queryKey: ["sdn", "status", clusterId],
    queryFn: () =>
      apiClient.get<{ nodes: SDNStatusNode[] }>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/status`,
      ),
    enabled: clusterId.length > 0,
    ...LIVE,
  });
}

export type SDNZoneNodeRead = "content" | "bridges" | "ip-vrf";

/** One zone's content, bridges or IP-VRF on one node. */
export function useSDNZoneNode<T>(
  clusterId: string,
  zone: string,
  node: string,
  read: SDNZoneNodeRead,
  enabled = true,
) {
  return useQuery({
    queryKey: ["sdn", "zone-node", clusterId, zone, node, read],
    queryFn: () =>
      apiClient.list<T>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/zones/${zone}/nodes/${node}/${read}`,
      ),
    enabled: enabled && clusterId.length > 0 && zone !== "" && node !== "",
    ...LIVE,
  });
}

/** One VNet's MAC VRF on one node. */
export function useSDNMACVRF(
  clusterId: string,
  vnet: string,
  node: string,
  enabled = true,
) {
  return useQuery({
    queryKey: ["sdn", "mac-vrf", clusterId, vnet, node],
    queryFn: () =>
      apiClient.list<SDNMACVRFRoute>(
        apiPath`/api/v1/clusters/${clusterId}/sdn/vnets/${vnet}/nodes/${node}/mac-vrf`,
      ),
    enabled: enabled && clusterId.length > 0 && vnet !== "" && node !== "",
    ...LIVE,
  });
}
