import { useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

export interface SyncAccessRealmBody {
  scope?: string;
  /** Left out, the realm's own default applies. */
  enable_new?: boolean;
  /** Joined by ";", or "none": always sent, so what is confirmed is what runs. */
  remove_vanished: string;
  dry_run: boolean;
}

/**
 * Starts a realm sync as a task (POST .../access/domains/:realm/sync). The
 * dialog shows its failure, and answers the server's 409 about Nexara's own
 * token with an override that sends it again with force.
 */
export function useSyncAccessRealm(clusterId: string, realm: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      body,
      force,
    }: {
      body: SyncAccessRealmBody;
      force?: boolean;
    }) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/clusters/${clusterId}/access/domains/${realm}/sync?${queryParams({ force: force ? "true" : undefined })}`,
        body,
      ),
    ...errorsHandledLocally,
    onSuccess: (_res, { body }) => {
      // A preview writes nothing; a sync changes users, groups and ACLs.
      if (!body.dry_run) {
        void qc.invalidateQueries({
          queryKey: ["clusters", clusterId, "access"],
        });
      }
    },
  });
}
