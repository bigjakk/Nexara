/** The route of a machine's console in a browser tab of its own (PortalConsolePage). */
export const PORTAL_CONSOLE_ROUTE = "portal/machines/:machineId/console";

/** The address of that tab for one machine. */
export function portalConsoleHref(machineId: string): string {
  return `/portal/machines/${encodeURIComponent(machineId)}/console`;
}
