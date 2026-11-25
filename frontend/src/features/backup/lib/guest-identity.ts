/**
 * A guest's identity as Proxmox VE keeps it from pve-manager 9.2.33: a uid in
 * the meta property of its config (pve-guest-common GuestIdentity.pm). A
 * restore over a guest whose uid is not the backup's fails unless it allows
 * the mismatch (allow-identity-mismatch).
 */

const UID = /^[a-z2-7]{20}$/;

/**
 * The uid in a meta property string, as parse_identity reads it: null when
 * there is none, when it is not 20 base32 characters, or when it is repeated.
 */
export function uidOfMeta(meta: string | undefined): string | null {
  if (meta === undefined) return null;
  let uid: string | null | undefined;
  for (const part of meta.split(",")) {
    const eq = part.indexOf("=");
    if (eq <= 0 || part.slice(0, eq) !== "uid") continue;
    uid = uid === undefined ? part.slice(eq + 1) : null;
  }
  return uid && UID.test(uid) ? uid : null;
}

/**
 * The uid in a backup's configuration as extractconfig answers it, as
 * parse_identity_from_raw_config reads it: the last meta line of the main
 * section counts.
 */
export function uidOfConfig(config: string): string | null {
  let meta: string | undefined;
  for (const line of config.split("\n")) {
    if (line.startsWith("[")) break;
    const value = /^meta:(.+)$/s.exec(line)?.[1];
    if (value !== undefined) meta = value.trim();
  }
  return uidOfMeta(meta);
}

/** A uid as the Restore dialog reads it, the backup's or the guest's. */
export type UidRead =
  | { state: "reading" }
  | { state: "unreadable" }
  | { state: "read"; uid: string | null };

/**
 * What a restore over an existing guest offers, as Proxmox's Restore window
 * decides it: the opt-in when the uids differ ("mismatch", with its hint) or
 * when either could not be read ("unknown"), and nothing when the backup or the
 * guest has no uid, or both have the same. "pending" until that can be told,
 * while Proxmox's window is masked.
 */
export type IdentityOffer = "none" | "pending" | "unknown" | "mismatch";

export function identityOffer(backup: UidRead, guest: UidRead): IdentityOffer {
  if (backup.state === "unreadable") return "unknown";
  if (backup.state === "reading") return "pending";
  if (backup.uid === null) return "none";
  if (guest.state === "unreadable") return "unknown";
  if (guest.state === "reading") return "pending";
  return guest.uid === null || guest.uid === backup.uid ? "none" : "mismatch";
}

/**
 * Whether a restore failed on the identity check: in its task, whose message
 * ends "use 'allow-identity-mismatch' to overwrite the VM anyway"
 * (prepare_restore), or refused by Nexara before the guest was stopped.
 */
export function failedOnIdentity(message: string): boolean {
  return /'allow-identity-mismatch'|allow_identity_mismatch overwrites/.test(
    message,
  );
}
