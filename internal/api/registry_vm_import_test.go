package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// These tests drive the REAL declarations — the ones setupRoutes mounts —
// rather than a fixture shaped like them, so a change to
// registry_vm_import.go that quietly loosened a parameter would show up here.

// vmImportRouteCount is how many endpoints registerVMImportEndpoints
// declares. See vmRouteCount in registry_vms_test.go for why the registry
// total is a sum of per-domain constants rather than one number.
const vmImportRouteCount = 11

const testImportJobID = "7b6a5948-3726-4514-9302-000000000011"

func vmImportRoute(path string) string {
	return strings.NewReplacer(
		":cluster_id", testClusterID,
		":storage", "store01",
		":id", testImportJobID,
	).Replace(path)
}

// vmImportRoutesOutsideTheClusterCheckShape is this domain's half of the
// registry-wide exception list in registry_vms_test.go.
var vmImportRoutesOutsideTheClusterCheckShape = map[string]string{
	"POST /api/v1/clusters/:cluster_id/vm-imports": "AllOf manage:vm_import + manage:vm: an import " +
		"creates a VM, which takes manage:vm as POST …/vms does",
}

// vmImportLegacyPermissions is what each handler checked with hand-placed
// calls BEFORE Phase 6f, transcribed from
// `git show HEAD:internal/api/handlers/vm_import.go` at commit 1d2b59f.
//
// Every entry is one static requireClusterPerm, so every one hoists. The
// table is here for the entries that are NOT manage:vm_import alone: each is
// deliberate, and a table is what stops a later "consistency" pass quietly
// lowering them. Starting an import has since needed manage:vm as well: it
// creates a VM.
var vmImportLegacyPermissions = map[string]string{
	"POST /api/v1/clusters/:cluster_id/import-metadata":                  "view:vm_import",
	"GET /api/v1/clusters/:cluster_id/query-url-metadata":                "manage:storage",
	"GET /api/v1/clusters/:cluster_id/vm-import-sources":                 "view:vm_import",
	"GET /api/v1/clusters/:cluster_id/vm-import-sources/content":         "view:vm_import",
	"POST /api/v1/clusters/:cluster_id/vm-import-sources/esxi":           "manage:vm_import",
	"POST /api/v1/clusters/:cluster_id/vm-import-sources/enable-content": "manage:storage",
	"DELETE /api/v1/clusters/:cluster_id/vm-import-sources/:storage":     "manage:vm_import",
	"GET /api/v1/clusters/:cluster_id/vm-imports":                        "view:vm_import",
	"POST /api/v1/clusters/:cluster_id/vm-imports":                       "manage:vm_import + manage:vm",
	"GET /api/v1/clusters/:cluster_id/vm-imports/:id":                    "view:vm_import",
	"POST /api/v1/clusters/:cluster_id/vm-imports/:id/cancel":            "manage:vm_import",
}

// declaredVMImportEndpoints returns every declaration in this domain, keyed
// "METHOD path". It filters on vmImportLegacyPermissions' own keys because
// the /clusters/:cluster_id prefix is shared with nine other domains.
func declaredVMImportEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	return declaredEndpointsWhere(t, keyedIn(vmImportLegacyPermissions))
}

// TestVMImportRoutesDeclareTheSamePermissionTheyEnforced is the tally that
// makes this migration a refactor rather than a change.
//
// All 11 hand-placed calls move into middleware and none stays: this is the
// uniform shape — resolve the cluster from the path, then one static
// requireClusterPerm — that the registry exists for. The start route has since
// been raised on purpose, to an AllOf with manage:vm.
func TestVMImportRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	declared := declaredVMImportEndpoints(t)
	if len(declared) != vmImportRouteCount {
		t.Fatalf("the registry declares %d VM-import routes, want %d", len(declared), vmImportRouteCount)
	}
	if len(vmImportLegacyPermissions) != vmImportRouteCount {
		t.Fatalf("vmImportLegacyPermissions has %d entries, want %d — the table must cover every route",
			len(vmImportLegacyPermissions), vmImportRouteCount)
	}

	hoisted := 0
	for key, want := range vmImportLegacyPermissions {
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s was gated %s before the migration but is not declared in the registry", key, want)
			continue
		}
		checks := e.Permissions.AllOf
		if e.Permissions.Check != nil {
			checks = []Check{*e.Permissions.Check}
		}
		if len(checks) == 0 {
			t.Errorf("%s declares %q rather than a Check; its cluster is in its own path",
				key, e.Permissions.Describe())
			continue
		}
		hoisted++
		if got := e.Permissions.Describe(); got != want {
			t.Errorf("%s declares %q, but vmImportLegacyPermissions says %q", key, got, want)
		}
		for _, check := range checks {
			if check.Scope != ScopeCluster {
				t.Errorf("%s is %s-scoped on %s; requireClusterPerm resolved the cluster from the path",
					key, check.Scope, check)
			}
		}
	}
	if hoisted != vmImportRouteCount {
		t.Errorf("the tally moves %d permission call(s) into middleware and keeps %d in handlers, want %d / 0",
			hoisted, vmImportRouteCount-hoisted, vmImportRouteCount)
	}

	for key := range declared {
		if _, listed := vmImportLegacyPermissions[key]; !listed {
			t.Errorf("%s is declared but is not in vmImportLegacyPermissions — a new VM-import route must "+
				"be added to the tally, or the tally stops being a review surface", key)
		}
	}
}

// TestImportRoutesKeepTheirOtherGrant is the assertion behind the permissions in this domain that look
// wrong and are not. query-url-metadata makes a NODE issue an outbound request to a caller-supplied URL
// (an SSRF-shaped primitive), so it is held to manage:storage, the same bar as the download it precedes,
// rather than the lower manage:vm_import; enable-content changes what a storage may hold, a
// storage-management act. Starting an import creates a VM, which takes manage:vm. A later "these are
// import routes, they should all be manage:vm_import" pass would lower each, and this is where it fails.
func TestImportRoutesKeepTheirOtherGrant(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		method, path, want, other, why string
	}{
		{fiber.MethodGet, clusterScope + "/query-url-metadata", "manage:storage", "manage:storage",
			"the node makes an outbound request to a caller-supplied URL"},
		{fiber.MethodPost, clusterScope + "/vm-import-sources/enable-content", "manage:storage", "manage:storage",
			"it changes what a storage may hold"},
		{fiber.MethodPost, importScope, "manage:vm_import + manage:vm", "manage:vm", "it creates a VM"},
	} {
		t.Run(tt.path, func(t *testing.T) {
			t.Parallel()
			e := declaredEndpoint(t, tt.method, tt.path)
			if got := e.Permissions.Describe(); got != tt.want {
				t.Fatalf("declares %q, want %s — %s", got, tt.want, tt.why)
			}
			// And the Description has to say WHY, or the next reader sees an
			// inconsistency rather than a decision. (\b: manage:vm is a prefix of
			// manage:vm_import.)
			if !regexp.MustCompile(regexp.QuoteMeta(tt.other)+`\b`).MatchString(e.Description) ||
				!strings.Contains(e.Description, "manage:vm_import") {
				t.Errorf("the Description does not name both grants, so the docs read as an "+
					"inconsistency rather than a decision: %q", e.Description)
			}

			// End to end: a caller holding only manage:vm_import is refused.
			cap := &capture{}
			gated := e
			gated.Handler = cap.handler()
			target := vmImportRoute(tt.path)
			app := newRegistryApp(t, stubAuth(map[string]bool{"manage:vm_import": true}), gated)
			status, _ := send(t, app, authedRequest(tt.method, target))
			if status != fiber.StatusForbidden {
				t.Fatalf("a caller holding manage:vm_import got %d, want 403", status)
			}
			if cap.called {
				t.Error("the handler ran for a caller holding only manage:vm_import")
			}
		})
	}
}

// TestImportSourceDeleteAnchorsItsStorageSegment is the traversal guard for
// this domain's one path segment that is not a uuid.
//
// proxmox.GetStorageConfig and DeleteStorage build "/storage/" +
// url.PathEscape(name), and PathEscape leaves "." and ".." alone — so behind a
// normalising proxy an un-anchored "." resolves onto the storage COLLECTION
// (pveproxy itself takes it literally; see proxmox.validatePathSegment). The
// handler only checked the segment was non-empty, which ".." satisfies.
func TestImportSourceDeleteAnchorsItsStorageSegment(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodDelete, clusterScope+"/vm-import-sources/:storage")
	prop := e.Parameters["storage"]
	if prop.Format != "storage-id" {
		t.Fatalf("storage declares format %q, want storage-id — it is the only thing keeping \"..\" "+
			"out of the Proxmox path", prop.Format)
	}

	cap := &capture{}
	app := newRegistryApp(t, noAuth(),
		probeVMImportEndpoint(t, fiber.MethodDelete, clusterScope+"/vm-import-sources/:storage", cap))
	target := "/api/v1/clusters/" + testClusterID + "/vm-import-sources/.."
	status, _ := send(t, app, httptest.NewRequest(http.MethodDelete, target, nil))
	if status == fiber.StatusNoContent {
		t.Fatal("a traversal segment reached the handler")
	}
	if cap.called {
		t.Error("the handler ran for a traversal segment")
	}
}

// Removing an import source deletes only a store that holds nothing but imports.
// One that holds other content too (enable-content adds import to an ordinary
// store) loses only the import content type, which takes manage:storage:
// deleting its definition would cut off every guest with a disk on it. Neither
// happens while an import reads from the source, nor when that cannot be told.
func TestRemovingAnImportSourceKeepsAStoreThatHoldsOtherContent(t *testing.T) {
	t.Parallel()
	reading := func(n int64) any { return struct{ N int64 }{n} }
	tests := []struct {
		name, content string
		grants        map[string]bool
		status        int
		need          string // in the answer
		deleted       bool
		sent          string // the content an update sent; empty when none was sent
		audits        []string
		reading       any // the count of imports reading the source, or the error reading it
		disks         any // the count of disk imports (no job row) still running on it
	}{
		{"a store holding only imports is deleted", "import", grantsOf("manage:vm_import"),
			200, `"deleted"`, true, "", []string{"delete_import_source"}, reading(0), reading(0)},
		{"a store holding other content loses only import", "images,import,iso",
			grantsOf("manage:vm_import", "manage:storage"), 200, `"updated"`, false, "images,iso",
			[]string{"remove_import_content"}, reading(0), reading(0)},
		{"without manage:storage that is refused, and nothing is sent", "images,import",
			grantsOf("manage:vm_import"), 403, "requires manage:storage", false, "", nil, reading(0), reading(0)},
		{"a source an import still reads from is refused, and nothing is sent", "import",
			grantsOf("manage:vm_import"), 409, "An import in progress reads from this source", false, "", nil,
			reading(1), reading(0)},
		{"a count that could not be read removes nothing", "import", grantsOf("manage:vm_import"),
			500, "Failed to check the imports", false, "", nil, errors.New("the database refused the read"), reading(0)},
		// A disk import (Import hard disk) has no job row; its running task counts.
		{"a source a disk import still reads from is refused", "import", grantsOf("manage:vm_import"),
			409, "An import in progress reads from this source", false, "", nil, reading(0), reading(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			deleted, sent := false, ""
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/storage/store01" {
					return false
				}
				answer := `{"data":null}`
				mu.Lock()
				switch r.Method {
				case http.MethodGet:
					answer = `{"data":{"storage":"store01","type":"dir","content":"` + tt.content + `"}}`
				case http.MethodDelete:
					deleted = true
				case http.MethodPut:
					_ = r.ParseForm()
					sent = r.PostForm.Get("content")
				}
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(answer))
				return true
			}}
			path := importSourceScope + "/:storage"
			app, dbtx := newPVEAppAs(t, pve, tt.grants, fiber.MethodDelete, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMImportHandler(q, backupRunEncKey, nil).DeleteImportSource
				})
			dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID)},
				"CountActiveVMImportJobsReadingStorage": tt.reading, "CountRunningDiskImportsReadingStorage": tt.disks}
			req := httptest.NewRequest(http.MethodDelete, vmImportRoute(path), nil)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			if got := dbtx.askedWith["CountActiveVMImportJobsReadingStorage"]; !slices.Equal(got,
				[]any{uuid.MustParse(testClusterID), "store01"}) {
				t.Errorf("counted the imports reading %v, want this cluster's store01", got)
			}
			var audits []string
			for _, a := range dbtx.decodedAudits(t) {
				audits = append(audits, a.action)
			}
			mu.Lock()
			defer mu.Unlock()
			if status != tt.status || !strings.Contains(string(body), tt.need) || deleted != tt.deleted ||
				sent != tt.sent || !slices.Equal(audits, tt.audits) {
				t.Errorf("answered %d %s, deleted %t, sent content %q, audited %v; want %d naming %s, deleted %t, "+
					"sent %q, audited %v", status, body, deleted, sent, audits, tt.status, tt.need, tt.deleted,
					tt.sent, tt.audits)
			}
		})
	}
}

// A source already removed from Proxmox (another tab, or Proxmox's own GUI): the
// read ahead of the delete dies "does not exist", which is a 404, not a 502.
func TestRemovingAGoneImportSourceIsNotFound(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	deleted := false
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/storage/store01" {
			return false
		}
		mu.Lock()
		deleted = deleted || r.Method == http.MethodDelete
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"data":null,"message":"storage 'store01' does not exist\n"}`))
		return true
	}}
	path := importSourceScope + "/:storage"
	app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:vm_import"), fiber.MethodDelete, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMImportHandler(q, backupRunEncKey, nil).DeleteImportSource
		})
	dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID)}}
	req := httptest.NewRequest(http.MethodDelete, vmImportRoute(path), nil)
	req.Header.Set("X-Test-User", "yes")
	status, body := sendBody(t, app, req)
	mu.Lock()
	defer mu.Unlock()
	if status != http.StatusNotFound || deleted {
		t.Errorf("answered %d %s, deleted %t; want 404 and nothing deleted", status, body, deleted)
	}
}

// Proxmox's import reads an OVA or OVF file or an ESXi guest and dies for
// anything else, a bare disk image included: the caller's choice, so 400 in
// its words, not 502. A die that is not the caller's stays 502.
func TestImportMetadataRefusalAnswersInProxmoxsWords(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		die  string
		want int
	}{
		{"invalid format", http.StatusBadRequest},
		{"storage 'store01' is not activated", http.StatusBadGateway},
	} {
		t.Run(tc.die, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/pve-01/storage/store01/import-metadata" {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = fmt.Fprintf(w, `{"data":null,"message":"%s\n"}`, tc.die)
				return true
			}}
			app, dbtx := newPVEAppAs(t, pve, grantsOf("view:vm_import"), fiber.MethodPost, clusterScope+"/import-metadata",
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMImportHandler(q, backupRunEncKey, nil).GetImportMetadata
				})
			dbtx.lookups = map[string]any{
				"GetNodeByClusterAndName": db.Node{ClusterID: uuid.MustParse(testClusterID), Name: "pve-01"},
				"GetCluster":              db.Cluster{ID: uuid.MustParse(testClusterID)},
			}
			req := httptest.NewRequest(http.MethodPost, vmImportRoute(clusterScope+"/import-metadata"),
				strings.NewReader(`{"node":"pve-01","storage":"store01","volume":"import/linux01.qcow2"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			if status, body := sendBody(t, app, req); status != tc.want || !strings.Contains(string(body), tc.die) {
				t.Errorf("answered %d %s, want %d in Proxmox's words", status, body, tc.want)
			}
		})
	}
}

// A job records its source volume with its storage, also when the caller named
// the volume relative to it (as Proxmox's own API does): removing a source finds
// the imports still reading it by that storage.
func TestStartingAnImportRecordsItsSourceWithItsStorage(t *testing.T) {
	t.Parallel()
	for _, volume := range []string{"import/linux01.ova", "store01:import/linux01.ova"} {
		t.Run(volume, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/pve-01/storage/store01/import-metadata" {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"type":"vm","source":"ova","create-args":{},"disks":{},"net":{}}}`))
				return true
			}}
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:vm_import", "manage:vm"), fiber.MethodPost, importScope,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMImportHandler(q, backupRunEncKey, nil).StartVMImport
				})
			dbtx.lookups = map[string]any{
				"GetNodeByClusterAndName": db.Node{ClusterID: uuid.MustParse(testClusterID), Name: "pve-01"},
				"GetCluster":              db.Cluster{ID: uuid.MustParse(testClusterID)},
				// Refused, so the start stops at the row it asked to write.
				"InsertVMImportJob": errors.New("the database refused the write"),
			}
			body := `{"node":"pve-01","storage":"store01","volume":"` + volume +
				`","target_node":"pve-01","target_storage":"store02","vmid":101}`
			req := httptest.NewRequest(http.MethodPost, vmImportRoute(importScope), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			sendBody(t, app, req)
			// InsertVMImportJob's arguments: cluster_id, source_acquisition, source_format, source_ref, …
			if args := dbtx.askedWith["InsertVMImportJob"]; len(args) < 4 || args[3] != "store01:import/linux01.ova" {
				t.Errorf("recorded the source as %v, want store01:import/linux01.ova", args)
			}
		})
	}
}

// A cancel asks Proxmox only for what the caller may do there. delete_vm destroys
// the guest, so it needs delete:vm, checked before the job is read; a live
// import's VM stops with its task, so that cancel needs execute:vm; and an import
// whose create never reached Proxmox has no guest of its own, so nothing is destroyed.
func TestCancellingAnImportSendsOnlyWhatTheCallerMay(t *testing.T) {
	t.Parallel()
	running := db.VmImportJob{ID: uuid.MustParse(testImportJobID), ClusterID: uuid.MustParse(testClusterID),
		TargetNode: "pve-01", TargetVmid: 101, Status: "running",
		Upid: "UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:qmcreate:101:user@pam!test:"}
	live := running
	live.OptionsJson = json.RawMessage(`{"live_import":true}`)
	unsent := running
	unsent.Status, unsent.Upid = "pending", ""
	both := grantsOf("manage:vm_import", "delete:vm")
	tests := []struct {
		name   string
		grants map[string]bool
		body   string
		job    db.VmImportJob
		status int
		need   string   // in the answer
		sent   []string // what Proxmox was asked, in order
		read   bool     // whether the job was read
	}{
		{"delete_vm without delete:vm: refused before the job is read", grantsOf("manage:vm_import"),
			`{"delete_vm":true}`, running, 403, "delete:vm", nil, false},
		{"a live import without execute:vm: refused, and its VM is not stopped", grantsOf("manage:vm_import"),
			`{}`, live, 403, "execute:vm", nil, true},
		{"delete_vm on an import that never reached Proxmox destroys nothing", both,
			`{"delete_vm":true}`, unsent, 200, `"cancelled"`, nil, true},
		{"delete_vm on a running import: its task stopped, then its VM destroyed", both,
			`{"delete_vm":true}`, running, 200, `"cancelled"`, []string{"stop", "destroy"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sent []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				what, answer := "", `{"data":null}`
				switch {
				case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api2/json/nodes/pve-01/tasks/"):
					what = "stop"
				case r.Method == http.MethodDelete && r.URL.Path == "/api2/json/nodes/pve-01/qemu/101":
					what, answer = "destroy", `{"data":"UPID:pve-01:0000A1B3:00C0FFEF:66F1A2B4:qmdestroy:101:user@pam!test:"}`
				default:
					return false
				}
				mu.Lock()
				sent = append(sent, what)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(answer))
				return true
			}}
			path := importScope + "/:id/cancel"
			app, dbtx := newPVEAppAs(t, pve, tt.grants, fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMImportHandler(q, backupRunEncKey, nil).CancelVMImport
				})
			dbtx.lookups = map[string]any{"GetVMImportJob": tt.job, "GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID)}}
			dbtx.execs = []string{"CancelVMImportJob"}
			req := httptest.NewRequest(http.MethodPost, vmImportRoute(path), strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			mu.Lock()
			defer mu.Unlock()
			cancelled := slices.Contains(dbtx.executed, "CancelVMImportJob")
			read := slices.Contains(dbtx.asked, "GetVMImportJob")
			if status != tt.status || !strings.Contains(string(body), tt.need) || !slices.Equal(sent, tt.sent) ||
				cancelled != (tt.status == 200) || read != tt.read {
				t.Errorf("answered %d %s after asking Proxmox %v, job read %t, cancelled %t; want %d naming %s "+
					"after %v, read %t", status, body, sent, read, cancelled, tt.status, tt.need, tt.sent, tt.read)
			}
		})
	}
}

// probeVMImportEndpoint is a declared VM-import endpoint with its handler
// swapped for a capture.
func probeVMImportEndpoint(t *testing.T, method, path string, cap *capture) Endpoint {
	t.Helper()
	e := declaredEndpoint(t, method, path)
	e.Handler = cap.handler()
	e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
	return e
}

// TestVMImportRequiredSetsMatchTheHandlers pins each body's required SET
// against what the handler refused before the migration, derived from
// `git show HEAD:internal/api/handlers/vm_import.go`.
//
// `node` on the two source-reading routes is the one addition, and it is not
// a tightening of behaviour: resolveNode answers "node is required" for an
// empty one on the metadata route, and proxmox.validateNodeName answers
// "node name is required" on the import, so a request without it has
// always failed — the rejection now names the field instead of arriving as
// an upstream sentence.
func TestVMImportRequiredSetsMatchTheHandlers(t *testing.T) {
	for _, tt := range []struct {
		method string
		path   string
		want   []string
	}{
		{fiber.MethodPost, clusterScope + "/import-metadata",
			[]string{"cluster_id", "node", "storage", "volume"}},
		{fiber.MethodGet, clusterScope + "/vm-import-sources/content",
			[]string{"cluster_id", "node", "storage"}},
		{fiber.MethodPost, clusterScope + "/vm-import-sources/esxi",
			[]string{"cluster_id", "password", "server", "storage", "username"}},
		{fiber.MethodPost, clusterScope + "/vm-import-sources/enable-content",
			[]string{"cluster_id", "storage"}},
		{fiber.MethodPost, clusterScope + "/vm-imports",
			[]string{"cluster_id", "node", "storage", "target_node", "target_storage", "volume"}},
		{fiber.MethodGet, clusterScope + "/query-url-metadata",
			[]string{"cluster_id", "url"}},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			e := declaredEndpoint(t, tt.method, tt.path)
			var got []string
			for name, prop := range e.Parameters {
				if !prop.Optional {
					got = append(got, name)
				}
			}
			sort.Strings(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("required parameters = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestEsxiPasswordCannotTravelInTheQueryString is what declaring the
// credential buys beyond validation: checkMisplaced refuses a declared body
// parameter that arrives as a query parameter, so it cannot be moved into a
// URL that proxies and access logs record.
func TestEsxiPasswordCannotTravelInTheQueryString(t *testing.T) {
	const path = clusterScope + "/vm-import-sources/esxi"
	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeVMImportEndpoint(t, fiber.MethodPost, path, cap))
	body := `{"storage":"esxi01","server":"esxi.example.com","username":"root@pam","password":"s"}`
	target := vmImportRoute(path) + "?password=leaked"
	status, env := send(t, app, jsonRequest(http.MethodPost, target, body))
	if status != fiber.StatusBadRequest {
		t.Fatalf("status = %d (%q), want 400", status, env.Message)
	}
	if !strings.Contains(env.Message, "request body") {
		t.Errorf("message = %q, want it to say the parameter belongs in the body", env.Message)
	}
	if cap.called {
		t.Error("the handler ran for a request that carried a credential in the URL")
	}
}

// TestStartImportKeepsItsSentinels is the compatibility assertion for this
// domain.
//
// Three shapes have to survive, and each one is a request the wizard
// actually sends: source_acquisition:"" (a file already staged on the
// storage), vmid:0 (allocate the next free one), and the three *bool guest
// overrides omitted entirely (keep whatever the source metadata derived).
func TestStartImportKeepsItsSentinels(t *testing.T) {
	const path = clusterScope + "/vm-imports"
	e := declaredEndpoint(t, fiber.MethodPost, path)

	if !slices.Contains(e.Parameters["source_acquisition"].Enum, "") {
		t.Errorf("source_acquisition's enum %v drops the empty spelling, which the handler reads as "+
			"\"staged\" and the wizard sends", e.Parameters["source_acquisition"].Enum)
	}
	if got := e.Parameters["vmid"].Default; got != nil {
		t.Errorf("vmid declares default %#v; it must have NONE, because 0 already means "+
			"\"allocate the next free one\"", got)
	}
	if min := e.Parameters["vmid"].Minimum; min == nil || *min != 0 {
		t.Errorf("vmid declares minimum %v, want 0 — the auto-allocate sentinel", min)
	}
	for _, name := range []string{"onboot", "agent", "numa", "firewall"} {
		prop := e.Parameters[name]
		if prop.Type != "boolean" || !prop.Optional {
			t.Errorf("%s is %s/optional=%v, want an optional boolean", name, prop.Type, prop.Optional)
		}
		if prop.Default != nil {
			t.Errorf("%s declares default %#v; it must have NONE — an omitted one keeps the "+
				"source-derived value, and a default would document it as written", name, prop.Default)
		}
	}

	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeVMImportEndpoint(t, fiber.MethodPost, path, cap))
	body := `{"node":"pve-01","storage":"store01","volume":"store01:import/appliance.ova",` +
		`"target_node":"pve-01","target_storage":"store01","source_acquisition":"","vmid":0}`
	status, env := send(t, app, jsonRequest(http.MethodPost, vmImportRoute(path), body))
	if status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204 — this is what the import wizard sends", status, env.Message)
	}
	if got := cap.params.String("source_acquisition"); got != "" {
		t.Errorf("source_acquisition = %q, want the empty sentinel to survive", got)
	}
	if got := cap.params.Int("vmid"); got != 0 {
		t.Errorf("vmid = %d, want 0", got)
	}
	for _, name := range []string{"onboot", "agent", "numa"} {
		if _, supplied := cap.params.OptBool(name); supplied {
			t.Errorf("%s reads as supplied on a body that omitted it; the import would write the key", name)
		}
	}

	// An explicit VMID below Proxmox's floor is still the handler's to
	// refuse — 0 and 100..999999999 are two disjoint ranges and one numeric
	// bound pair cannot express the gap — but the schema still catches the
	// ceiling.
	cap = &capture{}
	app = newRegistryApp(t, noAuth(), probeVMImportEndpoint(t, fiber.MethodPost, path, cap))
	over := `{"node":"pve-01","storage":"store01","volume":"store01:import/a.ova",` +
		`"target_node":"pve-01","target_storage":"store01","vmid":1000000000}`
	if status, _ := send(t, app, jsonRequest(http.MethodPost, vmImportRoute(path), over)); status != fiber.StatusBadRequest {
		t.Errorf("status = %d, want 400 for a vmid above Proxmox's ceiling", status)
	}
}

// TestQueryURLMetadataNodeTakesTheEmptySentinel pins the other compatibility
// decision: pickImportNode branches on `nodeName != ""`, and every
// registered format rejects the empty string, so the parameter carries a
// pattern rather than the node-name format.
func TestQueryURLMetadataNodeTakesTheEmptySentinel(t *testing.T) {
	const path = clusterScope + "/query-url-metadata"
	e := declaredEndpoint(t, fiber.MethodGet, path)
	if e.Parameters["node"].Format != "" {
		t.Errorf("node declares format %q; the empty sentinel would be rejected by any of them",
			e.Parameters["node"].Format)
	}
	re := regexp.MustCompile(e.Parameters["node"].Pattern)
	if !re.MatchString("") {
		t.Error("node's pattern refuses the empty string, which means \"any online node\"")
	}
	for _, bad := range []string{".", "..", "../etc"} {
		if re.MatchString(bad) {
			t.Errorf("node's pattern accepts %q", bad)
		}
	}

	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeVMImportEndpoint(t, fiber.MethodGet, path, cap))
	target := vmImportRoute(path) + "?url=https%3A%2F%2Fexample.com%2Fa.ova&node="
	status, env := send(t, app, httptest.NewRequest(http.MethodGet, target, nil))
	if status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204 — an empty node has always meant \"any online node\"", status, env.Message)
	}
}

// TestEveryVMImportEndpointIsDocumented holds the declarations to the
// standard that makes this whole effort worth doing.
func TestEveryVMImportEndpointIsDocumented(t *testing.T) {
	for key, e := range declaredVMImportEndpoints(t) {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has no description", key)
		}
		if e.Group != "VM Import" {
			t.Errorf("%s is in group %q, want VM Import", key, e.Group)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s: parameter %q has no description", key, name)
			}
		}
	}
}

// TestQueryURLMetadataForwardsVerifyCertificates: Download from URL's Query URL asks the storage's node with
// Proxmox's verify-certificates (pve-manager API2/Nodes.pm query_url_metadata), sent only when chosen.
func TestQueryURLMetadataForwardsVerifyCertificates(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ query, want string }{
		{"&verify-certificates=0", "url=https%3A%2F%2Fexample.com%2Flinux01.iso&verify-certificates=0"},
		{"", "url=https%3A%2F%2Fexample.com%2Flinux01.iso"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var asked []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/nodes/pve-01/query-url-metadata" {
					return false
				}
				mu.Lock()
				asked = append(asked, r.URL.RawQuery)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"filename":"linux01.iso","size":4,"mimetype":"application/octet-stream"}}`))
				return true
			}}
			path := clusterScope + "/query-url-metadata"
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:storage"), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMImportHandler(q, backupRunEncKey, nil).QueryURLMetadata
				})
			dbtx.lookups = map[string]any{
				"GetNodeByClusterAndName": db.Node{ClusterID: uuid.MustParse(testClusterID), Name: "pve-01"},
			}
			req := httptest.NewRequest(http.MethodGet, vmImportRoute(path)+
				"?url=https%3A%2F%2Fexample.com%2Flinux01.iso&node=pve-01"+tt.query, nil)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			mu.Lock()
			defer mu.Unlock()
			if status != http.StatusOK || !slices.Equal(asked, []string{tt.want}) {
				t.Errorf("answered %d %s after asking %q; want 200 after %q", status, body, asked, tt.want)
			}
		})
	}
}
