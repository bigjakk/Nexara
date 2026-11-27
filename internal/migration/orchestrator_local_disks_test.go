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
