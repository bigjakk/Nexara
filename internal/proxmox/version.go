package proxmox

import (
	"regexp"
	"strconv"
	"strings"
)

// PVE capability thresholds — the minimum Proxmox VE release that introduced
// each feature. Use with VersionAtLeast to gate version-dependent behavior.
const (
	// CapPoolMove — PUT /pools with poolid as a form field and allow-move, the
	// call that moves a guest between (nested) pools atomically (PVE 8.1).
	CapPoolMove = "8.1"
	// CapHARules — HA node/resource affinity rules (HA groups deprecated, PVE 9.0).
	CapHARules = "9.0"
	// CapOCIImages — OCI registry image pull (PVE 9.1).
	CapOCIImages = "9.1"
	// CapCRSDynamic — CRS dynamic load balancer, i.e. native DRS (PVE 9.2).
	CapCRSDynamic = "9.2"
	// CapHAArmDisarm — cluster-wide Arm/Disarm HA maintenance (PVE 9.2).
	CapHAArmDisarm = "9.2"
	// CapNodeMaintenanceAPI — PUT /nodes/{node}/maintenance, HA node
	// maintenance without a shell (pve-manager 9.2.33 changelog block, "fix
	// #6144"). A cluster's stored version is its release ("9.2"): compare it
	// with ReleaseMayHave.
	CapNodeMaintenanceAPI = "9.2.33"
	// CapAccessLog — the node access-log and its stats (pve-manager 9.2.31
	// changelog block; a live 9.2.32 node answers 200, though the 9.2.32
	// apidoc lacks it).
	CapAccessLog = "9.2.31"
	// CapAPTHistory — the node apt history, termlog and changelog calls
	// (pve-manager 9.2.31 changelog block; a live 9.2.32 node answers 200).
	CapAPTHistory = "9.2.31"
	// CapNotifications — the notification matcher API (pve-manager 8.0.8
	// "matcher based routing", released as 8.1).
	CapNotifications = "8.1"
)

// Per-node floors, at pve-manager PATCH precision, for NodeVersionAtLeast: each
// is the first pve-manager release whose own code, dependencies or UI bring
// the key, as each constant's comment names.
const (
	// CapNodeMigrateConntrack — with-conntrack-state on a VM migration
	// (qemu-server 9.0.10, which pve-manager 9.0's migration capabilities call
	// needs).
	CapNodeMigrateConntrack = "9.0.0"
	// CapNodeMigrateSkipConfigCheck — skip-config-check on a VM migration
	// (qemu-server 9.2.19) and a container's (pve-container 6.1.24). pve-manager
	// 9.2.31 is the first to require both (d/control, 99c1e58c) and adds the
	// Migrate window's Config Check.
	CapNodeMigrateSkipConfigCheck = "9.2.31"
	// CapNodeGuestIdentity — the first pve-manager that keeps a guest's identity
	// (pve-guest-common GuestIdentity MIN_PVE_MANAGER_VERSION). A source from
	// it on refuses to move a guest with a uid to an older node, and its
	// qemu-server and pve-container check a restore over a guest against the
	// backup's uid and take allow-identity-mismatch, which an older node refuses.
	CapNodeGuestIdentity = "9.2.33"
	// CapNodeStopOverruleShutdown — overrule-shutdown on a VM or container stop
	// (qemu-server 8.1.2; pve-manager 8.2.0 added the UI for it).
	CapNodeStopOverruleShutdown = "8.2.0"
	// CapNodeBackupNotificationMode — notification-mode on a vzdump (pve-manager
	// 8.1.0, libpve-guest-common-perl 5.0.6).
	CapNodeBackupNotificationMode = "8.1.0"
	// CapNodeBackupNotifyNone — notification-mode "none" (pve-manager 9.2.27,
	// libpve-guest-common-perl 6.0.8).
	CapNodeBackupNotifyNone = "9.2.27"
	// CapNodeBackupChangeDetection — pbs-change-detection-mode on a vzdump
	// (libpve-guest-common-perl 5.1.3, pve-manager 8.2.4 added it to the vzdump
	// config template the same day).
	CapNodeBackupChangeDetection = "8.2.4"
	// CapNodeJournalFilters — the node journal's priority, unit, identifier and
	// kernel-only filters (pve-manager 9.2.4, "ui: node: show the system log in a
	// structured journal view … server-side filters").
	CapNodeJournalFilters = "9.2.4"
	// CapNodeNetworkVRF — vrf and ip-forward on a node network interface
	// (pve-manager 9.2.34, libpve-common-perl 9.2.13).
	CapNodeNetworkVRF = "9.2.34"
	// CapNodeNetworkRegenerateFRR — regenerate-frr on a node network apply
	// (pve-manager 9.0.0~21, "api: network: default to not regenerating the frr
	// configuration using new parameter from SDN stack"); a PVE 8 node's schema
	// refuses it.
	CapNodeNetworkRegenerateFRR = "9.0.0"
	// CapNodeNetworkFabric — the interface list's type=fabric and include_sdn
	// filters, with the SDN fabrics (pve-manager 9.0.0~4, one commit); a PVE 8
	// node's schema refuses either value.
	CapNodeNetworkFabric = "9.0.0"
	// CapNodeRollbackSyncTime — sync-time-on-resume on a VM rollback
	// (qemu-server 9.2.19); the first pve-manager with it is 9.2.31, as for
	// CapNodeMigrateSkipConfigCheck.
	CapNodeRollbackSyncTime = "9.2.31"
	// CapNodeBackupFleecing — fleecing on a vzdump (pve-manager 8.1.11, "fix
	// #4136: backup: implement fleecing option").
	CapNodeBackupFleecing = "8.1.11"
	// CapNodeNotifyMatchExpression — a matcher's expression and
	// migrate-to-expression; Notifications.pm checks every node (pve-manager
	// changelog 9.2.26).
	CapNodeNotifyMatchExpression = "9.2.26"
	// CapNodeFirewallNftables — the firewall's nftables option (pve-firewall
	// 5.0.4 "add configuration option for new nftables firewall tech-preview",
	// released as 8.2).
	CapNodeFirewallNftables = "8.2.0"
	// CapNodeFirewallForward — log_level_forward with the forward chain
	// (pve-firewall 5.1.0, released as 8.3).
	CapNodeFirewallForward = "8.3.0"
	// CapCustomCPUModels — custom CPU models, cluster-wide CRUD (pve-manager
	// 9.1.15 "add a new Datacenter > Custom CPU Models panel"; qemu-server
	// 9.1.13 custom-cpu-models ACL; in apidoc-9.2.32).
	CapCustomCPUModels = "9.1.15"
	// CapClusterBulkActions — /cluster/bulk-action/guest/* (pve-manager
	// changelog:2230-2231).
	CapClusterBulkActions = "9.0.13"
	// CapNodeBulkMaxWorkers — max-workers on the bulk calls (pve-manager
	// 9.1.2, changelog:2053-2075; the alias fix is 9.1.3).
	CapNodeBulkMaxWorkers = "9.1.2"
	// CapNodeBulkWorkersAlias — the cluster bulk calls honour the alias
	// maxworkers again ("workaround broken 'maxworkers' alias", pve-manager 9.1.3).
	CapNodeBulkWorkersAlias = "9.1.3"
	// CapNodePCIMdevByMapping — a PCI mapping's id in place of a PCI address on
	// …/hardware/pci/{id}/mdev (pve-manager 8.2.9, "api/ui: improve mdev
	// listing for PCI mappings"); an older node's schema refuses it.
	CapNodePCIMdevByMapping = "8.2.9"
	// CapNodeSuspendAll — a node's suspendall (pve-manager 8.0.8,
	// changelog:3666-3669).
	CapNodeSuspendAll = "8.0.8"
	// CapNodeHAMigrateOptions — HA migrate's skip-config-check and
	// with-conntrack-state: pve-ha-manager 5.2.6, which sends them only with
	// pve-manager 9.2.31 on every node (its changelog), the first to require it
	// (d/control, 99c1e58c).
	CapNodeHAMigrateOptions = "9.2.31"
)

// PBS capability thresholds, compared with VersionAtLeast against the server's
// full version (proxmox-backup-server, e.g. "4.2.14"); the evidence is
// proxmox-backup's debian/changelog unless named.
const (
	// CapPBSNotifyMatchExpression — a matcher's expression (nested matchers, 4.2.10).
	CapPBSNotifyMatchExpression = "4.2.10"
	// CapPBSAccessLog — access-log and its stats, provisional: wired at source
	// HEAD, in no changelog entry up to 4.2.14-1.
	CapPBSAccessLog = "4.2.15"
	// CapPBSAPTHistory — apt history, termlog and changelogs, provisional as
	// CapPBSAccessLog.
	CapPBSAPTHistory = "4.2.15"
	// CapPBSJournalFilters — the journal's priority, service, unit, kernel,
	// structured, identifiers and units (4.2.3, "api: journal: adopt
	// proxmox-syslog-api").
	CapPBSJournalFilters = "4.2.3"
	// CapPBSIdentity — GET /nodes/{node}/identity (4.1.10).
	CapPBSIdentity = "4.1.10"
	// CapPBSEncryptionKeys — /config/encryption-keys (4.1.9-1: a new
	// 'encryption-keys' section-config plus CRUD API).
	CapPBSEncryptionKeys = "4.1.9"
	// CapPBSPullMetrics — GET /status/metrics (3.2.8-1).
	CapPBSPullMetrics = "3.2.8"
	// CapPBSRemovableDatastore — removable-datastore and backing-device
	// (3.2.12-1, changelog:1962).
	CapPBSRemovableDatastore = "3.2.12"
)

// IdentityRefusesTarget is the migration rule that needs no uid, as Proxmox's
// bulk migrate applies it: a target known to be older than CapNodeGuestIdentity
// is refused for the guests of a source not known to be older. A node with no
// version is never the refused one (node_identity_unsupported).
func IdentityRefusesTarget(sourceVersion, targetVersion string) bool {
	if !nodeVersionKnown(targetVersion) || NodeVersionAtLeast(targetVersion, CapNodeGuestIdentity) {
		return false
	}
	return !nodeVersionKnown(sourceVersion) || NodeVersionAtLeast(sourceVersion, CapNodeGuestIdentity)
}

// RemoteTunnelRefuses reports whether Proxmox refuses a remote migration before
// it moves anything: a source at CapNodeGuestIdentity or later speaks the tunnel
// version that came with the guest identity (qemu-server 9.2.21, pve-container
// 6.1.25) and refuses an older target ("Remote tunnel endpoint too old, upgrade
// required"). A version that is not known refuses nothing.
func RemoteTunnelRefuses(sourceVersion, targetVersion string) bool {
	return nodeVersionKnown(sourceVersion) && nodeVersionKnown(targetVersion) &&
		NodeVersionAtLeast(sourceVersion, CapNodeGuestIdentity) &&
		!NodeVersionAtLeast(targetVersion, CapNodeGuestIdentity)
}

func nodeVersionKnown(pveVersion string) bool {
	_, _, _, ok := ParseVersion(NodeVersion(pveVersion))
	return ok
}

// NodeVersion reduces what Nexara stores for a node, the pveversion string
// "pve-manager/9.2.20/<build hash>", to "9.2.20". Anything else is returned
// trimmed, as it is (the frontend's nodePVEVersion).
func NodeVersion(pveVersion string) string {
	s := strings.TrimSpace(pveVersion)
	if rest, ok := strings.CutPrefix(s, "pve-manager/"); ok {
		v, _, _ := strings.Cut(rest, "/")
		return v
	}
	return s
}

// NodeVersionAtLeast is VersionAtLeast for a node's stored version, the pve-manager
// package string "pve-manager/9.2.33/<build hash>"; an empty or unreadable one is false.
func NodeVersionAtLeast(pveVersion, minVer string) bool {
	return VersionAtLeast(NodeVersion(pveVersion), minVer)
}

var versionRe = regexp.MustCompile(`^(\d+)(?:\.(\d+))?(?:\.(\d+))?`)

// ParseVersion extracts major.minor.patch from a Proxmox version string such as
// "9.1.2" or "9.1". Missing components default to 0. A trailing build suffix
// (e.g. "9.1.2-3") is ignored. ok is false when the string has no leading
// numeric component.
func ParseVersion(s string) (major, minor, patch int, ok bool) {
	m := versionRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	if m[2] != "" {
		minor, _ = strconv.Atoi(m[2])
	}
	if m[3] != "" {
		patch, _ = strconv.Atoi(m[3])
	}
	return major, minor, patch, true
}

// ReleaseMayHave reports whether a cluster's release ("9.2", no patch) can have
// a capability whose floor names a patch ("9.2.33"): the release is compared
// with the floor's major.minor only, and a node's own version decides the rest.
func ReleaseMayHave(release, floor string) bool {
	major, minor, _, ok := ParseVersion(floor)
	return ok && VersionAtLeast(release, strconv.Itoa(major)+"."+strconv.Itoa(minor))
}

// VersionAtLeast reports whether the Proxmox version current is >= minVer,
// compared leniently across major.minor.patch. An empty or unparseable current
// returns false (fail closed for capability checks).
func VersionAtLeast(current, minVer string) bool {
	ca, cb, cc, ok := ParseVersion(current)
	if !ok {
		return false
	}
	ma, mb, mc, ok := ParseVersion(minVer)
	if !ok {
		return false
	}
	switch {
	case ca != ma:
		return ca > ma
	case cb != mb:
		return cb > mb
	default:
		return cc >= mc
	}
}
