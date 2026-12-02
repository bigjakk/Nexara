import type { PBSProbe } from "../api/pbs-server-queries";

/**
 * What the registration check found wrong, as sentences for the dialog: the
 * server did not answer, it refused the token, or its token lacks privileges
 * the server page's screens need. Empty means reachable, authenticated and
 * fully privileged. A privilege PBS could not be asked about is not missing.
 */
export function checkProblems(probe: PBSProbe | undefined): string[] {
  if (probe === undefined) return [];
  if (!probe.reachable || !probe.authenticated) return [probe.message];
  const missing = probe.needs.filter((need) => need.held === false);
  if (missing.length === 0) return [];
  return [
    `The token lacks ${String(missing.length)} privilege${missing.length === 1 ? "" : "s"}: ${missing
      .map((need) => `${need.privilege} on ${need.path}`)
      .join(", ")}.`,
  ];
}
