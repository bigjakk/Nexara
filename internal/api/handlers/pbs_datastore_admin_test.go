package handlers

import (
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

func mountPBSDatastoreAdmin(t *testing.T, h *pbsUPIDHarness) {
	t.Helper()
	str := apischema.Property{Type: apischema.String, Optional: true}
	create := apischema.Properties{"name": {Type: apischema.String}, "path": {Type: apischema.String}}
	for _, key := range append(append(append([]string{}, pbsDatastoreTextOptions...), pbsDatastoreCreateTexts...), "name") {
		if _, ok := create[key]; !ok {
			create[key] = str
		}
	}
	for _, key := range append(append([]string{}, pbsDatastoreFlagOptions...), pbsDatastoreCreateFlags...) {
		create[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	for _, key := range pbsDatastoreCreateKeeps {
		create[key] = apischema.Property{Type: apischema.Integer, Optional: true}
	}
	h.mount(http.MethodPost, "/datastores", compiledMirror(t, create), h.handler.CreatePBSDatastore)
	h.mount(http.MethodDelete, "/datastores/:store", compiledMirror(t, apischema.Properties{
		"store": {Type: apischema.String}, "digest": str,
		"destroy-data":     {Type: apischema.Boolean, Optional: true},
		"keep-job-configs": {Type: apischema.Boolean, Optional: true},
	}), h.handler.DeletePBSDatastore)
}

// Create forwards the S3 backend, the schedules and the retention PBS turns into
// a prune job, and tracks the task it starts; PBS's refusal of an unreachable
// bucket is answered in its own words and tracks nothing.
func TestCreatePBSDatastore(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	mountPBSDatastoreAdmin(t, h)
	h.answer(http.MethodPost, "/config/datastore", pbsData(`"`+pbsUPIDSample+`"`))
	body := `{"name":"datastore01","path":"/mnt/cache01","backend":"type=s3,client=endpoint01,bucket=bucket01",` +
		`"gc-schedule":"daily","prune-schedule":"daily","keep-last":3,"comment":"S3 copy","reuse-datastore":false}`
	status, out := h.call(t, http.MethodPost, "/datastores", body)
	if status != http.StatusOK || !jsonEqual(out, `{"upid":"`+pbsUPIDSample+`"}`) {
		t.Fatalf("create = %d %s", status, out)
	}
	calls := h.capture.received()
	want := url.Values{"name": {"datastore01"}, "path": {"/mnt/cache01"}, "gc-schedule": {"daily"},
		"backend": {"type=s3,client=endpoint01,bucket=bucket01"}, "prune-schedule": {"daily"}, "keep-last": {"3"},
		"comment": {"S3 copy"}, "reuse-datastore": {"false"}}
	if last := calls[len(calls)-1]; last.Method != http.MethodPost || last.Target != "/api2/json/config/datastore" ||
		!reflect.DeepEqual(last.Form, want) {
		t.Errorf("PBS saw %v, want POST config/datastore with %v", last, want)
	}
	audits := h.dbtx.auditInserts(t)
	if len(audits) != 1 || audits[0].Action != "pbs_datastore_created" || len(h.dbtx.queried("InsertPBSTaskHistory")) != 1 {
		t.Errorf("audit rows %+v, task rows %d, want one created and one tracked task", audits,
			len(h.dbtx.queried("InsertPBSTaskHistory")))
	}

	h.answer(http.MethodPost, "/config/datastore", pbsRefusal(http.StatusBadRequest, "failed to access bucket: connection refused"))
	if status, out := h.call(t, http.MethodPost, "/datastores", body); status != http.StatusBadRequest ||
		!strings.Contains(out, "failed to access bucket") {
		t.Errorf("an unreachable bucket = %d %s, want 400 with PBS's sentence", status, out)
	}
	if got := len(h.dbtx.queried("InsertPBSTaskHistory")); got != 1 {
		t.Errorf("tracked task rows = %d after a refusal, want still 1", got)
	}
}

// Removing with destroy-data is 403 without delete:backup and sends PBS nothing;
// the audit row names the jobs and permissions PBS took with the datastore, and a
// failed removal that still took them is audited as partial.
func TestDeletePBSDatastore(t *testing.T) {
	t.Parallel()
	listJobs := func(h *pbsUPIDHarness, sync, verify, prune, acl string) {
		h.answer(http.MethodGet, "/admin/sync", pbsData(sync))
		h.answer(http.MethodGet, "/admin/verify", pbsData(verify))
		h.answer(http.MethodGet, "/admin/prune", pbsData(prune))
		h.answer(http.MethodGet, "/access/acl", pbsData(acl))
		h.answer(http.MethodGet, "/tape/backup", pbsData(`[]`))
	}
	const (
		job1 = `{"id":"s-0000000a-0001","store":"datastore01"}`
		job2 = `{"id":"v-0000000a-0001","store":"datastore01"}`
		job3 = `{"id":"v-0000000a-0002","store":"datastore02"}`
		acl1 = `{"path":"/datastore/datastore01","ugid":"alice@pbs","ugid_type":"user","roleid":"DatastoreAudit","propagate":1}`
		acl2 = `{"path":"/datastore/datastore01/ns01","ugid":"alice@pbs","ugid_type":"user","roleid":"DatastoreAudit","propagate":1}`
		acl3 = `{"path":"/datastore/datastore02","ugid":"alice@pbs","ugid_type":"user","roleid":"DatastoreAudit","propagate":1}`
	)
	t.Run("destroy-data needs delete:backup", func(t *testing.T) {
		t.Parallel()
		h := newPBSHarness(t)
		h.engine = newGrantEngine("delete:pbs")
		mountPBSDatastoreAdmin(t, h)
		h.answer(http.MethodDelete, "/config/datastore/datastore01", pbsData(`"`+pbsUPIDSample+`"`))
		if status, body := h.call(t, http.MethodDelete, "/datastores/datastore01?destroy-data=true", ""); status != http.StatusForbidden {
			t.Fatalf("destroy-data without delete:backup = %d %s, want 403", status, body)
		}
		for _, call := range h.capture.received() {
			if call.Method == http.MethodDelete {
				t.Fatalf("PBS was sent %v after a refusal", call)
			}
		}
		listJobs(h, `[]`, `[]`, `[]`, `[]`)
		if status, body := h.call(t, http.MethodDelete, "/datastores/datastore01?keep-job-configs=true", ""); status != http.StatusOK {
			t.Fatalf("a removal that keeps the jobs, without destroy-data = %d %s, want 200 with delete:pbs alone", status, body)
		}
	})
	t.Run("the audit names what PBS removed", func(t *testing.T) {
		t.Parallel()
		h := newPBSHarness(t)
		mountPBSDatastoreAdmin(t, h)
		listJobs(h, `[`+job1+`]`, `[`+job2+`,`+job3+`]`, `[]`, `[`+acl1+`,`+acl2+`,`+acl3+`]`)
		h.answer(http.MethodDelete, "/config/datastore/datastore01", pbsData(`"`+pbsUPIDSample+`"`))
		if status, body := h.call(t, http.MethodDelete, "/datastores/datastore01?destroy-data=true", ""); status != http.StatusOK {
			t.Fatalf("remove = %d %s", status, body)
		}
		calls := h.capture.received()
		if last := calls[len(calls)-1]; last.Method != http.MethodDelete || last.Target != "/api2/json/config/datastore/datastore01?destroy-data=true" {
			t.Errorf("PBS saw %v, want DELETE with destroy-data", last)
		}
		audits := h.dbtx.auditInserts(t)
		if len(audits) != 1 || audits[0].Action != "pbs_datastore_removed" ||
			!strings.Contains(string(audits[0].Details), `"jobs_removed":2`) ||
			!strings.Contains(string(audits[0].Details), `"acl_removed":2`) ||
			!strings.Contains(string(audits[0].Details), `"destroy_data":true`) {
			t.Errorf("audit rows %+v, want 2 jobs and 2 permissions removed with destroy_data", audits)
		}
	})
	t.Run("a failure after PBS took the jobs is audited as partial", func(t *testing.T) {
		t.Parallel()
		h := newPBSHarness(t)
		mountPBSDatastoreAdmin(t, h)
		// The first read counts one job, the read after the failure none.
		h.answer(http.MethodGet, "/admin/sync", pbsData(`[`+job1+`]`), pbsData(`[]`))
		h.answer(http.MethodGet, "/admin/verify", pbsData(`[]`))
		h.answer(http.MethodGet, "/admin/prune", pbsData(`[]`))
		h.answer(http.MethodGet, "/access/acl", pbsData(`[]`))
		h.answer(http.MethodGet, "/tape/backup", pbsData(`[]`))
		h.answer(http.MethodDelete, "/config/datastore/datastore01", pbsRefusal(http.StatusBadRequest, "removing jobs failed"))
		if status, body := h.call(t, http.MethodDelete, "/datastores/datastore01", ""); status != http.StatusBadRequest {
			t.Fatalf("a failed removal = %d %s, want 400", status, body)
		}
		audits := h.dbtx.auditInserts(t)
		if len(audits) != 1 || !strings.Contains(string(audits[0].Details), `"partial":true`) ||
			!strings.Contains(string(audits[0].Details), `"jobs_removed":1`) {
			t.Errorf("audit rows %+v, want one partial removal of 1 job", audits)
		}
	})
}

// S3 refresh is a task PBS starts with a PUT and Nexara tracks; the statistics
// are PBS's counters under its names, null where PBS (before 4.1.7) has none.
func TestPBSS3RefreshAndStatistics(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	store := apischema.Properties{"store": {Type: apischema.String}}
	h.mount(http.MethodPost, "/datastores/:store/s3-refresh", compiledMirror(t, store), h.handler.RefreshPBSS3Datastore)
	h.mount(http.MethodGet, "/datastores/:store/s3-statistics", compiledMirror(t, store), h.handler.GetPBSS3Statistics)

	h.answer(http.MethodPut, "/datastore/datastore01/s3-refresh", pbsData(`"`+pbsUPIDSample+`"`))
	status, body := h.call(t, http.MethodPost, "/datastores/datastore01/s3-refresh", "")
	if status != http.StatusOK || !jsonEqual(body, `{"upid":"`+pbsUPIDSample+`"}`) {
		t.Fatalf("refresh = %d %s", status, body)
	}
	if len(h.dbtx.queried("InsertPBSTaskHistory")) != 1 {
		t.Error("the refresh task was not tracked")
	}

	h.answer(http.MethodGet, "/datastore/datastore01/status", pbsData(`{"total":10,"used":1,"avail":9,"backend-type":"s3",`+
		`"s3-statistics":{"downloaded":2048,"uploaded":1024,"get":5,"post":0,"put":3,"head":1,"delete":2}}`))
	want := `{"backend-type":"s3","s3-statistics":{"downloaded":2048,"uploaded":1024,"get":5,"post":0,"put":3,"head":1,"delete":2}}`
	if status, body := h.call(t, http.MethodGet, "/datastores/datastore01/s3-statistics", ""); status != http.StatusOK || !jsonEqual(body, want) {
		t.Errorf("statistics = %d %s, want %s", status, body, want)
	}
	h.answer(http.MethodGet, "/datastore/datastore02/status", pbsData(`{"total":10,"used":1,"avail":9,"backend-type":"filesystem"}`))
	if status, body := h.call(t, http.MethodGet, "/datastores/datastore02/s3-statistics", ""); status != http.StatusOK ||
		!jsonEqual(body, `{"backend-type":"filesystem","s3-statistics":null}`) {
		t.Errorf("a local datastore's statistics = %d %s, want null counters", status, body)
	}
}

// The status and the active operations are PBS's own objects: verbose is sent
// only when set, a type PBS did not count is left out of counts, and the sizes
// of a caller PBS would not let audit stay 0.
func TestPBSDatastoreStatusAndActiveOperations(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	store := apischema.Properties{"store": {Type: apischema.String}, "verbose": {Type: apischema.Boolean, Optional: true}}
	h.mount(http.MethodGet, "/datastores/:store/status", compiledMirror(t, store), h.handler.GetPBSDatastoreStatus)
	h.mount(http.MethodGet, "/datastores/:store/active-operations",
		compiledMirror(t, apischema.Properties{"store": {Type: apischema.String}}), h.handler.GetPBSDatastoreActiveOperations)

	h.answer(http.MethodGet, "/datastore/datastore01/status", pbsData(`{"total":10,"used":1,"avail":9,"backend-type":"filesystem",`+
		`"counts":{"vm":{"groups":2,"snapshots":5},"ct":{"groups":1,"snapshots":1}},`+
		`"gc-status":{"upid":null,"index-file-count":0,"index-data-bytes":0,"disk-bytes":0,"disk-chunks":0,"removed-bytes":0,"removed-chunks":0}}`))
	status, body := h.call(t, http.MethodGet, "/datastores/datastore01/status?verbose=true", "")
	if status != http.StatusOK || !strings.Contains(body, `"counts":{"ct":{"groups":1,"snapshots":1},"vm":{"groups":2,"snapshots":5}}`) ||
		!strings.Contains(body, `"total":10`) {
		t.Fatalf("verbose status = %d %s, want the counts without the types PBS left out", status, body)
	}
	calls := h.capture.received()
	if last := calls[len(calls)-1]; last.Target != "/api2/json/admin/datastore/datastore01/status?verbose=1" {
		t.Errorf("PBS saw %v, want verbose=1", last)
	}
	if status, _ := h.call(t, http.MethodGet, "/datastores/datastore01/status", ""); status != http.StatusOK {
		t.Fatalf("plain status = %d", status)
	}
	calls = h.capture.received()
	if last := calls[len(calls)-1]; strings.Contains(last.Target, "verbose") {
		t.Errorf("PBS saw %v, want no verbose parameter unless set", last)
	}

	h.answer(http.MethodGet, "/datastore/datastore01/active-operations", pbsData(`{"read":1,"write":2}`))
	if status, body := h.call(t, http.MethodGet, "/datastores/datastore01/active-operations", ""); status != http.StatusOK ||
		!jsonEqual(body, `{"read":1,"write":2}`) {
		t.Errorf("active operations = %d %s", status, body)
	}
}

// A datastore in offline maintenance or being unmounted refuses the status read
// with a sentence of PBS's; that is 409 datastore_in_maintenance, other refusals
// stay a 502.
func TestPBSDatastoreStatusInMaintenance(t *testing.T) {
	t.Parallel()
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/datastores/:store/status", compiledMirror(t, apischema.Properties{
		"store": {Type: apischema.String}, "verbose": {Type: apischema.Boolean, Optional: true},
	}), h.handler.GetPBSDatastoreStatus)
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"offline maintenance", "offline maintenance mode: swapping the disk", http.StatusConflict},
		{"unmounting", "datastore is being unmounted", http.StatusConflict},
		{"S3 refresh", "S3 refresh maintenance mode: syncing", http.StatusConflict},
		{"deleting", "datastore is being deleted", http.StatusConflict},
		{"another refusal", "unable to open chunk store", http.StatusBadGateway},
	} {
		h.answer(http.MethodGet, "/datastore/datastore01/status", pbsAnswer{status: http.StatusBadRequest, body: tc.body})
		status, body := h.call(t, http.MethodGet, "/datastores/datastore01/status", "")
		if status != tc.want || !strings.Contains(body, tc.body) {
			t.Errorf("%s: %d %s, want %d with PBS's sentence", tc.name, status, body, tc.want)
		}
		var named interface{ ErrorSlug() string }
		mapped := mapPBSDatastoreReadError(&proxmox.APIError{StatusCode: http.StatusBadRequest, Message: tc.body})
		if got := errors.As(mapped, &named); got != (tc.want == http.StatusConflict) ||
			(got && named.ErrorSlug() != "datastore_in_maintenance") {
			t.Errorf("%s: slug carried = %v, want it only on the 409", tc.name, got)
		}
	}
}
