import type { PBSPinnedCertificate } from "../api/pbs-certificate-queries";

/**
 * Whether Nexara's calls to the server are refused until its certificate is
 * trusted: a pinned server serving another certificate, or one with no pin
 * whose certificate the trusted CAs no longer vouch for. An expired one is not:
 * the CAs refuse it for that, and it wants renewing. (Not-yet-valid is not
 * judged: a certificate PBS just made starts on its clock, not the browser's.)
 */
export function needsTrust(
  cert: PBSPinnedCertificate,
  now = Date.now(),
): boolean {
  if (cert.pinned) return !cert.matches_pin;
  return now <= cert.live.not_after * 1000 && !cert.live.ca_verified;
}
