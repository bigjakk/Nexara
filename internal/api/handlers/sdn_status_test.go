package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The status view reads each online node's zones; a node that fails carries an
// error, never an empty list. The per-zone reads decode Proxmox's own shapes
// (Nodes/Zone.pm, Nodes/Vnet.pm): vmid a number, vlan_filtering a number.
func TestSDNStatusReads(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api2/json/nodes/pve-01/sdn/zones":
			_, _ = w.Write([]byte(`{"data":[{"zone":"zone01","status":"available"},{"zone":"zone02","status":"error"}]}`))
		case "/api2/json/nodes/pve-02/sdn/zones":
			w.WriteHeader(http.StatusInternalServerError)
		case "/api2/json/nodes/pve-01/sdn/zones/zone01/bridges":
			_, _ = w.Write([]byte(`{"data":[{"name":"vnet02","vlan_filtering":0,"ports":[]},{"name":"vnet01","vlan_filtering":1,"ports":[` +
				`{"name":"tap101i0","vmid":101,"index":"net0"},` +
				`{"name":"tap100i0","vmid":100,"index":"net0","primary_vlan":10,"vlans":["20","30-40"]},{"name":"eno1"}]}]}`))
		case "/api2/json/nodes/pve-01/sdn/zones/zone01/content":
			_, _ = w.Write([]byte(`{"data":[{"vnet":"vnet02"},{"vnet":"vnet01"}]}`))
		case "/api2/json/nodes/pve-01/sdn/zones/zone01/ip-vrf":
			_, _ = w.Write([]byte(`{"data":[{"ip":"192.0.2.0/24","metric":20,"protocol":"bgp","nexthops":["eth0"]}]}`))
		case "/api2/json/nodes/pve-01/sdn/vnets/vnet01/mac-vrf":
			_, _ = w.Write([]byte(`{"data":[{"ip":"192.0.2.5","mac":"02:00:00:00:00:01","nexthop":"192.0.2.9"}]}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	t.Cleanup(srv.Close)

	clusterID := uuid.New()
	encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cache := proxmox.NewClientCache(pathParamCacheQueries{cluster: db.Cluster{
		ID: clusterID, Name: "cluster01", ApiUrl: srv.URL, TokenID: "user@pam!test",
		TokenSecretEncrypted: encrypted, IsActive: true,
	}}, pathParamEncKey, nil, nil)
	node := func(name, status string) db.Node {
		return db.Node{ID: uuid.New(), ClusterID: clusterID, Name: name, Status: status}
	}
	handler := NewNetworkHandler(db.New(pathParamDBTX{
		node:  node("pve-01", "online"),
		extra: []db.Node{node("pve-02", "online"), node("pve-03", "offline")},
	}), pathParamEncKey, nil)
	app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
	app.Use(func(c fiber.Ctx) error {
		SetProxmoxCacheLocal(c, cache)
		return c.Next()
	})
	mirror := compiledMirror(t, apischema.Properties{
		"cluster_id": {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"zone":       {Type: apischema.String, Source: apischema.SourcePath, Optional: true},
		"vnet":       {Type: apischema.String, Source: apischema.SourcePath, Optional: true},
		"node_name":  {Type: apischema.String, Source: apischema.SourcePath, Optional: true},
	})
	base := "/clusters/:cluster_id/sdn"
	app.Get(base+"/status", withRequestParams(t, mirror, []string{"cluster_id"}, handler.SDNStatus))
	app.Get(base+"/zones/:zone/nodes/:node_name/content",
		withRequestParams(t, mirror, []string{"cluster_id", "zone", "node_name"}, handler.SDNZoneContent))
	app.Get(base+"/zones/:zone/nodes/:node_name/bridges",
		withRequestParams(t, mirror, []string{"cluster_id", "zone", "node_name"}, handler.SDNZoneBridges))
	app.Get(base+"/zones/:zone/nodes/:node_name/ip-vrf",
		withRequestParams(t, mirror, []string{"cluster_id", "zone", "node_name"}, handler.SDNZoneIPVRF))
	app.Get(base+"/vnets/:vnet/nodes/:node_name/mac-vrf",
		withRequestParams(t, mirror, []string{"cluster_id", "vnet", "node_name"}, handler.SDNVNetMACVRF))

	get := func(path string) string {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/clusters/"+clusterID.String()+"/sdn"+path, nil))
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		var raw json.RawMessage
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&raw) != nil {
			t.Fatalf("%s: status = %d, want 200 with a JSON body", path, resp.StatusCode)
		}
		return string(raw)
	}

	var status struct {
		Nodes []sdnStatusNode `json:"nodes"`
	}
	if err := json.Unmarshal([]byte(get("/status")), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.Nodes) != 3 {
		t.Fatalf("nodes = %+v, want all three, the offline one marked", status.Nodes)
	}
	if n := status.Nodes[0]; n.Node != "pve-01" || len(n.Zones) != 2 || n.Zones[1].Status != "error" || n.Error != "" {
		t.Errorf("pve-01 = %+v, want its two zones", n)
	}
	if n := status.Nodes[1]; n.Node != "pve-02" || n.Error == "" || n.Zones == nil || len(n.Zones) != 0 {
		t.Errorf("pve-02 = %+v, want an error and an empty list", n)
	}

	if n := status.Nodes[2]; n.Node != "pve-03" || !n.Offline || n.Error != "" {
		t.Errorf("pve-03 = %+v, want offline and not asked", n)
	}

	for _, tc := range []struct{ path, want string }{
		{"/zones/zone01/nodes/pve-01/content", `"vnet":"vnet01"},{"vnet":"vnet02"`},
		{"/zones/zone01/nodes/pve-01/bridges", `"name":"eno1"},{"name":"tap100i0","vmid":100,"index":"net0","primary_vlan":10,"vlans":["20","30-40"]},{"name":"tap101i0"`},
		{"/zones/zone01/nodes/pve-01/ip-vrf", `"ip":"192.0.2.0/24","metric":20,"protocol":"bgp","nexthops":["eth0"]`},
		{"/vnets/vnet01/nodes/pve-01/mac-vrf", `"ip":"192.0.2.5","mac":"02:00:00:00:00:01","nexthop":"192.0.2.9"`},
	} {
		if got := get(tc.path); !strings.Contains(got, tc.want) {
			t.Errorf("%s = %s, want it to contain %s", tc.path, got, tc.want)
		}
	}
}
