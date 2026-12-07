package migration

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A job for a running VM with local disks sends what Proxmox's Migrate window
// does: with-local-disks, and a live-mode job's target storage, which a
// container's live-mode job sends as target-storage. A both-mode job moves its
// disks afterwards; a stopped VM, or preconditions that cannot be read, keep the
// request as it was.
func TestExecuteIntraCluster_MovesARunningVMsLocalDisks(t *testing.T) {
	t.Parallel()
	const (
		disk    = `"local_disks":[{"volid":"store01:vm-101-disk-0","cdrom":0,"is_unused":0}]`
		running = `{"data":{"running":1,` + disk + `}}`
	)
	for _, tt := range []struct {
		name, vmType, mode, pre string
		preStatus               int
		want                    string
	}{
		{"live", VMTypeQEMU, ModeLive, running, http.StatusOK,
			"online=1&target=pve-02&targetstorage=store02&with-local-disks=1"},
		{"both", VMTypeQEMU, ModeBoth, running, http.StatusOK, "online=1&target=pve-02&with-local-disks=1"},
		{"stopped", VMTypeQEMU, ModeLive, `{"data":{"running":0,` + disk + `}}`, http.StatusOK, "online=1&target=pve-02"},
		{"preconditions not read", VMTypeQEMU, ModeLive, `{"data":null}`, http.StatusInternalServerError,
			"online=1&target=pve-02"},
		{"container, live", VMTypeLXC, ModeLive, "", 0, "restart=1&target=pve-02&target-storage=store02"},
		{"container, both", VMTypeLXC, ModeBoth, "", 0, "restart=1&target=pve-02"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var form string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api2/json/nodes/pve-01/"+tt.vmType+"/101/migrate" {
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
				VmType: tt.vmType, Online: true, MigrationMode: tt.mode, TargetStorage: "store02"}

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
