import { useQuery } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import type { PBSTaskStatus } from "../types/backup";

/**
 * One PBS task's status: "running", or "stopped" with its exitstatus. Read
 * again every two seconds until it stops or the read fails, as PBS's own task
 * viewer polls it; the rate is part of watching a task, not a general refresh.
 */
export function usePBSTaskStatus(pbsId: string, upid: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "tasks", upid, "status"],
    queryFn: () =>
      apiClient.get<PBSTaskStatus>(
        apiPath`/api/v1/pbs-servers/${pbsId}/tasks/${upid}`,
      ),
    enabled: pbsId.length > 0 && upid.length > 0,
    refetchInterval: (query) =>
      query.state.status === "error" || query.state.data?.status === "stopped"
        ? false
        : 2_000,
  });
}
