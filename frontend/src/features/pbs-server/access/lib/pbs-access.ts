import type { PBSUser } from "../api/pbs-access-queries";

/** The user of an auth id: "alice@pbs!token01" is alice@pbs's, "alice@pbs" is its own. */
export function userOfAuthId(authId: string): string {
  const bang = authId.lastIndexOf("!");
  return bang < 0 ? authId : authId.slice(0, bang);
}

/** The token name of an auth id, "" for a user's. */
export function tokenNameOf(authId: string): string {
  const bang = authId.lastIndexOf("!");
  return bang < 0 ? "" : authId.slice(bang + 1);
}

/** The realm of a user id: the text after its last "@". */
export function realmOf(userid: string): string {
  const at = userid.lastIndexOf("@");
  return at < 0 ? "" : userid.slice(at + 1);
}

/** The name of a user id: the text before its last "@". */
export function nameOf(userid: string): string {
  const at = userid.lastIndexOf("@");
  return at < 0 ? userid : userid.slice(0, at);
}

/** Whether an auth id is, or belongs to, the token Nexara uses (its full id, "user@realm!name"). */
export function isOwnAuthId(authId: string, ownTokenId: string): boolean {
  return authId === ownTokenId;
}

/** Whether a user is the one Nexara's token belongs to. */
export function isOwnUser(userid: string, ownTokenId: string): boolean {
  return userOfAuthId(ownTokenId) === userid;
}

/** PBS's `enable`: absent is enabled. */
export function isEnabled(entry: { enable?: boolean | undefined }): boolean {
  return entry.enable !== false;
}

/** Whether an account or a token has passed its expiry, as PBS judges it: 0 < expire < now. */
export function isExpired(
  entry: { expire?: number | undefined },
  nowSeconds: number,
): boolean {
  const expire = entry.expire ?? 0;
  return expire > 0 && expire < nowSeconds;
}

/** Whether PBS holds the user out of a second factor: the TFA Lock column's "Locked". */
export function isTfaLocked(
  user: Pick<PBSUser, "totp-locked" | "tfa-locked-until">,
  nowSeconds: number,
): boolean {
  return (
    user["totp-locked"] === true || (user["tfa-locked-until"] ?? 0) > nowSeconds
  );
}
