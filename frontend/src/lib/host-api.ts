import { useMemo } from "react";
import { apiPath, type ApiPath } from "./api-path";
import { pbsHostKey, type HostRef } from "./host-ref";

/**
 * The reads and writes a screen makes against a host, whichever kind it is: a
 * Proxmox VE node (/clusters/:id/nodes/:name/…) or a PBS server
 * (/pbs-servers/:id/…). Each screen that serves both takes a HostRef and builds
 * its paths and query keys here, so a node keeps the paths and keys it always
 * had and a PBS server's reads sit under pbsHostKey.
 */

/** The query key of a host's read: the node's own prefix, or the PBS host's. */
export function hostQueryKey(
  host: HostRef,
  ...rest: readonly unknown[]
): readonly unknown[] {
  return host.kind === "pve-node"
    ? ["clusters", host.clusterId, "nodes", host.node, ...rest]
    : [...pbsHostKey(host.pbsId), ...rest];
}

/** Whether the host is named: a read waits for both of a node's names. */
export function hostNamed(host: HostRef): boolean {
  return host.kind === "pve-node"
    ? host.clusterId.length > 0 && host.node.length > 0
    : host.pbsId.length > 0;
}

/** GET …/services. */
export function hostServicesPath(host: HostRef): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/services`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/services`;
}

/** POST …/services/:service/:action. */
export function hostServiceActionPath(
  host: HostRef,
  service: string,
  action: string,
): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/services/${service}/${action}`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/services/${service}/${action}`;
}

/** GET …/journal?query. */
export function hostJournalPath(
  host: HostRef,
  query: URLSearchParams,
): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/journal?${query}`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/journal?${query}`;
}

/** GET …/syslog?query. */
export function hostSyslogPath(host: HostRef, query: URLSearchParams): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/syslog?${query}`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/syslog?${query}`;
}

/**
 * The same host with an identity that lasts while its names do, for a hook that
 * lists the host in a dependency array: a caller writes a HostRef as an object
 * literal, a new one on every render.
 */
export function useStableHost(host: HostRef): HostRef {
  const kind = host.kind;
  const first = host.kind === "pve-node" ? host.clusterId : host.pbsId;
  const node = host.kind === "pve-node" ? host.node : "";
  return useMemo<HostRef>(
    () =>
      kind === "pve-node"
        ? { kind, clusterId: first, node }
        : { kind, pbsId: first },
    [kind, first, node],
  );
}

/** The apt routes under …/packages: the pending updates, and Refresh and Package versions. */
export function hostPackagesPath(
  host: HostRef,
  sub: "" | "refresh" | "versions" | "changelogs",
): ApiPath {
  if (host.kind === "pve-node") {
    return sub === ""
      ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/packages`
      : apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/packages/${sub}`;
  }
  return sub === ""
    ? apiPath`/api/v1/pbs-servers/${host.pbsId}/packages`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/packages/${sub}`;
}

/** GET …/packages/changelog?name=&version=: one package's changelog. */
export function hostChangelogPath(
  host: HostRef,
  query: URLSearchParams,
): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/packages/changelog?${query}`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/packages/changelog?${query}`;
}

/** …/apt/repositories on a node, and on a PBS server (…/apt/repositories as well). */
export function hostAptRepositoriesPath(host: HostRef): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/apt/repositories`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/apt/repositories`;
}

/** GET …/access-log (and …/access-log/stats with sub "stats"), with the filters as the query. */
export function hostAccessLogPath(
  host: HostRef,
  sub: "" | "stats",
  query: URLSearchParams,
): ApiPath {
  if (host.kind === "pve-node") {
    return sub === ""
      ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/access-log?${query}`
      : apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/access-log/stats?${query}`;
  }
  return sub === ""
    ? apiPath`/api/v1/pbs-servers/${host.pbsId}/access-log?${query}`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/access-log/stats?${query}`;
}

/** GET …/apt/history?query: the host's apt transactions. */
export function hostAptHistoryPath(
  host: HostRef,
  query: URLSearchParams,
): ApiPath {
  return host.kind === "pve-node"
    ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/apt/history?${query}`
    : apiPath`/api/v1/pbs-servers/${host.pbsId}/apt/history?${query}`;
}

/**
 * GET …/apt/transaction-changelogs, …/apt/termlog or …/apt/installed-changelog
 * with the query: a transaction named by start_time and start_index, or an
 * installed package by name.
 */
export function hostAptTransactionPath(
  host: HostRef,
  sub: "transaction-changelogs" | "termlog" | "installed-changelog",
  query: URLSearchParams,
): ApiPath {
  if (host.kind === "pve-node") {
    return sub === "transaction-changelogs"
      ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/apt/transaction-changelogs?${query}`
      : sub === "termlog"
        ? apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/apt/termlog?${query}`
        : apiPath`/api/v1/clusters/${host.clusterId}/nodes/${host.node}/apt/installed-changelog?${query}`;
  }
  return sub === "transaction-changelogs"
    ? apiPath`/api/v1/pbs-servers/${host.pbsId}/apt/transaction-changelogs?${query}`
    : sub === "termlog"
      ? apiPath`/api/v1/pbs-servers/${host.pbsId}/apt/termlog?${query}`
      : apiPath`/api/v1/pbs-servers/${host.pbsId}/apt/installed-changelog?${query}`;
}
