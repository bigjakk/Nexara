package proxmox

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
)

// A mute sends ttl and sticky only when set; an unmute sends value=0 alone,
// whatever else the caller holds; a code or ttl Proxmox's pattern refuses
// never leaves.
func TestSetCephHealthMute(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name   string
		code   string
		mute   bool
		ttl    string
		sticky bool
		want   url.Values
		bad    bool
	}{
		{"mute with ttl and sticky", "OSDMAP_FLAGS", true, "1d12h", true,
			url.Values{"value": {"1"}, "ttl": {"1d12h"}, "sticky": {"1"}}, false},
		{"mute without expiry", "OSDMAP_FLAGS", true, "", false, url.Values{"value": {"1"}}, false},
		{"unmute sends value alone", "OSDMAP_FLAGS", false, "1h", true, url.Values{"value": {"0"}}, false},
		{"lowercase code", "osdmap_flags", true, "", false, nil, true},
		{"code with a path", "A/../B", true, "", false, nil, true},
		{"ttl without a unit", "OSDMAP_FLAGS", true, "12", false, nil, true},
		{"ttl with a newline", "OSDMAP_FLAGS", true, "1h\n", false, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var gotPath, gotMethod string
			var got url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath, gotMethod = r.URL.Path, r.Method
				_ = r.ParseForm()
				got = r.PostForm
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":null}`))
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			err = c.SetCephHealthMute(context.Background(), tt.code, tt.mute, tt.ttl, tt.sticky)
			if tt.bad {
				if !errors.Is(err, ErrInvalidInput) || gotMethod != "" {
					t.Errorf("err = %v, sent %q; want ErrInvalidInput and nothing sent", err, gotMethod)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if gotMethod != http.MethodPut || gotPath != "/api2/json/cluster/ceph/health-mute/"+tt.code || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("sent %s %s %v, want PUT .../health-mute/%s %v", gotMethod, gotPath, got, tt.code, tt.want)
			}
		})
	}
}
