import { useMutation, useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { useRefreshInterval } from "@/lib/refresh-interval";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { PBSTask } from "@/features/backup/types/backup";
import type { PBSTaskSummary } from "./summary";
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

/** The tasks summary of the last `days` days (GET /pbs-servers/:id/task-summary), every minute. */
export function useTaskSummary(pbsId: string, days: number) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "task-summary", days],
    queryFn: () =>
      apiClient.get<PBSTaskSummary>(
        apiPath`/api/v1/pbs-servers/${pbsId}/task-summary?days=${String(days)}`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
    refetchInterval,
  });
}

/** What is running on the server now: PBS's Running Tasks (the task list's running filter, up to 100), every ten seconds. */
export function useRunningTasks(pbsId: string) {
  const refetchInterval = useRefreshInterval(10_000);
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "tasks-running"],
    queryFn: () =>
      apiClient.list<PBSTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks?running=true&limit=100`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
    refetchInterval,
  });
}

export type PBSPowerCommand = "reboot" | "shutdown";

/** Reboot or shut the server down (POST …/reboot or …/shutdown). The caller words a failure. */
export function usePBSPower(pbsId: string) {
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (command: PBSPowerCommand) =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/${command}`,
      ),
  });
}
