import {
  isNodePVEAtLeast,
  isPVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
  PVE_FEATURES,
  PVE_NODE_FEATURES,
} from "@/lib/pve-version";

import { type AccessPermissions, holdsPrivilege } from "../api/access-queries";

/** The realm of a user id: what follows its last "@". */
export function realmOf(userid: string): string {
  const at = userid.lastIndexOf("@");
  return at < 0 ? "" : userid.slice(at + 1);
}

/**
 * Whether Regenerate is on offer for a cluster whose nodes run these
 * pve-manager versions: `regenerate` arrived in pve-access-control 9.1.0, and
 * Proxmox's own button in pve-manager 9.1.10. A node whose version is not
 * known does not hold it back.
 */
export function tokenRegenerateSupported(
  nodeVersions: readonly string[],
): boolean {
  return everyNodeAtLeast(nodeVersions, PVE_NODE_FEATURES.TOKEN_REGENERATE);
}

/**
 * Whether Proxmox asks Nexara's token for a token owner's privileges
 * (lacksTokenOwnerPrivileges), which it does from pve-access-control 9.2.1: on
 * every node unless one is known to run an older pve-manager.
 */
export function tokenOwnerPrivilegesChecked(
  nodeVersions: readonly string[],
): boolean {
  return everyNodeAtLeast(
    nodeVersions,
    PVE_NODE_FEATURES.TOKEN_OWNER_PRIVILEGES,
  );
}

/** No node is known to run a pve-manager older than `floor`. */
function everyNodeAtLeast(
  nodeVersions: readonly string[],
  floor: string,
): boolean {
  return nodeVersions.every(
    (v) => !isPVEVersionKnown(nodePVEVersion(v)) || isNodePVEAtLeast(v, floor),
  );
}

/**
 * Whether Nexara's own token is known to lack what pve-access-control 9.2.1
 * asks of it to regenerate a token, or to create or keep one without privilege
 * separation: Permissions.Modify on / and Realm.AllocateUser on the owner's
 * realm (User.pm check_foreign_token_privs). A token never counts as its
 * owning user there. A privilege map not read yet is not "lacks".
 */
export function lacksTokenOwnerPrivileges(
  privileges: AccessPermissions | undefined,
  realm: string,
): boolean {
  if (privileges === undefined) return false;
  return (
    !holdsPrivilege(privileges, "/", "Permissions.Modify") ||
    !holdsPrivilege(privileges, `/access/realm/${realm}`, "Realm.AllocateUser")
  );
}

/**
 * Whether a cluster of this release is known to keep a token comment sent
 * empty: Proxmox clears it from pve-access-control 9.0.4. A cluster's version
 * is its release, so a 9.0 cluster is warned whichever 9.0 it runs.
 */
export function keepsClearedTokenComment(release: string): boolean {
  return (
    isPVEVersionKnown(release) &&
    !isPVEAtLeast(release, PVE_FEATURES.TOKEN_COMMENT_CLEAR)
  );
}

/**
 * Whether Nexara's token may read the permissions of `id`, a user or a full
 * token id: Proxmox asks for Sys.Audit on /access, except of the caller's own
 * id (API2/AccessControl.pm permissions; a token is never its user there). A
 * privilege map not read yet does not hold it back.
 */
export function mayReadPermissionsOf(
  privileges: AccessPermissions | undefined,
  id: string,
  ownTokenId: string | undefined,
): boolean {
  if (id === ownTokenId) return true;
  return (
    privileges === undefined ||
    holdsPrivilege(privileges, "/access", "Sys.Audit")
  );
}
