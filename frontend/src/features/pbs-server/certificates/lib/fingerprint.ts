/** A fingerprint as bare lower-case hex, the way Nexara compares a pin (proxmox.NormalizeFingerprint). */
export function normalizeFingerprint(fingerprint: string): string {
  return fingerprint.replaceAll(":", "").toLowerCase();
}
