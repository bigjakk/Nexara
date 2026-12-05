import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { PBSRemote } from "@/features/backup/types/pbs-sync";

/** The key prefix of a server's remotes, shared with the sync job pickers' list. */
export function pbsRemotesKey(pbsId: string) {
  return ["pbs-servers", pbsId, "remotes"] as const;
}

/** One remote as the single read answers it: no password, and a save token. */
export interface PBSRemoteRead extends PBSRemote {
  "use-node-proxy"?: boolean;
  /** Sent back with a change, so a remote.cfg that changed since is refused. */
  save_token: string;
}

/** One remote, read live for the editor (usePinnedRead pins the first answer). */
export function usePBSRemote(pbsId: string, name: string) {
  return useQuery({
    queryKey: [...pbsRemotesKey(pbsId), "one", name],
    queryFn: () =>
      apiClient.get<PBSRemoteRead>(
        apiPath`/api/v1/pbs-servers/${pbsId}/remotes/${name}`,
      ),
    enabled: pbsId.length > 0 && name.length > 0,
    retry: false,
    gcTime: 0,
  });
}

/** What a create or a change sends; keys are PBS's names. */
export interface PBSRemoteSave {
  name: string;
  host?: string;
  port?: number;
  "auth-id"?: string;
  password?: string;
  fingerprint?: string;
  comment?: string;
  "use-node-proxy"?: boolean;
  delete?: string[];
  save_token?: string;
}

/**
 * Create (POST) or change (PUT) a remote. The dialog shows a failure, and the
 * password the variables carry is not kept once the mutation settles (gcTime 0).
 */
export function useSavePBSRemote(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: ({ create, ...body }: PBSRemoteSave & { create: boolean }) => {
      if (create) {
        return apiClient.post(
          apiPath`/api/v1/pbs-servers/${pbsId}/remotes`,
          body,
        );
      }
      // A change names the remote in its path, and the registry refuses it in the body too.
      const { name, ...rest } = body;
      return apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/remotes/${name}`,
        rest,
      );
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pbsRemotesKey(pbsId) });
    },
  });
}

/** Remove a remote; PBS refuses one a sync job uses, and the toast says so. */
export function useDeletePBSRemote(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (remote: PBSRemote) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/remotes/${remote.name}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: pbsRemotesKey(pbsId) });
    },
  });
}
