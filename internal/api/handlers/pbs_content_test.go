package handlers

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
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
