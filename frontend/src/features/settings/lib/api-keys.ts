export type ExpiryOption = "never" | "30" | "90" | "365";

export const EXPIRY_LABELS: Record<ExpiryOption, string> = {
  never: "Never",
  "30": "30 days",
  "90": "90 days",
  "365": "1 year",
};

export function getExpirySeconds(option: ExpiryOption): number | undefined {
  if (option === "never") return undefined;
  return Number(option) * 86400; // days to seconds
}

export function getKeyStatus(key: {
  is_revoked: boolean;
  expires_at: string | null;
}): {
  label: "Active" | "Expired" | "Revoked";
  variant: "healthy" | "secondary" | "warning";
} {
  if (key.is_revoked) {
    return { label: "Revoked", variant: "secondary" };
  }
  if (key.expires_at && new Date(key.expires_at) < new Date()) {
    return { label: "Expired", variant: "warning" };
  }
  return { label: "Active", variant: "healthy" };
}
