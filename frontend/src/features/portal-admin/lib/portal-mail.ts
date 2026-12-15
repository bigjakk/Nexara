import { ApiClientError } from "@/lib/api-client";
import type { PortalMailOutcome } from "@/types/api";

/**
 * The i18n key (portal-admin) of the sentence for what became of an invite's
 * email, or null when no email was involved ("none", or no answer).
 */
export function mailOutcomeKey(outcome: PortalMailOutcome | undefined) {
  switch (outcome) {
    case "sent":
      return "mail.sent";
    case "failed":
      return "mail.failed";
    case "skipped":
      return "mail.skipped";
    default:
      return null;
  }
}

/**
 * What a 422 says is wrong, by field: its `details` entries as strings, keyed
 * as the server keys them (nested fields as `defaults.<key>`). Empty for any
 * other error.
 */
export function fieldErrorsOf(error: unknown): Record<string, string> {
  if (!(error instanceof ApiClientError) || error.status !== 422) return {};
  const out: Record<string, string> = {};
  for (const [field, why] of Object.entries(error.body.details ?? {})) {
    if (typeof why === "string") out[field] = why;
  }
  return out;
}
