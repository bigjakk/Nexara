import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams, type ApiPath } from "@/lib/api-path";
import { pbsHostKey } from "@/lib/host-ref";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import type { EndpointRead, EndpointType } from "../lib/endpoint-form";

/** A row of the targets list: an endpoint of any kind. */
export interface NotifyTarget {
  name: string;
  type: string;
  comment?: string;
  disable?: boolean;
  /** user-created, builtin or modified-builtin. */
  origin?: string;
}

/** A matcher, as the list and the single read answer it. Only the read has a digest. */
export interface NotifyMatcher {
  name: string;
  comment?: string;
  disable?: boolean;
  "invert-match"?: boolean;
  mode?: string;
  "match-field"?: string[];
  "match-severity"?: string[];
  "match-calendar"?: string[];
  target?: string[];
  /** The match expression, as the JSON text Proxmox stores. */
  expression?: string;
  origin?: string;
  digest?: string;
}

/** One endpoint's read. It never carries a secret: a webhook's secrets are listed by name. */
export interface NotifyEndpoint extends EndpointRead {
  name: string;
  type: string;
  origin?: string;
  digest?: string;
}

export interface NotifyMatcherField {
  name: string;
}

export interface NotifyMatcherFieldValue {
  field: string;
  value: string;
  comment?: string;
}

/** What an editor needs to know of the place the notifications live. */
export interface NotifyCaps {
  /** Webhook endpoints exist (Proxmox VE 8.3). */
  webhook: boolean;
  /** Matcher expressions exist, on every node. */
  expressions: boolean;
  /** The mail author Proxmox uses when none is set. */
  defaultMailAuthor: string;
}

/** The routes of one place's notifications: the cluster's now, a PBS server's later. */
export interface NotifyPaths {
  targets: ApiPath;
  matchers: ApiPath;
  matcherFields: ApiPath;
  matcherFieldValues: ApiPath;
  /** Create takes the kind; its update and delete take the kind and the name. */
  endpoints: (type: EndpointType) => ApiPath;
  endpoint: (type: string, name: string) => ApiPath;
  /** A matcher, optionally read as the equivalent expression. */
  matcher: (name: string, migrate?: boolean) => ApiPath;
  test: (name: string) => ApiPath;
}

export interface NotifySource {
  /** Query key prefix, which every read of this place sits under. */
  key: readonly unknown[];
  paths: NotifyPaths;
  caps: NotifyCaps;
  canManage: boolean;
}

/** A cluster's own notifications, Proxmox's /cluster/notifications. */
export function pveNotifySource(
  clusterId: string,
  caps: NotifyCaps,
  canManage: boolean,
): NotifySource {
  return {
    key: ["clusters", clusterId, "proxmox-notifications"],
    caps,
    canManage,
    paths: {
      targets: apiPath`/api/v1/clusters/${clusterId}/notifications/targets`,
      matchers: apiPath`/api/v1/clusters/${clusterId}/notifications/matchers`,
      matcherFields: apiPath`/api/v1/clusters/${clusterId}/notifications/matcher-fields`,
      matcherFieldValues: apiPath`/api/v1/clusters/${clusterId}/notifications/matcher-field-values`,
      endpoints: (type) =>
        apiPath`/api/v1/clusters/${clusterId}/notifications/endpoints/${type}`,
      endpoint: (type, name) =>
        apiPath`/api/v1/clusters/${clusterId}/notifications/endpoints/${type}/${name}`,
      matcher: (name, migrate = false) =>
        apiPath`/api/v1/clusters/${clusterId}/notifications/matchers/${name}?${queryParams({ migrate_to_expression: migrate ? "true" : undefined })}`,
      test: (name) =>
        apiPath`/api/v1/clusters/${clusterId}/notifications/targets/${name}/test`,
    },
  };
}

/** A Proxmox Backup Server's own notifications, its /config/notifications. */
export function pbsNotifySource(
  pbsId: string,
  caps: NotifyCaps,
  canManage: boolean,
): NotifySource {
  return {
    key: [...pbsHostKey(pbsId), "notifications"],
    caps,
    canManage,
    paths: {
      targets: apiPath`/api/v1/pbs-servers/${pbsId}/notifications/targets`,
      matchers: apiPath`/api/v1/pbs-servers/${pbsId}/notifications/matchers`,
      matcherFields: apiPath`/api/v1/pbs-servers/${pbsId}/notifications/matcher-fields`,
      matcherFieldValues: apiPath`/api/v1/pbs-servers/${pbsId}/notifications/matcher-field-values`,
      endpoints: (type) =>
        apiPath`/api/v1/pbs-servers/${pbsId}/notifications/endpoints/${type}`,
      endpoint: (type, name) =>
        apiPath`/api/v1/pbs-servers/${pbsId}/notifications/endpoints/${type}/${name}`,
      matcher: (name, migrate = false) =>
        apiPath`/api/v1/pbs-servers/${pbsId}/notifications/matchers/${name}?${queryParams({ migrate_to_expression: migrate ? "true" : undefined })}`,
      test: (name) =>
        apiPath`/api/v1/pbs-servers/${pbsId}/notifications/targets/${name}/test`,
    },
  };
}

export function useNotifyTargets(source: NotifySource) {
  return useQuery({
    queryKey: [...source.key, "targets"],
    queryFn: () => apiClient.list<NotifyTarget>(source.paths.targets),
  });
}

export function useNotifyMatchers(source: NotifySource) {
  return useQuery({
    queryKey: [...source.key, "matchers"],
    queryFn: () => apiClient.list<NotifyMatcher>(source.paths.matchers),
  });
}

/**
 * One endpoint, read for its editor. A webhook's URL, headers and body can hold
 * a credential, so the read is dropped from the cache the moment its editor
 * closes (gcTime 0) and is read afresh on every open.
 */
export function useNotifyEndpoint(
  source: NotifySource,
  type: EndpointType,
  name: string,
) {
  return useQuery({
    queryKey: [...source.key, "endpoint", type, name],
    queryFn: () =>
      apiClient.get<NotifyEndpoint>(source.paths.endpoint(type, name)),
    enabled: name !== "",
    staleTime: 0,
    gcTime: 0,
  });
}

/** One matcher, read afresh for its editor: the digest a save sends back. */
export function useNotifyMatcher(
  source: NotifySource,
  name: string,
  migrate: boolean,
) {
  return useQuery({
    queryKey: [...source.key, "matcher", name, migrate],
    queryFn: () =>
      apiClient.get<NotifyMatcher>(source.paths.matcher(name, migrate)),
    enabled: name !== "",
    staleTime: 0,
    gcTime: 0,
  });
}

/** The fields a matcher can match on, and the values Proxmox knows for them. */
export function useNotifyMatcherFields(source: NotifySource, enabled: boolean) {
  return useQuery({
    queryKey: [...source.key, "matcher-fields"],
    queryFn: () =>
      apiClient.list<NotifyMatcherField>(source.paths.matcherFields),
    enabled,
  });
}

export function useNotifyMatcherFieldValues(
  source: NotifySource,
  enabled: boolean,
) {
  return useQuery({
    queryKey: [...source.key, "matcher-field-values"],
    queryFn: () =>
      apiClient.list<NotifyMatcherFieldValue>(source.paths.matcherFieldValues),
    enabled,
  });
}

// The editors show a failure themselves and settle each save through
// useSaveOutcome, which toasts one that lands after the dialog closed.
function useInvalidateNotify(source: NotifySource) {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: source.key });
  };
}

export function useSaveEndpoint(source: NotifySource) {
  const invalidate = useInvalidateNotify(source);
  return useMutation({
    ...errorsHandledLocally,
    // The request holds the secrets the user typed: the mutation, and with it
    // its variables, is dropped as soon as the dialog that sent it lets go.
    gcTime: 0,
    mutationFn: ({
      type,
      name,
      body,
    }: {
      type: EndpointType;
      /** Set on an update; a create names itself in its body. */
      name: string | null;
      body: Record<string, unknown>;
    }) =>
      name === null
        ? apiClient.post(source.paths.endpoints(type), body)
        : apiClient.put(source.paths.endpoint(type, name), body),
    onSuccess: invalidate,
  });
}

export function useDeleteEndpoint(source: NotifySource) {
  const invalidate = useInvalidateNotify(source);
  return useMutation({
    mutationFn: ({ type, name }: { type: string; name: string }) =>
      apiClient.delete(source.paths.endpoint(type, name)),
    onSuccess: invalidate,
  });
}

export function useTestTarget(source: NotifySource) {
  return useMutation({
    mutationFn: (name: string) => apiClient.post(source.paths.test(name)),
  });
}

export function useSaveMatcher(source: NotifySource) {
  const invalidate = useInvalidateNotify(source);
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      name,
      body,
    }: {
      /** Set on an update; a create names itself in its body. */
      name: string | null;
      body: Record<string, unknown>;
    }) =>
      name === null
        ? apiClient.post(source.paths.matchers, body)
        : apiClient.put(source.paths.matcher(name), body),
    onSuccess: invalidate,
  });
}

export function useDeleteMatcher(source: NotifySource) {
  const invalidate = useInvalidateNotify(source);
  return useMutation({
    mutationFn: (name: string) => apiClient.delete(source.paths.matcher(name)),
    onSuccess: invalidate,
  });
}
