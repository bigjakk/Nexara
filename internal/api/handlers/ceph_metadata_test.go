package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Proxmox's shapes (Cluster/Ceph.pm metadata; Ceph's status): daemons keyed
// name@host, integer version parts, and the status's mgrmap and fsmap.
const cephMetadataFixture = `{
 "node":{"pve-02":{"version":{"str":"19.2.3","parts":[19,2,3]},"buildcommit":"abc"},
         "pve-01":{"version":{"str":"19.2.2","parts":["19","2","2"]},"buildcommit":"def"}},
 "mon":{"b@pve-02":{"hostname":"pve-02","addrs":"[v2:192.0.2.12:3300]","ceph_version_short":"19.2.3","service":1},
        "a@pve-01":{"hostname":"pve-01","addrs":"[v2:192.0.2.11:3300]","ceph_version_short":"19.2.2","service":1}},
 "mgr":{"x@pve-01":{"hostname":"pve-01","addr":"192.0.2.11","ceph_version":"ceph version 19.2.2 (aa)"}},
 "mds":{},
 "osd":[{"id":1,"hostname":"pve-02.example.com","ceph_version_short":"19.2.3","osd_objectstore":"bluestore"},
        {"id":0,"hostname":"pve-01","ceph_version_short":"19.2.2","osd_objectstore":"bluestore"}]}`

const cephMapsStatusFixture = `{"health":{"status":"HEALTH_OK"},"monmap":{"num_mons":2},
 "osdmap":{"num_osds":2,"num_up_osds":2,"num_in_osds":2},"pgmap":{"num_pgs":1},
 "quorum_names":["a","b"],
 "mgrmap":{"active_name":"x","standbys":[{"name":"y","gid":5}],"available":true},
 "fsmap":{"by_rank":[{"name":"m1","rank":0,"status":"up:active","filesystem_id":1}],"epoch":3}}`

func TestCephMetadataAndStatusMapsAreRelayed(t *testing.T) {
	t.Parallel()
	srv := httptest.NewUnstartedServer(nil)
	capture := cephMember(t, srv, map[string]string{
		"/api2/json/cluster/ceph/metadata": cephMetadataFixture,
		"/api2/json/cluster/ceph/status":   cephMapsStatusFixture,
	})
	srv.Start()
	app, clusterID := cephReadApp(t, srv.URL, []db.Node{{Name: "pve-01", Status: "online"}}, nil)
	base := "/api/v1/clusters/" + clusterID.String() + "/ceph"

	status, body := cephCall(t, app, http.MethodGet, base+"/metadata?scope=versions")
	if status != http.StatusOK {
		t.Fatalf("GET /metadata = %d %s", status, body)
	}
	var md struct {
		Mon []struct {
			Name, Host, Addr string
			CephVersionShort string `json:"ceph_version_short"`
		}
		Mgr []struct{ Addr string }
		MDS []struct{}
		OSD []struct {
			ID   int
			Host string
		}
		Nodes []struct {
			Name  string
			Parts []string
		}
	}
	if err := json.Unmarshal([]byte(body), &md); err != nil {
		t.Fatal(err)
	}
	if len(md.Mon) != 2 || md.Mon[0].Name != "a" || md.Mon[0].Host != "pve-01" || md.Mon[0].Addr != "[v2:192.0.2.11:3300]" ||
		md.Mon[0].CephVersionShort != "19.2.2" || md.Mgr[0].Addr != "192.0.2.11" || len(md.MDS) != 0 ||
		md.OSD[0].ID != 0 || md.OSD[1].Host != "pve-02" || md.Nodes[0].Name != "pve-01" ||
		!reflect.DeepEqual(md.Nodes[0].Parts, []string{"19", "2", "2"}) ||
		!reflect.DeepEqual(md.Nodes[1].Parts, []string{"19", "2", "3"}) {
		t.Errorf("metadata not decoded as Proxmox sends it: %s", body)
	}
	if forms := capture.sentForms(); len(forms) != 1 || forms[0].Get("scope") != "versions" {
		t.Errorf("scope not sent on: %v", forms)
	}

	status, body = cephCall(t, app, http.MethodGet, base+"/status")
	var st struct {
		QuorumNames []string `json:"quorum_names"`
		MgrMap      struct {
			ActiveName string   `json:"active_name"`
			Standbys   []string `json:"standbys"`
		} `json:"mgrmap"`
		FSMap struct {
			ByRank []struct {
				Name   string
				Rank   int
				Status string
			} `json:"by_rank"`
		} `json:"fsmap"`
	}
	if err := json.Unmarshal([]byte(body), &st); status != http.StatusOK || err != nil {
		t.Fatalf("GET /status = %d %s (%v)", status, body, err)
	}
	if !reflect.DeepEqual(st.QuorumNames, []string{"a", "b"}) || st.MgrMap.ActiveName != "x" ||
		!reflect.DeepEqual(st.MgrMap.Standbys, []string{"y"}) || len(st.FSMap.ByRank) != 1 ||
		st.FSMap.ByRank[0].Status != "up:active" {
		t.Errorf("status maps not relayed: %s", body)
	}
}
