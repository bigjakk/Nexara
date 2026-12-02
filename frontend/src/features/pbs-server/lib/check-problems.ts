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
  const problems: string[] = [];
  const missing = probe.needs.filter((need) => need.held === false);
  if (missing.length > 0) {
    problems.push(
      `The token lacks ${String(missing.length)} privilege${missing.length === 1 ? "" : "s"}: ${missing
        .map((need) => `${need.privilege} on ${need.path}`)
        .join(", ")}.`,
    );
  }
  if (probe.same_as !== undefined && probe.same_as !== "") {
    problems.push(
      `This is the same PBS as ${probe.same_as}: its datastores, jobs and tasks would show under both.`,
    );
  }
  return problems;
}
