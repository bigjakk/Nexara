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

/** One write of a node's subscription: the key, a forced check, or the key's removal. */
export type NodeSubscriptionChange =
  { action: "set"; key: string } | { action: "check" } | { action: "remove" };

/**
 * PUT, POST or DELETE …/subscription. The variables hold the key, so the call
 * is dropped as soon as nothing observes it (`gcTime: 0`) and the hook is
 * mounted by the dialog that sends it: the key is write-only. Each answers the
 * subscription as the GET shows it, and the read is made again, with the node
 * list, whose rows show the support level.
 */
export function useNodeSubscriptionChange(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  const path = apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/subscription`;
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: (change: NodeSubscriptionChange) => {
      switch (change.action) {
        case "set":
          return apiClient.put<unknown>(path, { key: change.key });
        case "check":
          return apiClient.post<unknown>(path);
        case "remove":
          return apiClient.delete<unknown>(path);
      }
    },
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      }),
  });
}
