import { ApiClientError } from "@/lib/api-client";

/** PBS's refusal as the server words it (mapPBSHostError): a 403 beginning "PBS refused". */
export function isPBSRefusal(error: unknown): error is ApiClientError {
  return (
    error instanceof ApiClientError &&
    error.status === 403 &&
    error.message.startsWith("PBS refused")
  );
}
