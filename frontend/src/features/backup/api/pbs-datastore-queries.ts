import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { PBSDatastoreConfig } from "../types/pbs-datastore";

export function useDatastoreConfig(pbsId: string, store: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "config"],
    queryFn: () =>
      apiClient.get<PBSDatastoreConfig>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/config`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
    staleTime: 120_000,
  });
}
