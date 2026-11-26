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

// pbsContentWriteCase is one write of the Content view: the request, PBS's
// answer (its data, in PBS's shape), what PBS must receive (one call, or none
// when the request is refused before it), and the audit row's action and label.
type pbsContentWriteCase struct {
	name, method, path, body, answer string
	wantStatus                       int
	wantTarget                       string
	wantForm                         url.Values
	action, label                    string
}

// runPBSContentWrites drives each case through a fresh harness with routes
// mounted.
func runPBSContentWrites(t *testing.T, mount func(*pbsUPIDHarness), cases []pbsContentWriteCase) {
	t.Helper()
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPBSHarness(t)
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
			audits := h.dbtx.auditInserts(t)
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
