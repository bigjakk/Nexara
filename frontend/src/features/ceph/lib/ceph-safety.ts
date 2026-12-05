/** The slugs of the 409 and 503 a stop or restart answers Ceph's verdict with (handlers.CephNotOKToStopCode, CephSafetyUnavailableCode). */
export const CEPH_SAFETY_REFUSALS = new Set([
  "ceph_not_ok_to_stop",
  "ceph_safety_unavailable",
]);

/** The API hint the server ends a refusal with; the dialog has its own wording. */
export const API_HINT =
  " Nothing was done; override_ceph_safety=true proceeds anyway.";

export function refusalText(err: Error): string {
  return err.message.endsWith(API_HINT)
    ? err.message.slice(0, -API_HINT.length)
    : err.message;
}
