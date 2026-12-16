import { ApiClientError } from "@/lib/api-client";

/**
 * The server's refusal code when it is one the page words itself; "other"
 * otherwise. The server's own sentence is never shown.
 */
export function refusalKey<const C extends readonly string[]>(
  err: unknown,
  known: C,
): C[number] | "other" {
  const code = err instanceof ApiClientError ? err.body.error : "";
  return known.find((k) => k === code) ?? "other";
}
