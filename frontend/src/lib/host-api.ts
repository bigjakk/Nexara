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
