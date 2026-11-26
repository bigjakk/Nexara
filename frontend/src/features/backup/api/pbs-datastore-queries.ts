import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";
import type {
  DatastoreOptionsUpdate,
  PBSDatastoreConfig,
  PBSGCStatus,
} from "../types/pbs-datastore";

/**
 * A datastore's configuration. `fresh` reads it again as the caller mounts,
 * as an editor does: the digest its save sends is the one it opened with.
 */
export function useDatastoreConfig(
  pbsId: string,
  store: string,
  { fresh = false }: { fresh?: boolean } = {},
) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "config"],
    queryFn: () =>
      apiClient.get<PBSDatastoreConfig>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/config`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
    staleTime: fresh ? 0 : 120_000,
  });
}

/**
 * Change a datastore's options. Its dialogs show a failure themselves and
 * settle it through useSaveOutcome.
 */
export function useUpdateDatastoreConfig() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      update,
    }: {
      pbsId: string;
      store: string;
      update: DatastoreOptionsUpdate;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/config`,
        update,
      ),
    onSuccess: (_data, { pbsId, store }) => {
      // The config and the GC status, whose next run follows the schedule.
      void queryClient.invalidateQueries({
        queryKey: ["pbs-servers", pbsId, "datastores", store],
      });
    },
  });
}

/** A datastore's garbage collection status, read live from PBS. */
export function usePBSGCStatus(pbsId: string, store: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "gc"],
    queryFn: () =>
      apiClient.get<PBSGCStatus>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/gc`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
    refetchInterval,
  });
}
