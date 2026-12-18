import { ApiClientError } from "@/lib/api-client";

/** The codes of a container's host-level access, as the server names them. */
export const RISK_CODES = ["privileged", "host_mount", "device", "raw_lxc"];

/** The risks a 422 container_risks names, or null for any other error. */
export function riskCodesOf(error: unknown): string[] | null {
  if (!(error instanceof ApiClientError)) return null;
  if (error.body.error !== "container_risks") return null;
  return (error.body.risks ?? []).filter((r) => RISK_CODES.includes(r));
}
