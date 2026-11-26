import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";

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
