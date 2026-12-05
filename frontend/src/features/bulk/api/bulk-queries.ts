import { useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

/**
 * Wake-on-LAN: another node sends the packet, with the MAC in this node's
 * options, and Proxmox answers it. A refusal (no MAC stored) reaches the
 * app's error toast as Proxmox's own sentence.
 */
export function useWakeNode(clusterId: string, nodeName: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.post<{ status: string; mac: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/wakeonlan`,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "nodes"],
      });
    },
  });
}
