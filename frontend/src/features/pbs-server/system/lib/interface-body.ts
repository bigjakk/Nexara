import type { PBSInterface, PBSInterfaceBody } from "../api/system-queries";
import {
  supportsBondPrimary,
  supportsHashPolicy,
} from "@/features/networks/components/interface-fields";

/** What the dialog holds for an interface: every field as text. */
export interface InterfaceDraft {
  name: string;
  type: string;
  autostart: boolean;
  method: string;
  method6: string;
  cidr: string;
  gateway: string;
  cidr6: string;
  gateway6: string;
  mtu: string;
  comments: string;
  bridgePorts: string;
  vlanAware: boolean;
  slaves: string;
  bondMode: string;
  hashPolicy: string;
  primary: string;
  vlanDevice: string;
  vlanId: string;
}

/** A list as typed: names split on spaces and commas. */
export function splitList(text: string): string[] {
  return text.split(/[\s,]+/).filter((s) => s !== "");
}

export function draftOf(
  iface: PBSInterface | null,
  type: string,
): InterfaceDraft {
  return {
    name: iface?.name ?? "",
    type: iface?.type ?? type,
    autostart: iface?.autostart ?? true,
    method:
      iface?.method === "dhcp" || iface?.method === "auto" ? iface.method : "",
    method6:
      iface?.method6 === "dhcp" || iface?.method6 === "auto"
        ? iface.method6
        : "",
    cidr: iface?.cidr ?? "",
    gateway: iface?.gateway ?? "",
    cidr6: iface?.cidr6 ?? "",
    gateway6: iface?.gateway6 ?? "",
    mtu: iface?.mtu === undefined ? "" : String(iface.mtu),
    comments: iface?.comments ?? "",
    bridgePorts: (iface?.bridge_ports ?? []).join(" "),
    vlanAware: iface?.bridge_vlan_aware ?? false,
    slaves: (iface?.slaves ?? []).join(" "),
    bondMode: iface?.bond_mode ?? "balance-rr",
    hashPolicy: iface?.bond_xmit_hash_policy ?? "",
    primary: iface?.["bond-primary"] ?? "",
    vlanDevice: iface?.["vlan-raw-device"] ?? "",
    vlanId: iface?.["vlan-id"] === undefined ? "" : String(iface["vlan-id"]),
  };
}

/** Whether a CIDR is typed beside a method that takes its address from elsewhere. */
export function cidrWithDynamicMethod(d: InterfaceDraft): boolean {
  return (
    (d.cidr !== "" && d.method !== "") || (d.cidr6 !== "" && d.method6 !== "")
  );
}

type TextKey =
  | "cidr"
  | "cidr6"
  | "gateway"
  | "gateway6"
  | "comments"
  | "bond-primary"
  | "bond_xmit_hash_policy"
  | "vlan-raw-device";

/**
 * The body of a create (was null) or a change: only what differs from what was
 * read, an emptied option as a clear. A bond's mode goes with any bond option,
 * as PBS's own form sends it, so a change never leaves PBS without it.
 */
export function interfaceBody(
  now: InterfaceDraft,
  was: InterfaceDraft | null,
): PBSInterfaceBody {
  const base = was ?? draftOf(null, now.type);
  const create = was === null;
  const body: PBSInterfaceBody = {};
  const clear: string[] = [];
  const text = (key: TextKey, value: string, before: string) => {
    if (value === before) return;
    if (value === "") {
      if (!create) clear.push(key);
    } else body[key] = value;
  };
  text("cidr", now.cidr.trim(), base.cidr);
  text("gateway", now.gateway.trim(), base.gateway);
  text("cidr6", now.cidr6.trim(), base.cidr6);
  text("gateway6", now.gateway6.trim(), base.gateway6);
  text("comments", now.comments, base.comments);
  if (now.method !== base.method) {
    if (now.method === "") clear.push("method");
    else body.method = now.method;
  }
  if (now.method6 !== base.method6) {
    if (now.method6 === "") clear.push("method6");
    else body.method6 = now.method6;
  }
  if (now.mtu !== base.mtu) {
    if (now.mtu === "") clear.push("mtu");
    else body.mtu = Number(now.mtu);
  }
  if (create || now.autostart !== base.autostart)
    body.autostart = now.autostart;
  if (now.type === "bridge") {
    if (now.bridgePorts !== base.bridgePorts)
      body.bridge_ports = splitList(now.bridgePorts);
    if (create ? now.vlanAware : now.vlanAware !== base.vlanAware)
      body.bridge_vlan_aware = now.vlanAware;
  }
  if (now.type === "bond") {
    if (now.slaves !== base.slaves) body.slaves = splitList(now.slaves);
    const hash = supportsHashPolicy(now.bondMode) ? now.hashPolicy : "";
    const primary = supportsBondPrimary(now.bondMode) ? now.primary : "";
    text(
      "bond_xmit_hash_policy",
      hash,
      supportsHashPolicy(base.bondMode) ? base.hashPolicy : "",
    );
    text(
      "bond-primary",
      primary,
      supportsBondPrimary(base.bondMode) ? base.primary : "",
    );
    const touched =
      create ||
      now.bondMode !== base.bondMode ||
      now.slaves !== base.slaves ||
      body.bond_xmit_hash_policy !== undefined ||
      body["bond-primary"] !== undefined ||
      clear.includes("bond_xmit_hash_policy") ||
      clear.includes("bond-primary");
    if (touched) body.bond_mode = now.bondMode;
  }
  if (now.type === "vlan") {
    text("vlan-raw-device", now.vlanDevice.trim(), base.vlanDevice);
    if (now.vlanId !== base.vlanId && now.vlanId !== "")
      body["vlan-id"] = Number(now.vlanId);
  }
  if (clear.length > 0) body.delete = clear;
  return body;
}
