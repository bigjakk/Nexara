package handlers

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

func pbsInterfaceMirror(t *testing.T) apischema.Properties {
	t.Helper()
	props := apischema.Properties{
		"iface":  {Type: apischema.String},
		"delete": {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
		"digest": {Type: apischema.String, Optional: true},
	}
	for _, key := range pbsInterfaceTextOptions {
		props[key] = apischema.Property{Type: apischema.String, Optional: true}
	}
	for _, key := range pbsInterfaceCountOptions {
		props[key] = apischema.Property{Type: apischema.Integer, Optional: true}
	}
	for _, key := range pbsInterfaceFlagOptions {
		props[key] = apischema.Property{Type: apischema.Boolean, Optional: true}
	}
	for _, key := range pbsInterfaceListOptions {
		props[key] = apischema.Property{Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}}
	}
	return compiledMirror(t, props)
}

// The list answers the staged diff and digest in PBS's shape; a create joins
// bridge_ports with commas and an emptied list on a change is a clear; Apply
// answers the UPID of the reload and records it as a task.
func TestPBSNetwork(t *testing.T) {
	t.Parallel()
	digest := strings.Repeat("ef", 32)
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/node/network", nil, h.handler.ListPBSInterfaces)
	h.mount(http.MethodPost, "/node/network", pbsInterfaceMirror(t), h.handler.CreatePBSInterface)
	h.mount(http.MethodPut, "/node/network", nil, h.handler.ApplyPBSNetwork)
	h.mount(http.MethodDelete, "/node/network", nil, h.handler.RevertPBSNetwork)
	h.mount(http.MethodPut, "/node/network/:iface", pbsInterfaceMirror(t), h.handler.UpdatePBSInterface)
	h.mount(http.MethodDelete, "/node/network/:iface", pbsInterfaceMirror(t), h.handler.DeletePBSInterface)
	// PBS's list: each item carries iface and the digest; the diff sits beside data.
	h.answer(http.MethodGet, "/nodes/localhost/network", pbsAnswer{status: 200, body: `{"data":[` +
		`{"iface":"vmbr0","type":"bridge","autostart":true,"active":true,"bridge_ports":["nic0","nic1"],"digest":"` + digest + `"}],` +
		`"changes":"--- a\n+++ b\n"}`})
	h.answer(http.MethodPost, "/nodes/localhost/network", pbsData("null"))
	h.answer(http.MethodPut, "/nodes/localhost/network", pbsData(`"`+pbsUPIDSample+`"`))
	h.answer(http.MethodPut, "/nodes/localhost/network/vmbr0", pbsData("null"))
	h.answer(http.MethodDelete, "", pbsData("null"))

	status, body := h.call(t, http.MethodGet, "/node/network", "")
	if status != 200 || !jsonEqual(body, `{"interfaces":[{"name":"vmbr0","iface":"vmbr0","type":"bridge","autostart":true,`+
		`"active":true,"bridge_ports":["nic0","nic1"],"digest":"`+digest+`"}],"changes":"--- a\n+++ b\n","digest":"`+digest+`"}`) {
		t.Fatalf("list = %d %s", status, body)
	}
	if s, b := h.call(t, http.MethodPost, "/node/network",
		`{"iface":"vmbr1","type":"bridge","bridge_ports":["nic2","nic3"],"autostart":true}`); s != 200 {
		t.Fatalf("create = %d %s", s, b)
	}
	if s, b := h.call(t, http.MethodPut, "/node/network/vmbr0", `{"bridge_ports":[],"digest":"`+digest+`"}`); s != 200 {
		t.Fatalf("update = %d %s", s, b)
	}
	if s, b := h.call(t, http.MethodPut, "/node/network", ""); s != 200 || !strings.Contains(b, pbsUPIDSample) {
		t.Fatalf("apply = %d %s", s, b)
	}
	if s, b := h.call(t, http.MethodDelete, "/node/network", ""); s != 200 {
		t.Fatalf("revert = %d %s", s, b)
	}

	var forms []map[string][]string
	for _, call := range h.capture.received() {
		if call.Method != http.MethodGet && strings.HasSuffix(call.Target, "network") || strings.HasSuffix(call.Target, "vmbr0") {
			forms = append(forms, call.Form)
		}
	}
	want := []map[string][]string{
		{"iface": {"vmbr1"}, "type": {"bridge"}, "bridge_ports": {"nic2,nic3"}, "autostart": {"true"}},
		{"delete": {"bridge_ports"}, "digest": {digest}},
		{},
		{},
	}
	if !reflect.DeepEqual(forms, want) {
		t.Errorf("forms = %v, want %v", forms, want)
	}
	if n := len(h.dbtx.queried("InsertPBSTaskHistory")); n != 1 {
		t.Errorf("the apply was recorded %d times as a task, want once", n)
	}
}
