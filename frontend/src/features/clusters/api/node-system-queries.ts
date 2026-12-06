import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** GET …/hosts: the whole /etc/hosts and the digest a write sends back. */
export interface NodeHosts {
  data: string;
  digest: string;
}

function hostsKey(clusterId: string, nodeName: string) {
  return ["clusters", clusterId, "nodes", nodeName, "hosts"] as const;
}

/** A node's hosts file, read live while it is online. */
export function useNodeHosts(
  clusterId: string,
  nodeName: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: hostsKey(clusterId, nodeName),
    queryFn: () =>
      apiClient.get<NodeHosts>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/hosts`,
      ),
    enabled: enabled && clusterId.length > 0 && nodeName.length > 0,
  });
}

/**
 * PUT …/hosts: the whole file and the digest it was read with. A digest that
 * went stale answers 409; the caller shows it.
 */
export function useSaveNodeHosts(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: NodeHosts) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/hosts`,
        body,
      ),
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: hostsKey(clusterId, nodeName),
      }),
  });
}
