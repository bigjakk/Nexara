package proxmox

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const cpuModelsPath = "/api2/json/cluster/qemu/custom-cpu-models"

func TestCustomCPUModelWrites_SendExactly(t *testing.T) {
	t.Parallel()
	no, level, bits := false, int64(30), 40
	for _, tt := range []struct {
		name         string
		call         func(*Client) error
		method, path string
		want         url.Values
	}{
		// The prefix is stripped: Proxmox adds it, and the path takes the bare name.
		{"create, prefix typed", mappingCallID((*Client).CreateCustomCPUModel, "custom-model01",
			CustomCPUModelParams{ReportedModel: strPtr("EPYC"), Hidden: &no, Flags: strPtr("+aes;-md-clear"), GuestPhysBits: &bits, Level: &level}),
			http.MethodPost, cpuModelsPath,
			url.Values{"cputype": {"model01"}, "reported-model": {"EPYC"}, "hidden": {"0"}, "flags": {"+aes;-md-clear"}, "guest-phys-bits": {"40"}, "level": {"30"}}},
		// Changed keys only; removals in one delete list.
		{"update, one change and two removals", mappingCallID((*Client).UpdateCustomCPUModel, "custom-model01",
			UpdateCustomCPUModelParams{CustomCPUModelParams: CustomCPUModelParams{HVVendorID: strPtr("example01")},
				Delete: []string{"flags", "level"}, Digest: mappingTestDigest}),
			http.MethodPut, cpuModelsPath + "/model01",
			url.Values{"hv-vendor-id": {"example01"}, "delete": {"flags,level"}, "digest": {mappingTestDigest}}},
		// 35 characters edit and delete as they create; a name that itself starts with
		// custom- is sent with the prefix, so Proxmox's one strip leaves it whole.
		{"update, a 35-character name", mappingCallID((*Client).UpdateCustomCPUModel, "custom-"+strings.Repeat("a", 35),
			UpdateCustomCPUModelParams{CustomCPUModelParams: CustomCPUModelParams{Hidden: &no}, Digest: mappingTestDigest}),
			http.MethodPut, cpuModelsPath + "/" + strings.Repeat("a", 35),
			url.Values{"hidden": {"0"}, "digest": {mappingTestDigest}}},
		{"delete, a name starting with custom-", mappingCall((*Client).DeleteCustomCPUModel, "custom-custom-x"),
			http.MethodDelete, cpuModelsPath + "/custom-custom-x", url.Values{}},
		{"create, a name starting with custom-", mappingCallID((*Client).CreateCustomCPUModel, "custom-custom-x",
			CustomCPUModelParams{ReportedModel: strPtr("EPYC")}),
			http.MethodPost, cpuModelsPath, url.Values{"cputype": {"custom-custom-x"}, "reported-model": {"EPYC"}}},
		{"delete", mappingCall((*Client).DeleteCustomCPUModel, "model01"), http.MethodDelete, cpuModelsPath + "/model01", url.Values{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := requireSentOnce(t, tt.call)
			if req.method != tt.method || req.path != tt.path || !reflect.DeepEqual(req.form, tt.want) {
				t.Errorf("request = %s %s %v, want %s %s %v", req.method, req.path, req.form, tt.method, tt.path, tt.want)
			}
		})
	}
}

func TestCustomCPUModelWrites_RefuseBeforeSending(t *testing.T) {
	t.Parallel()
	create := func(edit func(*CustomCPUModelParams)) func(*Client) error {
		return mappingCallID((*Client).CreateCustomCPUModel, "model01", mappingEdited(CustomCPUModelParams{ReportedModel: strPtr("EPYC")}, edit))
	}
	update := func(edit func(*UpdateCustomCPUModelParams)) func(*Client) error {
		return mappingCallID((*Client).UpdateCustomCPUModel, "model01", mappingEdited(UpdateCustomCPUModelParams{Digest: mappingTestDigest}, edit))
	}
	for _, tt := range []struct {
		name string
		call func(*Client) error
	}{
		{"a key both sent and deleted", update(func(p *UpdateCustomCPUModelParams) { p.Flags = strPtr("+aes"); p.Delete = []string{"flags"} })},
		{"reported-model deleted", update(func(p *UpdateCustomCPUModelParams) { p.Delete = []string{"reported-model"} })},
		{"cputype deleted", update(func(p *UpdateCustomCPUModelParams) { p.Delete = []string{"cputype"} })},
		{"no digest", update(func(p *UpdateCustomCPUModelParams) { p.Digest = "" })},
		{"flags without a sign", update(func(p *UpdateCustomCPUModelParams) { p.Flags = strPtr("aes") })},
		{"flags with a stray separator", create(func(p *CustomCPUModelParams) { p.Flags = strPtr("+aes;") })},
		{"reported model with a space", create(func(p *CustomCPUModelParams) { p.ReportedModel = strPtr("EPYC v2") })},
		{"name over 40 after the prefix", mappingCallID((*Client).CreateCustomCPUModel, "custom-a"+strings.Repeat("b", 40), CustomCPUModelParams{ReportedModel: strPtr("EPYC")})},
		{"phys-bits under 8", create(func(p *CustomCPUModelParams) { p.PhysBits = strPtr("7") })},
		{"vendor id too long", create(func(p *CustomCPUModelParams) { p.HVVendorID = strPtr("abcdefghijklm") })},
		{"create without reported-model", create(func(p *CustomCPUModelParams) { p.ReportedModel = nil })},
		{"name with a dot", mappingCallID((*Client).CreateCustomCPUModel, "a.b", CustomCPUModelParams{ReportedModel: strPtr("EPYC")})},
		{"delete: name with a slash", mappingCall((*Client).DeleteCustomCPUModel, "a/b")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			requireRefusedUnsent(t, tt.call, ErrInvalidInput)
		})
	}
}

// The listing arrives with 1/0 booleans and numbers as Proxmox sends them.
func TestListCustomCPUModels_Decodes(t *testing.T) {
	t.Parallel()
	srv, _ := newRecordingServer(t, `{"data":[{"cputype":"custom-model01","reported-model":"EPYC","hidden":1,"level":30,"phys-bits":"host","digest":"d1"}]}`)
	got, err := newTestClient(t, srv.URL).ListCustomCPUModels(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	m := got[0]
	if m.Hidden == nil || !bool(*m.Hidden) || m.Level == nil || *m.Level != 30 || m.PhysBits == nil || *m.PhysBits != "host" || m.Flags != "" {
		t.Errorf("decoded %+v", m)
	}
}
