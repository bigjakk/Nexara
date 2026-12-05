import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";

/**
 * A PBS server's realms beyond the list (usePBSRealms): the pam and pbs
 * settings, OpenID Connect, LDAP and Active Directory. Fields are PBS's own
 * names. Every key sits under the server's access key, so any realm change also
 * refreshes the list. A client key and a bind password are never read: a realm
 * says only that a client key is set.
 */

/** The realm kinds that take a type's own routes. */
export type PBSRealmKind = "pam" | "pbs" | "openid" | "ldap" | "ad";

export type PBSDirectoryKind = "ldap" | "ad";

const realmKey = (pbsId: string) =>
  [...pbsHostKey(pbsId), "access", "realm"] as const;

/** Sent back with a change, so a realm file that changed since is refused. */
interface SaveToken {
  save_token: string;
}

export interface PBSSimpleRealmRead extends SaveToken {
  realm: string;
  type: string;
  comment?: string;
  default?: boolean;
}

export interface PBSOpenIDRealmRead extends SaveToken {
  realm: string;
  "issuer-url": string;
  "client-id": string;
  "client-key-set": boolean;
  autocreate?: boolean;
  "username-claim"?: string;
  scopes?: string;
  prompt?: string;
  "acr-values"?: string;
  audiences?: string;
  comment?: string;
  default?: boolean;
}

export function usePBSSimpleRealm(pbsId: string, kind: "pam" | "pbs") {
  return useQuery({
    queryKey: [...realmKey(pbsId), kind],
    queryFn: () =>
      apiClient.get<PBSSimpleRealmRead>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}`,
      ),
    retry: false,
  });
}

export function usePBSOpenIDRealm(pbsId: string, realm: string) {
  return useQuery({
    queryKey: [...realmKey(pbsId), "openid", realm],
    queryFn: () =>
      apiClient.get<PBSOpenIDRealmRead>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/openid/${realm}`,
      ),
    retry: false,
  });
}

/** A change to a realm: the realm list and every realm read are read again. */
export function useInvalidateRealms(pbsId: string) {
  const qc = useQueryClient();
  return () =>
    qc.invalidateQueries({ queryKey: [...pbsHostKey(pbsId), "access"] });
}

/** What a change sends: only what moved, the properties to clear as delete, and the read's token. */
export interface PBSRealmChange {
  delete?: string[];
  save_token: string;
  [key: string]: string | boolean | number | string[] | undefined;
}

export function useUpdatePBSSimpleRealm(pbsId: string, kind: "pam" | "pbs") {
  const invalidate = useInvalidateRealms(pbsId);
  return useMutation({
    mutationFn: (body: PBSRealmChange) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}`,
        body,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useCreatePBSOpenIDRealm(pbsId: string) {
  const invalidate = useInvalidateRealms(pbsId);
  return useMutation({
    mutationFn: (body: Record<string, string | boolean>) =>
      apiClient.post(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/openid`,
        body,
      ),
    // The body holds a client key or a bind password: nothing is kept once it settles.
    gcTime: 0,
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useUpdatePBSOpenIDRealm(pbsId: string, realm: string) {
  const invalidate = useInvalidateRealms(pbsId);
  return useMutation({
    mutationFn: (body: PBSRealmChange) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/openid/${realm}`,
        body,
      ),
    // The body holds a client key or a bind password: nothing is kept once it settles.
    gcTime: 0,
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

/** Removes an OpenID, LDAP or Active Directory realm. */
export function useDeletePBSRealm(pbsId: string) {
  const invalidate = useInvalidateRealms(pbsId);
  return useMutation({
    mutationFn: ({ kind, realm }: { kind: PBSRealmKind; realm: string }) =>
      apiClient.delete(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}/${realm}`,
      ),
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

/** An LDAP or Active Directory realm. PBS never answers the bind password. */
export interface PBSLDAPRealmRead extends SaveToken {
  realm: string;
  type: string;
  server1: string;
  server2?: string;
  port?: number;
  mode?: string;
  verify?: boolean;
  capath?: string;
  "base-dn"?: string;
  "bind-dn"?: string;
  "user-attr"?: string;
  filter?: string;
  "user-classes"?: string;
  "sync-attributes"?: string;
  "sync-defaults-options"?: string;
  comment?: string;
  default?: boolean;
}

export function usePBSDirectoryRealm(
  pbsId: string,
  kind: PBSDirectoryKind,
  realm: string,
  opts: { fresh?: boolean } = {},
) {
  return useQuery({
    queryKey: [...realmKey(pbsId), kind, realm],
    ...(opts.fresh === true ? { staleTime: 0 } : {}),
    queryFn: () =>
      apiClient.get<PBSLDAPRealmRead>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}/${realm}`,
      ),
    retry: false,
  });
}

export function useCreatePBSDirectoryRealm(
  pbsId: string,
  kind: PBSDirectoryKind,
) {
  const invalidate = useInvalidateRealms(pbsId);
  return useMutation({
    mutationFn: (body: Record<string, string | boolean | number>) =>
      apiClient.post(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}`,
        body,
      ),
    // The body holds a client key or a bind password: nothing is kept once it settles.
    gcTime: 0,
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

export function useUpdatePBSDirectoryRealm(
  pbsId: string,
  kind: PBSDirectoryKind,
  realm: string,
) {
  const invalidate = useInvalidateRealms(pbsId);
  return useMutation({
    mutationFn: (body: PBSRealmChange) =>
      apiClient.put(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}/${realm}`,
        body,
      ),
    // The body holds a client key or a bind password: nothing is kept once it settles.
    gcTime: 0,
    ...errorsHandledLocally,
    onSuccess: invalidate,
  });
}

/** What a realm sync is asked: PBS's own three, each only when set. */
export interface PBSRealmSyncRequest {
  "dry-run": boolean;
  "enable-new": boolean;
  "remove-vanished"?: string;
}

/** Starts a realm's user sync; PBS answers the task's UPID. */
export function useSyncPBSRealm(
  pbsId: string,
  kind: PBSDirectoryKind,
  realm: string,
) {
  return useMutation({
    mutationFn: (body: PBSRealmSyncRequest) =>
      apiClient.post<{ upid: string }>(
        apiPath`/api/v1/pbs-servers/${pbsId}/access/domains/${kind}/${realm}/sync`,
        body,
      ),
    ...errorsHandledLocally,
  });
}
