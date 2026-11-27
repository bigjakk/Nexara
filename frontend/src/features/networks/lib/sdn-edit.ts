import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";

/** A setting as an SDN editor holds it: text, a number, or a list (DHCP ranges). */
export type SDNValue = string | number | readonly string[] | undefined;

type Values = Record<string, SDNValue>;

const isEmpty = (v: SDNValue): boolean =>
  v === undefined ||
  v === "" ||
  v === 0 ||
  (Array.isArray(v) && v.length === 0);

const same = (a: SDNValue, b: SDNValue): boolean =>
  Array.isArray(a) && Array.isArray(b)
    ? a.length === b.length && a.every((x, i) => x === b[i])
    : a === b;

/** The body of an SDN update: only what the draft changed, and `delete` for
 *  what it emptied that the opened object had. Proxmox keeps a setting that is
 *  merely left out, so an emptied field or an unticked flag must be named in
 *  `delete`. deleteAs renames a key whose Proxmox option has another name. */
export function sdnUpdateBody<T extends { delete?: string[] }>(
  opened: Partial<Record<Exclude<keyof T, "delete">, SDNValue>>,
  draft: Partial<Record<Exclude<keyof T, "delete">, SDNValue>>,
  deleteAs: Record<string, string> = {},
  pveVersion = "",
): T {
  const before: Values = opened;
  const after: Values = draft;
  const body: Record<string, string | number | string[]> = {};
  // Before PVE 8.1 an SDN PUT replaces the whole section and refuses delete,
  // and a cluster's version is empty until its first sync. So only a version
  // KNOWN to be 8.1+ gets the changed-only body; anything else gets the full
  // body of what is set, which every version accepts.
  if (
    !isPVEVersionKnown(pveVersion) ||
    !isPVEAtLeast(pveVersion, PVE_FEATURES.SDN_PARTIAL_UPDATE)
  ) {
    for (const [key, value] of Object.entries(after)) {
      if (value !== undefined && !isEmpty(value)) {
        body[key] = typeof value === "object" ? [...value] : value;
      }
    }
    return body as T;
  }
  const cleared: string[] = [];
  for (const [key, value] of Object.entries(after)) {
    if (value === undefined || same(before[key], value)) continue;
    if (!isEmpty(value)) {
      body[key] = typeof value === "object" ? [...value] : value;
    } else if (!isEmpty(before[key])) {
      cleared.push(deleteAs[key] ?? key);
    }
  }
  if (cleared.length > 0) body["delete"] = cleared;
  return body as T;
}

/** Whether an SDN editor offers a setting: the cluster's release has it, its
 *  version is not known yet, or the object already holds a value for it. */
export const sdnOffers = (
  pveVersion: string,
  floor: string,
  held: boolean,
): boolean =>
  held || !isPVEVersionKnown(pveVersion) || isPVEAtLeast(pveVersion, floor);

/** A subnet as created: Proxmox's cidr, else derived from the id the way
 *  pve-network does (Subnets.pm: split "<zone>-<network>-<mask>" on "-"). */
export function subnetCIDR(s: { subnet: string; cidr?: string }): string {
  if (s.cidr) return s.cidr;
  const parts = s.subnet.split("-");
  return parts.length === 3 ? `${parts[1] ?? ""}/${parts[2] ?? ""}` : s.subnet;
}

/** Proxmox's SHA-256 fingerprint (pve-common fingerprint-sha256). */
export const FINGERPRINT = /^([A-Fa-f0-9]{2}:){31}[A-Fa-f0-9]{2}$/;

/** A DHCP range as the update takes it. */
export const serializeRange = (start: string, end: string): string =>
  `start-address=${start},end-address=${end}`;
