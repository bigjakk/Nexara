/**
 * The ACL paths PBS's path selector offers (www/form/PermissionPathSelector.js),
 * to which the server's datastores are added as /datastore/<name>.
 */
export const PBS_ACL_PATHS: readonly string[] = [
  "/",
  "/access",
  "/access/acl",
  "/access/users",
  "/access/domains",
  "/access/openid",
  "/datastore",
  "/remote",
  "/system",
  "/system/certificates",
  "/system/disks",
  "/system/encryption-keys",
  "/system/log",
  "/system/network",
  "/system/network/dns",
  "/system/network/interfaces",
  "/system/notifications",
  "/system/s3-endpoint",
  "/system/services",
  "/system/status",
  "/system/tasks",
  "/system/time",
  "/tape",
  "/tape/device",
  "/tape/pool",
  "/tape/job",
];

/** The choices of the path field: PBS's list and one path per datastore, sorted. */
export function aclPathChoices(datastores: readonly string[]): string[] {
  return [
    ...new Set([...PBS_ACL_PATHS, ...datastores.map((d) => `/datastore/${d}`)]),
  ].sort();
}

/**
 * Whether an ACL entry can affect aclPath, as PBS's own Permissions view for a
 * datastore decides it (www/config/ACLView.js): the root, the path itself,
 * every path below it, and every path above it that is a prefix of it.
 */
export function affectsPath(entryPath: string, aclPath: string): boolean {
  if (entryPath === "/" || entryPath === aclPath) return true;
  if (entryPath.length > aclPath.length) {
    return entryPath.startsWith(`${aclPath}/`);
  }
  const entry = entryPath.split("/");
  const wanted = aclPath.split("/");
  const common = Math.min(entry.length, wanted.length);
  for (let i = 1; i < common; i++) {
    if (entry[i] !== wanted[i]) return false;
  }
  return true;
}
