package handlers

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
)

// pbsStoreMirror mirrors pbsStoreParams' store, for the reason
// pbsTaskUPIDMirror gives.
var pbsStoreMirror = apischema.Properties{
	"store": {Type: apischema.String, Pattern: apischema.Rule("pbs-safe-id"), MaxLength: apischema.Ptr(64)},
}

// A datastore's GC status is PBS's own object, read from its /gc. What PBS
// leaves out (before 3.2 the schedule and the last run's outcome; on any PBS a
// schedule or a run there is none of) stays out, never a 0 read as a run.
func TestGetGCStatusAnswersPBSsObject(t *testing.T) {
	t.Parallel()
	for name, pbs := range map[string]string{
		"PBS 3.2 and later": `{"store":"datastore01","upid":"` + pbsUPIDSample + `","schedule":"daily",` +
			`"next-run":1700086400,"last-run-endtime":1700000300,"last-run-state":"OK","duration":300,` +
			`"index-file-count":4,"index-data-bytes":4000,"disk-bytes":1000,"disk-chunks":10,` +
			`"removed-bytes":200,"removed-chunks":2,"pending-bytes":100,"pending-chunks":1,` +
			`"removed-bad":0,"still-bad":0,"cache-stats":{"hits":8,"misses":2}}`,
		"before PBS 3.2, no run yet": `{"upid":null,"index-file-count":0,"index-data-bytes":0,"disk-bytes":0,` +
			`"disk-chunks":0,"removed-bytes":0,"removed-chunks":0,"pending-bytes":0,"pending-chunks":0,` +
			`"removed-bad":0,"still-bad":0}`,
	} {
		h := newPBSHarness(t)
		h.mount(http.MethodGet, "/datastores/:store/gc", pbsStoreMirror, h.handler.GetGCStatus)
		h.answer(http.MethodGet, "/admin/datastore/datastore01/gc", pbsData(pbs))

		status, body := h.call(t, http.MethodGet, "/datastores/datastore01/gc", "")
		if status != http.StatusOK {
			t.Fatalf("%s: status %d, body %s", name, status, body)
		}
		if target := h.capture.only(t); target != "/api2/json/admin/datastore/datastore01/gc" {
			t.Errorf("%s: PBS was asked for %q", name, target)
		}
		var got, want map[string]any
		if json.Unmarshal([]byte(body), &got) != nil || json.Unmarshal([]byte(pbs), &want) != nil {
			t.Fatalf("%s: undecodable answer %s", name, body)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: answered %s\nwant PBS's %s", name, body, pbs)
		}
	}
}

// The config read answers PBS's datastore object and the digest PBS sets
// beside it, which the change made from that read sends back.
func TestGetDatastoreConfigAnswersPBSsObjectAndDigest(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	const pbs = `{"name":"datastore01","path":"/mnt/datastore01","gc-schedule":"daily","verify-new":true,` +
		`"notify":"gc=error","notification-mode":"legacy-sendmail"}`
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/datastores/:store/config", pbsStoreMirror, h.handler.GetDatastoreConfig)
	h.answer(http.MethodGet, "/config/datastore/datastore01", pbsData(pbs, digest))

	status, body := h.call(t, http.MethodGet, "/datastores/datastore01/config", "")
	var got, want map[string]any
	if status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil || json.Unmarshal([]byte(pbs), &want) != nil {
		t.Fatalf("status %d, body %s", status, body)
	}
	want["digest"] = digest
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answered %s\nwant PBS's object and its digest %v", body, want)
	}
}

// pbsDatastoreOptionsMirror mirrors the change's parameters
// (pbsDatastoreOptionParams), for the reason pbsTaskUPIDMirror gives.
func pbsDatastoreOptionsMirror() apischema.Properties {
	props := maps.Clone(pbsStoreMirror)
	for _, key := range pbsDatastoreTextOptions {
		props[key] = apischema.Property{Type: apischema.String, Optional: true}
	}
	for _, key := range pbsDatastoreFlagOptions {
		props[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	props["delete"] = apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	props["digest"] = apischema.Property{Type: apischema.String, Optional: true, Pattern: `^[a-f0-9]{64}$`}
	return props
}

// A change sends PBS only what the caller named and its read's digest, delete
// as repeated keys as PBS's GUI sends a list, audited by field name. A digest
// PBS finds stale is a 409 the dialog offers Reload on, and nothing is audited.
func TestUpdateDatastoreConfigSendsOnlyWhatWasNamed(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("0f", 32)
	for _, tt := range []struct {
		name, body string
		pbs        pbsAnswer
		status     int
		form       url.Values
		details    map[string]any
	}{
		{
			name: "a schedule", body: `{"gc-schedule":"daily","digest":"` + digest + `"}`,
			pbs: pbsData("null"), status: http.StatusOK,
			form: url.Values{"gc-schedule": {"daily"}, "digest": {digest}},
			details: map[string]any{"datastore": "datastore01", "resource_name": "datastore01",
				"fields": []any{"gc-schedule"}, "gc_schedule": "daily"},
		},
		{
			name: "a stale digest", body: `{"delete":["comment","verify-new"],"digest":"` + digest + `"}`,
			pbs: pbsRefusal(http.StatusBadRequest,
				"detected modified configuration - file changed by other user? Try again."),
			status: http.StatusConflict,
			form:   url.Values{"delete": {"comment", "verify-new"}, "digest": {digest}},
		},
	} {
		h := newPBSHarness(t)
		h.mount(http.MethodPut, "/datastores/:store/config", pbsDatastoreOptionsMirror(), h.handler.UpdateDatastoreConfig)
		h.answer(http.MethodPut, "/config/datastore/datastore01", tt.pbs)

		if status, body := h.call(t, http.MethodPut, "/datastores/datastore01/config", tt.body); status != tt.status {
			t.Fatalf("%s: status %d (%s), want %d", tt.name, status, body, tt.status)
		}
		calls := h.capture.received()
		if len(calls) != 1 || calls[0].Method != http.MethodPut ||
			calls[0].Target != "/api2/json/config/datastore/datastore01" || !reflect.DeepEqual(calls[0].Form, tt.form) {
			t.Errorf("%s: PBS saw %+v, want one PUT of %v", tt.name, calls, tt.form)
		}
		audits := h.dbtx.auditInserts(t)
		if tt.details == nil {
			if len(audits) != 0 {
				t.Errorf("%s: a refused change wrote %d audit rows", tt.name, len(audits))
			}
			continue
		}
		var details map[string]any
		if len(audits) != 1 || audits[0].Action != "datastore_options_updated" ||
			json.Unmarshal(audits[0].Details, &details) != nil || !reflect.DeepEqual(details, tt.details) {
			t.Errorf("%s: audit rows %+v, want one datastore_options_updated with %v", tt.name, audits, tt.details)
		}
		if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
			return ev.Kind == events.KindPBSChange && ev.Action == "datastore_options_updated"
		}) {
			t.Errorf("%s: no %s event names the change", tt.name, events.KindPBSChange)
		}
	}
}
