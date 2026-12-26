package api

import (
	"maps"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// buildRegistry declares every migrated endpoint against a fresh registry
// bound to THIS Server's handlers.
//
// It mirrors router.go's nil-gating: setupRoutes skips a legacy block
// whose handler is nil, and a registry endpoint whose Handler were nil
// would panic in Register instead. The stub server every guard test
// builds fills all of them, so the gate never hides a route from the
// guards — see requireAllHandlersStubbed.
func (s *Server) buildRegistry() *Registry {
	reg := NewRegistry()
	if s.vmHandler != nil {
		registerVMEndpoints(reg, s.vmHandler, s.mappingUsageLimiter())
		registerGuestAgentEndpoints(reg, s.vmHandler)
		registerMonitorEndpoints(reg, s.vmHandler, s.guestMonitorLimiter())
		registerVMDiskImportEndpoint(reg, s.vmHandler)
	}
	if s.containerHandler != nil {
		registerContainerEndpoints(reg, s.containerHandler)
	}
	if s.nodeHandler != nil {
		registerNodeEndpoints(reg, s.nodeHandler)
		registerNodeLogEndpoints(reg, s.nodeHandler)
		registerNodeBulkEndpoints(reg, s.nodeHandler)
		registerNodeSystemEndpoints(reg, s.nodeHandler)
		registerNodeFirewallOptionEndpoints(reg, s.nodeHandler)
		registerClusterBulkEndpoints(reg, s.nodeHandler)
	}
	if s.storageHandler != nil {
		registerStorageEndpoints(reg, s.storageHandler)
		registerStorageScanEndpoints(reg, s.storageHandler)
		registerStorageMetaEndpoints(reg, s.storageHandler)
		registerStoragePluginEndpoints(reg, s.storageHandler)
	}
	if s.cephHandler != nil {
		registerCephEndpoints(reg, s.cephHandler)
	}
	if s.haHandler != nil {
		registerHAEndpoints(reg, s.haHandler)
		registerHAMotionEndpoints(reg, s.haHandler)
	}
	if s.drsHandler != nil {
		registerDRSEndpoints(reg, s.drsHandler)
	}
	if s.cveHandler != nil {
		registerCVEEndpoints(reg, s.cveHandler)
	}
	if s.replicationHandler != nil {
		registerReplicationEndpoints(reg, s.replicationHandler)
	}
	if s.migrationHandler != nil {
		registerMigrationEndpoints(reg, s.migrationHandler)
	}
	if s.clusterOptionsHandler != nil {
		registerClusterOptionsEndpoints(reg, s.clusterOptionsHandler)
	}
	if s.guestToolsHandler != nil {
		registerGuestToolsEndpoints(reg, s.guestToolsHandler)
	}
	if s.virtioWinHandler != nil {
		registerVirtioWinEndpoints(reg, s.virtioWinHandler)
	}
	if s.pbsHandler != nil {
		// Its own limiter instance: the check dials an address the caller names.
		registerPBSEndpoints(reg, s.pbsHandler, s.fingerprintFetchLimiter("pbs-check"))
	}
	// AFTER registerPBSEndpoints, so /pbs-servers and /pbs-servers/:id keep
	// the positions they had in router.go — Fiber matches in registration
	// order. It is gated on backupHandler alone, unlike the legacy block,
	// which nested these 19 routes inside the pbsHandler gate as well: they
	// are BackupHandler's, and a Server holding one handler but not the
	// other would have silently dropped them.
	if s.backupHandler != nil {
		registerBackupEndpoints(reg, s.backupHandler, s.backupArchiveRefreshLimiter(), s.backupConfigReadLimiter())
		registerBackupJobDetailEndpoints(reg, s.backupHandler)
		// The PBS areas of the Backup page, one file each, every route under
		// /pbs-servers/:pbs_id: the Snapshots tab's content, sync jobs, verify
		// and prune jobs, and the datastore panel.
		registerPBSContentEndpoints(reg, s.backupHandler)
		registerPBSSyncEndpoints(reg, s.backupHandler)
		registerPBSJobEndpoints(reg, s.backupHandler)
		registerPBSDatastoreEndpoints(reg, s.backupHandler)
		registerFileRestoreEndpoints(reg, s.backupHandler)
		registerPBSHostEndpoints(reg, s.backupHandler)
		registerPBSCertificateEndpoints(reg, s.backupHandler)
		registerPBSAccessEndpoints(reg, s.backupHandler)
		registerPBSDiskEndpoints(reg, s.backupHandler)
		registerPBSSystemEndpoints(reg, s.backupHandler)
		registerPBSNetworkEndpoints(reg, s.backupHandler)
		registerPBSShellEndpoints(reg, s.backupHandler)
		registerPBSS3Endpoints(reg, s.backupHandler)
		registerPBSRemoteEndpoints(reg, s.backupHandler)
		registerPBSEncryptionKeyEndpoints(reg, s.backupHandler)
		registerPBSDatastoreAdminEndpoints(reg, s.backupHandler)
		registerPBSStatusEndpoints(reg, s.backupHandler)
		registerPBSAdminEndpoints(reg, s.backupHandler)
		registerPBSMetricEndpoints(reg, s.backupHandler)
		registerPBSRealmEndpoints(reg, s.backupHandler)
		registerPBSLogEndpoints(reg, s.backupHandler)
		registerPBSNotifyEndpoints(reg, s.backupHandler)
	}
	if s.vmImportHandler != nil {
		registerVMImportEndpoints(reg, s.vmImportHandler)
	}
	if s.reportHandler != nil {
		registerReportEndpoints(reg, s.reportHandler)
	}
	if s.veeamHandler != nil {
		// ONE limiter instance per group, shared across the routes that carry
		// it, exactly as the legacy block built them: separate instances hold
		// separate stores, which would silently multiply the budget each one
		// exists to cap. See veeamConnectLimiter in middleware.go.
		registerVeeamEndpoints(reg, s.veeamHandler, s.veeamConnectLimiter(), s.veeamControlLimiter())
	}
	if s.nutHandler != nil {
		// One connect limiter shared by every route that dials a NUT server.
		registerUPSEndpoints(reg, s.nutHandler, s.nutConnectLimiter(), s.upsCommandLimiter())
	}
	if s.alertHandler != nil {
		registerAlertEndpoints(reg, s.alertHandler)
	}
	if s.accessHandler != nil {
		registerAccessEndpoints(reg, s.accessHandler)
	}
	if s.acmeHandler != nil {
		registerACMEEndpoints(reg, s.acmeHandler)
	}
	if s.rollingUpdateHandler != nil {
		registerRollingUpdateEndpoints(reg, s.rollingUpdateHandler)
	}
	if s.rbacHandler != nil {
		registerRBACEndpoints(reg, s.rbacHandler)
	}
	if s.userHandler != nil {
		registerUserEndpoints(reg, s.userHandler)
	}
	if s.portalHandler != nil {
		registerPortalEndpoints(reg, s.portalHandler)
	}
	if s.portalPowerHandler != nil {
		registerPortalPowerEndpoints(reg, s.portalPowerHandler, s.portalPowerLimiter(), s.portalAddressLimiter())
	}
	if s.portalActivityHandler != nil || s.portalPasswordHandler != nil {
		registerPortalActivityEndpoints(reg, s.portalActivityHandler, s.portalPasswordHandler, s.portalUserLimiter("portal-password"))
	}
	if s.portalSnapshotHandler != nil {
		registerPortalSnapshotEndpoints(reg, s.portalSnapshotHandler, s.portalSnapshotLimiter(), s.portalSnapshotActionLimiter())
	}
	if s.portalAdminHandler != nil {
		registerPortalAdminEndpoints(reg, s.portalAdminHandler)
	}
	if s.portalStaffHandler != nil {
		registerPortalStaffEndpoints(reg, s.portalStaffHandler)
	}
	if s.portalConsoleHandler != nil {
		registerPortalConsoleEndpoints(reg, s.portalConsoleHandler, s.portalConsoleLimiter(), s.portalUserLimiter("portal-socket"))
	}
	if s.portalPeopleHandler != nil {
		registerPortalPeopleEndpoints(reg, s.portalPeopleHandler)
	}
	if s.portalBackupHandler != nil {
		registerPortalBackupEndpoints(reg, s.portalBackupHandler)
	}
	listLimiter := s.portalUserLimiter("portal-backups") // the listing and the schedule's read share one bucket
	if s.portalBackupList != nil {
		registerPortalBackupListEndpoint(reg, s.portalBackupList, listLimiter)
	}
	if s.portalRestoreStaff != nil {
		registerPortalRestoreStaffEndpoints(reg, s.portalRestoreStaff)
	}
	if s.portalRestoreHandler != nil {
		registerPortalRestoreEndpoints(reg, s.portalRestoreHandler, s.portalRestoreLimiter())
	}
	if s.portalBackupMade != nil {
		registerPortalBackupMadeEndpoints(reg, s.portalBackupMade, s.portalBackupLimiter(), listLimiter)
	}
	if s.passwordSetupHandler != nil {
		registerPasswordSetupEndpoints(reg, s.passwordSetupHandler)
	}
	if s.apiKeyHandler != nil {
		registerAPIKeyEndpoints(reg, s.apiKeyHandler)
	}
	if s.ldapHandler != nil {
		registerLDAPEndpoints(reg, s.ldapHandler)
	}
	if s.oidcHandler != nil {
		registerOIDCEndpoints(reg, s.oidcHandler)
	}
	if s.totpHandler != nil {
		registerTOTPEndpoints(reg, s.totpHandler)
	}
	if s.authHandler != nil {
		// Two limiter instances, one per route: ending one session and ending every
		// session are different budgets (see sessionRevokeLimiter).
		registerAuthEndpoints(reg, s.authHandler, s.logoutAllLimiter(), s.sessionRevokeLimiter())
	}
	if s.networkHandler != nil {
		// One handler, four declaration files: see the file comment in
		// registry_networks.go for the split.
		registerNetworkInterfaceEndpoints(reg, s.networkHandler)
		registerFirewallEndpoints(reg, s.networkHandler)
		registerSDNEndpoints(reg, s.networkHandler)
		registerFirewallTemplateEndpoints(reg, s.networkHandler)
	}
	if s.metricsHandler != nil {
		registerMetricsEndpoints(reg, s.metricsHandler)
	}
	if s.poolHandler != nil {
		registerPoolEndpoints(reg, s.poolHandler)
	}
	if s.aptRepositoryHandler != nil {
		registerAptRepositoryEndpoints(reg, s.aptRepositoryHandler)
	}
	if s.metricServerHandler != nil {
		registerMetricServerEndpoints(reg, s.metricServerHandler)
	}
	if s.notifyHandler != nil {
		registerNotifyEndpoints(reg, s.notifyHandler)
	}
	if s.scheduleHandler != nil {
		registerScheduleEndpoints(reg, s.scheduleHandler)
	}
	if s.searchHandler != nil {
		registerSearchEndpoints(reg, s.searchHandler)
	}
	if s.guestSnapshotHandler != nil {
		registerGuestSnapshotEndpoints(reg, s.guestSnapshotHandler)
	}
	if s.nodeHandler != nil && s.vmHandler != nil && s.containerHandler != nil {
		registerRRDEndpoints(reg, s.nodeHandler, s.vmHandler, s.containerHandler)
	}
	if s.favoritesHandler != nil {
		registerFavoritesEndpoints(reg, s.favoritesHandler)
	}
	if s.vmFoldersHandler != nil {
		registerVMFolderEndpoints(reg, s.vmFoldersHandler)
	}
	if s.notificationDLQHandler != nil {
		registerNotificationDLQEndpoints(reg, s.notificationDLQHandler)
	}
	if s.taskHandler != nil {
		registerTaskEndpoints(reg, s.taskHandler)
	}
	if s.auditHandler != nil {
		registerAuditEndpoints(reg, s.auditHandler)
	}
	if s.historyHandler != nil {
		registerHistoryEndpoints(reg, s.historyHandler)
	}
	if s.settingsHandler != nil {
		registerSettingsEndpoints(reg, s.settingsHandler)
	}
	if s.supportHandler != nil {
		registerSupportEndpoints(reg, s.supportHandler, s.downloadTickets != nil, s.uiCrashLimiter())
	}
	if s.trustedCAHandler != nil {
		registerTrustedCAEndpoints(reg, s.trustedCAHandler)
	}
	if s.clusterHandler != nil {
		// THREE limiter instances, exactly as the legacy block built them.
		// fingerprintFetchLimiter returns a NEW limiter, with a bucket of its own,
		// on every call, and the legacy block called it twice, so fetch-fingerprint
		// and verify-certificate each have their own 30/min budget (the bucket name
		// keeps them apart in Redis too). Passing one instance to both would halve the budget for a
		// caller who uses both — a live rate-limit change, not a migration. See
		// registerClusterEndpoints, and contrast registerVeeamEndpoints, whose
		// legacy block built ONE instance and therefore shares one.
		registerClusterEndpoints(reg, s.clusterHandler,
			s.clusterCreateLimiter(), s.fingerprintFetchLimiter("fetch-fingerprint"), s.fingerprintFetchLimiter("verify-certificate"))
	}
	if s.changelogHandler != nil {
		registerChangelogEndpoints(reg, s.changelogHandler)
	}
	if s.downloadTickets != nil {
		registerDownloadEndpoints(reg, s.downloadTickets)
	}
	// Not gated on a handler: the version probe is a method on the Server
	// itself. See registerVersionEndpoint.
	registerVersionEndpoint(reg, s)
	return reg
}

// clusterScope is the path prefix every cluster-scoped route hangs off.
// :cluster_id is the FIRST path parameter on purpose — see namesACluster
// in permissions.go, which refuses a cluster-scoped Check that cannot
// resolve the cluster the route acts on.
const clusterScope = pathPrefix + "clusters/:cluster_id"

// clusterCheck is the shorthand for the shape almost every route here
// has: one action on one resource, resolved against the cluster in the
// path.
func clusterCheck(action, resource string) Permissions {
	return Permissions{Check: &Check{Action: action, Resource: resource, Scope: ScopeCluster}}
}

// globalCheck is clusterCheck for a route whose subject is the INSTALL
// rather than one cluster — the virtio-win catalog and its download
// source, which every cluster shares.
//
// It is a separate helper rather than a scope argument on clusterCheck so
// that "this route needs an instance-wide grant" is a deliberate word at
// the call site: ScopeGlobal short-circuits the per-cluster grant lookup
// (internal/auth/rbac.go), so writing it by accident on a cluster-scoped
// route would refuse every operator who holds the permission on exactly
// the cluster they are acting on.
func globalCheck(action, resource string) Permissions {
	return Permissions{Check: &Check{Action: action, Resource: resource, Scope: ScopeGlobal}}
}

// withParams merges extra into base, so a route can state its own
// parameters without repeating the path parameters every route in its
// family carries. base is never mutated.
func withParams(base, extra apischema.Properties) apischema.Properties {
	out := make(apischema.Properties, len(base)+len(extra))
	maps.Copy(out, base)
	maps.Copy(out, extra)
	return out
}

// clusterParams is the path parameter a cluster-scoped route carries.
func clusterParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
	}, extra)
}

// vmParams is the two path parameters every per-VM route carries.
func vmParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"vm_id":      apischema.StdOption("vm-id"),
	}, extra)
}

// nodeParams is the pair a per-node route carries. node_name is the
// Proxmox node NAME, not Nexara's node row id — the two are different
// identifiers and the routes below are the ones that take the former.
//
// Declaring it is also what makes the registry refuse, with 404, a node
// the cluster's nodes table does not hold, before the handler runs: every
// node-name parameter in a URL is checked (Endpoint.urlNodeParams, serve).
func nodeParams(extra apischema.Properties) apischema.Properties {
	return withParams(apischema.Properties{
		"cluster_id": apischema.StdOption("cluster-id"),
		"node_name":  apischema.StdOption("node-name"),
	}, extra)
}

// snapshotNameParam is the snapshot name as a PATH parameter, on the
// routes that act on a snapshot that already exists.
//
// It is deliberately looser than the pve-configid format the CREATE body
// uses, because its job is to ADDRESS whatever exists rather than to
// restate a create rule: Proxmox is the authority on whether that snapshot
// is there, and a second refusal here could only turn "no such snapshot"
// into a 400 the caller cannot act on, or make an object Nexara did not
// create undeletable through Nexara.
//
// "Looser" means the LENGTH and the two-character minimum, and nothing
// else. The Pattern below is the first of two layers that make this safe to
// interpolate into a Proxmox path: it admits letters, digits, '-' and '_'
// only, so no separator, dot or percent can reach the URL through it.
// Escaping is not a substitute for either layer: the four snapshot methods
// url.PathEscape the name, which does turn a "%" into "%25" — so
// "%2e%2e%2f" reaches Proxmox as a literal name — but leaves a bare "." or
// ".." alone, and those resolve upward wherever a proxy in front of pveproxy
// normalises the path (pveproxy itself takes them literally; see
// proxmox.validatePathSegment).
// The second layer is the client's own validatePathSegment (client.go),
// which the snapshot methods in client_guests.go call ("Addressing an
// existing snapshot"). Dropping the Pattern in the name of being permissive
// would leave that as the only refusal: still a refusal, but a 400 that no
// longer names snap_name, reached only after the handler has loaded the
// guest.
// TestSnapshotNameParamRefusesTraversal sends "%2e%2e%2f" and the rest at
// all four routes and fails the moment one of them reaches a handler, and
// TestContainerSnapshotNameRules fails if the Pattern goes missing at all.
//
// The one-character allowance is NOT because upstream permits one:
// $CONFIGID_RE is `[a-z][a-z0-9_-]+` — a letter then ONE OR MORE, so
// upstream's minimum is two as well. Nothing in Proxmox takes a
// single-character configid: pve-ha-group-id and pve-ha-rule-id
// (pve-ha-manager src/PVE/HA/Tools.pm) are the bare format with no
// override, so the HA rules that share this pattern have the same minimum
// the snapshot ones do. The catalogue's pve-configid-existing entry once
// justified the one-character allowance by saying PROXMOX accepts one —
// backwards, and contradicting its own UpstreamRule on the line above. That
// has been corrected: the entry now states that THIS rule accepts one where
// Proxmox requires two, which is the true direction and the same conclusion.
//
// The 128 is a path-segment bound and nothing more. It is NOT a claim that
// a longer snapshot is reachable: PVE's own delete and rollback take the
// pve-snapshot-name standard option too, so upstream caps them at 40 as
// well (see handlers.SnapshotMaxNameLen) and a 41-character snapshot could
// not be addressed through the Proxmox API whatever Nexara declares here.
// The cap stays generous because it is not this parameter's business to
// re-state whatever limit the Proxmox of the day enforced when the
// snapshot was taken — a second refusal here would only turn upstream's
// clear error into our vaguer one.
//
// The rule is the catalogue's pve-configid-existing, shared with
// haConfigIDParam (registry_ha.go) — looser than pve-configid by that one
// character, for the addressing reason above rather than the upstream one
// the paragraph corrects. It is a Pattern and not a Format on purpose —
// see the guard in the container snapshot tests.
var snapshotNameParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("pve-configid-existing"),
	MaxLength:   apischema.Ptr(128),
	Typetext:    "<name>",
	Description: "Snapshot name.",
}

// migrateBWLimitParam is both migrate routes' bwlimit, sent whenever given.
func migrateBWLimitParam() apischema.Property {
	return apischema.Property{
		Type:     apischema.Integer,
		Optional: true,
		Minimum:  apischema.Ptr(0.0),
		Typetext: "<integer> (KiB/s)",
		Description: "Override the migration's bandwidth limit, in place of the datacenter's or the storage's " +
			"migrate limit. 0 asks for none, which Proxmox grants only to a token that may change those limits; " +
			"0, or a value above the lowest migration limit the cluster configures (on the datacenter or a " +
			"storage), also needs manage:cluster. " +
			"An HA-managed guest's migration drops it.",
	}
}

// guestFeatureParams are both guest kinds' feature check parameters.
func guestFeatureParams() apischema.Properties {
	snap := cloneSnapshotParam()
	snap.Description = "Check the feature in this snapshot rather than the current state."
	return apischema.Properties{
		"feature": {
			Type: apischema.String,
			// Cloned, as the power routes' enums are: Property.Enum is only
			// deep-copied on the StdOption path.
			Enum:        slices.Clone(proxmox.GuestFeatures),
			Typetext:    "<snapshot|clone|copy>",
			Description: "The feature: snapshot, clone (a linked clone) or copy (a full clone).",
		},
		"snapname": snap,
	}
}

// snapshotDeleteParams are both guest kinds' snapshot delete parameters: the
// name, and Proxmox's force as a query flag.
func snapshotDeleteParams() apischema.Properties {
	return apischema.Properties{
		"snap_name": snapshotNameParam,
		"force": optFlag("Remove the snapshot from the configuration even if deleting its disk snapshots " +
			"fails. Proxmox then skips its replication check too."),
	}
}

// snapshotRollbackParams are both guest kinds' rollback parameters; a VM's
// route adds sync_time_on_resume.
func snapshotRollbackParams(start string) apischema.Properties {
	return apischema.Properties{"snap_name": snapshotNameParam, "start": optFlag(start)}
}

// These endpoints have always read the EMPTY STRING as "leave it unset":
// the clone dialog sends storage:"" for a linked clone, and the pool
// selector sends pool:"" to remove a guest from its pool. apischema
// treats "" as a value the caller SUPPLIED rather than as an absent one
// (see present() in validate.go), and every registered format rejects it,
// so an optional parameter with that sentinel has to spell its rule as a
// pattern instead of borrowing a standard option's format. Tightening it
// to the format would turn a working request into a 400 — and would do it
// to every external consumer at once, not just to our own dialog.
//
// Each of the three is DERIVED in the catalogue from the very rule it is
// the sentinel twin of — node-name, storage-id and pve-poolid — rather than
// hand-written beside it. That is what keeps the twin honest: these were
// three transcriptions of rules defined elsewhere, and a transcription only
// has to be corrected once to be wrong. pve-poolid is the one that proves
// it: the segment charset really does allow a leading dot or dash, and
// pools really do nest up to three levels ("infra/prod/db"), so the
// tidier-looking `^[A-Za-z0-9][A-Za-z0-9._-]*$` a reader invents instead
// would 400 pool names Proxmox itself accepts and this API has always
// forwarded.
var (
	emptyOrNodeName  = apischema.Rule("node-name-or-empty")
	emptyOrStorageID = apischema.Rule("storage-id-or-empty")
	emptyOrPoolID    = apischema.Rule("pve-poolid-or-empty")
)

// optPoolID is the `pool` body parameter, wherever a request names a
// Proxmox resource pool.
//
// What the pattern is for is the ERROR, not safety. On SetVMPool the value
// becomes a path segment — "/pools/" + url.PathEscape(pool)
// (internal/proxmox/client_admin.go) — and pve-poolid admits "." and "..",
// which PathEscape leaves alone. pveproxy would take them literally, as pool
// names (see proxmox.validatePathSegment), but a normalising proxy in front of
// it resolves them upward: "." is the /pools collection itself, ".." the API
// root. What keeps those out is the client's own validatePathSegment on that
// path (client_admin.go), not this rule; do not delete that guard on the
// belief that a body field cannot traverse. What the rule adds is the 400:
// without it junk was forwarded to Proxmox and came back a 502 quoting a URL
// the caller never wrote ("Method 'PUT /pools/has spaces!' not implemented")
// instead of an error naming the field.
//
// So the rule is deliberately PVE's own (emptyOrPoolID) rather than a
// stricter one of our invention: a schema that rejects ids Proxmox accepts
// turns a working request into a 400, which is a worse bug than the one
// being fixed.
//
// MaxLength matches poolIDParam's 100 for the same reason — Nexara can
// create a 100-character pool through POST /pools, and a 64-cap here would
// leave it unassignable.
//
// A NESTED id ("infra/prod") is valid to PVE and passes this schema. SetVMPool
// moves the guest with PVE 8.1's "PUT /pools" (poolid as a form field), which
// carries it; a cluster older than 8.1 still uses the legacy "/pools/{poolid}"
// path form, which cannot, and answers a local 400 naming the separator.
func optPoolID(description string) apischema.Property {
	p := optString(100, "<pool>", description)
	p.Pattern = emptyOrPoolID
	return p
}

// cloneParams are the body parameters shared by clone and
// clone-to-template, which take the same Proxmox call.
func cloneParams() apischema.Properties {
	return apischema.Properties{
		"new_id": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(999999999.0),
			Typetext:    "<integer>",
			Description: "VMID for the new guest.",
		},
		"name": {
			Type:        apischema.String,
			Optional:    true,
			MaxLength:   apischema.Ptr(255),
			Typetext:    "<string>",
			Description: "Name for the new guest. Proxmox names the clone after the source when omitted.",
		},
		"target": {
			Type:        apischema.String,
			Optional:    true,
			Pattern:     emptyOrNodeName,
			MaxLength:   apischema.Ptr(63),
			Typetext:    "<name>",
			Description: "Node to place the clone on. Empty or omitted keeps it on the source node.",
		},
		"full": optFlag("Make a full copy rather than a linked clone."),
		"storage": {
			Type:        apischema.String,
			Optional:    true,
			Pattern:     emptyOrStorageID,
			MaxLength:   apischema.Ptr(100),
			Typetext:    "<storage>",
			Description: "Storage for the clone's disks. Empty or omitted lets Proxmox choose.",
		},
		// Proxmox checks VM.Allocate on the pool itself, so no manage:pool.
		"pool":        optPoolID("Resource pool to add the new guest to. Empty or omitted adds it to none."),
		"description": optString(8192, "<string>", "Notes for the new guest."),
		"bwlimit": {
			Type:     apischema.Integer,
			Optional: true,
			Minimum:  apischema.Ptr(0.0),
			Typetext: "<integer> (KiB/s)",
			Description: "Cap the disk copy's bandwidth in KiB/s, in place of the clone limit of the datacenter " +
				"or storage; 0 is no limit. 0, or a value above the lowest clone limit configured on the cluster, " +
				"needs manage:storage on the cluster.",
		},
	}
}

// vmCloneOptions are the clone parameters only a VM's routes take: a
// container's snapname is declared with its routes (registry_containers.go).
func vmCloneOptions() apischema.Properties {
	snap := cloneSnapshotParam()
	snap.Description = "Clone from this snapshot instead of the current state."
	return apischema.Properties{
		"snapname": snap,
		"format": imageFormatParam("Disk format of a full clone's disks: raw, qcow2 or vmdk; empty or omitted " +
			"lets the storage decide. Proxmox refuses it for a linked clone."),
	}
}

// imageFormatParam is the optional disk image format.
//
// It carries no Enum, and that is deliberate rather than an omission:
// three of the four callers send format:"" for "let the storage decide",
// which an Enum would reject, and proxmox.ValidImageFormat already
// enforces the vocabulary at the choke point every one of these routes
// passes through (DiskMoveSpec.Validate, DiskAttachParams.Validate). A
// second copy here would be one that drifts and one that has to grow a
// sentinel member to stay correct.
func imageFormatParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Optional:    true,
		MaxLength:   apischema.Ptr(16),
		Typetext:    "<qcow2|raw|vmdk>",
		Description: description,
	}
}

// optFlag is an optional boolean that defaults to false, which is how
// every flag on these endpoints is spelled: omitting it means "no".
//
// The Default is stated rather than left implicit even though false is
// also the zero value, because the declaration IS the documentation and
// "what happens if I leave this out" is the question it has to answer.
// Anything whose omission must stay distinguishable from an explicit
// false takes optTristateBool instead — see its doc comment.
func optFlag(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Boolean,
		Optional:    true,
		Default:     false,
		Typetext:    "<boolean>",
		Description: description,
	}
}

// destroyFlagParams are the two optional query flags of a VM or container
// destroy, the checkboxes of Proxmox's remove window. The handler reads them
// with OptBool, so only a flag the caller sent reaches Proxmox.
func destroyFlagParams() apischema.Properties {
	return apischema.Properties{
		"purge":                      optFlag("Also remove the guest from replication, HA and backup jobs. Proxmox refuses to destroy an HA-managed or replicated guest without it."),
		"destroy_unreferenced_disks": optFlag("Also delete disks the guest owns on any storage but its configuration no longer references."),
	}
}

// bothGuestKindsReason is the Deferred justification shared by the two
// routes that act on either guest kind through one /vms/ path.
//
// Both branch on the loaded row's Type and call the LXC client method for
// a container, so the RESOURCE half of the permission is not knowable
// until the guest has been read — which is after any middleware would
// have run. The handlers check manage:vm first and then, for a container,
// manage:container as well (requireGuestKindPerm in handlers/vms.go);
// registryEnforcementGaps holds them to reaching a real permission leaf.
const bothGuestKindsReason = "the resource depends on the guest's type, which is only known once the row is " +
	"loaded: a container converted through this route needs manage:container as well as manage:vm " +
	"(see requireGuestKindPerm)"

// registerVMEndpoints declares the VM, task, node-hardware and resource
// pool routes served by VMHandler.
//
// Every one of them is the uniform shape the legacy handlers had —
// resolve the cluster from the path, then one static
// requireClusterPerm — so all but two declare a plain Check and the
// hand-placed call is gone from the handler body.
//
// The two exceptions are convert-to-template and clone-to-template, which
// serve BOTH guest kinds through a /vms/ path and pick the client method
// off the loaded row's Type. Their resource is not knowable before the
// lookup, so they are Deferred and keep their checks in the handler — see
// bothGuestKindsReason. None is Advisory: none of these filters a listing
// through accessibleClusters instead of gating it.
func registerVMEndpoints(reg *Registry, h *handlers.VMHandler, mappingUsageLimiter fiber.Handler) {
	registerVMSnapshotConfigEndpoints(reg, h)
	// ── Virtual machines ──────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/vms",
		Description: "List every VM Nexara has collected for this cluster.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListByCluster,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        clusterScope + "/vms",
		Description: "Create a VM on a named node.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters:  clusterParams(createVMParams()),
		Handler:     h.CreateVM,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id",
		Description: "Get one VM's collected inventory row. A guest here and in the lists carries uid and rtime, " +
			"Proxmox VE 9.3's guest identity: the uid Proxmox keeps across restores and migrations, and when the " +
			"guest got it in this cluster (milliseconds since the epoch); empty and 0 until reported.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetVM,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   clusterScope + "/vms/:vm_id",
		Description: "Destroy a VM and its disks. Irreversible. The audit row records the flags and lists in volumes " +
			"the storage volumes the VM's configuration held that it owned, which Proxmox frees with it (read " +
			"before the destroy; volumes_unknown is true when the configuration could not be read).",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("delete", "vm"),
		Parameters:  vmParams(destroyFlagParams()),
		Handler:     h.DestroyVM,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        clusterScope + "/vms/:vm_id/status",
		Description: "Change a VM's power state. An option sent with an action it does not apply to answers 400.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("execute", "vm"),
		Parameters: vmParams(apischema.Properties{
			"action": {
				Type: apischema.String,
				// Cloned rather than aliased: Property.Enum is only
				// deep-copied on the StdOption path, so sharing the
				// package-level slice would give every Server's schema the
				// same backing array.
				Enum:     slices.Clone(handlers.VMStatusActions),
				Typetext: "<start|stop|shutdown|reboot|reset|suspend|hibernate|resume>",
				Description: "Power action to dispatch. hibernate suspends the VM to disk, as Proxmox's " +
					"Hibernate does: its memory is saved and it stops, and a start resumes it.",
			},
			// Each is for the actions handlers' vmPowerOptionActions names; given
			// with another, the request is refused.
			"overrule_shutdown": optTristateBool("Stop only: abort the VM's running shutdown tasks first. Needs " +
				"Proxmox VE " + proxmox.CapNodeStopOverruleShutdown + " or newer on the VM's node; 400 otherwise. " +
				"Proxmox refuses it for an HA-managed VM."),
			"force_stop": optTristateBool("Shutdown only: stop the VM if it has not shut down when the timeout ends."),
			"timeout": {
				Type:     apischema.Integer,
				Optional: true,
				Minimum:  apischema.Ptr(0.0),
				Typetext: "<integer> (seconds)",
				Description: "Stop, shutdown and reboot only: how long Proxmox waits for the VM to stop " +
					"(on a stop, for its QEMU process to end).",
			},
			"state_storage": func() apischema.Property {
				p := apischema.StdOption("storage-id").AsOptional()
				p.Description = "Hibernate only: the storage for the VM's saved state. Proxmox picks one when omitted."
				return p
			}(),
		}),
		Handler: h.PerformAction,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/clone",
		Description: "Clone a VM, full or linked. Without full, Proxmox makes a template's clone linked and any other " +
			"VM's full. Proxmox refuses storage and format for a linked clone. A bwlimit of 0, or one above the " +
			"lowest clone limit configured on the cluster, also needs manage:storage.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters:  vmParams(withParams(cloneParams(), vmCloneOptions())),
		Handler:     h.CloneVM,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/convert-to-template",
		// The permission requirement is stated in the DESCRIPTION because
		// the Permissions field has no vocabulary for "and, if it is a
		// container, also" — a Deferred route renders as the bare word
		// "deferred", and an operator building a role would be told
		// nothing. The route's endpointMeta entry carried the same
		// sentence for the same reason; now that the declaration is what
		// the docs render, it has to carry it instead.
		Description: "Convert a stopped VM or container into a template. Irreversible in Proxmox. " +
			"Requires manage:vm, and manage:container as well when the guest is a container.",
		Group:       "Virtual Machines",
		Permissions: Permissions{Deferred: bothGuestKindsReason},
		Parameters:  vmParams(nil),
		Handler:     h.ConvertToTemplate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/clone-to-template",
		// See convert-to-template above for why the permission is spelled
		// out here rather than left to the Permissions field.
		Description: "Clone a guest and convert the clone into a template once it settles. " +
			"Requires manage:vm, and manage:container as well when the guest is a container; a bwlimit of 0, or " +
			"one above the lowest clone limit configured on the cluster, needs manage:storage too.",
		Group:       "Virtual Machines",
		Permissions: Permissions{Deferred: bothGuestKindsReason},
		Parameters:  vmParams(withParams(cloneParams(), vmCloneOptions())),
		Handler:     h.CloneToTemplate,
		NodesCheckedByHandler: map[string]string{
			"target": "checked against the path's cluster after requireClusterPerm, since the permission is Deferred",
		},
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/migrate",
		Description: "Migrate a VM to another node in the same cluster. A running VM's local disks move with it " +
			"(with-local-disks), as in Proxmox's Migrate window. An HA-managed VM's migration passes on only " +
			"skip_config_check and with_conntrack_state. A bwlimit of 0, or one above the lowest migration limit " +
			"the cluster configures (on the datacenter or a storage), also needs manage:cluster.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("execute", "vm"),
		Parameters: vmParams(apischema.Properties{
			"target": requiredNode("Node to migrate onto."),
			"online": optFlag("Migrate without stopping the guest."),
			"target_storage": {
				Type:      apischema.String,
				Optional:  true,
				Pattern:   emptyOrStorageID,
				MaxLength: apischema.Ptr(100),
				Typetext:  "<storage>",
				Description: "Storage on the target node for a running VM's local disks. Used only when the VM " +
					"runs and has any; empty or omitted keeps each disk on a storage of the same name.",
			},
			"bwlimit": migrateBWLimitParam(),
			"with_conntrack_state": optFlag("Migrate a running VM's conntrack entries, so its open connections " +
				"survive. Needs Proxmox VE 9.0 or later on both nodes; 400 otherwise."),
			"skip_config_check": optFlag("Skip Proxmox's check that the target node can parse the VM's config; " +
				"an outdated target may then drop settings it cannot parse. Needs Proxmox VE 9.2.33 or later on " +
				"the source node; 400 otherwise."),
		}),
		Handler: h.MigrateVM,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/migrate",
		Description: "Read what a migration of the VM would meet, from Proxmox's migration preconditions: " +
			"whether it runs, its volumes on storage that is not shared, whether a migration now moves " +
			"local disks, and why each node Proxmox refuses is refused. Answers running, local_disks (volid, cdrom, " +
			"unused, vmstate), moves_local_disks and not_allowed_nodes, per node the reasons Proxmox gives: " +
			"unavailable_storages, unavailable_resources, blocking_ha_resources (sid, cause) and, on Proxmox VE 9.3, " +
			"guest_identity_unsupported (version, required_version). Also allowed_nodes, the nodes Proxmox's " +
			"Migrate window offers a stopped VM: a node in not_allowed_nodes that is not in it is refused even " +
			"when no reason above is given.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetVMMigratePreconditions,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/vms/:vm_id/agent",
		Description: "Read the guest agent's reported OS, hostname and network interfaces. Answers running=false when no agent responds.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetGuestAgentInfo,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/vms/:vm_id/block-jobs",
		Description: "Read a running VM's QEMU block jobs (disk mirrors, snapshot streams and commits, backups) from its monitor, with progress and speed limit. Answers running=false when the VM is not running, and refuses a container. Lines QEMU prints in a shape Nexara does not know come back verbatim in unparsed.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetBlockJobs,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        clusterScope + "/vms/:vm_id/media",
		Description: "Mount an ISO on the VM's CD/DVD drive, or eject it with volid=none. With several CD/DVD drives, name one with device (409 otherwise). The cloud-init drive and disks are never used; with no CD/DVD drive a mount creates one on ide2 only if ide2 is free (409 otherwise).",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("execute", "vm"),
		Parameters: vmParams(apischema.Properties{
			// An ISO or nothing: any other volume the token can read (another
			// guest's disk, an import source's) would reach the guest as a CD,
			// and a comma would carry drive options into the CD-ROM line.
			"volid": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(512),
				Pattern:     `^(none|` + handlers.ISOVolumePattern + `)$`,
				Typetext:    "<storage>:iso/<file>|none",
				Description: `Volume id of the ISO ("store01:iso/debian.iso"), or "none" to eject. Any other volume, or a comma, is refused with 400.`,
			},
			"device": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(8),
				Pattern:     `^(ide[0-3]|sata[0-5]|scsi(30|[12]?[0-9]))$`,
				Typetext:    "<drive key>",
				Description: `Optional drive key ("ide2"): an existing CD/DVD drive or a free slot. A disk or the cloud-init drive answers 409.`,
			},
		}),
		Handler: h.ChangeMedia,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/vms/:vm_id/pool",
		Description: "Move a guest into a Proxmox resource pool, or out of its current one with an empty pool. On " +
			"Proxmox 8.1 or newer, or a version not yet known, the move is one request and accepts a nested pool id " +
			"(a/b); older clusters make two calls and cannot take a nested id.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "pool"),
		Parameters: vmParams(apischema.Properties{
			// A pattern rather than a format: the EMPTY string is the
			// meaningful value that removes the guest from its pool, and
			// every format in the registry rejects it. On a cluster older
			// than PVE 8.1 this is also the route whose value becomes a
			// Proxmox path segment — see optPoolID.
			"pool": optPoolID("Target pool id. An empty value removes the guest from its current pool."),
		}),
		Handler: h.SetVMPool,
	})

	// ── Configuration ─────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/config",
		Description: "Read a VM's live Proxmox configuration. Without manage:vm the digest is left out: it is the " +
			"hash of the whole file, which can hold a guest's cloud-init password, so a guess at it could be tested against it.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetVMConfig,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/pending",
		Description: "Read a VM's configuration keys with their pending changes, as Proxmox's Hardware tab shows " +
			"them: each key's current value, the value queued until the VM next starts (pending), and delete 1 " +
			"(2 when forced) for a key queued for removal. The config read carries the digest; this does not. " +
			"A pending change is reverted through the config write's revert key.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetVMPending,
	})
	// The mapping sentence in the Description is a decision, not an oversight
	// (operator, 2026-09-27): Proxmox gates a mapped device on Mapping.Use per
	// mapping, but Nexara's one token holds it for every mapping, and Nexara's
	// RBAC is cluster-wide throughout (manage:storage is every storage). So it
	// is stated rather than gated.
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/vms/:vm_id/config",
		Description: "Write Proxmox configuration keys on a VM. The write goes out with the cluster's API token, " +
			"so manage:vm here can attach any resource mapping that token can use — a USB or PCI device " +
			"(usbN or hostpciN mapping=<id>) or a VirtioFS directory; Nexara has no per-mapping permission. " +
			"A drive value carrying import-from is refused with 400: a new guest from an import goes through " +
			"POST /api/v1/clusters/:cluster_id/vm-imports, a disk of this VM through " +
			"POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/import. So is a drive naming a volume the VM does not have " +
			"(another guest's disk, a container's, an import source's), which the token could attach: a new " +
			"volume, an ISO, none or a volume the VM's configuration names already are accepted, and 502 answers " +
			"when that configuration cannot be read first. A CD-ROM line naming an ISO is hardware configuration " +
			"here, as Proxmox's VM.Config.CDROM is a configuration privilege; the media route offers the same to execute:vm. " +
			"A digest in fields that the configuration no longer has answers 409 and writes nothing.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters: vmParams(apischema.Properties{
			"fields": {
				Type:        apischema.Object,
				Typetext:    "<object>",
				Description: "Proxmox config keys to set, as a flat object of string values.",
			},
		}),
		Handler: h.SetVMConfig,
	})

	// ── Snapshots ─────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/snapshot-capability",
		Description: "Report whether this VM's disks support snapshots (supported), and which volumes block it if not " +
			"(blocking_volumes).",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetSnapshotCapability,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/feature",
		Description: "Ask Proxmox whether the VM has a feature, in its current state or a snapshot, as its Clone " +
			"window does: has_feature, and for clone and copy nodes, those that hold the VM's storages and keep " +
			"its identity.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(guestFeatureParams()),
		Handler:     h.GetFeature,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/vms/:vm_id/snapshots",
		Description: "List a VM's snapshots, excluding the synthetic \"current\" row.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.ListSnapshots,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodPost,
		Path:        clusterScope + "/vms/:vm_id/snapshots",
		Description: "Take a snapshot of a VM, optionally including its RAM.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("execute", "vm"),
		Parameters: vmParams(apischema.Properties{
			// The 40 is NOT this format's bound and must not be "corrected"
			// to 128 to match it. pve-configid allows 2 to 128 (Proxmox's
			// own $CONFIGID_RE states no maximum at all); 40 is the
			// narrower cap Proxmox puts on SNAPSHOT names specifically, via
			// the pve-snapshot-name standard option that every upstream
			// snapname parameter uses. handlers.SnapshotMaxNameLen carries
			// the citation, and is referenced rather than restated so the
			// declaration and the handler cannot end up stating different
			// numbers.
			//
			// An earlier pass concluded no MaxLength should be declared
			// here at all, on the grounds that it would put an unverified
			// Nexara bound in a second place. Both halves of that turned
			// out wrong: the docs payload now publishes the rule TEXT, so
			// omitting the bound publishes "2 to 128 characters" for a
			// route that answers 400 at 41 — and the bound was never
			// Nexara's to begin with.
			//
			// The description spells "pending" out as case-insensitive
			// because it is: PVE compares it with lc(), so "Pending" is
			// refused too, and prose naming only the lowercase form would
			// leave a caller unable to predict that 400. "current" really is
			// exact-match upstream, so "Current" is accepted.
			"snap_name": {
				Type:   apischema.String,
				Format: "pve-configid",
				// This narrows the create side only. snapshotNameParam, the
				// ADDRESSING parameter on delete and rollback, stays at 128
				// because its job is to bound a path segment, not to
				// re-state Proxmox's rule; PVE caps its own delete and
				// rollback at 40 as well, so a longer snapshot is out of
				// reach there whatever Nexara declares.
				MaxLength:   apischema.Ptr(handlers.SnapshotMaxNameLen),
				Typetext:    "<name>",
				Description: `Snapshot name: 2-40 characters, starting with a letter. Proxmox reserves "current", and "pending" in any casing.`,
			},
			"description": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<string>",
				Description: "Free-text note stored with the snapshot.",
			},
			"vmstate": optFlag("Include the running guest's RAM, so the rollback resumes rather than boots."),
		}),
		Handler: h.CreateSnapshot,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        clusterScope + "/vms/:vm_id/snapshots/:snap_name",
		Description: "Delete one of a VM's snapshots. The audit row records force.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("delete", "vm"),
		Parameters:  vmParams(snapshotDeleteParams()),
		Handler:     h.DeleteSnapshot,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/snapshots/:snap_name/rollback",
		Description: "Roll a VM back to one of its snapshots, discarding everything written since. The audit row " +
			"records start and, when sent, sync_time_on_resume.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("execute", "vm"),
		Parameters: vmParams(withParams(snapshotRollbackParams("Start the VM once it is rolled back. A snapshot "+
			"with RAM starts it anyway."), apischema.Properties{
			"sync_time_on_resume": optTristateBool("Override the guest agent's sync-time-on-resume for this " +
				"rollback: whether the guest's clock is set once its RAM is restored. Needs Proxmox VE " +
				proxmox.CapNodeRollbackSyncTime + " or newer on the VM's node; 400 otherwise."),
		})),
		Handler: h.RollbackSnapshot,
	})

	// ── Disks ─────────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/disks/resize",
		Description: "Grow one of a VM's disks. Proxmox cannot shrink a disk. Answers the resize task's upid " +
			"(status dispatched), filed as a task with an audit row naming disk and size; a qemu-server older than " +
			"8.0.2 resizes before it answers, with no task (status completed).",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters: vmParams(apischema.Properties{
			"disk": diskKeyParam("Config key of the disk to resize, e.g. scsi0."),
			"size": {
				Type: apischema.String,
				// Proxmox's own resize rule, which is NOT the disk-size
				// format the attach endpoint takes: a leading "+" means
				// "grow by", and its absence means "grow to". Normalizing
				// it to bare GiB would silently turn a delta into an
				// absolute size — which is why this stays a Pattern.
				// Shared with the container route through the catalogue.
				Pattern:     apischema.Rule("disk-resize"),
				Typetext:    "<+size|size><K|M|G|T>",
				Description: `New size, or a "+" delta to grow by, e.g. "+8G" or "64G".`,
			},
			// qemu-server checks it in the resize task, not before it starts.
			"digest": optString(40, "<digest>", "The digest of the VM configuration read the resize was "+
				"decided on: when the configuration has changed since, the resize task fails with Proxmox's "+
				"\"checksum mismatch\" and nothing is resized."),
		}),
		Handler: h.ResizeDisk,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/disks/move",
		Description: "Move one of a VM's disks onto another storage, optionally converting its format. A " +
			"bwlimit_kib above the lowest move limit configured on the cluster also needs manage:storage.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters: vmParams(apischema.Properties{
			"disk":    diskKeyParam("Config key of the disk to move, e.g. scsi0."),
			"storage": requiredStorage("Storage to move the disk onto."),
			"format":  imageFormatParam("Convert the image on the way over. Only meaningful for file-backed targets; leave unset for block storage."),
			"delete":  optFlag("Delete the source volume once the copy completes."),
			"bwlimit_kib": {
				Type:        apischema.Integer,
				Optional:    true,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<integer> (KiB/s)",
				Description: "Cap the copy's bandwidth in KiB/s. 0 sends none, so the cluster's move limit applies.",
			},
		}),
		Handler: h.MoveDisk,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/disks/reassign",
		Description: "Move one of a VM's disks to another VM of the cluster on the same node (Proxmox's Reassign Disk). " +
			"Neither VM may be a template; the target's slot must be free.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters: vmParams(reassignParams(proxmox.ReassignVMDiskKeyPattern, "disk", "target_disk", "VM",
			"Config key of the disk to move, e.g. scsi0 or unused0.", "Config key the disk takes on the target VM, e.g. scsi1. Leave unset to keep the source's key.")),
		Handler: h.ReassignDisk,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/disks/attach",
		Description: "Allocate a new disk on a storage and attach it to a free slot on the chosen bus. " +
			"Refuses to overwrite an occupied slot or the VM's boot disk, and refuses a size the target pool cannot hold.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters: vmParams(apischema.Properties{
			"bus": {
				Type:        apischema.String,
				Enum:        slices.Clone(proxmox.DiskBuses),
				Typetext:    "<scsi|sata|virtio|ide>",
				Description: "Controller to attach the disk to.",
			},
			"index": {
				Type:     apischema.Integer,
				Optional: true,
				// NO Default. Omitting the index must not read as asking
				// for slot 0 — slot 0 on a VM with a disk is its boot disk
				// — and what guarantees that is the handler's
				// p.OptInt("index"), which answers supplied=false for an
				// omitted index, default or not (apischema.Property.Default),
				// so the handler picks the lowest FREE slot instead. A
				// default would document a slot no omitted index gets; a
				// p.Int read, which would hand it back as a chosen slot, is
				// the mistake to guard against.
				Minimum:  apischema.Ptr(0.0),
				Maximum:  apischema.Ptr(30.0),
				Typetext: "<integer>",
				Description: "Slot on the bus. Omit to take the lowest free one. " +
					"Per-bus ceilings: ide 3, sata 5, virtio 15, scsi 30.",
			},
			"storage": requiredStorage("Storage to allocate the new volume on."),
			"size": {
				Type: apischema.String,
				// The format both validates and NORMALIZES: 500, "500",
				// "500G" and "1T" all reach Proxmox as the bare GiB count
				// its "storage:N" allocation form requires. Free text here
				// is how "512000" once meant 500 TiB.
				Format:      "disk-size",
				Typetext:    "<number><K|M|G|T|P>",
				Description: `Size of the new disk. A bare number is GiB; "512M", "500G" and "1T" are all accepted.`,
			},
			"format": imageFormatParam("Image format. Leave unset to let the storage decide, which is the only valid choice for block storage."),
		}),
		Handler: h.AttachDisk,
	})
	// What a detach does to the volume is qemu-server's decision
	// (src/PVE/API2/Qemu.pm): update_vm's delete loop frees an unusedN key and
	// vmstate itself, through try_deallocate_drive, and only queues a drive
	// key — whose pending delete, once applied, goes through
	// vmconfig_register_unused_drive, which parks an owned volume but frees a
	// cloud-init drive. detachRemovesVolume (handlers/vm_disk_attach.go)
	// transcribes that for the audit row's removes_volume. An earlier
	// Description promised the reversible outcome for every key, on an
	// endpoint API clients reach with no Nexara dialog in front of them — so
	// it names both. Which keys it takes at all is detachDiskKeyParam's rule.
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/disks/detach",
		Description: "Detach a disk from a VM. For a drive key such as scsi1, Proxmox parks a volume this VM owns " +
			"in an unusedN slot rather than deleting it (an ISO or another guest's volume is only unreferenced). " +
			"Naming an unusedN key or vmstate (a hibernated VM's saved RAM), or a cloud-init drive on any key, " +
			"deletes the volume from storage instead (a volume this VM owns), and that cannot be undone.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters:  vmParams(apischema.Properties{"disk": detachDiskKeyParam}),
		Handler:     h.DetachDisk,
	})

	// ── Proxmox tasks ─────────────────────────────────────────────────
	//
	// Both of these are verbatim passthroughs of PVE's own words: GetTaskStatus
	// returns status.ExitStatus unmodified, GetTaskLog every log line's text.
	// Neither consults task_history, so neither is covered by the credential
	// scrub in internal/migration/orchestrator.go — and that scrub's own comment
	// says so, rather than claiming a reach it does not have.
	//
	// It matters for one task shape. A cross-cluster migration puts the target
	// cluster's decrypted API token in the `target-endpoint` property string it
	// hands PVE, so a rejection PVE chooses to echo can name it, and the worker's
	// last log line is `TASK ERROR: <that message>`. A view:task holder can read
	// it here for as long as Proxmox retains the task log. The orchestrator
	// scrubs the copy it PERSISTS, which outlives the task log and feeds the
	// audit join; it does not, and cannot, scrub these.
	//
	// Left unscrubbed on purpose. The value of a live task view is that it is
	// PVE's real output — the operator reading it is debugging the failure these
	// endpoints exist to explain, already holds view:task on the source cluster,
	// and can read the same text from the PVE UI. Filtering it would mean
	// guessing at the vendor's error shapes on every response for every task
	// type, and would leave the log silently lying about what PVE said. The
	// exposure is bounded by PVE's task-log retention; the persisted copy is not,
	// which is why only that one is scrubbed. The SPA's migration dialog fetches
	// the /log route for exactly this UPID
	// (frontend/src/features/vms/components/MigrateJobDialog.tsx).
	//
	// Revisit if the permission ever widens, or if PVE is observed echoing the
	// property string back — see the "STRUCTURAL exposure, not a demonstrated
	// leak" note on scrubEndpointSecret.
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/tasks/:upid",
		Description: "Get a Proxmox task's status, with progress parsed out of its log while it runs. 404 when the " +
			"UPID's node is not one of the cluster's.",
		Group:       "Tasks",
		Permissions: clusterCheck("view", "task"),
		Parameters:  clusterParams(apischema.Properties{"upid": upidParam}),
		Handler:     h.GetTaskStatus,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/tasks/:upid/log",
		Description: "Read a Proxmox task's log: at most 5000 lines, from line start+1. 404 when the UPID's node is " +
			"not one of the cluster's. The log of a realm sync's dry run (auth-realm-sync-test) lists the " +
			"directory's users, so it also needs manage:access.",
		Group:       "Tasks",
		Permissions: clusterCheck("view", "task"),
		Parameters: clusterParams(apischema.Properties{
			"upid": upidParam,
			// A guest's History reads its own part of a backup job's log from
			// here: a job of many guests runs past the first 5000 lines.
			"start": {
				Type:        apischema.Integer,
				Optional:    true,
				Default:     0,
				Minimum:     apischema.Ptr(0.0),
				Typetext:    "<integer>",
				Description: "Lines to skip, as Proxmox's own start: the first line returned is line start+1.",
			},
		}),
		Handler: h.GetTaskLog,
	})
	// A POST, not Proxmox's DELETE, because DELETE /api/v1/tasks clears Nexara's
	// task history.
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/tasks/:upid/stop",
		Description: "Stop a running Proxmox task, as Proxmox's task viewer does: manage:task stops any task " +
			"running on the cluster, another user's backup and a node's package or Ceph task included. Proxmox " +
			"lets Nexara's API token stop the tasks it started; any other task needs Sys.Modify on its node for " +
			"the token, and Proxmox's refusal is answered 403. The stop is audited. 404 when the UPID's node is not " +
			"one of the cluster's.",
		Group:       "Tasks",
		Permissions: clusterCheck("manage", "task"),
		Parameters:  clusterParams(apischema.Properties{"upid": upidParam}),
		Handler:     h.StopTask,
	})

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/nodes/:node_name/tasks",
		Description: "List a node's tasks as Proxmox keeps them, newest first, filtered and paged on the node: " +
			"Proxmox's own Task History, which reaches back past what Nexara's task history retains. total counts " +
			"every task the filters match. Proxmox shows others' tasks only to a token with Sys.Audit on the node. " +
			"statusfilter is a comma-separated list of ok, warning, error and unknown.",
		Group:       "Tasks",
		Permissions: clusterCheck("view", "task"),
		Parameters: nodeParams(apischema.Properties{
			"start": {
				Type: apischema.Integer, Optional: true, Default: 0, Minimum: apischema.Ptr(0.0),
				Typetext: "<integer>", Description: "List tasks beginning from this offset.",
			},
			"limit": {
				Type: apischema.Integer, Optional: true, Default: 50,
				Minimum: apischema.Ptr(1.0), Maximum: apischema.Ptr(500.0),
				Typetext: "<integer>", Description: "Maximum tasks to return.",
			},
			"since": {
				Type: apischema.Integer, Optional: true, Typetext: "<epoch>",
				Description: "Only tasks that started at or after this Unix time (seconds).",
			},
			"until": {
				Type: apischema.Integer, Optional: true, Typetext: "<epoch>",
				Description: "Only tasks that started at or before this Unix time (seconds).",
			},
			"typefilter": optString(64, "<string>", "Only tasks of this type (for example qmstart or vzdump)."),
			"userfilter": optString(128, "<string>", "Only tasks whose user contains this."),
			"vmid": {
				Type: apischema.Integer, Optional: true,
				Minimum: apischema.Ptr(100.0), Maximum: apischema.Ptr(999999999.0),
				Typetext: "<integer>", Description: "Only tasks for this guest.",
			},
			"errors": {
				Type: apischema.Boolean, Optional: true, Description: "Only tasks that did not end OK: errors, warnings and unknown.",
			},
			"source": {
				Type: apischema.String, Optional: true, Default: "archive",
				Enum:        []string{"archive", "active", "all"},
				Typetext:    "<archive|active|all>",
				Description: "Finished tasks (the default), running ones, or both.",
			},
			"statusfilter": optString(64, "<status>[,<status>…]",
				"Only tasks that ended with any of these: ok, warning, error, unknown. Ignored with errors."),
		}),
		Handler: h.ListNodeTasks,
	})

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/log",
		Description: "Read the cluster log, Proxmox's clog: task starts and ends of every node, sign-in failures, " +
			"HA and replication messages, newest first, each with time, priority (pri, 3 and below an error), " +
			"tag, pid, node, user and msg. Proxmox shows every entry only to a token with Sys.Syslog on /, and " +
			"otherwise just the token's own. Nexara asks manage:node for it.",
		Group:       "Clusters",
		Permissions: clusterCheck("manage", "node"),
		Parameters: clusterParams(apischema.Properties{
			"max": {
				Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(1.0),
				Typetext: "<integer>", Description: "Maximum number of entries.",
			},
		}),
		Handler: h.GetClusterLog,
	})

	// The corosync reads of Cluster information, as the config/join read is gated.
	for _, r := range []struct {
		suffix      string
		description string
		handler     Handler
	}{
		{"/config/totem", "Read the corosync totem settings as Proxmox returns them: cluster_name, config_version, " +
			"interface, ip_version, secauth and version. Empty or null when the node is not in a cluster.", h.GetClusterTotem},
		{"/config/qdevice", "Read the QDevice's status: State, QNetd host, Algorithm, Tie-breaker, Model, Echo reply " +
			"and Last poll call, as snake_case keys. An empty object where no QDevice is configured.", h.GetQDeviceStatus},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        clusterScope + r.suffix,
			Description: r.description,
			Group:       "Clusters",
			Permissions: clusterCheck("view", "cluster"),
			Parameters:  clusterParams(nil),
			Handler:     r.handler,
		})
	}

	// ── Node hardware and inventory, for the VM dialogs ───────────────
	for _, r := range []struct {
		suffix      string
		description string
		handler     Handler
	}{
		{"/bridges", "List what a guest NIC can attach to on a node: the Linux and OVS bridges and the SDN VNets the token may use (type=any_bridge), " +
			"the VNets only to a caller with view:network, manage:vm or manage:container on the cluster.", h.ListBridges},
		{"/hardware/usb", "List a node's USB devices, for passthrough.", h.ListNodeUSBDevices},
		{"/hardware/pci", "List a node's PCI devices, for passthrough, read live as Proxmox lists them: with the vendor, " +
			"device and subsystem names from pci.ids (subsystem_vendor_name, subsystem_device_name) and, for SR-IOV " +
			"(pve-common 9.1.12), a virtual function's physfn and a physical function's virtfns (for example " +
			"virtfn0 with the address of that function).", h.ListNodePCIDevices},
		{"/machine-types", "List the QEMU machine types a node offers, in Proxmox's order: id, type (q35 or i440fx), " +
			"version (with its +pve revision, as in 11.0+pve2) and, for a +pve revision, its notable changes.", h.ListMachineTypes},
		{"/cpu-models", "List the CPU models a node offers: name, vendor, custom, and abstract, true for Proxmox's own " +
			"profiles such as x86-64-v3 (false from a qemu-server older than 9.1.13). Empty on Proxmox versions " +
			"without the endpoint.", h.ListCPUModels},
		{"/cpu-flags", "List the CPU flags a node offers, with which nodes support each.", h.ListCPUFlags},
		{"/isos", "List every ISO on a node's ISO-capable storages.", h.ListNodeISOs},
		{"/migration-capabilities", "What a node offers a VM migration: has_dbus_vmstate, whether it can carry a running " +
			"VM's conntrack state. false on a node older than Proxmox VE 9.0, which has no such call.", h.GetMigrationCapabilities},
	} {
		reg.Register(Endpoint{
			Method:      fiber.MethodGet,
			Path:        clusterScope + "/nodes/:node_name" + r.suffix,
			Description: r.description,
			Group:       "Nodes",
			Permissions: clusterCheck("view", "node"),
			Parameters:  nodeParams(nil),
			Handler:     r.handler,
		})
	}
	// Beside the device list: one device's mediated device types, for the PCI
	// dialog's MDev Type.
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/nodes/:node_name/hardware/pci/:id/mdev",
		Description: "List the mediated device types a PCI device offers on a node, by its address or by the " +
			"PCI mapping that passes it through, as Proxmox's PCI dialog lists them for MDev Type: type, " +
			"available (instances still free), description and, where the driver gives one, name. For an " +
			"address Proxmox wants Sys.Audit on / for the cluster's token, for a mapping Mapping.Use on it. A " +
			"mapping needs Proxmox VE " + proxmox.CapNodePCIMdevByMapping + " or newer on the node: 400 on one " +
			"known to be older.",
		Group:       "Nodes",
		Permissions: clusterCheck("view", "node"),
		Parameters:  nodeParams(apischema.Properties{"id": pciMdevSourceParam}),
		Handler:     h.ListNodePCIMdevTypes,
	})
	registerResourceMappingEndpoints(reg, h, mappingUsageLimiter)
	registerCloudInitEndpoints(reg, h)
	registerDirMappingEndpoints(reg, h)
	registerCustomCPUModelEndpoints(reg, h)

	// ── Resource pools ────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        clusterScope + "/pools",
		Description: "List the cluster's Proxmox resource pools.",
		// "Virtual Machines" rather than a section of its own. This is now
		// the value GetDocs renders — the matching endpointMeta entry is
		// the shadow copy — so the section a reader sees is decided here.
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "cluster"),
		Parameters:  clusterParams(nil),
		Handler:     h.ListResourcePools,
	})

	// ── Guest ids ─────────────────────────────────────────────────────
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/next-vmid",
		Description: "The VMID Proxmox suggests for a new guest (GET /cluster/nextid): the lowest free one in the " +
			"cluster's Next Free Guest ID range and, on Proxmox VE 9.3 with Unique set, never one used before. One " +
			"kept for a customer's container whose restore failed is passed over for the next free one.",
		Group: "Virtual Machines",
		// Either guest permission: the create and clone dialogs of both kinds
		// fill in their VMID from it.
		Permissions: Permissions{Alternatives: []Check{
			{Action: "view", Resource: "vm", Scope: ScopeCluster},
			{Action: "view", Resource: "container", Scope: ScopeCluster},
		}},
		Parameters: clusterParams(nil),
		Handler:    h.GetNextVMID,
	})
}

// pciMdevSourceParam is what a PCI device's mdev types are listed for, as
// Proxmox's {pci-id-or-mapping} (pve-manager API2/Hardware/PCI.pm): a PCI
// address, its domain optional, or a mapping's id (pve-configid-existing's
// shape). The SPA percent-encodes an address's colons, which reach the handler
// encoded (see upidParam), so ":" is taken in either spelling; the handler
// decodes it and proxmox.ListNodePCIMdevTypes checks the result again.
var pciMdevSourceParam = apischema.Property{
	Type: apischema.String,
	Pattern: `^(?:(?:[0-9a-fA-F]{4}(?::|%3[Aa]))?[0-9a-fA-F]{2}(?::|%3[Aa])[0-9a-fA-F]{2}\.[0-9a-fA-F]` +
		`|[A-Za-z][A-Za-z0-9_-]*)$`,
	MaxLength:   apischema.Ptr(128),
	Typetext:    "<PCI address>|<mapping id>",
	Description: "A PCI address (0000:01:00.0, colons percent-encoded or not) or the id of a PCI mapping.",
}

// upidParam is a Proxmox task id as it arrives in a URL.
//
// It carries no pattern on purpose: the frontend percent-encodes the
// UPID's colons, Fiber decodes only unreserved escapes in a path (v3.6), so
// they arrive as "%3A", and a pattern
// written against the decoded form would reject every real request while
// one written against the encoded form would depend on which client did
// the encoding. On the /clusters/:cluster_id/tasks/:upid routes the
// handler unescapes it and requires extractNodeFromUPID to find a node in
// it, and the traversal guard is at the client: the decoded UPID goes
// through proxmox.validateTaskUPID (client_tasks.go) and its node through
// validateNodeName (client.go), each refusing a "/", a bare "." or "..",
// and control characters — a UPID that yields a node name can still carry
// a "../" segment, and that pair is what stops it. The third route that
// takes it, PUT /api/v1/tasks/:upid, only looks the value up in the
// database and never builds a Proxmox path from it.
var upidParam = apischema.Property{
	Type:        apischema.String,
	MinLength:   apischema.Ptr(1),
	MaxLength:   apischema.Ptr(512),
	Typetext:    "<UPID>",
	Description: "Proxmox task id (UPID), percent-encoded.",
}

// diskKeyParam is a guest config key naming a volume — "scsi0", "rootfs",
// "mp0". The VM and container resize and move routes share it; the detach
// route does not, and must not — see detachDiskKeyParam.
func diskKeyParam(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Pattern:     `^[a-z]+[0-9]*$`,
		MaxLength:   apischema.Ptr(32),
		Typetext:    "<config key>",
		Description: description,
	}
}

// detachDiskKeyParam is the disk POST …/disks/detach removes.
//
// The value becomes the whole of the `delete` field Proxmox receives, and PVE
// removes any config option named there. diskKeyParam's ^[a-z]+[0-9]*$ let
// net0, boot, cores and onboot through, and this route would have taken each
// of them out of the VM's config under a disk_detach audit row. The set is
// proxmox.DetachableDiskKeyPattern — qemu-server's drive and unused-disk keys
// plus vmstate — which carries its upstream sources.
//
// It is enforced at two layers on purpose. proxmox.Client.DetachDisk refuses
// the same pattern and is the choke point, so the rule holds for a caller that
// never comes through this route. This declaration is what refuses the value
// with a 400 naming the parameter before the handler reads the VM's config,
// and what /api/v1/api-docs publishes. Both compile the one constant, so the
// two cannot disagree about the set.
//
// It is not a privilege boundary: PUT …/vms/:vm_id/config forwards a raw
// `delete` under the same manage:vm, by design. What this holds is the
// route's own contract — a detach removes a disk, and its audit row names one.
var detachDiskKeyParam = apischema.Property{
	Type:     apischema.String,
	Pattern:  proxmox.DetachableDiskKeyPattern,
	Typetext: "<drive key|unusedN|vmstate>",
	Description: "Config key of the disk to detach: a drive key (ide0-ide3, sata0-sata5, scsi0-scsi30, " +
		"virtio0-virtio15, efidisk0, tpmstate0), unused0-unused255, or vmstate. Any other config key is " +
		"refused. An unusedN or vmstate key deletes its volume from storage, if this VM owns it, rather " +
		"than parking it.",
}

func requiredStorage(description string) apischema.Property {
	p := apischema.StdOption("storage-id")
	p.Description = description
	return p
}

func requiredNode(description string) apischema.Property {
	p := apischema.StdOption("node-name")
	p.Description = description
	return p
}

// optString is a plain optional string parameter with a length cap.
//
// Most of the VM-create body is this shape, and deliberately so: the
// values below are Proxmox's own configuration vocabulary — machine
// types, SCSI controller models, VGA kinds, cloud-init fields — which
// Proxmox owns, versions and rejects with a message of its own. Copying
// those vocabularies into an Enum here would date on the next PVE release
// and would reject a value the cluster in front of the operator actually
// accepts. What the schema IS doing for this body is closing the
// parameter SET: an unknown key now comes back as "unknown parameter"
// rather than being silently dropped, which is how a typo'd field used to
// create a VM that quietly ignored half the request.
func optString(maxLen int, typetext, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.String,
		Optional:    true,
		MaxLength:   apischema.Ptr(maxLen),
		Typetext:    typetext,
		Description: description,
	}
}

// optCount is an optional non-negative integer.
func optCount(maxValue float64, description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Integer,
		Optional:    true,
		Minimum:     apischema.Ptr(0.0),
		Maximum:     apischema.Ptr(maxValue),
		Typetext:    "<integer>",
		Description: description,
	}
}

// optTristateBool is an optional boolean with NO default, for a parameter
// its handler reads with p.OptBool and forwards as a *bool: leaving one out
// means "do not send this key" (or "keep the stored value"), which is
// different from sending it as false.
//
// p.OptBool keeps those two apart on its own — it never reports a default as
// supplied (apischema.Property.Default) — so a Default here would not start
// writing numa=0 onto every VM whose creator never mentioned NUMA. It would
// document that it does, and hand a value to any plain p.Bool read of the
// parameter; every user of this helper reads it through p.OptBool instead.
func optTristateBool(description string) apischema.Property {
	return apischema.Property{
		Type:        apischema.Boolean,
		Optional:    true,
		Typetext:    "<boolean>",
		Description: description,
	}
}

// createVMParams is the body of POST /clusters/:cluster_id/vms.
func createVMParams() apischema.Properties {
	return apischema.Properties{
		"vmid": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(1.0),
			Maximum:     apischema.Ptr(999999999.0),
			Typetext:    "<integer>",
			Description: "VMID for the new VM.",
		},
		"node": requiredNode("Node to create the VM on."),
		"name": optString(255, "<string>", "VM name, as Proxmox records it."),

		// Hardware.
		"memory":  optCount(4194304, "RAM in MiB."),
		"cores":   optCount(1024, "Cores per socket."),
		"sockets": optCount(16, "CPU sockets."),
		"cpu":     optString(256, "<cputype>", "CPU model, e.g. x86-64-v2-AES or host."),
		"numa":    optTristateBool("Expose a NUMA topology to the guest."),
		"balloon": optCount(4194304, "Minimum RAM in MiB when ballooning; 0 disables the balloon device."),

		// Devices written as raw Proxmox device strings.
		"scsi0":     optString(512, "<volume>", "First SCSI disk, as a Proxmox device string."),
		"ide2":      optString(512, "<volume>", "IDE2 device, conventionally the installer CD-ROM."),
		"net0":      optString(512, "<model>=<mac>,bridge=<bridge>", "First network device."),
		"efidisk0":  optString(512, "<volume>", "EFI vars disk. Required alongside bios=ovmf."),
		"tpmstate0": optString(512, "<volume>", "TPM state volume."),
		"cdrom":     optString(512, "<volume>", "CD-ROM device string."),

		// System and boot.
		"ostype":  optString(64, "<ostype>", "Guest OS type, which sets Proxmox's device defaults."),
		"bios":    optString(64, "<seabios|ovmf>", "Firmware."),
		"machine": optString(128, "<type>", "QEMU machine type."),
		"scsihw":  optString(128, "<model>", "SCSI controller model."),
		"agent":   optString(128, "<agent spec>", "QEMU guest agent setting, e.g. \"1\" or \"enabled=1,fstrim_cloned_disks=1\"."),
		"boot":    optString(512, "<order=dev;dev>", "Boot order."),
		"vga":     optString(128, "<type>", "Display adapter."),
		"hotplug": optString(256, "<features>", "Hot-pluggable device classes, e.g. \"network,disk,usb\"."),
		"onboot":  optTristateBool("Start the VM when its node boots."),
		"tablet":  optTristateBool("Attach a USB tablet pointer."),
		"start":   optFlag("Start the VM once it is created. Requires execute:vm as well."),

		// Cloud-init.
		"ciuser":       optString(255, "<user>", "Cloud-init user to create."),
		"cipassword":   optString(1024, "<password>", "Cloud-init password. Proxmox stores it hashed in the guest's config."),
		"sshkeys":      optString(32768, "<keys>", "Cloud-init SSH public keys, percent-encoded as JavaScript's encodeURIComponent does (a space is %20, never +); Proxmox refuses + and an unencoded /."),
		"ipconfig0":    optString(512, "<ipconfig>", "Cloud-init network config for net0."),
		"nameserver":   optString(512, "<addresses>", "Cloud-init DNS servers."),
		"searchdomain": optString(512, "<domains>", "Cloud-init DNS search domains."),
		// qemu-server's own enum for citype (PVE/QemuServer.pm $confdesc_cloudinit).
		"citype": {
			Type:        apischema.String,
			Optional:    true,
			Enum:        []string{"configdrive2", "nocloud", "opennebula"},
			Typetext:    "<configdrive2|nocloud|opennebula>",
			Description: "Cloud-init configuration format. Omitted lets Proxmox choose by ostype.",
		},

		// Metadata.
		"description": optString(8192, "<string>", "Free-text note stored on the VM."),
		"tags":        optString(1024, "<tags>", "Semicolon-separated Proxmox tags."),
		"pool":        optPoolID("Resource pool to place the VM in."),

		"extra": {
			Type:     apischema.Object,
			Optional: true,
			Typetext: "<object>",
			Description: "Additional Proxmox config keys as a flat object of string values — " +
				"further disks (scsi1, sata0, virtio0), CD-ROM slots and anything else this schema does not name. " +
				"A key a typed parameter of this route sets (start, vmid, name, pool, …) is refused with 400: " +
				"use the typed parameter. Restore options (archive, force, unique, live-restore) are refused with " +
				"400 too: a restore goes through POST /api/v1/clusters/:cluster_id/restore and a live import " +
				"through the import route. So are ha-managed (add the guest to HA through " +
				"POST /api/v1/clusters/:cluster_id/ha/resources) and import-working-storage, and a drive value " +
				"carrying import-from or naming an existing volume, here or in scsi0, ide2, cdrom, efidisk0 or " +
				"tpmstate0: a create allocates new volumes or names an ISO, and a disk import goes through the " +
				"import route.",
		},
	}
}

// reassignParams is the body of the two reassign routes, which differ only in
// the key patterns and the words (Proxmox's move_disk and move_volume with a
// target-vmid). Both digests come from the reads the form was built on.
func reassignParams(keyPattern, sourceName, targetName, kind, sourceDesc, targetDesc string) apischema.Properties {
	key := func(description string, optional bool) apischema.Property {
		return apischema.Property{
			Type: apischema.String, Optional: optional, Pattern: keyPattern, MaxLength: apischema.Ptr(32),
			Typetext: "<config key>", Description: description,
		}
	}
	return apischema.Properties{
		sourceName: key(sourceDesc, false),
		"target_vmid": {
			Type:        apischema.Integer,
			Minimum:     apischema.Ptr(100.0),
			Maximum:     apischema.Ptr(999999999.0),
			Typetext:    "<integer>",
			Description: "VMID of the " + kind + " to move it to: another " + kind + " of this cluster, on the same node.",
		},
		targetName: key(targetDesc, true),
		"digest": optString(40, "<digest>", "The digest of the source's configuration read the move was decided on: "+
			"when it has changed since, the move answers 409 and nothing is moved."),
		"target_digest": optString(40, "<digest>", "The same for the target's configuration."),
	}
}
