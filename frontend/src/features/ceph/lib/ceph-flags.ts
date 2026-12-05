import type { TFunction } from "i18next";

/**
 * The flags whose setting stops client I/O or Ceph's own recovery and failure
 * handling, cluster-wide: setting one asks first. pause is the one that stops
 * every guest on Ceph storage.
 */
const WARN_WHEN_SET = [
  "pause",
  "norecover",
  "nobackfill",
  "norebalance",
  "noout",
  "nodown",
  "noup",
  "noin",
] as const;

/**
 * What to say before Apply sends `changes` (flag name to the state asked for):
 * one sentence for each flag being set that holds Ceph back, pause worded
 * strongest, and one for clearing noout under a running rolling update.
 */
export function flagWarnings(
  changes: Record<string, boolean>,
  rollingUpdateRunning: boolean,
  t: TFunction<"ceph">,
): string[] {
  const warnings: string[] = [];
  for (const name of WARN_WHEN_SET) {
    if (changes[name] !== true) continue;
    warnings.push(
      name === "pause" ? t("flags.pauseWarning") : t(`flags.effect.${name}`),
    );
  }
  if (rollingUpdateRunning && changes["noout"] === false) {
    warnings.push(t("flags.rollingWarning"));
  }
  return warnings;
}
