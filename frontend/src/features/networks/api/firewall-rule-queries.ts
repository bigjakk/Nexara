import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiClient, sessionScope } from "@/lib/api-client";
import { apiPath, type ApiPath } from "@/lib/api-path";
import { errorsHandledLocally } from "@/hooks/useSaveOutcome";
import {
  isStaleRuleList,
  onRuleWriteError,
  requireRuleDigest,
} from "./firewall-rule-digest";
import type { RuleSet } from "../lib/firewall-rules";
import type {
  FirewallMacro,
  FirewallRef,
  FirewallRule,
  FirewallRuleRequest,
} from "../types/network";

/**
 * One rule set: the cluster's (id unused), a node's (id the node), a security
 * group's (id the group) or a guest's (id the Proxmox VMID, for a VM or a
 * container alike: the server reads the guest's kind from its own row).
 */
export interface RuleSetRef {
  ruleSet: RuleSet;
  clusterId: string;
  id: string;
}

/** The query key of a rule set's list. The cluster's is the one a template
 *  apply invalidates. */
export function rulesKey(ref: RuleSetRef): readonly string[] {
  switch (ref.ruleSet) {
    case "cluster":
      return ["firewall", "rules", ref.clusterId];
    case "node":
      return ["clusters", ref.clusterId, "nodes", ref.id, "firewall", "rules"];
    case "group":
      return ["clusters", ref.clusterId, "firewall", "groups", ref.id, "rules"];
    case "vm":
    case "ct":
      return ["firewall", "vm-rules", ref.clusterId, ref.id];
    case "vnet":
      return [
        "clusters",
        ref.clusterId,
        "sdn",
        "vnets",
        ref.id,
        "firewall",
        "rules",
      ];
  }
}

/** Whose rule list it is, as a toast says it. */
export function ruleSetOwner(ref: RuleSetRef): string {
  switch (ref.ruleSet) {
    case "cluster":
      return "the cluster";
    case "node":
      return `node ${ref.id}`;
    case "group":
      return `security group ${ref.id}`;
    case "vm":
    case "ct":
      return `guest ${ref.id}`;
    case "vnet":
      return `VNet ${ref.id}`;
  }
}

function rulesPath(ref: RuleSetRef): ApiPath {
  const c = ref.clusterId;
  switch (ref.ruleSet) {
    case "cluster":
      return apiPath`/api/v1/clusters/${c}/firewall/rules`;
    case "node":
      return apiPath`/api/v1/clusters/${c}/nodes/${ref.id}/firewall/rules`;
    case "group":
      return apiPath`/api/v1/clusters/${c}/firewall/groups/${ref.id}/rules`;
    case "vm":
    case "ct":
      return apiPath`/api/v1/clusters/${c}/vms/${ref.id}/firewall/rules`;
    case "vnet":
      return apiPath`/api/v1/clusters/${c}/sdn/vnets/${ref.id}/firewall/rules`;
  }
}

function rulePath(ref: RuleSetRef, pos: number): ApiPath {
  const c = ref.clusterId;
  switch (ref.ruleSet) {
    case "cluster":
      return apiPath`/api/v1/clusters/${c}/firewall/rules/${pos}`;
    case "node":
      return apiPath`/api/v1/clusters/${c}/nodes/${ref.id}/firewall/rules/${pos}`;
    case "group":
      return apiPath`/api/v1/clusters/${c}/firewall/groups/${ref.id}/rules/${pos}`;
    case "vm":
    case "ct":
      return apiPath`/api/v1/clusters/${c}/vms/${ref.id}/firewall/rules/${pos}`;
    case "vnet":
      return apiPath`/api/v1/clusters/${c}/sdn/vnets/${ref.id}/firewall/rules/${pos}`;
  }
}

/** A rule DELETE carries the list's digest in its query. */
function ruleDeletePath(ref: RuleSetRef, pos: number, digest: string): ApiPath {
  const c = ref.clusterId;
  const d = requireRuleDigest(digest);
  switch (ref.ruleSet) {
    case "cluster":
      return apiPath`/api/v1/clusters/${c}/firewall/rules/${pos}?digest=${d}`;
    case "node":
      return apiPath`/api/v1/clusters/${c}/nodes/${ref.id}/firewall/rules/${pos}?digest=${d}`;
    case "group":
      return apiPath`/api/v1/clusters/${c}/firewall/groups/${ref.id}/rules/${pos}?digest=${d}`;
    case "vm":
    case "ct":
      return apiPath`/api/v1/clusters/${c}/vms/${ref.id}/firewall/rules/${pos}?digest=${d}`;
    case "vnet":
      return apiPath`/api/v1/clusters/${c}/sdn/vnets/${ref.id}/firewall/rules/${pos}?digest=${d}`;
  }
}

function named(ref: RuleSetRef): boolean {
  return (
    ref.clusterId.length > 0 && (ref.ruleSet === "cluster" || ref.id !== "")
  );
}

export function useFirewallRules(ref: RuleSetRef) {
  return useQuery({
    queryKey: rulesKey(ref),
    queryFn: () => apiClient.list<FirewallRule>(rulesPath(ref)),
    enabled: named(ref),
    // Read again on every mount: a template apply or another admin's write
    // would otherwise leave deleted rules on show for the default 5 minutes.
    staleTime: 0,
  });
}

/** Adds a rule (at the top, as Proxmox's create_rule does). The dialog shows
 *  a failure itself. */
export function useCreateFirewallRule(ref: RuleSetRef) {
  const qc = useQueryClient();
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: (rule: FirewallRuleRequest) =>
      apiClient.post<{ status: string }>(rulesPath(ref), rule),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: rulesKey(ref) });
    },
  });
}

/** A positional rule write: the rule's position, and the digest of the list
 *  that position was read from (see firewall-rule-digest.ts). */
export interface RuleAt {
  pos: number;
  digest: string;
}

/**
 * The editor's save: the fields that changed, with the list's digest. The
 * dialog shows a failure itself; a stale list (409) is reloaded here, so the
 * rows behind the dialog show what Proxmox holds now.
 */
export function useEditFirewallRule(ref: RuleSetRef) {
  const qc = useQueryClient();
  const reload = () => qc.invalidateQueries({ queryKey: rulesKey(ref) });
  return useMutation({
    ...errorsHandledLocally,
    mutationFn: ({
      pos,
      digest,
      rule,
    }: RuleAt & { rule: Partial<FirewallRuleRequest> }) =>
      apiClient.put<{ status: string }>(rulePath(ref, pos), {
        ...rule,
        digest: requireRuleDigest(digest),
      }),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onSettled: (_data, error, _vars, ended) =>
      error !== null &&
      ended !== undefined &&
      !ended() &&
      isStaleRuleList(error)
        ? reload()
        : undefined,
  });
}

/**
 * A row's write — On, or a move — with the list's digest. A failure is
 * toasted naming whose list it is, and a stale list (409) reloaded. The
 * mutation stays pending until the list is in again: every position may
 * have moved.
 */
export function useUpdateFirewallRule(ref: RuleSetRef) {
  const qc = useQueryClient();
  const reload = () => qc.invalidateQueries({ queryKey: rulesKey(ref) });
  return useMutation({
    mutationFn: ({
      pos,
      digest,
      rule,
    }: RuleAt & {
      rule: Partial<FirewallRuleRequest> & { moveto?: number };
    }) =>
      apiClient.put<{ status: string }>(rulePath(ref, pos), {
        ...rule,
        digest: requireRuleDigest(digest),
      }),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onError: (error, _variables, ended) =>
      onRuleWriteError(
        error,
        "Nothing was changed",
        ruleSetOwner(ref),
        reload,
        ended,
      ),
  });
}

/** Deletes a rule by position, with the list's digest; see useUpdateFirewallRule. */
export function useDeleteFirewallRule(ref: RuleSetRef) {
  const qc = useQueryClient();
  const reload = () => qc.invalidateQueries({ queryKey: rulesKey(ref) });
  return useMutation({
    mutationFn: ({ pos, digest }: RuleAt) =>
      apiClient.delete<{ status: string }>(ruleDeletePath(ref, pos, digest)),
    onMutate: () => sessionScope(),
    onSuccess: reload,
    onError: (error, _variables, ended) =>
      onRuleWriteError(
        error,
        "Nothing was deleted",
        ruleSetOwner(ref),
        reload,
        ended,
      ),
  });
}

/**
 * The aliases and IP sets a rule may name, for the Source and Destination
 * suggestions. Read again each time a picker opens: an alias added a moment
 * ago is one to offer.
 */
export function useFirewallRefs(ref: RuleSetRef, enabled: boolean) {
  // A guest's rules may name its own aliases and IP sets as well.
  const guest = ref.ruleSet === "vm" || ref.ruleSet === "ct";
  return useQuery({
    queryKey: guest
      ? ["firewall", "vm-refs", ref.clusterId, ref.id]
      : ["clusters", ref.clusterId, "firewall", "refs"],
    queryFn: () =>
      apiClient.list<FirewallRef>(
        guest
          ? apiPath`/api/v1/clusters/${ref.clusterId}/vms/${ref.id}/firewall/refs`
          : apiPath`/api/v1/clusters/${ref.clusterId}/firewall/refs`,
      ),
    enabled: enabled && named(ref),
    staleTime: 0,
  });
}

/** The rule macros, which change only with a Proxmox upgrade. */
export function useFirewallMacros(clusterId: string, enabled: boolean) {
  return useQuery({
    queryKey: ["clusters", clusterId, "firewall", "macros"],
    queryFn: () =>
      apiClient.list<FirewallMacro>(
        apiPath`/api/v1/clusters/${clusterId}/firewall/macros`,
      ),
    enabled: enabled && clusterId.length > 0,
  });
}
