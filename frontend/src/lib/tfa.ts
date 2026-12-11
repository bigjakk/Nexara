/**
 * Whether Proxmox's Two Factor view (widget-toolkit TfaView.js onLoad) shows an
 * entry as Locked: the user's lock has not run out, or the entry is a TOTP one
 * and the TOTP lock is set. The column then reads "Locked" in place of Enabled.
 */
export function tfaEntryLocked(
  user: { "totp-locked"?: boolean; "tfa-locked-until"?: number },
  entryType: string,
  nowSeconds: number,
): boolean {
  return (
    (user["tfa-locked-until"] ?? 0) > nowSeconds ||
    (entryType === "totp" && user["totp-locked"] === true)
  );
}
