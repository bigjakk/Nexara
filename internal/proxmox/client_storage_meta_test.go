package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
)

func TestUPIDStartTime(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, upid string
		want       int64
		ok         bool
	}{
		{"pve", "UPID:pve-01:0001A2B3:00C0FFEE:6553F100:vzdump:101:alice@pve:", 0x6553F100, true},
		{"pbs, with a task id", "UPID:datastore01:0001A2B3:00C0FFEE:00000001:6553F100:verificationjob:datastore01\\x3av\\x2d1:alice@pbs:", 0x6553F100, true},
		{"empty", "", 0, false},
		{"garbage", "UPID:pve-01:zz", 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := UPIDStartTime(tt.upid)
			if got != tt.want || ok != tt.ok {
				t.Errorf("UPIDStartTime(%q) = %d, %v; want %d, %v", tt.upid, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// The reference is Proxmox's pattern, tag-less: a tag, a scheme or a flag-like value never
// reaches the node, and a valid one is sent as the one query parameter.
func TestQueryOCIRepoTags(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve-01/query-oci-repo-tags": func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.RawQuery; got != "reference=docker.io%2Flibrary%2Falpine" {
				t.Errorf("query = %q", got)
			}
			jsonResponse(w, json.RawMessage(`["3.19","latest"]`))
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	tags, err := c.QueryOCIRepoTags(context.Background(), "pve-01", "docker.io/library/alpine")
	if err != nil || !reflect.DeepEqual(tags, []string{"3.19", "latest"}) {
		t.Errorf("tags %v, err %v", tags, err)
	}
	for _, ref := range []string{"docker.io/library/alpine:3.19", "https://docker.io/x", "-x", "Alpine", ""} {
		if _, err := c.QueryOCIRepoTags(context.Background(), "pve-01", ref); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%q: err = %v, want ErrInvalidInput", ref, err)
		}
	}
}

func TestGetStorageIdentity(t *testing.T) {
	t.Parallel()
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve-01/storage/store01/identity": func(w http.ResponseWriter, _ *http.Request) {
			jsonResponse(w, json.RawMessage(`{"type":"pbs","id":"0123abcd"}`))
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	got, err := c.GetStorageIdentity(context.Background(), "pve-01", "store01")
	if err != nil || got != (StorageIdentity{ID: "0123abcd", Type: "pbs"}) {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := c.GetStorageIdentity(context.Background(), "pve-01", "../x"); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a path-shaped storage id: err = %v, want ErrInvalidInput", err)
	}
}
