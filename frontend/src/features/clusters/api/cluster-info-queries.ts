import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

/** The corosync totem settings as Proxmox returns them; {} outside a cluster. */
export interface ClusterTotem {
  cluster_name?: string;
  config_version?: string | number;
}

/** The QDevice's status; every field is absent while none is configured. */
export interface QDeviceStatus {
  state?: string;
  qnetd_host?: string;
  algorithm?: string;
  tie_breaker?: string;
  model?: string;
  echo_reply?: string;
  last_poll_call?: string;
}

export function useClusterTotem(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "config", "totem"],
    queryFn: () =>
      apiClient.get<ClusterTotem>(
        apiPath`/api/v1/clusters/${clusterId}/config/totem`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useQDeviceStatus(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "config", "qdevice"],
    queryFn: () =>
      apiClient.get<QDeviceStatus>(
        apiPath`/api/v1/clusters/${clusterId}/config/qdevice`,
      ),
    enabled: clusterId.length > 0,
  });
}
