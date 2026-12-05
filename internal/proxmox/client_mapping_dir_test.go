package proxmox

import (
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const dirMappingsPath = "/api2/json/cluster/mapping/dir"

// What the directory writes send, and that a path or node can never add a key
// to the property string Proxmox parses.
func TestDirMappingWrites_SendExactly(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name         string
		call         func(*Client) error
		method, path string
		want         url.Values
	}{
		{"create",
			mappingCall((*Client).CreateDirMapping, CreateDirMappingParams{ID: "share01", Description: "Example share", Node: "pve-01", Path: "/mnt/share"}),
			http.MethodPost, dirMappingsPath,
			url.Values{"id": {"share01"}, "map": {"node=pve-01,path=/mnt/share"}, "description": {"Example share"}}},
		{"update, two entries, description untouched",
			mappingCallID((*Client).UpdateDirMapping, "share01", UpdateDirMappingParams{Map: []string{"path=/mnt/a,node=pve-01", "node=pve-02,path=/srv/b c"}, Digest: mappingTestDigest}),
			http.MethodPut, dirMappingsPath + "/share01",
			url.Values{"map": {"node=pve-01,path=/mnt/a", "node=pve-02,path=/srv/b c"}, "digest": {mappingTestDigest}}},
		// An emptied description is the delete and never also a value.
		{"update, an emptied description is deleted",
			mappingCallID((*Client).UpdateDirMapping, "share01", UpdateDirMappingParams{Map: []string{"node=pve-01,path=/mnt/a"}, Description: strPtr(""), Digest: mappingTestDigest}),
			http.MethodPut, dirMappingsPath + "/share01",
			url.Values{"map": {"node=pve-01,path=/mnt/a"}, "delete": {"description"}, "digest": {mappingTestDigest}}},
		{"delete", mappingCall((*Client).DeleteDirMapping, "share01"), http.MethodDelete, dirMappingsPath + "/share01", url.Values{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := requireSentOnce(t, tt.call)
			if req.method != tt.method || req.path != tt.path || !reflect.DeepEqual(req.form, tt.want) {
				t.Errorf("request = %s %s %v, want %s %s %v", req.method, req.path, req.form, tt.method, tt.path, tt.want)
			}
			for _, removed := range strings.Split(req.form.Get("delete"), ",") {
				if removed != "" && req.form.Has(removed) {
					t.Errorf("%q is both set and deleted", removed)
				}
			}
		})
	}
}

func TestDirMappingWrites_RefuseBeforeSending(t *testing.T) {
	t.Parallel()
	create := func(edit func(*CreateDirMappingParams)) func(*Client) error {
		return mappingCall((*Client).CreateDirMapping, mappingEdited(CreateDirMappingParams{ID: "share01", Node: "pve-01", Path: "/mnt/share"}, edit))
	}
	update := func(maps ...string) func(*Client) error {
		return mappingCallID((*Client).UpdateDirMapping, "share01", UpdateDirMappingParams{Map: maps, Digest: mappingTestDigest})
	}
	for _, tt := range []struct {
		name string
		call func(*Client) error
	}{
		{"create: path smuggling a key", create(func(p *CreateDirMappingParams) { p.Path = "/mnt/a,node=pve-02" })},
		{"create: path ending in a comma", create(func(p *CreateDirMappingParams) { p.Path = "/etc," })},
		{"create: path with =", create(func(p *CreateDirMappingParams) { p.Path = "/mnt/a=b" })},
		{"create: path with ;", create(func(p *CreateDirMappingParams) { p.Path = "/mnt/a;b" })},
		{"create: path with parentheses", create(func(p *CreateDirMappingParams) { p.Path = "/mnt/(a)" })},
		{"create: path with a line feed", create(func(p *CreateDirMappingParams) { p.Path = "/mnt/a\nb" })},
		{"create: path ending in a space", create(func(p *CreateDirMappingParams) { p.Path = "/mnt/a " })},
		{"create: relative path", create(func(p *CreateDirMappingParams) { p.Path = "mnt/a" })},
		{"create: root", create(func(p *CreateDirMappingParams) { p.Path = "/" })},
		{"create: node smuggling a key", create(func(p *CreateDirMappingParams) { p.Node = "pve-01,path=/etc" })},
		{"create: id with a dot", create(func(p *CreateDirMappingParams) { p.ID = "a.b" })},
		{"update: entry with an unknown key", update("node=pve-01,path=/mnt/a,id=1")},
		{"update: path twice", update("node=pve-01,path=/mnt/a,path=/etc")},
		{"update: two entries for one node", update("node=pve-01,path=/mnt/a", "node=pve-01,path=/mnt/b")},
		{"update: empty map", update()},
		{"update: no digest", mappingCallID((*Client).UpdateDirMapping, "share01", UpdateDirMappingParams{Map: []string{"node=pve-01,path=/mnt/a"}})},
		{"delete: id with a slash", mappingCall((*Client).DeleteDirMapping, "a/../b")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv, seen := newRecordingServer(t, `{"data":null}`)
			err := tt.call(newTestClient(t, srv.URL))
			if !errors.Is(err, ErrInvalidInput) || len(*seen) != 0 {
				t.Errorf("err = %v, requests = %d, want ErrInvalidInput and none", err, len(*seen))
			}
		})
	}
}
