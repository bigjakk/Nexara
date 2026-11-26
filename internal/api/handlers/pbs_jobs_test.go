package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// pbsVerifyJobMirror mirrors the verify job routes' parameters
// (registry_pbs_jobs.go), for the reason pbsTaskUPIDMirror gives.
func pbsVerifyJobMirror(route string) apischema.Properties {
	text := apischema.Property{Type: apischema.String, Optional: true}
	number := apischema.Property{Type: apischema.Integer, Optional: true}
	props := apischema.Properties{
		"store": text, "ns": text, "schedule": text, "comment": text, "max-depth": number,
		"outdated-after": number, "read-threads": number, "verify-threads": number,
		"ignore-verified": {Type: apischema.Boolean, Optional: true},
	}
	switch route {
	case "create":
		props["job_id"] = text
		return props
	case "change":
		props["delete"] = apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	default:
		props = apischema.Properties{}
	}
	props["job_id"] = apischema.Property{Type: apischema.String}
	props["digest"] = text
	return props
}

// pbsJobRoute is one route a job test mounts, and what PBS answers it.
type pbsJobRoute struct {
	method, suffix string
	answers        []pbsAnswer
}

// A verify job's create, read, change and removal reach PBS's /config/verify
// in its own names, sending only what was named (a root ns as a delete) and the
// digest; the row is written from PBS's read-back, and the audit row names the
// job and only what the change moved, or every sent field, unverified, when the
// job could not be read first. A stale digest is a 409 that records nothing.
func TestVerifyJobConfigReachesPBS(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	const id = "v-0000000a-0001"
	const target = "/api2/json/config/verify/" + id
	before := `{"id":"` + id + `","store":"datastore01","ns":"ns01","max-depth":0,"ignore-verified":true,` +
		`"outdated-after":30,"schedule":"daily","comment":"old"}`
	after := `{"id":"` + id + `","store":"datastore01","max-depth":0,"ignore-verified":true,` +
		`"outdated-after":30,"schedule":"daily","comment":"new","read-threads":2}`
	change := `{"comment":"new","ns":"","read-threads":2,"schedule":"daily","digest":"` + digest + `"}`
	changeForm := url.Values{"comment": {"new"}, "schedule": {"daily"}, "read-threads": {"2"},
		"delete": {"ns"}, "digest": {digest}}
	stale := pbsRefusal(http.StatusBadRequest, "detected modified configuration - file changed by other user? Try again.")
	job := func(more map[string]any) map[string]any {
		details := map[string]any{"job_id": id, "job_type": "verify", "resource_name": id, "datastore": "datastore01"}
		for k, v := range more {
			details[k] = v
		}
		return details
	}
	for _, tt := range []struct {
		name, method, path, body string
		pbs                      []pbsJobRoute
		status                   int
		answer                   string // the body, when it is asserted
		calls                    []pbsCall
		action                   string
		details                  map[string]any
		row                      string // the config the row is written with
		removed                  bool
	}{
		{
			name: "create", method: http.MethodPost, path: "/verify-jobs",
			body: `{"job_id":"` + id + `","store":"datastore01","ns":"ns01","max-depth":0,"ignore-verified":false,` +
				`"read-threads":2,"schedule":"daily"}`,
			pbs: []pbsJobRoute{{http.MethodPost, "/config/verify", []pbsAnswer{pbsData("null")}},
				{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(after, digest)}}},
			status: http.StatusOK, answer: `{"id":"` + id + `","status":"created"}`,
			calls: []pbsCall{{Method: http.MethodPost, Target: "/api2/json/config/verify", Form: url.Values{"id": {id},
				"store": {"datastore01"}, "ns": {"ns01"}, "max-depth": {"0"}, "ignore-verified": {"0"},
				"read-threads": {"2"}, "schedule": {"daily"}}}, {Method: http.MethodGet, Target: target}},
			action: "verify_job_created",
			details: job(map[string]any{"ns": "ns01", "schedule": "daily",
				"fields": []any{"ignore-verified", "max-depth", "ns", "read-threads", "schedule", "store"}}),
			row: after,
		},
		{
			name: "change", method: http.MethodPut, path: "/verify-jobs/" + id, body: change,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(before, digest), pbsData(after, digest)}},
				{http.MethodPut, "/config/verify/" + id, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodGet, Target: target},
				{Method: http.MethodPut, Target: target, Form: changeForm}, {Method: http.MethodGet, Target: target}},
			action:  "verify_job_updated",
			details: job(map[string]any{"ns": "", "schedule": "daily", "fields": []any{"comment", "ns", "read-threads"}}),
			row:     after,
		},
		{
			name: "change of a job PBS would not show first", method: http.MethodPut, path: "/verify-jobs/" + id, body: change,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsRefusal(http.StatusForbidden, "permission check failed"), pbsData(after, digest)}},
				{http.MethodPut, "/config/verify/" + id, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls: []pbsCall{{Method: http.MethodGet, Target: target},
				{Method: http.MethodPut, Target: target, Form: changeForm}, {Method: http.MethodGet, Target: target}},
			action: "verify_job_updated",
			details: job(map[string]any{"ns": "", "schedule": "daily", "fields_unverified": true,
				"fields": []any{"comment", "ns", "read-threads", "schedule"}}),
			row: after,
		},
		{
			name: "change from a stale read", method: http.MethodPut, path: "/verify-jobs/" + id, body: change,
			pbs: []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(before, digest)}},
				{http.MethodPut, "/config/verify/" + id, []pbsAnswer{stale}}},
			status: http.StatusConflict,
			calls: []pbsCall{{Method: http.MethodGet, Target: target},
				{Method: http.MethodPut, Target: target, Form: changeForm}},
		},
		{
			name: "read", method: http.MethodGet, path: "/verify-jobs/" + id,
			pbs:    []pbsJobRoute{{http.MethodGet, "/config/verify/" + id, []pbsAnswer{pbsData(before, digest)}}},
			status: http.StatusOK, answer: `{"config":` + before + `,"digest":"` + digest + `"}`,
			calls: []pbsCall{{Method: http.MethodGet, Target: target}},
		},
		{
			name: "removal", method: http.MethodDelete, path: "/verify-jobs/" + id + "?digest=" + digest,
			pbs:    []pbsJobRoute{{http.MethodDelete, "/config/verify/" + id, []pbsAnswer{pbsData("null")}}},
			status: http.StatusOK,
			calls:  []pbsCall{{Method: http.MethodDelete, Target: target + "?digest=" + digest}},
			action: "verify_job_deleted", details: job(nil), removed: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.mount(http.MethodPost, "/verify-jobs", pbsVerifyJobMirror("create"), h.handler.CreateVerifyJob)
			h.mount(http.MethodGet, "/verify-jobs/:job_id", pbsVerifyJobMirror("read"), h.handler.GetVerifyJob)
			h.mount(http.MethodPut, "/verify-jobs/:job_id", pbsVerifyJobMirror("change"), h.handler.UpdateVerifyJob)
			h.mount(http.MethodDelete, "/verify-jobs/:job_id", pbsVerifyJobMirror("removal"), h.handler.DeleteVerifyJob)
			for _, r := range tt.pbs {
				h.answer(r.method, r.suffix, r.answers...)
			}
			h.dbtx.allow("SetPBSVerifyJobConfig")
			h.dbtx.allow("DeletePBSVerifyJob")
			h.dbtx.allow("ListPBSVerifyJobsByServer", db.PbsVerifyJob{PbsServerID: h.pbsID, JobID: id, Store: "datastore01"})

			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != tt.status {
				t.Fatalf("status %d (%s), want %d", status, body, tt.status)
			}
			if tt.answer != "" && !jsonEqual(body, tt.answer) {
				t.Errorf("answered %s, want %s", body, tt.answer)
			}
			calls := h.capture.received()
			for i := range calls {
				if len(calls[i].Form) == 0 {
					calls[i].Form = nil
				}
			}
			if !reflect.DeepEqual(calls, tt.calls) {
				t.Errorf("PBS saw %+v\nwant %+v", calls, tt.calls)
			}

			audits := h.dbtx.auditInserts(t)
			if tt.action == "" {
				if len(audits) != 0 || len(h.dbtx.queried("SetPBSVerifyJobConfig")) != 0 {
					t.Errorf("a refused or read-only call recorded %+v", audits)
				}
				return
			}
			var details map[string]any
			if len(audits) != 1 || audits[0].Action != tt.action || audits[0].ResourceID != h.pbsID.String() ||
				json.Unmarshal(audits[0].Details, &details) != nil || !reflect.DeepEqual(details, tt.details) {
				t.Errorf("audit rows %+v, want one %s with %v", audits, tt.action, tt.details)
			}
			if tt.row != "" {
				rows := h.dbtx.queried("SetPBSVerifyJobConfig")
				if len(rows) != 1 || !reflect.DeepEqual(rows[0][:5], []any{h.pbsID, id, "datastore01", "daily", "new"}) ||
					!jsonEqual(string(rows[0][5].(json.RawMessage)), tt.row) {
					t.Errorf("the job's row was written %v, want PBS's read-back %s", rows, tt.row)
				}
			}
			if gone := h.dbtx.queried("DeletePBSVerifyJob"); tt.removed != (len(gone) == 1) {
				t.Errorf("the job's row removed %v, want %v", gone, tt.removed)
			}
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindPBSChange && ev.Action == tt.action
			}) {
				t.Errorf("no %s event names %s", events.KindPBSChange, tt.action)
			}
		})
	}
}

// A new job without an id is given one as PBS's GUI makes it, v- and 13
// characters of a UUID, which PBS is sent and the answer names; a root ns
// is not sent.
func TestCreateVerifyJobMakesTheIDAsPBSsGUIDoes(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodPost, "/verify-jobs", pbsVerifyJobMirror("create"), h.handler.CreateVerifyJob)
	h.answer(http.MethodPost, "/config/verify", pbsData("null"))
	h.answer(http.MethodGet, "", pbsRefusal(http.StatusForbidden, "permission check failed"))

	status, body := h.call(t, http.MethodPost, "/verify-jobs", `{"store":"datastore01","ns":""}`)
	var out struct{ ID string }
	if status != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil ||
		!regexp.MustCompile(`^v-[0-9a-f]{8}-[0-9a-f]{4}$`).MatchString(out.ID) {
		t.Fatalf("status %d, answer %s: want a v-xxxxxxxx-xxxx id", status, body)
	}
	if calls := h.capture.received(); len(calls) == 0 ||
		!reflect.DeepEqual(calls[0].Form, url.Values{"id": {out.ID}, "store": {"datastore01"}}) {
		t.Errorf("PBS saw %+v, want the id and the store alone", calls)
	}
}

// jsonEqual reports whether two JSON documents hold the same value.
func jsonEqual(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}
