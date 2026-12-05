package handlers

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// pbsSyncJobMirror mirrors the sync job routes' parameters (pbsSyncJobParams),
// for the reason pbsTaskUPIDMirror gives: create's, a change's, or a delete's.
func pbsSyncJobMirror(route string) apischema.Properties {
	text := apischema.Property{Type: apischema.String, Optional: true}
	list := apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	props := apischema.Properties{"job_id": {Type: apischema.String}, "digest": text}
	switch route {
	case "delete":
		return props
	case "create":
		props = apischema.Properties{"job_id": text, "sync-direction": text}
	default:
		props["delete"] = list
	}
	for _, key := range slices.Concat(pbsSyncJobTextOptions, pbsSyncJobNamespaceOptions) {
		props[key] = text
	}
	for _, key := range pbsSyncJobCountOptions {
		props[key] = apischema.Property{Type: apischema.Integer, Optional: true}
	}
	for _, key := range pbsSyncJobFlagOptions {
		props[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	props["group-filter"], props["associated-key"], props["active-encryption-key"] = list, list, text
	return props
}

const (
	syncJobPath   = "/api2/json/config/sync/s-0000000a-0001"
	syncJobBefore = `{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01","remote-store":"datastore02",` +
		`"comment":"copy","rate-in":"10 MiB","schedule":"hourly"}`
	syncJobAfter = `{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01","remote-store":"datastore02",` +
		`"comment":"copy again","schedule":"hourly","group-filter":["type:vm","exclude:group:vm/101"]}`
	syncJobKeyed = `{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01","remote-store":"datastore02",` +
		`"schedule":"hourly","associated-key":["hzkey02"]}`
	syncJobActiveKey = `{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01","remote-store":"datastore02",` +
		`"sync-direction":"push","active-encryption-key":"hzkey01"}`
	syncJobVanishing = `{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01",` +
		`"remote-store":"datastore02","comment":"copy","remove-vanished":true,"schedule":"hourly"}`
)

// A sync job write sends PBS only what the caller named, under PBS's names (a
// list as repeated keys, no owner unless one was given), and the digest it was
// made from; a stale one is 409. It is audited under the job (job_id, job_type,
// a change's fields, unverified when the job could not be read first), and the
// job as PBS then answers it is written to the collected rows at once.
func TestSyncJobWritesSendPBSOnlyWhatWasNamed(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	const stale = "detected modified configuration - file changed by other user? Try again."
	job := map[string]any{"job_id": "s-0000000a-0001", "job_type": "sync", "resource_name": "s-0000000a-0001",
		"datastore": "datastore01"}
	with := func(extra map[string]any) map[string]any {
		out := maps.Clone(job)
		maps.Copy(out, extra)
		return out
	}
	none := url.Values{}
	update := url.Values{"comment": {"copy again"}, "delete": {"rate-in"}, "digest": {digest}}
	updateBody := `{"comment":"copy again","delete":["rate-in"],"digest":"` + digest + `"}`
	for _, tt := range []struct {
		name, route, method, path, body string
		reads                           []pbsAnswer // GET of the job, in turn
		write                           pbsAnswer
		status                          int
		calls                           []pbsCall
		action                          string
		details                         map[string]any
		engine                          permissionEngine
	}{
		{
			name: "create", route: "create", method: http.MethodPost, path: "/sync-jobs",
			body: `{"job_id":"s-0000000a-0001","store":"datastore01","remote":"remote01","remote-store":"datastore02",` +
				`"group-filter":["type:vm","exclude:group:vm/101"],"comment":"copy again","schedule":"hourly"}`,
			reads: []pbsAnswer{pbsData(syncJobAfter, digest)}, write: pbsData("null"), status: http.StatusOK,
			calls: []pbsCall{
				{http.MethodPost, "/api2/json/config/sync", url.Values{"id": {"s-0000000a-0001"},
					"store": {"datastore01"}, "remote": {"remote01"}, "remote-store": {"datastore02"},
					"group-filter": {"type:vm", "exclude:group:vm/101"}, "comment": {"copy again"},
					"schedule": {"hourly"}}},
				{http.MethodGet, syncJobPath, none},
			},
			action: "sync_job_created", details: with(map[string]any{"store": "datastore01", "remote": "remote01",
				"remote_store": "datastore02", "schedule": "hourly",
				"fields": []any{"comment", "group-filter", "remote", "remote-store", "schedule", "store"}}),
		},
		{
			name: "change", route: "update", method: http.MethodPut, path: "/sync-jobs/s-0000000a-0001",
			body: updateBody, reads: []pbsAnswer{pbsData(syncJobBefore, digest), pbsData(syncJobAfter, digest)},
			write: pbsData("null"), status: http.StatusOK,
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}, {http.MethodPut, syncJobPath, update},
				{http.MethodGet, syncJobPath, none}},
			action: "sync_job_updated", details: with(map[string]any{"fields": []any{"comment", "rate-in"}}),
		},
		{
			name: "change of a job that could not be read first", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: updateBody,
			reads: []pbsAnswer{pbsRefusal(http.StatusServiceUnavailable, "service unavailable"),
				pbsData(syncJobAfter, digest)},
			write: pbsData("null"), status: http.StatusOK,
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}, {http.MethodPut, syncJobPath, update},
				{http.MethodGet, syncJobPath, none}},
			action: "sync_job_updated", details: with(map[string]any{"fields": []any{"comment", "rate-in"},
				"fields_unverified": true}),
		},
		{
			// A flag sent as it already is names nothing: PBS reads it back as true.
			name: "change re-sending a flag", route: "update", method: http.MethodPut,
			path:  "/sync-jobs/s-0000000a-0001",
			body:  `{"comment":"copy again","remove-vanished":true,"digest":"` + digest + `"}`,
			reads: []pbsAnswer{pbsData(syncJobVanishing, digest), pbsData(syncJobAfter, digest)},
			write: pbsData("null"), status: http.StatusOK,
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}, {http.MethodPut, syncJobPath,
				url.Values{"comment": {"copy again"}, "remove-vanished": {"true"}, "digest": {digest}}},
				{http.MethodGet, syncJobPath, none}},
			action: "sync_job_updated", details: with(map[string]any{"fields": []any{"comment"}}),
		},
		{
			// Keys: an active one and the associated ones, repeated; a clear is a delete.
			name: "change of a push job's keys", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001",
			body: `{"active-encryption-key":"hzkey01","associated-key":["hzkey02","hzkey03"],` +
				`"delete":["rate-in"],"digest":"` + digest + `"}`,
			reads: []pbsAnswer{pbsData(syncJobBefore, digest), pbsData(syncJobAfter, digest)},
			write: pbsData("null"), status: http.StatusOK,
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}, {http.MethodPut, syncJobPath,
				url.Values{"active-encryption-key": {"hzkey01"}, "associated-key": {"hzkey02", "hzkey03"},
					"delete": {"rate-in"}, "digest": {digest}}}, {http.MethodGet, syncJobPath, none}},
			action: "sync_job_updated", details: with(map[string]any{
				"fields": []any{"active-encryption-key", "associated-key", "rate-in"}}),
		},
		{
			name: "keys both set and cleared", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: `{"associated-key":["hzkey02"],"delete":["associated-key"]}`,
			status: http.StatusBadRequest,
		},
		{
			name: "keys without manage:pbs", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: `{"associated-key":["hzkey02"]}`,
			status: http.StatusForbidden, engine: newGrantEngine("manage:backup"),
		},
		{
			// A job with keys is its key holders': its source is theirs to move.
			name: "source of a keyed job without manage:pbs", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: `{"remote-store":"datastore03"}`,
			reads: []pbsAnswer{pbsData(syncJobKeyed, digest)}, status: http.StatusForbidden,
			engine: newGrantEngine("manage:backup"), calls: []pbsCall{{http.MethodGet, syncJobPath, none}},
		},
		{
			name: "source of a push job with only an active key, without manage:pbs", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: `{"remote-store":"datastore03"}`,
			reads: []pbsAnswer{pbsData(syncJobActiveKey, digest)}, status: http.StatusForbidden,
			engine: newGrantEngine("manage:backup"), calls: []pbsCall{{http.MethodGet, syncJobPath, none}},
		},
		{
			name: "a keyed job that could not be read", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: `{"remote-store":"datastore03"}`,
			reads:  []pbsAnswer{pbsRefusal(http.StatusServiceUnavailable, "service unavailable")},
			status: http.StatusForbidden, engine: newGrantEngine("manage:backup"),
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}},
		},
		{
			// Timing is free, and the edit is pinned to the read's digest.
			name: "schedule of a keyed job without manage:pbs", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: `{"schedule":"daily"}`,
			reads: []pbsAnswer{pbsData(syncJobKeyed, digest), pbsData(syncJobAfter, digest)},
			write: pbsData("null"), status: http.StatusOK, engine: newGrantEngine("manage:backup"),
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}, {http.MethodPut, syncJobPath,
				url.Values{"schedule": {"daily"}, "digest": {digest}}}, {http.MethodGet, syncJobPath, none}},
			action: "sync_job_updated", details: with(map[string]any{"fields": []any{"schedule"}, "schedule": "daily"}),
		},
		{
			name: "change from a stale read", route: "update", method: http.MethodPut,
			path: "/sync-jobs/s-0000000a-0001", body: updateBody, reads: []pbsAnswer{pbsData(syncJobBefore, digest)},
			write: pbsRefusal(http.StatusBadRequest, stale), status: http.StatusConflict,
			calls: []pbsCall{{http.MethodGet, syncJobPath, none}, {http.MethodPut, syncJobPath, update}},
		},
		{
			name: "delete", route: "delete", method: http.MethodDelete,
			path: "/sync-jobs/s-0000000a-0001?digest=" + digest, write: pbsData("null"), status: http.StatusOK,
			calls:  []pbsCall{{http.MethodDelete, syncJobPath + "?digest=" + digest, none}},
			action: "sync_job_deleted", details: job,
		},
	} {
		h := newPBSHarness(t)
		if tt.engine != nil {
			h.engine = tt.engine
		}
		mountAt := map[string]string{"create": "/sync-jobs", "update": "/sync-jobs/:job_id", "delete": "/sync-jobs/:job_id"}
		h.mount(tt.method, mountAt[tt.route], pbsSyncJobMirror(tt.route), map[string]func(fiber.Ctx, *apischema.Params) error{
			"create": h.handler.CreateSyncJob, "update": h.handler.UpdateSyncJob, "delete": h.handler.DeleteSyncJob,
		}[tt.route])
		if len(tt.reads) > 0 {
			h.answer(http.MethodGet, "/config/sync/s-0000000a-0001", tt.reads...)
		}
		h.answer(tt.method, "/config/sync", tt.write)
		h.answer(tt.method, "/config/sync/s-0000000a-0001", tt.write)
		h.dbtx.allow("SetPBSSyncJobConfig")
		h.dbtx.allow("DeletePBSSyncJob")
		h.dbtx.allow("ListPBSSyncJobsByServer", db.PbsSyncJob{PbsServerID: h.pbsID, JobID: "s-0000000a-0001", Store: "datastore01"})

		if status, body := h.call(t, tt.method, tt.path, tt.body); status != tt.status {
			t.Fatalf("%s: status %d (%s), want %d", tt.name, status, body, tt.status)
		}
		if got := h.capture.received(); !reflect.DeepEqual(got, tt.calls) {
			t.Errorf("%s: PBS saw\n %+v\nwant\n %+v", tt.name, got, tt.calls)
		}
		audits := h.dbtx.auditInserts(t)
		rows, dropped := h.dbtx.queried("SetPBSSyncJobConfig"), h.dbtx.queried("DeletePBSSyncJob")
		if tt.action == "" {
			if len(audits) != 0 || len(rows) != 0 {
				t.Errorf("%s: a refused write wrote %d audit rows and %d job rows", tt.name, len(audits), len(rows))
			}
			continue
		}
		var details map[string]any
		if len(audits) != 1 || audits[0].Action != tt.action || json.Unmarshal(audits[0].Details, &details) != nil ||
			!reflect.DeepEqual(details, tt.details) {
			t.Errorf("%s: audit rows %+v\nwant one %s with %v", tt.name, audits, tt.action, tt.details)
		}
		if tt.route == "delete" {
			if want := [][]any{{h.pbsID, "s-0000000a-0001"}}; !reflect.DeepEqual(dropped, want) {
				t.Errorf("%s: dropped %v, want %v", tt.name, dropped, want)
			}
			continue
		}
		// The row is the job as PBS answered it after the write.
		if len(rows) != 1 || !reflect.DeepEqual(rows[0][:7], []any{h.pbsID, "s-0000000a-0001", "datastore01",
			"remote01", "datastore02", "hourly", "copy again"}) || !rawJSONEquals(t, rows[0][7], syncJobAfter) {
			t.Errorf("%s: job rows %v, want the job read back", tt.name, rows)
		}
	}
}

// rawJSONEquals reports whether raw, a json.RawMessage, holds the document want.
func rawJSONEquals(t *testing.T, raw any, want string) bool {
	t.Helper()
	b, ok := raw.(json.RawMessage)
	var got, exp any
	return ok && json.Unmarshal(b, &got) == nil && json.Unmarshal([]byte(want), &exp) == nil && reflect.DeepEqual(got, exp)
}

// A new job without an id gets one as PBS's GUI makes it, "s-" and 13
// characters of a UUID, and the create answers it.
func TestCreateSyncJobMakesAnIDAsPBSsGUIDoes(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodPost, "/sync-jobs", pbsSyncJobMirror("create"), h.handler.CreateSyncJob)
	h.answer(http.MethodPost, "/config/sync", pbsData("null"))
	h.dbtx.allow("SetPBSSyncJobConfig")

	status, body := h.call(t, http.MethodPost, "/sync-jobs", `{"store":"datastore01","remote-store":"datastore02"}`)
	var out struct{ ID string }
	if status != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("status %d, body %s", status, body)
	}
	calls := h.capture.received()
	if !regexp.MustCompile(`^s-[0-9a-f]{8}-[0-9a-f]{4}$`).MatchString(out.ID) || len(calls) == 0 ||
		calls[0].Form.Get("id") != out.ID {
		t.Errorf("answered id %q, PBS asked to create %v", out.ID, calls)
	}
}

// The reads answer PBS's objects: a job's config with its digest, the remotes
// without a password (PBS leaves it out itself; the stand-in sends one to prove
// Nexara would not pass it on), and each scan asks the remote's own path, the
// groups scan naming its namespace as PBS's "namespace".
func TestSyncJobReadsAnswerPBSsObjects(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	name := apischema.Property{Type: apischema.String}
	for _, tt := range []struct {
		route, path, pbsSuffix string
		pbs                    pbsAnswer
		target, want           string
		props                  apischema.Properties
	}{
		{"/sync-jobs/:job_id", "/sync-jobs/s-0000000a-0001", "/config/sync/s-0000000a-0001",
			pbsData(syncJobAfter, digest), syncJobPath, `{"config":` + syncJobAfter + `,"digest":"` + digest + `"}`,
			apischema.Properties{"job_id": name}},
		{"/remotes", "/remotes", "/config/remote",
			pbsData(`[{"name":"remote01","host":"192.0.2.20","port":8007,"auth-id":"nexara@pbs!token01",`+
				`"fingerprint":"AA:BB:CC:DD","comment":"offsite","password":"secret01"}]`, digest),
			"/api2/json/config/remote",
			`{"items":[{"name":"remote01","host":"192.0.2.20","port":8007,"auth-id":"nexara@pbs!token01",` +
				`"fingerprint":"AA:BB:CC:DD","comment":"offsite"}],"total":1}`, nil},
		{"/remotes/:remote/datastores", "/remotes/remote01/datastores", "/scan",
			pbsData(`[{"store":"datastore02","comment":"offsite"}]`), "/api2/json/config/remote/remote01/scan",
			`{"items":[{"store":"datastore02","comment":"offsite"}],"total":1}`, apischema.Properties{"remote": name}},
		{"/remotes/:remote/datastores/:store/namespaces", "/remotes/remote01/datastores/datastore02/namespaces",
			"/namespaces", pbsData(`[{"ns":""},{"ns":"ns01"}]`),
			"/api2/json/config/remote/remote01/scan/datastore02/namespaces",
			`{"items":[{"ns":""},{"ns":"ns01"}],"total":2}`, apischema.Properties{"remote": name, "store": name}},
		{"/remotes/:remote/datastores/:store/groups", "/remotes/remote01/datastores/datastore02/groups?ns=ns01",
			"/groups", pbsData(`[{"backup-type":"vm","backup-id":"101","last-backup":1700000000,"backup-count":2}]`),
			"/api2/json/config/remote/remote01/scan/datastore02/groups?namespace=ns01",
			`{"items":[{"backup-type":"vm","backup-id":"101","last-backup":1700000000,"backup-count":2}],"total":1}`,
			apischema.Properties{"remote": name, "store": name, "ns": {Type: apischema.String, Optional: true}}},
	} {
		h := newPBSHarness(t)
		fn := map[string]func(fiber.Ctx, *apischema.Params) error{
			"/sync-jobs/:job_id": h.handler.GetSyncJob, "/remotes": h.handler.ListRemotes,
			"/remotes/:remote/datastores":                   h.handler.ScanRemoteDatastores,
			"/remotes/:remote/datastores/:store/namespaces": h.handler.ScanRemoteNamespaces,
			"/remotes/:remote/datastores/:store/groups":     h.handler.ScanRemoteGroups,
		}[tt.route]
		h.mount(http.MethodGet, tt.route, tt.props, fn)
		h.answer(http.MethodGet, tt.pbsSuffix, tt.pbs)

		status, body := h.call(t, http.MethodGet, tt.path, "")
		var got, want any
		if status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || json.Unmarshal([]byte(tt.want), &want) != nil {
			t.Fatalf("%s: status %d, body %s", tt.path, status, body)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: answered %s\nwant %s", tt.path, body, tt.want)
		}
		if target := h.capture.only(t); target != tt.target {
			t.Errorf("%s: PBS was asked for %q, want %q", tt.path, target, tt.target)
		}
	}
}

// syncJobTargets is what the stand-in PBS was asked, method and target.
func syncJobTargets(h *pbsUPIDHarness) []string {
	calls := h.capture.received()
	out := make([]string, 0, len(calls))
	for _, call := range calls {
		out = append(out, call.Method+" "+call.Target)
	}
	return out
}

// remove-vanished makes a pull delete the target's groups the source lacks
// (pull.rs), so a job left with it takes delete:backup too, set by the write or
// already set; a manage-only caller is refused before PBS is asked to write it,
// and one clearing it needs no more than manage.
func TestSyncJobRemoveVanishedNeedsDeleteBackup(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	get, put := "GET "+syncJobPath, "PUT "+syncJobPath
	for _, tt := range []struct {
		name, route, body string
		status            int
		calls             []string
	}{
		{"a create setting it", "create", `{"store":"datastore01","remote":"remote01",` +
			`"remote-store":"datastore02","remove-vanished":true}`, http.StatusForbidden, []string{}},
		{"a change of a job that has it", "update", `{"comment":"copy again"}`, http.StatusForbidden, []string{get}},
		{"a change clearing it", "update", `{"remove-vanished":false}`, http.StatusOK, []string{get, put, get}},
	} {
		h := newPBSHarness(t)
		h.engine = newGrantEngine("manage:backup")
		method, path := http.MethodPut, "/sync-jobs/s-0000000a-0001"
		if tt.route == "create" {
			method, path = http.MethodPost, "/sync-jobs"
			h.mount(method, "/sync-jobs", pbsSyncJobMirror("create"), h.handler.CreateSyncJob)
		} else {
			h.mount(method, "/sync-jobs/:job_id", pbsSyncJobMirror("update"), h.handler.UpdateSyncJob)
		}
		h.answer(http.MethodGet, "/config/sync/s-0000000a-0001", pbsData(syncJobVanishing, digest))
		h.answer(method, "/config/sync", pbsData("null"))
		h.answer(method, "/config/sync/s-0000000a-0001", pbsData("null"))
		h.dbtx.allow("SetPBSSyncJobConfig")

		if status, body := h.call(t, method, path, tt.body); status != tt.status {
			t.Errorf("%s: status %d (%s), want %d", tt.name, status, body, tt.status)
		}
		if got := syncJobTargets(h); !reflect.DeepEqual(got, tt.calls) {
			t.Errorf("%s: PBS saw %v, want %v", tt.name, got, tt.calls)
		}
	}
}

// A run of a job with remove-vanished deletes backups, so it takes
// delete:backup too. PBS's job decides, then the collected one when PBS cannot
// be read; a job neither tells of is held to it.
func TestRunSyncJobRemovingVanishedNeedsDeleteBackup(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	unreadable := pbsRefusal(http.StatusServiceUnavailable, "service unavailable")
	for _, tt := range []struct {
		name      string
		read      pbsAnswer
		collected string
		status    int
	}{
		{"PBS's job removes vanished", pbsData(syncJobVanishing, digest), `{}`, http.StatusForbidden},
		{"PBS's job does not", pbsData(syncJobAfter, digest), syncJobVanishing, http.StatusOK},
		{"PBS unread, the collected job does not", unreadable, syncJobBefore, http.StatusOK},
		{"neither tells", unreadable, `{}`, http.StatusForbidden},
	} {
		h := newPBSHarness(t)
		h.engine = newGrantEngine("manage:backup")
		h.mount(http.MethodPost, "/sync-jobs/:job_id/run", apischema.Properties{"job_id": {Type: apischema.String}},
			h.handler.RunSyncJob)
		h.answer(http.MethodGet, "/config/sync/s-0000000a-0001", tt.read)
		h.answer(http.MethodPost, "/admin/sync/s-0000000a-0001/run", pbsData(`"`+pbsUPIDSample+`"`))
		h.dbtx.allow("ListPBSSyncJobsByServer", db.PbsSyncJob{PbsServerID: h.pbsID, JobID: "s-0000000a-0001",
			Store: "datastore01", Config: json.RawMessage(tt.collected)})

		status, body := h.call(t, http.MethodPost, "/sync-jobs/s-0000000a-0001/run", "")
		ran := slices.Contains(syncJobTargets(h), "POST /api2/json/admin/sync/s-0000000a-0001/run")
		if status != tt.status || ran != (tt.status == http.StatusOK) {
			t.Errorf("%s: status %d (%s), ran %v; want %d", tt.name, status, body, ran, tt.status)
		}
	}
}
