import type {
  ACMEPlugin,
  NodeACMEConfig,
} from "@/features/acme/api/acme-queries";
import { joinSegments, setSegment, splitSegments } from "@/lib/property-string";

/**
 * A node's ACME settings as Proxmox writes them (pve-manager PVE/NodeConfig.pm):
 * `acme: account=<name>[,domains=<d1;d2>]` and up to six
 * `acmedomainN: domain=<d>[,plugin=<id>][,alias=<a>]`. Parsed and printed as
 * Proxmox's own node ACME view does (www/manager6/Parser.js parseACME and
 * printACME, Utils.js remove_domain_from_acme, node/ACME.js).
 */

/** The `acme` setting: the account and the standalone (HTTP) domains. */
export interface NodeACME {
  account?: string;
  domains: string[];
}

/** One acmedomainN slot's value. */
export interface ACMEDomainEntry {
  domain: string;
  plugin: string;
  alias: string;
}

/** The six slots Proxmox has (NodeConfig.pm: 0 .. $MAXDOMAINS, which is 5). */
export const ACME_DOMAIN_KEYS = [
  "acmedomain0",
  "acmedomain1",
  "acmedomain2",
  "acmedomain3",
  "acmedomain4",
  "acmedomain5",
] as const;

export type ACMEDomainKey = (typeof ACME_DOMAIN_KEYS)[number];

/** A domain the node orders a certificate for, and where it is set. */
export interface NodeACMEDomain extends ACMEDomainEntry {
  /** Where it is configured: `acme`'s domain list, or an acmedomainN slot. */
  configKey: "acme" | ACMEDomainKey;
  /** The challenge: HTTP for a standalone domain, DNS through a DNS plugin. */
  type: "HTTP" | "DNS";
}

/**
 * The `acme` setting, or null for one Proxmox's view cannot read (a part that
 * is not key=value). Absent, it is no account (Proxmox then uses "default")
 * and no domains.
 */
export function parseACME(value: string | undefined): NodeACME | null {
  const out: NodeACME = { domains: [] };
  for (const seg of splitSegments(value ?? "")) {
    if (seg.key === null) return null;
    if (seg.key === "account") out.account = seg.value;
    else if (seg.key === "domains") out.domains = seg.value.split(";");
  }
  return out;
}

/**
 * The `acme` setting with one key's part written in its place, appended when
 * it has none, or removed for null; every other part is kept as stored.
 */
function withACMEKey(
  value: string | undefined,
  key: string,
  text: string | null,
): string {
  return joinSegments(
    setSegment(splitSegments(value ?? ""), (s) => s.key === key, text),
  );
}

/** The `acme` setting without one domain, each kept once (remove_domain_from_acme). */
export function withoutACMEDomain(acme: NodeACME, domain: string): NodeACME {
  return {
    ...acme,
    domains: acme.domains.filter(
      (d, i, all) => all.indexOf(d) === i && d !== domain,
    ),
  };
}

/** An acmedomainN value: domain is the default key. */
export function parseDomainEntry(val: string): ACMEDomainEntry {
  const out: ACMEDomainEntry = { domain: "", plugin: "", alias: "" };
  for (const seg of splitSegments(val)) {
    if (seg.key === null) {
      if (out.domain === "") out.domain = seg.value;
    } else if (
      seg.key === "domain" ||
      seg.key === "plugin" ||
      seg.key === "alias"
    ) {
      out[seg.key] = seg.value;
    }
  }
  return out;
}

export function buildDomainEntry(
  domain: string,
  plugin: string,
  alias: string,
): string {
  let entry = `domain=${domain}`;
  if (plugin) entry += `,plugin=${plugin}`;
  if (alias) entry += `,alias=${alias}`;
  return entry;
}

/**
 * Every domain of the node, from both places Proxmox reads them
 * (NodeConfig.pm get_acme_conf): the `acme` list first, as Proxmox's view
 * lists them, then the slots in order. A slot's plugin decides its challenge:
 * none, or the standalone plugin, is HTTP. `keys` are the slots the server has:
 * Proxmox VE's six by default, PBS passes its five.
 */
export function nodeACMEDomains(
  config: NodeACMEConfig | undefined,
  plugins: readonly ACMEPlugin[] = [],
  keys: readonly ACMEDomainKey[] = ACME_DOMAIN_KEYS,
): NodeACMEDomain[] {
  const out: NodeACMEDomain[] = [];
  for (const domain of parseACME(config?.acme)?.domains ?? []) {
    if (domain === "") continue;
    out.push({
      domain,
      plugin: "",
      alias: "",
      configKey: "acme",
      type: "HTTP",
    });
  }
  for (const key of keys) {
    const value = config?.[key];
    if (!value) continue;
    const entry = parseDomainEntry(value);
    const kind = plugins.find((p) => p.plugin === entry.plugin)?.type;
    const http =
      entry.plugin === "" ||
      entry.plugin === "standalone" ||
      kind === "standalone";
    out.push({ ...entry, configKey: key, type: http ? "HTTP" : "DNS" });
  }
  return out;
}

/** The account the node orders with: Proxmox reads none as "default". */
export function nodeACMEAccount(config: NodeACMEConfig | undefined): string {
  return parseACME(config?.acme)?.account ?? "default";
}

/**
 * What removing a domain writes: a slot is deleted; a domain of the `acme`
 * list is cut from it, and `acme` deleted once it holds nothing. Null when
 * the `acme` setting cannot be read, so it is not rewritten blind.
 */
export function removeDomainWrite(
  config: NodeACMEConfig | undefined,
  domain: NodeACMEDomain,
): { acme?: string; delete?: string[] } | null {
  if (domain.configKey !== "acme") return { delete: [domain.configKey] };
  const acme = parseACME(config?.acme);
  if (acme === null) return null;
  const rest = withoutACMEDomain(acme, domain.domain).domains;
  const next = withACMEKey(
    config?.acme,
    "domains",
    rest.length > 0 ? `domains=${rest.join(";")}` : null,
  );
  return next === "" ? { delete: ["acme"] } : { acme: next };
}

/**
 * What choosing an account writes: `acme` with the account replaced and its
 * domains kept. Null when the `acme` setting cannot be read.
 */
export function accountWrite(
  config: NodeACMEConfig | undefined,
  account: string,
): { acme: string } | null {
  if (parseACME(config?.acme) === null) return null;
  return { acme: withACMEKey(config?.acme, "account", `account=${account}`) };
}
