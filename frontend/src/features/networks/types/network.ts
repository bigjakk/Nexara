/** Settings an interface is created or updated with. Field names mirror the
 *  Proxmox API parameters exactly. */
export interface NetworkInterfaceOptions {
  address?: string;
  netmask?: string;
  gateway?: string;
  cidr?: string;
  address6?: string;
  netmask6?: string;
  gateway6?: string;
  cidr6?: string;
  autostart?: number;
  comments?: string;
  comments6?: string;
  mtu?: number;
  bridge_ports?: string;
  bridge_vlan_aware?: number;
  bridge_vids?: string;
  slaves?: string;
  bond_mode?: string;
  bond_xmit_hash_policy?: string;
  "bond-primary"?: string;
  ovs_bridge?: string;
  ovs_ports?: string;
  ovs_bonds?: string;
  ovs_options?: string;
  ovs_tag?: number;
  "vlan-id"?: number;
  "vlan-raw-device"?: string;
  /** The VRF master (pve-manager 9.2.34 on the node). */
  vrf?: string;
  /** IPv4 forwarding, 1 or 0; absent, the interface follows its defaults. */
  "ip-forward"?: number;
}

/** An interface as Proxmox reads it back: its settings, and what only a read
 *  carries. */
export interface NetworkInterface extends NetworkInterfaceOptions {
  iface: string;
  type: string;
  active: number;
  autostart: number;
  /** Set by Proxmox from the addresses a write sends; no write takes them. */
  method?: string;
  method6?: string;
  /** Kept from the file: Proxmox's create and update take neither, and
   *  `delete` resets them. */
  bridge_stp?: string;
  bridge_fd?: string;
  /** Other names the kernel knows the interface by (Proxmox 9.3 and later), sorted; absent when none. */
  altnames?: string[];
}

/** One interface's own read (GET …/networks/:node/:iface), which an edit
 *  opens from. */
export interface NetworkInterfaceConfig extends NetworkInterface {
  /** 1 on an SDN fabric's interface: a VRF it has can be removed, none set. */
  "vrf-readonly"?: number;
}

export interface NodeInterfaces {
  node: string;
  interfaces: NetworkInterface[];
}

export interface CreateNetworkInterfaceRequest extends NetworkInterfaceOptions {
  iface: string;
  type: string;
}

export interface UpdateNetworkInterfaceRequest extends NetworkInterfaceOptions {
  type: string;
  /** Settings to unset. Proxmox ignores an empty value, so clearing a field
   *  means naming it here. */
  delete?: string[];
}

export interface FirewallRule {
  pos: number;
  type: string;
  action: string;
  source?: string;
  dest?: string;
  sport?: string;
  dport?: string;
  proto?: string;
  enable: number;
  comment?: string;
  macro?: string;
  log?: string;
  iface?: string;
  "icmp-type"?: string;
  /** 4 or 6, derived by Proxmox from the addresses. */
  ipversion?: number;
  /** Each field Proxmox could not parse, with its message. Proxmox skips
   *  such a rule whatever its enable says. */
  errors?: Record<string, string>;
  /** Digest of the WHOLE list this rule was read from — the same on every
   *  rule of one listing. Sent back with an update or delete of the rule so
   *  Proxmox refuses it if the list changed since (firewall-rule-digest.ts). */
  digest: string;
}

export interface FirewallRuleRequest {
  type: string;
  action: string;
  source?: string;
  dest?: string;
  sport?: string;
  dport?: string;
  proto?: string;
  enable: number;
  comment?: string;
  macro?: string;
  log?: string;
  iface?: string;
  "icmp-type"?: string;
}

/** An alias or IP set a rule may name (GET …/firewall/refs). */
export interface FirewallRef {
  /** alias or ipset. */
  type: string;
  name: string;
  ref: string;
  /** dc, guest or sdn. */
  scope: string;
  comment?: string;
}

/** A rule macro (GET …/firewall/macros). */
export interface FirewallMacro {
  macro: string;
  descr: string;
}

/** The cluster firewall's options as Proxmox holds them; an option left out
 *  is at its default. */
export interface FirewallOptions {
  /** On at 1 or more: above 1 it is the anti-lockout timestamp. */
  enable?: number;
  ebtables?: boolean;
  policy_in?: string;
  policy_out?: string;
  /** Proxmox VE 8.3 and later. */
  policy_forward?: string;
  /** pve-fw-log-ratelimit (lib/firewall-options.ts). */
  log_ratelimit?: string;
  digest?: string;
}

/** A change of some of them (the flags as 0 or 1, delete resetting what it
 *  names), with the digest read. */
export type FirewallOptionsUpdate = Partial<
  Record<"enable" | "ebtables", number> &
    Record<
      "policy_in" | "policy_out" | "policy_forward" | "log_ratelimit",
      string
    > & {
      delete: string[];
    }
> & { digest: string };

export interface SDNZone {
  zone: string;
  type: string;
  nodes?: string;
  ipam?: string;
  dns?: string;
  reversedns?: string;
  dnszone?: string;
  bridge?: string;
  tag?: number;
  "vlan-protocol"?: string;
  peers?: string;
  mtu?: number;
  controller?: string;
  "vrf-vxlan"?: number;
  exitnodes?: string;
  mac?: string;
  "advertise-subnets"?: number;
  "disable-arp-nd-suppression"?: number;
  "bridge-disable-mac-learning"?: number;
  /** A simple zone's DHCP backend: dnsmasq. */
  dhcp?: string;
  "exitnodes-primary"?: string;
  "exitnodes-local-routing"?: number;
  "rt-import"?: string;
  "secondary-controllers"?: string[];
  fabric?: string;
  "vxlan-port"?: number;
  /** A simple zone's dedicated VRF, its static routes (property strings) and
   *  the conntrack zone Proxmox assigns that VRF, which is never written. */
  "dedicated-vrf"?: number;
  route?: string[];
  "ct-zone"?: number;
  /** zones.cfg's digest, which an edit sends back (the single read and the list). */
  digest?: string;
  /** The pending view's (the SDN grids): each change not yet applied,
   *  "deleted" for a removed key, and new, changed or deleted. */
  pending?: Record<string, unknown>;
  state?: string;
}

export interface SDNVNet {
  vnet: string;
  zone: string;
  tag?: number;
  alias?: string;
  vlanaware?: number;
  isolate?: number;
  /** vnets.cfg's digest. */
  digest?: string;
  /** The pending view's (the SDN grids): each change not yet applied,
   *  "deleted" for a removed key, and new, changed or deleted. */
  pending?: Record<string, unknown>;
  state?: string;
}

/** One DHCP range as Proxmox reads it back. */
export interface SDNSubnetRange {
  "start-address": string;
  "end-address": string;
}

export interface SDNSubnet {
  subnet: string;
  type?: string;
  gateway?: string;
  snat?: number;
  vnet?: string;
  "dhcp-range"?: SDNSubnetRange[];
  "dhcp-dns-server"?: string;
  dnszoneprefix?: string;
  /** The subnet as created, which Proxmox derives from its id. */
  cidr?: string;
  zone?: string;
  network?: string;
  mask?: string;
  /** subnets.cfg's digest. */
  digest?: string;
  /** The pending view's (the SDN grids): each change not yet applied,
   *  "deleted" for a removed key, and new, changed or deleted. */
  pending?: Record<string, unknown>;
  state?: string;
}

export interface SDNController {
  controller: string;
  type: string;
  nodes?: string;
  asn?: number;
  peers?: string;
  "isis-domain"?: string;
  "isis-ifaces"?: string;
  "isis-net"?: string;
  "bgp-multipath-as-path-relax"?: number;
  "ebgp-multihop"?: number;
  loopback?: string;
  node?: string;
  ebgp?: number;
  "bgp-mode"?: string;
  "peer-group-name"?: string;
  fabric?: string;
  "route-map-in"?: string;
  "route-map-out"?: string;
  /** controllers.cfg's digest. */
  digest?: string;
  /** The pending view's (the SDN grids): each change not yet applied,
   *  "deleted" for a removed key, and new, changed or deleted. */
  pending?: Record<string, unknown>;
  state?: string;
}

export interface SDNIPAM {
  ipam: string;
  type: string;
  url?: string;
  token?: string;
  section?: number;
  fingerprint?: string;
}

/** One address of the built-in IPAM's table (GET /sdn/ipams/pve/status). */
export interface SDNIPMapping {
  zone: string;
  vnet: string;
  subnet: string;
  ip: string;
  mac?: string;
  vmid?: number;
  hostname?: string;
  gateway?: boolean;
}

export interface SDNDNS {
  dns: string;
  type: string;
  url?: string;
  key?: string;
  reversemaskv6?: number;
  ttl?: number;
  fingerprint?: string;
}

export interface CreateSDNZoneRequest {
  zone: string;
  type: string;
  bridge?: string;
  tag?: number;
  "vlan-protocol"?: string;
  peers?: string;
  mtu?: number;
  nodes?: string;
  ipam?: string;
  dns?: string;
  reversedns?: string;
  dnszone?: string;
  controller?: string;
  "vrf-vxlan"?: number;
  exitnodes?: string;
  mac?: string;
  "advertise-subnets"?: number;
  "disable-arp-nd-suppression"?: number;
  dhcp?: string;
  "exitnodes-primary"?: string;
  "exitnodes-local-routing"?: number;
  "rt-import"?: string;
  /** Additional controllers; on an update the list replaces the zone's. */
  "secondary-controllers"?: string[];
  fabric?: string;
  "vxlan-port"?: number;
  "bridge-disable-mac-learning"?: number;
  /** A simple zone's dedicated VRF and its static routes (needs every node on 9.2.34). */
  "dedicated-vrf"?: number;
  route?: string[];
}

export interface UpdateSDNZoneRequest {
  bridge?: string;
  tag?: number;
  "vlan-protocol"?: string;
  peers?: string;
  mtu?: number;
  nodes?: string;
  ipam?: string;
  dns?: string;
  reversedns?: string;
  dnszone?: string;
  controller?: string;
  "vrf-vxlan"?: number;
  exitnodes?: string;
  mac?: string;
  "advertise-subnets"?: number;
  "disable-arp-nd-suppression"?: number;
  dhcp?: string;
  "exitnodes-primary"?: string;
  "exitnodes-local-routing"?: number;
  "rt-import"?: string;
  /** Additional controllers; on an update the list replaces the zone's. */
  "secondary-controllers"?: string[];
  fabric?: string;
  "vxlan-port"?: number;
  "bridge-disable-mac-learning"?: number;
  "dedicated-vrf"?: number;
  /** The list replaces the zone's; an empty one clears it (delete=route). */
  route?: string[];
  /** Settings to clear: Proxmox keeps one that is merely left out. */
  delete?: string[];
  /** The digest of the read the dialog opened with; Proxmox refuses a stale one (409). */
  digest?: string;
}

export interface CreateSDNVNetRequest {
  vnet: string;
  zone: string;
  tag?: number;
  alias?: string;
  vlanaware?: number;
  isolate?: number;
}

export interface UpdateSDNVNetRequest {
  zone?: string;
  tag?: number;
  alias?: string;
  vlanaware?: number;
  isolate?: number;
  /** Settings to clear: Proxmox keeps one that is merely left out. */
  delete?: string[];
  /** The digest of the read the dialog opened with; Proxmox refuses a stale one (409). */
  digest?: string;
}

export interface CreateSDNSubnetRequest {
  subnet: string;
  gateway?: string;
  snat?: number;
  type?: string;
  /** One "start-address=<ip>,end-address=<ip>" string per range. */
  "dhcp-range"?: string[];
  "dhcp-dns-server"?: string;
  dnszoneprefix?: string;
}

export interface UpdateSDNSubnetRequest {
  gateway?: string;
  snat?: number;
  "dhcp-range"?: string[];
  "dhcp-dns-server"?: string;
  dnszoneprefix?: string;
  delete?: string[];
  /** The digest of the read the dialog opened with; Proxmox refuses a stale one (409). */
  digest?: string;
}

export interface CreateSDNControllerRequest {
  controller: string;
  type: string;
  asn?: number;
  peers?: string;
  nodes?: string;
  "isis-domain"?: string;
  "isis-ifaces"?: string;
  "isis-net"?: string;
  "ebgp-multihop"?: number;
  loopback?: string;
  node?: string;
  ebgp?: number;
  "bgp-multipath-as-path-relax"?: number;
  "bgp-mode"?: string;
  "peer-group-name"?: string;
  fabric?: string;
  "route-map-in"?: string;
  "route-map-out"?: string;
}

export interface UpdateSDNControllerRequest {
  asn?: number;
  peers?: string;
  nodes?: string;
  "isis-domain"?: string;
  "isis-ifaces"?: string;
  "isis-net"?: string;
  "ebgp-multihop"?: number;
  loopback?: string;
  node?: string;
  ebgp?: number;
  "bgp-multipath-as-path-relax"?: number;
  "bgp-mode"?: string;
  "peer-group-name"?: string;
  fabric?: string;
  "route-map-in"?: string;
  "route-map-out"?: string;
  /** Settings to clear: Proxmox keeps one that is merely left out. */
  delete?: string[];
  /** The digest of the read the dialog opened with; Proxmox refuses a stale one (409). */
  digest?: string;
}

export interface CreateSDNIPAMRequest {
  ipam: string;
  type: string;
  url?: string;
  token?: string;
  section?: number;
  fingerprint?: string;
}

export interface UpdateSDNIPAMRequest {
  url?: string;
  token?: string;
  section?: number;
  fingerprint?: string;
  /** Settings to clear: Proxmox keeps one that is merely left out. */
  delete?: string[];
}

export interface CreateSDNDNSRequest {
  dns: string;
  type: string;
  url?: string;
  key?: string;
  ttl?: number;
  fingerprint?: string;
}

export interface UpdateSDNDNSRequest {
  url?: string;
  key?: string;
  ttl?: number;
  fingerprint?: string;
  /** Settings to clear: Proxmox keeps one that is merely left out. */
  delete?: string[];
}

export interface FirewallTemplate {
  id: string;
  name: string;
  description: string;
  rules: FirewallRuleRequest[];
  created_at: string;
  updated_at: string;
}

export interface CreateTemplateRequest {
  name: string;
  description: string;
  rules: FirewallRuleRequest[];
}

export interface ApplyTemplateResponse {
  status: string;
  applied: number;
  total: number;
}
