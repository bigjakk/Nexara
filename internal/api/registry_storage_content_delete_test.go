package api

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// DeleteContent is the one hand-placed storage route, so it is mounted as the
// router does. A disk of an existing guest on a shared store is refused 409
// before anything reaches Proxmox; with no such guest the same DELETE is sent.
func TestDeletingStorageContentAsksWhetherAGuestOwnsTheDisk(t *testing.T) {
	t.Parallel()
	cluster := uuid.MustParse(testClusterID)
	tests := []struct {
		name    string
		guest   any
		status  int
		deletes int
	}{
		{"guest exists", db.Vm{ClusterID: cluster, Vmid: 101, Name: "linux01"}, http.StatusConflict, 0},
		{"no such guest", pgx.ErrNoRows, http.StatusOK, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			deletes := 0
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodDelete {
					return false
				}
				mu.Lock()
				deletes++
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:imgdel:store01:user@pam!test:"}`))
				return true
			}}
			dbtx, auth := newPVEStack(t, pve, grantsOf("delete:storage"))
			storeID := uuid.New()
			dbtx.lookups = map[string]any{
				"GetStoragePool":        db.StoragePool{ID: storeID, ClusterID: cluster, NodeID: uuid.New(), Storage: "store01", Shared: true},
				"GetNode":               db.Node{Name: "pve-01"},
				"GetVMByClusterAndVmid": tt.guest,
				"GetCluster":            db.Cluster{ID: cluster},
			}
			app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
			app.Use(auth)
			app.Delete("/clusters/:cluster_id/storage/:storage_id/content/*",
				handlers.NewStorageHandler(db.New(dbtx), backupRunEncKey, nil).DeleteContent)
			req := httptest.NewRequest(http.MethodDelete,
				"/clusters/"+testClusterID+"/storage/"+storeID.String()+"/content/store01:vm-101-disk-0", nil)
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			mu.Lock()
			defer mu.Unlock()
			if status != tt.status || deletes != tt.deletes {
				t.Errorf("answered %d %s after %d Proxmox deletes; want %d and %d", status, body, deletes, tt.status, tt.deletes)
			}
		})
	}
}
