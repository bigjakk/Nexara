import { apiPath, queryParams, type ApiPath } from "@/lib/api-path";
import type { RuleSetRef } from "../api/firewall-rule-queries";

/**
 * Whose firewall an alias or IP set belongs to: the cluster's, or one guest's
 * (vmid the Proxmox VMID, for a VM or a container alike: the server reads the
 * guest's kind from its own row). Every key and path of the alias and IP set
 * hooks is built here, so another tree is one more case in each function.
 */
export interface FirewallSetScope {
  clusterId: string;
  vmid?: string;
}

/** The query-key prefix of a scope's alias and IP set lists. */
export function setsKey(scope: FirewallSetScope): readonly string[] {
  return scope.vmid === undefined
    ? ["clusters", scope.clusterId, "firewall"]
    : ["clusters", scope.clusterId, "vms", scope.vmid, "firewall"];
}

/** Whether the scope names something to read. */
export function setsNamed(scope: FirewallSetScope): boolean {
  return scope.clusterId.length > 0 && scope.vmid !== "";
}

/** The rule set whose refs (the aliases and IP sets a rule may name) the scope offers. */
export function setsRefOf(scope: FirewallSetScope): RuleSetRef {
  return scope.vmid === undefined
    ? { ruleSet: "cluster", clusterId: scope.clusterId, id: "" }
    : { ruleSet: "vm", clusterId: scope.clusterId, id: scope.vmid };
}

/** Whose objects they are, as a toast says it. */
export function setsOwner(scope: FirewallSetScope): string {
  return scope.vmid === undefined ? "the cluster" : `guest ${scope.vmid}`;
}

export type SetKind = "aliases" | "ipset";

/** A scope's alias or IP set collection. */
export function setsPath(scope: FirewallSetScope, kind: SetKind): ApiPath {
  const c = scope.clusterId;
  const v = scope.vmid;
  if (v === undefined) {
    return kind === "aliases"
      ? apiPath`/api/v1/clusters/${c}/firewall/aliases`
      : apiPath`/api/v1/clusters/${c}/firewall/ipset`;
  }
  return kind === "aliases"
    ? apiPath`/api/v1/clusters/${c}/vms/${v}/firewall/aliases`
    : apiPath`/api/v1/clusters/${c}/vms/${v}/firewall/ipset`;
}

/** One alias or IP set; a digest, when there is one, goes in the query (a DELETE's). */
export function setPath(
  scope: FirewallSetScope,
  kind: SetKind,
  name: string,
  digest?: string,
): ApiPath {
  const c = scope.clusterId;
  const v = scope.vmid;
  const q = queryParams({ digest: digest === "" ? undefined : digest });
  if (v === undefined) {
    return kind === "aliases"
      ? apiPath`/api/v1/clusters/${c}/firewall/aliases/${name}?${q}`
      : apiPath`/api/v1/clusters/${c}/firewall/ipset/${name}?${q}`;
  }
  return kind === "aliases"
    ? apiPath`/api/v1/clusters/${c}/vms/${v}/firewall/aliases/${name}?${q}`
    : apiPath`/api/v1/clusters/${c}/vms/${v}/firewall/ipset/${name}?${q}`;
}

/** An IP set's entries (the collection), or one entry with its digest. */
export function entriesPath(scope: FirewallSetScope, set: string): ApiPath {
  const c = scope.clusterId;
  const v = scope.vmid;
  return v === undefined
    ? apiPath`/api/v1/clusters/${c}/firewall/ipset/${set}/entries`
    : apiPath`/api/v1/clusters/${c}/vms/${v}/firewall/ipset/${set}/entries`;
}

export function entryPath(
  scope: FirewallSetScope,
  set: string,
  cidr: string,
  digest?: string,
): ApiPath {
  const c = scope.clusterId;
  const v = scope.vmid;
  const q = queryParams({ digest: digest === "" ? undefined : digest });
  return v === undefined
    ? apiPath`/api/v1/clusters/${c}/firewall/ipset/${set}/entries/${cidr}?${q}`
    : apiPath`/api/v1/clusters/${c}/vms/${v}/firewall/ipset/${set}/entries/${cidr}?${q}`;
}
