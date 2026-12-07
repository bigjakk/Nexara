package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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
// registry_storage.go that quietly loosened a parameter would show up here.

// storageRouteCount is how many endpoints registerStorageEndpoints
// declares. See vmRouteCount in registry_vms_test.go for why the registry
// total is a sum of per-domain constants rather than one number.
//
// TWELVE, not thirteen: DELETE .../storage/:storage_id/content/* is still
// registered in router.go because its volume id is a greedy wildcard the
// parameter schema cannot describe. See
// TestStorageDeleteContentIsStillLegacy, which pins that on purpose rather
// than leaving it to be noticed as a gap.
const storageRouteCount = 14

// storageScanRouteCount is registerStorageScanEndpoints: nfs, cifs, lvm, lvmthin, zfs.
const storageScanRouteCount = 5

// storagePluginRouteCount is registerStoragePluginEndpoints: plugins/storage.
const storagePluginRouteCount = 1

const testStorageID = "9e8d7c6b-5a49-4382-9271-000000000012"

// storageRoute renders one storage route's path with the test ids
// substituted.
func storageRoute(path string) string {
	return strings.NewReplacer(
		":cluster_id", testClusterID,
		":storage_id", testStorageID,
	).Replace(path)
}

// storageRoutesOutsideTheClusterCheckShape is this domain's half of the
// registry-wide exception list in registry_vms_test.go: the two routes in
// this domain that do not hoist.
var storageRoutesOutsideTheClusterCheckShape = map[string]string{
	"POST /api/v1/clusters/:cluster_id/storage/:storage_id/upload": "Deferred: the grant depends on the " +
		"content type, which does not exist until the multipart body is being read",
	"POST /api/v1/clusters/:cluster_id/storage": "Deferred: a pbs_server_id in the body adds a check on " +
		"that PBS server, whose scope only its row says",
}

// storageLegacyPermissions is what each handler checked with hand-placed calls BEFORE Phase 6d,
// transcribed from `git show HEAD:` over handlers/storage.go and storage_templates.go at be1379f: 12
// requireClusterPerm calls and 2 hasClusterPerm calls across the 13 routes. shape says what the
// declaration must be and calls how many permission calls the handler made: ten of the twelve migrated
// routes hoist their single call into middleware, the upload keeps BOTH of its own (which is what
// Deferred means), and the thirteenth route's call is not in this table (see
// TestStorageDeleteContentIsStillLegacy). The create hoisted its call until it took pbs_server_id, whose
// check on a PBS server only the body names; it keeps that call now. A Deferred row's names are the
// grants its Description must spell out, and decider is what its reason must name.
var storageLegacyPermissions = map[string]struct {
	permission string
	shape      string
	calls      int
	names      []string
	decider    string
}{
	"GET /api/v1/clusters/:cluster_id/storage": {"view:storage", "Check", 1, nil, ""},
	"POST /api/v1/clusters/:cluster_id/storage": {"manage:storage", "Deferred", 1,
		[]string{"manage:storage", "manage:pbs"}, "pbsSourceSettings"},
	"GET /api/v1/clusters/:cluster_id/storage/:storage_id/config":  {"view:storage", "Check", 1, nil, ""},
	"PUT /api/v1/clusters/:cluster_id/storage/:storage_id":         {"manage:storage", "Check", 1, nil, ""},
	"DELETE /api/v1/clusters/:cluster_id/storage/:storage_id":      {"delete:storage", "Check", 1, nil, ""},
	"GET /api/v1/clusters/:cluster_id/storage/:storage_id/content": {"view:storage", "Check", 1, nil, ""},
	"POST /api/v1/clusters/:cluster_id/storage/:storage_id/upload": {"manage:storage", "Deferred", 2,
		[]string{"manage:storage", "manage:vm_import"}, "hasClusterPerm"},
	"POST /api/v1/clusters/:cluster_id/storage/:storage_id/oci-pull":     {"manage:storage", "Check", 1, nil, ""},
	"POST /api/v1/clusters/:cluster_id/storage/:storage_id/download-url": {"manage:storage", "Check", 1, nil, ""},
	"POST /api/v1/clusters/:cluster_id/storage/:storage_id/appliances":   {"manage:storage", "Check", 1, nil, ""},
	"GET /api/v1/clusters/:cluster_id/storage/:storage_id/appliances":    {"view:storage", "Check", 1, nil, ""},
	"GET /api/v1/clusters/:cluster_id/nodes/:node_name/storage":          {"view:storage", "Check", 1, nil, ""},
	"GET /api/v1/clusters/:cluster_id/appliances":                        {"view:storage", "Check", 1, nil, ""},
	"GET /api/v1/clusters/:cluster_id/scan/iscsi":                        {"manage:storage", "Check", 1, nil, ""},
}

// declaredStorageEndpoints returns every declaration in this domain, keyed
// "METHOD path".
func declaredStorageEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	return declaredEndpointsWhere(t, keyedIn(storageLegacyPermissions))
}

// TestStorageRoutesDeclareTheSamePermissionTheyEnforced is the tally that
// makes this migration a refactor rather than a change.
func TestStorageRoutesDeclareTheSamePermissionTheyEnforced(t *testing.T) {
	declared := declaredStorageEndpoints(t)
	if len(declared) != storageRouteCount {
		t.Fatalf("the registry declares %d storage routes, want %d", len(declared), storageRouteCount)
	}
	if len(storageLegacyPermissions) != storageRouteCount {
		t.Fatalf("storageLegacyPermissions has %d entries, want %d — the table must cover every route",
			len(storageLegacyPermissions), storageRouteCount)
	}

	var hoisted, kept int
	byPermission := map[string]int{}
	for key, want := range storageLegacyPermissions {
		e, ok := declared[key]
		if !ok {
			t.Errorf("%s was gated %s before the migration but is not declared in the registry", key, want.permission)
			continue
		}
		switch want.shape {
		case "Check":
			hoisted += want.calls
			if e.Permissions.Check == nil {
				t.Errorf("%s declares %q rather than a Check; its cluster is the first parameter in its own path",
					key, e.Permissions.Describe())
				continue
			}
			if got := e.Permissions.Describe(); got != want.permission {
				t.Errorf("%s declares %q but the handler enforced %q before the migration", key, got, want.permission)
			}
			if e.Permissions.Check.Scope != ScopeCluster {
				t.Errorf("%s is %s-scoped; requireClusterPerm resolved the cluster from the path",
					key, e.Permissions.Check.Scope)
			}
			byPermission[want.permission]++
		case "Deferred":
			kept += want.calls
			if e.Permissions.Deferred == "" {
				t.Errorf("%s declares %q, want Deferred: its grant depends on the body",
					key, e.Permissions.Describe())
				continue
			}
			// A Deferred route renders as the bare word "deferred", so the
			// permissions an operator needs have to survive in the prose —
			// BOTH of them, since holding only one of the two opens only part
			// of the endpoint.
			for _, perm := range want.names {
				if !strings.Contains(e.Description, perm) {
					t.Errorf("%s is Deferred but its Description never names %q, so the docs tell an "+
						"operator building a role nothing: %q", key, perm, e.Description)
				}
			}
			// And the reason has to name what the handler actually does, so
			// the next reader can go and check that it still does it.
			if !strings.Contains(e.Permissions.Deferred, want.decider) {
				t.Errorf("%s: the Deferred reason does not name %s, which is what makes the "+
					"decision: %q", key, want.decider, e.Permissions.Deferred)
			}
		default:
			t.Fatalf("%s: unknown shape %q in the tally", key, want.shape)
		}
	}
	if hoisted != 12 || kept != 3 {
		t.Errorf("the tally moves %d permission call(s) into middleware and keeps %d in handlers, want 12 / 3",
			hoisted, kept)
	}

	// The per-permission breakdown of the hoisted eleven, so a failure says
	// WHICH pair drifted rather than only that the total moved.
	for _, tt := range []struct {
		permission string
		routes     int
	}{
		{"view:storage", 6},
		{"manage:storage", 5},
		{"delete:storage", 1},
	} {
		if byPermission[tt.permission] != tt.routes {
			t.Errorf("%d routes declare %s, want %d", byPermission[tt.permission], tt.permission, tt.routes)
		}
	}

}

// TestEveryDeclaredStorageRouteIsInTheTally is the other direction of the tally, a SEPARATE test on
// purpose: reading `declared` rather than the registry would make it vacuous (declaredStorageEndpoints
// filters on membership in storageLegacyPermissions, so every key is listed by construction), and
// sharing the tally's body would never reach the loop in the one situation it exists for (the tally opens
// with two t.Fatalf count checks, which a newly declared route trips first, reporting the count instead of
// naming the route). Two of this domain's routes hang off the cluster rather than storageScope, so they are
// named rather than swept by a prefix.
func TestEveryDeclaredStorageRouteIsInTheTally(t *testing.T) {
	clusterRooted := map[string]bool{
		"GET " + clusterScope + "/appliances":      true,
		"GET " + clusterScope + "/scan/iscsi":      true,
		"GET " + nodeScope + "/:node_name/storage": true,
	}
	s := sharedRouteStub(t)
	seen := 0
	for _, e := range s.registry.Endpoints() {
		key := e.Method + " " + e.Path
		if !strings.HasPrefix(e.Path, storageScope) && !clusterRooted[key] {
			continue
		}
		seen++
		_, inHistoryTally := historyRoutesOutsideTheClusterCheckShape[key]
		_, inMetaTally := storageMetaPermissions[key]
		if _, listed := storageLegacyPermissions[key]; listed || inHistoryTally || inMetaTally {
			continue
		}
		t.Errorf("%s is declared but is in neither storageLegacyPermissions nor storageMetaPermissions — a new storage route must be "+
			"added to a tally, or the tally stops being a review surface", key)
	}
	if seen == 0 {
		t.Fatal("no declared route matched the storage scope; this guard would pass vacuously")
	}
}

// TestStorageDeleteContentIsStillLegacy pins the one route this migration deliberately left behind, so
// "12 of 13" is an assertion rather than something a reader has to notice. Its volume id is a greedy
// wildcard segment, which checkPathParams refuses outright (the single piece of a path that reaches a
// handler unvalidated and un-normalized); declaring it means reshaping the route, which every caller's
// percent-encoding would have to agree on. Both halves are asserted: the route is NOT in the registry, and
// the registry would refuse it if declared as-is, which keeps this from being a note nobody re-reads.
func TestStorageDeleteContentIsStillLegacy(t *testing.T) {
	const path = clusterScope + "/storage/:storage_id/content/*"

	s := sharedRouteStub(t)
	for _, e := range s.registry.Endpoints() {
		if e.Path == path {
			t.Fatalf("%s %s is declared, but a wildcard path cannot carry a parameter schema", e.Method, e.Path)
		}
	}

	// It is still mounted — as a LEGACY route, which is what the ratchet
	// records. A route that vanished entirely would be an outage, not a
	// migration.
	var mounted bool
	for _, r := range s.app.GetRoutes(true) {
		if r.Method == fiber.MethodDelete && normalizeRoutePath(r.Path) == path {
			mounted = true
		}
	}
	if !mounted {
		t.Error("the delete-content route is neither declared nor mounted; it has been lost, not deferred")
	}

	// And declaring it would be refused, rather than silently accepted with
	// an unvalidated segment.
	err := NewRegistry().register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        path,
		Description: "synthetic probe for the wildcard refusal",
		Group:       "Storage",
		Permissions: clusterCheck("delete", "storage"),
		Parameters:  clusterParams(nil),
		Handler:     noopParamsHandler,
	})
	if err == nil {
		t.Fatal("Register accepted a wildcard path; the reason this route stays legacy no longer holds")
	}
	if !strings.Contains(err.Error(), "wildcard") {
		t.Errorf("Register refused the wildcard path for the wrong reason: %v", err)
	}
}

// probeStorageEndpoint is a declared storage endpoint with its handler
// swapped for a capture.
func probeStorageEndpoint(t *testing.T, method, path string, cap *capture) Endpoint {
	t.Helper()
	e := declaredEndpoint(t, method, path)
	e.Handler = cap.handler()
	e.Permissions = Permissions{SelfService: "parameter fixture; authorization is exercised separately"}
	return e
}

// TestStorageUploadDeclaresNoBodyParameter keeps the streamed upload streaming. Nexara runs Fiber with
// StreamRequestBody and DisablePreParseMultipartForm so an ISO is never buffered; c.Body() defeats both
// (fasthttp drains the whole stream into one buffer and closes it) and Endpoint.extract calls bodyValues
// on every mutating verb. bodyValues gates on the Content-Type BEFORE asking for the body, so a multipart
// request never reaches c.Body(); declaring a body parameter would ALSO make the body "required",
// turning that gate into a 400 for every upload. The declaration is path-parameters-only, and this pins it.
func TestStorageUploadDeclaresNoBodyParameter(t *testing.T) {
	const path = clusterScope + "/storage/:storage_id/upload"
	e := declaredEndpoint(t, fiber.MethodPost, path)

	names := make([]string, 0, len(e.Parameters))
	for name := range e.Parameters {
		names = append(names, name)
	}
	sort.Strings(names)
	if want := []string{"cluster_id", "storage_id"}; !slices.Equal(names, want) {
		t.Fatalf("the upload declares parameters %v, want only the path ones %v — a body parameter here "+
			"would make bodyValues demand a JSON body and 400 every multipart upload", names, want)
	}
	if e.declaresBodyParam() {
		t.Error("the upload declares a body parameter; extract would then require a JSON body")
	}

	// End to end: a multipart request reaches the handler with the stream
	// intact, which is the behaviour the two facts above exist to protect.
	cap := &capture{}
	app := newRegistryApp(t, noAuth(), probeStorageEndpoint(t, fiber.MethodPost, path, cap))
	body := "--b\r\nContent-Disposition: form-data; name=\"content\"\r\n\r\niso\r\n--b--\r\n"
	req := httptest.NewRequest(http.MethodPost, storageRoute(path), strings.NewReader(body))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	status, env := send(t, app, req)
	if status != fiber.StatusNoContent {
		t.Fatalf("status = %d (%q), want 204 — a multipart upload must not be read as JSON", status, env.Message)
	}
	if !cap.called {
		t.Error("the handler did not run for a multipart upload")
	}
}

// TestStorageCreateRequiresOnlyWhatTheHandlerDid pins the create body's
// required SET against what the handler refused, derived from
// `git show HEAD:internal/api/handlers/storage.go`: an empty `storage` and
// a `type` outside validStorageTypes. `params` was never required — a
// plugin with no settings is created with none.
func TestStorageCreateRequiresOnlyWhatTheHandlerDid(t *testing.T) {
	e := declaredEndpoint(t, fiber.MethodPost, storageScope)
	var got []string
	for name, prop := range e.Parameters {
		if name == "cluster_id" {
			continue
		}
		if !prop.Optional {
			got = append(got, name)
		}
	}
	sort.Strings(got)
	if want := []string{"storage", "type"}; !slices.Equal(got, want) {
		t.Errorf("required parameters = %v, want %v", got, want)
	}

	// The type is a spelling, not a list: a third-party plugin's type is
	// checked against Proxmox's own list by the handler.
	if len(e.Parameters["type"].Enum) != 0 {
		t.Errorf("the type has an enum %v, which would refuse a third-party plugin", e.Parameters["type"].Enum)
	}

	for _, tt := range []struct {
		name string
		body string
		want int
	}{
		{"a dir pool with no settings", `{"storage":"store01","type":"dir"}`, fiber.StatusNoContent},
		{"a dir pool with settings", `{"storage":"store01","type":"dir","params":{"path":"/mnt/store01"}}`, fiber.StatusNoContent},
		{"no storage name", `{"type":"dir"}`, fiber.StatusBadRequest},
		{"an empty storage name", `{"storage":"","type":"dir"}`, fiber.StatusBadRequest},
		{"no type", `{"storage":"store01"}`, fiber.StatusBadRequest},
		{"a type that is no name", `{"storage":"store01","type":"n t/fs"}`, fiber.StatusBadRequest},
		// The settings can only arrive inside params now; spreading them
		// across the top level used to be silently dropped.
		{"a setting at the top level", `{"storage":"store01","type":"dir","path":"/mnt/store01"}`, fiber.StatusBadRequest},
		{"a misspelled key", `{"storage":"store01","type":"dir","parms":{}}`, fiber.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeStorageEndpoint(t, fiber.MethodPost, storageScope, cap))
			status, env := send(t, app, jsonRequest(http.MethodPost, storageRoute(storageScope), tt.body))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
			if tt.want == fiber.StatusBadRequest && cap.called {
				t.Error("the handler ran for a request the schema rejected")
			}
		})
	}
}

// TestStorageUpdateRequiresNothing pins the other half of the asymmetry:
// the update handler bound its body and required NOTHING, so a PUT
// carrying only `delete`, or an empty object, is a working request.
func TestStorageUpdateRequiresNothing(t *testing.T) {
	const path = storageScope + "/:storage_id"
	e := declaredEndpoint(t, fiber.MethodPut, path)
	var required []string
	for name, prop := range e.Parameters {
		if !prop.Optional {
			required = append(required, name)
		}
	}
	sort.Strings(required)
	if want := []string{"cluster_id", "storage_id"}; !slices.Equal(required, want) {
		t.Errorf("the update's required set is %v, want only the path parameters %v", required, want)
	}

	for _, tt := range []struct {
		body string
		want int
	}{
		{`{}`, fiber.StatusNoContent},
		{`{"delete":"nodes"}`, fiber.StatusNoContent},
		// The longest list the dialog sends.
		{`{"delete":"nodes,encryption-key"}`, fiber.StatusNoContent},
		// Which names may be cleared is Proxmox's to decide per plugin, so the
		// schema passes any list — path is fixed for a dir pool and Proxmox
		// itself refuses it. See TestStorageUpdateForwardsTheDeleteListAndRefusesAContradiction
		// in internal/api/handlers for what is forwarded and what is refused.
		{`{"delete":"path,mkdir"}`, fiber.StatusNoContent},
		{`{"params":{"path":"/mnt/store01"}}`, fiber.StatusNoContent},
		{`{"params":{"path":"/mnt/store01"},"delete":"nodes"}`, fiber.StatusNoContent},
		// An Object parameter asserts only "this is a JSON object", so a
		// nested value inside params passes the SCHEMA and is refused one
		// layer on by stringMap, which names the key. That split is
		// deliberate — apischema has no nested-properties field — and
		// stringMap's own rejection is covered in
		// internal/api/handlers/params_test.go rather than here, where the
		// probe has swapped the real handler out.
		{`{"params":{"path":"/mnt/store01","mkdir":"1"}}`, fiber.StatusNoContent},
		{`{"storage":"store01"}`, fiber.StatusBadRequest},
		{`{"params":"not-an-object"}`, fiber.StatusBadRequest},
	} {
		t.Run(tt.body, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeStorageEndpoint(t, fiber.MethodPut, path, cap))
			status, env := send(t, app, jsonRequest(http.MethodPut, storageRoute(path), tt.body))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
		})
	}
}

// TestStorageWriteRoutesDocumentTheGeneratedKeyAndTheDeleteList holds the two
// storage write declarations to documenting what their handlers now do. The
// declaration IS the published reference — /api/v1/api-docs renders each
// Description and each parameter's Typetext and Description — and Endpoint
// has no response schema, so the one optional response field,
// generated_encryption_key, can only be documented in the prose.
func TestStorageWriteRoutesDocumentTheGeneratedKeyAndTheDeleteList(t *testing.T) {
	for _, route := range []struct{ method, path string }{
		{fiber.MethodPost, storageScope},
		{fiber.MethodPut, storageScope + "/:storage_id"},
	} {
		e := declaredEndpoint(t, route.method, route.path)
		for _, want := range []string{"generated_encryption_key", "autogen", "keeps no copy"} {
			if !strings.Contains(e.Description, want) {
				t.Errorf("%s %s: the description never says %q, so the API docs do not tell a caller "+
					"that the response can carry a key it gets exactly once: %q",
					route.method, route.path, want, e.Description)
			}
		}
	}

	// The delete list forwards any setting name, so the docs have to say who
	// decides which names are good (Proxmox), how the list is separated, what
	// removing the encryption key does, and the one refusal Nexara adds.
	del := declaredEndpoint(t, fiber.MethodPut, storageScope+"/:storage_id").Parameters["delete"]
	if want := "<key>[,<key>...]"; del.Typetext != want {
		t.Errorf("delete's typetext is %q, want %q", del.Typetext, want)
	}
	for _, want := range []string{
		"semicolons or spaces",
		"Proxmox refuses a name that is not a setting of the pool's type",
		"encryption-key removes a pbs pool's client encryption key",
		"Clearing a setting params also sets is refused",
	} {
		if !strings.Contains(del.Description, want) {
			t.Errorf("delete's description never says %q, so the docs do not tell a caller what it accepts: %q",
				want, del.Description)
		}
	}
}

// TestStorageDownloadURLRequiredSetAndChecksumIsNotPaired pins the download body against what the handler
// AND the Proxmox client enforced between them. url was never checked by the handler but IS refused empty
// by DownloadURLToStorage, so it is required; filename is NOT, because an OVA import may omit it and
// deriveURLFilename fills it in. checksum deliberately carries NO Requires: apischema counts "" as supplied
// while the client's rule is `if params.Checksum != ""`, so a Requires would 400 a caller sending
// checksum:"" as a placeholder, a request this API has always accepted and ignored. The pairing stays in
// DownloadURLToStorage, whose message names both halves.
func TestStorageDownloadURLRequiredSetAndChecksumIsNotPaired(t *testing.T) {
	const path = storageScope + "/:storage_id/download-url"
	e := declaredEndpoint(t, fiber.MethodPost, path)

	var got []string
	for name, prop := range e.Parameters {
		if name == "cluster_id" || name == "storage_id" {
			continue
		}
		if !prop.Optional {
			got = append(got, name)
		}
	}
	sort.Strings(got)
	if want := []string{"content", "url"}; !slices.Equal(got, want) {
		t.Errorf("required parameters = %v, want %v", got, want)
	}
	if !slices.Equal(e.Parameters["content"].Enum, handlers.StorageDownloadContents) {
		t.Errorf("the content enum is %v, want handlers.StorageDownloadContents %v",
			e.Parameters["content"].Enum, handlers.StorageDownloadContents)
	}
	// checksum must NOT declare Requires: apischema counts the empty string
	// as "supplied", while the client's rule is `if params.Checksum != ""`,
	// so a Requires here would 400 a caller sending checksum:"" as a
	// placeholder — a request this API has always accepted and ignored.
	if len(e.Parameters["checksum"].Requires) != 0 {
		t.Errorf("checksum declares Requires %v; an empty checksum reads as supplied, so that would "+
			"reject a request that has always worked", e.Parameters["checksum"].Requires)
	}
	// verify_certificates must carry NO default: the client sends the key
	// only when the caller chose, and Proxmox's own default is to verify.
	if d := e.Parameters["verify_certificates"].Default; d != nil {
		t.Errorf("verify_certificates declares default %#v; it must have NONE — an omitted one leaves "+
			"Proxmox's own default (verify) in force, and a default would document a second copy of it", d)
	}

	for _, tt := range []struct {
		name string
		body string
		want int
	}{
		{"a bare OVA url", `{"url":"https://example.com/a.ova","content":"import"}`, fiber.StatusNoContent},
		{"an iso with a filename", `{"url":"https://example.com/a.iso","content":"iso","filename":"a.iso"}`, fiber.StatusNoContent},
		{"a checksum with its algorithm", `{"url":"https://example.com/a.iso","content":"iso","checksum":"abc","checksum_algorithm":"sha256"}`, fiber.StatusNoContent},
		// Both of these reach the handler: the pairing rule lives in the
		// Proxmox client, which refuses the first and ignores the second. See
		// the Requires note above for why the schema deliberately does not
		// make that call.
		{"a checksum without its algorithm", `{"url":"https://example.com/a.iso","content":"iso","checksum":"abc"}`, fiber.StatusNoContent},
		{"an empty checksum", `{"url":"https://example.com/a.iso","content":"iso","checksum":""}`, fiber.StatusNoContent},
		{"no url", `{"content":"iso"}`, fiber.StatusBadRequest},
		{"an empty url", `{"url":"","content":"iso"}`, fiber.StatusBadRequest},
		{"no content", `{"url":"https://example.com/a.iso"}`, fiber.StatusBadRequest},
		{"a content kind that is none of the three", `{"url":"https://example.com/a.iso","content":"backup"}`, fiber.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeStorageEndpoint(t, fiber.MethodPost, path, cap))
			status, env := send(t, app, jsonRequest(http.MethodPost, storageRoute(path), tt.body))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
			if tt.want == fiber.StatusBadRequest && cap.called {
				t.Error("the handler ran for a request the schema rejected")
			}
		})
	}
}

// TestStorageIDIsDocumentedAsTheNexaraID is the docs assertion an external
// consumer asked for: :storage_id is a Nexara uuid, not the Proxmox
// storage name, and every route that takes one has to say so.
func TestStorageIDIsDocumentedAsTheNexaraID(t *testing.T) {
	seen := 0
	for key, e := range declaredStorageEndpoints(t) {
		prop, ok := e.Parameters["storage_id"]
		if !ok {
			continue
		}
		seen++
		if prop.Format != "uuid" {
			t.Errorf("%s declares storage_id with format %q, want uuid", key, prop.Format)
		}
		if !strings.Contains(prop.Description, "NOT the Proxmox storage name") {
			t.Errorf("%s: storage_id's description does not say it is not the Proxmox storage name, which "+
				"is the confusion an external consumer reported: %q", key, prop.Description)
		}
		if !strings.Contains(prop.Description, "/clusters/{cluster_id}/storage") {
			t.Errorf("%s: storage_id's description does not name the listing that yields one: %q",
				key, prop.Description)
		}
	}
	// config, PUT, DELETE, content, upload, oci-pull, download-url and
	// appliances (POST and GET) — every declared route under /storage/:storage_id.
	if seen != 9 {
		t.Errorf("%d declared storage routes take a :storage_id, want 9; the description check above would "+
			"otherwise cover fewer routes than it claims", seen)
	}
}

// TestStorageScanISCSIPortalIsDeclared covers the one query parameter in
// this domain — the address a NODE is made to dial.
func TestStorageScanISCSIPortalIsDeclared(t *testing.T) {
	const path = clusterScope + "/scan/iscsi"
	e := declaredEndpoint(t, fiber.MethodGet, path)
	if e.Parameters["portal"].Optional {
		t.Error("portal is optional, but the handler refused an empty one")
	}
	if e.Permissions.Describe() != "manage:storage" {
		t.Errorf("the scan declares %q, want manage:storage — discovery makes a node dial a "+
			"caller-supplied address", e.Permissions.Describe())
	}

	for _, tt := range []struct {
		query string
		want  int
	}{
		{"?portal=192.0.2.10", fiber.StatusNoContent},
		{"?portal=192.0.2.10:3260", fiber.StatusNoContent},
		{"", fiber.StatusBadRequest},
		{"?portal=", fiber.StatusBadRequest},
		{"?portl=192.0.2.10", fiber.StatusBadRequest},
	} {
		t.Run(tt.query, func(t *testing.T) {
			cap := &capture{}
			app := newRegistryApp(t, noAuth(), probeStorageEndpoint(t, fiber.MethodGet, path, cap))
			status, env := send(t, app, httptest.NewRequest(http.MethodGet, storageRoute(path)+tt.query, nil))
			if status != tt.want {
				t.Fatalf("status = %d (%q), want %d", status, env.Message, tt.want)
			}
		})
	}
}

// TestStorageContentRouteIsGatedByItsDeclaration proves one of this
// domain's gates end to end — that the declaration is what refuses a
// caller, not a call the handler still makes.
func TestStorageContentRouteIsGatedByItsDeclaration(t *testing.T) {
	const path = storageScope + "/:storage_id/content"
	e := declaredEndpoint(t, fiber.MethodGet, path)
	if e.Permissions.Describe() != "view:storage" {
		t.Fatalf("the content listing declares %q, want view:storage", e.Permissions.Describe())
	}

	cap := &capture{}
	gated := e
	gated.Handler = cap.handler()
	target := storageRoute(path)

	t.Run("a caller holding an unrelated grant is refused", func(t *testing.T) {
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:vm": true}), gated)
		status, _ := send(t, app, authedRequest(http.MethodGet, target))
		if status != fiber.StatusForbidden {
			t.Fatalf("status = %d, want 403", status)
		}
		if cap.called {
			t.Error("the handler ran for a caller without the declared permission")
		}
	})

	t.Run("a caller holding view:storage gets through", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:storage": true}), gated)
		status, env := send(t, app, authedRequest(http.MethodGet, target))
		if status != fiber.StatusNoContent {
			t.Fatalf("status = %d (%q), want 204", status, env.Message)
		}
		if !cap.called {
			t.Error("the handler did not run for a caller holding the declared permission")
		}
	})

	t.Run("an anonymous caller is refused before the gate", func(t *testing.T) {
		cap.called = false
		app := newRegistryApp(t, stubAuth(map[string]bool{"view:storage": true}), gated)
		status, _ := send(t, app, httptest.NewRequest(http.MethodGet, target, nil))
		if status != fiber.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", status)
		}
		if cap.called {
			t.Error("the handler ran for a request carrying no session")
		}
	})
}

// TestEveryStorageEndpointIsDocumented holds the declarations to the
// standard that makes this whole effort worth doing.
func TestEveryStorageEndpointIsDocumented(t *testing.T) {
	for key, e := range declaredStorageEndpoints(t) {
		if err := e.Parameters.Compile(); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if strings.TrimSpace(e.Description) == "" {
			t.Errorf("%s has no description", key)
		}
		if e.Group != "Storage" {
			t.Errorf("%s is in group %q, want Storage", key, e.Group)
		}
		for name, prop := range e.Parameters {
			if strings.TrimSpace(prop.Description) == "" {
				t.Errorf("%s: parameter %q has no description", key, name)
			}
		}
	}
}

// TestUploadSendsItsChecksumAheadOfTheFile: checksum-algorithm and checksum reach Proxmox before the file
// part, for its task to check the file against (pve-storage API2/Storage/Status.pm upload, :545-557), and
// one without the other, or an algorithm outside Proxmox's six, is refused before Proxmox is asked.
func TestUploadSendsItsChecksumAheadOfTheFile(t *testing.T) {
	t.Parallel()
	const digest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	cluster, node, storage := uuid.MustParse(testClusterID), uuid.New(), uuid.New()
	for _, tt := range []struct {
		name   string
		fields []string // name=value, between filesize and the file
		status int
		got    string // the fields Proxmox got ahead of the file, sorted; "" when asked nothing
	}{
		{"both", []string{"checksum-algorithm=sha256", "checksum=" + digest}, http.StatusOK,
			"checksum-algorithm=sha256 checksum=" + digest + " content=iso"},
		{"neither", nil, http.StatusOK, "content=iso"},
		{"checksum alone", []string{"checksum=" + digest}, http.StatusBadRequest, ""},
		{"algorithm alone", []string{"checksum-algorithm=sha256"}, http.StatusBadRequest, ""},
		{"an algorithm Proxmox lacks", []string{"checksum-algorithm=md4", "checksum=" + digest}, http.StatusBadRequest, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var got []string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPost || r.URL.Path != "/api2/json/nodes/pve-01/storage/store01/upload" {
					return false
				}
				mr, err := r.MultipartReader()
				if err != nil {
					t.Errorf("the upload is not multipart: %v", err)
					return false
				}
				var fields []string
				for part, err := mr.NextPart(); err == nil; part, err = mr.NextPart() {
					v, _ := io.ReadAll(part)
					if part.FormName() == "filename" {
						fields = append(fields, "|file")
						continue
					}
					fields = append(fields, part.FormName()+"="+string(v))
				}
				mu.Lock()
				got = fields
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:imgcopy::user@pam!test:"}`))
				return true
			}}
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:storage"), fiber.MethodPost, storageUploadPath,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewStorageHandler(q, backupRunEncKey, nil).UploadFile
				})
			dbtx.lookups = map[string]any{
				"GetStoragePool": db.StoragePool{ID: storage, ClusterID: cluster, NodeID: node, Storage: "store01",
					Type: "dir", Content: "iso,vztmpl", Active: true, Enabled: true},
				"GetNode": db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
			}
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			for _, f := range append([]string{"content=iso", "filesize=4"}, tt.fields...) {
				name, value, _ := strings.Cut(f, "=")
				_ = mw.WriteField(name, value)
			}
			fw, _ := mw.CreateFormFile("file", "linux01.iso")
			_, _ = fw.Write([]byte("test"))
			_ = mw.Close()
			target := strings.NewReplacer(":cluster_id", testClusterID, ":storage_id", storage.String()).Replace(storageUploadPath)
			req := httptest.NewRequest(http.MethodPost, target, &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("X-Test-User", "yes")
			status, answer := sendBody(t, app, req)
			mu.Lock()
			defer mu.Unlock()
			var ahead string
			if len(got) > 0 {
				if got[len(got)-1] != "|file" {
					t.Errorf("Proxmox got %q: the file is not the last part", got)
				}
				sorted := slices.Sorted(slices.Values(got[:len(got)-1]))
				ahead = strings.Join(sorted, " ")
			}
			if status != tt.status || ahead != tt.got {
				t.Errorf("answered %d %s, Proxmox got %q ahead of the file; want %d and %q", status, answer, ahead, tt.status, tt.got)
			}
		})
	}
}

// TestStorageAppliancesAskTheStoragesNode: each node keeps its own appliance catalogue (pveam update runs
// per node), so the storage's list reads the node its download runs on, as Proxmox's Templates window does
// (www/manager6/storage/TemplateView.js), not the cluster's first online node.
func TestStorageAppliancesAskTheStoragesNode(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var asked []string
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/aplinfo") {
			return false
		}
		mu.Lock()
		asked = append(asked, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"template":"debian-12-standard_12.7-1_amd64.tar.zst","type":"lxc",` +
			`"os":"debian-12","section":"system","package":"debian-12-standard","version":"12.7-1",` +
			`"headline":"Debian 12 (standard)","description":"Debian 12 (standard)"}]}`))
		return true
	}}
	cluster, node, storage := uuid.MustParse(testClusterID), uuid.New(), uuid.New()
	path := storageScope + "/:storage_id/appliances"
	app, dbtx := newPVEAppAs(t, pve, grantsOf("view:storage"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewStorageHandler(q, backupRunEncKey, nil).ListStorageAppliances
		})
	dbtx.lookups = map[string]any{
		"GetStoragePool": db.StoragePool{ID: storage, ClusterID: cluster, NodeID: node, Storage: "store01",
			Type: "dir", Content: "vztmpl", Active: true, Enabled: true},
		"GetNode": db.Node{ID: node, ClusterID: cluster, Name: "pve-02"},
	}
	dbtx.lists = map[string][]any{"ListNodesByCluster": {db.Node{ClusterID: cluster, Name: "pve-01", Status: "online"}}}
	req := httptest.NewRequest(http.MethodGet,
		strings.NewReplacer(":cluster_id", testClusterID, ":storage_id", storage.String()).Replace(path), nil)
	req.Header.Set("X-Test-User", "yes")
	status, body := sendBody(t, app, req)
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"/api2/json/nodes/pve-02/aplinfo"}; status != http.StatusOK || !slices.Equal(asked, want) ||
		!strings.Contains(string(body), "debian-12-standard_12.7-1_amd64.tar.zst") {
		t.Errorf("answered %d %s after asking %v; want 200 with the catalogue after %v", status, body, asked, want)
	}
}

// TestStorageContentAnswersWhatProxmoxLists: the content route passes on the listing's other fields
// (pve-storage API2/Storage/Content.pm index :78-156): an inactive qcow2 LV's approximate-size and a
// volume's vtype, and a PBS backup's notes, protection, encryption and last verification.
func TestStorageContentAnswersWhatProxmoxLists(t *testing.T) {
	t.Parallel()
	cluster, node, storage := uuid.MustParse(testClusterID), uuid.New(), uuid.New()
	for _, tt := range []struct {
		name, listed string
		want         map[string]any
	}{
		{"an inactive qcow2 LV", `{"volid":"store01:vm-101-disk-0.qcow2","content":"images","format":"qcow2",` +
			`"approximate-size":34359738368,"used":0,"ctime":1700000000,"vmid":101,"vtype":"vm-vol"}`,
			map[string]any{"size": 0.0, "approximate_size": 34359738368.0, "vtype": "vm-vol"}},
		{"a PBS backup", `{"volid":"store01:backup/vm/101/2026-11-01T00:00:00Z","content":"backup",` +
			`"format":"pbs-vm","size":1024,"ctime":1700000000,"vmid":101,"subtype":"qemu",` +
			`"notes":"linux01 before upgrade","protected":1,"encrypted":"AA:BB:CC:DD:EE:FF:00:11",` +
			`"verification":{"state":"failed","upid":"UPID:pbs:00001234:00ABCDEF:00000001:6600AAAA:verify::root@pam:"}}`,
			map[string]any{"notes": "linux01 before upgrade", "protected": true, "encrypted": true,
				"verify_state": "failed"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodGet || r.URL.Path != "/api2/json/nodes/pve-01/storage/store01/content" {
					return false
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[` + tt.listed + `]}`))
				return true
			}}
			path := storageScope + "/:storage_id/content"
			app, dbtx := newPVEAppAs(t, pve, grantsOf("view:storage"), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewStorageHandler(q, backupRunEncKey, nil).GetContent
				})
			dbtx.lookups = map[string]any{
				"GetStoragePool": db.StoragePool{ID: storage, ClusterID: cluster, NodeID: node, Storage: "store01",
					Type: "lvm", Content: "images,backup", Active: true, Enabled: true},
				"GetNode": db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
			}
			req := httptest.NewRequest(http.MethodGet,
				strings.NewReplacer(":cluster_id", testClusterID, ":storage_id", storage.String()).Replace(path), nil)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			var answer struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(body, &answer); status != http.StatusOK || err != nil || len(answer.Items) != 1 {
				t.Fatalf("answered %d %s", status, body)
			}
			for key, want := range tt.want {
				if got := answer.Items[0][key]; got != want {
					t.Errorf("%s = %#v, want %#v (answer %s)", key, got, want, body)
				}
			}
		})
	}
}

// TestNodeStorageAsksProxmoxWithItsFilters: the node's storage list passes Proxmox's filters on as it
// takes them (pve-storage API2/Storage/Status.pm index) and answers each storage's formats, which Move
// disk offers.
func TestNodeStorageAsksProxmoxWithItsFilters(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var asked []string
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet || r.URL.Path != "/api2/json/nodes/pve-01/storage" {
			return false
		}
		mu.Lock()
		asked = append(asked, r.URL.RawQuery)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"storage":"store01","type":"lvm","content":"images,rootdir","enabled":1,` +
			`"active":1,"shared":0,"total":100,"used":10,"avail":90,"used_fraction":0.1,` +
			`"formats":{"supported":["qcow2","raw"],"default":"raw"},"format":[{"qcow2":1,"raw":1},"raw"]}]}`))
		return true
	}}
	path := nodeScope + "/:node_name/storage"
	app, _ := newPVEAppAs(t, pve, grantsOf("view:storage"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewStorageHandler(q, backupRunEncKey, nil).ListNodeStorage
		})
	req := httptest.NewRequest(http.MethodGet, strings.NewReplacer(":cluster_id", testClusterID,
		":node_name", "pve-01").Replace(path)+"?content=images&enabled=1&format=1", nil)
	req.Header.Set("X-Test-User", "yes")
	status, body := sendBody(t, app, req)
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"content=images&enabled=1&format=1"}; status != http.StatusOK || !slices.Equal(asked, want) ||
		!strings.Contains(string(body), `"formats":{"supported":["qcow2","raw"],"default":"raw"}`) {
		t.Errorf("answered %d %s after asking %q; want 200 with the formats after %q", status, body, asked, want)
	}
}
