/**
 * The name an archive's notes give, when it is not the guest that now holds
 * its VMID: Proxmox gives a new guest the lowest free VMID, so an archive under
 * it may be an earlier guest's (or this one's under its old name). Proxmox's
 * own notes template is {{guestname}}, so only a note whose first line is a
 * single name counts. A number (a {{vmid}} template), and a name the caller
 * knows is not a guest's (a node's, the cluster's), say nothing.
 */
export function notesNameAnother(
  notes: string,
  guestName: string | null | undefined,
  notGuests: readonly (string | null | undefined)[] = [],
): string | null {
  if (!guestName) return null;
  const first = (notes.split("\n")[0] ?? "").trim();
  if (
    first.length > 63 ||
    !/^[A-Za-z0-9][A-Za-z0-9.-]*$/.test(first) ||
    /^\d+$/.test(first)
  ) {
    return null;
  }
  const same = (name: string | null | undefined) =>
    !!name && name.toLowerCase() === first.toLowerCase();
  return same(guestName) || notGuests.some(same) ? null : first;
}
