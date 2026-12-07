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

// Only the flags that are set reach Proxmox (an unset one is its default, and
// an unknown parameter is a 400), dry-run among them; a bad request is refused
// before anything is sent.
func TestCephRestartBulk(t *testing.T) {
	t.Parallel()
	no := false
	for _, tt := range []struct {
		name     string
		node     string // empty: the cluster form
		p        CephBulkRestart
		wantPath string
		want     url.Values
		bad      bool
	}{
		{"cluster dry run", "", CephBulkRestart{ServiceType: "mon", DryRun: true},
			"/api2/json/cluster/ceph/restart-bulk", url.Values{"service-type": {"mon"}, "dry-run": {"1"}}, false},
		{"cluster osd, every option", "", CephBulkRestart{ServiceType: "osd", Timeout: 90, Force: true, OnlyOutdated: true},
			"/api2/json/cluster/ceph/restart-bulk",
			url.Values{"service-type": {"osd"}, "timeout": {"90"}, "force": {"1"}, "only-outdated": {"1"}}, false},
		{"node form, noout off and resume", "pve-01", CephBulkRestart{ServiceType: "osd", DryRun: true, SetNoout: &no, Resume: true},
			"/api2/json/nodes/pve-01/ceph/restart-bulk",
			url.Values{"service-type": {"osd"}, "dry-run": {"1"}, "set-noout": {"0"}, "resume": {"1"}}, false},
		{"only-outdated of a mon", "", CephBulkRestart{ServiceType: "mon", OnlyOutdated: true}, "", nil, true},
		{"timeout below the minimum", "", CephBulkRestart{ServiceType: "mgr", Timeout: 29}, "", nil, true},
		{"node form takes osd only", "pve-01", CephBulkRestart{ServiceType: "mds"}, "", nil, true},
		{"unknown type", "", CephBulkRestart{ServiceType: "rgw"}, "", nil, true},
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
				_, _ = w.Write([]byte(`{"data":"UPID:pve-01:0001:0001:68000000:srvrestart:cluster-mon:root@pam:"}`))
			}))
			t.Cleanup(srv.Close)
			c, err := NewClient(ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			var upid string
			if tt.node == "" {
				upid, err = c.CephRestartBulkCluster(context.Background(), tt.p)
			} else {
				upid, err = c.CephRestartBulkNode(context.Background(), tt.node, tt.p)
			}
			if tt.bad {
				if !errors.Is(err, ErrInvalidInput) || gotMethod != "" {
					t.Errorf("err = %v, sent %q; want ErrInvalidInput and nothing sent", err, gotMethod)
				}
				return
			}
			if err != nil || upid == "" {
				t.Fatalf("upid %q, err %v", upid, err)
			}
			if gotMethod != http.MethodPost || gotPath != tt.wantPath || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("sent %s %s %v, want POST %s %v", gotMethod, gotPath, got, tt.wantPath, tt.want)
			}
		})
	}
}
