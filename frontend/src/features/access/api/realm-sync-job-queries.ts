import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** A realm sync job as Proxmox lists it (Datacenter > Permissions > Realms > Realm Sync Jobs). */
export interface RealmSyncJob {
  id: string;
  enabled: boolean;
  realm: string;
  schedule: string;
  scope?: string;
  "enable-new"?: boolean;
  /** Joined by ";", or "none". */
  "remove-vanished"?: string;
  comment?: string;
  /** Seconds since the epoch. */
  "last-run"?: number;
  "next-run"?: number;
}

/** What a create or an edit sends, under Proxmox's names. */
export type RealmSyncJobBody = Record<
  string,
  string | boolean | string[] | undefined
>;

const jobsKey = (clusterId: string) =>
  ["clusters", clusterId, "access", "realm-sync-jobs"] as const;

export function useRealmSyncJobs(clusterId: string, enabled = true) {
  return useQuery({
    queryKey: jobsKey(clusterId),
    queryFn: () =>
      apiClient.list<RealmSyncJob>(
        apiPath`/api/v1/clusters/${clusterId}/access/realm-sync-jobs`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}

function useInvalidateJobs(clusterId: string) {
  const qc = useQueryClient();
  return () => qc.invalidateQueries({ queryKey: jobsKey(clusterId) });
}

/** Adds a job; a 409 of the guard is sent again with force. */
export function useCreateRealmSyncJob(clusterId: string) {
  const invalidate = useInvalidateJobs(clusterId);
  return useMutation({
    mutationFn: ({
      body,
      force,
    }: {
      body: RealmSyncJobBody;
      force?: boolean;
    }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/access/realm-sync-jobs?${queryParams({ force: force ? "true" : undefined })}`,
        body,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useUpdateRealmSyncJob(clusterId: string, id: string) {
  const invalidate = useInvalidateJobs(clusterId);
  return useMutation({
    mutationFn: ({
      body,
      force,
    }: {
      body: RealmSyncJobBody;
      force?: boolean;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/access/realm-sync-jobs/${id}?${queryParams({ force: force ? "true" : undefined })}`,
        body,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useDeleteRealmSyncJob(clusterId: string) {
  const invalidate = useInvalidateJobs(clusterId);
  return useMutation({
    mutationFn: (id: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/access/realm-sync-jobs/${id}`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

/**
 * A realm's own sync defaults, read when a new job picks its realm (Proxmox's
 * editor seeds Scope, Enable new and Remove vanished from them).
 */
export function useRealmSyncDefaults(clusterId: string) {
  const qc = useQueryClient();
  return (realm: string) =>
    qc.query({
      queryKey: ["clusters", clusterId, "access", "domains", realm],
      queryFn: () =>
        apiClient.get<{ "sync-defaults-options"?: string }>(
          apiPath`/api/v1/clusters/${clusterId}/access/domains/${realm}`,
        ),
      staleTime: 0,
    });
}
