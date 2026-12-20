import type { TFunction } from "i18next";
import type { PBSProbe } from "../api/pbs-server-queries";

/** The probe codes the dialog says in its own words; another is shown as the server put it. */
const CODES = [
  "secret_missing",
  "secret_again",
  "token_refused",
  "not_pbs",
  "version_error",
  "unreachable",
];

/** The probe's message in the locale's words by its code; the server's text for a code it does not name. */
export function probeMessage(
  probe: PBSProbe,
  t: TFunction<"pbs-server">,
): string {
  return probe.code !== undefined && CODES.includes(probe.code)
    ? t(`check.code.${probe.code}`)
    : probe.message;
}

/**
 * What the registration check found wrong, as sentences for the dialog: the
 * server did not answer, it refused the token, or its token lacks privileges
 * the server page's screens need. Empty means reachable, authenticated and
 * fully privileged. A privilege PBS could not be asked about is not missing.
 */
export function checkProblems(
  probe: PBSProbe | undefined,
  t: TFunction<"pbs-server">,
): string[] {
  if (probe === undefined) return [];
  if (!probe.reachable || !probe.authenticated) return [probeMessage(probe, t)];
  const problems: string[] = [];
  const missing = probe.needs.filter((need) => need.held === false);
  if (missing.length > 0) {
    problems.push(
      t("check.lacks", {
        count: missing.length,
        list: missing
          .map((need) =>
            t("check.privilegeOn", {
              privilege: need.privilege,
              path: need.path,
            }),
          )
          .join(", "),
      }),
    );
  }
  if (probe.same_as !== undefined && probe.same_as !== "") {
    problems.push(t("check.sameAs", { name: probe.same_as }));
  }
  return problems;
}
