/**
 * The guest whose page `pathname` is, or null. A guest's page is reached under
 * more than one kind segment (the tree links to qemu and lxc; the Inventory
 * table, search, topology and the dashboard to vm and ct), so the tree tells
 * which guest is open by its cluster and id alone.
 */
export function openGuest(
  pathname: string,
): { clusterId: string; guestId: string } | null {
  const [, clusterId, guestId] =
    /^\/inventory\/[^/]+\/([^/]+)\/([^/]+)$/.exec(pathname) ?? [];
  return clusterId !== undefined && guestId !== undefined
    ? { clusterId, guestId }
    : null;
}
