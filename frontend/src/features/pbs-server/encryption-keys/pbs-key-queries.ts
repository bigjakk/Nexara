import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/** The query key prefix of a server's sync encryption keys. */
export function pbsKeysKey(pbsId: string) {
  return [...pbsHostKey(pbsId), "encryption-keys"] as const;
}

/**
 * A sync encryption key as PBS lists it (CryptKey): its metadata, never the
 * key. `digest` is the configuration's, sent back with a change.
 */
export interface PBSSyncKey {
  id: string;
  kdf?: string;
  created: number;
  modified: number;
  fingerprint?: string;
  hint?: string;
  /** Epoch seconds; absent for an active key. */
  "archived-at"?: number;
  digest: string;
}

/** The server's keys, archived ones included (the tab and the sync job's pickers). */
export function usePBSEncryptionKeys(pbsId: string, enabled = true) {
  return useQuery({
    queryKey: [...pbsKeysKey(pbsId), "list"],
    queryFn: () =>
      apiClient.list<PBSSyncKey>(
        apiPath`/api/v1/pbs-servers/${pbsId}/encryption-keys?include_archived=true`,
      ),
    enabled: enabled && pbsId.length > 0,
    retry: false,
  });
}

/** What a create answers: the key file PBS made, the one time it is returned. */
export interface PBSKeyCreated {
  id: string;
  key: unknown;
}

/**
 * Add a key, generated or imported (`key` is a key file's text). The answer
 * carries the key, and the variables may: gcTime 0 keeps neither in the cache
 * once the mutation settles.
 */
export function useCreatePBSEncryptionKey(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    gcTime: 0,
    mutationFn: (body: { key_id: string; key?: string }) =>
      apiClient.post<PBSKeyCreated>(
        apiPath`/api/v1/pbs-servers/${pbsId}/encryption-keys`,
        body,
      ),
    // Also on a failure: a 409 means the list is stale, and one retry should heal it.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: pbsKeysKey(pbsId) });
    },
  });
}

/** Archive a key, or restore it (PBS only toggles; the server reads the state first). */
export function useSetPBSKeyArchived(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ key, archived }: { key: PBSSyncKey; archived: boolean }) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/encryption-keys/${key.id}`,
        { archived, digest: key.digest },
      ),
    // Also on a failure: a 409 means the list is stale, and one retry should heal it.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: pbsKeysKey(pbsId) });
    },
  });
}

/** Remove a key; PBS refuses one a sync job uses, and the toast says so. */
export function useDeletePBSEncryptionKey(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (key: PBSSyncKey) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/encryption-keys/${key.id}?digest=${key.digest}`,
      ),
    // Also on a failure: a 409 means the list is stale, and one retry should heal it.
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: pbsKeysKey(pbsId) });
    },
  });
}
