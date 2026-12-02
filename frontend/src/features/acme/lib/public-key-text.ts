import type { NodeCertificate } from "@/features/acme/api/acme-queries";

/** A certificate's key as Proxmox reads it: its type and size, or a dash. */
export function publicKeyText(cert: NodeCertificate): string {
  const bits = cert["public-key-bits"];
  const parts = [
    cert["public-key-type"] ?? "",
    bits === undefined ? "" : `${String(bits)} bits`,
  ].filter(Boolean);
  return parts.length === 0 ? "—" : parts.join(", ");
}
