package migration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A job for a running VM with local disks sends what Proxmox's Migrate window
// does: with-local-disks, and a live-mode job's target storage, which a
// container's live-mode job sends as target-storage. A both-mode job maps a
// source storage only where the moves after the migration cannot take its
// disks: the target node lacks it, or the container runs. A stopped VM, or
// preconditions that cannot be read, keep the request as it was.
func TestExecuteIntraCluster_MovesARunningVMsLocalDisks(t *testing.T) {
	t.Parallel()
	const (
		disk    = `"local_disks":[{"volid":"store01:vm-101-disk-0","cdrom":0,"is_unused":0}]`
		running = `{"data":{"running":1,` + disk + `}}`
		mapped  = "store01%3Astore02"
	)
	for _, tt := range []struct {
		name, vmType, mode, pre string
		preStatus               int
		format, perDisk, ct     string // ct: the container's status
		target                  string // how the target node lists the guest's storages
		want                    string
	}{
		{"live", VMTypeQEMU, ModeLive, running, http.StatusOK, "", "", "", "lacks",
			"online=1&target=pve-02&targetstorage=store02&with-local-disks=1"},
		{"both, onto a node that may not use the storage", VMTypeQEMU, ModeBoth, running, http.StatusOK, "", "", "", "lacks",
			"online=1&target=pve-02&targetstorage=" + mapped + "&with-local-disks=1"},
		{"both, onto a node without the storage", VMTypeQEMU, ModeBoth, running, http.StatusOK, "", "", "", "inactive",
			"online=1&target=pve-02&targetstorage=" + mapped + "&with-local-disks=1"},
		{"both, onto a node with the storage", VMTypeQEMU, ModeBoth, running, http.StatusOK, "", "", "", "has",
			"online=1&target=pve-02&with-local-disks=1"},
		{"both, converting the disks", VMTypeQEMU, ModeBoth, running, http.StatusOK, "qcow2", "", "", "lacks",
			"online=1&target=pve-02&with-local-disks=1"},
		{"both, in the disks' own format", VMTypeQEMU, ModeBoth, running, http.StatusOK, "raw", "", "", "lacks",
			"online=1&target=pve-02&targetstorage=" + mapped + "&with-local-disks=1"},
		{"stopped", VMTypeQEMU, ModeLive, `{"data":{"running":0,` + disk + `}}`, http.StatusOK, "", "", "", "lacks",
			"online=1&target=pve-02"},
		{"preconditions not read", VMTypeQEMU, ModeLive, `{"data":null}`, http.StatusInternalServerError, "", "", "", "lacks",
			"online=1&target=pve-02"},
		{"container, live", VMTypeLXC, ModeLive, "", 0, "", "", "running", "lacks",
			"restart=1&target=pve-02&target-storage=store02"},
		{"container, both, running", VMTypeLXC, ModeBoth, "", 0, "", "", "running", "has",
			"restart=1&target=pve-02&target-storage=" + mapped + "%2Cstore03%3Astore02"},
		{"container, both, stopped", VMTypeLXC, ModeBoth, "", 0, "", "", "stopped", "has",
			"restart=1&target=pve-02"},
		{"container, both, per disk", VMTypeLXC, ModeBoth, "", 0, "", `{"rootfs":"store02"}`, "running", "has",
			"restart=1&target=pve-02&target-storage=" + mapped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			guest := "/api2/json/nodes/pve-01/" + tt.vmType + "/101"
			// The node lists every storage of the cluster, as Proxmox does.
			flags := map[string]string{"lacks": `"enabled":0,"active":0`, "inactive": `"enabled":1,"active":0`,
				"has": `"enabled":1,"active":1`}[tt.target]
			targetPools := `{"data":[{"storage":"store01",` + flags + `},{"storage":"store02","enabled":1,"active":1},` +
				`{"storage":"store03",` + flags + `}]}`
			reads := map[string]string{
				guest + "/config": `{"data":{"scsi0":"store01:vm-101-disk-0,size=8G",` +
					`"rootfs":"store01:subvol-101-disk-0,size=8G","mp0":"store03:subvol-101-disk-1,size=8G"}}`,
				guest + "/status/current":         `{"data":{"status":"` + tt.ct + `"}}`,
				"/api2/json/nodes/pve-02/storage": targetPools,
			}
			var mu sync.Mutex
			var form string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if body, ok := reads[r.URL.Path]; ok {
					_, _ = w.Write([]byte(body))
					return
				}
				if r.URL.Path != guest+"/migrate" {
					http.NotFound(w, r)
					return
				}
				if r.Method == http.MethodGet {
					w.WriteHeader(tt.preStatus)
					_, _ = w.Write([]byte(tt.pre))
					return
				}
				_ = r.ParseForm()
				mu.Lock()
				form = r.PostForm.Encode()
				mu.Unlock()
				_, _ = w.Write([]byte(`{"data":"UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:101:user@pam:"}`))
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			o := NewOrchestrator(nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
			job := db.MigrationJob{ID: uuid.New(), SourceNode: "pve-01", TargetNode: "pve-02", Vmid: 101,
				VmType: tt.vmType, Online: true, MigrationMode: tt.mode, TargetStorage: "store02",
				DiskFormat: tt.format, StorageMap: []byte(tt.perDisk)}

			if _, err := o.executeIntraCluster(context.Background(), client, job); err != nil {
				t.Fatalf("executeIntraCluster: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if form != tt.want {
				t.Errorf("sent %q, want %q", form, tt.want)
			}
		})
	}
}

// A disk's format as qemu-server reads it: format= first, then the file's
// extension; a block volume, which has none, is raw.
func TestDriveFormat(t *testing.T) {
	t.Parallel()
	for drive, want := range map[string]string{
		"store01:vm-101-disk-0,size=8G":              "raw",
		"store01:101/vm-101-disk-0.qcow2,size=8G":    "qcow2",
		"store01:101/vm-101-disk-0.qcow2,format=raw": "raw",
		"store.01:vm-101-disk-0,size=8G":             "raw",
	} {
		if got := driveFormat(drive); got != want {
			t.Errorf("driveFormat(%q) = %q, want %q", drive, got, want)
		}
	}
}

// Per-disk targets become Proxmox's storage map: a storage whose disks all go
// to one other storage maps to it; one whose disks part ways, or stay, keeps its name.
func TestCarriedStorages(t *testing.T) {
	t.Parallel()
	disks := []movableDisk{{Key: "rootfs", Storage: "store01"}, {Key: "mp0", Storage: "store01"},
		{Key: "mp1", Storage: "store03"}}
	for _, tt := range []struct {
		name    string
		perDisk map[string]string
		want    map[string]string
	}{
		{"every disk of a storage to one target", map[string]string{"rootfs": "store02", "mp0": "store02"},
			map[string]string{"store01": "store02"}},
		{"a storage's disks part ways", map[string]string{"rootfs": "store02", "mp1": "store04"},
			map[string]string{"store03": "store04"}},
		{"nothing moves", map[string]string{"mp0": ""}, map[string]string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := carriedStorages(disks, tt.perDisk); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("carriedStorages = %v, want %v", got, tt.want)
			}
		})
	}
}

// A job's options reach Proxmox only where its nodes have them: skip-config-check
// on both nodes' floor, conntrack when the source's preconditions and the
// target's capabilities both report it, and a container's timeout in restart mode.
func TestExecuteIntraCluster_JobOptions(t *testing.T) {
	t.Parallel()
	const (
		pre     = `{"data":{"running":1,"has-dbus-vmstate":1,"local_disks":[]}}`
		preNone = `{"data":{"running":1,"has-dbus-vmstate":0,"local_disks":[]}}`
		capsOK  = `{"data":{"has-dbus-vmstate":1}}`
	)
	newNodes, oldNode := "9.2.33", "9.1.0"
	for _, tt := range []struct {
		name, vmType, pre, caps, srcVer, tgtVer string
		job                                     db.MigrationJob
		want                                    string
	}{
		{"VM, all supported", VMTypeQEMU, pre, capsOK, newNodes, newNodes,
			db.MigrationJob{Online: true, SkipConfigCheck: true, WithConntrackState: true},
			"online=1&skip-config-check=1&target=pve-02&with-conntrack-state=1"},
		{"VM, target lacks the endpoint", VMTypeQEMU, pre, "", newNodes, newNodes,
			db.MigrationJob{Online: true, WithConntrackState: true}, "online=1&target=pve-02"},
		{"VM, target reports no dbus", VMTypeQEMU, pre, `{"data":{"has-dbus-vmstate":0}}`, newNodes, newNodes,
			db.MigrationJob{Online: true, WithConntrackState: true}, "online=1&target=pve-02"},
		{"VM, source lacks dbus", VMTypeQEMU, preNone, capsOK, newNodes, newNodes,
			db.MigrationJob{Online: true, WithConntrackState: true}, "online=1&target=pve-02"},
		{"VM, old target", VMTypeQEMU, pre, capsOK, newNodes, oldNode,
			db.MigrationJob{Online: true, SkipConfigCheck: true, WithConntrackState: true},
			"online=1&skip-config-check=1&target=pve-02&with-conntrack-state=1"},
		{"VM, old source", VMTypeQEMU, pre, capsOK, oldNode, newNodes,
			db.MigrationJob{Online: true, SkipConfigCheck: true},
			"online=1&target=pve-02"},
		{"container, restart timeout", VMTypeLXC, "", "", newNodes, newNodes,
			db.MigrationJob{Online: true, RestartTimeout: 60, SkipConfigCheck: true},
			"restart=1&skip-config-check=1&target=pve-02&timeout=60"},
		{"container, timeout without restart", VMTypeLXC, "", "", newNodes, newNodes,
			db.MigrationJob{RestartTimeout: 60}, "target=pve-02"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var form string
			base := "/api2/json/nodes/pve-01/" + tt.vmType + "/101/migrate"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == base && r.Method == http.MethodGet:
					_, _ = w.Write([]byte(tt.pre))
				case r.URL.Path == base:
					_ = r.ParseForm()
					mu.Lock()
					form = r.PostForm.Encode()
					mu.Unlock()
					_, _ = w.Write([]byte(`{"data":"UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:101:user@pam:"}`))
				case r.URL.Path == "/api2/json/nodes/pve-02/capabilities/qemu/migration" && tt.caps != "":
					_, _ = w.Write([]byte(tt.caps))
				default:
					http.Error(w, "not implemented", http.StatusNotImplemented)
				}
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
			if err != nil {
				t.Fatal(err)
			}
			cluster := uuid.New()
			d := &jobDB{t: t, nodes: map[uuid.UUID][]db.Node{cluster: {
				{Name: "pve-01", PveVersion: tt.srcVer}, {Name: "pve-02", PveVersion: tt.tgtVer}}}}
			o := NewOrchestrator(db.New(d), "", slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
			job := tt.job
			job.ID, job.SourceClusterID, job.SourceNode, job.TargetNode = uuid.New(), cluster, "pve-01", "pve-02"
			job.Vmid, job.VmType, job.MigrationMode = 101, tt.vmType, ModeBoth

			if _, err := o.executeIntraCluster(context.Background(), client, job); err != nil {
				t.Fatalf("executeIntraCluster: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if form != tt.want {
				t.Errorf("sent %q, want %q", form, tt.want)
			}
		})
	}
}
