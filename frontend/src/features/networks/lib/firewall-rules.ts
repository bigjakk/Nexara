import {
  isPVEAtLeast,
  isPVEVersionKnown,
  PVE_FEATURES,
} from "@/lib/pve-version";
import type {
  FirewallRef,
  FirewallRule,
  FirewallRuleRequest,
} from "../types/network";

/**
 * Firewall rules as Proxmox's rule editor builds them (pve-manager
 * www/manager6/grid/FirewallRules.js): the fields each rule set offers, their
 * defaults and the values Proxmox's pickers list.
 */

/** The six rule sets: a cluster's, a node's, a security group's, a guest's
 *  (a VM's or a container's) and an SDN VNet's. */
export type RuleSet = "cluster" | "node" | "group" | "vm" | "ct" | "vnet";

export interface RuleLevel {
  /** The directions a rule of this set may take; the first is the default. */
  directions: readonly string[];
  /** Whether a rule may name an interface (allow_iface). */
  iface: boolean;
  /** Whether a security group may be inserted (allow_groups). */
  groups: boolean;
}

/** ALLOWED_DIRECTIONS and the allow_iface/allow_groups of dc, node, group and
 *  qemu/lxc Config.js and SecurityGroups.js. */
export const RULE_LEVELS: Record<RuleSet, RuleLevel> = {
  cluster: { directions: ["in", "out", "forward"], iface: true, groups: true },
  node: { directions: ["in", "out", "forward"], iface: true, groups: true },
  group: { directions: ["in", "out", "forward"], iface: false, groups: false },
  vm: { directions: ["in", "out"], iface: true, groups: true },
  ct: { directions: ["in", "out"], iface: true, groups: true },
  // FirewallRules.js: firewall_type vnet allows forward only, no interface.
  vnet: { directions: ["forward"], iface: false, groups: true },
};

/** ALLOWED_ACTIONS: a forward rule cannot REJECT. */
export function actionsFor(direction: string): readonly string[] {
  return direction === "forward"
    ? ["ACCEPT", "DROP"]
    : ["ACCEPT", "REJECT", "DROP"];
}

/**
 * The directions the editor offers: forward only where the cluster's release
 * has it (8.3), where the rule already is one, or while the release is unknown.
 */
export function directionsOffered(
  ruleSet: RuleSet,
  clusterPveVersion: string,
  current?: string,
): string[] {
  const forward =
    current === "forward" ||
    !isPVEVersionKnown(clusterPveVersion) ||
    isPVEAtLeast(clusterPveVersion, PVE_FEATURES.FIREWALL_FORWARD);
  return RULE_LEVELS[ruleSet].directions.filter(
    (d) => d !== "forward" || forward,
  );
}

/** pveFirewallLogLevels, nolog the default. */
export const LOG_LEVELS = [
  "nolog",
  "emerg",
  "alert",
  "crit",
  "err",
  "warning",
  "notice",
  "info",
  "debug",
] as const;

export interface ICMPType {
  type: string;
  name: string;
}

/** ICMP_TYPE_NAMES_STORE. */
export const ICMP_TYPES: readonly ICMPType[] = [
  { type: "any", name: "any" },
  { type: "0", name: "echo-reply" },
  { type: "3", name: "destination-unreachable" },
  { type: "3/0", name: "network-unreachable" },
  { type: "3/1", name: "host-unreachable" },
  { type: "3/2", name: "protocol-unreachable" },
  { type: "3/3", name: "port-unreachable" },
  { type: "3/4", name: "fragmentation-needed" },
  { type: "3/5", name: "source-route-failed" },
  { type: "3/6", name: "network-unknown" },
  { type: "3/7", name: "host-unknown" },
  { type: "3/9", name: "network-prohibited" },
  { type: "3/10", name: "host-prohibited" },
  { type: "3/11", name: "TOS-network-unreachable" },
  { type: "3/12", name: "TOS-host-unreachable" },
  { type: "3/13", name: "communication-prohibited" },
  { type: "3/14", name: "host-precedence-violation" },
  { type: "3/15", name: "precedence-cutoff" },
  { type: "4", name: "source-quench" },
  { type: "5", name: "redirect" },
  { type: "5/0", name: "network-redirect" },
  { type: "5/1", name: "host-redirect" },
  { type: "5/2", name: "TOS-network-redirect" },
  { type: "5/3", name: "TOS-host-redirect" },
  { type: "8", name: "echo-request" },
  { type: "9", name: "router-advertisement" },
  { type: "10", name: "router-solicitation" },
  { type: "11", name: "time-exceeded" },
  { type: "11/0", name: "ttl-zero-during-transit" },
  { type: "11/1", name: "ttl-zero-during-reassembly" },
  { type: "12", name: "parameter-problem" },
  { type: "12/0", name: "ip-header-bad" },
  { type: "12/1", name: "required-option-missing" },
  { type: "13", name: "timestamp-request" },
  { type: "14", name: "timestamp-reply" },
  { type: "17", name: "address-mask-request" },
  { type: "18", name: "address-mask-reply" },
];

/** ICMPV6_TYPE_NAMES_STORE. */
export const ICMPV6_TYPES: readonly ICMPType[] = [
  { type: "1", name: "destination-unreachable" },
  { type: "1/0", name: "no-route" },
  { type: "1/1", name: "communication-prohibited" },
  { type: "1/2", name: "beyond-scope" },
  { type: "1/3", name: "address-unreachable" },
  { type: "1/4", name: "port-unreachable" },
  { type: "1/5", name: "failed-policy" },
  { type: "1/6", name: "reject-route" },
  { type: "2", name: "packet-too-big" },
  { type: "3", name: "time-exceeded" },
  { type: "3/0", name: "ttl-zero-during-transit" },
  { type: "3/1", name: "ttl-zero-during-reassembly" },
  { type: "4", name: "parameter-problem" },
  { type: "4/0", name: "bad-header" },
  { type: "4/1", name: "unknown-header-type" },
  { type: "4/2", name: "unknown-option" },
  { type: "128", name: "echo-request" },
  { type: "129", name: "echo-reply" },
  { type: "133", name: "router-solicitation" },
  { type: "134", name: "router-advertisement" },
  { type: "135", name: "neighbour-solicitation" },
  { type: "136", name: "neighbour-advertisement" },
  { type: "137", name: "redirect" },
];

/** Whether a protocol takes an ICMP type in place of ports. */
export function isICMPProto(proto: string): boolean {
  return proto === "icmp" || proto === "icmpv6" || proto === "ipv6-icmp";
}

/** The ICMP types Proxmox lists for a protocol: v4 for icmp, else v6. */
export function icmpTypesFor(proto: string): readonly ICMPType[] {
  if (!isICMPProto(proto)) return [];
  return proto === "icmp" ? ICMP_TYPES : ICMPV6_TYPES;
}

export interface IPProtocol {
  p: string;
  n: number;
  d: string;
}

/** pveIPProtocolSelector (form/IPProtocolSelector.js). */
export const IP_PROTOCOLS: readonly IPProtocol[] = [
  { p: "tcp", n: 6, d: "Transmission Control Protocol" },
  { p: "udp", n: 17, d: "User Datagram Protocol" },
  { p: "icmp", n: 1, d: "Internet Control Message Protocol" },
  { p: "igmp", n: 2, d: "Internet Group Management" },
  { p: "ggp", n: 3, d: "gateway-gateway protocol" },
  { p: "ipencap", n: 4, d: "IP encapsulated in IP" },
  { p: "st", n: 5, d: "ST datagram mode" },
  { p: "egp", n: 8, d: "exterior gateway protocol" },
  { p: "igp", n: 9, d: "any private interior gateway (Cisco)" },
  { p: "pup", n: 12, d: "PARC universal packet protocol" },
  { p: "hmp", n: 20, d: "host monitoring protocol" },
  { p: "xns-idp", n: 22, d: "Xerox NS IDP" },
  { p: "rdp", n: 27, d: '"reliable datagram" protocol' },
  { p: "iso-tp4", n: 29, d: "ISO Transport Protocol class 4 [RFC905]" },
  { p: "dccp", n: 33, d: "Datagram Congestion Control Prot. [RFC4340]" },
  { p: "xtp", n: 36, d: "Xpress Transfer Protocol" },
  { p: "ddp", n: 37, d: "Datagram Delivery Protocol" },
  { p: "idpr-cmtp", n: 38, d: "IDPR Control Message Transport" },
  { p: "ipv6", n: 41, d: "Internet Protocol, version 6" },
  { p: "ipv6-route", n: 43, d: "Routing Header for IPv6" },
  { p: "ipv6-frag", n: 44, d: "Fragment Header for IPv6" },
  { p: "idrp", n: 45, d: "Inter-Domain Routing Protocol" },
  { p: "rsvp", n: 46, d: "Reservation Protocol" },
  { p: "gre", n: 47, d: "General Routing Encapsulation" },
  { p: "esp", n: 50, d: "Encap Security Payload [RFC2406]" },
  { p: "ah", n: 51, d: "Authentication Header [RFC2402]" },
  { p: "skip", n: 57, d: "SKIP" },
  { p: "ipv6-icmp", n: 58, d: "ICMP for IPv6" },
  { p: "ipv6-nonxt", n: 59, d: "No Next Header for IPv6" },
  { p: "ipv6-opts", n: 60, d: "Destination Options for IPv6" },
  { p: "vmtp", n: 81, d: "Versatile Message Transport" },
  { p: "eigrp", n: 88, d: "Enhanced Interior Routing Protocol (Cisco)" },
  { p: "ospf", n: 89, d: "Open Shortest Path First IGP" },
  { p: "ax.25", n: 93, d: "AX.25 frames" },
  { p: "ipip", n: 94, d: "IP-within-IP Encapsulation Protocol" },
  { p: "etherip", n: 97, d: "Ethernet-within-IP Encapsulation [RFC3378]" },
  { p: "encap", n: 98, d: "Yet Another IP encapsulation [RFC1241]" },
  { p: "pim", n: 103, d: "Protocol Independent Multicast" },
  { p: "ipcomp", n: 108, d: "IP Payload Compression Protocol" },
  { p: "vrrp", n: 112, d: "Virtual Router Redundancy Protocol [RFC5798]" },
  { p: "l2tp", n: 115, d: "Layer Two Tunneling Protocol [RFC2661]" },
  { p: "isis", n: 124, d: "IS-IS over IPv4" },
  { p: "sctp", n: 132, d: "Stream Control Transmission Protocol" },
  { p: "fc", n: 133, d: "Fibre Channel" },
  { p: "mobility-header", n: 135, d: "Mobility Support for IPv6 [RFC3775]" },
  { p: "udplite", n: 136, d: "UDP-Lite [RFC3828]" },
  { p: "mpls-in-ip", n: 137, d: "MPLS-in-IP [RFC4023]" },
  { p: "hip", n: 139, d: "Host Identity Protocol" },
  { p: "shim6", n: 140, d: "Shim6 Protocol [RFC5533]" },
  { p: "wesp", n: 141, d: "Wrapped Encapsulating Security Payload" },
  { p: "rohc", n: 142, d: "Robust Header Compression" },
];

/** What the editor holds. A security group rule (type group) names its group
 *  in action and uses only iface, enable and comment. */
export interface RuleForm {
  type: string;
  action: string;
  iface: string;
  source: string;
  dest: string;
  enable: boolean;
  macro: string;
  proto: string;
  sport: string;
  dport: string;
  icmpType: string;
  log: string;
  comment: string;
}

/** A new rule: the level's first direction, ACCEPT, nolog, and Enable
 *  unticked as in Proxmox. `group` makes it a security group insert. */
export function newRuleForm(ruleSet: RuleSet, group = false): RuleForm {
  return {
    type: group ? "group" : (RULE_LEVELS[ruleSet].directions[0] ?? "in"),
    action: group ? "" : "ACCEPT",
    iface: "",
    source: "",
    dest: "",
    enable: false,
    macro: "",
    proto: "",
    sport: "",
    dport: "",
    icmpType: "",
    log: "nolog",
    comment: "",
  };
}

/** The editor filled from a listed rule, for an edit or a copy. */
export function ruleFormFrom(rule: FirewallRule): RuleForm {
  const proto = rule.proto ?? "";
  return {
    type: rule.type,
    action: rule.action,
    iface: rule.iface ?? "",
    source: rule.source ?? "",
    dest: rule.dest ?? "",
    enable: rule.enable > 0,
    macro: rule.macro ?? "",
    proto,
    sport: rule.sport ?? "",
    dport: rule.dport ?? "",
    // An older rule keeps its ICMP type in dport: shown as the ICMP type, an
    // edit keeps it (moved to icmp-type) rather than clearing it with dport.
    icmpType:
      rule["icmp-type"] || (isICMPProto(proto) ? (rule.dport ?? "") : ""),
    log: rule.log ?? "nolog",
    comment: rule.comment ?? "",
  };
}

/** The keys a rule write may carry, in Proxmox's field order. */
type RuleKey = Exclude<keyof FirewallRuleRequest, "enable">;

/**
 * What the form says once Proxmox's field rules apply: a macro clears
 * protocol and ports, an ICMP protocol takes an ICMP type in place of the
 * destination port (and any other protocol none), and a set without
 * interfaces sends none. A group rule carries only its group, interface and
 * comment.
 */
export function effectiveRule(
  form: RuleForm,
  ruleSet: RuleSet,
): Record<RuleKey, string> {
  const level = RULE_LEVELS[ruleSet];
  const iface = level.iface ? form.iface.trim() : "";
  const comment = form.comment;
  if (form.type === "group") {
    return {
      type: "group",
      action: form.action,
      iface,
      comment,
      source: "",
      dest: "",
      macro: "",
      proto: "",
      sport: "",
      dport: "",
      "icmp-type": "",
      log: "",
    };
  }
  const macro = form.macro;
  const proto = macro ? "" : form.proto.trim();
  const icmp = isICMPProto(proto);
  return {
    type: form.type,
    action: form.action,
    iface,
    source: form.source.trim(),
    dest: form.dest.trim(),
    macro,
    proto,
    sport: macro ? "" : form.sport.trim(),
    dport: macro || icmp ? "" : form.dport.trim(),
    "icmp-type": icmp ? form.icmpType.trim() : "",
    log: form.log === "nolog" ? "" : form.log,
    comment,
  };
}

/** The one client check Proxmox's dialog leaves to the server too: a
 *  destination port needs a protocol. */
export function needsProtocol(form: RuleForm, ruleSet: RuleSet): boolean {
  const r = effectiveRule(form, ruleSet);
  return r.dport !== "" && r.proto === "";
}

/** A create's body: every field the form sets, and enable as 0 or 1. */
export function ruleCreateBody(
  form: RuleForm,
  ruleSet: RuleSet,
): FirewallRuleRequest {
  const r = effectiveRule(form, ruleSet);
  const body: FirewallRuleRequest = {
    type: r.type,
    action: r.action,
    enable: form.enable ? 1 : 0,
  };
  for (const [key, value] of Object.entries(r) as [RuleKey, string][]) {
    if (key !== "type" && key !== "action" && value !== "") body[key] = value;
  }
  return body;
}

/** A listed rule's fields as Proxmox stores them, "" for unset or nolog. */
function storedRule(rule: FirewallRule): Record<RuleKey, string> {
  return {
    type: rule.type,
    action: rule.action,
    iface: rule.iface ?? "",
    source: rule.source ?? "",
    dest: rule.dest ?? "",
    macro: rule.macro ?? "",
    proto: rule.proto ?? "",
    sport: rule.sport ?? "",
    dport: rule.dport ?? "",
    "icmp-type": rule["icmp-type"] ?? "",
    log: rule.log === undefined || rule.log === "nolog" ? "" : rule.log,
    comment: rule.comment ?? "",
  };
}

/**
 * An edit's body: what differs from the rule as stored, a cleared field as ""
 * (which the server sends Proxmox as `delete`), and enable as 0 or 1 when it
 * flipped. A stored field the form no longer uses is cleared too, as Proxmox's
 * editor clears it: an older rule's ICMP type kept in dport, say, which
 * Proxmox refuses beside an icmp-type. Empty when nothing changed.
 */
export function ruleEditDiff(
  rule: FirewallRule,
  form: RuleForm,
  ruleSet: RuleSet,
): Partial<FirewallRuleRequest> {
  const was = storedRule(rule);
  const now = effectiveRule(form, ruleSet);
  const diff: Partial<FirewallRuleRequest> = {};
  for (const key of Object.keys(now) as RuleKey[]) {
    if (now[key] !== was[key]) diff[key] = now[key];
  }
  if (form.enable !== rule.enable > 0) diff.enable = form.enable ? 1 : 0;
  return diff;
}

/**
 * An enabled inbound DROP or REJECT that names no address, port, protocol or
 * macro, in a set that reaches the hosts: a node's, or the cluster's, which
 * pve-firewall adds to every node's PVEFW-HOST-IN ahead of the management
 * rules (Firewall.pm). It drops every packet to the host, or to one interface
 * of it (which on a node with one bridge is all of it), that no rule ahead of
 * it accepts.
 */
function blocksAllInbound(ruleSet: RuleSet, form: RuleForm): boolean {
  if ((ruleSet !== "node" && ruleSet !== "cluster") || !form.enable) {
    return false;
  }
  const r = effectiveRule(form, ruleSet);
  const matchesAll = (
    ["source", "dest", "macro", "proto", "sport", "dport", "icmp-type"] as const
  ).every((k) => r[k] === "");
  return (
    r.type === "in" &&
    (r.action === "DROP" || r.action === "REJECT") &&
    matchesAll
  );
}

/** One write to a rule set, for lockOutRisk. Positions are the list's. */
export type RuleWrite =
  | { kind: "create"; rule: RuleForm }
  | { kind: "edit"; pos: number; rule: RuleForm }
  | { kind: "enable"; pos: number; on: boolean }
  | { kind: "move"; pos: number; moveto: number }
  | { kind: "delete"; pos: number };

interface Slot {
  /** Its index before the write; -1 for a new rule. */
  was: number;
  pos: number;
  form: RuleForm;
  /** One of the cluster's rules, behind a node's own. */
  cluster?: boolean;
}

/** The rule lockOutRisk finds: its position, in the cluster's rule set when
 *  cluster is set. */
export interface LockOut {
  pos: number;
  cluster: boolean;
}

/** The list after one write, as Proxmox would hold it: a create goes in at
 *  the top, a move in front of the rule at moveto (Rules.pm update_rule). */
function applyWrite(before: readonly Slot[], write: RuleWrite): Slot[] {
  if (write.kind === "create") {
    return [{ was: -1, pos: -1, form: write.rule }, ...before];
  }
  const at = before.findIndex((s) => s.pos === write.pos);
  const moved = before[at];
  if (moved === undefined) return [...before];
  switch (write.kind) {
    case "edit":
      return before.map((s, i) => (i === at ? { ...s, form: write.rule } : s));
    case "enable":
      return before.map((s, i) =>
        i === at ? { ...s, form: { ...s.form, enable: write.on } } : s,
      );
    case "delete":
      return before.filter((_, i) => i !== at);
    case "move": {
      const out: Slot[] = [];
      before.forEach((s, i) => {
        if (i === at) return;
        if (i === write.moveto) out.push(moved);
        out.push(s);
      });
      if (write.moveto >= before.length) out.push(moved);
      return out;
    }
  }
}

/**
 * Where a write leaves an enabled match-all inbound DROP or REJECT
 * (blocksAllInbound) with fewer rules ahead of it that can let traffic through
 * — enabled `in` ACCEPTs and security group rules — than before: a new one, one
 * moved up, or such a rule ahead of it unticked, moved or deleted. The
 * position it ends at, or null. On a node or the cluster that can cut off
 * access to the hosts, so the write asks first; a DROP ahead of it (a
 * blocklist entry) lets nothing through, and changing it asks nothing. A
 * node's write is also held against clusterRules, which pve-firewall puts
 * behind the node's own in its PVEFW-HOST-IN (Firewall.pm
 * enable_host_firewall): a node's ACCEPT can shield a cluster drop-all.
 */
export function lockOutRisk(
  ruleSet: RuleSet,
  rules: readonly FirewallRule[],
  write: RuleWrite,
  clusterRules: readonly FirewallRule[] = [],
): LockOut | null {
  if (ruleSet !== "node" && ruleSet !== "cluster") return null;
  const slots = (list: readonly FirewallRule[], from: number) =>
    list.map((r, i) => ({ was: from + i, pos: r.pos, form: ruleFormFrom(r) }));
  const own = slots(rules, 0);
  const behind =
    ruleSet === "node"
      ? slots(clusterRules, rules.length).map((s) => ({ ...s, cluster: true }))
      : [];
  const before = [...own, ...behind];
  const after = [...applyWrite(own, write), ...behind];
  const shieldsAhead = (list: readonly Slot[], index: number) =>
    list
      .slice(0, index)
      .filter(
        (s) =>
          s.form.enable &&
          ((s.form.type === "in" && s.form.action === "ACCEPT") ||
            s.form.type === "group"),
      ).length;
  for (const [i, slot] of after.entries()) {
    const set = slot.cluster === true ? "cluster" : ruleSet;
    if (!blocksAllInbound(set, slot.form)) continue;
    const prior = before[slot.was];
    if (
      prior === undefined ||
      !blocksAllInbound(set, prior.form) ||
      shieldsAhead(after, i) < shieldsAhead(before, slot.was)
    ) {
      return slot.cluster === true
        ? { pos: slot.pos, cluster: true }
        : { pos: i, cluster: false };
    }
  }
  return null;
}

/** The networks i18n keys of the lock-out confirm (lockOutRisk) for a set and
 *  the rule it found. */
export function lockOutKeys(
  ruleSet: RuleSet,
  risk?: LockOut,
): {
  title: string;
  description: string;
} {
  return ruleSet === "cluster"
    ? {
        title: "firewallRulesGrid.blockTitleCluster",
        description: "firewallRulesGrid.blockDescriptionCluster",
      }
    : {
        title: "firewallRulesGrid.blockTitleNode",
        description:
          risk?.cluster === true
            ? "firewallRulesGrid.blockDescriptionNodeCluster"
            : "firewallRulesGrid.blockDescriptionNode",
      };
}

/**
 * The `moveto` that moves the rule at pos one place: Proxmox puts the rule in
 * front of the one at moveto (Rules.pm update_rule), so down is pos + 2.
 */
export function moveTarget(pos: number, direction: "up" | "down"): number {
  return direction === "up" ? pos - 1 : pos + 2;
}

/** A ref as a rule names it: `dc/name` for an alias, `+dc/name` for an IP set
 *  (pveIPRefSelector's scopedref), anything else by its bare ref. */
export function scopedRef(ref: FirewallRef): string {
  if (ref.type === "alias") return `${ref.scope}/${ref.name}`;
  if (ref.type === "ipset") return `+${ref.scope}/${ref.name}`;
  return ref.ref;
}
