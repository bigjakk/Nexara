import {
  PVE_NODE_FEATURES,
  isNodePVEAtLeast,
  isPVEVersionKnown,
  nodePVEVersion,
} from "@/lib/pve-version";
import type {
  NetworkInterface,
  NetworkInterfaceOptions,
  SDNZone,
} from "../types/network";

/**
 * Which Proxmox settings apply to which interface type, and the enums they
 * accept. Mirrors PVE's own NetworkEdit dialog — see
 * https://pve.proxmox.com/pve-docs/api-viewer/#/nodes/{node}/network for the
 * parameter list behind it.
 */

/** The types Proxmox's Create menu offers. The API's enum is wider, but the
 *  rest describe interfaces that already exist (a physical NIC, an OVS port
 *  implied by its bridge) rather than ones an operator creates by hand. */
export const CREATABLE_INTERFACE_TYPES = [
  { value: "bridge", label: "Linux bridge", namePrefix: "vmbr" },
  { value: "bond", label: "Linux bond", namePrefix: "bond" },
  { value: "vlan", label: "Linux VLAN", namePrefix: "" },
  { value: "OVSBridge", label: "OVS bridge", namePrefix: "vmbr" },
  { value: "OVSBond", label: "OVS bond", namePrefix: "bond" },
  { value: "OVSIntPort", label: "OVS IntPort", namePrefix: "" },
] as const;

const TYPE_LABELS: Record<string, string> = {
  ...Object.fromEntries(
    CREATABLE_INTERFACE_TYPES.map((t) => [t.value, t.label]),
  ),
  eth: "Network device",
  alias: "Alias",
  OVSPort: "OVS port",
  vnet: "VNet",
  fabric: "Fabric",
  unknown: "Unknown",
};

export function interfaceTypeLabel(type: string): string {
  return TYPE_LABELS[type] ?? type;
}

/** Kernel bonding modes, as offered for a Linux bond. */
export const LINUX_BOND_MODES = [
  "balance-rr",
  "active-backup",
  "balance-xor",
  "broadcast",
  "802.3ad",
  "balance-tlb",
  "balance-alb",
] as const;

/** Open vSwitch has its own, disjoint set. */
export const OVS_BOND_MODES = [
  "active-backup",
  "balance-slb",
  "lacp-balance-slb",
  "lacp-balance-tcp",
] as const;

export const BOND_HASH_POLICIES = ["layer2", "layer2+3", "layer3+4"] as const;

/** The modes valid for a type, and the one Proxmox preselects on create. The
 *  two sets are disjoint, so switching type must reset the field. */
export function bondModesFor(type: string): readonly string[] {
  return type === "OVSBond" ? OVS_BOND_MODES : LINUX_BOND_MODES;
}

export function defaultBondMode(type: string): string {
  return type === "OVSBond" ? "active-backup" : "balance-rr";
}

/** Hash policy only means anything for the two modes that hash. */
export function supportsHashPolicy(bondMode: string | undefined): boolean {
  return bondMode === "balance-xor" || bondMode === "802.3ad";
}

/** A primary slave only means anything when one slave is active at a time. */
export function supportsBondPrimary(bondMode: string | undefined): boolean {
  return bondMode === "active-backup";
}

export interface FieldSet {
  /** IPv4/IPv6 address, gateway and comment fields. */
  ip: boolean;
  autostart: boolean;
  bridgePorts: boolean;
  vlanAware: boolean;
  ovsBridge: boolean;
  ovsPorts: boolean;
  ovsBonds: boolean;
  ovsOptions: boolean;
  ovsTag: boolean;
  slaves: boolean;
  bondMode: boolean;
  vlanRawDevice: boolean;
  vlanId: boolean;
  /** VRF and IPv4 forwarding, on a node that has them (nodeOffersVRF). */
  vrf: boolean;
  ipForward: boolean;
}

/** The fields Proxmox shows for a given interface type; VRF and IPv4
 *  forwarding only when the node takes them (`vrfOffered`, nodeOffersVRF). */
export function fieldsForType(type: string, vrfOffered = false): FieldSet {
  const isOVSAttached =
    type === "OVSBond" || type === "OVSIntPort" || type === "OVSPort";
  // OVS ports and bonds cannot be VRF members (widget-toolkit NetworkEdit.js).
  const vrfMember = vrfOffered && type !== "OVSPort" && type !== "OVSBond";
  return {
    vrf: vrfMember,
    ipForward: vrfMember,
    // An OVS bond is addressed through its bridge, never directly.
    ip: type !== "OVSBond",
    autostart: !isOVSAttached,
    bridgePorts: type === "bridge",
    vlanAware: type === "bridge",
    ovsBridge: isOVSAttached,
    ovsPorts: type === "OVSBridge",
    ovsBonds: type === "OVSBond",
    ovsOptions: isOVSAttached || type === "OVSBridge",
    ovsTag: isOVSAttached,
    slaves: type === "bond",
    bondMode: type === "bond" || type === "OVSBond",
    vlanRawDevice: type === "vlan",
    vlanId: type === "vlan",
  };
}

/**
 * Every option the form renders a control for, paired with the fieldsForType
 * flag that governs it. Used to decide what to clear when editing.
 *
 * Only settings with a control belong here. `address`, `netmask`, `address6`
 * and `netmask6` deliberately do NOT: the form edits the CIDR forms instead, so
 * they would be absent from every submission and land in `delete` on every
 * single edit — Proxmox derives them back from cidr, but only because it
 * expands cidr before applying `delete`.
 */
const OPTION_FIELD_GUARDS: {
  key: keyof NetworkInterfaceOptions;
  guard: keyof FieldSet | null;
  /** 0 is a value, not a blank: ip-forward 0 is forwarding off. */
  zeroIsValue?: boolean;
}[] = [
  { key: "cidr", guard: "ip" },
  { key: "gateway", guard: "ip" },
  { key: "cidr6", guard: "ip" },
  { key: "gateway6", guard: "ip" },
  { key: "comments", guard: null },
  { key: "mtu", guard: null },
  { key: "bridge_ports", guard: "bridgePorts" },
  { key: "bridge_vids", guard: "vlanAware" },
  { key: "bridge_vlan_aware", guard: "vlanAware" },
  { key: "slaves", guard: "slaves" },
  { key: "bond_mode", guard: "bondMode" },
  { key: "bond_xmit_hash_policy", guard: "bondMode" },
  { key: "bond-primary", guard: "bondMode" },
  { key: "ovs_bridge", guard: "ovsBridge" },
  { key: "ovs_ports", guard: "ovsPorts" },
  { key: "ovs_bonds", guard: "ovsBonds" },
  { key: "ovs_options", guard: "ovsOptions" },
  { key: "ovs_tag", guard: "ovsTag" },
  { key: "vlan-id", guard: "vlanId" },
  { key: "vlan-raw-device", guard: "vlanRawDevice" },
  { key: "vrf", guard: "vrf" },
  { key: "ip-forward", guard: "ipForward", zeroIsValue: true },
];

function isBlank(value: unknown, zeroIsValue = false): boolean {
  return value === undefined || value === "" || (!zeroIsValue && value === 0);
}

/**
 * Names the settings that need Proxmox's `delete` parameter: ones the existing
 * interface carries a value for and the submitted form does not. An empty form
 * field is not enough — Proxmox ignores an empty value, so a cleared gateway
 * silently stays put unless it is named here.
 *
 * Fields that don't apply to the type are skipped: switching a bond's mode
 * shouldn't try to clear bridge settings it never had a form control for.
 * Likewise VRF and forwarding unless `vrfOffered`: hidden, they are kept.
 */
export function clearedSettings(
  existing: NetworkInterface,
  submitted: NetworkInterfaceOptions,
  type: string,
  vrfOffered = false,
): string[] {
  const fields = fieldsForType(type, vrfOffered);
  const cleared: string[] = [];
  for (const { key, guard, zeroIsValue } of OPTION_FIELD_GUARDS) {
    if (guard !== null && !fields[guard]) continue;
    if (
      !isBlank(existing[key], zeroIsValue) &&
      isBlank(submitted[key], zeroIsValue)
    ) {
      cleared.push(key);
    }
  }
  return cleared;
}

/** Whether a node takes vrf and ip-forward: pve-manager 9.2.34. A node whose
 *  version is not known is offered both, and judges for itself. */
export function nodeOffersVRF(nodeVersion: string): boolean {
  return (
    !isPVEVersionKnown(nodePVEVersion(nodeVersion)) ||
    isNodePVEAtLeast(nodeVersion, PVE_NODE_FEATURES.NETWORK_VRF)
  );
}

/** Proxmox's VRF name: 1 to 15 characters (PVE/API2/Network.pm $confdesc). */
export const VRF_MAX_LENGTH = 15;
const VRF_PATTERN = /^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$/;

export function isValidVRF(vrf: string): boolean {
  return vrf.length <= VRF_MAX_LENGTH && VRF_PATTERN.test(vrf);
}

/**
 * The VRFs Proxmox's picker offers (form/SDNZoneSelector.js, vrfOnly): the
 * applied simple zones with a dedicated VRF, the ones on this node (a zone
 * naming no nodes is on all of them), as the `vrf_<zone>` interface each makes,
 * in zone order.
 */
export function vrfChoices(zones: SDNZone[], nodeName: string): string[] {
  return zones
    .filter(
      (z) =>
        z.type === "simple" &&
        z["dedicated-vrf"] === 1 &&
        (!z.nodes || z.nodes.split(",").includes(nodeName)),
    )
    .map((z) => z.zone)
    .sort()
    .map((zone) => `vrf_${zone}`);
}

/** IPv4 forwarding as the dialog offers it: Default leaves the key out. */
export type ForwardChoice = "default" | "1" | "0";

export function forwardChoiceOf(ipForward: number | undefined): ForwardChoice {
  if (ipForward === undefined) return "default";
  return ipForward === 0 ? "0" : "1";
}

export interface ForwardSuggestion {
  forward: ForwardChoice;
  /** Forwarding is Enabled because a VRF was picked, not by a choice. */
  suggested: boolean;
}

/**
 * Proxmox's suggestion as the VRF changes (widget-toolkit NetworkEdit.js
 * watchVrf): a VRF picked while forwarding is at Default turns it on, as an
 * uplink in a VRF needs; undoing the VRF withdraws it; and forwarding the
 * operator chose (`chosen`) is never changed.
 */
export function forwardAfterVRFChange(
  current: ForwardSuggestion,
  chosen: boolean,
  vrf: string,
  openedVRF: string,
): ForwardSuggestion {
  if (chosen) return current;
  const hasVRF = vrf !== "";
  const changed = vrf !== openedVRF;
  if (hasVRF && changed && current.forward === "default") {
    return { forward: "1", suggested: true };
  }
  if (current.suggested && (!hasVRF || !changed)) {
    return { forward: "default", suggested: false };
  }
  return current;
}

/** The member interfaces of a bridge or bond, whichever key holds them. */
export function interfacePorts(iface: NetworkInterface): string {
  const ports = [
    iface.bridge_ports,
    iface.ovs_ports,
    iface.slaves,
    iface.ovs_bonds,
  ].find((v) => v !== undefined && v !== "");
  return ports ?? "--";
}

/** IPv4 and IPv6 addresses on one line, as the Proxmox grid shows them. */
export function interfaceAddresses(iface: NetworkInterface): string {
  const parts = [
    iface.cidr ?? iface.address,
    iface.cidr6 ?? iface.address6,
  ].filter((v): v is string => v !== undefined && v !== "");
  return parts.length > 0 ? parts.join(", ") : "--";
}

export function interfaceGateways(iface: NetworkInterface): string {
  const parts = [iface.gateway, iface.gateway6].filter(
    (v): v is string => v !== undefined && v !== "",
  );
  return parts.length > 0 ? parts.join(", ") : "--";
}
