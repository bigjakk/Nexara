import { useMutation, useQuery, type QueryClient } from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { useRefreshInterval } from "@/lib/refresh-interval";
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

/** An S3 datastore's counters since they were last reset (PBS 4.1.7). */
export interface PBSS3Statistics {
  downloaded: number;
  uploaded: number;
  get: number;
  post: number;
  put: number;
  head: number;
  delete: number;
}

/** What the statistics read answers: null counters for a datastore that has none. */
export interface PBSDatastoreS3Status {
  "backend-type": string;
  "s3-statistics": PBSS3Statistics | null;
}

/** An S3 datastore's counters, read live and again each minute. */
export function usePBSS3Statistics(
  pbsId: string,
  store: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "s3-statistics"],
    queryFn: () =>
      apiClient.get<PBSDatastoreS3Status>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/s3-statistics`,
      ),
    enabled: enabled && pbsId.length > 0 && store.length > 0,
    refetchInterval: 60_000,
    retry: false,
  });
}

/** Refresh an S3 datastore's cache from its bucket: a task. A failure is the app's toast. */
export function useRefreshPBSS3Datastore(pbsId: string) {
  return useMutation({
    mutationFn: (store: string) =>
      apiClient.post<DatastoreTask>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/s3-refresh`,
      ),
  });
}

/** Groups holding snapshots and those snapshots, one backup type; PBS leaves out a type with none. */
export interface PBSTypeCounts {
  groups: number;
  snapshots: number;
}

/** A datastore's verbose status: per-type counts, and the sizes PBS gives a caller that may audit. */
export interface PBSDatastoreStatusDetail {
  total: number;
  used: number;
  avail: number;
  counts?: Partial<Record<"ct" | "host" | "vm" | "other", PBSTypeCounts>>;
  "backend-type"?: string;
}

/** The tasks running on a datastore, which a maintenance mode waits on. */
export interface PBSActiveOperations {
  read: number;
  write: number;
}

/** A datastore's backup counts (PBS's Summary, "Backup Count"), re-read each minute. */
export function usePBSDatastoreCounts(pbsId: string, store: string) {
  const refetchInterval = useRefreshInterval(60_000);
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "status", "verbose"],
    queryFn: () =>
      apiClient.get<PBSDatastoreStatusDetail>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/status?verbose=true`,
      ),
    enabled: pbsId.length > 0 && store.length > 0,
    refetchInterval,
    retry: false,
  });
}

/** The tasks running on a datastore, polled (every 3 s, as PBS's GUI does) only while `enabled`. */
export function usePBSActiveOperations(
  pbsId: string,
  store: string,
  enabled: boolean,
) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "datastores", store, "active-operations"],
    queryFn: () =>
      apiClient.get<PBSActiveOperations>(
        apiPath`/api/v1/pbs-servers/${pbsId}/datastores/${store}/active-operations`,
      ),
    enabled: enabled && pbsId.length > 0 && store.length > 0,
    // PBS's own 3 s poll, fixed: the refresh preference does not stretch it.
    refetchInterval: enabled ? 3000 : false,
    retry: false,
  });
}
