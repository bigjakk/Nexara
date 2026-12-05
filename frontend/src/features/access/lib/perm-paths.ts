import {
  PVE_FEATURES,
  PVE_NODE_FEATURES,
  everyNodeAtLeast,
  isPVEVersionKnown,
  releaseMayHave,
} from "@/lib/pve-version";

/**
 * The fixed ACL paths of Proxmox's picker (data/PermPathStore.js), less
 * /sdn/fabrics, which permPathOptions adds from PVE 9.0.
 */
const FIXED_PATHS = [
  "/",
  "/access",
  "/access/groups",
  "/access/realm",
  "/mapping",
  "/mapping/cpu",
  "/mapping/hwrng",
  "/mapping/notifications",
  "/mapping/pci",
  "/mapping/usb",
  "/nodes",
  "/pool",
  "/sdn/zones",
  "/storage",
  "/vms",
];

export interface PermPathInventory {
  /** The cluster's release ("9.2"), or "" while unknown. */
  release: string;
  nodes: readonly { name: string; pve_version: string }[];
  vmids: readonly number[];
  storages: readonly string[];
  pools: readonly string[];
  zones: readonly string[];
}

/**
 * The paths Proxmox's Add permission window offers: the fixed ones, every node
 * and its certificates, and each guest, storage, pool and SDN zone, sorted as
 * its store sorts them. A path a node does not know is left out, since
 * Proxmox's own path check refuses it (AccessControl.pm check_path): the
 * certificates path unless every node runs 9.2.26, /sdn/fabrics before 9.0.
 */
export function permPathOptions(inv: PermPathInventory): string[] {
  const paths = new Set(FIXED_PATHS);
  const releaseOk = (floor: string) =>
    !isPVEVersionKnown(inv.release) || releaseMayHave(inv.release, floor);

  if (releaseOk(PVE_FEATURES.ACL_SDN_FABRICS)) paths.add("/sdn/fabrics");
  const certificates =
    releaseOk(PVE_NODE_FEATURES.ACL_NODE_CERTIFICATES) &&
    everyNodeAtLeast(
      inv.nodes.map((n) => n.pve_version),
      PVE_NODE_FEATURES.ACL_NODE_CERTIFICATES,
    );
  for (const node of inv.nodes) {
    paths.add(`/nodes/${node.name}`);
    if (certificates) paths.add(`/nodes/${node.name}/certificates`);
  }
  for (const vmid of inv.vmids) paths.add(`/vms/${String(vmid)}`);
  for (const storage of inv.storages) paths.add(`/storage/${storage}`);
  for (const pool of inv.pools) paths.add(`/pool/${pool}`);
  for (const zone of inv.zones) paths.add(`/sdn/zones/${zone}`);
  return [...paths].sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}
