package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The one power core the admin VM and container routes and the portal share: the
// Proxmox route it posts to, and the task and audit row it records.
func TestPerformGuestPower(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		container bool
		action    string
		power     proxmox.VMPowerParams
		via       string
		wantPath  string
		wantType  string
		wantVia   any
	}{
		{"vm start", false, "start", proxmox.VMPowerParams{}, "", "/nodes/pve-01/qemu/100/status/start", "vm", nil},
		{"vm hibernate posts suspend", false, "hibernate", proxmox.VMPowerParams{ToDisk: true}, "", "/nodes/pve-01/qemu/100/status/suspend", "vm", nil},
		{"container shutdown", true, "shutdown", proxmox.VMPowerParams{}, "", "/nodes/pve-01/lxc/100/status/shutdown", "container", nil},
		{"portal start", false, "start", proxmox.VMPowerParams{}, "portal", "/nodes/pve-01/qemu/100/status/start", "vm", "portal"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var posted string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost { // the status watcher's read: it ends on this error
					http.Error(w, "no", http.StatusInternalServerError)
					return
				}
				mu.Lock()
				posted = r.URL.Path
				mu.Unlock()
				_, _ = w.Write([]byte(`{"data":"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:qmstart:100:root@pam:"}`))
			}))
			t.Cleanup(srv.Close)
			client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "user@pam!test", TokenSecret: "secret"})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			capture := &captureDBTX{}
			app := fiber.New()
			app.Post("/", func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				upid, err := performGuestPower(c, db.New(capture), nil, guestPowerCall{
					Client: client, Guest: db.Vm{ID: uuid.New(), Vmid: 100, Name: "linux01"}, Node: db.Node{Name: "pve-01"},
					Cluster: db.Cluster{ID: uuid.New()}, Container: tc.container, Action: tc.action, Power: tc.power, Via: tc.via,
				})
				if err != nil || upid == "" {
					t.Errorf("upid %q, err %v", upid, err)
				}
				return nil
			})
			if _, err := app.Test(httptest.NewRequest(http.MethodPost, "/", nil)); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if posted != "/api2/json"+tc.wantPath {
				t.Errorf("posted to %q, want %q", posted, tc.wantPath)
			}
			audits := capture.auditInserts(t)
			if len(audits) != 1 || audits[0].ResourceType != tc.wantType || audits[0].Action != tc.action {
				t.Fatalf("audit rows = %+v, want one %s %s", audits, tc.wantType, tc.action)
			}
			var details map[string]any
			if err := json.Unmarshal(audits[0].Details, &details); err != nil {
				t.Fatal(err)
			}
			if details["via"] != tc.wantVia || details["vmid"] != float64(100) || details["node"] != "pve-01" {
				t.Errorf("audit details = %v, want via %v, vmid 100, node pve-01", details, tc.wantVia)
			}
			if !capture.ranStatement("INSERT INTO task_history") {
				t.Error("no task_history row was written")
			}
		})
	}
}
