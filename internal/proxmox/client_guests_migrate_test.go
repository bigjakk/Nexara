package proxmox

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"testing"
)

// A migrate sends each option only when set, and only those its kind's migrate
// takes: a VM's with-local-disks and with-conntrack-state, a container's timeout,
// either's own spelling of the target storage. bwlimit 0 is sent: it lifts the
// limits. One the other kind lacks would be a 400 (LXC.pm $migrate_json_properties).
func TestMigrate_SendsTheVMOptionsOnlyWhenSet(t *testing.T) {
	t.Parallel()
	noLimit, minute := 0, 60
	all := MigrateParams{Target: "pve-02", Online: true, WithLocalDisks: true, TargetStorage: "store02",
		WithConntrackState: true, SkipConfigCheck: true, BWLimit: &noLimit, Timeout: &minute}
	for _, tt := range []struct {
		name, kind string
		params     MigrateParams
		want       string
	}{
		{"VM, none set", "qemu", MigrateParams{Target: "pve-02"}, "target=pve-02"},
		{"VM, all set", "qemu", all, "bwlimit=0&online=1&skip-config-check=1&target=pve-02&targetstorage=store02" +
			"&with-conntrack-state=1&with-local-disks=1"},
		{"container, none set", "lxc", MigrateParams{Target: "pve-02"}, "target=pve-02"},
		{"container, all set", "lxc", all,
			"bwlimit=0&restart=1&skip-config-check=1&target=pve-02&target-storage=store02&timeout=60"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var form string
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve-01/" + tt.kind + "/101/migrate": func(w http.ResponseWriter, r *http.Request) {
					_ = r.ParseForm()
					mu.Lock()
					form = r.PostForm.Encode()
					mu.Unlock()
					jsonResponse(w, "UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:101:user@pam:")
				},
			})
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			var err error
			if tt.kind == "lxc" {
				_, err = c.MigrateCT(context.Background(), "pve-01", 101, tt.params)
			} else {
				_, err = c.MigrateVM(context.Background(), "pve-01", 101, tt.params)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil || form != tt.want {
				t.Errorf("sent %q (err %v), want %q", form, err, tt.want)
			}
		})
	}
}

// GET …/migrate as qemu-server answers it: 0/1 numbers, each local volume with
// foreach_volid's attributes. A CD/DVD drive (a cloud-init one too) needs no
// with-local-disks, and a stopped VM's disks move offline.
func TestMigratePreconditions_LiveLocalDisks(t *testing.T) {
	t.Parallel()
	const (
		head = `{"allowed_nodes":["pve-02"],"not_allowed_nodes":{},"local_resources":[],"mapped-resources":[],` +
			`"mapped-resource-info":{},"has-dbus-vmstate":1,`
		disk = `{"volid":"store01:vm-101-disk-0","cdrom":0,"is_unused":0,"is_attached":1,"size":34359738368,` +
			`"drivename":"scsi0","shared":0,"replicate":1,"is_cloudinit":0,"is_vmstate":0,"is_tpmstate":0}`
		cloudinit = `{"volid":"store01:vm-101-cloudinit","cdrom":1,"is_cloudinit":1,"is_unused":0,"is_attached":1,` +
			`"drivename":"ide2","shared":0,"replicate":1,"is_vmstate":0,"is_tpmstate":0}`
		unused = `{"volid":"store01:vm-101-disk-1","cdrom":0,"is_unused":1,"is_attached":0,` +
			`"referenced_in_snapshot":{"snap01":1},"shared":0,"replicate":1,"is_cloudinit":0}`
	)
	for _, tt := range []struct {
		name, body string
		want       bool
	}{
		{"running, local disk", head + `"running":1,"local_disks":[` + disk + `,` + cloudinit + `]}`, true},
		{"stopped, local disk", head + `"running":0,"local_disks":[` + disk + `]}`, false},
		{"running, cloud-init drive only", head + `"running":1,"local_disks":[` + cloudinit + `]}`, false},
		{"running, unused local disk", head + `"running":1,"local_disks":[` + unused + `]}`, true},
		{"running, shared storage only", head + `"running":1,"local_disks":[]}`, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve-01/qemu/101/migrate": func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(`{"data":` + tt.body + `}`))
				},
			})
			defer srv.Close()
			pre, err := newTestClient(t, srv.URL).GetVMMigratePreconditions(context.Background(), "pve-01", 101)
			if err != nil || pre.LiveLocalDisks() != tt.want {
				t.Errorf("LiveLocalDisks = %v (err %v), want %v", pre.LiveLocalDisks(), err, tt.want)
			}
		})
	}
}

// Refused nodes decode as Proxmox sends them, keyed by node: a VM's under
// not_allowed_nodes, which lists every other node and an allowed one as {}, a
// container's under not-allowed-nodes. 9.2's schema put the reasons at the top
// level, which names no node and is skipped; a node whose reasons do not read is
// still refused.
func TestMigratePreconditions_NotAllowedNodes(t *testing.T) {
	t.Parallel()
	const identity = `"guest-identity-unsupported":{"version":"9.2.32","required-version":"9.2.33"}`
	for _, tt := range []struct {
		name, kind, body string
		want             MigrateRefusals
	}{
		{"VM on 9.3", "qemu", `{"running":1,"local_disks":[],"allowed_nodes":["pve-03"],"not_allowed_nodes":{` +
			`"pve-02":{` + identity + `,"unavailable_storages":["store01"],"unavailable-resources":["hostpci0"],` +
			`"blocking-ha-resources":[{"sid":"vm:102","cause":"resource-affinity"}]},"pve-03":{}}}`,
			MigrateRefusals{"pve-02": {
				UnavailableStorages:      []string{"store01"},
				UnavailableResources:     []string{"hostpci0"},
				BlockingHAResources:      []MigrateBlockingHA{{SID: "vm:102", Cause: "resource-affinity"}},
				GuestIdentityUnsupported: &MigrateIdentityRefusal{Version: "9.2.32", RequiredVersion: "9.2.33"},
			}}},
		{"9.2 schema shape", "qemu", `{"running":0,"not_allowed_nodes":{"unavailable_storages":["store01"],` +
			`"pve-02":{},"pve-03":{"unavailable_storages":["store01"]}}}`,
			MigrateRefusals{"pve-03": {UnavailableStorages: []string{"store01"}}}},
		{"unreadable reason", "qemu", `{"running":1,"not_allowed_nodes":{"pve-02":{"unavailable_storages":"store01"}}}`,
			MigrateRefusals{"pve-02": {}}},
		{"container", "lxc", `{"running":1,"allowed-nodes":["pve-03"],"not-allowed-nodes":{"pve-02":{` + identity + `}}}`,
			MigrateRefusals{"pve-02": {GuestIdentityUnsupported: &MigrateIdentityRefusal{Version: "9.2.32", RequiredVersion: "9.2.33"}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve-01/" + tt.kind + "/101/migrate": func(w http.ResponseWriter, _ *http.Request) {
					_, _ = w.Write([]byte(`{"data":` + tt.body + `}`))
				},
			})
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			get := c.GetVMMigratePreconditions
			if tt.kind == "lxc" {
				get = c.GetCTMigratePreconditions
			}
			pre, err := get(context.Background(), "pve-01", 101)
			if err != nil || !reflect.DeepEqual(pre.NotAllowedNodes, tt.want) ||
				pre.AllowedNodes.Known != (tt.kind == "qemu" && tt.name == "VM on 9.3") {
				t.Errorf("NotAllowedNodes = %+v (err %v), want %+v", pre, err, tt.want)
			}
		})
	}
}

// allow-new-uid is sent with a remote migration only when asked for, for a VM
// and a container alike.
func TestRemoteMigrate_SendsAllowNewUIDOnlyWhenSet(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, kind string
		allow      bool
	}{
		{"VM, not asked", "qemu", false},
		{"VM, asked", "qemu", true},
		{"container, asked", "lxc", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sent string
			srv := newTestServer(t, map[string]http.HandlerFunc{
				"/api2/json/nodes/pve-01/" + tt.kind + "/101/remote_migrate": func(w http.ResponseWriter, r *http.Request) {
					_ = r.ParseForm()
					mu.Lock()
					sent = r.PostForm.Get("allow-new-uid")
					mu.Unlock()
					jsonResponse(w, "UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:101:user@pam:")
				},
			})
			defer srv.Close()
			c := newTestClient(t, srv.URL)
			endpoint := TargetEndpoint{Host: "192.0.2.10", APIToken: "nexara@pve!api=secret"}
			var err error
			if tt.kind == "lxc" {
				_, err = c.RemoteMigrateCT(context.Background(), "pve-01", 101,
					RemoteMigrateCTParams{TargetEndpoint: endpoint, TargetBridge: "vmbr0", AllowNewUID: tt.allow})
			} else {
				_, err = c.RemoteMigrateVM(context.Background(), "pve-01", 101,
					RemoteMigrateVMParams{TargetEndpoint: endpoint, TargetBridge: "vmbr0", AllowNewUID: tt.allow})
			}
			want := map[bool]string{true: "1", false: ""}[tt.allow]
			mu.Lock()
			defer mu.Unlock()
			if err != nil || sent != want {
				t.Errorf("allow-new-uid = %q (err %v), want %q", sent, err, want)
			}
		})
	}
}

// A container's remote migration takes timeout, and the target's migration
// capabilities read as qemu-server answers them: a 0/1 number.
func TestRemoteMigrateCT_TimeoutAndMigrationCaps(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var sent string
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api2/json/nodes/pve-01/lxc/101/remote_migrate": func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			mu.Lock()
			sent = r.PostForm.Get("timeout")
			mu.Unlock()
			jsonResponse(w, "UPID:pve-01:00001234:0001ABCD:65000000:vzmigrate:101:user@pam:")
		},
		"/api2/json/nodes/pve-01/capabilities/qemu/migration": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"has-dbus-vmstate":1}}`))
		},
	})
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	timeout := 60
	if _, err := c.RemoteMigrateCT(context.Background(), "pve-01", 101, RemoteMigrateCTParams{
		TargetEndpoint: TargetEndpoint{Host: "192.0.2.10", APIToken: "nexara@pve!api=secret"}, TargetBridge: "vmbr0", Timeout: &timeout,
	}); err != nil {
		t.Fatal(err)
	}
	caps, err := c.GetQemuMigrationCaps(context.Background(), "pve-01")
	mu.Lock()
	defer mu.Unlock()
	if sent != "60" || err != nil || !bool(caps.HasDBusVMState) {
		t.Errorf("timeout %q, caps %+v (err %v), want 60 and dbus", sent, caps, err)
	}
}
