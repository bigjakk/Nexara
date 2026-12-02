import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { useRefreshInterval } from "@/lib/refresh-interval";
import type { PBSNodeRRDEntry } from "./types";

/** The server's own RRD (GET /pbs-servers/:id/rrd), read again every 30 s. */
export function useServerRRD(pbsId: string, timeframe: string, cf: string) {
  const refetchInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "rrd", timeframe, cf],
    queryFn: () =>
      apiClient.list<PBSNodeRRDEntry>(
        apiPath`/api/v1/pbs-servers/${pbsId}/rrd?timeframe=${timeframe}&cf=${cf}`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
    refetchInterval,
  });
}
