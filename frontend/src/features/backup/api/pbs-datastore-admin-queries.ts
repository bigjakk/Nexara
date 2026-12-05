import { useMutation, type QueryClient } from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { DatastoreCreateRequest } from "../lib/datastore-create";

/** What adding and removing a datastore answer: the task PBS started. */
export interface DatastoreTask {
  upid: string;
}

/**
 * Refreshes what a finished datastore task changed: the server's datastores and
 * everything read from them.
 */
export function refreshAfterDatastoreTask(client: QueryClient, pbsId: string) {
  void client.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
}

/** Add a datastore. The dialog shows a failure itself. */
export function useCreatePBSDatastore(pbsId: string) {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (body: DatastoreCreateRequest) =>
      apiClient.post<DatastoreTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores`,
        body,
      ),
  });
}

/** Remove a datastore, and with destroyData its contents. A failure is the app's toast. */
export function useRemovePBSDatastore(pbsId: string) {
  return useMutation({
    mutationFn: ({
      store,
      destroyData,
      keepJobConfigs,
    }: {
      store: string;
      destroyData: boolean;
      keepJobConfigs: boolean;
    }) => {
      const q = new URLSearchParams();
      if (destroyData) q.set("destroy-data", "true");
      if (keepJobConfigs) q.set("keep-job-configs", "true");
      return apiClient.delete<DatastoreTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}?${q}`,
      );
    },
  });
}
