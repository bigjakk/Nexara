package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// nodeSystemRouteCount is how many endpoints registerNodeSystemEndpoints declares.
const nodeSystemRouteCount = 6

// nodeSystemPermissions is the permission of each route registerNodeSystemEndpoints
// declares; TestEveryDeclaredNodeRouteIsInTheTally defers to it.
var nodeSystemPermissions = map[string]string{
	"GET " + nodeScope + "/:node_name/disks/zfs/:pool_name": "view:node",
	"GET " + nodeScope + "/:node_name/hosts":                "view:node",
	"PUT " + nodeScope + "/:node_name/hosts":                "manage:node",
	"PUT " + nodeScope + "/:node_name/subscription":         "manage:node",
	"POST " + nodeScope + "/:node_name/subscription":        "manage:node",
	"DELETE " + nodeScope + "/:node_name/subscription":      "manage:node",
}

func TestNodeSystemRoutesAreDeclaredWithTheirPermission(t *testing.T) {
	t.Parallel()
	declared := declaredEndpointsWhere(t, func(e Endpoint) bool {
		_, ok := nodeSystemPermissions[e.Method+" "+e.Path]
		return ok
	})
	if len(declared) != nodeSystemRouteCount || len(nodeSystemPermissions) != nodeSystemRouteCount {
		t.Fatalf("declared %d, tallied %d, want %d", len(declared), len(nodeSystemPermissions), nodeSystemRouteCount)
	}
	for key, want := range nodeSystemPermissions {
		if got := declared[key].Permissions.Describe(); got != want {
			t.Errorf("%s declares %q, want %q", key, got, want)
		}
	}
}

// A degraded pool as Proxmox answers it (pve-storage Disks/ZFS.pm): optional
// fields absent, nested vdevs, a section with no counters, and a fractional
// counter, which zpool's "1.2K" becomes. The route must hand all of it on.
func TestNodeZFSPoolDetailPassesTheTreeThrough(t *testing.T) {
	t.Parallel()
	const upstream = `{"data":{"name":"store01","state":"DEGRADED","status":"One or more devices has been removed.",` +
		`"scan":"scrub repaired 0B in 00:10:01","errors":"No known data errors","children":[` +
		`{"name":"store01","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","children":[` +
		`{"name":"mirror-0","state":"DEGRADED","read":0,"write":0,"cksum":0,"msg":"","children":[` +
		`{"name":"/dev/sda1","state":"ONLINE","read":0,"write":0,"cksum":1.2,"msg":"","leaf":1},` +
		`{"name":"/dev/sdb1","state":"REMOVED","read":0,"write":0,"cksum":0,"msg":"was /dev/sdb1","leaf":1}]}]},` +
		`{"name":"spares","msg":"","children":[{"name":"/dev/sdc1","state":"AVAIL","msg":"","leaf":1}]}]}}`
	var asked string
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/nodes/pve-01/disks/zfs/store01" {
			return false
		}
		asked = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(upstream))
		return true
	}}
	path := nodeScope + "/:node_name/disks/zfs/:pool_name"
	app, _ := newPVEAppAs(t, pve, grantsOf("view:node"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewNodeHandler(q, backupRunEncKey, nil).GetZFSPool
		})
	status, body := sendAs(t, app, http.MethodGet, nodeRoute(path), "")
	if status != http.StatusOK || asked == "" {
		t.Fatalf("answered %d %s after asking %q", status, body, asked)
	}
	var got struct {
		State    string  `json:"state"`
		Action   *string `json:"action"`
		Children []struct {
			Name     string `json:"name"`
			Children []struct {
				Name     string `json:"name"`
				Children []struct {
					Cksum *float64 `json:"cksum"`
					State string   `json:"state"`
				} `json:"children"`
			} `json:"children"`
		} `json:"children"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("answer %s: %v", body, err)
	}
	disks := got.Children[0].Children[0].Children
	if got.State != "DEGRADED" || got.Action != nil || len(got.Children) != 2 || len(disks) != 2 ||
		disks[0].Cksum == nil || *disks[0].Cksum != 1.2 || disks[1].State != "REMOVED" {
		t.Fatalf("the tree came back as %s", body)
	}
}

// A hosts write sends the whole text and the digest to Proxmox's POST, answers a
// stale digest 409, files only line and byte counts, and an edit of a line naming
// a cluster node or a loopback address also needs manage:cluster.
func TestNodeHostsWrite(t *testing.T) {
	t.Parallel()
	const (
		digest = "da39a3ee5e6b4b0d3255bfef95601890afd80709"
		stored = "127.0.0.1 localhost\n192.0.2.11 pve-01.example.com pve-01\n192.0.2.50 nas01.example.com nas01\n"
	)
	for _, tc := range []struct {
		name, text, sentDigest string
		grants                 []string
		status                 int
		wantPosted             bool
	}{
		{"an unrelated line", stored + "192.0.2.51 nas02\n", digest, []string{"manage:node"}, http.StatusOK, true},
		{"a comment", stored + "# note\n", digest, []string{"manage:node"}, http.StatusOK, true},
		{"a member's address", strings.Replace(stored, "192.0.2.11", "192.0.2.66", 1), digest,
			[]string{"manage:node"}, http.StatusForbidden, false},
		{"a localhost name at a new address", stored + "192.0.2.66 localhost\n", digest,
			[]string{"manage:node"}, http.StatusForbidden, false},
		{"a node only Proxmox lists", stored + "192.0.2.67 pve-03.example.com pve-03\n", digest,
			[]string{"manage:node"}, http.StatusForbidden, false},
		{"a loopback line", strings.Replace(stored, "127.0.0.1", "127.0.0.2", 1), digest,
			[]string{"manage:node"}, http.StatusForbidden, false},
		{"a member's address with manage:cluster", strings.Replace(stored, "192.0.2.11", "192.0.2.66", 1), digest,
			[]string{"manage:node", "manage:cluster"}, http.StatusOK, true},
		{"a stale digest", stored + "192.0.2.51 nas02\n", "0000000000000000000000000000000000000000",
			[]string{"manage:node"}, http.StatusConflict, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var form url.Values
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/api2/json/nodes" {
					// pve-03 is listed by Proxmox and not yet stored by the collector.
					_, _ = w.Write([]byte(`{"data":[{"node":"pve-01"},{"node":"pve-02"},{"node":"pve-03"}]}`))
					return true
				}
				if r.URL.Path != "/api2/json/nodes/pve-01/hosts" {
					return false
				}
				if r.Method == http.MethodGet {
					body, _ := json.Marshal(map[string]any{"data": map[string]string{"data": stored, "digest": digest}})
					_, _ = w.Write(body)
					return true
				}
				_ = r.ParseForm()
				form = r.PostForm
				_, _ = w.Write([]byte(`{"data":null}`))
				return true
			}}
			path := nodeScope + "/:node_name/hosts"
			app, dbtx := newPVEAppAs(t, pve, grantsOf(tc.grants...), fiber.MethodPut, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).SetNodeHosts
				})
			dbtx.lists = map[string][]any{"ListNodesByCluster": {db.Node{Name: "pve-01"}, db.Node{Name: "pve-02"}}}
			body, _ := json.Marshal(map[string]string{"data": tc.text, "digest": tc.sentDigest})
			status, answer := sendAs(t, app, http.MethodPut, nodeRoute(path), string(body))
			if status != tc.status || (form != nil) != tc.wantPosted {
				t.Fatalf("answered %d %s (posted %v), want %d (posted %v)", status, answer, form != nil, tc.status, tc.wantPosted)
			}
			audits := dbtx.decodedAudits(t)
			if !tc.wantPosted {
				if len(audits) != 0 {
					t.Error("a refused write was audited")
				}
				return
			}
			if form.Get("data") != tc.text || form.Get("digest") != digest {
				t.Errorf("Proxmox got %v", form)
			}
			if len(audits) != 1 || audits[0].action != "hosts_updated" || strings.Contains(audits[0].raw, "pve-01.example.com") ||
				audits[0].details["bytes"] == nil {
				t.Fatalf("audit rows %+v, want one hosts_updated carrying counts only", audits)
			}
		})
	}
}

// The subscription writes answer the GET's withheld view, audit with no details,
// send the key, and a malformed key is a 400 before Proxmox is asked.
func TestNodeSubscriptionKeyIsWriteOnly(t *testing.T) {
	t.Parallel()
	const key = "pve2c-0123456789"
	var calls []string
	var put url.Values
	refuse := false
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/nodes/pve-01/subscription" {
			return false
		}
		calls = append(calls, r.Method)
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && refuse {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"data":null,"message":"shop unreachable\n"}`))
			return true
		}
		if r.Method == http.MethodPut {
			put = r.PostForm
			_, _ = w.Write([]byte(`{"data":null}`))
			return true
		}
		_, _ = w.Write([]byte(`{"data":{"status":"active","key":"` + key + `","serverid":"0123","signature":"AAAA","level":"c"}}`))
		return true
	}}
	path := nodeScope + "/:node_name/subscription"
	app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:node"), fiber.MethodPut, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewNodeHandler(q, backupRunEncKey, nil).SetNodeSubscriptionKey
		})
	status, bad := sendAs(t, app, http.MethodPut, nodeRoute(path), `{"key":"not-a-key"}`)
	if status != http.StatusBadRequest || len(calls) != 0 {
		t.Fatalf("a malformed key answered %d %s after %v, want 400 before any call", status, bad, calls)
	}
	// Proxmox's pattern is \s*key\s* and it trims: the padded key is accepted and sent bare.
	status, answer := sendAs(t, app, http.MethodPut, nodeRoute(path), `{"key":"  `+key+` \n"}`)
	if status != http.StatusOK || put.Get("key") != key {
		t.Fatalf("answered %d %s, Proxmox got %v", status, answer, put)
	}
	for _, leak := range []string{key, "0123", "AAAA"} {
		if strings.Contains(string(answer), leak) {
			t.Errorf("the answer carries %q: %s", leak, answer)
		}
	}
	audits := dbtx.decodedAudits(t)
	if len(audits) != 1 || audits[0].action != "subscription_key_set" || strings.Contains(audits[0].raw, key) ||
		audits[0].details["outcome"] != "ok" {
		t.Fatalf("audit rows %+v, want one subscription_key_set, outcome ok, without the key", audits)
	}
	// A refusal after the key was stored is audited as failed.
	refuse = true
	if status, _ = sendAs(t, app, http.MethodPut, nodeRoute(path), `{"key":"`+key+`"}`); status == http.StatusOK {
		t.Fatal("a refused set answered 200")
	}
	audits = dbtx.decodedAudits(t)
	if len(audits) != 2 || audits[1].details["outcome"] != "failed" || strings.Contains(audits[1].raw, key) {
		t.Fatalf("audit rows %+v, want the failed set audited with outcome failed", audits)
	}
}
