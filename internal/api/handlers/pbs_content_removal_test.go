package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// PBS removes what it can before it refuses for what it kept (admin/namespace.rs
// delete_namespace, admin/datastore.rs delete_group), so a removal made in part
// is recorded as one, with PBS's sentence, and answered in its words; a whole
// removal takes what it removed out of the synced snapshots at once.
func TestPBSRemovalsAreRecordedAndDropWhatIsGone(t *testing.T) {
	t.Parallel()
	mirror := apischema.Properties{
		"store":         {Type: apischema.String},
		"ns":            {Type: apischema.String, Optional: true},
		"delete_groups": {Type: apischema.Boolean, Optional: true},
		"backup_type":   {Type: apischema.String, Optional: true},
		"backup_id":     {Type: apischema.String, Optional: true},
	}
	// What the last sync stored: ns010 only shares ns01's first letters.
	cached := []any{
		db.PbsSnapshot{Ns: "ns01", BackupType: "vm", BackupID: "101", BackupTime: 1},
		db.PbsSnapshot{Ns: "ns01", BackupType: "vm", BackupID: "101", BackupTime: 2},
		db.PbsSnapshot{Ns: "ns01/ns02", BackupType: "ct", BackupID: "102", BackupTime: 1},
		db.PbsSnapshot{Ns: "ns010", BackupType: "vm", BackupID: "103", BackupTime: 1},
		db.PbsSnapshot{Ns: "", BackupType: "vm", BackupID: "101", BackupTime: 1},
	}
	const protectedKept = "group only partially deleted due to protected snapshots"
	for _, tt := range []struct {
		name, path, body, action string
		answer                   pbsAnswer
		wantStatus               int
		partial                  string // PBS's sentence for a removal in part
		dropped                  [][]any
	}{
		{name: "a namespace removed with its groups", path: "/datastores/datastore01/namespaces",
			body: `{"ns":"ns01","delete_groups":true}`, action: "namespace_deleted",
			answer: pbsData("null"), wantStatus: http.StatusOK,
			dropped: [][]any{{"datastore01", "ns01", "vm", "101"}, {"datastore01", "ns01/ns02", "ct", "102"}}},
		{name: "a namespace PBS removed in part", path: "/datastores/datastore01/namespaces",
			body: `{"ns":"ns01","delete_groups":true}`, action: "namespace_deleted",
			answer: pbsRefusal(http.StatusBadRequest, protectedKept), wantStatus: http.StatusBadGateway,
			partial: protectedKept},
		{name: "a group removed", path: "/datastores/datastore01/groups",
			body: `{"ns":"ns01","backup_type":"vm","backup_id":"101"}`, action: "backup_group_deleted",
			answer:     pbsData(`{"protected-snapshots":0,"removed-groups":1,"removed-snapshots":2}`),
			wantStatus: http.StatusOK, dropped: [][]any{{"datastore01", "ns01", "vm", "101"}}},
		{name: "a group PBS removed in part", path: "/datastores/datastore01/groups",
			body: `{"ns":"ns01","backup_type":"vm","backup_id":"101"}`, action: "backup_group_deleted",
			answer: pbsRefusal(http.StatusBadRequest, protectedKept), wantStatus: http.StatusBadGateway,
			partial: protectedKept},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			h.mount(http.MethodDelete, "/datastores/:store/namespaces", mirror, h.handler.DeleteNamespace)
			h.mount(http.MethodDelete, "/datastores/:store/groups", mirror, h.handler.DeleteBackupGroup)
			h.answer(http.MethodDelete, "", tt.answer)
			h.dbtx.allow("ListPBSSnapshotsByDatastore", cached...)
			h.dbtx.allow("DeletePBSGroupSnapshots")

			status, body := h.call(t, http.MethodDelete, tt.path, tt.body)
			if status != tt.wantStatus || (tt.partial != "" && !strings.Contains(body, tt.partial)) {
				t.Fatalf("status %d (%s), want %d", status, body, tt.wantStatus)
			}
			audits := h.dbtx.auditInserts(t)
			if len(audits) != 1 || audits[0].Action != tt.action {
				t.Fatalf("audit rows %+v, want one %s", audits, tt.action)
			}
			var details map[string]any
			if err := json.Unmarshal(audits[0].Details, &details); err != nil {
				t.Fatal(err)
			}
			_, marked := details["partial"]
			if tt.partial == "" && marked || tt.partial != "" && (details["partial"] != true || details["error"] != tt.partial) {
				t.Errorf("audit details %s, want partial only with %q", audits[0].Details, tt.partial)
			}
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindPBSChange && ev.Action == tt.action
			}) {
				t.Errorf("no %s event names %s", events.KindPBSChange, tt.action)
			}
			var want [][]any
			for _, group := range tt.dropped {
				want = append(want, append([]any{h.pbsID}, group...))
			}
			if got := h.dbtx.queried("DeletePBSGroupSnapshots"); !reflect.DeepEqual(got, want) {
				t.Errorf("dropped %v from the cache, want %v", got, want)
			}
		})
	}
}
