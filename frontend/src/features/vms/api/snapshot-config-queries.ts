import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { ResourceKind } from "../types/vm";

/** A snapshot's section of the guest's configuration, as Proxmox keeps it. */
export type SnapshotConfig = Record<string, unknown>;

function configPath(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  snapName: string,
) {
  return kind === "ct"
    ? apiPath`/api/v1/clusters/${clusterId}/containers/${resourceId}/snapshots/${snapName}/config`
    : apiPath`/api/v1/clusters/${clusterId}/vms/${resourceId}/snapshots/${snapName}/config`;
}

/**
 * Reads one snapshot's settings (GET …/snapshots/{name}/config). A container's
 * env may be among them, so the read is not kept once the dialog is closed.
 */
export function useSnapshotConfig(
  clusterId: string,
  resourceId: string,
  kind: ResourceKind,
  snapName: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [
      "clusters",
      clusterId,
      kind === "ct" ? "containers" : "vms",
      resourceId,
      "snapshot-config",
      snapName,
    ],
    queryFn: () =>
      apiClient.get<SnapshotConfig>(
        configPath(clusterId, resourceId, kind, snapName),
      ),
    enabled: enabled && clusterId.length > 0 && resourceId.length > 0,
    gcTime: 0,
  });
}

interface SetSnapshotDescriptionParams {
  clusterId: string;
  resourceId: string;
  kind: ResourceKind;
  snapName: string;
  description: string;
}

/** Sets a snapshot's description, the one thing Proxmox lets be changed. */
export function useSetSnapshotDescription() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      clusterId,
      resourceId,
      kind,
      snapName,
      description,
    }: SetSnapshotDescriptionParams) =>
      apiClient.put<{ status: string }>(
        configPath(clusterId, resourceId, kind, snapName),
        { description },
      ),
    onSuccess: (_data, variables) => {
      void queryClient.invalidateQueries({
        queryKey: [
          "clusters",
          variables.clusterId,
          variables.kind === "ct" ? "containers" : "vms",
          variables.resourceId,
          "snapshots",
        ],
      });
    },
  });
}
