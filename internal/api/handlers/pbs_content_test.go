package handlers

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The namespace list asks PBS's namespace endpoint for what the caller named, and
// for nothing it left out (an older PBS refuses an unknown key), and answers PBS's
// list, the parent first, as items.
func TestListNamespacesAsksPBSForWhatTheCallerNamed(t *testing.T) {
	t.Parallel()
	mirror := apischema.Properties{
		"store":     {Type: apischema.String, Pattern: apischema.Rule("pbs-safe-id"), MaxLength: apischema.Ptr(64)},
		"parent":    {Type: apischema.String, Optional: true, Pattern: apischema.Rule("pbs-backup-ns")},
		"max_depth": {Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(7.0)},
	}
	for _, tt := range []struct {
		query, pbsList, wantTarget string
		want                       []proxmox.PBSNamespace
	}{
		{"?parent=ns01&max_depth=7", `[{"ns":"ns01"},{"ns":"ns01/ns02"}]`,
			"/api2/json/admin/datastore/datastore01/namespace?max-depth=7&parent=ns01",
			[]proxmox.PBSNamespace{{NS: "ns01"}, {NS: "ns01/ns02"}}},
		{"", `[{"ns":""},{"ns":"ns01"}]`,
			"/api2/json/admin/datastore/datastore01/namespace",
			[]proxmox.PBSNamespace{{NS: ""}, {NS: "ns01"}}},
	} {
		h := newPBSHarness(t)
		h.mount(http.MethodGet, "/datastores/:store/namespaces", mirror, h.handler.ListNamespaces)
		h.answer(http.MethodGet, "/admin/datastore/datastore01/namespace", pbsData(tt.pbsList))

		status, body := h.call(t, http.MethodGet, "/datastores/datastore01/namespaces"+tt.query, "")
		var got struct {
			Items []proxmox.PBSNamespace `json:"items"`
		}
		if status != http.StatusOK || json.Unmarshal([]byte(body), &got) != nil {
			t.Fatalf("%q: status %d, body %s", tt.query, status, body)
		}
		if target := h.capture.only(t); target != tt.wantTarget {
			t.Errorf("%q: PBS was asked for %q, want %q", tt.query, target, tt.wantTarget)
		}
		if !reflect.DeepEqual(got.Items, tt.want) {
			t.Errorf("%q: items %+v, want %+v", tt.query, got.Items, tt.want)
		}
	}
}

// pbsContentWriteCase is one call of the Content view: the request, PBS's
// answer (its data, in PBS's shape), what PBS must receive (one call, or none
// when the request is refused before it), the answer when it matters, and the
// audit row's action and label ("" for a read, which writes none).
type pbsContentWriteCase struct {
	name, method, path, body, answer string
	wantStatus                       int
	wantTarget                       string
	wantForm                         url.Values
	wantBody                         string
	action, label                    string
	// grants, when set, are the caller's permissions; otherwise every one.
	grants []string
}

// runPBSContentWrites drives each case through a fresh harness with routes
// mounted.
func runPBSContentWrites(t *testing.T, mount func(*pbsUPIDHarness), cases []pbsContentWriteCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
			if tt.grants != nil {
				h.engine = newGrantEngine(tt.grants...)
			}
			mount(h)
			h.answer(tt.method, "", pbsData(tt.answer))
			status, body := h.call(t, tt.method, tt.path, tt.body)
			if status != tt.wantStatus {
				t.Fatalf("status %d (%s), want %d", status, body, tt.wantStatus)
			}
			calls := h.capture.received()
			if tt.wantTarget == "" {
				if len(calls) != 0 {
					t.Fatalf("PBS was asked %v, want nothing", calls)
				}
				return
			}
			if len(calls) != 1 || calls[0].Method != tt.method || calls[0].Target != tt.wantTarget {
				t.Fatalf("PBS saw %v, want one %s %s", calls, tt.method, tt.wantTarget)
			}
			if tt.wantForm != nil && !reflect.DeepEqual(calls[0].Form, tt.wantForm) {
				t.Errorf("PBS was sent %v, want %v", calls[0].Form, tt.wantForm)
			}
			if tt.wantBody != "" {
				var got, want any
				if json.Unmarshal([]byte(body), &got) != nil || json.Unmarshal([]byte(tt.wantBody), &want) != nil ||
					!reflect.DeepEqual(got, want) {
					t.Errorf("answered %s, want %s", body, tt.wantBody)
				}
			}
			audits := h.dbtx.auditInserts(t)
			if tt.action == "" {
				if len(audits) != 0 {
					t.Errorf("a read wrote audit rows %+v", audits)
				}
				return
			}
			if len(audits) != 1 || audits[0].Action != tt.action || audits[0].ResourceType != "pbs_server" {
				t.Fatalf("audit rows %+v, want one %s under the server", audits, tt.action)
			}
			var details map[string]any
			if err := json.Unmarshal(audits[0].Details, &details); err != nil || details["resource_name"] != tt.label {
				t.Errorf("audit details %s, want resource_name %q", audits[0].Details, tt.label)
			}
			if !slices.ContainsFunc(h.published(t), func(ev events.Event) bool {
				return ev.Kind == events.KindPBSChange && ev.Action == tt.action
			}) {
				t.Errorf("no %s event names %s", events.KindPBSChange, tt.action)
			}
		})
	}
}

// The namespace writes reach PBS's own calls with what the caller named and
// nothing else (an older PBS refuses a key it does not know): no parent for
// the root, delete-groups only when ticked, and never the root for removal.
func TestNamespaceWritesReachPBSAsAsked(t *testing.T) {
	t.Parallel()
	// The routes' parameters, but for the declaration's refusal of a root ns,
	// left out so that case reaches the client's own refusal.
	mirror := apischema.Properties{
		"store":         {Type: apischema.String},
		"name":          {Type: apischema.String, Optional: true},
		"parent":        {Type: apischema.String, Optional: true},
		"ns":            {Type: apischema.String, Optional: true},
		"delete_groups": {Type: apischema.Boolean, Optional: true},
		"target_ns":     {Type: apischema.String, Optional: true},
		"max_depth":     {Type: apischema.Integer, Optional: true},
		"merge_groups":  {Type: apischema.Boolean, Optional: true},
		"delete_source": {Type: apischema.Boolean, Optional: true},
	}
	mount := func(h *pbsUPIDHarness) {
		h.mount(http.MethodPost, "/datastores/:store/namespaces", mirror, h.handler.CreateNamespace)
		h.mount(http.MethodDelete, "/datastores/:store/namespaces", mirror, h.handler.DeleteNamespace)
		h.mount(http.MethodPost, "/datastores/:store/namespaces/move", mirror, h.handler.MoveNamespace)
	}
	const base = "/api2/json/admin/datastore/datastore01"
	runPBSContentWrites(t, mount, []pbsContentWriteCase{
		{name: "create at the root", method: http.MethodPost, path: "/datastores/datastore01/namespaces",
			body: `{"name":"ns01"}`, answer: `"ns01"`, wantStatus: http.StatusOK, wantTarget: base + "/namespace",
			wantForm: url.Values{"name": {"ns01"}}, action: "namespace_created", label: "datastore01/ns01"},
		{name: "create below a parent", method: http.MethodPost, path: "/datastores/datastore01/namespaces",
			body: `{"name":"ns02","parent":"ns01"}`, answer: `"ns01/ns02"`, wantStatus: http.StatusOK,
			wantTarget: base + "/namespace", wantForm: url.Values{"name": {"ns02"}, "parent": {"ns01"}},
			action: "namespace_created", label: "datastore01/ns01/ns02"},
		{name: "delete, empty namespaces only", method: http.MethodDelete, path: "/datastores/datastore01/namespaces",
			body: `{"ns":"ns01"}`, answer: "null", wantStatus: http.StatusOK, wantTarget: base + "/namespace?ns=ns01",
			action: "namespace_deleted", label: "datastore01/ns01"},
		{name: "delete with its groups", method: http.MethodDelete, path: "/datastores/datastore01/namespaces",
			body: `{"ns":"ns01","delete_groups":true}`, answer: "null", wantStatus: http.StatusOK,
			wantTarget: base + "/namespace?delete-groups=true&ns=ns01", action: "namespace_deleted",
			label: "datastore01/ns01"},
		{name: "the root is never removed", method: http.MethodDelete, path: "/datastores/datastore01/namespaces",
			body: `{"ns":"","delete_groups":true}`, answer: "null", wantStatus: http.StatusBadRequest},
		{name: "move", method: http.MethodPost, path: "/datastores/datastore01/namespaces/move",
			body: `{"ns":"ns01","target_ns":"ns02/ns01","merge_groups":false}`, answer: `"` + pbsUPIDSample + `"`,
			wantStatus: http.StatusOK, wantTarget: base + "/move-namespace",
			wantForm: url.Values{"ns": {"ns01"}, "target-ns": {"ns02/ns01"}, "merge-groups": {"false"}},
			action:   "namespace_moved", label: "datastore01/ns01"},
	})
}

// The group calls reach PBS's own group endpoints in the group's namespace, the
// root sending none, and the reads answer what PBS gave: the live list with
// each group's comment, and the whole note.
func TestBackupGroupCallsReachPBSInTheirNamespace(t *testing.T) {
	t.Parallel()
	mirror := apischema.Properties{
		"store":       {Type: apischema.String},
		"ns":          {Type: apischema.String, Optional: true},
		"backup_type": {Type: apischema.String, Optional: true},
		"backup_id":   {Type: apischema.String, Optional: true},
		"comment":     {Type: apischema.String, Optional: true},
		"target_ns":   {Type: apischema.String, Optional: true},
		"merge_group": {Type: apischema.Boolean, Optional: true},
	}
	mount := func(h *pbsUPIDHarness) {
		h.mount(http.MethodGet, "/datastores/:store/groups", mirror, h.handler.ListBackupGroups)
		h.mount(http.MethodDelete, "/datastores/:store/groups", mirror, h.handler.DeleteBackupGroup)
		h.mount(http.MethodGet, "/datastores/:store/groups/notes", mirror, h.handler.GetGroupNotes)
		h.mount(http.MethodPut, "/datastores/:store/groups/notes", mirror, h.handler.UpdateGroupNotes)
		h.mount(http.MethodPost, "/datastores/:store/groups/move", mirror, h.handler.MoveBackupGroup)
		h.mount(http.MethodGet, "/datastores/:store/groups/snapshots", mirror, h.handler.ListGroupSnapshots)
	}
	const base = "/api2/json/admin/datastore/datastore01"
	const group = `{"backup-type":"vm","backup-id":"101","last-backup":1700000000,"backup-count":2,` +
		`"owner":"alice@pbs","files":["index.json.blob"],"comment":"note01"}`
	// A SnapshotListItem as PBS answers it (src/tools/mod.rs backup_info_to_snapshot_list_item).
	const snapshot = `{"backup-type":"vm","backup-id":"101","backup-time":1700000000,"size":34359738880,` +
		`"protected":true,"owner":"alice@pbs","fingerprint":"aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99:` +
		`aa:bb:cc:dd:ee:ff:00:11:22:33:44:55:66:77:88:99","files":[{"filename":"drive-scsi0.img.fidx",` +
		`"crypt-mode":"encrypt","size":34359738368},{"filename":"index.json.blob","crypt-mode":"sign-only","size":512}]}`
	runPBSContentWrites(t, mount, []pbsContentWriteCase{
		{name: "list a namespace's groups", method: http.MethodGet, path: "/datastores/datastore01/groups?ns=ns01",
			answer: "[" + group + "]", wantStatus: http.StatusOK, wantTarget: base + "/groups?ns=ns01",
			wantBody: `{"items":[{"backup-type":"vm","backup-id":"101","last-backup":1700000000,` +
				`"backup-count":2,"owner":"alice@pbs","comment":"note01"}],"total":1}`},
		{name: "list the root's groups", method: http.MethodGet, path: "/datastores/datastore01/groups",
			answer: "[]", wantStatus: http.StatusOK, wantTarget: base + "/groups"},
		{name: "remove a group", method: http.MethodDelete, path: "/datastores/datastore01/groups",
			body:   `{"ns":"ns01","backup_type":"vm","backup_id":"101"}`,
			answer: `{"protected-snapshots":0,"removed-groups":1,"removed-snapshots":2}`, wantStatus: http.StatusOK,
			wantTarget: base + "/groups?backup-id=101&backup-type=vm&ns=ns01",
			action:     "backup_group_deleted", label: "datastore01/ns01/vm/101"},
		{name: "read a group's note", method: http.MethodGet,
			path:   "/datastores/datastore01/groups/notes?ns=ns01&backup_type=vm&backup_id=101",
			answer: `"line 1\nline 2"`, wantStatus: http.StatusOK,
			wantTarget: base + "/group-notes?backup-id=101&backup-type=vm&ns=ns01",
			wantBody:   `{"comment":"line 1\nline 2"}`},
		{name: "read a group's snapshots with their files and key", method: http.MethodGet,
			path:   "/datastores/datastore01/groups/snapshots?ns=ns01&backup_type=vm&backup_id=101",
			answer: "[" + snapshot + "]", wantStatus: http.StatusOK,
			wantTarget: base + "/snapshots?backup-id=101&backup-type=vm&ns=ns01",
			wantBody:   `{"items":[` + snapshot + `],"total":1}`},
		{name: "replace a group's note", method: http.MethodPut, path: "/datastores/datastore01/groups/notes",
			body:   `{"ns":"ns01","backup_type":"vm","backup_id":"101","comment":"line 1"}`,
			answer: "null", wantStatus: http.StatusOK, wantTarget: base + "/group-notes",
			wantForm: url.Values{"ns": {"ns01"}, "backup-type": {"vm"}, "backup-id": {"101"}, "notes": {"line 1"}},
			action:   "backup_group_notes_updated", label: "datastore01/ns01/vm/101"},
		{name: "move a root group into a namespace", method: http.MethodPost, path: "/datastores/datastore01/groups/move",
			body:   `{"backup_type":"vm","backup_id":"101","target_ns":"ns01"}`,
			answer: `"` + pbsUPIDSample + `"`, wantStatus: http.StatusOK, wantTarget: base + "/move-group",
			wantForm: url.Values{"backup-type": {"vm"}, "backup-id": {"101"}, "target-ns": {"ns01"}},
			action:   "backup_group_moved", label: "datastore01/vm/101"},
	})
}

// Verify and Prune all reach PBS's own calls with what PBS's GUI sends: a
// snapshot's verify re-verifies it, an unticked Recursive is max-depth 0, and a
// dry run says so. A real prune takes delete:backup (operator decision 4).
func TestVerifyAndPruneAllReachPBSAsAsked(t *testing.T) {
	t.Parallel()
	count := apischema.Property{Type: apischema.Integer, Optional: true}
	mirror := apischema.Properties{
		"store":           {Type: apischema.String},
		"ns":              {Type: apischema.String, Optional: true},
		"backup_type":     {Type: apischema.String, Optional: true},
		"backup_id":       {Type: apischema.String, Optional: true},
		"backup_time":     count,
		"ignore_verified": {Type: apischema.Boolean, Optional: true},
		"outdated_after":  count,
		"max_depth":       count,
		"read_threads":    count,
		"verify_threads":  count,
		"dry_run":         {Type: apischema.Boolean, Optional: true},
		"keep_last":       count,
		"keep_hourly":     count,
		"keep_daily":      count,
		"keep_weekly":     count,
		"keep_monthly":    count,
		"keep_yearly":     count,
	}
	mount := func(h *pbsUPIDHarness) {
		h.mount(http.MethodPost, "/datastores/:store/verify", mirror, h.handler.VerifyDatastore)
		h.mount(http.MethodPost, "/datastores/:store/prune-datastore", mirror, h.handler.PruneAll)
	}
	const base = "/api2/json/admin/datastore/datastore01"
	upid := `"` + pbsUPIDSample + `"`
	runPBSContentWrites(t, mount, []pbsContentWriteCase{
		{name: "verify a namespace", method: http.MethodPost, path: "/datastores/datastore01/verify",
			body:   `{"ns":"ns01","max_depth":0,"ignore_verified":true,"outdated_after":30}`,
			answer: upid, wantStatus: http.StatusOK, wantTarget: base + "/verify",
			wantForm: url.Values{"ns": {"ns01"}, "max-depth": {"0"}, "ignore-verified": {"true"}, "outdated-after": {"30"}},
			action:   "datastore_verify_started", label: "datastore01/ns01"},
		{name: "verify one snapshot again", method: http.MethodPost, path: "/datastores/datastore01/verify",
			body:   `{"backup_type":"vm","backup_id":"101","backup_time":1700000000,"ignore_verified":false}`,
			answer: upid, wantStatus: http.StatusOK, wantTarget: base + "/verify",
			wantForm: url.Values{"backup-type": {"vm"}, "backup-id": {"101"}, "backup-time": {"1700000000"},
				"ignore-verified": {"false"}},
			action: "datastore_verify_started", label: "datastore01/vm/101"},
		{name: "prune all, not recursive, dry run", method: http.MethodPost, path: "/datastores/datastore01/prune-datastore",
			body:   `{"ns":"ns01","max_depth":0,"keep_last":1,"dry_run":true}`,
			answer: upid, wantStatus: http.StatusOK, wantTarget: base + "/prune-datastore",
			wantForm: url.Values{"ns": {"ns01"}, "max-depth": {"0"}, "keep-last": {"1"}, "dry-run": {"true"}}},
		{name: "prune all for real", method: http.MethodPost, path: "/datastores/datastore01/prune-datastore",
			body:   `{"keep_daily":7}`,
			answer: upid, wantStatus: http.StatusOK, wantTarget: base + "/prune-datastore",
			wantForm: url.Values{"keep-daily": {"7"}}, action: "datastore_prune_started", label: "datastore01"},
		{name: "a real prune needs delete:backup", method: http.MethodPost,
			path: "/datastores/datastore01/prune-datastore", body: `{"keep_daily":7}`, answer: upid,
			grants: []string{"manage:backup"}, wantStatus: http.StatusForbidden},
	})
}
