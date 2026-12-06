import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";

import type { ClusterResponse } from "@/types/api";

import type { TokenPolicyRead } from "../lib/token-policy";

/**
 * Proxmox access control for a single cluster: PVE users, API tokens, groups,
 * roles and ACLs.
 *
 * This is the CLUSTER's own access model, not Nexara's. Nexara's local users
 * and roles live under features/admin.
 *
 * Every path is built with apiPath (lib/api-path.ts), which encodes each
 * segment — these identifiers legally contain characters that must be encoded,
 * a PVE user id is "name@realm" — and refuses a group or role named "." or
 * "..": Proxmox admits both, and no browser can send either as a segment.
 */

/** A PVE user as returned by the list endpoint (groups is comma-separated). */
export interface AccessUser {
  userid: string;
  enable?: boolean;
  expire?: number;
  firstname?: string;
  lastname?: string;
  email?: string;
  comment?: string;
  groups?: string;
  /** Whether Proxmox's keys field is set; its value (possibly TOTP secrets) is never sent. */
  has_keys?: boolean;
  "realm-type"?: string;
  "totp-locked"?: boolean;
  "tfa-locked-until"?: number;
  /** The user's API tokens, metadata only (never a secret). */
  tokens?: AccessToken[] | null;
  [key: string]: unknown;
}

/**
 * A PVE user as returned by the detail endpoint.
 *
 * Note groups is an ARRAY here where the list endpoint sends a comma-separated
 * string — that difference is Proxmox's, not ours.
 */
export interface AccessUserDetail {
  userid: string;
  enable?: boolean;
  expire?: number;
  firstname?: string;
  lastname?: string;
  email?: string;
  comment?: string;
  groups?: string[];
  /** Whether Proxmox's keys field is set; its value (possibly TOTP secrets) is never sent. */
  has_keys?: boolean;
  [key: string]: unknown;
}

export interface AccessToken {
  userid: string;
  tokenid: string;
  comment?: string;
  expire?: number;
  privsep?: boolean;
  [key: string]: unknown;
}

/**
 * The one-shot result of minting or regenerating a token.
 *
 * `value` is the secret. Proxmox has no read-back endpoint, so this is the only
 * time it will ever exist outside the cluster. It must be shown to the operator
 * immediately and never persisted anywhere by the browser.
 */
export interface AccessTokenCreated {
  "full-tokenid": string;
  value: string;
  info?: { comment?: string; expire?: number; privsep?: boolean };
}

export interface AccessGroup {
  groupid: string;
  comment?: string;
  users?: string;
  [key: string]: unknown;
}

export interface AccessGroupDetail {
  groupid: string;
  comment?: string;
  members?: string[];
  [key: string]: unknown;
}

export interface AccessRole {
  roleid: string;
  privs?: string;
  special?: boolean;
  [key: string]: unknown;
}

export interface AccessACLEntry {
  path: string;
  type: string;
  ugid: string;
  roleid: string;
  propagate?: boolean;
  [key: string]: unknown;
}

export interface AccessDomain {
  realm: string;
  type?: string;
  comment?: string;
  tfa?: string;
  default?: boolean;
  [key: string]: unknown;
}

/**
 * One realm's configuration, under Proxmox's key names (Auth/LDAP.pm, AD.pm,
 * OpenId.pm). Never its secrets: no client key, Yubico API key or bind password
 * is ever sent, and no digest either; a writer is told only whether the first
 * two are set.
 */
export interface AccessDomainDetail extends AccessDomain {
  /** A writer's token for the realm file as read: sent back with a change. */
  save_token?: string;
  /** Whether an OpenID client key and a Yubico API key are stored (a writer's to know). */
  client_key_set?: boolean;
  tfa_key_set?: boolean;
  /** The rest of the two-factor setting: TOTP digits and step, a Yubico API id and url. */
  tfa_options?: { digits?: number; step?: number; id?: string; url?: string };
  server1?: string;
  server2?: string;
  port?: number;
  mode?: string;
  secure?: boolean;
  verify?: boolean;
  base_dn?: string;
  bind_dn?: string;
  user_attr?: string;
  filter?: string;
  user_classes?: string;
  group_dn?: string;
  group_filter?: string;
  group_classes?: string;
  group_name_attr?: string;
  sync_attributes?: string;
  "sync-defaults-options"?: string;
  "case-sensitive"?: boolean;
  domain?: string;
  "issuer-url"?: string;
  "client-id"?: string;
  autocreate?: boolean;
  "username-claim"?: string;
  scopes?: string;
  prompt?: string;
  "acr-values"?: string;
  "groups-claim"?: string;
  "groups-autocreate"?: boolean;
  "groups-overwrite"?: boolean;
  "query-userinfo"?: boolean;
  audiences?: string;
}

/** path -> privilege -> propagate. */
export type AccessPermissions = Record<string, Record<string, boolean>>;

/**
 * Opts a mutation out of the global error toast in lib/query-client.ts.
 *
 * That toast is a safety net for mutations with no error handling of their own.
 * It checks `mutation.options.onError`, which only sees callbacks given to
 * useMutation — not the per-call ones passed to mutate(). So a mutation whose
 * component already renders the failure gets it reported twice without this.
 *
 * What the component does with the failure cannot be left to the callbacks it
 * gives mutate(), though: those are dropped once it unmounts — a dialog
 * dismissed while the request is out, a page left, a session ended — and then
 * neither they nor the net would report the failure. So a caller settles the
 * save through `mutateAsync` and useSaveOutcome (hooks/useSaveOutcome.ts), which
 * hands the outcome to the dialog while it is there and toasts a failure,
 * naming the object, once it is not. A hook opted out and settled any other way
 * loses its failures.
 *
 * Apply it ONLY where the component surfaces the error somewhere the operator
 * is looking at the moment it happens — an open dialog, or a banner in the
 * section body. Applying it to a mutation that relies on the toast makes the
 * failure silent, which is strictly worse than reporting it twice.
 */
const errorsHandledLocally = { onError: () => undefined };

const key = (clusterId: string, ...rest: string[]) => [
  "clusters",
  clusterId,
  "access",
  ...rest,
];

/** Invalidates every access query for a cluster. */
function invalidateAccess(
  qc: ReturnType<typeof useQueryClient>,
  clusterId: string,
) {
  void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "access"] });
}

// ── Users ──────────────────────────────────────────────────────────────

export function useAccessUsers(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "users"),
    queryFn: () =>
      apiClient.list<AccessUser>(
        apiPath`/api/v1/clusters/${clusterId}/access/users`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useAccessUser(clusterId: string, userid: string) {
  return useQuery({
    queryKey: key(clusterId, "users", userid),
    queryFn: () =>
      apiClient.get<AccessUserDetail>(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}`,
      ),
    enabled: clusterId.length > 0 && userid.length > 0,
  });
}

export interface CreateAccessUserInput {
  userid: string;
  password?: string;
  comment?: string;
  email?: string;
  firstname?: string;
  lastname?: string;
  groups?: string;
  enable?: boolean;
  expire?: number;
}

export function useCreateAccessUser(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: CreateAccessUserInput) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/access/users`, data),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

/**
 * An edit to the account userid names: each other field is optional, and an
 * omitted one is left as it is.
 */
export type UpdateAccessUserInput = { userid: string } & Omit<
  CreateAccessUserInput,
  "userid" | "password"
>;

export function useUpdateAccessUser(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    // force is the override for an edit that would cut Nexara off from the
    // cluster — disabling, expiring or regrouping the account it
    // authenticates as. It goes in the query, where the route declares it,
    // and never in the body.
    mutationFn: ({
      userid,
      force,
      ...data
    }: UpdateAccessUserInput & { force?: boolean }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}?${queryParams({ force: force ? "true" : undefined })}`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

export function useDeleteAccessUser(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ userid, force }: { userid: string; force?: boolean }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

// ── API tokens ─────────────────────────────────────────────────────────

export function useAccessTokens(clusterId: string, userid: string) {
  return useQuery({
    queryKey: key(clusterId, "users", userid, "tokens"),
    queryFn: () =>
      apiClient.list<AccessToken>(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}/tokens`,
      ),
    enabled: clusterId.length > 0 && userid.length > 0,
  });
}

export function useCreateAccessToken(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      userid,
      tokenid,
      ...data
    }: {
      userid: string;
      tokenid: string;
      comment?: string;
      expire?: number;
      privsep?: boolean;
    }) =>
      apiClient.post<AccessTokenCreated>(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}/tokens/${tokenid}`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

export function useUpdateAccessToken(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      userid,
      tokenid,
      force,
      ...data
    }: {
      userid: string;
      tokenid: string;
      force?: boolean;
      comment?: string;
      expire?: number;
      privsep?: boolean;
      regenerate?: boolean;
    }) =>
      apiClient.put<AccessTokenCreated>(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}/tokens/${tokenid}?${queryParams({ force: force ? "true" : undefined })}`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

/**
 * The datacenter token policy the token dialog follows, read again each time a
 * dialog opens, as Proxmox's own reads it: it can change while Nexara is open.
 * Not retried: the dialog waits for it, and without it Proxmox still enforces
 * the policy when the token is saved.
 */
export function useTokenPolicy(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "token-policy"),
    queryFn: () =>
      apiClient.get<TokenPolicyRead>(
        apiPath`/api/v1/clusters/${clusterId}/access/token-policy`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 0,
    refetchOnMount: "always",
    retry: false,
  });
}

export function useDeleteAccessToken(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({
      userid,
      tokenid,
      force,
    }: {
      userid: string;
      tokenid: string;
      force?: boolean;
    }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}/tokens/${tokenid}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

// ── Groups ─────────────────────────────────────────────────────────────

export function useAccessGroups(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "groups"),
    queryFn: () =>
      apiClient.list<AccessGroup>(
        apiPath`/api/v1/clusters/${clusterId}/access/groups`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useAccessGroup(clusterId: string, groupid: string) {
  return useQuery({
    queryKey: key(clusterId, "groups", groupid),
    queryFn: () =>
      apiClient.get<AccessGroupDetail>(
        apiPath`/api/v1/clusters/${clusterId}/access/groups/${groupid}`,
      ),
    enabled: clusterId.length > 0 && groupid.length > 0,
  });
}

export function useCreateAccessGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { groupid: string; comment?: string }) =>
      apiClient.post(
        apiPath`/api/v1/clusters/${clusterId}/access/groups`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

export function useUpdateAccessGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ groupid, comment }: { groupid: string; comment: string }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/access/groups/${groupid}`,
        { comment },
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

/**
 * force is the override for a delete of a group the user of Nexara's own token
 * is in. The caller answers that refusal with its override and toasts any other
 * failure itself, so the global toast is off.
 */
export function useDeleteAccessGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ groupid, force }: { groupid: string; force?: boolean }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/access/groups/${groupid}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

// ── Roles ──────────────────────────────────────────────────────────────

export function useAccessRoles(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "roles"),
    queryFn: () =>
      apiClient.list<AccessRole>(
        apiPath`/api/v1/clusters/${clusterId}/access/roles`,
      ),
    enabled: clusterId.length > 0,
  });
}

export function useCreateAccessRole(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: { roleid: string; privs: string }) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/access/roles`, data),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

export function useUpdateAccessRole(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    // privs is always sent: the API rejects an omitted value rather than
    // treating it as "clear", because clearing strips every privilege. force is
    // the override for an edit that removes privileges from a role Nexara's own
    // token holds.
    mutationFn: ({
      roleid,
      privs,
      force,
    }: {
      roleid: string;
      privs: string;
      force?: boolean;
    }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/access/roles/${roleid}?${queryParams({ force: force ? "true" : undefined })}`,
        {
          privs,
        },
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

/**
 * force is the override for a delete of a role Nexara's own token holds. As
 * with useDeleteAccessGroup, the caller toasts any other failure itself.
 */
export function useDeleteAccessRole(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ roleid, force }: { roleid: string; force?: boolean }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/access/roles/${roleid}?${queryParams({ force: force ? "true" : undefined })}`,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

// ── ACL ────────────────────────────────────────────────────────────────

export function useAccessACL(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "acl"),
    queryFn: () =>
      apiClient.list<AccessACLEntry>(
        apiPath`/api/v1/clusters/${clusterId}/access/acl`,
      ),
    enabled: clusterId.length > 0,
  });
}

export interface UpdateACLInput {
  path: string;
  roles: string;
  users?: string;
  groups?: string;
  tokens?: string;
  propagate?: boolean;
  delete?: boolean;
}

/**
 * Grants, or revokes when `delete` is set — Proxmox uses one endpoint for both.
 *
 * Because both directions share this mutation, the global toast is suppressed
 * for both. AccessACLSection therefore has to surface revoke failures itself,
 * not only the grant-dialog ones.
 */
export function useUpdateAccessACL(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    // force is the override for a change to an entry Nexara's own token, its
    // user or one of the user's groups holds. It goes in the query.
    mutationFn: ({ force, ...data }: UpdateACLInput & { force?: boolean }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/access/acl?${queryParams({ force: force ? "true" : undefined })}`,
        data,
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

// ── Second factors (read only) and Unlock TFA ──────────────────────────

/** One second factor as Proxmox lists it; never a key or a code. */
export interface AccessTFAEntry {
  id: string;
  type: string;
  description: string;
  created: number;
  enable: boolean;
}

export interface AccessUserTFA {
  userid: string;
  entries: AccessTFAEntry[];
  "totp-locked": boolean;
  "tfa-locked-until": number;
}

/** Every user's second factors Proxmox shows Nexara's token. */
export function useAccessTFA(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "tfa"),
    queryFn: () =>
      apiClient.list<AccessUserTFA>(
        apiPath`/api/v1/clusters/${clusterId}/access/tfa`,
      ),
    enabled: clusterId.length > 0,
  });
}

/** Lifts a user's second-factor lock; the answer says whether it was locked. */
export function useUnlockAccessUserTFA(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (userid: string) =>
      apiClient.put<{ was_locked: boolean }>(
        apiPath`/api/v1/clusters/${clusterId}/access/users/${userid}/unlock-tfa`,
        {},
      ),
    ...errorsHandledLocally,
    onSuccess: () => {
      invalidateAccess(qc, clusterId);
    },
  });
}

// ── Realms + capability probe ──────────────────────────────────────────

export function useAccessDomains(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "domains"),
    queryFn: () =>
      apiClient.list<AccessDomain>(
        apiPath`/api/v1/clusters/${clusterId}/access/domains`,
      ),
    enabled: clusterId.length > 0,
  });
}

/** One realm's configuration, read when its Details open. */
export function useAccessDomain(clusterId: string, realm: string) {
  return useQuery({
    queryKey: key(clusterId, "domains", realm),
    queryFn: () =>
      apiClient.get<AccessDomainDetail>(
        apiPath`/api/v1/clusters/${clusterId}/access/domains/${realm}`,
      ),
    enabled: clusterId.length > 0 && realm.length > 0,
  });
}

/**
 * What Nexara's own cluster credential is permitted to do.
 *
 * The upstream endpoint answers for any authenticated caller regardless of its
 * privileges, so this is dependable even when the token can do nothing else.
 * Used to disable sections up front rather than surfacing a 403 after a form
 * submit — see useAccessCapabilities.
 */
export function useAccessPermissions(clusterId: string) {
  return useQuery({
    queryKey: key(clusterId, "permissions"),
    queryFn: () =>
      apiClient.get<AccessPermissions>(
        apiPath`/api/v1/clusters/${clusterId}/access/permissions`,
      ),
    enabled: clusterId.length > 0,
    staleTime: 5 * 60_000,
  });
}

/**
 * The effective permissions of a user or a full token id, as Proxmox's
 * Permissions window reads them (PermissionView.js).
 */
export function useAccessPermissionsOf(clusterId: string, userid: string) {
  return useQuery({
    queryKey: key(clusterId, "permissions", userid),
    queryFn: () =>
      apiClient.get<AccessPermissions>(
        apiPath`/api/v1/clusters/${clusterId}/access/permissions?${queryParams({ userid })}`,
      ),
    enabled: clusterId.length > 0 && userid.length > 0,
  });
}

/**
 * The full token id this cluster's row authenticates with, as the cluster page
 * has read it (useCluster's entry, never fetched from here), or undefined.
 */
export function useClusterTokenId(clusterId: string): string | undefined {
  return useQuery({
    queryKey: ["clusters", clusterId],
    queryFn: () =>
      apiClient.get<ClusterResponse>(apiPath`/api/v1/clusters/${clusterId}`),
    enabled: false,
  }).data?.token_id;
}

export interface AccessCapabilities {
  loading: boolean;
  /**
   * Nexara's own privilege map, once the probe has answered: for the warnings
   * that name a privilege a single action needs (holdsPrivilege).
   */
  privileges?: AccessPermissions | undefined;
  /** Manage PVE users, groups and API tokens. */
  canModifyUsers: boolean;
  /** Create, edit and delete custom roles. */
  canModifyRoles: boolean;
  /** Grant and revoke ACL entries. */
  canModifyACL: boolean;
  /** Manage authentication realms. Nothing but Administrator carries this. */
  canModifyRealms: boolean;
}

/**
 * Whether a privilege map holds `priv` on `path`.
 *
 * The response shape is `path -> privilege -> propagate`. Key PRESENCE means
 * the privilege is held on that path; the VALUE is only whether it also
 * applies to child paths.
 *
 * So the two checks are deliberately different: on the exact path we ask
 * whether the key exists, while on an ancestor we require the propagate flag
 * to be true. Treating the value as "held" everywhere reported a grant made
 * directly on /access with propagate unticked — the natural way to scope
 * one — as absent, and disabled a section that would have worked fine.
 */
export function holdsPrivilege(
  data: AccessPermissions,
  path: string,
  priv: string,
): boolean {
  if (data[path] && priv in data[path]) return true;

  // Walk the ancestors, nearest first; a propagating grant covers this path.
  const parts = path.split("/").filter(Boolean);
  for (let i = parts.length - 1; i >= 0; i--) {
    const ancestor = "/" + parts.slice(0, i).join("/");
    const normalised = ancestor === "/" ? "/" : ancestor;
    if (data[normalised]?.[priv]) return true;
  }
  return Boolean(data["/"]?.[priv]);
}

/**
 * Derives what Nexara's cluster token can actually do from its privilege map.
 *
 * Two common setups fall short in ways worth reporting before the operator
 * fills in a form: a privilege-separated token holds no User.Modify unless one
 * was granted explicitly, and the built-in PVEAdmin role carries neither
 * Sys.Modify (needed for role management) nor Realm.Allocate.
 *
 * Privileges propagate down the ACL tree, so a privilege held on "/" applies
 * everywhere — hence checking the root path alongside the specific one.
 */
export function useAccessCapabilities(clusterId: string): AccessCapabilities {
  const { data, isLoading } = useAccessPermissions(clusterId);

  const has = (path: string, priv: string): boolean =>
    data !== undefined && holdsPrivilege(data, path, priv);

  return {
    loading: isLoading,
    privileges: data,
    canModifyUsers: has("/access", "User.Modify"),
    canModifyRoles: has("/access", "Sys.Modify"),
    canModifyACL: has("/access", "Permissions.Modify"),
    canModifyRealms: has("/access/realm", "Realm.Allocate"),
  };
}
