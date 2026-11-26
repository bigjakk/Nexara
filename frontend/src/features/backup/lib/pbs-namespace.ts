import i18n from "@/lib/i18n";

/*
 * A PBS namespace is its levels joined by "/", "ns01/ns02", and "" is the root
 * (pbs-api-types BackupNamespace). Below the root it is at most 7 levels deep.
 */

const MAX_NAMESPACE_DEPTH = 7;

/** A namespace as the UI names it: the root has no name of its own. */
export function nsLabel(ns: string): string {
  return ns === "" ? i18n.t("backup:pbsNamespace.root") : ns;
}

/** The namespace one sits in: "ns01" for "ns01/ns02", the root for "ns01". */
export function nsParent(ns: string): string {
  const slash = ns.lastIndexOf("/");
  return slash < 0 ? "" : ns.slice(0, slash);
}

/** A namespace's last level, "ns02" for "ns01/ns02"; "" for the root. */
export function nsName(ns: string): string {
  return ns.slice(ns.lastIndexOf("/") + 1);
}

/** How many levels below the root a namespace is: 0 for the root. */
export function nsDepth(ns: string): number {
  return ns === "" ? 0 : ns.split("/").length;
}

/**
 * The largest max-depth a form offers under these namespaces: 7 less the
 * deepest of them, as PBS's NamespaceMaxDepthReduced sets it
 * (www/form/NamespaceMaxDepth.js). An undefined namespace counts as none.
 */
export function maxDepthLimit(...namespaces: (string | undefined)[]): number {
  const depths = namespaces.map((ns) => (ns === undefined ? 0 : nsDepth(ns)));
  return MAX_NAMESPACE_DEPTH - Math.max(0, ...depths);
}

/** A backup group, as a snapshot row names it; no `ns`, or "", is the root. */
export interface PBSGroupRef {
  pbs_server_id: string;
  datastore: string;
  ns?: string | undefined;
  backup_type: string;
  backup_id: string;
}

/** One snapshot of a backup group. */
export interface PBSSnapshotRef extends PBSGroupRef {
  backup_time: number;
}

/**
 * A key for one backup group, for React and for sets: a group's type and id
 * repeat across servers, datastores and namespaces.
 */
export function pbsGroupKey(group: PBSGroupRef): string {
  return JSON.stringify([
    group.pbs_server_id,
    group.datastore,
    group.ns ?? "",
    group.backup_type,
    group.backup_id,
  ]);
}

/** A key for one snapshot: its group's, and its backup time. */
export function pbsSnapshotKey(snapshot: PBSSnapshotRef): string {
  return JSON.stringify([
    snapshot.pbs_server_id,
    snapshot.datastore,
    snapshot.ns ?? "",
    snapshot.backup_type,
    snapshot.backup_id,
    snapshot.backup_time,
  ]);
}
