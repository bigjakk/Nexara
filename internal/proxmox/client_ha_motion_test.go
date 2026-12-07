package proxmox

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"testing"
)

// The HA move routes answer in the shape of pve-ha-manager's Resources.pm; the
// form carries only what was asked, and a refused sid never leaves the client.
func TestHAMotion(t *testing.T) {
	t.Parallel()
	const answer = `{"sid":"vm:100","requested-node":"pve-02","comigrated-resources":["vm:101"],` +
		`"blocking-resources":[{"sid":"vm:102","cause":"resource-affinity"}]}`
	reply := answer
	var gotPath string
	var gotForm url.Values
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/cluster/ha/resources/": func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			_ = r.ParseForm()
			gotForm = r.PostForm
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":` + reply + `}`))
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)

	for _, tt := range []struct {
		name     string
		call     func() (*HAMotionAnswer, error)
		wantPath string
		wantForm url.Values
	}{
		{"migrate sends no option unasked", func() (*HAMotionAnswer, error) {
			return c.MigrateHAResource(context.Background(), "vm:100", HAMigrateParams{Node: "pve-02"})
		}, "/api2/json/cluster/ha/resources/vm:100/migrate", url.Values{"node": {"pve-02"}}},
		{"migrate sends both options", func() (*HAMotionAnswer, error) {
			return c.MigrateHAResource(context.Background(), "vm:100",
				HAMigrateParams{Node: "pve-02", SkipConfigCheck: true, WithConntrackState: true})
		}, "/api2/json/cluster/ha/resources/vm:100/migrate",
			url.Values{"node": {"pve-02"}, "skip-config-check": {"1"}, "with-conntrack-state": {"1"}}},
		{"relocate sends the node", func() (*HAMotionAnswer, error) {
			return c.RelocateHAResource(context.Background(), "vm:100", "pve-02")
		}, "/api2/json/cluster/ha/resources/vm:100/relocate", url.Values{"node": {"pve-02"}}},
	} {
		gotPath, gotForm = "", nil
		ans, err := tt.call()
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if gotPath != tt.wantPath || !reflect.DeepEqual(gotForm, tt.wantForm) {
			t.Errorf("%s: sent %s %v, want %s %v", tt.name, gotPath, gotForm, tt.wantPath, tt.wantForm)
		}
		if ans.RequestedNode != "pve-02" || len(ans.ComigratedResource) != 1 ||
			len(ans.BlockingResources) != 1 || ans.BlockingResources[0].Cause != "resource-affinity" {
			t.Errorf("%s: answer = %+v", tt.name, ans)
		}
	}

	// PVE 8 answers null: the call still succeeds, with nothing in the answer.
	reply = "null"
	if ans, err := c.RelocateHAResource(context.Background(), "vm:100", "pve-02"); err != nil || ans == nil || ans.RequestedNode != "" {
		t.Errorf("null answer: %+v, %v; want an empty answer and no error", ans, err)
	}

	gotPath = ""
	if _, err := c.RelocateHAResource(context.Background(), "../nodes", "pve-02"); err == nil || gotPath != "" {
		t.Errorf("a traversal sid: err = %v, sent %q; want a refusal with nothing sent", err, gotPath)
	}
}
