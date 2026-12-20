package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portalrestore"
	"github.com/bigjakk/nexara/internal/portalrestore/restoretest"
	"github.com/bigjakk/nexara/internal/proxmox"
)

type resolveWorld struct {
	rec      db.PortalMachine
	restore  db.GetPortalRestoreForResolveRow
	resolved bool
	audit    []string
	node     *restoretest.Node
	vm       *db.Vm // the guest on the record's VMID; nil: none
	vmErr    error  // reading that guest fails with it
}

func (w *resolveWorld) GetVMByClusterAndVmid(context.Context, db.GetVMByClusterAndVmidParams) (db.Vm, error) {
	if w.vmErr != nil {
		return db.Vm{}, w.vmErr
	}
	if w.vm == nil {
		return db.Vm{}, pgx.ErrNoRows
	}
	return *w.vm, nil
}

func (w *resolveWorld) GetActivePortalMachineByGuest(context.Context, db.GetActivePortalMachineByGuestParams) (db.PortalMachine, error) {
	return w.rec, nil
}

func (w *resolveWorld) GetPortalRestoreForResolve(context.Context, db.GetPortalRestoreForResolveParams) (db.GetPortalRestoreForResolveRow, error) {
	return w.restore, nil
}

func (w *resolveWorld) ResolvePortalRestore(context.Context, db.ResolvePortalRestoreParams) (uuid.UUID, error) {
	if w.resolved {
		return uuid.Nil, pgx.ErrNoRows
	}
	w.resolved = true
	return w.rec.ID, nil
}

func TestPortalRestoreResolve(t *testing.T) {
	t.Parallel()
	want := portalrestore.Firewall{Options: map[string]string{"enable": "1"}, Rules: []portalrestore.FirewallRule{{Type: "in", Action: "DROP", Enable: 1}},
		Aliases: []portalrestore.FirewallAlias{}, IPSets: []portalrestore.FirewallIPSet{}}
	before, _ := json.Marshal(portalrestore.Before{Firewall: &want})
	tests := []struct {
		name        string
		body        string
		differs     bool // the guest's firewall is not before's
		mutate      func(*resolveWorld)
		grants      string // the staffGrants drop
		wantStatus  int
		wantCode    string
		wantResolve bool
		wantWritten bool
	}{
		{name: "equal clears the flag", body: `{}`, wantStatus: 200, wantResolve: true},
		{name: "different is refused without the flag", body: `{}`, differs: true, wantStatus: 409, wantCode: "firewall_differs"},
		{name: "different is written back when asked", body: `{"restore_firewall":true}`, differs: true, wantStatus: 200, wantResolve: true, wantWritten: true},
		{name: "a machine that is not flagged", body: `{}`, mutate: func(w *resolveWorld) { w.rec.RestoreAttentionAt = pgtype.Timestamptz{} }, wantStatus: 409, wantCode: "not_flagged"},
		{name: "an older restore", body: `{}`, mutate: func(w *resolveWorld) { w.restore.IsLatest = false }, wantStatus: 409, wantCode: "not_flagged"},
		{name: "a restore still going", body: `{}`, mutate: func(w *resolveWorld) { w.restore.State = "running" }, wantStatus: 409, wantCode: "restore_running"},
		{name: "writing back needs manage:network", body: `{"restore_firewall":true}`, differs: true, grants: "manage:network", wantStatus: 403},
		{name: "equal needs no network grant", body: `{}`, grants: "manage:network", wantStatus: 200, wantResolve: true},
		{name: "writing back onto another guest is refused", body: `{"restore_firewall":true}`, differs: true,
			mutate: func(w *resolveWorld) { w.vm.Uid = "bbbbbbbbbbbbbbbbbbbb" }, wantStatus: 409, wantCode: "identity_changed"},
		{name: "a guest that cannot be read is not another guest", body: `{"restore_firewall":true}`, differs: true,
			mutate: func(w *resolveWorld) { w.vmErr = errRaceTransient }, wantStatus: 503},
		{name: "needs manage on the kind", body: `{}`, grants: "manage:vm", wantStatus: 403},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := &resolveWorld{
				rec:     db.PortalMachine{ID: uuid.New(), GuestType: "qemu", PveUid: "aaaaaaaaaaaaaaaaaaaa", GuestFirstSeen: time.Unix(1700000000, 0), RestoreAttentionAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}},
				restore: db.GetPortalRestoreForResolveRow{ID: uuid.New(), State: "failed", Outcome: "finalize_failed", Before: before, IsLatest: true},
				node:    restoretest.NewNode(proxmox.VMConfig{}),
				vm:      &db.Vm{Uid: "aaaaaaaaaaaaaaaaaaaa", Type: "qemu", CreatedAt: time.Unix(1700000000, 0)},
			}
			w.node.Options = map[string]string{"enable": "1"}
			w.node.Rules = []proxmox.FirewallRule{{Type: "in", Action: "DROP", Enable: 1}}
			if tc.differs {
				w.node.Options = map[string]string{"enable": "0"}
			}
			if tc.mutate != nil {
				tc.mutate(w)
			}
			h := &PortalRestoreStaffHandler{q: w,
				guest: func(fiber.Ctx, uuid.UUID, int32) (portalrestore.FirewallClient, string, error) {
					return w.node, "pve-01", nil
				},
				audit: func(_ fiber.Ctx, _, _ uuid.UUID, d json.RawMessage) { w.audit = append(w.audit, string(d)) }}
			caller := uuid.New()
			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				c.Locals("user_id", caller)
				c.Locals("rbac_engine", &permsEngine{perms: withNetwork(staffGrants(tc.grants), tc.grants != "manage:network")})
				return c.Next()
			})
			props := apischema.Properties{
				"cluster_id":       {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
				"vmid":             {Type: apischema.Integer, Source: apischema.SourcePath},
				"restore_id":       {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
				"restore_firewall": {Type: apischema.Boolean, Optional: true},
			}
			app.Post("/c/:cluster_id/g/:vmid/r/:restore_id/resolve", withRequestParams(t, props, []string{"cluster_id", "vmid", "restore_id"}, h.Resolve))
			req := httptest.NewRequest("POST", "/c/"+uuid.NewString()+"/g/100/r/"+uuid.NewString()+"/resolve", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = resp.Body.Close() }()
			raw, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tc.wantStatus || tc.wantCode != "" && !strings.Contains(string(raw), tc.wantCode) {
				t.Fatalf("status %d (%s), want %d %s", resp.StatusCode, raw, tc.wantStatus, tc.wantCode)
			}
			if w.resolved != tc.wantResolve || (len(w.audit) == 1) != tc.wantResolve {
				t.Errorf("resolved %v with %d audit rows, want %v", w.resolved, len(w.audit), tc.wantResolve)
			}
			if wrote := w.node.Writes > 0; wrote != tc.wantWritten {
				t.Errorf("firewall written = %v, want %v", wrote, tc.wantWritten)
			}
			if tc.wantWritten && w.node.Options["enable"] != "1" {
				t.Errorf("the firewall was not put back: %v", w.node.Options)
			}
		})
	}
}

// withNetwork adds manage:network, which writing a guest's firewall back needs.
func withNetwork(perms []auth.ScopedPermission, grant bool) []auth.ScopedPermission {
	if grant {
		perms = append(perms, auth.ScopedPermission{Action: "manage", Resource: "network", ScopeType: "global"})
	}
	return perms
}
