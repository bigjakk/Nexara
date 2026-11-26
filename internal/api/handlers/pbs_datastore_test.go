package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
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
