/**
 * A host a page administers: a Proxmox VE node of a cluster, or a Proxmox
 * Backup Server. Screens that serve both (the apt updates card, the syslog)
 * take one of these instead of two sets of props.
 */
export type HostRef =
  | { kind: "pve-node"; clusterId: string; node: string }
  | { kind: "pbs"; pbsId: string };

/**
 * The query key prefix of a PBS server's host reads. It is not under
 * ["pbs-servers"], which the collector's pbs_change event invalidates on every
 * pass (useEventInvalidation): a journal or a task summary would refetch for
 * nothing.
 */
export function pbsHostKey(pbsId: string): readonly ["pbs-host", string] {
  return ["pbs-host", pbsId];
}
