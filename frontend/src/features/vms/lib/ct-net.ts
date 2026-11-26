import { parseKVString, buildKVString, pveBoolean } from "./vm-config-parsers";
import type { GuestNetworkInterface } from "../api/vm-queries";

/**
 * An LXC network interface as the Resources form edits it.
 *
 * `extra` and `order` exist so the form can round-trip a NIC it does not fully
 * understand. Proxmox writes keys this form has no field for — `type=veth` on
 * every container, plus `link_down`, `trunks` and friends — and rebuilding
 * from the modelled fields alone would silently drop them on save and leave
 * the panel permanently dirty against its own config.
 */
export interface CTNetEdit {
  name: string;
  bridge: string;
  hwaddr: string;
  ip: string;
  gw: string;
  ip6: string;
  gw6: string;
  firewall: boolean;
  /**
   * firewall= as stored. A boolean (pve-container's net format), which
   * Proxmox reads as 1, on, yes or true, and kept in its spelling while its
   * value is unchanged.
   */
  firewallStored?: string | undefined;
  rate: string;
  mtu: string;
  tag: string;
  /** Keys Proxmox reported that this form does not model, kept verbatim. */
  extra: Map<string, string>;
  /** Original key order, so an untouched NIC rebuilds byte-identically. */
  order: string[];
}

/** Keys the form owns; everything else in a NIC string lands in `extra`. */
const MODELLED_KEYS = new Set([
  "name",
  "bridge",
  "hwaddr",
  "ip",
  "gw",
  "ip6",
  "gw6",
  "firewall",
  "rate",
  "mtu",
  "tag",
]);

/** A blank NIC, for the "Add Network Interface" path. */
export function emptyCTNet(overrides: Partial<CTNetEdit> = {}): CTNetEdit {
  return {
    name: "",
    bridge: "",
    hwaddr: "",
    ip: "",
    gw: "",
    ip6: "",
    gw6: "",
    firewall: false,
    rate: "",
    mtu: "",
    tag: "",
    extra: new Map(),
    order: [],
    ...overrides,
  };
}

export function parseCTNet(raw: string): CTNetEdit {
  const result = emptyCTNet();
  if (!raw) return result;

  const kv = parseKVString(raw);
  result.name = kv.get("name") ?? "";
  result.bridge = kv.get("bridge") ?? "";
  result.hwaddr = kv.get("hwaddr") ?? "";
  result.ip = kv.get("ip") ?? "";
  result.gw = kv.get("gw") ?? "";
  result.ip6 = kv.get("ip6") ?? "";
  result.gw6 = kv.get("gw6") ?? "";
  result.firewallStored = kv.get("firewall");
  result.firewall = pveBoolean(result.firewallStored ?? "");
  result.rate = kv.get("rate") ?? "";
  result.mtu = kv.get("mtu") ?? "";
  result.tag = kv.get("tag") ?? "";

  result.order = [...kv.keys()];
  for (const [key, value] of kv) {
    if (!MODELLED_KEYS.has(key)) result.extra.set(key, value);
  }
  return result;
}

export function buildCTNet(n: CTNetEdit): string {
  const wasPresent = new Set(n.order);

  // Current values for the modelled keys. A key left empty is omitted, which
  // is how the form expresses "cleared" — except a boolean that Proxmox spelled
  // out as firewall=0, which is re-emitted so an untouched NIC stays identical.
  const modelled = new Map<string, string>();
  if (n.name) modelled.set("name", n.name);
  if (n.bridge) modelled.set("bridge", n.bridge);
  if (n.hwaddr) modelled.set("hwaddr", n.hwaddr);
  if (n.ip) modelled.set("ip", n.ip);
  if (n.gw) modelled.set("gw", n.gw);
  if (n.ip6) modelled.set("ip6", n.ip6);
  if (n.gw6) modelled.set("gw6", n.gw6);
  const stored = n.firewallStored;
  if (stored !== undefined && pveBoolean(stored) === n.firewall)
    modelled.set("firewall", stored);
  else if (n.firewall) modelled.set("firewall", "1");
  else if (wasPresent.has("firewall")) modelled.set("firewall", "0");
  if (n.rate) modelled.set("rate", n.rate);
  if (n.mtu) modelled.set("mtu", n.mtu);
  if (n.tag) modelled.set("tag", n.tag);

  const out = new Map<string, string>();
  // Original keys first, in their original positions.
  for (const key of n.order) {
    const current = modelled.get(key);
    if (current !== undefined) out.set(key, current);
    else if (n.extra.has(key)) out.set(key, n.extra.get(key) ?? "");
    // A modelled key the user cleared is intentionally dropped.
  }
  // Then anything newly set, and any extras that arrived without an order.
  for (const [key, value] of modelled) if (!out.has(key)) out.set(key, value);
  for (const [key, value] of n.extra) if (!out.has(key)) out.set(key, value);

  return buildKVString(out);
}

/** One live address of a NIC, "192.0.2.10/24", and whether it is not the configured one. */
export interface LiveAddress {
  cidr: string;
  dynamic: boolean;
}

/**
 * The addresses a running container's NIC has, as Proxmox's Network tab
 * finds them (lxc/Network.js): on the interface with the NIC's MAC. One that
 * is not the configured ip or ip6 is dynamic: from DHCP or SLAAC, or set
 * inside the container. undefined when no interface has the NIC's MAC.
 */
export function liveAddresses(
  nic: CTNetEdit,
  interfaces: readonly GuestNetworkInterface[] | undefined,
): LiveAddress[] | undefined {
  const mac = nic.hwaddr.toLowerCase();
  const iface =
    mac === ""
      ? undefined
      : interfaces?.find((i) => i["hardware-address"].toLowerCase() === mac);
  if (iface === undefined) return undefined;
  return (iface["ip-addresses"] ?? []).map((address) => {
    const cidr = `${address["ip-address"]}/${String(address.prefix)}`;
    const configured = address["ip-address-type"] === "ipv6" ? nic.ip6 : nic.ip;
    return { cidr, dynamic: cidr !== configured };
  });
}
