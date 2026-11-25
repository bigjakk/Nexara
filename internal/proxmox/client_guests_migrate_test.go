package proxmox

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// A VM's migrate sends each of its own options only when set, and a container's
// never: pve-container's migrate has none of them, so one would be a 400.
func TestMigrate_SendsTheVMOptionsOnlyWhenSet(t *testing.T) {
	t.Parallel()
	all := MigrateParams{Target: "pve-02", Online: true, WithLocalDisks: true, TargetStorage: "store02",
		WithConntrackState: true, SkipConfigCheck: true}
	for _, tt := range []struct {
		name, kind string
		params     MigrateParams
		want       string
	}{
		{"VM, none set", "qemu", MigrateParams{Target: "pve-02"}, "target=pve-02"},
		{"VM, all set", "qemu", all,
			"online=1&skip-config-check=1&target=pve-02&targetstorage=store02&with-conntrack-state=1&with-local-disks=1"},
		{"container, all set", "lxc", all, "restart=1&target=pve-02"},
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
