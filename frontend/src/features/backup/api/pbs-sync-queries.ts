import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import type { PBSNamespace } from "./pbs-namespace-queries";
import type {
  PBSRemote,
  PBSRemoteDatastore,
  PBSRemoteGroup,
  PBSSyncJobRead,
  SyncJobChange,
  SyncJobCreate,
} from "../types/pbs-sync";

/** The collected sync jobs, which a write updates at once. */
function syncJobsKey(pbsId: string) {
  return ["pbs-servers", pbsId, "sync-jobs"];
}

/**
 * One sync job's configuration and digest, read live and afresh as an editor
 * opens: the digest its save sends is the one it opened with.
 */
export function useSyncJob(pbsId: string, jobId: string) {
  return useQuery({
    queryKey: [...syncJobsKey(pbsId), jobId],
    queryFn: () =>
      apiClient.get<PBSSyncJobRead>(
        apiPath`/api/v1/pbs-servers/${pbsId}/sync-jobs/${jobId}`,
      ),
    enabled: pbsId.length > 0 && jobId.length > 0,
    staleTime: 0,
  });
}

/** Add a sync job. Its dialog shows a failure itself (useSaveOutcome). */
export function useCreateSyncJob() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ pbsId, body }: { pbsId: string; body: SyncJobCreate }) =>
      apiClient.post<{ status: string; id: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/sync-jobs`,
        body,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({ queryKey: syncJobsKey(pbsId) });
    },
  });
}

/** Change a sync job. Its dialog shows a failure itself (useSaveOutcome). */
export function useUpdateSyncJob() {
  const queryClient = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pbsId,
      jobId,
      change,
    }: {
      pbsId: string;
      jobId: string;
      change: SyncJobChange;
    }) =>
      apiClient.put<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/sync-jobs/${jobId}`,
        change,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({ queryKey: syncJobsKey(pbsId) });
    },
  });
}

/** Remove a sync job, from a row: a failure is the app's error toast. */
export function useDeleteSyncJob() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ pbsId, jobId }: { pbsId: string; jobId: string }) =>
      apiClient.delete<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/sync-jobs/${jobId}`,
      ),
    onSuccess: (_data, { pbsId }) => {
      void queryClient.invalidateQueries({ queryKey: syncJobsKey(pbsId) });
    },
  });
}

// The remotes and their scans, for the job's pickers. A scan makes the server
// sign in to the remote, so a remote it cannot reach fails at once (no retry)
// and the picker falls back to typing.

/** The server's remotes, without their passwords. */
export function usePBSRemotes(pbsId: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "remotes"],
    queryFn: () =>
      apiClient.list<PBSRemote>(apiPath`/api/v1/pbs-servers/${pbsId}/remotes`),
    enabled: pbsId.length > 0,
    retry: false,
  });
}

/** A remote's datastores, scanned through the server. */
export function useRemoteDatastores(pbsId: string, remote: string) {
  return useQuery({
    queryKey: ["pbs-servers", pbsId, "remotes", remote, "datastores"],
    queryFn: () =>
      apiClient.list<PBSRemoteDatastore>(
        apiPath`/api/v1/pbs-servers/${pbsId}/remotes/${remote}/datastores`,
      ),
    enabled: pbsId.length > 0 && remote.length > 0,
    retry: false,
  });
}

/** The namespaces of a remote's datastore, the root first. */
export function useRemoteNamespaces(
  pbsId: string,
  remote: string,
  store: string,
) {
  return useQuery({
    queryKey: [
      "pbs-servers",
      pbsId,
      "remotes",
      remote,
      "datastores",
      store,
      "namespaces",
    ],
    queryFn: () =>
      apiClient.list<PBSNamespace>(
        apiPath`/api/v1/pbs-servers/${pbsId}/remotes/${remote}/datastores/${store}/namespaces`,
      ),
    enabled: pbsId.length > 0 && remote.length > 0 && store.length > 0,
    retry: false,
  });
}

/** The backup groups of one namespace ("" the root) of a remote's datastore. */
export function useRemoteGroups(
  pbsId: string,
  remote: string,
  store: string,
  ns: string,
) {
  return useQuery({
    queryKey: [
      "pbs-servers",
      pbsId,
      "remotes",
      remote,
      "datastores",
      store,
      "groups",
      ns,
    ],
    queryFn: () =>
      apiClient.list<PBSRemoteGroup>(
        apiPath`/api/v1/pbs-servers/${pbsId}/remotes/${remote}/datastores/${store}/groups?${queryParams({ ns: ns || undefined })}`,
      ),
    enabled: pbsId.length > 0 && remote.length > 0 && store.length > 0,
    retry: false,
  });
}
