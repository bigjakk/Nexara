import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";
import type { PBSDatastoreConfig, PBSGCStatus } from "../types/pbs-datastore";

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
