import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient, apiFetch } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { saveTextFile } from "@/lib/download";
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

/** A Proxmox VE storage that reads the server, on a cluster whose storage the caller may view. */
export interface PBSPVEStorage {
  cluster_id: string;
  cluster: string;
  storage: string;
}

/** The Proxmox VE storages that read the server: a power action takes them away. */
export function usePBSPVEStorages(pbsId: string) {
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "pve-storages"],
    queryFn: () =>
      apiClient.list<PBSPVEStorage>(
        apiPath`/api/v1/pbs-servers/${pbsId}/pve-storages`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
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

/** GET /pbs-servers/:id/subscription: never the key, server id or signature. */
export interface PBSSubscription {
  status: string;
  level?: string;
  message?: string;
  productname?: string;
  sockets?: number;
  checktime?: number;
  nextduedate?: string;
  regdate?: string;
  url?: string;
  /** The key is an offline-signed one. */
  signed: boolean;
}

/** The server's subscription, read again every minute. A token without Sys.Audit gets less of it from PBS. */
export function usePBSSubscription(pbsId: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: [...pbsHostKey(pbsId), "subscription"],
    queryFn: () =>
      apiClient.get<PBSSubscription>(
        apiPath`/api/v1/pbs-servers/${pbsId}/subscription`,
      ),
    enabled: pbsId.length > 0,
    retry: false,
    refetchInterval,
  });
}

/** Set the key (PUT), check again (POST) or remove it (DELETE); each re-reads the subscription. */
export function usePBSSubscriptionChange(pbsId: string) {
  const queryClient = useQueryClient();
  const base = apiPath`/api/v1/pbs-servers/${pbsId}/subscription`;
  const check = apiPath`/api/v1/pbs-servers/${pbsId}/subscription/check`;
  return useMutation({
    ...errorsHandledLocally,
    // The variables hold the key: drop them once nothing observes the call,
    // not after the default five minutes.
    gcTime: 0,
    mutationFn: (
      change:
        | { action: "set"; key: string }
        | { action: "check" }
        | { action: "remove" },
    ) => {
      switch (change.action) {
        case "set":
          return apiClient.put<{ status: string }>(base, { key: change.key });
        case "check":
          return apiClient.post<{ status: string }>(check);
        case "remove":
          return apiClient.delete<{ status: string }>(base);
      }
    },
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: [...pbsHostKey(pbsId), "subscription"],
      }),
  });
}

/** The file name a Content-Disposition header gives, or "". */
function dispositionFilename(header: string | null): string {
  return /filename="([^"]+)"/.exec(header ?? "")?.[1] ?? "";
}

/**
 * Download the server's system report (GET …/report): plain text with the file's
 * name in Content-Disposition, which apiClient would try to decode as JSON.
 * Nothing keeps the text, which can be large and describes the host. A failure
 * is the app's toast.
 */
export function useDownloadPBSReport(pbsId: string) {
  return useMutation({
    mutationFn: async () => {
      const res = await apiFetch(apiPath`/api/v1/pbs-servers/${pbsId}/report`, {
        credentials: "same-origin",
      });
      if (!res.ok) {
        // The server's own sentence: for a PBS refusal it names the privilege.
        const body = (await res.json().catch(() => null)) as {
          message?: unknown;
        } | null;
        throw new Error(
          typeof body?.message === "string" && body.message !== ""
            ? body.message
            : `Failed to generate the report (HTTP ${String(res.status)}).`,
        );
      }
      saveTextFile(
        dispositionFilename(res.headers.get("Content-Disposition")) ||
          "nexara-pbs-report.txt",
        await res.text(),
      );
    },
  });
}
