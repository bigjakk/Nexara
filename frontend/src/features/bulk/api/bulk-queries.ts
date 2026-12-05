import { useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { BulkAction } from "../lib/bulk-filters";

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

/** What a node's bulk call is sent with, under the API's snake_case names. */
export interface NodeBulkBody {
  vms: number[];
  max_workers?: number | undefined;
  force?: boolean;
  force_stop?: boolean;
  timeout?: number | undefined;
  target?: string;
  with_local_disks?: boolean;
}

/**
 * A node's bulk start, shutdown, suspend or migrate: one Proxmox task, whose
 * UPID comes back. The dialog that sends it shows a failure itself (settled
 * through useSaveOutcome).
 */
export function useNodeBulkAction(
  clusterId: string,
  nodeName: string,
  action: BulkAction,
) {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: NodeBulkBody) =>
      apiClient.post<{ status: string; upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/nodes/${nodeName}/${action}`,
        body,
      ),
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: ["clusters", clusterId, "vms"],
      });
    },
  });
}
