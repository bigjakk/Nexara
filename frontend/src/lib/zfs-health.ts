/**
 * widget-toolkit's render_zfs_health (src/Utils.js), which Proxmox's PVE and PBS
 * pool lists and Detail window share: ONLINE and a spare's AVAIL are fine,
 * REMOVED and DEGRADED a warning, UNAVAIL, FAULTED and OFFLINE a fault, and
 * anything zpool may add is shown as a warning, as its question mark.
 */
export function zfsHealthTone(health: string): "ok" | "warn" | "bad" {
  switch (health) {
    case "ONLINE":
    case "AVAIL":
      return "ok";
    case "UNAVAIL":
    case "FAULTED":
    case "OFFLINE":
      return "bad";
    default:
      return "warn";
  }
}
