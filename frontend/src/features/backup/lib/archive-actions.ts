import type { PVEBackupArchive } from "../types/backup";

type HasPermission = (action: string, resource: string) => boolean;

/**
 * Whether the caller may see an archive's configuration, which is its guest's:
 * the server asks view on the guest's kind, and on both for a backup of no
 * known kind.
 */
export function canShowArchiveConfig(
  archive: Pick<PVEBackupArchive, "guest_type">,
  hasPermission: HasPermission,
): boolean {
  const kinds =
    archive.guest_type === "qemu"
      ? ["vm"]
      : archive.guest_type === "lxc"
        ? ["container"]
        : ["vm", "container"];
  return kinds.every((kind) => hasPermission("view", kind));
}

/** Whether ArchiveRowActions offers the caller anything on the archive's row. */
export function archiveHasActions(
  archive: Pick<PVEBackupArchive, "guest_type">,
  hasPermission: HasPermission,
): boolean {
  return (
    hasPermission("manage", "backup") ||
    hasPermission("delete", "backup") ||
    canShowArchiveConfig(archive, hasPermission)
  );
}
