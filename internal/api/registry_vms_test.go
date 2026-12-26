package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// These tests drive the REAL declarations — the ones setupRoutes mounts —
// rather than a fixture shaped like them, so a change to registry_vms.go
// that quietly loosened a parameter would show up here.

const (
	testVMID          = "8a1d2ab3-3f0e-4b4c-9f8a-000000000001"
	attachRoutePath   = "/api/v1/clusters/:cluster_id/vms/:vm_id/disks/attach"
	attachRouteTarget = "/api/v1/clusters/" + testClusterID + "/vms/" + testVMID + "/disks/attach"
)

// probeEndpoint is a declared endpoint with its handler swapped for a
// capture, so a test can see exactly what the schema handed over without
// needing the handler's database and Proxmox client.
func probeEndpoint(t *testing.T, method, path string, cap *capture) Endpoint {
	t.Helper()
	e := declaredEndpoint(t, method, path)
	e.Handler = cap.handler()
	// The real declaration gates on manage:vm; these tests are about the
	// parameters, and the gate is exercised by TestRegistryChainOrder and
	// TestSetupRoutesMountsTheRegistry.
	e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
	return e
}

// TestAttachDiskSizeAcceptsEveryIncidentSpelling drives the four size
// values the API consumer tried, through the declared schema, in one
// place.
//
// Before this endpoint carried a format, each one failed differently and
// none of them said so: "500G" reached Proxmox verbatim and came back as
// a parse error, the JSON number 500 was refused by the struct binder,
// "500" worked, and "512000" provisioned 500 TiB without complaint. All
// four now mean the same thing and arrive as the bare GiB count Proxmox's
// "storage:N" form requires.
func TestAttachDiskSizeAcceptsEveryIncidentSpelling(t *testing.T) {
	tests := []struct {
		name string
		size string // as it appears in the JSON body, quoting included
		want string
	}{
		{name: "the suffixed form the old comment recommended", size: `"500G"`, want: "500"},
		{name: "a JSON number the old binder rejected", size: `500`, want: "500"},
		{name: "the one spelling that used to work", size: `"500"`, want: "500"},
		{name: "the megabyte-shaped value that meant gigabytes", size: `"512000"`, want: "512000"},
		{name: "terabytes", size: `"1T"`, want: "1024"},
		{name: "a sub-gigabyte size rounds up rather than to zero", size: `"512M"`, want: "1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, attachRoutePath, cap))

			body := `{"bus":"scsi","storage":"store01","size":` + tt.size + `}`
			status, env := send(t, app, jsonRequest(http.MethodPost, attachRouteTarget, body))
			if status != fiber.StatusNoContent {
				t.Fatalf("status = %d (%q), want 204", status, env.Message)
			}
			got := cap.params.String("size")
			if got != tt.want {
				t.Errorf("size = %q, want %q", got, tt.want)
			}
			// The seam between the schema and the handler: AttachDisk
			// parses this string with strconv.ParseInt to capacity-check
			// it. If the format ever stopped normalizing, that parse would
			// 500 every request rather than silently pass a suffixed size
			// through — but it is cheaper to notice here.
			gib, err := strconv.ParseInt(got, 10, 64)
			if err != nil {
				t.Fatalf("size %q is not the bare GiB count the handler parses: %v", got, err)
			}
			if gib <= 0 {
				t.Errorf("size parsed to %d GiB, want a positive count", gib)
			}
		})
	}
}

// TestAttachDiskSizeRejectsWhatProxmoxWould pins the other half: values
// that used to be forwarded and fail somewhere downstream now fail here,
// naming the field.
func TestAttachDiskSizeRejectsWhatProxmoxWould(t *testing.T) {
	for _, size := range []string{`""`, `"0"`, `"-5"`, `"big"`, `"20 GB please"`, `"2P"`} {
		t.Run(size, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, attachRoutePath, cap))

			body := `{"bus":"scsi","storage":"store01","size":` + size + `}`
			status, env := send(t, app, jsonRequest(http.MethodPost, attachRouteTarget, body))
			if status != fiber.StatusBadRequest {
				t.Fatalf("status = %d (%q), want 400", status, env.Message)
			}
			if !strings.HasPrefix(env.Message, "size:") {
				t.Errorf("message = %q, want it to name the size field", env.Message)
			}
			if cap.called {
				t.Error("the handler ran for a request the schema rejected")
			}
		})
	}
}

// TestAttachDiskIndexIsThreeState is the declaration this whole phase
// turns on. index must be Optional, so that omitting it is distinguishable
// from asking for slot 0 — the ambiguity that let an omitted index overwrite
// a boot disk — and carries no default, which would document omission as a
// slot. The distinction itself is OptInt's supplied flag, which a declared
// default cannot set (apischema.Property.Default); the table below pins it.
func TestAttachDiskIndexIsThreeState(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, attachRoutePath)
	index, ok := e.Parameters["index"]
	if !ok {
		t.Fatal("the attach endpoint declares no index parameter")
	}
	if !index.Optional {
		t.Error("index is required; the caller must be able to omit it and let the handler pick a free slot")
	}
	if index.Default != nil {
		t.Errorf("index declares a default (%v); an omitted index picks a free slot, and a default "+
			"would document it as that slot", index.Default)
	}

	tests := []struct {
		name         string
		body         string
		wantSupplied bool
		wantValue    int64
	}{
		{
			name:         "omitted",
			body:         `{"bus":"scsi","storage":"store01","size":"32"}`,
			wantSupplied: false,
			wantValue:    0,
		},
		{
			name: "explicitly zero",
			// Identical to the row above once read as a plain int, and the
			// whole reason OptInt exists.
			body:         `{"bus":"scsi","storage":"store01","size":"32","index":0}`,
			wantSupplied: true,
			wantValue:    0,
		},
		{
			name:         "explicitly non-zero",
			body:         `{"bus":"scsi","storage":"store01","size":"32","index":3}`,
			wantSupplied: true,
			wantValue:    3,
		},
		{
			name:         "explicitly null means omitted",
			body:         `{"bus":"scsi","storage":"store01","size":"32","index":null}`,
			wantSupplied: false,
			wantValue:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, attachRoutePath, cap))

			status, env := send(t, app, jsonRequest(http.MethodPost, attachRouteTarget, tt.body))
			if status != fiber.StatusNoContent {
				t.Fatalf("status = %d (%q), want 204", status, env.Message)
			}
			value, supplied := cap.params.OptInt("index")
			if supplied != tt.wantSupplied {
				t.Errorf("supplied = %v, want %v", supplied, tt.wantSupplied)
			}
			if value != tt.wantValue {
				t.Errorf("index = %d, want %d", value, tt.wantValue)
			}
		})
	}
}

// TestAttachDiskRejectsMalformedRequests covers the rest of the declared
// contract at the edge of the request.
func TestAttachDiskRejectsMalformedRequests(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantField string
	}{
		{name: "missing bus", body: `{"storage":"store01","size":"32"}`, wantField: "bus:"},
		{name: "missing storage", body: `{"bus":"scsi","size":"32"}`, wantField: "storage:"},
		{name: "missing size", body: `{"bus":"scsi","storage":"store01"}`, wantField: "size:"},
		{name: "unknown bus", body: `{"bus":"nvme","storage":"store01","size":"32"}`, wantField: "bus:"},
		{
			name:      "index past the widest bus",
			body:      `{"bus":"scsi","storage":"store01","size":"32","index":31}`,
			wantField: "index:",
		},
		{
			name:      "negative index",
			body:      `{"bus":"scsi","storage":"store01","size":"32","index":-1}`,
			wantField: "index:",
		},
		{
			// A storage id that would restructure the volume spec. The
			// client refuses it too, but the schema should not have let it
			// travel that far.
			name:      "storage carrying a colon",
			body:      `{"bus":"scsi","storage":"store01:vm-9-disk-0","size":"32"}`,
			wantField: "storage:",
		},
		{
			// PVE's additionalProperties => 0. A misspelled parameter used
			// to be silently dropped, so a request could "succeed" while
			// doing something other than what was asked.
			name:      "a misspelled parameter",
			body:      `{"bus":"scsi","storage":"store01","size":"32","idx":1}`,
			wantField: "idx:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, attachRoutePath, cap))

			status, env := send(t, app, jsonRequest(http.MethodPost, attachRouteTarget, tt.body))
			if status != fiber.StatusBadRequest {
				t.Fatalf("status = %d (%q), want 400", status, env.Message)
			}
			if !strings.HasPrefix(env.Message, tt.wantField) {
				t.Errorf("message = %q, want it to start with %q", env.Message, tt.wantField)
			}
			if cap.called {
				t.Error("the handler ran for a request the schema rejected")
			}
		})
	}
}

// TestAttachDiskIsGatedByItsDeclaration proves the permission the
// declaration states is the permission the route enforces, end to end, on
// a REAL endpoint rather than a synthetic one.
//
// It matters more here than on most routes: the manage:vm check used to
// be the first two statements of AttachDisk's body, and this change
// deleted them. If the declaration and the middleware ever disagreed,
// every guard in this package would still pass — they read the
// declaration — and the route would ship authenticated but ungated.
func TestAttachDiskIsGatedByItsDeclaration(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, attachRoutePath)
	if e.Permissions.Describe() != "manage:vm" {
		t.Fatalf("the attach endpoint declares %q, want manage:vm", e.Permissions.Describe())
	}

	cap := &capture{}
	gated := e
	gated.Handler = cap.handler()
	body := `{"bus":"scsi","storage":"store01","size":"32"}`

	t.Run("a caller holding only view:vm is refused", func(t *testing.T) {
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:vm": true}), gated)
		req := jsonRequest(http.MethodPost, attachRouteTarget, body)
		req.Header.Set("X-Test-User", "yes")
		status, _ := send(t, app, req)
		if status != fiber.StatusForbidden {
			t.Fatalf("status = %d, want 403", status)
		}
		if cap.called {
			t.Error("the handler ran for a caller without the declared permission")
		}
	})

	t.Run("a caller holding manage:vm gets through", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"manage:vm": true}), gated)
		req := jsonRequest(http.MethodPost, attachRouteTarget, body)
		req.Header.Set("X-Test-User", "yes")
		status, env := send(t, app, req)
		if status != fiber.StatusNoContent {
			t.Fatalf("status = %d (%q), want 204", status, env.Message)
		}
		if !cap.called {
			t.Error("the handler did not run for a caller holding the declared permission")
		}
	})

	t.Run("an anonymous caller is refused before the gate", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"manage:vm": true}), gated)
		status, _ := send(t, app, jsonRequest(http.MethodPost, attachRouteTarget, body))
		if status != fiber.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", status)
		}
		if cap.called {
			t.Error("the handler ran for a request carrying no session")
		}
	})
}

// vmRoutesWithDeferredPermission are the only two VM routes whose
// permission is NOT statically known, listed here so that a third one
// cannot appear without this decision being re-made.
//
// Both serve either guest kind through a /vms/ path and pick the Proxmox
// client method off the loaded row's Type, so the RESOURCE half of the
// permission is unknowable until after the lookup — which is after any
// middleware would have run. Nexara keeps VMs and containers in one
// inventory table, which is why the path says "vms" for an object that
// may be a container.
var vmRoutesWithDeferredPermission = map[string]string{
	"POST /api/v1/clusters/:cluster_id/vms/:vm_id/convert-to-template": "converts a container with ConvertCTToTemplate when the row is lxc",
	"POST /api/v1/clusters/:cluster_id/vms/:vm_id/clone-to-template":   "clones a container with CloneCT when the row is lxc",
}

// vmRoutesOutsideTheClusterCheckShape is the VM domain's share of the table below.
var vmRoutesOutsideTheClusterCheckShape = map[string]string{
	"GET /api/v1/clusters/:cluster_id/next-vmid": "Alternatives: view:vm OR view:container, as the create and " +
		"clone dialogs of both guest kinds fill in their VMID from it",
	"POST /api/v1/clusters/:cluster_id/vms/:vm_id/agent/set-user-password": "AllOf: manage:vm and console:vm, " +
		"as a guest login is as powerful as the console",
	"POST /api/v1/clusters/:cluster_id/vms/:vm_id/monitor": "Deferred: console:vm, plus manage:cluster for a " +
		"Sys.Modify-class command, which only the body names",
	"POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/import": "AllOf: manage:vm and manage:vm_import, " +
		"as it reads an import source a config write alone may not",
}

// routesOutsideTheClusterCheckShape names every declared route that is deliberately NOT a plain
// cluster-scoped Check, with the reason, merged from the per-domain tables each migration writes.
// TestVMRoutesDeclareACheck holds "a declared route is a cluster-scoped Check unless listed here" across
// the whole registry; Phase 6c brought routes whose subject is not a cluster at all (a migration job, a
// PBS server, the instance-wide virtio-win catalog), so the exception surface must be able to say that.
// It stays an enumerated list with a reason per entry (a shape nobody listed is one nobody re-reads), and
// is checked both ways: an entry whose route IS a plain cluster Check is reported stale, so it cannot
// become a blanket waiver.
var routesOutsideTheClusterCheckShape = func() map[string]string {
	out := map[string]string{}
	for _, m := range []map[string]string{
		vmRoutesOutsideTheClusterCheckShape,
		clusterBulkRoutesOutsideTheClusterCheckShape,
		migrationRoutesOutsideTheClusterCheckShape,
		storageRoutesOutsideTheClusterCheckShape,
		virtioWinRoutesOutsideTheClusterCheckShape,
		pbsRoutesOutsideTheClusterCheckShape,
		firewallTemplateRoutesOutsideTheClusterCheckShape,
		acmeCustomCertificateRoutes,
		backupRoutesOutsideTheClusterCheckShape,
		downloadRoutesOutsideTheClusterCheckShape,
		pbsAreaRoutesOutsideTheClusterCheckShape,
		reportRoutesOutsideTheClusterCheckShape,
		veeamRoutesOutsideTheClusterCheckShape,
		upsRoutesOutsideTheClusterCheckShape,
		alertRoutesOutsideTheClusterCheckShape,
		rbacRoutesOutsideTheClusterCheckShape,
		userRoutesOutsideTheClusterCheckShape,
		apiKeyRoutesOutsideTheClusterCheckShape,
		portalRoutesOutsideTheClusterCheckShape,
		portalPowerRoutesOutsideTheClusterCheckShape,
		portalActivityRoutesOutsideTheClusterCheckShape,
		portalSnapshotRoutesOutsideTheClusterCheckShape,
		portalAdminRoutesOutsideTheClusterCheckShape,
		portalStaffRoutesOutsideTheClusterCheckShape,
		portalConsoleRoutesOutsideTheClusterCheckShape,
		portalPeopleRoutesOutsideTheClusterCheckShape,
		portalBackupRoutesOutsideTheClusterCheckShape,
		ldapRoutesOutsideTheClusterCheckShape,
		oidcRoutesOutsideTheClusterCheckShape,
		totpRoutesOutsideTheClusterCheckShape,
		authRoutesOutsideTheClusterCheckShape,
		searchRoutesOutsideTheClusterCheckShape,
		anonymousRoutesOutsideTheClusterCheckShape,
		guestSnapshotRoutesOutsideTheClusterCheckShape,
		favoritesRoutesOutsideTheClusterCheckShape,
		dlqRoutesOutsideTheClusterCheckShape,
		taskRoutesOutsideTheClusterCheckShape,
		clusterRoutesOutsideTheClusterCheckShape,
		auditRoutesOutsideTheClusterCheckShape,
		historyRoutesOutsideTheClusterCheckShape,
		clusterPageHistoryRoutesOutsideTheClusterCheckShape,
		sdnRoutesOutsideTheClusterCheckShape,
		settingsRoutesOutsideTheClusterCheckShape,
		supportRoutesOutsideTheClusterCheckShape,
		trustedCARoutesOutsideTheClusterCheckShape,
		historyRoutesOutsideTheClusterCheckShape,
		rollingRoutesOutsideTheClusterCheckShape,
		vmImportRoutesOutsideTheClusterCheckShape,
	} {
		maps.Copy(out, m)
	}
	return out
}()

// vmRouteCount is how many endpoints registerVMEndpoints declares.
//
// It is stated per domain, and summed by registryRouteCount, so that a
// later migration adding its own routes cannot make this number drift
// without saying so: a single total would be a number anyone could raise
// to make the test pass again.
const vmRouteCount = 72

// registryDomainRouteCounts names every migrated domain and how many
// routes it declares, keyed by the function that declares them.
//
// The map — rather than an expression summing the constants — is what
// makes the failure message useful: a mismatch prints the per-domain
// breakdown, so "the registry holds 68, want 51" says WHICH domain is
// unaccounted for instead of leaving the reader to subtract.
var registryDomainRouteCounts = map[string]int{
	"registerVMEndpoints":                 vmRouteCount,
	"registerContainerEndpoints":          containerRouteCount,
	"registerNodeEndpoints":               nodeRouteCount,
	"registerNodeLogEndpoints":            nodeLogRouteCount,
	"registerNodeFirewallOptionEndpoints": nodeFirewallOptionRouteCount,
	"registerNodeBulkEndpoints":           nodeBulkRouteCount,
	"registerClusterBulkEndpoints":        clusterBulkRouteCount,
	"registerNodeSystemEndpoints":         nodeSystemRouteCount,
	"registerStorageEndpoints":            storageRouteCount,
	"registerStorageScanEndpoints":        storageScanRouteCount,
	"registerStorageMetaEndpoints":        storageMetaRouteCount,
	"registerStoragePluginEndpoints":      storagePluginRouteCount,
	"registerCephEndpoints":               cephRouteCount,
	"registerHAEndpoints":                 haRouteCount,
	"registerHAMotionEndpoints":           haMotionRouteCount,
	"registerDRSEndpoints":                drsRouteCount,
	"registerCVEEndpoints":                cveRouteCount,
	"registerReplicationEndpoints":        replicationRouteCount,
	"registerMigrationEndpoints":          migrationRouteCount,
	"registerClusterOptionsEndpoints":     clusterOptionsRouteCount,
	"registerGuestToolsEndpoints":         guestToolsRouteCount,
	"registerGuestAgentEndpoints":         guestAgentRouteCount,
	"registerMonitorEndpoints":            monitorRouteCount,
	"registerVMDiskImportEndpoint":        vmDiskImportRouteCount,
	"registerVirtioWinEndpoints":          virtioWinRouteCount,
	"registerPBSEndpoints":                pbsRouteCount,
	"registerBackupEndpoints":             backupRouteCount - backupRoutesMovedToPBSAreas,
	"registerBackupJobDetailEndpoints":    backupJobDetailRouteCount,
	"registerPBSContentEndpoints":         pbsContentRouteCount,
	"registerPBSSyncEndpoints":            pbsSyncRouteCount,
	"registerPBSJobEndpoints":             pbsJobRouteCount,
	"registerPBSDatastoreEndpoints":       pbsDatastoreRouteCount,
	"registerFileRestoreEndpoints":        fileRestoreRouteCount,
	"registerDownloadEndpoints":           downloadRouteCount,
	"registerPBSHostEndpoints":            pbsHostRouteCount,
	"registerPBSCertificateEndpoints":     pbsCertificateRouteCount,
	"registerPBSAccessEndpoints":          pbsAccessRouteCount,
	"registerPBSDiskEndpoints":            pbsDiskRouteCount,
	"registerPBSSystemEndpoints":          pbsSystemRouteCount,
	"registerPBSNetworkEndpoints":         pbsNetworkRouteCount,
	"registerPBSShellEndpoints":           pbsShellRouteCount,
	"registerPBSS3Endpoints":              pbsS3RouteCount,
	"registerPBSRemoteEndpoints":          pbsRemoteRouteCount,
	"registerPBSEncryptionKeyEndpoints":   pbsEncryptionKeyRouteCount,
	"registerPBSDatastoreAdminEndpoints":  pbsDatastoreAdminRouteCount,
	"registerPBSStatusEndpoints":          pbsStatusRouteCount,
	"registerPBSAdminEndpoints":           pbsAdminRouteCount,
	"registerPBSLogEndpoints":             pbsLogRouteCount,
	"registerPBSNotifyEndpoints":          pbsNotifyRouteCount,
	"registerPBSMetricEndpoints":          pbsMetricRouteCount,
	"registerPBSRealmEndpoints":           pbsRealmRouteCount,
	"registerVMImportEndpoints":           vmImportRouteCount,
	"registerReportEndpoints":             reportRouteCount,
	"registerVeeamEndpoints":              veeamRouteCount,
	"registerUPSEndpoints":                upsRouteCount,
	"registerAlertEndpoints":              alertRouteCount,
	"registerAccessEndpoints":             accessRouteCount,
	"registerACMEEndpoints":               acmeRouteCount,
	"registerRollingUpdateEndpoints":      rollingRouteCount,
	"registerRBACEndpoints":               rbacRouteCount,
	"registerUserEndpoints":               userRouteCount,
	"registerAPIKeyEndpoints":             apiKeyRouteCount + serviceKeyRouteCount,
	"registerPortalEndpoints":             portalRouteCount,
	"registerPortalPowerEndpoints":        portalPowerRouteCount,
	"registerPortalActivityEndpoints":     portalActivityRouteCount,
	"registerPortalSnapshotEndpoints":     portalSnapshotRouteCount,
	"registerPortalAdminEndpoints":        portalAdminRouteCount,
	"registerPortalStaffEndpoints":        portalStaffRouteCount,
	"registerPortalConsoleEndpoints":      portalConsoleRouteCount,
	"registerPortalPeopleEndpoints":       portalPeopleRouteCount,
	"registerPortalBackupEndpoints":       portalBackupRouteCount,
	"registerPortalBackupListEndpoint":    portalBackupListRouteCount,
	"registerPortalRestoreStaffEndpoints": portalRestoreStaffRouteCount,
	"registerPortalRestoreEndpoints":      portalRestoreRouteCount,
	"registerPortalBackupMadeEndpoints":   portalBackupMadeRouteCount,
	"registerPasswordSetupEndpoints":      passwordSetupRouteCount,
	"registerLDAPEndpoints":               ldapRouteCount,
	"registerOIDCEndpoints":               oidcRouteCount,
	"registerTOTPEndpoints":               totpRouteCount,
	"registerAuthEndpoints":               authRouteCount,
	// NetworkHandler's 66 routes are declared across four files and four
	// functions rather than one, so each group carries its own count here —
	// see the file comment in registry_networks.go.
	"registerNetworkInterfaceEndpoints": networkInterfaceRouteCount,
	"registerFirewallEndpoints":         firewallRouteCount,
	"registerSDNEndpoints":              sdnRouteCount,
	"registerFirewallTemplateEndpoints": firewallTemplateRouteCount,

	"registerMetricsEndpoints":         metricsRouteCount,
	"registerRRDEndpoints":             rrdRouteCount,
	"registerPoolEndpoints":            poolRouteCount,
	"registerAptRepositoryEndpoints":   aptRouteCount,
	"registerMetricServerEndpoints":    metricServerRouteCount,
	"registerNotifyEndpoints":          notifyRouteCount,
	"registerScheduleEndpoints":        scheduleRouteCount,
	"registerSearchEndpoints":          searchRouteCount,
	"registerGuestSnapshotEndpoints":   guestSnapshotRouteCount,
	"registerFavoritesEndpoints":       favoritesRouteCount,
	"registerVMFolderEndpoints":        vmFolderRouteCount,
	"registerNotificationDLQEndpoints": dlqRouteCount,
	"registerTaskEndpoints":            taskRouteCount,
	"registerClusterEndpoints":         clusterRouteCount,
	"registerAuditEndpoints":           auditRouteCount,
	"registerHistoryEndpoints":         historyRouteCount,
	"registerSettingsEndpoints":        settingsRouteCount,
	"registerSupportEndpoints":         supportRouteCount,
	"registerTrustedCAEndpoints":       trustedCARouteCount,
	"registerChangelogEndpoints":       changelogRouteCount,
	"registerVersionEndpoint":          versionRouteCount,
}

// registryRouteCount is the total the registry must hold.
func registryRouteCount() int {
	total := 0
	for _, n := range registryDomainRouteCounts {
		total += n
	}
	return total
}

// TestRegistryDomainCountsAreIndividuallyRight checks each domain's
// constant against the declarations it actually names, so that a wrong
// per-domain number cannot hide inside a correct total. Two domains
// drifting by +1 and -1 would leave registryRouteCount right and both
// tables wrong.
func TestRegistryDomainCountsAreIndividuallyRight(t *testing.T) {
	declared := map[string]int{
		"registerVMEndpoints":                 0,
		"registerContainerEndpoints":          0,
		"registerNodeEndpoints":               0,
		"registerNodeLogEndpoints":            0,
		"registerNodeBulkEndpoints":           0,
		"registerClusterBulkEndpoints":        0,
		"registerNodeFirewallOptionEndpoints": 0,
		"registerNodeSystemEndpoints":         0,
		"registerStorageScanEndpoints":        0,
		"registerStorageMetaEndpoints":        0,
		"registerStoragePluginEndpoints":      0,
		"registerPBSRemoteEndpoints":          0,
		"registerPBSEncryptionKeyEndpoints":   0,
		"registerStorageEndpoints":            0,
		"registerCephEndpoints":               0,
		"registerHAEndpoints":                 0,
		"registerHAMotionEndpoints":           0,
		"registerDRSEndpoints":                0,
		"registerCVEEndpoints":                0,
		"registerReplicationEndpoints":        0,
		"registerMigrationEndpoints":          0,
		"registerClusterOptionsEndpoints":     0,
		"registerGuestToolsEndpoints":         0,
		"registerGuestAgentEndpoints":         0,
		"registerMonitorEndpoints":            0,
		"registerVMDiskImportEndpoint":        0,
		"registerVirtioWinEndpoints":          0,
		"registerPBSEndpoints":                0,
		"registerBackupEndpoints":             0,
		"registerBackupJobDetailEndpoints":    0,
		"registerPBSContentEndpoints":         0,
		"registerPBSSyncEndpoints":            0,
		"registerPBSJobEndpoints":             0,
		"registerFileRestoreEndpoints":        0,
		"registerDownloadEndpoints":           0,
		"registerPBSDatastoreEndpoints":       0,
		"registerPBSHostEndpoints":            0,
		"registerPBSCertificateEndpoints":     0,
		"registerPBSAccessEndpoints":          0,
		"registerPBSDiskEndpoints":            0,
		"registerPBSSystemEndpoints":          0,
		"registerPBSNetworkEndpoints":         0,
		"registerPBSShellEndpoints":           0,
		"registerPBSS3Endpoints":              0,
		"registerPBSDatastoreAdminEndpoints":  0,
		"registerPBSStatusEndpoints":          0,
		"registerPBSAdminEndpoints":           0,
		"registerPBSLogEndpoints":             0,
		"registerPBSNotifyEndpoints":          0,
		"registerPBSMetricEndpoints":          0,
		"registerPBSRealmEndpoints":           0,
		"registerVMImportEndpoints":           0,
		"registerReportEndpoints":             0,
		"registerVeeamEndpoints":              0,
		"registerUPSEndpoints":                0,
		"registerAlertEndpoints":              0,
		"registerAccessEndpoints":             0,
		"registerACMEEndpoints":               0,
		"registerRollingUpdateEndpoints":      0,
		"registerRBACEndpoints":               0,
		"registerUserEndpoints":               0,
		"registerAPIKeyEndpoints":             0,
		"registerPortalEndpoints":             0,
		"registerPortalAdminEndpoints":        0,
		"registerPasswordSetupEndpoints":      0,
		"registerLDAPEndpoints":               0,
		"registerOIDCEndpoints":               0,
		"registerTOTPEndpoints":               0,
		"registerAuthEndpoints":               0,

		"registerNetworkInterfaceEndpoints": 0,
		"registerFirewallEndpoints":         0,
		"registerSDNEndpoints":              0,
		"registerFirewallTemplateEndpoints": 0,

		"registerMetricsEndpoints":         0,
		"registerRRDEndpoints":             0,
		"registerPoolEndpoints":            0,
		"registerAptRepositoryEndpoints":   0,
		"registerMetricServerEndpoints":    0,
		"registerNotifyEndpoints":          0,
		"registerScheduleEndpoints":        0,
		"registerSearchEndpoints":          0,
		"registerGuestSnapshotEndpoints":   0,
		"registerFavoritesEndpoints":       0,
		"registerVMFolderEndpoints":        0,
		"registerNotificationDLQEndpoints": 0,
		"registerTaskEndpoints":            0,
		"registerClusterEndpoints":         0,
		"registerAuditEndpoints":           0,
		"registerHistoryEndpoints":         0,
		"registerSettingsEndpoints":        0,
		"registerSupportEndpoints":         0,
		"registerTrustedCAEndpoints":       0,
		"registerChangelogEndpoints":       0,
		"registerVersionEndpoint":          0,
	}
	reg := NewRegistry()
	s := sharedRouteStub(t)

	registerVMEndpoints(reg, s.vmHandler, s.mappingUsageLimiter())
	declared["registerVMEndpoints"] = reg.Len()

	before := reg.Len()
	registerContainerEndpoints(reg, s.containerHandler)
	declared["registerContainerEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNodeEndpoints(reg, s.nodeHandler)
	declared["registerNodeEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNodeLogEndpoints(reg, s.nodeHandler)
	declared["registerNodeLogEndpoints"] = reg.Len() - before
	before = reg.Len()
	registerNodeFirewallOptionEndpoints(reg, s.nodeHandler)
	declared["registerNodeFirewallOptionEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNodeBulkEndpoints(reg, s.nodeHandler)
	declared["registerNodeBulkEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNodeSystemEndpoints(reg, s.nodeHandler)
	declared["registerNodeSystemEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerClusterBulkEndpoints(reg, s.nodeHandler)
	declared["registerClusterBulkEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerStorageEndpoints(reg, s.storageHandler)
	declared["registerStorageEndpoints"] = reg.Len() - before
	before = reg.Len()
	registerStorageScanEndpoints(reg, s.storageHandler)
	declared["registerStorageScanEndpoints"] = reg.Len() - before
	before = reg.Len()
	registerStoragePluginEndpoints(reg, s.storageHandler)
	declared["registerStoragePluginEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerStorageMetaEndpoints(reg, s.storageHandler)
	declared["registerStorageMetaEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerCephEndpoints(reg, s.cephHandler)
	declared["registerCephEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerHAEndpoints(reg, s.haHandler)
	declared["registerHAEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerHAMotionEndpoints(reg, s.haHandler)
	declared["registerHAMotionEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerDRSEndpoints(reg, s.drsHandler)
	declared["registerDRSEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerCVEEndpoints(reg, s.cveHandler)
	declared["registerCVEEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerReplicationEndpoints(reg, s.replicationHandler)
	declared["registerReplicationEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerMigrationEndpoints(reg, s.migrationHandler)
	declared["registerMigrationEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerClusterOptionsEndpoints(reg, s.clusterOptionsHandler)
	declared["registerClusterOptionsEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerGuestToolsEndpoints(reg, s.guestToolsHandler)
	declared["registerGuestToolsEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerGuestAgentEndpoints(reg, s.vmHandler)
	declared["registerGuestAgentEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerMonitorEndpoints(reg, s.vmHandler, s.guestMonitorLimiter())
	declared["registerMonitorEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerVMDiskImportEndpoint(reg, s.vmHandler)
	declared["registerVMDiskImportEndpoint"] = reg.Len() - before

	before = reg.Len()
	registerVirtioWinEndpoints(reg, s.virtioWinHandler)
	declared["registerVirtioWinEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSEndpoints(reg, s.pbsHandler, nil)
	declared["registerPBSEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerBackupEndpoints(reg, s.backupHandler, nil, nil)
	declared["registerBackupEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerBackupJobDetailEndpoints(reg, s.backupHandler)
	declared["registerBackupJobDetailEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSContentEndpoints(reg, s.backupHandler)
	declared["registerPBSContentEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSSyncEndpoints(reg, s.backupHandler)
	declared["registerPBSSyncEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSJobEndpoints(reg, s.backupHandler)
	declared["registerPBSJobEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSDatastoreEndpoints(reg, s.backupHandler)
	declared["registerPBSDatastoreEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerFileRestoreEndpoints(reg, s.backupHandler)
	declared["registerFileRestoreEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSHostEndpoints(reg, s.backupHandler)
	declared["registerPBSHostEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSCertificateEndpoints(reg, s.backupHandler)
	declared["registerPBSCertificateEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSAccessEndpoints(reg, s.backupHandler)
	declared["registerPBSAccessEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSDiskEndpoints(reg, s.backupHandler)
	declared["registerPBSDiskEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSSystemEndpoints(reg, s.backupHandler)
	declared["registerPBSSystemEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSNetworkEndpoints(reg, s.backupHandler)
	declared["registerPBSNetworkEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSShellEndpoints(reg, s.backupHandler)
	declared["registerPBSShellEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSS3Endpoints(reg, s.backupHandler)
	declared["registerPBSS3Endpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSRemoteEndpoints(reg, s.backupHandler)
	declared["registerPBSRemoteEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSEncryptionKeyEndpoints(reg, s.backupHandler)
	declared["registerPBSEncryptionKeyEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSDatastoreAdminEndpoints(reg, s.backupHandler)
	declared["registerPBSDatastoreAdminEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSStatusEndpoints(reg, s.backupHandler)
	declared["registerPBSStatusEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSAdminEndpoints(reg, s.backupHandler)
	declared["registerPBSAdminEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSMetricEndpoints(reg, s.backupHandler)
	declared["registerPBSMetricEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSRealmEndpoints(reg, s.backupHandler)
	declared["registerPBSRealmEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSLogEndpoints(reg, s.backupHandler)
	declared["registerPBSLogEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPBSNotifyEndpoints(reg, s.backupHandler)
	declared["registerPBSNotifyEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerVMImportEndpoints(reg, s.vmImportHandler)
	declared["registerVMImportEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerReportEndpoints(reg, s.reportHandler)
	declared["registerReportEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerVeeamEndpoints(reg, s.veeamHandler, nil, nil)
	declared["registerVeeamEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerUPSEndpoints(reg, s.nutHandler, nil, nil)
	declared["registerUPSEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerAlertEndpoints(reg, s.alertHandler)
	declared["registerAlertEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerAccessEndpoints(reg, s.accessHandler)
	declared["registerAccessEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerACMEEndpoints(reg, s.acmeHandler)
	declared["registerACMEEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerRollingUpdateEndpoints(reg, s.rollingUpdateHandler)
	declared["registerRollingUpdateEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerRBACEndpoints(reg, s.rbacHandler)
	declared["registerRBACEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerUserEndpoints(reg, s.userHandler)
	declared["registerUserEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerAPIKeyEndpoints(reg, s.apiKeyHandler)
	declared["registerAPIKeyEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalEndpoints(reg, s.portalHandler)
	declared["registerPortalEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalPowerEndpoints(reg, s.portalPowerHandler, nil, nil)
	declared["registerPortalPowerEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalActivityEndpoints(reg, s.portalActivityHandler, s.portalPasswordHandler, nil)
	declared["registerPortalActivityEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalSnapshotEndpoints(reg, s.portalSnapshotHandler, nil, nil)
	declared["registerPortalSnapshotEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalAdminEndpoints(reg, s.portalAdminHandler)
	declared["registerPortalAdminEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalStaffEndpoints(reg, s.portalStaffHandler)
	declared["registerPortalStaffEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalConsoleEndpoints(reg, s.portalConsoleHandler, nil, nil)
	declared["registerPortalConsoleEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalPeopleEndpoints(reg, s.portalPeopleHandler)
	declared["registerPortalPeopleEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalBackupEndpoints(reg, s.portalBackupHandler)
	declared["registerPortalBackupEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalBackupListEndpoint(reg, s.portalBackupList, nil)
	declared["registerPortalBackupListEndpoint"] = reg.Len() - before

	before = reg.Len()
	registerPortalRestoreStaffEndpoints(reg, s.portalRestoreStaff)
	declared["registerPortalRestoreStaffEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalRestoreEndpoints(reg, s.portalRestoreHandler, nil)
	declared["registerPortalRestoreEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPortalBackupMadeEndpoints(reg, s.portalBackupMade, nil, nil)
	declared["registerPortalBackupMadeEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPasswordSetupEndpoints(reg, s.passwordSetupHandler)
	declared["registerPasswordSetupEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerLDAPEndpoints(reg, s.ldapHandler)
	declared["registerLDAPEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerOIDCEndpoints(reg, s.oidcHandler)
	declared["registerOIDCEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerTOTPEndpoints(reg, s.totpHandler)
	declared["registerTOTPEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerAuthEndpoints(reg, s.authHandler, nil, nil)
	declared["registerAuthEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNetworkInterfaceEndpoints(reg, s.networkHandler)
	declared["registerNetworkInterfaceEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerFirewallEndpoints(reg, s.networkHandler)
	declared["registerFirewallEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerSDNEndpoints(reg, s.networkHandler)
	declared["registerSDNEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerFirewallTemplateEndpoints(reg, s.networkHandler)
	declared["registerFirewallTemplateEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerMetricsEndpoints(reg, s.metricsHandler)
	declared["registerMetricsEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerRRDEndpoints(reg, s.nodeHandler, s.vmHandler, s.containerHandler)
	declared["registerRRDEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerPoolEndpoints(reg, s.poolHandler)
	declared["registerPoolEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerAptRepositoryEndpoints(reg, s.aptRepositoryHandler)
	declared["registerAptRepositoryEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerMetricServerEndpoints(reg, s.metricServerHandler)
	declared["registerMetricServerEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNotifyEndpoints(reg, s.notifyHandler)
	declared["registerNotifyEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerScheduleEndpoints(reg, s.scheduleHandler)
	declared["registerScheduleEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerSearchEndpoints(reg, s.searchHandler)
	declared["registerSearchEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerGuestSnapshotEndpoints(reg, s.guestSnapshotHandler)
	declared["registerGuestSnapshotEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerFavoritesEndpoints(reg, s.favoritesHandler)
	declared["registerFavoritesEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerVMFolderEndpoints(reg, s.vmFoldersHandler)
	declared["registerVMFolderEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerNotificationDLQEndpoints(reg, s.notificationDLQHandler)
	declared["registerNotificationDLQEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerTaskEndpoints(reg, s.taskHandler)
	declared["registerTaskEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerClusterEndpoints(reg, s.clusterHandler, nil, nil, nil)
	declared["registerClusterEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerAuditEndpoints(reg, s.auditHandler)
	declared["registerAuditEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerHistoryEndpoints(reg, s.historyHandler)
	declared["registerHistoryEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerSettingsEndpoints(reg, s.settingsHandler)
	declared["registerSettingsEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerSupportEndpoints(reg, s.supportHandler, true, nil)
	declared["registerSupportEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerTrustedCAEndpoints(reg, s.trustedCAHandler)
	declared["registerTrustedCAEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerChangelogEndpoints(reg, s.changelogHandler)
	declared["registerChangelogEndpoints"] = reg.Len() - before

	// sharedRouteStub has no Redis, so no ticket service: a stub stands in.
	before = reg.Len()
	registerDownloadEndpoints(reg, handlers.NewDownloadTickets(nil, nil, nil))
	declared["registerDownloadEndpoints"] = reg.Len() - before

	before = reg.Len()
	registerVersionEndpoint(reg, s)
	declared["registerVersionEndpoint"] = reg.Len() - before

	if len(declared) != len(registryDomainRouteCounts) {
		t.Fatalf("this test drives %d domains but registryDomainRouteCounts names %d — "+
			"add the new domain here too, or its count is unchecked",
			len(declared), len(registryDomainRouteCounts))
	}
	for name, got := range declared {
		want, listed := registryDomainRouteCounts[name]
		if !listed {
			t.Errorf("%s is not in registryDomainRouteCounts", name)
			continue
		}
		if got != want {
			t.Errorf("%s declares %d routes, but its constant says %d", name, got, want)
		}
	}
}

// TestVMRoutesDeclareACheck records what the survey of the 33 VM handlers found: all but two resolved the
// cluster from the path and made one static requireClusterPerm call, so all but two are a plain Check
// (none needed Advisory). It is a record rather than a rule: a route that genuinely computes its
// permission SHOULD declare Deferred, and this is where that gets re-justified instead of slipping
// through. The two exceptions were declared plain manage:vm Checks first, and a security review found a
// caller with manage:vm and no container rights could irreversibly convert a container through them. It
// walks the WHOLE registry, since a per-domain filter would let a new domain's route escape the invariant.
func TestVMRoutesDeclareACheck(t *testing.T) {
	s := sharedRouteStub(t)
	endpoints := s.registry.Endpoints()
	if want := registryRouteCount(); len(endpoints) != want {
		t.Errorf("the registry holds %d endpoints, want %d — the sum of the per-domain counts in "+
			"registryDomainRouteCounts", len(endpoints), want)
	}

	seenDeferred := map[string]bool{}
	seenOutside := map[string]bool{}
	for _, e := range endpoints {
		key := e.Method + " " + e.Path
		isClusterCheck := e.Permissions.Check != nil && e.Permissions.Check.Scope == ScopeCluster

		if why, expected := vmRoutesWithDeferredPermission[key]; expected {
			seenDeferred[key] = true
			if e.Permissions.Deferred == "" {
				t.Errorf("%s declares %q, but it %s — it needs Deferred, because the resource is not "+
					"knowable before the guest row is read", key, e.Permissions.Describe(), why)
				continue
			}
			// The reason has to name the permission the handler adds, or
			// it documents nothing an operator could act on.
			if !strings.Contains(e.Permissions.Deferred, "manage:container") {
				t.Errorf("%s: the Deferred reason does not name manage:container, which is the permission "+
					"the handler checks for a container: %q", key, e.Permissions.Deferred)
			}
			continue
		}

		if why, listed := routesOutsideTheClusterCheckShape[key]; listed {
			seenOutside[key] = true
			if strings.TrimSpace(why) == "" {
				t.Errorf("%s is listed in routesOutsideTheClusterCheckShape with a blank reason; "+
					"an exemption nobody justified is one nobody re-reads", key)
			}
			// The other direction: an entry whose route IS the ordinary
			// shape is stale, and leaving it would quietly exempt a route
			// that no longer needs exempting.
			if isClusterCheck {
				t.Errorf("%s declares a plain cluster-scoped Check but is still listed in "+
					"routesOutsideTheClusterCheckShape (%q) — drop the stale entry", key, why)
			}
			continue
		}

		if e.Permissions.Check == nil {
			t.Errorf("%s declares %q rather than a Check — if that is deliberate, add it to "+
				"vmRoutesWithDeferredPermission (a guest-kind Deferred) or to "+
				"routesOutsideTheClusterCheckShape, with the reason", key, e.Permissions.Describe())
			continue
		}
		if e.Permissions.Check.Scope != ScopeCluster {
			t.Errorf("%s is %s-scoped; a route that does not act on one cluster belongs in "+
				"routesOutsideTheClusterCheckShape with the reason", key, e.Permissions.Check.Scope)
		}
	}

	for key := range vmRoutesWithDeferredPermission {
		if !seenDeferred[key] {
			t.Errorf("vmRoutesWithDeferredPermission lists %s but no such route is declared — "+
				"drop the stale entry, or a list of exceptions stops being a review surface", key)
		}
	}
	for key := range routesOutsideTheClusterCheckShape {
		if !seenOutside[key] {
			t.Errorf("routesOutsideTheClusterCheckShape lists %s but no such route is declared — "+
				"drop the stale entry, or a list of exceptions stops being a review surface", key)
		}
	}
}

// TestVMRoutesDeclareEveryPathParameter is checkPathParams' rule read
// from the other side: Register already refuses a :param with no entry in
// Parameters, so this asserts the converse — that no declaration carries
// a path parameter the path does not name, which Register catches too but
// only for the exact spelling.
func TestVMRoutesDeclareEveryPathParameter(t *testing.T) {
	s := sharedRouteStub(t)
	for _, e := range s.registry.Endpoints() {
		for _, name := range pathParamNames(e.Path) {
			prop, ok := e.Parameters[name]
			if !ok {
				t.Errorf("%s %s has :%s with no entry in Parameters", e.Method, e.Path, name)
				continue
			}
			if prop.Optional {
				t.Errorf("%s %s declares the path parameter %q optional; a URL segment is always present",
					e.Method, e.Path, name)
			}
		}
	}
}

// TestCloneParametersTolerateTheEmptySentinel guards the compatibility
// decision behind emptyOrStorageID and emptyOrNodeName: the clone dialog
// sends storage:"" for a linked clone, and apischema treats "" as a
// supplied value that every registered format rejects. Borrowing the
// storage-id format here would 400 a request that has always worked.
func TestCloneParametersTolerateTheEmptySentinel(t *testing.T) {
	for _, path := range []string{
		"/api/v1/clusters/:cluster_id/vms/:vm_id/clone",
		"/api/v1/clusters/:cluster_id/vms/:vm_id/clone-to-template",
	} {
		t.Run(path, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, path, cap))

			target := strings.NewReplacer(
				":cluster_id", testClusterID,
				":vm_id", testVMID,
			).Replace(path)
			body := `{"new_id":9001,"name":"","target":"","full":false,"storage":""}`

			status, env := send(t, app, jsonRequest(http.MethodPost, target, body))
			if status != fiber.StatusNoContent {
				t.Fatalf("status = %d (%q), want 204 — the clone dialog sends every key, empty ones included",
					status, env.Message)
			}
			for _, key := range []string{"name", "target", "storage"} {
				if got := cap.params.String(key); got != "" {
					t.Errorf("%s = %q, want the empty sentinel to survive", key, got)
				}
			}
		})
	}

	// A non-empty value is still held to its shape.
	cap := &capture{}
	app := newRegistryApp(t, noAuth(),
		probeEndpoint(t, fiber.MethodPost, "/api/v1/clusters/:cluster_id/vms/:vm_id/clone", cap))
	body := `{"new_id":9001,"storage":"store01:vm-9-disk-0"}`
	target := "/api/v1/clusters/" + testClusterID + "/vms/" + testVMID + "/clone"
	if status, env := send(t, app, jsonRequest(http.MethodPost, target, body)); status != fiber.StatusBadRequest {
		t.Errorf("status = %d (%q), want 400 for a storage id carrying a colon", status, env.Message)
	}
}

// TestPoolParameterKeepsTheRemovalSentinel is the compatibility half of
// emptyOrPoolID, and the reason the pattern has an empty alternative at
// all: PUT .../pool with pool:"" is how the SPA takes a guest OUT of its
// resource pool. Anchoring the parameter without that alternative would
// make removal impossible — a 400 on the one value the endpoint's own
// description promises.
func TestPoolParameterKeepsTheRemovalSentinel(t *testing.T) {
	const path = "/api/v1/clusters/:cluster_id/vms/:vm_id/pool"
	target := "/api/v1/clusters/" + testClusterID + "/vms/" + testVMID + "/pool"

	// The last four are the shapes PVE's own verify_poolname accepts and
	// an earlier, tidier-looking pattern of ours did not: a leading dot, a
	// leading dash, and nesting two and three levels deep.
	for _, pool := range []string{"", "prod01", "Pool_2", "a.b-c", ".hidden", "-dash", "infra/prod", "infra/prod/db"} {
		cap := &capture{}
		app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPut, path, cap))
		body := `{"pool":"` + pool + `"}`
		status, env := send(t, app, jsonRequest(http.MethodPut, target, body))
		if status != fiber.StatusNoContent {
			t.Errorf("pool %q: status = %d (%q), want 204", pool, status, env.Message)
			continue
		}
		if got := cap.params.String("pool"); got != pool {
			t.Errorf("pool %q reached the handler as %q; it must be passed through untouched", pool, got)
		}
	}
}

// TestPoolParameterRejectsWhatProxmoxWouldBounce is the other half: each value here previously reached
// Proxmox and came back as a 502 quoting a URL the caller never wrote, because SetVMPool interpolates the
// value into "/pools/{pool}". Traversal is NOT what this rejects: url.PathEscape does not make
// "../../access/users" inert (pveproxy decodes %2F back into separators), but proxmox.UpdateResourcePool
// refuses the slash in validatePathSegment before any request is built, and that client guard is what holds
// a traversal. This value is a SHAPE, not a destination (at pveproxy it answers 501, a leaf with nothing
// below it): it is rejected for being four levels deep, and what was wrong was the ERROR, a 502 naming
// Proxmox for a request this API could have refused itself. "." and ".." are NOT in this table:
// pve-poolid's charset allows a bare dot, and rejecting them would be the invented-strictness mistake.
func TestPoolParameterRejectsWhatProxmoxWouldBounce(t *testing.T) {
	const path = "/api/v1/clusters/:cluster_id/vms/:vm_id/pool"
	target := "/api/v1/clusters/" + testClusterID + "/vms/" + testVMID + "/pool"

	for _, pool := range []string{
		"has spaces!",          // the value that produced the observed 502
		"../../access/users",   // four levels, and "." is not a segment
		"infra/prod/db/deeper", // one level past pve-poolid's max of three
		"has//empty",           // an empty segment
		"trailing/",            // ditto, at the end
		"semi;colon",
		"star*",
	} {
		cap := &capture{}
		app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPut, path, cap))
		body, err := json.Marshal(map[string]string{"pool": pool})
		if err != nil {
			t.Fatalf("encoding body for %q: %v", pool, err)
		}
		status, env := send(t, app, jsonRequest(http.MethodPut, target, string(body)))
		if status != fiber.StatusBadRequest {
			t.Errorf("pool %q: status = %d (%q), want 400 — this never was a valid pool id",
				pool, status, env.Message)
		}
	}
}

// TestEveryPoolParameterCarriesThePattern stops the fix from being applied
// to the one route it was found on. Only SetVMPool's `pool` becomes a
// Proxmox path segment, but a pool id that is not a pool id is worth
// refusing on all of them.
//
// ELEVEN routes, from seven declaration sites (Back up now is the seventh): backupJobParams serves both
// POST /backup-jobs and PUT /backup-jobs/:job_id, and cloneParams the four
// clone routes, which is exactly why the count is asserted over the REGISTRY
// rather than over the source.
func TestEveryPoolParameterCarriesThePattern(t *testing.T) {
	var found int
	for _, e := range sharedRouteStub(t).registry.Endpoints() {
		prop, ok := e.Parameters["pool"]
		if !ok {
			continue
		}
		found++
		if prop.Pattern != emptyOrPoolID {
			t.Errorf("%s %s declares pool with pattern %q, want emptyOrPoolID",
				e.Method, e.Path, prop.Pattern)
		}
	}
	if found != 11 {
		t.Errorf("found %d routes taking a `pool` body parameter, want 11 — "+
			"a new one must carry the pattern too", found)
	}
}

// TestResizeKeepsProxmoxDeltaSyntax pins that the resize endpoint did NOT
// borrow the attach endpoint's disk-size format. They look alike and are
// not: "+8G" means "grow by 8 GiB", and normalizing it to a bare count
// would turn it into "grow to 8 GiB" — a shrink Proxmox refuses, or worse
// on a disk already smaller than that.
func TestResizeKeepsProxmoxDeltaSyntax(t *testing.T) {
	const path = "/api/v1/clusters/:cluster_id/vms/:vm_id/disks/resize"
	e := declaredEndpoint(t, fiber.MethodPost, path)
	if e.Parameters["size"].Format != "" {
		t.Errorf("resize declares format %q; the delta form cannot survive normalization", e.Parameters["size"].Format)
	}

	target := "/api/v1/clusters/" + testClusterID + "/vms/" + testVMID + "/disks/resize"
	accepted := []string{"+8G", "64G", "1T", "512M", "100"}
	for _, size := range accepted {
		cap := &capture{}
		app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, path, cap))
		body := `{"disk":"scsi0","size":"` + size + `"}`
		status, env := send(t, app, jsonRequest(http.MethodPost, target, body))
		if status != fiber.StatusNoContent {
			t.Errorf("size %q: status = %d (%q), want 204", size, status, env.Message)
			continue
		}
		if got := cap.params.String("size"); got != size {
			t.Errorf("size %q reached the handler as %q; it must be passed through untouched", size, got)
		}
	}

	for _, size := range []string{"-8G", "8 G", "8GB", ""} {
		cap := &capture{}
		app := newRegistryApp(t, noAuth(), probeEndpoint(t, fiber.MethodPost, path, cap))
		body := `{"disk":"scsi0","size":"` + size + `"}`
		if status, _ := send(t, app, jsonRequest(http.MethodPost, target, body)); status != fiber.StatusBadRequest {
			t.Errorf("size %q: status = %d, want 400", size, status)
		}
	}
}

// TestBusEnumMatchesTheClient keeps the declared bus vocabulary and the
// client's slot ceilings from drifting apart: a bus the schema accepts
// but proxmox.MaxDiskIndex does not know would pass validation and then
// produce a config key Proxmox rejects.
//
// The length assertion is a real comparison rather than a slice against
// itself: the declaration clones proxmox.DiskBuses, so this catches
// someone replacing it with a hand-written literal — which is the drift
// worth catching, since that is how the two lists would part ways.
func TestBusEnumMatchesTheClient(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, attachRoutePath)
	bus := e.Parameters["bus"]
	if len(bus.Enum) == 0 {
		t.Fatal("bus declares no enum")
	}
	for _, name := range bus.Enum {
		if _, ok := proxmox.MaxDiskIndex(name); !ok {
			t.Errorf("the schema accepts bus %q but the client has no slot ceiling for it", name)
		}
	}
	if len(bus.Enum) != len(proxmox.DiskBuses) {
		t.Errorf("bus enum has %d entries, proxmox.DiskBuses has %d", len(bus.Enum), len(proxmox.DiskBuses))
	}
}

// TestEveryVMEndpointCompiles is belt and braces around Register, which
// compiles each schema as it is declared: if buildRegistry were ever
// changed to report rather than panic, this would still fail.
func TestEveryVMEndpointCompiles(t *testing.T) {
	s := sharedRouteStub(t)
	for _, e := range s.registry.Endpoints() {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s %s: %v", e.Method, e.Path, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s %s has no description; the declaration IS the documentation", e.Method, e.Path)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s %s: parameter %q has no description", e.Method, e.Path, name)
			}
		}
	}
}

// snapshotCreateRoutes are the two routes that take a snapshot NAME in the
// body, with the reserved name Proxmox applies to that guest kind and only
// that one.
//
// Both entries are needed because the rules are not the same on both
// routes: the length cap is, the reserved set is not.
var snapshotCreateRoutes = []struct {
	kind string
	path string
	// reserved is the kind-specific reserved name; "current" is reserved
	// for both and is asserted separately.
	reserved string
	// otherKind is the OTHER route's reserved name, which this route's
	// description must not claim. It is what catches a description copied
	// across from the sibling declaration.
	otherKind string
	// casingNote is prose the description must carry when a reservation on
	// this route is NOT exact-match, so a caller can predict the 400. Empty
	// when every reservation here is exact.
	casingNote string
	probe      func(t *testing.T, method, path string, cap *capture) Endpoint
	render     func(path string) string
}{
	{
		kind: "vm", path: clusterScope + "/vms/:vm_id/snapshots",
		reserved: "pending", otherKind: "vzdump",
		// PVE compares "pending" with lc(), so "Pending" is refused too.
		casingNote: "casing",
		probe:      probeEndpoint,
		render: func(p string) string {
			return strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID).Replace(p)
		},
	},
	{
		// Both container reservations are exact-match upstream, so there is
		// no casing caveat to state.
		kind: "container", path: containerScope + "/:ct_id/snapshots",
		reserved: "vzdump", otherKind: "pending",
		probe: probeCTEndpoint, render: ctRoute,
	},
}

// TestSnapshotNameCapAgreesAcrossLayers is the pin under a number that went years unchecked. 40 is not
// Nexara's: pve-common registers pve-snapshot-name with `maxLength => 40` and every upstream snapname uses
// it (see handlers.SnapshotMaxNameLen). The risk is that the three places stating it drift, as they did
// before the declaration carried a MaxLength (the payload published "2 to 128 characters" for a route that
// answered 400 at 41). So the declared MaxLength, the published prose and the boundary the route enforces
// must agree; the MaxLength now references the constant, and the hand-written prose is the one this
// test really holds.
func TestSnapshotNameCapAgreesAcrossLayers(t *testing.T) {
	wantPhrase := fmt.Sprintf("2-%d characters", handlers.SnapshotMaxNameLen)

	for _, rt := range snapshotCreateRoutes {
		t.Run(rt.kind, func(t *testing.T) {
			e := declaredEndpoint(t, fiber.MethodPost, rt.path)
			prop := e.Parameters["snap_name"]

			if prop.MaxLength == nil {
				t.Fatal("snap_name declares no MaxLength; the docs then publish pve-configid's " +
					"128 for a route that refuses 41")
			}
			if *prop.MaxLength != handlers.SnapshotMaxNameLen {
				t.Errorf("snap_name MaxLength = %d, want handlers.SnapshotMaxNameLen (%d) — "+
					"the schema and the handler must refuse the same names",
					*prop.MaxLength, handlers.SnapshotMaxNameLen)
			}
			if !strings.Contains(prop.Description, wantPhrase) {
				t.Errorf("snap_name description = %q, want it to state %q — a caller reads the "+
					"prose, and it is the only one of the three layers nothing derives",
					prop.Description, wantPhrase)
			}
		})
	}
}

// TestSnapshotNameDescriptionNamesItsOwnReservedSet holds the prose to the
// reserved names that actually apply to that guest kind.
//
// Proxmox reserves "current" for both, "pending" for VMs only and "vzdump"
// for containers only, and the two declarations sit in different files, so
// the cheap mistake is to copy one description onto the other route and
// publish a rule that does not hold there.
func TestSnapshotNameDescriptionNamesItsOwnReservedSet(t *testing.T) {
	for _, rt := range snapshotCreateRoutes {
		t.Run(rt.kind, func(t *testing.T) {
			desc := declaredEndpoint(t, fiber.MethodPost, rt.path).Parameters["snap_name"].Description

			for _, want := range []string{"current", rt.reserved} {
				if !strings.Contains(desc, want) {
					t.Errorf("snap_name description = %q, want it to name the reserved %q",
						desc, want)
				}
			}
			if strings.Contains(desc, rt.otherKind) {
				t.Errorf("snap_name description = %q names %q, which Proxmox reserves for the "+
					"OTHER guest kind and accepts here", desc, rt.otherKind)
			}
			if rt.casingNote != "" && !strings.Contains(desc, rt.casingNote) {
				t.Errorf("snap_name description = %q, want it to say %q — a reservation on this "+
					"route is case-insensitive upstream, and a caller who reads only the bare name "+
					"cannot predict the 400 that %q earns",
					desc, rt.casingNote, strings.ToUpper(rt.reserved[:1])+rt.reserved[1:])
			}
		})
	}
}

// TestSnapshotNameCapIsEnforcedBySchema answers "which layer refuses it".
//
// The probe swaps the real handler out, so reaching it means the schema
// let the value through. A name at the cap must reach the handler and one
// character over must not — which puts the refusal in the declaration,
// where the docs can show it, rather than only in
// proxmox.ValidateSnapshotName where a caller reading the payload could
// not predict it.
func TestSnapshotNameCapIsEnforcedBySchema(t *testing.T) {
	for _, rt := range snapshotCreateRoutes {
		t.Run(rt.kind, func(t *testing.T) {
			atCap := strings.Repeat("a", handlers.SnapshotMaxNameLen)
			overCap := strings.Repeat("a", handlers.SnapshotMaxNameLen+1)

			cap := &capture{}
			app := newRegistryApp(t, noAuth(), rt.probe(t, fiber.MethodPost, rt.path, cap))
			body := `{"snap_name":"` + atCap + `"}`
			if status, env := send(t, app, jsonRequest(http.MethodPost, rt.render(rt.path), body)); status != fiber.StatusNoContent {
				t.Fatalf("a %d-character name: status = %d (%q), want 204 — the cap is %d, so this one is legal",
					len(atCap), status, env.Message, handlers.SnapshotMaxNameLen)
			}
			if !cap.called {
				t.Error("a name at the cap did not reach the handler")
			}

			cap = &capture{}
			app = newRegistryApp(t, noAuth(), rt.probe(t, fiber.MethodPost, rt.path, cap))
			body = `{"snap_name":"` + overCap + `"}`
			status, env := send(t, app, jsonRequest(http.MethodPost, rt.render(rt.path), body))
			if status != fiber.StatusBadRequest {
				t.Fatalf("a %d-character name: status = %d (%q), want 400", len(overCap), status, env.Message)
			}
			if cap.called {
				t.Error("a name over the cap reached the handler; the schema has to be the layer that " +
					"refuses it, or the docs payload cannot show the rule")
			}
			if !strings.Contains(env.Message, "snap_name") {
				t.Errorf("message = %q, want it to name snap_name", env.Message)
			}
		})
	}
}

// realHandlerEndpoint is the production declaration with ONLY its
// permission gate relaxed — the handler itself is the real one, bound to
// the stub server's zero-valued handler structs. That is enough for any
// request the handler refuses before it reaches its database.
func realHandlerEndpoint(t *testing.T, method, path string) Endpoint {
	t.Helper()
	e := declaredEndpoint(t, method, path)
	e.Permissions = Permissions{SelfService: "reserved-name fixture; authorization is exercised separately"}
	return e
}

// newRecoveringRegistryApp is newRegistryApp with a recover in front.
//
// It exists for the test below, whose failure mode is a real handler
// running FURTHER than it should: against the stub server's zero-valued
// handler structs that is a nil dereference, and an unrecovered panic
// takes the whole package's test binary down instead of failing one
// assertion. With the recover in place the same mistake reports as a 500,
// which is a legible failure and does not hide anything else in the run.
func newRecoveringRegistryApp(t *testing.T, es ...Endpoint) *fiber.App {
	t.Helper()
	reg := NewRegistry()
	for _, e := range es {
		reg.Register(e)
	}
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Use(recover.New())
	mountRegistry(app, reg, noAuth(), nil, everySessionIsLive())
	return app
}

// TestSnapshotCreateHandlerPassesItsOwnGuestKind closes the gap the reserved-name split opens:
// proxmox.ValidateSnapshotName takes the guest kind from its CALLER, and a wrong one is silent. The rule
// tests call it directly and never see which kind the handler chose, so swapping the two constants leaves
// them green; this drives the REAL handler with a name reserved for exactly one kind. The schema cannot
// be what refuses these ("pending" and "vzdump" are valid pve-configid values, which the first subtest
// asserts), so a 400 came from the handler, and naming the wrong kind would let the name through to a nil
// database instead.
func TestSnapshotCreateHandlerPassesItsOwnGuestKind(t *testing.T) {
	for _, rt := range snapshotCreateRoutes {
		t.Run(rt.kind, func(t *testing.T) {
			target := rt.render(rt.path)
			body := `{"snap_name":"` + rt.reserved + `"}`

			// The schema must NOT be what refuses it: rt.reserved is a valid
			// pve-configid, so a probe that replaces the handler has to see
			// the request arrive. Asserting this rather than assuming it is
			// what makes the next subtest's 400 attributable to the handler.
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), rt.probe(t, fiber.MethodPost, rt.path, cap))
			if status, env := send(t, app, jsonRequest(http.MethodPost, target, body)); status != fiber.StatusNoContent {
				t.Fatalf("the schema refused %q: status = %d (%q), want 204 — it is a valid "+
					"pve-configid, so the handler has to be the layer that refuses it",
					rt.reserved, status, env.Message)
			}

			// The real handler, with only its permission gate relaxed. It
			// refuses before it reaches its (nil) database, so a 400 here
			// can only have come from proxmox.ValidateSnapshotName — and only if the
			// handler named the guest kind whose reserved set contains this
			// name. Naming the other kind lets it through to the database
			// and reports 500.
			realApp := newRecoveringRegistryApp(t, realHandlerEndpoint(t, fiber.MethodPost, rt.path))
			status, env := send(t, realApp, jsonRequest(http.MethodPost, target, body))
			if status != fiber.StatusBadRequest || !strings.Contains(env.Message, "reserved") {
				t.Errorf("status = %d (%q), want 400 naming the reserved name — Proxmox refuses "+
					"%q for a %s, so this handler must be naming that guest kind",
					status, env.Message, rt.reserved, rt.kind)
			}

			// The OTHER kind's reserved name is legal here and must get PAST
			// validation. This is the half that catches a union of the two
			// reserved sets, which the 400 above would be perfectly happy
			// with.
			//
			// 500 is the assertion rather than "not 400" because it says
			// where the request got to: the stub server's handler structs
			// have no database, so reaching one is a recovered nil
			// dereference. Anything else — a 400, a 204 — means the request
			// stopped somewhere before that, which is the failure.
			otherBody := `{"snap_name":"` + rt.otherKind + `"}`
			status, env = send(t, realApp, jsonRequest(http.MethodPost, target, otherBody))
			if status != fiber.StatusInternalServerError {
				t.Errorf("status = %d (%q) for %q, want 500 — Proxmox reserves that name for the "+
					"OTHER guest kind and accepts it for a %s, so it must reach the database",
					status, env.Message, rt.otherKind, rt.kind)
			}
		})
	}
}

// TestSnapshotNameParamRefusesTraversal proves the claim snapshotNameParam's doc makes: its Pattern,
// not percent-escaping, keeps a path segment from walking out of the snapshot it addresses. A declared
// Pattern is weaker than one that REFUSES the payload, so this sends it. Escaping is not the guard: the
// snapshot methods url.PathEscape the name, so a raw "%2e%2e%2f" reaches Proxmox as a literal name, but
// PathEscape leaves a bare "." and ".." alone, which resolve upward behind a normalising proxy (pveproxy
// itself takes them literally). Both spellings must be refused at the declaration whether Fiber hands the
// decoded form (separators and dots) or the raw one (percents), neither of which pve-configid-existing
// admits; validatePathSegment in the client is the second layer.
func TestSnapshotNameParamRefusesTraversal(t *testing.T) {
	routes := []struct {
		method string
		path   string
		render func(string) string
	}{
		{fiber.MethodDelete, clusterScope + "/vms/:vm_id/snapshots/:snap_name", nil},
		{fiber.MethodPost, clusterScope + "/vms/:vm_id/snapshots/:snap_name/rollback", nil},
		{fiber.MethodDelete, containerScope + "/:ct_id/snapshots/:snap_name", ctRoute},
		{fiber.MethodPost, containerScope + "/:ct_id/snapshots/:snap_name/rollback", ctRoute},
		{fiber.MethodGet, clusterScope + "/vms/:vm_id/snapshots/:snap_name/config", nil},
		{fiber.MethodPut, clusterScope + "/vms/:vm_id/snapshots/:snap_name/config", nil},
		{fiber.MethodGet, containerScope + "/:ct_id/snapshots/:snap_name/config", ctRoute},
		{fiber.MethodPut, containerScope + "/:ct_id/snapshots/:snap_name/config", ctRoute},
	}
	// Each is a snapshot name a caller could put in the path segment, with
	// the layer that must refuse it. Naming the layer is the point: a test
	// that accepted "400 or 404" would pass just as happily if the Pattern
	// disappeared and the router happened to miss, which is the failure
	// this whole file exists to catch.
	payloads := []struct {
		value string
		want  int
		why   string
	}{
		// Fiber decodes the escaped dots (unreserved) and keeps "%2F", so the
		// segment arrives as "..%2F" and the declaration refuses it on the
		// "%": pve-configid-existing is
		// ^[A-Za-z][A-Za-z0-9_-]*$, which admits no percent at all. That is
		// why the snapshot routes need no handler-side decode to be safe,
		// and it is a different mechanism from the ceph pool route, whose
		// rule DOES admit "%" and which relies on the client guard instead.
		{"%2e%2e%2f", fiber.StatusBadRequest, "a raw percent, which the Pattern admits nowhere"},
		{"..%2fetc", fiber.StatusBadRequest, "half-encoded traversal"},
		// Fiber v3.6 removes a dot segment before it routes, so this one
		// never reaches the route as a snap_name at all.
		{"..", fiber.StatusNotFound, "the bare parent-directory segment, which the router removes"},
		{`a\b`, fiber.StatusBadRequest, "a Windows-style separator"},
		{"a%00", fiber.StatusBadRequest, "a NUL escape"},
		// The one case the ROUTER handles: a literal slash makes the URL
		// stop matching this route's shape before any parameter is read.
		{"a/b", fiber.StatusNotFound, "a literal separator does not match the route"},
	}

	for _, rt := range routes {
		for _, payload := range payloads {
			name := rt.method + " " + rt.path + " " + payload.value
			t.Run(name, func(t *testing.T) {
				cap := &capture{}
				probe := probeEndpoint
				if rt.render != nil {
					probe = probeCTEndpoint
				}
				e := probe(t, rt.method, rt.path, cap)
				app := newRegistryApp(t, noAuth(), e)

				render := rt.render
				if render == nil {
					render = func(p string) string {
						return strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID).Replace(p)
					}
				}
				// Substitute :snap_name BEFORE render. ctRoute renders it as
				// "snap01" and the VM renderer leaves it alone, so patching
				// the rendered string would miss the VM routes entirely —
				// they would test the literal ":snap_name", which the
				// Pattern also refuses, and pass for the wrong reason.
				target := render(strings.Replace(rt.path, ":snap_name", payload.value, 1))

				status, env := send(t, app, snapshotPathRequest(rt.method, target))
				if cap.called {
					t.Fatalf("snap_name %q reached the handler; the declaration is the first layer that "+
						"keeps a snapshot path segment from walking out of the snapshot it addresses",
						payload.value)
				}
				if status != payload.want {
					t.Errorf("snap_name %q: status = %d (%q), want %d — %s",
						payload.value, status, env.Message, payload.want, payload.why)
				}
				if payload.want == fiber.StatusBadRequest && !strings.Contains(env.Message, "snap_name") {
					t.Errorf("snap_name %q: message = %q, want the DECLARATION to be what refused "+
						"it, naming the parameter", payload.value, env.Message)
				}
			})
		}

		// The control. Without it every assertion above would still hold if
		// the route refused everything, and the test would be measuring
		// nothing.
		t.Run(rt.method+" "+rt.path+" accepts a real name", func(t *testing.T) {
			cap := &capture{}
			probe := probeEndpoint
			if rt.render != nil {
				probe = probeCTEndpoint
			}
			app := newRegistryApp(t, noAuth(), probe(t, rt.method, rt.path, cap))
			render := rt.render
			if render == nil {
				render = func(p string) string {
					return strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID).Replace(p)
				}
			}
			target := strings.Replace(render(rt.path), ":snap_name", "snap01", 1)
			if status, env := send(t, app, snapshotPathRequest(rt.method, target)); status != fiber.StatusNoContent {
				t.Fatalf("status = %d (%q), want 204 — a legitimate snapshot name must reach the "+
					"handler, or the refusals above prove nothing", status, env.Message)
			}
			if !cap.called {
				t.Error("a legitimate snapshot name did not reach the handler")
			}
		})
	}
}

// snapshotPathRequest is the probe request: a PUT carries the description its route requires.
func snapshotPathRequest(method, target string) *http.Request {
	if method != fiber.MethodPut {
		return httptest.NewRequest(method, target, nil)
	}
	return jsonRequest(method, target, `{"description":"x"}`)
}

// The task viewer's Stop: the SPA's encoded UPID reaches Proxmox's DELETE on the
// task's node and is audited once. Proxmox refuses a task its token did not start
// (Tasks.pm stop_task); that 403 says why, and nothing is audited.
func TestStopTaskRoute(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:00001A2B:00003344:5F2E1A00:qmshutdown:101:user@pam!test:"
	for _, tt := range []struct {
		name, answer, wantMessage string
		proxmoxStatus, wantStatus int
		wantAudit                 string
	}{
		{"its own task", `{"data":null}`, "", 0, http.StatusOK, `{"node":"pve-01","type":"qmshutdown","vmid":101}`},
		{"another user's task", `{"data":null,"message":"Permission check failed (/nodes/pve-01, Sys.Modify)\n"}`,
			"can stop only the tasks it started", http.StatusForbidden, http.StatusForbidden, ""},
		{"a token Proxmox does not accept", "", "Proxmox API: stop task on pve-01: forbidden",
			http.StatusUnauthorized, http.StatusForbidden, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{status: tt.proxmoxStatus, answers: map[string]string{"DELETE /nodes/pve-01/tasks/" + upid: tt.answer}}
			path := clusterScope + "/tasks/:upid/stop"
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("manage:task"), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMHandler(q, backupRunEncKey, nil).StopTask
				})
			cluster := uuid.MustParse(testClusterID)
			dbtx.lookups = map[string]any{
				"GetNodeByClusterAndName": db.Node{ClusterID: cluster, Name: "pve-01"},
				"GetCluster":              db.Cluster{ID: cluster},
			}
			spa := strings.NewReplacer(":", "%3A", "@", "%40")
			target := strings.NewReplacer(":cluster_id", testClusterID, ":upid", spa.Replace(upid)).Replace(path)
			status, body := sendAs(t, app, http.MethodPost, target, "")
			if status != tt.wantStatus || len(stub.sent()) != 1 || !strings.Contains(string(body), tt.wantMessage) {
				t.Fatalf("answered %d %s after %d requests; want %d naming %q after one DELETE",
					status, body, len(stub.sent()), tt.wantStatus, tt.wantMessage)
			}
			audits := dbtx.decodedAudits(t)
			if tt.wantAudit == "" {
				if len(audits) != 0 {
					t.Errorf("audited %+v for a stop Proxmox refused", audits)
				}
				return
			}
			if len(audits) != 1 || audits[0].resourceType != "task" || audits[0].resourceID != upid ||
				audits[0].action != "stop" || !maps.Equal(audits[0].details, decodeBackupRunDetails(t, []byte(tt.wantAudit))) {
				t.Errorf("audited %+v, want one task/stop row for %s with %s", audits, upid, tt.wantAudit)
			}
		})
	}
}

// GET …/pending answers Proxmox's rows (config_with_pending_array) as they come:
// a changed key, one added and two whose removal is queued, one forced. The
// digest row is left out; the config read carries the digest.
func TestVMPendingAnswersProxmoxsRows(t *testing.T) {
	t.Parallel()
	const rows = `{"key":"cores","value":"2","pending":"4"},{"key":"memory","value":"2048"},` +
		`{"key":"net1","value":"virtio=02:00:00:00:00:01,bridge=vmbr0","delete":1},` +
		`{"key":"usb0","pending":"spice"},{"key":"serial0","delete":2}`
	stub := &pve93Stub{answers: map[string]string{
		"GET /nodes/pve-01/qemu/101/pending": `{"data":[{"key":"digest","value":"0123abcd"},` + rows + `]}`,
	}}
	path := clusterScope + "/vms/:vm_id/pending"
	app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("view:vm"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMHandler(q, backupRunEncKey, nil).GetVMPending
		})
	cluster, node := uuid.MustParse(testClusterID), uuid.New()
	dbtx.lookups = map[string]any{
		"GetVM":      db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101},
		"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
		"GetCluster": db.Cluster{ID: cluster},
	}
	target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID).Replace(path)
	status, body := sendAs(t, app, http.MethodGet, target, "")
	if want := `{"items":[` + rows + `],"total":5}`; status != http.StatusOK || strings.TrimSpace(string(body)) != want {
		t.Errorf("answered %d %s, want 200 %s", status, body, want)
	}
}

// GET …/hardware/pci/:id/mdev answers Proxmox's mdevscan list for a mapping,
// and for a PCI address whose colons the SPA percent-encodes, decoded before
// it reaches Proxmox's path. A node before 8.2.9 takes no mapping: refused,
// not asked.
func TestNodePCIMdevTypesAnswerProxmoxsList(t *testing.T) {
	t.Parallel()
	const types = `[{"type":"nvidia-63","available":4,"description":"num_heads=4","name":"GRID P4-1Q"}]`
	for _, tt := range []struct {
		name, id, proxmoxPath, version string
		want                           int
	}{
		{"a mapping", "gpu01", "/nodes/pve-01/hardware/pci/gpu01/mdev", "", http.StatusOK},
		{"a PCI address", "0000%3A04%3A00.0", "/nodes/pve-01/hardware/pci/0000:04:00.0/mdev", "", http.StatusOK},
		{"a mapping on 8.2.8", "gpu01", "", "pve-manager/8.2.8/0123abcd", http.StatusBadRequest},
		{"a PCI address on 8.2.8", "0000%3A04%3A00.0", "/nodes/pve-01/hardware/pci/0000:04:00.0/mdev",
			"pve-manager/8.2.8/0123abcd", http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{"GET " + tt.proxmoxPath: `{"data":` + types + `}`}}
			path := clusterScope + "/nodes/:node_name/hardware/pci/:id/mdev"
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("view:node"), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMHandler(q, backupRunEncKey, nil).ListNodePCIMdevTypes
				})
			if tt.version != "" {
				dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{
					ClusterID: uuid.MustParse(testClusterID), Name: "pve-01", PveVersion: tt.version}}
			}
			target := strings.NewReplacer(":cluster_id", testClusterID, ":node_name", "pve-01", ":id", tt.id).
				Replace(path)
			status, body := sendAs(t, app, http.MethodGet, target, "")
			want := `{"items":` + types + `,"total":1}`
			if tt.want != http.StatusOK {
				want = `requires Proxmox VE 8.2.9 or newer on pve-01`
			}
			if status != tt.want || !strings.Contains(string(body), want) {
				t.Errorf("answered %d %s, want %d %s", status, body, tt.want, want)
			}
		})
	}
}

// The inventory row trails Proxmox by up to a poll (a VM stopped seconds ago, or a
// VMID reused since): convert to template goes by what Proxmox says now.
func TestConvertToTemplateAsksProxmoxsState(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, kind, live string
		row              db.Vm
		want             int
	}{
		{"stopped since the last poll", "qemu", `{"status":"stopped"}`, db.Vm{Status: "running"}, http.StatusOK},
		{"a template since the last poll", "qemu", `{"status":"stopped","template":1}`, db.Vm{Status: "stopped"},
			http.StatusConflict},
		{"a container stopped since the last poll", "lxc", `{"status":"stopped"}`, db.Vm{Status: "running"},
			http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"GET /nodes/pve-01/" + tt.kind + "/101/status/current": `{"data":` + tt.live + `}`,
				"POST /nodes/pve-01/" + tt.kind + "/101/template":      `{"data":null}`,
			}}
			path, grant, scope := clusterScope+"/vms/:vm_id/convert-to-template", "manage:vm", ":vm_id"
			handler := func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewVMHandler(q, backupRunEncKey, nil).ConvertToTemplate
			}
			if tt.kind == "lxc" {
				path, grant, scope = containerScope+"/:ct_id/convert-to-template", "manage:container", ":ct_id"
				handler = func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewContainerHandler(q, backupRunEncKey, nil).ConvertToTemplate
				}
			}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(grant), fiber.MethodPost, path, handler)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			row := tt.row
			row.ID, row.ClusterID, row.NodeID, row.Vmid, row.Type = uuid.MustParse(testVMID), cluster, node, 101, tt.kind
			dbtx.lookups = map[string]any{"GetVM": row, "GetContainer": row,
				"GetNode": db.Node{ID: node, ClusterID: cluster, Name: "pve-01"}, "GetCluster": db.Cluster{ID: cluster}}
			target := strings.NewReplacer(":cluster_id", testClusterID, scope, testVMID).Replace(path)
			status, body := sendAs(t, app, http.MethodPost, target, `{}`)
			if converted := len(stub.sent()) == 1; status != tt.want || converted != (tt.want == http.StatusOK) {
				t.Errorf("answered %d %s after %d writes, want %d", status, body, len(stub.sent()), tt.want)
			}
		})
	}
}

// A config write Proxmox refuses for a stale digest is the conflict it is, 409,
// not a gateway failure, in Proxmox's words, which the guest tabs key on:
// qemu-server's for a VM, pve-common's assert_if_modified for a container.
func TestGuestConfigWriteRefusedForAStaleDigestIs409(t *testing.T) {
	t.Parallel()
	const vmSays = "checksum mismatch (file change by other user?)"
	const ctSays = "detected modified configuration - file changed by other user? Try again."
	for _, tt := range []struct{ name, kind, die, want string }{
		{"VM", "qemu", vmSays, vmSays},
		{"VM before qemu-server 8.2.5", "qemu", "checksum missmatch (file change by other user?)", vmSays},
		{"container", "lxc", ctSays, ctSays},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/pve-01/"+tt.kind+"/101/config" {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"data":null,"message":` + strconv.Quote(tt.die+"\n") + `}`))
					return true
				}
				_, _ = w.Write([]byte(`{"data":{"cores":2,"digest":"0123abcd"}}`))
				return true
			}}
			path, grant, lookup := clusterScope+"/vms/:vm_id/config", "manage:vm", "GetVM"
			bind := func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewVMHandler(q, backupRunEncKey, nil).SetVMConfig
			}
			if tt.kind == "lxc" {
				path, grant, lookup = containerScope+"/:ct_id/config", "manage:container", "GetContainer"
				bind = func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewContainerHandler(q, backupRunEncKey, nil).SetContainerConfig
				}
			}
			app, dbtx := newPVEAppAs(t, pve, grantsOf(grant), fiber.MethodPut, path, bind)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				lookup:       db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: tt.kind},
				"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
				"GetCluster": db.Cluster{ID: cluster},
			}
			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID, ":ct_id", testVMID).Replace(path)
			status, body := sendAs(t, app, http.MethodPut, target, `{"fields":{"cores":"4","digest":"0123abcd"}}`)
			if status != http.StatusConflict || messageOf(body) != tt.want ||
				len(dbtx.decodedAudits(t)) != 0 {
				t.Errorf("answered %d %s with %d audit rows; want 409 in Proxmox's words, none",
					status, body, len(dbtx.decodedAudits(t)))
			}
		})
	}
}

// A guest power route's options reach Proxmox's form only when set, and only for
// an action that takes them: qemu-server's stop takes a timeout, pve-container's
// does not. overrule_shutdown needs pve-manager 8.2.0 on the node: an older one
// is refused before anything is sent. A container's debug start needs
// manage:container too (its log may show the env); a VM's start has no debug.
func TestGuestPowerRouteOptions(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:00001234:0001ABCD:65000000:qmstop:101:user@pam!test:"
	both := []string{"execute:container", "manage:container"}
	for _, tt := range []struct {
		name, kind, body, version, route string
		wantStatus                       int
		want                             []string
		grants                           []string // nil: execute on the kind
	}{
		{"overrule on 8.2.0", "qemu", `{"action":"stop","overrule_shutdown":true}`, "pve-manager/8.2.0/0123abcd", "stop",
			http.StatusOK, []string{"overrule-shutdown=1"}, nil},
		{"overrule on 8.1.10", "qemu", `{"action":"stop","overrule_shutdown":true}`, "pve-manager/8.1.10/0123abcd",
			"stop", http.StatusBadRequest, nil, nil},
		{"overrule with a shutdown", "qemu", `{"action":"shutdown","overrule_shutdown":true}`,
			"pve-manager/9.3.1/0123abcd", "shutdown", http.StatusBadRequest, nil, nil},
		{"shutdown with force_stop and timeout", "qemu", `{"action":"shutdown","force_stop":true,"timeout":30}`,
			"pve-manager/8.1.10/0123abcd", "shutdown", http.StatusOK, []string{"forceStop=1&timeout=30"}, nil},
		{"stop with a timeout", "qemu", `{"action":"stop","timeout":30}`, "pve-manager/9.3.1/0123abcd", "stop",
			http.StatusOK, []string{"timeout=30"}, nil},
		{"hibernate", "qemu", `{"action":"hibernate"}`, "pve-manager/9.3.1/0123abcd", "suspend",
			http.StatusOK, []string{"todisk=1"}, nil},
		{"hibernate to a storage", "qemu", `{"action":"hibernate","state_storage":"store01"}`,
			"pve-manager/9.3.1/0123abcd", "suspend", http.StatusOK, []string{"statestorage=store01&todisk=1"}, nil},
		{"container overrule on 8.2.0", "lxc", `{"action":"stop","overrule_shutdown":true}`,
			"pve-manager/8.2.0/0123abcd", "stop", http.StatusOK, []string{"overrule-shutdown=1"}, nil},
		{"container overrule on 8.1.10", "lxc", `{"action":"stop","overrule_shutdown":true}`,
			"pve-manager/8.1.10/0123abcd", "stop", http.StatusBadRequest, nil, nil},
		{"container shutdown with force_stop and timeout", "lxc", `{"action":"shutdown","force_stop":true,"timeout":30}`,
			"pve-manager/9.3.1/0123abcd", "shutdown", http.StatusOK, []string{"forceStop=1&timeout=30"}, nil},
		{"container stop with a timeout", "lxc", `{"action":"stop","timeout":30}`, "pve-manager/9.3.1/0123abcd",
			"stop", http.StatusBadRequest, nil, nil},
		{"container start with debug", "lxc", `{"action":"start","debug":true}`, "pve-manager/9.3.1/0123abcd",
			"start", http.StatusOK, []string{"debug=1"}, both},
		{"container start with debug off", "lxc", `{"action":"start","debug":false}`, "pve-manager/9.3.1/0123abcd",
			"start", http.StatusOK, []string{"debug=0"}, nil},
		{"container debug start without manage:container", "lxc", `{"action":"start","debug":true}`,
			"pve-manager/9.3.1/0123abcd", "start", http.StatusForbidden, nil, nil},
		{"container stop with debug", "lxc", `{"action":"stop","debug":true}`, "pve-manager/9.3.1/0123abcd",
			"stop", http.StatusBadRequest, nil, both},
		{"VM start with debug", "qemu", `{"action":"start","debug":true}`, "pve-manager/9.3.1/0123abcd", "start",
			http.StatusBadRequest, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"POST /nodes/pve-01/" + tt.kind + "/101/status/" + tt.route: `{"data":"` + upid + `"}`,
				// The task watcher's poll: done at once.
				"GET /nodes/pve-01/tasks/" + upid + "/status": `{"data":{"status":"stopped","exitstatus":"OK","upid":"` +
					upid + `","node":"pve-01","type":"qmstop"}}`,
			}}
			path, grant, lookup := clusterScope+"/vms/:vm_id/status", "execute:vm", "GetVM"
			bind := func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewVMHandler(q, backupRunEncKey, nil).PerformAction
			}
			if tt.kind == "lxc" {
				path, grant, lookup = containerScope+"/:ct_id/status", "execute:container", "GetContainer"
				bind = func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewContainerHandler(q, backupRunEncKey, nil).PerformAction
				}
			}
			grants := grantsOf(grant)
			if tt.grants != nil {
				grants = grantsOf(tt.grants...)
			}
			app, dbtx := newPVEAppAs(t, stub.pve(), grants, fiber.MethodPost, path, bind)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				lookup:       db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: tt.kind},
				"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01", PveVersion: tt.version},
				"GetCluster": db.Cluster{ID: cluster},
			}
			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID, ":ct_id", testVMID).Replace(path)
			status, body := sendAs(t, app, http.MethodPost, target, tt.body)
			if status != tt.wantStatus || !slices.Equal(stub.sent(), tt.want) {
				t.Errorf("answered %d %s after sending %v; want %d after %v", status, body, stub.sent(), tt.wantStatus, tt.want)
			}
		})
	}
}

// A snapshot delete sends Proxmox's force (a query flag), a rollback its start and
// a VM's sync-time-on-resume, each only when given, and the audit row records them.
// sync_time_on_resume needs pve-manager 9.2.31 on the VM's node: an older one is
// refused before anything is sent.
func TestSnapshotDeleteAndRollbackOptions(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, kind, route, method, target, body, version string
		wantStatus                                       int
		wantSent                                         []string // each request's query (DELETE) or form (POST)
		wantAudit                                        map[string]any
	}{
		{"VM delete with force", "qemu", "", http.MethodDelete, "?force=true", "", "", http.StatusOK,
			[]string{"force=1"}, map[string]any{"force": true}},
		{"container delete with force", "lxc", "", http.MethodDelete, "?force=true", "", "", http.StatusOK,
			[]string{"force=1"}, map[string]any{"force": true}},
		{"VM rollback with start and sync", "qemu", "/rollback", http.MethodPost, "",
			`{"start":true,"sync_time_on_resume":false}`, "pve-manager/9.2.31/0123abcd", http.StatusOK,
			[]string{"start=1&sync-time-on-resume=0"}, map[string]any{"start": true, "sync_time_on_resume": false}},
		{"VM rollback, nothing given", "qemu", "/rollback", http.MethodPost, "", `{}`, "", http.StatusOK,
			[]string{""}, map[string]any{"start": false}},
		{"container rollback with start", "lxc", "/rollback", http.MethodPost, "", `{"start":true}`, "",
			http.StatusOK, []string{"start=1"}, map[string]any{"start": true}},
		{"VM rollback with sync on 9.2.30", "qemu", "/rollback", http.MethodPost, "",
			`{"sync_time_on_resume":true}`, "pve-manager/9.2.30/0123abcd", http.StatusBadRequest, nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			guest := "/api2/json/nodes/pve-01/" + tt.kind + "/101/snapshot/snap01" + tt.route
			pve := &accessUpdatePVE{}
			pve.reply(guest, `{"data":"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:qmrollback:101:user@pam!test:"}`)
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: tt.kind},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01", PveVersion: tt.version},
			}
			path := clusterScope + "/vms/:vm_id/snapshots/:snap_name" + tt.route
			vm, ct := handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil), handlers.NewContainerHandler(db.New(d), accessUpdateEncKey, nil)
			handler := map[bool]func(fiber.Ctx, *apischema.Params) error{true: vm.DeleteSnapshot, false: vm.RollbackSnapshot}
			if tt.kind == "lxc" {
				path = containerScope + "/:ct_id/snapshots/:snap_name" + tt.route
				handler = map[bool]func(fiber.Ctx, *apischema.Params) error{true: ct.DeleteSnapshot, false: ct.RollbackSnapshot}
			}
			e := declaredEndpoint(t, tt.method, path)
			e.Handler = handler[tt.method == http.MethodDelete]
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			app := newRegistryApp(t, noAuth(), e)

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(),
				":ct_id", guestID.String(), ":snap_name", "snap01").Replace(path) + tt.target
			status, body := sendBody(t, app, jsonRequest(tt.method, target, tt.body))
			reqs := pve.requests()
			sent := make([]string, 0, len(reqs))
			for _, r := range reqs {
				sent = append(sent, map[bool]string{true: r.query, false: r.form.Encode()}[r.method == http.MethodDelete])
			}
			if status != tt.wantStatus || !slices.Equal(sent, tt.wantSent) {
				t.Fatalf("answered %d %s after sending %q; want %d after %q", status, body, sent, tt.wantStatus, tt.wantSent)
			}
			if tt.wantAudit == nil {
				return
			}
			var details map[string]any
			_ = json.Unmarshal([]byte(oneAccessAuditRow(t, store.auditRows()).details), &details)
			for key, want := range tt.wantAudit {
				if details[key] != want {
					t.Errorf("audit row %v has %s=%v, want %v", details, key, details[key], want)
				}
			}
		})
	}
}

// The feature routes ask Proxmox's vm_feature what the Clone window asks, with the
// snapshot when given, and hand back its nodes, absent when Proxmox sends none (a
// container before pve-container 6.1.25). Shapes: Qemu.pm and LXC.pm vm_feature,
// whose hasFeature is 1 or 0.
func TestGuestFeatureRoutes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, kind, query, answer, wantQuery, wantBody string
	}{
		{"VM, linked clone of a snapshot", "qemu", "?feature=clone&snapname=s1",
			`{"hasFeature":1,"nodes":["pve-02","pve-01"]}`, "feature=clone&snapname=s1",
			`{"has_feature":true,"nodes":["pve-02","pve-01"]}`},
		{"container, full clone, no nodes", "lxc", "?feature=copy", `{"hasFeature":0}`, "feature=copy",
			`{"has_feature":false}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply("/api2/json/nodes/pve-01/"+tt.kind+"/101/feature", `{"data":`+tt.answer+`}`)
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: tt.kind},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			path := clusterScope + "/vms/:vm_id/feature"
			e := declaredEndpoint(t, fiber.MethodGet, path)
			e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).GetFeature
			if tt.kind == "lxc" {
				path = containerScope + "/:ct_id/feature"
				e = declaredEndpoint(t, fiber.MethodGet, path)
				e.Handler = handlers.NewContainerHandler(db.New(d), accessUpdateEncKey, nil).GetFeature
			}
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			app := newRegistryApp(t, noAuth(), e)

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(),
				":ct_id", guestID.String()).Replace(path) + tt.query
			status, body := sendBody(t, app, httptest.NewRequest(http.MethodGet, target, nil))
			reqs := pve.requests()
			if status != http.StatusOK || strings.TrimSpace(string(body)) != tt.wantBody ||
				len(reqs) != 1 || reqs[0].query != tt.wantQuery {
				t.Errorf("answered %d %s after asking %+v; want 200 %s after %s", status, body, reqs, tt.wantBody, tt.wantQuery)
			}
		})
	}
}

// A disk resize is the resize task Proxmox runs: its UPID answered and filed as a task
// row, the digest sent. A qemu-server before 8.0.2 resized with no task: the audit row
// alone. pve-container refuses a stale digest before the task (assert_if_modified,
// LXC.pm resize_vm), which answers 409 and files nothing.
func TestDiskResizeIsATrackedTask(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pve-01:00001234:0001ABCD:65000000:resize:101:user@pam!test:"
	const stale = `{"data":null,"message":"detected modified configuration - file changed by other user? Try again.\n"}`
	for _, tt := range []struct {
		name, kind, disk, answer, wantBody string
		status, wantStatus, wantTasks      int
	}{
		{"VM", "qemu", "scsi0", `{"data":"` + upid + `"}`, `{"upid":"` + upid + `","status":"dispatched"}`, 0,
			http.StatusOK, 1},
		{"container", "lxc", "rootfs", `{"data":"` + upid + `"}`, `{"upid":"` + upid + `","status":"dispatched"}`, 0,
			http.StatusOK, 1},
		{"VM resized with no task", "qemu", "scsi0", `{"data":null}`, `{"upid":"","status":"completed"}`, 0,
			http.StatusOK, 0},
		{"container with a stale digest", "lxc", "rootfs", stale, "", http.StatusInternalServerError,
			http.StatusConflict, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{"PUT /nodes/pve-01/" + tt.kind + "/101/resize": tt.answer},
				status: tt.status}
			path, grant, lookup := clusterScope+"/vms/:vm_id/disks/resize", "manage:vm", "GetVM"
			bind := func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewVMHandler(q, backupRunEncKey, nil).ResizeDisk
			}
			if tt.kind == "lxc" {
				path, grant, lookup = containerScope+"/:ct_id/disks/resize", "manage:container", "GetContainer"
				bind = func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewContainerHandler(q, backupRunEncKey, nil).ResizeDisk
				}
			}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(grant), fiber.MethodPost, path, bind)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				lookup:       db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: tt.kind},
				"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
				"GetCluster": db.Cluster{ID: cluster},
			}
			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID, ":ct_id", testVMID).Replace(path)
			status, body := sendAs(t, app, http.MethodPost, target,
				`{"disk":"`+tt.disk+`","size":"+1G","digest":"0123abcd"}`)
			sent := stub.sent()
			tasks, audits := dbtx.decodedTasks(t), dbtx.decodedAudits(t)
			if status != tt.wantStatus || !slices.Equal(sent, []string{"digest=0123abcd&disk=" + tt.disk + "&size=%2B1G"}) {
				t.Fatalf("answered %d %s after sending %v; want %d", status, body, sent, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusConflict {
				if messageOf(body) != "detected modified configuration - file changed by other user? Try again." ||
					len(tasks)+len(audits) != 0 {
					t.Errorf("answered %s with %d task and %d audit rows; want Proxmox's sentence, none", body, len(tasks), len(audits))
				}
				return
			}
			if strings.TrimSpace(string(body)) != tt.wantBody || len(tasks) != tt.wantTasks ||
				(len(tasks) == 1 && tasks[0].upid != upid) {
				t.Errorf("answered %s with task rows %+v; want %s and %d task row(s)", body, tasks, tt.wantBody, tt.wantTasks)
			}
			if len(audits) != 1 || audits[0].action != "disk_resize" || audits[0].details["disk"] != tt.disk ||
				audits[0].details["size"] != "+1G" {
				t.Errorf("audit rows %+v, want one disk_resize naming %s and +1G", audits, tt.disk)
			}
		})
	}
}

// The four clone routes send the new guest's pool, notes and copy limit, a VM's
// also its snapshot and format, each only when set, as Proxmox's Clone window
// does. The template conversions their handlers start are answered, should one
// run before the test ends.
func TestCloneRoutesSendTheNewGuestsOptions(t *testing.T) {
	t.Parallel()
	const (
		upid    = "UPID:pve-01:00001234:0001ABCD:65000000:qmclone:101:user@pam!test:"
		options = `"pool":"pool01","description":"linux91 notes","bwlimit":10240`
		shared  = "bwlimit=10240&description=linux91+notes&newid=9001&pool=pool01"
	)
	vm := func(q *db.Queries) *handlers.VMHandler { return handlers.NewVMHandler(q, backupRunEncKey, nil) }
	ct := func(q *db.Queries) *handlers.ContainerHandler {
		return handlers.NewContainerHandler(q, backupRunEncKey, nil)
	}
	for _, tt := range []struct {
		name, path, grant, lookup, body, want string
		handler                               func(*db.Queries) func(fiber.Ctx, *apischema.Params) error
	}{
		{"VM clone", clusterScope + "/vms/:vm_id/clone", "manage:vm", "GetVM",
			`{"new_id":9001,` + options + `,"snapname":"snap01","format":"qcow2","full":true,"storage":"store02"}`,
			"bwlimit=10240&description=linux91+notes&format=qcow2&full=1&newid=9001&pool=pool01&snapname=snap01&storage=store02",
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).CloneVM }},
		{"VM clone, nothing optional", clusterScope + "/vms/:vm_id/clone", "manage:vm", "GetVM",
			`{"new_id":9001,"pool":"","format":"","description":""}`, "newid=9001",
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).CloneVM }},
		{"VM clone to template", clusterScope + "/vms/:vm_id/clone-to-template", "manage:vm", "GetVM",
			`{"new_id":9001,` + options + `}`, shared,
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).CloneToTemplate }},
		{"container clone", containerScope + "/:ct_id/clone", "manage:container", "GetContainer",
			`{"new_id":9001,` + options + `}`, shared,
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return ct(q).CloneContainer }},
		{"container clone to template", containerScope + "/:ct_id/clone-to-template", "manage:container", "GetContainer",
			`{"new_id":9001,` + options + `}`, shared,
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return ct(q).CloneToTemplate }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kind := "qemu"
			if tt.lookup == "GetContainer" {
				kind = "lxc"
			}
			stub := &pve93Stub{answers: map[string]string{
				"POST /nodes/pve-01/" + kind + "/101/clone":     `{"data":"` + upid + `"}`,
				"GET /nodes/pve-01/" + kind:                     `{"data":[{"vmid":9001,"status":"stopped","template":0}]}`,
				"POST /nodes/pve-01/" + kind + "/9001/template": `{"data":null}`,
				"GET /cluster/options":                          `{"data":{}}`, // no clone limit configured
				"GET /storage":                                  `{"data":[]}`,
			}}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(tt.grant), fiber.MethodPost, tt.path, tt.handler)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				tt.lookup:    db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: kind},
				"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
				"GetCluster": db.Cluster{ID: cluster},
			}
			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID, ":ct_id", testVMID).Replace(tt.path)
			status, body := sendAs(t, app, http.MethodPost, target, tt.body)
			if sent := stub.sent(); status != http.StatusOK || len(sent) == 0 || sent[0] != tt.want {
				t.Errorf("answered %d %s after sending %v; want 200 after %s", status, body, sent, tt.want)
			}
		})
	}
}
