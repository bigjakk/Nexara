import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/**
 * A PBS server's access control (Configuration > Access Control in PBS): its
 * users, API tokens, ACL entries, roles and second factors. Every key starts
 * with pbsHostKey(pbsId), so an event for the server refreshes them together.
 * Fields are PBS's own names. A token's secret is never in a query: the
 * mutations that carry one hold no result once they settle (gcTime 0), and
 * their callers keep it in component state.
 */

export interface PBSToken {
  tokenid: string;
  "token-name"?: string;
  comment?: string;
  /** Absent while enabled, which PBS does not write. */
  enable?: boolean;
  /** Seconds since the epoch; absent or 0 is never. */
  expire?: number;
  digest?: string;
}

export interface PBSUser {
  userid: string;
  comment?: string;
  email?: string;
  firstname?: string;
  lastname?: string;
  enable?: boolean;
  expire?: number;
  tokens?: PBSToken[];
  "totp-locked"?: boolean;
  "tfa-locked-until"?: number;
  digest?: string;
}

export interface PBSRealm {
  realm: string;
  type: string;
  comment?: string;
  default?: boolean;
}

export interface PBSACLEntry {
  path: string;
  ugid: string;
  ugid_type: "user" | "group";
  roleid: string;
  propagate: boolean;
}

export interface PBSRole {
  roleid: string;
  comment?: string;
  privs: string[];
}

export interface PBSTFAEntry {
  type: string;
  id: string;
  description: string;
  created: number;
  enable?: boolean;
}

export interface PBSTFAUser {
  userid: string;
  entries: PBSTFAEntry[];
  "totp-locked"?: boolean;
  "tfa-locked-until"?: number;
}

/** PBS's map of ACL path to each privilege held there and whether it propagates. */
export type PBSPermissionMap = Record<string, Record<string, boolean>>;

const accessKey = (pbsId: string) => [...pbsHostKey(pbsId), "access"] as const;

export function usePBSUsers(
  pbsId: string,
  opts: { includeTokens?: boolean; enabled?: boolean } = {},
) {
  const includeTokens = opts.includeTokens === true;
  return useQuery({
    queryKey: [...accessKey(pbsId), "users", { includeTokens }],
    queryFn: () =>
      apiClient.list<PBSUser>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users?${queryParams({ include_tokens: includeTokens ? "true" : undefined })}`,
      ),
    enabled: opts.enabled !== false && pbsId.length > 0,
    retry: false,
  });
}

/** One user with the digest of PBS's user file, for an editor that sends it back. */
export function usePBSUser(pbsId: string, userid: string) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "user", userid],
    queryFn: () =>
      apiClient.get<PBSUser>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}`,
      ),
    retry: false,
  });
}

export function usePBSToken(pbsId: string, userid: string, name: string) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "token", userid, name],
    queryFn: () =>
      apiClient.get<PBSToken>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}/token/${name}`,
      ),
    retry: false,
  });
}

export function usePBSRealms(pbsId: string) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "realms"],
    queryFn: () =>
      apiClient.list<PBSRealm>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains`,
      ),
    retry: false,
  });
}

export function usePBSRoles(pbsId: string) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "roles"],
    queryFn: () =>
      apiClient.list<PBSRole>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/roles`,
      ),
    staleTime: 5 * 60_000,
    retry: false,
  });
}

export function usePBSACL(pbsId: string) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "acl"],
    queryFn: () =>
      apiClient.list<PBSACLEntry>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/acl`,
      ),
    retry: false,
  });
}

export function usePBSTFA(pbsId: string) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "tfa"],
    queryFn: () =>
      apiClient.list<PBSTFAUser>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/tfa`,
      ),
    retry: false,
  });
}

/** PBS's Show Permissions: the privileges authId holds, on path or on every path. */
export function usePBSAccessPermissions(
  pbsId: string,
  authId: string,
  path = "",
) {
  return useQuery({
    queryKey: [...accessKey(pbsId), "permissions", authId, path],
    queryFn: () =>
      apiClient.get<PBSPermissionMap>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/permissions?${queryParams({ auth_id: authId, path: path === "" ? undefined : path })}`,
      ),
    retry: false,
  });
}

/** A change to what the screens above read: all of them are read again. */
function useInvalidateAccess(pbsId: string) {
  const qc = useQueryClient();
  return () => qc.invalidateQueries({ queryKey: accessKey(pbsId) });
}

export interface PBSUserInput {
  comment?: string;
  email?: string;
  firstname?: string;
  lastname?: string;
  enable?: boolean;
  expire?: number;
}

export function useCreatePBSUser(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: (input: PBSUserInput & { userid: string; password?: string }) =>
      apiClient.post(apiPath`/api/v1/pbs-servers/${pbsId}/access/users`, input),
    ...errorsHandledLocally,
    // A refused password leaves the user created, so the list is read again either way.
    onSettled: invalidate,
  });
}

export function useUpdatePBSUser(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({
      userid,
      force,
      ...data
    }: PBSUserInput & {
      userid: string;
      delete?: string[];
      digest?: string;
      force?: boolean;
    }) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}?${queryParams({ force: force ? "true" : undefined })}`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useDeletePBSUser(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({ userid, force }: { userid: string; force?: boolean }) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useUnlockPBSUserTFA(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: (userid: string) =>
      apiClient.put<{ was_locked: boolean }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}/unlock-tfa`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

/** What PBS answers once for a token it made or regenerated; the caller keeps it in state and drops it. */
export interface PBSTokenSecretAnswer {
  status: string;
  tokenid: string;
  secret: string;
}

export interface PBSTokenInput {
  comment?: string;
  enable?: boolean;
  expire?: number;
}

/**
 * The mutations that carry a secret (gcTime 0) hold no result once they
 * settle: the secret is in the answer to the request that made it and in the
 * state of the component that shows it, and in no cache.
 */
export function useCreatePBSToken(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({
      userid,
      name,
      ...data
    }: PBSTokenInput & { userid: string; name: string }) =>
      apiClient.post<PBSTokenSecretAnswer>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}/token/${name}`,
        data,
      ),
    ...errorsHandledLocally,
    gcTime: 0,
    onSuccess: invalidate,
  });
}

/** A token's change; with regenerate the answer carries the new secret (gcTime 0, as above). */
export function useUpdatePBSToken(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({
      userid,
      name,
      force,
      ...data
    }: PBSTokenInput & {
      userid: string;
      name: string;
      regenerate?: boolean;
      delete?: string[];
      digest?: string;
      force?: boolean;
    }) =>
      apiClient.put<Partial<PBSTokenSecretAnswer>>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}/token/${name}?${queryParams({ force: force ? "true" : undefined })}`,
        data,
      ),
    ...errorsHandledLocally,
    gcTime: 0,
    onSuccess: invalidate,
  });
}

export function useDeletePBSToken(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({
      userid,
      name,
      force,
    }: {
      userid: string;
      name: string;
      force?: boolean;
    }) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/users/${userid}/token/${name}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

/** Regenerates the token Nexara uses and stores the new secret; the answer carries none. */
export function useRotatePBSToken(pbsId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      apiClient.post<{ status: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/rotate-token`,
      ),
    ...errorsHandledLocally,
    // The server's own reads were made with the old secret: all are read again.
    onSettled: () => qc.invalidateQueries({ queryKey: pbsHostKey(pbsId) }),
  });
}

export interface PBSACLChange {
  path: string;
  role: string;
  authId: string;
  propagate?: boolean;
  /** Removes the entry instead of adding it. */
  remove?: boolean;
  force?: boolean;
}

/** PBS's ACL update: a grant, or with remove the entry's removal. */
export function useUpdatePBSACL(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({ path, role, authId, propagate, remove, force }: PBSACLChange) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/acl?${queryParams({ force: force ? "true" : undefined })}`,
        {
          path,
          role,
          "auth-id": authId,
          ...(propagate === undefined ? {} : { propagate }),
          ...(remove === true ? { delete: true } : {}),
        },
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useUpdatePBSTFAEntry(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({
      userid,
      id,
      ...data
    }: {
      userid: string;
      id: string;
      description?: string;
      enable?: boolean;
    }) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/tfa/${userid}/${id}`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useDeletePBSTFAEntry(pbsId: string) {
  const invalidate = useInvalidateAccess(pbsId);
  return useMutation({
    mutationFn: ({ userid, id }: { userid: string; id: string }) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/tfa/${userid}/${id}`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}
