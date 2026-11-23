package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A guest's pool move is PVE 8.1's one PUT /pools; where that answers 501 (an
// older cluster, version not yet known) the two path-form calls take over.
func TestMovingAGuestBetweenPoolsSendsOneAtomicRequest(t *testing.T) {
	t.Parallel()
	cluster := uuid.MustParse(testClusterID)
	tests := []struct {
		name    string
		version string
		puts501 bool
		want    []string
	}{
		{"PVE 8.1", "8.1.4", false, []string{"PUT /pools"}},
		{"version unknown, older cluster", "", true, []string{"PUT /pools", "PUT /pools/pool01", "PUT /pools/pool02"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var sent []string
			var form string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, "/api2/json/pools") {
					return false
				}
				_ = r.ParseForm()
				mu.Lock()
				sent = append(sent, "PUT "+strings.TrimPrefix(r.URL.Path, "/api2/json"))
				if r.URL.Path == "/api2/json/pools" {
					form = r.PostForm.Encode()
				}
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				if tt.puts501 && r.URL.Path == "/api2/json/pools" {
					w.WriteHeader(http.StatusNotImplemented)
					_, _ = w.Write([]byte(`{"data":null,"message":"Method 'PUT /pools' not implemented"}`))
					return true
				}
				_, _ = w.Write([]byte(`{"data":null}`))
				return true
			}}
			path := clusterScope + "/vms/:vm_id/pool"
			app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:pool"), fiber.MethodPut, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMHandler(q, backupRunEncKey, nil).SetVMPool
				})
			dbtx.lookups = map[string]any{
				"GetVM":      db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, Vmid: 101, Pool: "pool01"},
				"GetCluster": db.Cluster{ID: cluster, PveVersion: tt.version},
			}
			dbtx.execs = []string{"UpdateVMPool"}
			req := httptest.NewRequest(http.MethodPut,
				strings.NewReplacer(":vm_id", testVMID).Replace(backupRoute(path)), strings.NewReader(`{"pool":"pool02"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			status, body := sendBody(t, app, req)
			mu.Lock()
			defer mu.Unlock()
			if status != http.StatusOK || !slices.Equal(sent, tt.want) {
				t.Errorf("answered %d %s after %v; want 200 after %v", status, body, sent, tt.want)
			}
			if want := "allow-move=1&poolid=pool02&vms=101"; form != want {
				t.Errorf("PUT /pools carried %q, want %q", form, want)
			}
		})
	}
}
