import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";
import type { GuestNetworkInterface } from "./vm-queries";

export function containerInterfacesKey(clusterId: string, ctId: string) {
  return ["clusters", clusterId, "containers", ctId, "interfaces"];
}

/**
 * A running container's interfaces with their live addresses, DHCP and SLAAC
 * ones included, as Proxmox reads them inside it (GET …/interfaces). Asked
 * only while it runs, as a stopped one has none, and after a failure once a
 * minute, as useBlockJobs backs off: a node older than Proxmox VE 8.1 has no
 * such route.
 */
export function useContainerInterfaces(
  clusterId: string,
  ctId: string,
  running: boolean,
) {
  const refetchInterval = useRefreshInterval(10_000);
  const failedInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: containerInterfacesKey(clusterId, ctId),
    queryFn: () =>
      apiClient.list<GuestNetworkInterface>(
        apiPath`/api/v1/clusters/${clusterId}/containers/${ctId}/interfaces`,
      ),
    enabled: running && clusterId.length > 0 && ctId.length > 0,
    refetchInterval: (query) => {
      if (!running) return false;
      return query.state.status === "error" ? failedInterval : refetchInterval;
    },
    retry: false,
  });
}
