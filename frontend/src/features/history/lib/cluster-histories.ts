/**
 * The Histories of the cluster page: one for each tab, and one for each object
 * in a tab's rows that has a stable identity (the HistoryKinds "ha", "pools",
 * … on the server, internal/api/registry_cluster_page_history.go). A placement is
 * the kind and where its route is, which the tab or the row hands to
 * <HistoryTimeline> or <HistoryButton>:
 *
 *     <HistoryButton {...clusterHistories.haGroup(clusterId, name)} title={name} />
 *
 * Their strings are history-<name>.json, registered in lib/i18n-history.ts.
 * What every kind shares — the filters, the columns, the naming — is
 * history.ts's; here is only what a cluster object adds:
 * the icons of its categories, and, for a tab that reads several types of
 * object, what each row is about.
 */
import {
  AtSign,
  BadgeCheck,
  CheckCheck,
  Circle,
  Cpu,
  Eye,
  FileText,
  FolderTree,
  Gauge,
  Globe,
  Hash,
  HardDrive,
  KeyRound,
  Layers,
  List,
  ListChecks,
  ListFilter,
  Network,
  Package,
  Plug,
  Power,
  RefreshCw,
  Server,
  Send,
  Settings2,
  ShieldCheck,
  SlidersHorizontal,
  StickyNote,
  Tag,
  Usb,
  User,
  Users,
  Waypoints,
  Activity,
  type LucideIcon,
} from "lucide-react";
import type { TFunction } from "i18next";
import {
  parseDetails,
  type ParsedDetails,
} from "@/components/layout/task-status";
import { apiPath, keepColons, type ApiPath } from "@/lib/api-path";
import { historyKind, typedEventLabel } from "./history";
import type {
  HistoryEntry,
  HistoryKind,
  HistoryTarget,
} from "../types/history";
import { historyClusterObjectsEN as S } from "@/locales/history-cluster-objects";

/**
 * Every category any of these kinds has, with its icon; a kind uses the ones
 * it has and the timeline draws a plain circle for the rest.
 */
const ICONS: Readonly<Record<string, LucideIcon>> = {
  lifecycle: Package,
  config: Settings2,
  other: Circle,
  // A tab's kinds of object
  resources: Server,
  groups: Users,
  rules: ListChecks,
  arming: ShieldCheck,
  usb: Usb,
  pci: Cpu,
  targets: Send,
  matchers: ListFilter,
  users: User,
  tokens: KeyRound,
  roles: BadgeCheck,
  permissions: ShieldCheck,
  osds: HardDrive,
  pools: Layers,
  monitors: Eye,
  filesystems: FolderTree,
  interfaces: Network,
  applied: CheckCheck,
  zones: Globe,
  vnets: Waypoints,
  subnets: Network,
  controllers: Cpu,
  ipams: Hash,
  dns: Globe,
  options: SlidersHorizontal,
  aliases: AtSign,
  ipsets: ListFilter,
  accounts: User,
  plugins: Plug,
  nodes: Server,
  evaluations: Gauge,
  ha_rules: ShieldCheck,
  notes: StickyNote,
  tags: Tag,
  // What happened to one object
  tasks: Activity,
  members: Users,
  sync: RefreshCw,
  state: Power,
  entries: List,
  certificate: FileText,
};

/**
 * What a row of a tab's History is about: the id its audit row is filed under,
 * but for the types whose id says nothing — the cluster's own uuid. Ceph's
 * OSDs are filed under their number.
 */
function subjectOf(skip: readonly string[] = []) {
  return (entry: HistoryEntry): string | undefined => {
    if (skip.includes(entry.resource_type) || entry.resource_id === "") {
      return undefined;
    }
    if (entry.resource_type !== "ceph_osd") return entry.resource_id;
    // The global flags are filed under "flags", not an OSD number.
    if (entry.resource_id === "flags") return undefined;
    return /^\d+$/.test(entry.resource_id)
      ? `osd.${entry.resource_id}`
      : entry.resource_id;
  };
}

/**
 * What a row of one object's History is about when it is not the object's own:
 * the id of the row it is, such as a token or a permission, or the guest.
 */
function subjectBesides(primary: string) {
  return (entry: HistoryEntry, t: TFunction): string | undefined => {
    if (entry.resource_type === primary) return undefined;
    // A guest's row is filed under its inventory row, which says nothing.
    if (entry.resource_type === "vm") {
      return entry.vmid > 0
        ? t("history:subject.guest", { vmid: entry.vmid })
        : undefined;
    }
    return entry.resource_id === "" ? undefined : entry.resource_id;
  };
}

type Strings = { categories: Record<string, string> };

/** The window every cluster page History opens on: the server's default for a
 *  request that names none (handlers.WithObjectWindow), so All time asks for
 *  all_time. */
const WINDOW = "7d";

/** A detail of an audit row as text, "" when it is not a string or a number. */
function detailText(details: ParsedDetails, key: string): string {
  const value = details[key];
  if (typeof value === "string") return value;
  return typeof value === "number" ? String(value) : "";
}

/**
 * A template applied to the cluster is a row of the cluster's rule set, which
 * names the template and how many of its rules Proxmox took.
 */
function templateAppliedSummary(
  entry: HistoryEntry,
  t: TFunction,
): string | undefined {
  if (entry.action !== "template_applied") return undefined;
  const details = parseDetails(entry.details);
  const name = detailText(details, "template_name");
  const applied = detailText(details, "applied");
  const total = detailText(details, "total");
  if (name === "" || applied === "" || total === "") return undefined;
  return t("summaries.templateApplied", { name, applied, total });
}

/** A tab's kind: it reads several types of object, and says which each row is. */
function tabKind(
  name: string,
  strings: Strings,
  skip: readonly string[] = [],
  summary?: HistoryKind["summary"],
): HistoryKind {
  return historyKind(name, strings, {
    icons: ICONS,
    defaultWindow: WINDOW,
    eventLabel: typedEventLabel,
    subject: subjectOf(skip),
    ...(summary === undefined ? {} : { summary }),
  });
}

/** One object's kind. A kind that reads other rows beside its own names the
 *  type that is its own, so those say which they are. */
function rowKind(
  name: string,
  strings: Strings,
  primary?: string,
): HistoryKind {
  return historyKind(name, strings, {
    icons: ICONS,
    defaultWindow: WINDOW,
    eventLabel: typedEventLabel,
    ...(primary === undefined ? {} : { subject: subjectBesides(primary) }),
  });
}

// ── The kinds ────────────────────────────────────────────────────────────

/** The types whose id says nothing: the cluster's own uuid, a scope, a uuid. */
const opaqueIdTypes = [
  "ha",
  "drs",
  "drs_rule",
  "sdn",
  "cluster_options",
  "firewall_rule",
  "firewall_options",
];

export const clusterHistoryKinds = {
  ha: tabKind("ha", S["history-ha"], opaqueIdTypes),
  haResource: rowKind("ha-resource", S["history-ha-resource"]),
  haGroup: rowKind("ha-group", S["history-ha-group"]),
  haRule: rowKind("ha-rule", S["history-ha-rule"]),
  pools: tabKind("pools", S["history-pools"]),
  pool: rowKind("pool", S["history-pool"], "pool"),
  mappings: tabKind("mappings", S["history-mappings"]),
  usbMapping: rowKind("usb-mapping", S["history-usb-mapping"]),
  pciMapping: rowKind("pci-mapping", S["history-pci-mapping"]),
  dirMapping: rowKind("dir-mapping", S["history-dir-mapping"]),
  access: tabKind("access", S["history-access"]),
  accessUser: rowKind("access-user", S["history-access-user"], "pve_user"),
  accessGroup: rowKind("access-group", S["history-access-group"], "pve_group"),
  accessRole: rowKind("access-role", S["history-access-role"], "pve_role"),
  replication: tabKind("replication", S["history-replication"]),
  replicationJob: rowKind("replication-job", S["history-replication-job"]),
  ceph: tabKind("ceph", S["history-ceph"]),
  cephOsd: rowKind("ceph-osd", S["history-ceph-osd"]),
  cephPool: rowKind("ceph-pool", S["history-ceph-pool"]),
  cephMonitor: rowKind("ceph-monitor", S["history-ceph-monitor"]),
  networks: tabKind("networks", S["history-networks"], opaqueIdTypes),
  networkInterface: rowKind(
    "network-interface",
    S["history-network-interface"],
  ),
  sdnZone: rowKind("sdn-zone", S["history-sdn-zone"]),
  sdnVnet: rowKind("sdn-vnet", S["history-sdn-vnet"], "sdn_vnet"),
  sdnSubnet: rowKind("sdn-subnet", S["history-sdn-subnet"]),
  sdnController: rowKind("sdn-controller", S["history-sdn-controller"]),
  sdnIpam: rowKind("sdn-ipam", S["history-sdn-ipam"]),
  sdnDns: rowKind("sdn-dns", S["history-sdn-dns"]),
  firewall: tabKind(
    "firewall",
    S["history-firewall"],
    opaqueIdTypes,
    templateAppliedSummary,
  ),
  firewallAlias: rowKind("firewall-alias", S["history-firewall-alias"]),
  firewallIpset: rowKind(
    "firewall-ipset",
    S["history-firewall-ipset"],
    "firewall_ipset",
  ),
  firewallGroup: rowKind("firewall-group", S["history-firewall-group"]),
  firewallTemplate: rowKind(
    "firewall-template",
    S["history-firewall-template"],
  ),
  certificates: tabKind("certificates", S["history-certificates"]),
  acmeAccount: rowKind("acme-account", S["history-acme-account"]),
  acmePlugin: rowKind("acme-plugin", S["history-acme-plugin"]),
  nodeCertificate: rowKind("node-certificate", S["history-node-certificate"]),
  metrics: tabKind("metrics", S["history-metrics"]),
  metricServer: rowKind("metric-server", S["history-metric-server"]),
  notifications: tabKind("notifications", S["history-notifications"]),
  notificationTarget: rowKind(
    "notification-target",
    S["history-notification-target"],
  ),
  notificationMatcher: rowKind(
    "notification-matcher",
    S["history-notification-matcher"],
  ),
  drs: tabKind("drs", S["history-drs"], opaqueIdTypes),
  drsRule: rowKind("drs-rule", S["history-drs-rule"]),
  options: tabKind("options", S["history-options"], opaqueIdTypes),
} as const satisfies Record<string, HistoryKind>;

// ── The placements ───────────────────────────────────────────────────────

/**
 * A kind, where to read it, and the view permission it takes beyond view:audit
 * and view:task — a tab's list route's, an object's page's — which is the
 * server's gate (Resource in internal/api/registry_cluster_page_history.go).
 * Offered only to a caller who holds it, so nothing offered answers 403 for
 * want of it; the server holds the scope (a template's is instance-wide).
 */
export interface ClusterHistory {
  kind: HistoryKind;
  /** One view permission, or every one of several when the object's rows
   *  belong to more than one (a backup server's: pbs and backup). */
  permission: string | readonly string[];
  target: HistoryTarget;
}

function placement(
  kind: HistoryKind,
  clusterId: string | null,
  permission: string,
  path: (query: URLSearchParams) => ApiPath,
): ClusterHistory {
  return { kind, permission, target: { clusterId, path } };
}

const k = clusterHistoryKinds;

/**
 * Where each History is read: the cluster's own, /clusters/:id/history/<tab>,
 * and under it the objects of the tab. An id is one path segment, which
 * apiPath encodes and the server decodes where its object's name needs it; an
 * interface and a subnet keep their colons, as their own routes' do.
 */
export const clusterHistories = {
  ha: (c: string) =>
    placement(
      k.ha,
      c,
      "ha",
      (q) => apiPath`/api/v1/clusters/${c}/history/ha?${q}`,
    ),
  haResource: (c: string, sid: string) =>
    placement(
      k.haResource,
      c,
      "ha",
      (q) => apiPath`/api/v1/clusters/${c}/history/ha/resources/${sid}?${q}`,
    ),
  haGroup: (c: string, group: string) =>
    placement(
      k.haGroup,
      c,
      "ha",
      (q) => apiPath`/api/v1/clusters/${c}/history/ha/groups/${group}?${q}`,
    ),
  haRule: (c: string, rule: string) =>
    placement(
      k.haRule,
      c,
      "ha",
      (q) => apiPath`/api/v1/clusters/${c}/history/ha/rules/${rule}?${q}`,
    ),
  pools: (c: string) =>
    placement(
      k.pools,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/pools?${q}`,
    ),
  pool: (c: string, id: string) =>
    placement(
      k.pool,
      c,
      "pool",
      (q) => apiPath`/api/v1/clusters/${c}/history/pools/${id}?${q}`,
    ),
  mappings: (c: string) =>
    placement(
      k.mappings,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/mappings?${q}`,
    ),
  usbMapping: (c: string, id: string) =>
    placement(
      k.usbMapping,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/mappings/usb/${id}?${q}`,
    ),
  pciMapping: (c: string, id: string) =>
    placement(
      k.pciMapping,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/mappings/pci/${id}?${q}`,
    ),
  dirMapping: (c: string, id: string) =>
    placement(
      k.dirMapping,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/mappings/dir/${id}?${q}`,
    ),
  access: (c: string) =>
    placement(
      k.access,
      c,
      "access",
      (q) => apiPath`/api/v1/clusters/${c}/history/access?${q}`,
    ),
  accessUser: (c: string, userid: string) =>
    placement(
      k.accessUser,
      c,
      "access",
      (q) => apiPath`/api/v1/clusters/${c}/history/access/users/${userid}?${q}`,
    ),
  accessGroup: (c: string, id: string) =>
    placement(
      k.accessGroup,
      c,
      "access",
      (q) => apiPath`/api/v1/clusters/${c}/history/access/groups/${id}?${q}`,
    ),
  accessRole: (c: string, id: string) =>
    placement(
      k.accessRole,
      c,
      "access",
      (q) => apiPath`/api/v1/clusters/${c}/history/access/roles/${id}?${q}`,
    ),
  replication: (c: string) =>
    placement(
      k.replication,
      c,
      "replication",
      (q) => apiPath`/api/v1/clusters/${c}/history/replication?${q}`,
    ),
  replicationJob: (c: string, id: string) =>
    placement(
      k.replicationJob,
      c,
      "replication",
      (q) => apiPath`/api/v1/clusters/${c}/history/replication/${id}?${q}`,
    ),
  ceph: (c: string) =>
    placement(
      k.ceph,
      c,
      "ceph",
      (q) => apiPath`/api/v1/clusters/${c}/history/ceph?${q}`,
    ),
  cephOsd: (c: string, id: number) =>
    placement(
      k.cephOsd,
      c,
      "ceph",
      (q) => apiPath`/api/v1/clusters/${c}/history/ceph/osds/${id}?${q}`,
    ),
  cephPool: (c: string, name: string) =>
    placement(
      k.cephPool,
      c,
      "ceph",
      (q) => apiPath`/api/v1/clusters/${c}/history/ceph/pools/${name}?${q}`,
    ),
  cephMonitor: (c: string, name: string) =>
    placement(
      k.cephMonitor,
      c,
      "ceph",
      (q) => apiPath`/api/v1/clusters/${c}/history/ceph/monitors/${name}?${q}`,
    ),
  networks: (c: string) =>
    placement(
      k.networks,
      c,
      "network",
      (q) => apiPath`/api/v1/clusters/${c}/history/networks?${q}`,
    ),
  networkInterface: (c: string, node: string, iface: string) =>
    placement(
      k.networkInterface,
      c,
      "network",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/networks/interfaces/${node}/${keepColons(iface)}?${q}`,
    ),
  sdnZone: (c: string, id: string) =>
    placement(
      k.sdnZone,
      c,
      "network",
      (q) => apiPath`/api/v1/clusters/${c}/history/networks/zones/${id}?${q}`,
    ),
  sdnVnet: (c: string, id: string) =>
    placement(
      k.sdnVnet,
      c,
      "network",
      (q) => apiPath`/api/v1/clusters/${c}/history/networks/vnets/${id}?${q}`,
    ),
  sdnSubnet: (c: string, vnet: string, id: string) =>
    placement(
      k.sdnSubnet,
      c,
      "network",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/networks/vnets/${vnet}/subnets/${keepColons(id)}?${q}`,
    ),
  sdnController: (c: string, id: string) =>
    placement(
      k.sdnController,
      c,
      "network",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/networks/controllers/${id}?${q}`,
    ),
  sdnIpam: (c: string, id: string) =>
    placement(
      k.sdnIpam,
      c,
      "network",
      (q) => apiPath`/api/v1/clusters/${c}/history/networks/ipams/${id}?${q}`,
    ),
  sdnDns: (c: string, id: string) =>
    placement(
      k.sdnDns,
      c,
      "network",
      (q) => apiPath`/api/v1/clusters/${c}/history/networks/dns/${id}?${q}`,
    ),
  firewall: (c: string) =>
    placement(
      k.firewall,
      c,
      "network",
      (q) => apiPath`/api/v1/clusters/${c}/history/firewall?${q}`,
    ),
  firewallAlias: (c: string, name: string) =>
    placement(
      k.firewallAlias,
      c,
      "network",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/firewall/aliases/${name}?${q}`,
    ),
  firewallIpset: (c: string, name: string) =>
    placement(
      k.firewallIpset,
      c,
      "network",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/firewall/ipsets/${name}?${q}`,
    ),
  firewallGroup: (c: string, name: string) =>
    placement(
      k.firewallGroup,
      c,
      "network",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/firewall/groups/${name}?${q}`,
    ),
  /** A template belongs to no cluster: its History is read across all. */
  firewallTemplate: (id: string) =>
    placement(
      k.firewallTemplate,
      null,
      "network",
      (q) => apiPath`/api/v1/history/firewall-templates/${id}?${q}`,
    ),
  certificates: (c: string) =>
    placement(
      k.certificates,
      c,
      "certificate",
      (q) => apiPath`/api/v1/clusters/${c}/history/certificates?${q}`,
    ),
  acmeAccount: (c: string, name: string) =>
    placement(
      k.acmeAccount,
      c,
      "certificate",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/certificates/accounts/${name}?${q}`,
    ),
  acmePlugin: (c: string, id: string) =>
    placement(
      k.acmePlugin,
      c,
      "certificate",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/certificates/plugins/${id}?${q}`,
    ),
  nodeCertificate: (c: string, node: string) =>
    placement(
      k.nodeCertificate,
      c,
      "certificate",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/certificates/nodes/${node}?${q}`,
    ),
  metrics: (c: string) =>
    placement(
      k.metrics,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/metric-servers?${q}`,
    ),
  metricServer: (c: string, id: string) =>
    placement(
      k.metricServer,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/metric-servers/${id}?${q}`,
    ),
  notifications: (c: string) =>
    placement(
      k.notifications,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/notifications?${q}`,
    ),
  notificationTarget: (c: string, name: string) =>
    placement(
      k.notificationTarget,
      c,
      "cluster",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/notifications/targets/${name}?${q}`,
    ),
  notificationMatcher: (c: string, name: string) =>
    placement(
      k.notificationMatcher,
      c,
      "cluster",
      (q) =>
        apiPath`/api/v1/clusters/${c}/history/notifications/matchers/${name}?${q}`,
    ),
  drs: (c: string) =>
    placement(
      k.drs,
      c,
      "drs",
      (q) => apiPath`/api/v1/clusters/${c}/history/drs?${q}`,
    ),
  drsRule: (c: string, id: string) =>
    placement(
      k.drsRule,
      c,
      "drs",
      (q) => apiPath`/api/v1/clusters/${c}/history/drs/rules/${id}?${q}`,
    ),
  options: (c: string) =>
    placement(
      k.options,
      c,
      "cluster",
      (q) => apiPath`/api/v1/clusters/${c}/history/options?${q}`,
    ),
} as const;
