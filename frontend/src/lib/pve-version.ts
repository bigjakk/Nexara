/**
 * isPVEAtLeast returns true if `current` is >= `min` per a lax major.minor[.patch]
 * compare. Empty or unparseable versions return false. Used to feature-gate UI on
 * Proxmox VE capabilities (see PVE_FEATURES).
 */
export function isPVEAtLeast(current: string, min: string): boolean {
  const a = parseVersion(current);
  const b = parseVersion(min);
  if (!a || !b) return false;
  if (a[0] !== b[0]) return a[0] > b[0];
  if (a[1] !== b[1]) return a[1] > b[1];
  return a[2] >= b[2];
}

/**
 * isPVEVersionKnown reports whether `v` is a version isPVEAtLeast can compare.
 * A gate that has to tell "too old" from "not known yet" needs it: an empty or
 * unparseable version makes every isPVEAtLeast answer false, which reads as
 * the oldest release.
 */
export function isPVEVersionKnown(v: string): boolean {
  return parseVersion(v) !== null;
}

function parseVersion(v: string): [number, number, number] | null {
  if (!v) return null;
  const match = /^(\d+)(?:\.(\d+))?(?:\.(\d+))?/.exec(v.trim());
  if (!match) return null;
  return [Number(match[1] ?? 0), Number(match[2] ?? 0), Number(match[3] ?? 0)];
}

/**
 * PVE_FEATURES maps a capability to the minimum Proxmox VE release that
 * introduced it. Pair with isPVEAtLeast, e.g.:
 *   isPVEAtLeast(cluster.pve_version, PVE_FEATURES.CRS_DYNAMIC)
 * A floor that names a patch ("9.2.31") would fail that on every "9.2" cluster:
 * use releaseMayHave plus the nodes' own versions (offersOnNode, everyNodeAtLeast).
 */
export const PVE_FEATURES = {
  /** HA node/resource affinity rules (HA groups deprecated). */
  HA_RULES: "9.0",
  /** OCI registry image pull. */
  OCI_IMAGES: "9.1",
  /** CRS dynamic load balancer — native DRS. */
  CRS_DYNAMIC: "9.2",
  /** Cluster-wide Arm/Disarm HA maintenance. */
  HA_ARM_DISARM: "9.2",
  /** HA node maintenance through the API (PUT /nodes/{node}/maintenance), no SSH: pve-manager 9.2.33 (changelog block, "fix #6144"). */
  NODE_MAINTENANCE_API: "9.2.33",
  /** SDN zone, VNet and subnet updates that merge (partial body, `delete`). */
  SDN_PARTIAL_UPDATE: "8.1",
  /** A backup job's notification-mode. */
  BACKUP_NOTIFICATION_MODE: "8.1",
  /** A backup job's fleecing, and its performance options in Proxmox's job editor. */
  BACKUP_FLEECING: "8.2",
  BACKUP_PERFORMANCE: "8.2",
  /** A backup job's change-detection mode for containers sent to PBS. */
  BACKUP_CHANGE_DETECTION: "8.3",
  /** The firewall's forward direction for rules (pve-manager 8.2.10, released with 8.3). */
  FIREWALL_FORWARD: "8.3",
  /** Virtiofs devices on a VM (pve-manager 8.3.6 and qemu-server 8.3.x, released as 8.4). */
  VIRTIOFS: "8.4",
  /** A user without broad admin privileges may add a VM's RNG device (qemu-server 8.3.10, released as 8.4). */
  RNG_FOR_TOKENS: "8.4",
  /** A storage's snapshot-as-volume-chain (libpve-storage-perl 9.0.5, released as 9.0). */
  STORAGE_VOLUME_CHAIN: "9.0",
  /** External metric server type opentelemetry (pve-manager 9.0.0~12). */
  METRIC_OTEL: "9.0",
  /** All pending updates' changelogs at once (pve-manager 9.2.31 changelog block; answered 200 by a live 9.2.32 node). */
  APT_UPDATE_CHANGELOGS: "9.2.31",
  /** A new password has 8 characters at least (libpve-access-control 8.2.0, pve-manager 8.2.9, released as 8.3). */
  USER_PASSWORD_MIN8: "8.3",
  /** The machine option's vIOMMU (qemu-server 8.1.2, pve-manager 8.2.1, released as 8.2). */
  MACHINE_VIOMMU: "8.2",
  /** The vga option's clipboard (qemu-server 8.0.9, released as 8.1). */
  VGA_CLIPBOARD: "8.1",
  /** An emptied token comment clears the stored one (libpve-access-control 9.0.4 "fix #6890", released as 9.1). */
  TOKEN_COMMENT_CLEAR: "9.1",
  /** Cluster-wide replication settings (pve-cluster 9.0.1 "datacenter config: add schema for cluster-wide replication settings"). */
  DC_REPLICATION: "9.0",
  /** The datacenter consent-text (pve-cluster 8.1.0 "add consent-text parameter"; pve-manager 8.3.6 "fix #5463: show optional consent-banner", released as 8.4). */
  DC_CONSENT_TEXT: "8.4",
  /** The datacenter location option (pve-cluster 9.1.4 "add 'location' property"; pve-manager 9.1.13, before 9.2.0, as PVE_NODE_FEATURES.LOCATION). */
  DC_LOCATION: "9.2",
  /** The datacenter API token policy (pve-cluster 9.1.11 "add the 'token-policy' option"; pve-manager 9.2.31 changelog block, the UI; not in the 9.2.32 apidoc). */
  DC_TOKEN_POLICY: "9.2.31",
  /** An HA resource's auto-rebalance (pve-ha-manager 5.2.2 "fix #7557: introduce 'auto-rebalance' property"; pve-manager 9.1.13 UI, released as 9.2). */
  HA_AUTO_REBALANCE: "9.2",
  /** A VM's ciupgrade settable by a token (qemu-server 8.0.7), first released as 8.1. */
  CLOUDINIT_UPGRADE: "8.1",
  /** The allow-ksm option settable without root (qemu-server 9.0.30), released as 9.1. */
  ALLOW_KSM: "9.1",
  /** The import content type of directory-backed storage (libpve-storage-perl 8.2.8 "directory backed storage: implement import content type"), released with 8.3. */
  STORAGE_CONTENT_IMPORT: "8.3",
  /** An SDN zone's dhcp (pve-manager 8.1.0 "sdn: add DHCP option to Zone dialogue"). */
  SDN_ZONE_DHCP: "8.1",
  /** SDN fabrics, and a zone's or EVPN controller's fabric (pve-manager 9.0.0~4 "ui: add SDN fabrics management"). */
  SDN_FABRIC: "9.0",
  /** A zone's secondary-controllers and the EVPN controller's bgp-mode, peer-group-name, nodes, ebgp-multihop (libpve-network-perl 1.5.1; pve-manager 9.1.12 "evpn: zone and controller: expose new advanced fields", released as 9.2). */
  SDN_EVPN_ADVANCED: "9.2",
  /** A controller's route-map-in and route-map-out (libpve-network-perl 1.4.0; pve-manager 9.1.11 "introduce management UI for … route map", released as 9.2). */
  SDN_ROUTE_MAPS: "9.2",
  /** An IPAM's and DNS server's fingerprint (pve-manager 8.3.5 "add fingerprint textfield", released as 8.4). */
  SDN_FINGERPRINT: "8.4",
  /** The node access-log and its stats (pve-manager 9.2.31 changelog block; answered 200 by a live 9.2.32 node, though the 9.2.32 apidoc lacks it). */
  ACCESS_LOG: "9.2.31",
  /** The node apt history, termlog and changelog calls (pve-manager 9.2.31 changelog block; answered 200 by a live 9.2.32 node). */
  APT_HISTORY: "9.2.31",
  /** The notification matcher API (pve-manager 8.0.8 "matcher based routing", released as 8.1). */
  NOTIFICATIONS: "8.1",
  /** Webhook notification endpoints (pve-manager 8.2.9 "api: add routes for webhook notification endpoints", released as 8.3). */
  NOTIFY_WEBHOOK: "8.3",
} as const;

/**
 * nodePVEVersion reduces what Nexara stores for a node — the pve-manager
 * package string, "pve-manager/9.2.20/<build hash>" — to the version number
 * "9.2.20". Anything not in that form is returned trimmed, as it is: an empty
 * string stays unknown, and a bare "9.2.20" passes through.
 */
export function nodePVEVersion(pveVersion: string): string {
  const trimmed = pveVersion.trim();
  const match = /^pve-manager\/([^/]+)/.exec(trimmed);
  return match?.[1] ?? trimmed;
}

/**
 * isNodePVEAtLeast is isPVEAtLeast for a NODE's own version string, as the
 * node list carries it (see nodePVEVersion). Pair it with PVE_NODE_FEATURES.
 */
export function isNodePVEAtLeast(nodePveVersion: string, min: string): boolean {
  return isPVEAtLeast(nodePVEVersion(nodePveVersion), min);
}

/**
 * PVE_NODE_FEATURES maps a per-node capability to the first pve-manager
 * release that has it, at PATCH precision. It is compared against a node's own
 * version (isNodePVEAtLeast), not the way PVE_FEATURES is, against the
 * cluster's `release`: that is "9.2", with no patch (the collector stores
 * /version's `release` as the cluster's pve_version, internal/collector
 * sync.go), which is too coarse for a key that arrived in 9.1.13.
 *
 * Each is the first pve-manager release whose own code, dependencies or UI
 * bring the key, as each constant's comment names.
 */
export const PVE_NODE_FEATURES = {
  /** "node: options: add config option for ballooning target": 8.3.6. */
  BALLOONING_TARGET: "8.3.6",
  /**
   * Wake-on-LAN's bind-interface ("fix #5255: node: wol: add optional bind
   * interface") and broadcast-address ("… configurable broadcast address"),
   * both: 8.1.9.
   */
  WOL_BIND_BROADCAST: "8.1.9",
  /** "node config: add location property": 9.1.13, five days before 9.2.0. */
  LOCATION: "9.1.13",
  /**
   * A backup job's notification-mode none ("fix #5713: vzdump: add
   * notification-mode none"): 9.2.27, with libpve-guest-common-perl 6.0.8.
   */
  BACKUP_NOTIFY_NONE: "9.2.27",
  /**
   * Guest identity (pve-guest-common GuestIdentity.pm MIN_PVE_MANAGER_VERSION):
   * 9.2.33, shipped as 9.3. A restore over a guest whose uid differs from the
   * backup's needs allow-identity-mismatch, which older nodes refuse, and a
   * guest with a uid cannot migrate to an older node.
   */
  GUEST_IDENTITY: "9.2.33",
  /** A running shutdown overruled by Stop ("fix #4474"): 8.2.0. */
  STOP_OVERRULE_SHUTDOWN: "8.2.0",
  /** "ui: qemu: hardware: efi: suggest enrolling UEFI 2023 certificates": 9.1.7. */
  EFI_MS_CERT_2023: "9.1.7",
  /** "ui: lxc: add the \"discard\" mount option": 8.2.9. */
  CT_MOUNT_DISCARD: "8.2.9",
  /** "ui: lxc/MPEdit: add \"keepattrs\" flag": 9.1.6. */
  CT_MOUNT_KEEPATTRS: "9.1.6",
  /** "ui: lxc: mountpoint edit: expose the new `idmap` option": 9.1.12. */
  CT_MOUNT_IDMAP: "9.1.12",
  /** "ui: lxc network: support advanced host-managed option": 9.0.16. */
  CT_NET_HOST_MANAGED: "9.0.16",
  /** "fix #7339: ui: storage: LVM: add the 'Discard Removed Volumes' option": 9.2.29. */
  STORAGE_ON_VOLUME_REMOVE: "9.2.29",
  /** The managed multipath layer of the storage stack: 9.2.34. */
  STORAGE_MANAGED_MULTIPATH: "9.2.34",
  /** "ui: access control: tokens: add a button to regenerate the secret": 9.1.10. */
  TOKEN_REGENERATE: "9.1.10",
  /** "ui: node: show the system log in a structured journal view … filters": 9.2.4. */
  JOURNAL_FILTERS: "9.2.4",
  /** The agent's freeze-fs (qemu-server 9.1.6 renamed it; "ui: qga: rename freeze-fs-on-backup checkbox to freeze-fs"): 9.1.7. */
  AGENT_FREEZE_FS: "9.1.7",
  /** The agent's sync-time-on-resume (qemu-server 9.2.19, with skip-config-check): 9.2.33, as for CapNodeMigrateSkipConfigCheck. */
  AGENT_SYNC_TIME_ON_RESUME: "9.2.33",
  /** "ui: qemu: tpm drive: non-raw image formats are now supported for TPM state" (qemu-server 9.0.26): 9.0.13. */
  TPM_FORMAT: "9.0.13",
  /** A token owner's privileges, asked by libpve-access-control 9.2.1 ("api server: drop the remaining support for legacy TFA tickets, which libpve-access-control 9.2.1 no longer accepts"): 9.2.28. */
  TOKEN_OWNER_PRIVILEGES: "9.2.28",
  /** "rules: node affinity: add support for negative node affinity rules" (pve-ha-manager 5.2.5); pve-manager 9.2.6 UI: 9.2.6. */
  HA_NODE_AFFINITY_NEGATIVE: "9.2.6",
  /** "api: add purge parameter for HA resource removal" (pve-ha-manager 5.0.7); pve-manager 9.0.13 UI: 9.0.13. */
  HA_RESOURCE_PURGE: "9.0.13",
  /** "add the 'uid' variable for the backup notes template" (pve-manager changelog 9.2.33): 9.2.33. */
  BACKUP_NOTES_UID: "9.2.33",
  /** VRF and ip-forward on a network interface (pve-manager 9.2.34, libpve-common-perl 9.2.13): 9.2.34. */
  NETWORK_VRF: "9.2.34",
  /** A container's entrypoint and env (pve-container 6.0.15; pve-manager 9.0.16 UI): 9.0.16. */
  CT_ENTRYPOINT_ENV: "9.0.16",
  /** A matcher's expression and migrate-to-expression; Notifications.pm checks every node (pve-manager changelog 9.2.26). */
  NOTIFY_MATCH_EXPRESSION: "9.2.26",
} as const;

/**
 * identityRefusesTarget is the migration rule that needs no uid, as Proxmox's
 * bulk migrate applies it: a target known to run a pve-manager older than
 * GUEST_IDENTITY is refused for the guests of a source not known to be older,
 * which would refuse such a target for a guest with a uid. A node with no
 * version is never the refused one. internal/proxmox IdentityRefusesTarget is
 * the same rule.
 */
export function identityRefusesTarget(
  sourcePveVersion: string,
  targetPveVersion: string,
): boolean {
  const floor = PVE_NODE_FEATURES.GUEST_IDENTITY;
  const target = nodePVEVersion(targetPveVersion);
  if (!isPVEVersionKnown(target) || isPVEAtLeast(target, floor)) return false;
  const source = nodePVEVersion(sourcePveVersion);
  return !isPVEVersionKnown(source) || isPVEAtLeast(source, floor);
}

/**
 * Whether a cluster's release ("9.2", no patch) can have `floor`, which may
 * name a patch ("9.2.31"): the release is compared with the floor's x.y only,
 * and the nodes' own versions decide the rest.
 */
export function releaseMayHave(release: string, floor: string): boolean {
  const [major = "", minor = "0"] = floor.split(".");
  return isPVEAtLeast(release, `${major}.${minor}`);
}

/** No node is known to run a pve-manager older than `floor`. */
export function everyNodeAtLeast(
  nodeVersions: readonly string[],
  floor: string,
): boolean {
  return nodeVersions.every(
    (v) => !isPVEVersionKnown(nodePVEVersion(v)) || isNodePVEAtLeast(v, floor),
  );
}

/**
 * Whether to offer a feature whose API sits on one node: true unless a known
 * cluster release or a known node version is below `floor`. The cluster's
 * release is its API node's, so mid-upgrade the node's own version decides
 * too; a version not known yet is asked anyway.
 */
export function offersOnNode(
  clusterRelease: string,
  nodeVersion: string,
  floor: string,
): boolean {
  return (
    (!isPVEVersionKnown(clusterRelease) ||
      releaseMayHave(clusterRelease, floor)) &&
    (!isPVEVersionKnown(nodePVEVersion(nodeVersion)) ||
      isNodePVEAtLeast(nodeVersion, floor))
  );
}
