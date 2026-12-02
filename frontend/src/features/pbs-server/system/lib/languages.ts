import { LANGUAGES } from "@/features/clusters/lib/dc-options";

/**
 * The languages PBS's default-lang takes (pbs-api-types Translation): the
 * datacenter list's, less the ones PBS lacks, plus Galician and Hungarian,
 * which PVE's own enum does not have.
 */
const PBS_ONLY: readonly (readonly [string, string])[] = [
  ["gl", "Galego - Galician"],
  ["hu", "Magyar - Hungarian"],
];
const PBS_CODES = new Set([
  "ar",
  "ca",
  "da",
  "de",
  "en",
  "es",
  "eu",
  "fa",
  "fr",
  "gl",
  "he",
  "hu",
  "it",
  "ja",
  "kr",
  "nb",
  "nl",
  "nn",
  "pl",
  "pt_BR",
  "ru",
  "sl",
  "sv",
  "tr",
  "zh_CN",
  "zh_TW",
]);

export const PBS_LANGUAGES: readonly (readonly [string, string])[] = [
  ...LANGUAGES.filter(([code]) => PBS_CODES.has(code)),
  ...PBS_ONLY,
].sort(([a], [b]) => a.localeCompare(b));
