/**
 * The fingerprint to store for a certificate fetch-fingerprint read: none when a
 * trusted CA vouches for it (self_signed is false), so that a renewal needs
 * nothing; its own when none does.
 */
export function pinToStore(
  fetched: { fingerprint: string; self_signed: boolean } | null | undefined,
): string {
  return fetched?.self_signed === true ? fetched.fingerprint : "";
}
