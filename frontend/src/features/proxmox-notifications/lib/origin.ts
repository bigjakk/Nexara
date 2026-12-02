/** Origin as Proxmox's grids word it. */
export function originKey(origin: string | undefined): string {
  switch (origin) {
    case "user-created":
      return "custom";
    case "modified-builtin":
      return "modifiedBuiltin";
    case "builtin":
      return "builtin";
    default:
      return "unknown";
  }
}

/** A builtin one that was never changed has nothing to remove or reset. */
export function removable(origin: string | undefined): boolean {
  return origin === "user-created" || origin === "modified-builtin";
}

