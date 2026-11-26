import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** One of a datastore's namespaces; `ns` "" is the root. */
export interface PBSNamespace {
  ns: string;
  comment?: string;
}

/**
 * A datastore's namespaces, read live from PBS: the root first, then every
 * namespace below it that the server's token may see, as PBS lists them.
 */
export function usePBSNamespaces(pbsId: string, store: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "namespaces"],
    queryFn: () =>
      apiClient.list<PBSNamespace>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
  });
}

interface DatastoreRef {
  pbsId: string;
  store: string;
}

/** After a change to a datastore's content, everything read of its server. */
function useContentChanged() {
  const queryClient = useQueryClient();
  return (_data: unknown, { pbsId }: DatastoreRef) => {
    void queryClient.invalidateQueries({ queryKey: ["pbs-servers", pbsId] });
  };
}

/** PBS's Add Namespace: `name` below `parent` ("" the root). */
export function useCreateNamespace() {
  const onSuccess = useContentChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      parent,
      name,
    }: DatastoreRef & { parent: string; name: string }) =>
      apiClient.post<{ ns: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces`,
        parent === "" ? { name } : { name, parent },
      ),
    onSuccess,
  });
}

/**
 * PBS's Destroy Namespace: `ns` and those below it, and with `deleteGroups`
 * every backup group there too. Never the root, which PBS refuses. Asked from
 * a confirmation that has closed, so a failure is the app's error toast.
 */
export function useDeleteNamespace() {
  const changed = useContentChanged();
  return useMutation({
    mutationFn: ({
      pbsId,
      store,
      ns,
      deleteGroups,
    }: DatastoreRef & { ns: string; deleteGroups: boolean }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces`,
        { ns, delete_groups: deleteGroups },
      ),
    // PBS's refusal can follow a removal in part, so a failure refreshes too.
    onSettled: (data, _error, variables) => {
      changed(data, variables);
    },
  });
}

/** What PBS's Move Namespace sends; each option left out is PBS's default. */
export interface MoveNamespaceRequest {
  ns: string;
  target_ns: string;
  max_depth?: number;
  merge_groups?: boolean;
  delete_source?: boolean;
}

/** PBS's Move Namespace (4.1.9), a task whose UPID it answers. */
export function useMoveNamespace() {
  const onSuccess = useContentChanged();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      store,
      body,
    }: DatastoreRef & { body: MoveNamespaceRequest }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/namespaces/move`,
        body,
      ),
    onSuccess,
  });
}
