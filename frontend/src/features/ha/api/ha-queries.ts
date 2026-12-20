import { useQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { apiClient } from "@/lib/api-client";
import { apiPath, queryParams } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";
import { useRefreshInterval } from "@/lib/refresh-interval";

/**
 * An HA resource as the API returns it: Proxmox's raw resource config, where a
 * property left at its default is ABSENT rather than filled in (see
 * proxmox.HAResource in internal/proxmox/types.go). Read an unset one as
 * Proxmox's default, HA_RESOURCE_DEFAULTS — never as 0.
 */
export interface HAResource {
  sid: string;
  type: string;
  /** "" when the resource sets none, which Proxmox runs as "started". */
  state: string;
  group: string;
  status: string;
  max_relocate?: number;
  max_restart?: number;
  comment?: string;
  /** 0 or 1. */
  failback?: number;
  /** 0 or 1: whether automatic rebalancing may migrate it (PVE 9.2). */
  "auto-rebalance"?: number;
  /** The whole resources.cfg's digest, which an edit sends back. */
  digest?: string;
  /** What Proxmox blames on the resource, per option: a group that is gone. */
  errors?: HAErrors;
  [key: string]: unknown;
}

/**
 * What Proxmox blames on an HA rule or resource, per option: a rule's
 * feasibility errors, which make the HA stack drop it, or a resource's missing
 * group.
 */
export type HAErrors = Record<string, string[]>;

/**
 * Proxmox's defaults for the HA resource properties a config may leave unset.
 * pve-ha-manager declares them in src/PVE/HA/Resources.pm's propertyList, and
 * fills them in only through checked_resources_config (src/PVE/HA/Config.pm),
 * which the HA stack and its status and rules endpoints read — never the two
 * resource reads this app makes, which return the raw config.
 */
export const HA_RESOURCE_DEFAULTS: Readonly<{
  state: string;
  max_restart: number;
  max_relocate: number;
  failback: number;
  "auto-rebalance": number;
}> = {
  state: "started",
  max_restart: 1,
  max_relocate: 1,
  failback: 1,
  "auto-rebalance": 1,
};

/**
 * Whether an HA resource has a failback of its own on a cluster running this
 * Proxmox VE version. It arrived with HA affinity rules in PVE 9
 * (pve-ha-manager 5.0.2), taking over from a group's nofailback. PVE 8's
 * resource schema has none (pve-ha-manager 4.0.x, e.g. 4.0.7 at 53d8e48,
 * src/PVE/HA/Resources.pm), and its create and update schemas refuse an
 * unknown key, so sending failback to PVE 8 is a 400 — there failback is the
 * HA group's nofailback. An unknown or unparseable version answers false:
 * hiding the switch is safe on PVE 9, while offering it on PVE 8 is a 400.
 */
export function haResourceHasFailback(pveVersion: string): boolean {
  return isPVEAtLeast(pveVersion, PVE_FEATURES.HA_RULES);
}

/**
 * Whether the resource editor offers Auto-Rebalance (pve-ha-manager 5.2.2,
 * PVE 9.2): from that release, and while the version is unknown. It is sent
 * only when changed, and an older Proxmox refuses it and writes nothing.
 */
export function haResourceHasAutoRebalance(pveVersion: string): boolean {
  return (
    !isPVEVersionKnown(pveVersion) ||
    isPVEAtLeast(pveVersion, PVE_FEATURES.HA_AUTO_REBALANCE)
  );
}

/**
 * A retry count as a number input holds it, or undefined when it holds no
 * count the form may send. Number(), not parseInt: a number input accepts
 * exponent notation, so "1e1" is a valid 10 to the browser's constraint
 * validation — which is what lets it reach the form — and parseInt read it as
 * 1 ("10e-1" as 10). Blank is undefined rather than Number("")'s 0, and so is
 * anything the input's own constraints refuse: a fraction, a negative, or a
 * count above its ceiling.
 */
export function parseRetryCount(
  text: string,
  ceiling: number,
): number | undefined {
  if (text.trim() === "") return undefined;
  const n = Number(text);
  return Number.isInteger(n) && n >= 0 && n <= ceiling ? n : undefined;
}

/** Parse "n1:100,n2:50" or "n1,n2" into a name→priority map. */
export function parseNodePriorities(
  s: string | undefined,
): Map<string, number> {
  const out = new Map<string, number>();
  if (!s) return out;
  for (const part of s.split(",")) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const [name, prio] = trimmed.split(":");
    if (!name) continue;
    const num = prio ? Number.parseInt(prio, 10) : 0;
    out.set(name, Number.isFinite(num) ? num : 0);
  }
  return out;
}

/**
 * The checked nodes as Proxmox takes them, "n1:100,n2:50", a priority of 0
 * left off; without priorities, bare names (a negative node affinity rule
 * takes none: Proxmox refuses one with them).
 */
export function serializeNodePriorities(
  selected: Map<string, number>,
  withPriorities = true,
): string {
  return Array.from(selected.entries())
    .map(([name, prio]) =>
      withPriorities && prio > 0 ? `${name}:${String(prio)}` : name,
    )
    .join(",");
}

export interface HAGroup {
  group: string;
  nodes: string;
  restricted: number;
  nofailback: number;
  comment?: string;
  /** The whole groups.cfg's digest, which an edit sends back. */
  digest?: string;
  [key: string]: unknown;
}

export interface HAStatusEntry {
  id: string;
  type: string;
  node?: string;
  status: string;
  state?: string;
  crm_state?: string;
  /** The quorum entry's verdict; absent on every other entry. */
  quorate?: boolean;
  timestamp?: number;
  request_state?: string;
  sid?: string;
  /** An lrm entry's node has maintenance requested (pve-ha-manager 5.2.7). */
  "maintenance-requested"?: boolean;
  /** A maintenance request for the node waits for the HA manager. */
  "maintenance-request-queued"?: boolean;
  /**
   * The fencing entry's armed, standby, disarming or disarmed (pve-ha-manager
   * 5.1.3); "unknown" when the manager status holds a disarm without one.
   */
  "armed-state"?: string;
  /** The fencing entry's freeze or ignore while disarming or disarmed. */
  resource_mode?: string;
  /**
   * A service entry's resource settings, with Proxmox's defaults filled in
   * (unlike HAResource's, an unset one reads as its default here).
   */
  group?: string;
  max_restart?: number;
  max_relocate?: number;
  failback?: number;
  comment?: string;
  "auto-rebalance"?: number;
  [key: string]: unknown;
}

export interface CreateHAResourceRequest {
  sid: string;
  state?: string;
  group?: string;
  max_restart?: number;
  max_relocate?: number;
  comment?: string;
  failback?: number;
  "auto-rebalance"?: number;
}

/**
 * An HA resource's create, from either form: a count or failback at Proxmox's
 * default is left unset, not stored, as its editor does on create
 * (delete_if_default); failback only where the cluster has it.
 */
export function haResourceCreateBody(r: {
  sid: string;
  state: string;
  group: string;
  maxRestart: number | undefined;
  maxRelocate: number | undefined;
  failback: boolean;
  hasFailback: boolean;
}): CreateHAResourceRequest {
  return {
    sid: r.sid,
    state: r.state,
    ...(r.group ? { group: r.group } : {}),
    ...(r.maxRestart !== undefined &&
    r.maxRestart !== HA_RESOURCE_DEFAULTS.max_restart
      ? { max_restart: r.maxRestart }
      : {}),
    ...(r.maxRelocate !== undefined &&
    r.maxRelocate !== HA_RESOURCE_DEFAULTS.max_relocate
      ? { max_relocate: r.maxRelocate }
      : {}),
    ...(r.hasFailback && !r.failback ? { failback: 0 } : {}),
  };
}

export interface UpdateHAResourceRequest {
  state?: string;
  group?: string;
  max_restart?: number;
  max_relocate?: number;
  comment?: string;
  failback?: number;
  "auto-rebalance"?: number;
  /** The digest of the read the edit started from; a stale one is a 409. */
  digest?: string;
}

export interface CreateHAGroupRequest {
  group: string;
  nodes: string;
  restricted?: number;
  nofailback?: number;
  comment?: string;
}

export interface UpdateHAGroupRequest {
  nodes?: string;
  restricted?: number;
  nofailback?: number;
  comment?: string;
  /** The digest of the read the edit started from; a stale one is a 409. */
  digest?: string;
}

export interface UpdateHARuleRequest {
  type: string;
  resources?: string;
  nodes?: string;
  strict?: number;
  affinity?: string;
  comment?: string;
  disable?: number;
  /** The digest of the read the edit started from; a stale one is a 409. */
  digest?: string;
}

/** The cluster's HA resources; `fresh` reads them again on mount, as useHARules. */
export function useHAResources(
  clusterId: string,
  { fresh = false }: { fresh?: boolean } = {},
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ha", "resources"],
    queryFn: () =>
      apiClient.list<HAResource>(
        apiPath`/api/v1/clusters/${clusterId}/ha/resources`,
      ),
    enabled: clusterId.length > 0,
    ...(fresh ? { staleTime: 0 } : {}),
  });
}

/**
 * One HA resource, read live from Proxmox again as its editor opens
 * (staleTime 0): the digest its save sends is this read's.
 */
export function useHAResource(clusterId: string, sid: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ha", "resources", sid],
    queryFn: () =>
      apiClient.get<HAResource>(
        apiPath`/api/v1/clusters/${clusterId}/ha/resources/${sid}`,
      ),
    enabled: clusterId.length > 0 && sid.length > 0,
    staleTime: 0,
  });
}

export function useCreateHAResource(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: CreateHAResourceRequest) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/ha/resources`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useUpdateHAResource(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ sid, ...data }: UpdateHAResourceRequest & { sid: string }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/ha/resources/${sid}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useDeleteHAResource(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    // purge false keeps the resource in its HA rules; only that is sent, as
    // Proxmox purges by default.
    mutationFn: ({ sid, purge }: { sid: string; purge: boolean }) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/ha/resources/${sid}?${queryParams({ purge: purge ? undefined : 0 })}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

/** A resource that stands in the way of a requested move. */
export interface HAMotionBlocker {
  sid: string;
  /** "node-affinity" or "resource-affinity". */
  cause: string;
}

/**
 * What Proxmox answers an HA migrate or relocate. The request is only QUEUED:
 * the HA manager moves the guest on a later round, or does not.
 */
export interface HAMotionAnswer {
  status: string;
  sid: string;
  requested_node: string;
  /** Resources in positive affinity, requested to the same node. */
  comigrated_resources: string[];
  blocking_resources: HAMotionBlocker[];
}

/** Ask the HA manager to migrate (online) or relocate (stop, move, start) a resource. */
export function useMoveHAResource(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      sid,
      mode,
      node,
    }: {
      sid: string;
      mode: "migrate" | "relocate";
      node: string;
    }) =>
      apiClient.post<HAMotionAnswer>(
        apiPath`/api/v1/clusters/${clusterId}/ha/resources/${sid}/${mode}`,
        { node },
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

/** The cluster's HA groups; `fresh` reads them again on mount, as useHARules. */
export function useHAGroups(
  clusterId: string,
  { fresh = false }: { fresh?: boolean } = {},
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ha", "groups"],
    queryFn: () =>
      apiClient.list<HAGroup>(apiPath`/api/v1/clusters/${clusterId}/ha/groups`),
    enabled: clusterId.length > 0,
    ...(fresh ? { staleTime: 0 } : {}),
  });
}

export function useCreateHAGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: CreateHAGroupRequest) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/ha/groups`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useUpdateHAGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      group,
      ...data
    }: UpdateHAGroupRequest & { group: string }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/ha/groups/${group}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useDeleteHAGroup(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (group: string) =>
      apiClient.delete(
        apiPath`/api/v1/clusters/${clusterId}/ha/groups/${group}`,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export interface HARuleEntry {
  rule: string;
  type: string;
  resources: string;
  nodes?: string;
  strict?: number;
  affinity?: string;
  comment?: string;
  disable?: number;
  /** The whole rules.cfg's digest, which an edit sends back. */
  digest?: string;
  /** The rule's place in rules.cfg. */
  order?: number;
  /** Feasibility errors: a rule with any is dropped by the HA stack. */
  errors?: HAErrors;
  [key: string]: unknown;
}

export interface CreateHARuleRequest {
  rule: string;
  type: string;
  resources: string;
  nodes?: string;
  strict?: number;
  affinity?: string;
  comment?: string;
  /** 1 creates the rule disabled. */
  disable?: number;
}

/**
 * The cluster's HA rules. `fresh` reads them again on mount (staleTime 0),
 * for an editor whose save sends the digest of the read it opened with.
 */
export function useHARules(
  clusterId: string,
  { fresh = false }: { fresh?: boolean } = {},
) {
  return useQuery({
    queryKey: ["clusters", clusterId, "ha", "rules"],
    queryFn: () =>
      apiClient.list<HARuleEntry>(
        apiPath`/api/v1/clusters/${clusterId}/ha/rules`,
      ),
    enabled: clusterId.length > 0,
    ...(fresh ? { staleTime: 0 } : {}),
  });
}

export function useCreateHARule(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (data: CreateHARuleRequest) =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/ha/rules`, data),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useDeleteHARule(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (rule: string) =>
      apiClient.delete(apiPath`/api/v1/clusters/${clusterId}/ha/rules/${rule}`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useUpdateHARule(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({ rule, ...data }: UpdateHARuleRequest & { rule: string }) =>
      apiClient.put(
        apiPath`/api/v1/clusters/${clusterId}/ha/rules/${rule}`,
        data,
      ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

export function useHAManagerStatus(clusterId: string) {
  const refetchInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ha", "manager-status"],
    queryFn: () =>
      apiClient.get<Record<string, unknown>>(
        apiPath`/api/v1/clusters/${clusterId}/ha/manager-status`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

export function useHAStatus(clusterId: string) {
  const refetchInterval = useRefreshInterval(30_000);
  return useQuery({
    queryKey: ["clusters", clusterId, "ha", "status"],
    queryFn: () =>
      apiClient.list<HAStatusEntry>(
        apiPath`/api/v1/clusters/${clusterId}/ha/status`,
      ),
    enabled: clusterId.length > 0,
    refetchInterval,
  });
}

/** Re-arm the HA stack cluster-wide (PVE 9.2+). */
export function useArmHA(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: () =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/ha/arm`, {}),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

/** Disarm the HA stack cluster-wide for maintenance (PVE 9.2+). */
export function useDisarmHA(clusterId: string) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (resourceMode: "freeze" | "ignore") =>
      apiClient.post(apiPath`/api/v1/clusters/${clusterId}/ha/disarm`, {
        resource_mode: resourceMode,
      }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["clusters", clusterId, "ha"] });
    },
  });
}

/** The RBAC resource of the guest kind an HA sid names (ct:N is a container). */
export function haGuestKind(sid: string): "vm" | "container" {
  return sid.startsWith("ct:") ? "container" : "vm";
}

/**
 * The requested states a caller may pick. A state other than ignored makes HA
 * start, stop or move the guest, which takes execute on it as well as
 * manage:ha; without it only ignored (and the state already stored) is offered.
 */
export function haStateOptions(
  canPower: boolean,
  stored: string | undefined,
): readonly string[] {
  const all = ["started", "stopped", "disabled", "ignored"] as const;
  if (canPower) return all;
  return stored && stored !== "ignored" ? [stored, "ignored"] : ["ignored"];
}

/** Shown beside a State select that offers only ignored. */
export const HA_STATE_NEEDS_EXECUTE =
  "Starting, stopping or moving a guest also needs execute on it, which you do not have.";
