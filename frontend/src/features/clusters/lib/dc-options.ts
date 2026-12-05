// Datacenter Options → General, in the shapes Proxmox reads and writes
// (pve-cluster DataCenterConfig.pm; pve-manager www/manager6/dc/OptionView.js).

import type { TokenPolicy } from "@/features/access/lib/token-policy";
import { fromBase64, toBase64 } from "@/lib/base64-text";
import type { Checked } from "@/lib/field-checks";
import {
  everyNodeAtLeast,
  isPVEVersionKnown,
  releaseMayHave,
} from "@/lib/pve-version";
import type { DatacenterPropertyObject } from "../api/cluster-options-queries";
import {
  buildLocation,
  checkCoordinate,
  checkLocationName,
  type LocationFields,
} from "./node-options";
import { replaceOwnedKeys, serializePropString } from "./prop-string";

/** An option's value as text: a property object (as Nexara reads one) as "key=value,…". */
export function optionText(v: unknown): string {
  if (v == null) return "";
  if (typeof v === "string") return v;
  if (typeof v === "object") {
    return Object.entries(v as Record<string, unknown>)
      .map(([k, val]) => `${k}=${String(val)}`)
      .join(",");
  }
  return typeof v === "number" || typeof v === "boolean" ? String(v) : "";
}

/**
 * Whether to offer the editor of an option newer than some releases: when the
 * cluster's release has it, when it is already set, or when the release is not
 * known. A floor with a patch also needs every node in `nodeVersions` at it.
 * Proxmox refuses an option its version lacks with a message of its own.
 */
export function datacenterOptionOffered(
  pveVersion: string,
  floor: string,
  stored: unknown,
  nodeVersions: readonly string[] = [],
): boolean {
  return (
    stored !== undefined ||
    !isPVEVersionKnown(pveVersion) ||
    (releaseMayHave(pveVersion, floor) && everyNodeAtLeast(nodeVersions, floor))
  );
}

/** The console viewers and Default's label (PVE.Utils.console_map); a stored applet reads back as html5. */
export const CONSOLE_DEFAULT_LABEL = "Default (xterm.js)";
export const CONSOLE_VIEWERS = [
  ["vv", "SPICE (remote-viewer)"],
  ["html5", "HTML5 (noVNC)"],
  ["xtermjs", "xterm.js"],
] as const;

/** The keyboard layouts (PVE.Utils.kvm_keymaps, the schema's PVE::Tools::kvmkeymaplist). */
export const KEYBOARD_LAYOUTS = [
  ["da", "Danish"],
  ["de", "German"],
  ["de-ch", "German (Swiss)"],
  ["en-gb", "English (UK)"],
  ["en-us", "English (USA)"],
  ["es", "Spanish"],
  ["fi", "Finnish"],
  ["fr", "French"],
  ["fr-be", "French (Belgium)"],
  ["fr-ca", "French (Canada)"],
  ["fr-ch", "French (Swiss)"],
  ["hu", "Hungarian"],
  ["is", "Icelandic"],
  ["it", "Italian"],
  ["ja", "Japanese"],
  ["lt", "Lithuanian"],
  ["mk", "Macedonian"],
  ["nl", "Dutch"],
  ["no", "Norwegian"],
  ["pl", "Polish"],
  ["pt", "Portuguese"],
  ["pt-br", "Portuguese (Brazil)"],
  ["sl", "Slovenian"],
  ["sv", "Swedish"],
  ["tr", "Turkish"],
] as const;

/**
 * The languages: the schema's enum (DataCenterConfig.pm) with the widget
 * toolkit's labels (Proxmox.Utils.language_map), whose ko the schema calls kr.
 */
export const LANGUAGE_DEFAULT_LABEL = "Default (English)";
export const LANGUAGES = [
  ["ar", "العربية - Arabic"],
  ["ca", "Català - Catalan"],
  ["da", "Dansk - Danish"],
  ["de", "Deutsch - German"],
  ["en", "English - English"],
  ["es", "Español - Spanish"],
  ["eu", "Euskera (Basque) - Euskera (Basque)"],
  ["fa", "فارسی - Persian (Farsi)"],
  ["fr", "Français - French"],
  ["hr", "Hrvatski - Croatian"],
  ["he", "עברית - Hebrew"],
  ["it", "Italiano - Italian"],
  ["ja", "日本語 - Japanese"],
  ["ka", "ქართული - Georgian"],
  ["kr", "한국어 - Korean"],
  ["nb", "Bokmål - Norwegian (Bokmal)"],
  ["nl", "Nederlands - Dutch"],
  ["nn", "Nynorsk - Norwegian (Nynorsk)"],
  ["pl", "Polski - Polish"],
  ["pt_BR", "Português Brasileiro - Portuguese (Brazil)"],
  ["ru", "Русский - Russian"],
  ["sl", "Slovenščina - Slovenian"],
  ["sv", "Svenska - Swedish"],
  ["tr", "Türkçe - Turkish"],
  ["ukr", "Українська - Ukrainian"],
  ["zh_CN", "中文（简体）- Chinese (Simplified)"],
  ["zh_TW", "中文（繁體）- Chinese (Traditional)"],
] as const;

/** The network address of an IPv4 CIDR ("192.0.2.5/24" → "192.0.2.0/24"), or null. */
function ipv4Network(cidr: string): string | null {
  const slash = cidr.indexOf("/");
  if (slash < 0) return null;
  const ip = cidr.slice(0, slash);
  const prefix = Number.parseInt(cidr.slice(slash + 1), 10);
  if (!Number.isFinite(prefix) || prefix < 0 || prefix > 32) return null;
  const octets = ip.split(".");
  if (octets.length !== 4) return null;
  const nums = octets.map((o) => Number.parseInt(o, 10));
  if (nums.some((n) => !Number.isFinite(n) || n < 0 || n > 255)) return null;
  const [a, b, c, d] = nums;
  if (a === undefined || b === undefined || c === undefined || d === undefined)
    return null;
  const ipNum = ((a << 24) | (b << 16) | (c << 8) | d) >>> 0;
  const mask = prefix === 0 ? 0 : (~0 << (32 - prefix)) >>> 0;
  const net = (ipNum & mask) >>> 0;
  return `${String((net >>> 24) & 0xff)}.${String((net >>> 16) & 0xff)}.${String((net >>> 8) & 0xff)}.${String(net & 0xff)}/${String(prefix)}`;
}

/** An IPv6 address's eight groups, or null (an embedded IPv4 or a zone is not taken). */
function ipv6Groups(address: string): number[] | null {
  const halves = address.split("::");
  if (halves.length > 2) return null;
  const head = halves[0] ? halves[0].split(":") : [];
  const tail = halves[1] ? halves[1].split(":") : [];
  const compressed = halves.length === 2;
  const zeros = 8 - head.length - tail.length;
  if (compressed ? zeros < 1 : zeros !== 0) return null;
  const parts = [
    ...head,
    ...Array<string>(compressed ? zeros : 0).fill("0"),
    ...tail,
  ];
  if (parts.some((p) => !/^[0-9a-f]{1,4}$/i.test(p))) return null;
  return parts.map((p) => Number.parseInt(p, 16));
}

/** The network address of an IPv6 CIDR, as RFC 5952 writes it ("2001:db8::5/64" → "2001:db8::/64"), or null. */
function ipv6Network(cidr: string): string | null {
  const slash = cidr.indexOf("/");
  if (slash < 0 || !/^\d{1,3}$/.test(cidr.slice(slash + 1))) return null;
  const prefix = Number(cidr.slice(slash + 1));
  const groups = ipv6Groups(cidr.slice(0, slash));
  if (!groups || prefix > 128) return null;
  const net = groups.map((g, i) => {
    const bits = Math.min(16, Math.max(0, prefix - i * 16));
    return g & ((0xffff << (16 - bits)) & 0xffff);
  });
  // The longest run of two or more zero groups, the first on a tie, is "::".
  let start = -1;
  let length = 1;
  for (let i = 0; i < 8;) {
    let j = i;
    while (j < 8 && net[j] === 0) j++;
    if (j - i > length) [start, length] = [i, j - i];
    i = j === i ? i + 1 : j;
  }
  const hex = net.map((g) => g.toString(16));
  const text =
    start < 0
      ? hex.join(":")
      : `${hex.slice(0, start).join(":")}::${hex.slice(start + length).join(":")}`;
  return `${text}/${String(prefix)}`;
}

/**
 * The networks the nodes' interfaces are on, IPv4 and IPv6, one each, sorted:
 * the suggestions of the migration and replication networks, as Proxmox's
 * network selector offers each interface's cidr and cidr6 (NetworkSelector.js).
 */
export function networkSuggestions(
  nodes: readonly {
    interfaces: readonly { cidr?: string; cidr6?: string }[];
  }[],
): string[] {
  const seen = new Set<string>();
  for (const node of nodes) {
    for (const iface of node.interfaces) {
      const v4 = iface.cidr ? ipv4Network(iface.cidr) : null;
      const v6 = iface.cidr6 ? ipv6Network(iface.cidr6) : null;
      if (v4) seen.add(v4);
      if (v6) seen.add(v6);
    }
  }
  return Array.from(seen).sort();
}

/**
 * The replication option for a Network as edited: the stored value with its
 * network replaced and its type kept, secure for a new one, as Proxmox's editor
 * submits it (type is required); any other key is kept. An emptied network is
 * "" (to delete): an option without one sends jobs to the target's default
 * address, not the migration network (pve-guest-common Replication.pm replicate).
 */
export function replicationValue(
  stored: DatacenterPropertyObject | undefined,
  network: string,
): string {
  if (network.trim() === "") return "";
  return replaceOwnedKeys(optionText(stored), ["type", "network"], {
    type: stored?.["type"] || "secure",
    network: network.trim(),
  });
}

/**
 * The fields Nexara edits of the u2f and webauthn options, in their editors'
 * order. allow-subdomains, which Proxmox's editor has no field for, and any
 * other key are kept as stored.
 */
export const U2F_KEYS = ["appid", "origin"] as const;
export const WEBAUTHN_KEYS = ["rp", "origin", "id"] as const;
export type U2FFields = Record<(typeof U2F_KEYS)[number], string>;
export type WebAuthnFields = Record<(typeof WEBAUTHN_KEYS)[number], string>;

/** The stored values of `keys`, "" for one that is not set. */
export function signInFieldsOf<K extends string>(
  stored: DatacenterPropertyObject | undefined,
  keys: readonly K[],
): Record<K, string> {
  const out = {} as Record<K, string>;
  for (const key of keys) out[key] = stored?.[key] ?? "";
  return out;
}

/**
 * A sign-in option (u2f, webauthn) for its fields as edited: null when they
 * are as stored, "" (to delete) when all are empty, as Proxmox's editor deletes
 * an empty one, and otherwise the stored value with those fields replaced.
 */
export function signInOptionValue<K extends string>(
  stored: DatacenterPropertyObject | undefined,
  keys: readonly K[],
  fields: Record<K, string>,
): string | null {
  const values: Record<string, string> = {};
  for (const key of keys) values[key] = fields[key].trim();
  if (keys.every((key) => values[key] === (stored?.[key] ?? ""))) return null;
  if (keys.every((key) => values[key] === "")) return "";
  return replaceOwnedKeys(optionText(stored), keys, values);
}

/**
 * The second factors a sign-in save would break, by kind: a stored WebAuthn ID
 * changed or cleared, a stored U2F AppID changed, or either option removed.
 * Proxmox takes any of these and fails only at sign-in.
 */
export function signInBreakage(
  stored: {
    u2f?: DatacenterPropertyObject | undefined;
    webauthn?: DatacenterPropertyObject | undefined;
  },
  u2f: U2FFields,
  webauthn: WebAuthnFields,
): ("WebAuthn" | "U2F")[] {
  const kinds: ("WebAuthn" | "U2F")[] = [];
  const storedId = stored.webauthn?.["id"] ?? "";
  if (
    (storedId !== "" && webauthn.id.trim() !== storedId) ||
    (stored.webauthn !== undefined &&
      signInOptionValue(stored.webauthn, WEBAUTHN_KEYS, webauthn) === "")
  ) {
    kinds.push("WebAuthn");
  }
  const storedAppId = stored.u2f?.["appid"] ?? "";
  if (
    (storedAppId !== "" && u2f.appid.trim() !== storedAppId) ||
    (stored.u2f !== undefined &&
      signInOptionValue(stored.u2f, U2F_KEYS, u2f) === "")
  ) {
    kinds.push("U2F");
  }
  return kinds;
}

/**
 * Whether the WebAuthn ID can serve the origin: its host name, or a domain the
 * host is under, as WebAuthn requires of a relying party ID. An origin that is
 * not set or not a URL is not judged.
 */
export function webAuthnIdFitsOrigin(fields: WebAuthnFields): boolean {
  const id = fields.id.trim().toLowerCase();
  let host: string;
  try {
    host = new URL(fields.origin.trim()).hostname.toLowerCase();
  } catch {
    return true;
  }
  return id === "" || host === id || host.endsWith(`.${id}`);
}

/** Proxmox's editor requires WebAuthn's name and ID once any of its fields is set. */
export function webAuthnIncomplete(fields: WebAuthnFields): boolean {
  return (
    WEBAUTHN_KEYS.some((key) => fields[key].trim() !== "") &&
    (fields.rp.trim() === "" || fields.id.trim() === "")
  );
}

/**
 * The API token policy as its editor holds it (OptionView.js): TokenPolicy's
 * keys, each flag as a checkbox, and the maximum lifetime in days as typed, ""
 * for no limit. require-expiry is the explicit choice; a maximum lifetime
 * shows it checked and locks it (tokenPolicyRequiresExpiry).
 */
export type TokenPolicyFields = {
  [K in keyof TokenPolicy]: K extends "max-lifetime" ? string : boolean;
};

const DAY = 86_400;

/** The stored policy as its editor opens it: the maximum lifetime in days, rounded up to hundredths. */
export function tokenPolicyFieldsOf(
  stored: DatacenterPropertyObject | undefined,
): TokenPolicyFields {
  const flag = (key: Exclude<keyof TokenPolicy, "max-lifetime">) =>
    stored?.[key] === "1";
  const seconds = Number(stored?.["max-lifetime"] ?? Number.NaN);
  return {
    "require-expiry": flag("require-expiry"),
    "max-lifetime": Number.isFinite(seconds)
      ? String(Math.ceil((seconds / DAY) * 100) / 100)
      : "",
    "default-to-max-lifetime": flag("default-to-max-lifetime"),
    "disallow-expiry-extension": flag("disallow-expiry-extension"),
    "allow-extension-on-regenerate": flag("allow-extension-on-regenerate"),
    "require-privilege-separation": flag("require-privilege-separation"),
  };
}

/** Whether Require Expiration Date shows checked: a maximum lifetime implies it. */
export function tokenPolicyRequiresExpiry(fields: TokenPolicyFields): boolean {
  return fields["require-expiry"] || fields["max-lifetime"].trim() !== "";
}

/**
 * A field changed, with the editor's dependent rules: no maximum lifetime
 * clears Default to Max. Lifetime, and Disallow Extending Expiration cleared
 * clears Allow Extension on Regeneration.
 */
export function withTokenPolicyField<K extends keyof TokenPolicyFields>(
  fields: TokenPolicyFields,
  key: K,
  value: TokenPolicyFields[K],
): TokenPolicyFields {
  const next = { ...fields, [key]: value };
  if (next["max-lifetime"].trim() === "") {
    next["default-to-max-lifetime"] = false;
  }
  if (!next["disallow-expiry-extension"]) {
    next["allow-extension-on-regenerate"] = false;
  }
  return next;
}

/**
 * The token-policy value of the fields, as Proxmox's editor writes it: "" (to
 * delete) when nothing is set; an untouched maximum lifetime as stored, a
 * changed one as round(days * 86400). A key the editor does not have is kept.
 */
export function tokenPolicyValue(
  fields: TokenPolicyFields,
  stored: DatacenterPropertyObject | undefined,
): Checked<string> {
  const days = fields["max-lifetime"].trim();
  const policy: Record<string, string> = {};
  if (tokenPolicyRequiresExpiry(fields)) policy["require-expiry"] = "1";
  // Proxmox's editor disables, and so does not send, these two without the
  // setting each depends on.
  if (days !== "" && fields["default-to-max-lifetime"]) {
    policy["default-to-max-lifetime"] = "1";
  }
  if (fields["disallow-expiry-extension"]) {
    policy["disallow-expiry-extension"] = "1";
    if (fields["allow-extension-on-regenerate"]) {
      policy["allow-extension-on-regenerate"] = "1";
    }
  }
  if (fields["require-privilege-separation"]) {
    policy["require-privilege-separation"] = "1";
  }
  const storedSeconds = stored?.["max-lifetime"];
  if (
    storedSeconds !== undefined &&
    days === tokenPolicyFieldsOf(stored)["max-lifetime"]
  ) {
    policy["max-lifetime"] = storedSeconds;
  } else if (days !== "") {
    const n = Number(days);
    if (!Number.isFinite(n) || n < 0.01) {
      return {
        ok: false,
        error: "Enter the maximum lifetime in days, 0.01 or more.",
      };
    }
    policy["max-lifetime"] = String(Math.round(n * DAY));
  }
  for (const [key, value] of Object.entries(stored ?? {})) {
    if (!(key in fields)) policy[key] = value;
  }
  return { ok: true, value: serializePropString(policy) };
}

/** Whether two sets of an editor's fields are the same, key by key. */
export function fieldsEqual<T extends object>(a: T, b: T): boolean {
  return (Object.keys(a) as (keyof T)[]).every((key) => a[key] === b[key]);
}

/**
 * The consent text as its editor shows it: decoded from the base64 Proxmox
 * stores, or as stored when that is not base64 of text.
 */
export function consentTextOf(stored: string | undefined): string {
  if (stored === undefined || stored === "") return "";
  return fromBase64(stored) ?? stored;
}

/**
 * The consent-text value of the text as edited: base64 of its UTF-8, as
 * Proxmox's editor saves it, or "" (to delete) for no text. A text over
 * Proxmox's 64 KiB is left for Proxmox to refuse.
 */
export function consentTextValue(text: string): string {
  return text === "" ? "" : toBase64(text);
}

/**
 * The location value of its fields as edited, with the node dialog's checks:
 * "" (to delete) when all three are empty, as Proxmox's editor deletes it,
 * otherwise the stored value with the changed fields rewritten.
 */
export function locationValue(
  fields: LocationFields,
  stored: string | undefined,
): Checked<string> {
  const latitude = checkCoordinate(fields.latitude, "latitude", 90);
  if (!latitude.ok) return latitude;
  const longitude = checkCoordinate(fields.longitude, "longitude", 180);
  if (!longitude.ok) return longitude;
  const name = checkLocationName(fields.name);
  if (!name.ok) return name;
  const values = {
    latitude: latitude.value,
    longitude: longitude.value,
    name: name.value,
  };
  if (values.latitude === "" && values.longitude === "" && values.name === "") {
    return { ok: true, value: "" };
  }
  if (values.latitude === "" || values.longitude === "") {
    return {
      ok: false,
      error: "A location needs both a latitude and a longitude.",
    };
  }
  return { ok: true, value: buildLocation(values, stored ?? "") };
}
