package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/bigjakk/nexara/internal/portal"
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

	moving    bool             // the machine is on its way to another cluster
	tasks     []db.TaskHistory // the cluster's running ones
	confirmed bool             // resolving ended the review too
}

func (w *resolveWorld) ListRunningTaskHistoryByCluster(context.Context, uuid.UUID) ([]db.TaskHistory, error) {
	return w.tasks, nil
}

func (w *resolveWorld) HasPendingPortalMove(context.Context, uuid.UUID) (bool, error) {
	return w.moving, nil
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

func (w *resolveWorld) ResolvePortalRestore(_ context.Context, p db.ResolvePortalRestoreParams) (uuid.UUID, error) {
	if w.resolved {
		return uuid.Nil, pgx.ErrNoRows
	}
	w.resolved, w.confirmed = true, p.Confirmed
	return w.rec.ID, nil
}

// send asks the route as staff who hold everything but drop.
func (w *resolveWorld) send(t *testing.T, drop, body string) (status int, answer string) {
	t.Helper()
	h := &PortalRestoreStaffHandler{q: w,
		guest: func(fiber.Ctx, uuid.UUID, int32) (portalResolveClient, string, error) {
			if w.vm == nil {
				return nil, "", fmt.Errorf("read the guest: %w", pgx.ErrNoRows)
			}
			return w.node, "pve-01", nil
		},
		audit: func(_ fiber.Ctx, _, _ uuid.UUID, d json.RawMessage) { w.audit = append(w.audit, string(d)) }}
	perms := withNetwork(staffGrants(drop), drop != "manage:network")
	for _, p := range staffGrants(strings.Replace(drop, ":container", ":vm", 1)) {
		if p.Resource == "vm" {
			p.Resource = "container"
			perms = append(perms, p)
		}
	}
	caller := uuid.New()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", caller)
		c.Locals("rbac_engine", &permsEngine{perms: perms})
		return c.Next()
	})
	props := apischema.Properties{
		"cluster_id":       {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"vmid":             {Type: apischema.Integer, Source: apischema.SourcePath},
		"restore_id":       {Type: apischema.String, Format: "uuid", Source: apischema.SourcePath},
		"restore_firewall": {Type: apischema.Boolean, Optional: true},
		"accept_settings":  {Type: apischema.Array, Optional: true, Items: &apischema.Property{Type: apischema.String}},
	}
	app.Post("/c/:cluster_id/g/:vmid/r/:restore_id/resolve", withRequestParams(t, props, []string{"cluster_id", "vmid", "restore_id"}, h.Resolve))
	req := httptest.NewRequest("POST", "/c/"+uuid.NewString()+"/g/100/r/"+uuid.NewString()+"/resolve", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// resolveFirewall is the firewall the restores of these tests recorded before they began.
var resolveFirewall = portalrestore.Firewall{Options: map[string]string{"enable": "1"}, Rules: []portalrestore.FirewallRule{{Type: "in", Action: "DROP", Enable: 1}},
	Aliases: []portalrestore.FirewallAlias{}, IPSets: []portalrestore.FirewallIPSet{}}

func TestPortalRestoreResolve(t *testing.T) {
	t.Parallel()
	before, _ := json.Marshal(portalrestore.Before{Firewall: &resolveFirewall})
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
			status, answer := w.send(t, tc.grants, tc.body)
			if status != tc.wantStatus || tc.wantCode != "" && !strings.Contains(answer, tc.wantCode) {
				t.Fatalf("status %d (%s), want %d %s", status, answer, tc.wantStatus, tc.wantCode)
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

// A container its restore removed is the customer's again once staff have restored it and select Resolve,
// and not a moment earlier: a look at the wrong identity would end the handover for good.
func TestPortalRestoreResolveOfAGoneContainer(t *testing.T) {
	t.Parallel()
	const uid, other = "aaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbb"
	config := func(uid string, memory float64) proxmox.VMConfig {
		return proxmox.VMConfig{"meta": "creation-pve=9.3.0,ctime=1700000000,uid=" + uid, "unprivileged": float64(1), "memory": memory,
			"rootfs": "store01:subvol-100-disk-0,size=8G"}
	}
	bigger := func(w *resolveWorld) { w.node.Cfg = config(uid, 1024) }
	// Privileged since, and a folder of the node still mounted until it restarts.
	reaching := func(w *resolveWorld) {
		bigger(w)
		delete(w.node.Cfg, "unprivileged")
		folder := proxmox.FlexString("/export/a,mp=/a")
		w.node.Pending = []proxmox.GuestPendingEntry{{Key: "mp0", Value: &folder}}
	}
	for _, tt := range []struct {
		name       string
		outcome    string // failed_gone when empty
		mutate     func(*resolveWorld)
		drop       string
		body       string
		wantStatus int
		wantSays   string // in the answer, or in the audit row of a resolved one
	}{
		{name: "not restored", mutate: func(w *resolveWorld) { w.vm = nil }, wantStatus: 409, wantSays: "Restore a backup to VMID 100 first."},
		{name: "the inventory has not noticed yet", mutate: func(w *resolveWorld) { w.node.Gone = true }, wantStatus: 409, wantSays: "Restore a backup to VMID 100 first."},
		{name: "gone to another cluster", mutate: func(w *resolveWorld) { w.vm, w.moving = nil, true }, wantStatus: 409, wantSays: "machine_moving"},
		{name: "nothing known of it, and not there", outcome: "failed_unknown", mutate: func(w *resolveWorld) { w.vm = nil }, wantStatus: 409, wantSays: "restore_first"},
		{name: "being restored", mutate: func(w *resolveWorld) { w.node.Cfg["lock"] = "create" }, wantStatus: 409, wantSays: "container_busy"},
		{name: "the restore's end is not recorded", mutate: func(w *resolveWorld) {
			w.tasks = []db.TaskHistory{{Upid: "UPID:pve-01:00001234:0001ABCD:65000000:vzrestore:100:root@pam:"}}
		}, wantStatus: 409, wantSays: "container_busy"},
		{name: "another container's restore is running", mutate: func(w *resolveWorld) {
			w.tasks = []db.TaskHistory{{Upid: "UPID:pve-01:00001234:0001ABCD:65000000:vzrestore:101:root@pam:"}}
		}, wantStatus: 200},
		{name: "another container", mutate: func(w *resolveWorld) { w.node.Cfg = config(other, 512) }, wantStatus: 409, wantSays: "other_container"},
		{name: "made a template since", mutate: func(w *resolveWorld) { w.node.Cfg["template"] = float64(1) }, wantStatus: 409, wantSays: "guest_is_template"},
		{name: "the inventory still has the identity of the restore", mutate: func(w *resolveWorld) { w.vm.Uid, w.vm.LockState = other, "create" }, wantStatus: 409, wantSays: "container_busy"},
		{name: "unreadable", mutate: func(w *resolveWorld) { w.node.FailCfg = errRaceTransient }, wantStatus: 503},
		{name: "who may not hand it over", drop: "execute:container", wantStatus: 403},
		{name: "restored", wantStatus: 200},
		{name: "restored without its firewall", body: `{"restore_firewall":true}`,
			mutate: func(w *resolveWorld) { w.node.Options, w.node.Rules = map[string]string{}, nil }, wantStatus: 200},
		{name: "restored with other settings", mutate: bigger, wantStatus: 409,
			wantSays: `"error":"settings_differ","message":"The container is set up differently than before the restore: memory. Send accept_settings with these names to give it to the customer as it is.","risks":[],"settings":["memory"]`},
		{name: "restored with other settings, accepted", mutate: bigger, body: `{"accept_settings":["memory"]}`, wantStatus: 200, wantSays: `"settings_changed":["memory"]`},
		{name: "changed again since the yes", mutate: reaching, body: `{"accept_settings":["memory"]}`, wantStatus: 409,
			wantSays: `It would give its customer a path to the node. Send accept_settings with these names to give it to the customer as it is.","risks":["privileged","host_mount"],"settings":["memory","unprivileged"]`},
		{name: "with a way to the node, accepted", mutate: reaching, body: `{"accept_settings":["unprivileged","memory"]}`, wantStatus: 200, wantSays: `"acknowledged_risks":["privileged","host_mount"]`},
		{name: "its ways to the node unreadable", mutate: func(w *resolveWorld) {
			bigger(w)
			w.node.FailPend = errRaceTransient
		}, body: `{"accept_settings":["memory"]}`, wantStatus: 503},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			before, _ := json.Marshal(portalrestore.Before{Firewall: &resolveFirewall, Facts: portal.FactsFromLive(config(uid, 512), "lxc")})
			now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
			w := &resolveWorld{
				rec:     db.PortalMachine{ID: uuid.New(), Vmid: 100, GuestType: "lxc", PveUid: uid, RestoreAttentionAt: now, ReviewNeededAt: now},
				restore: db.GetPortalRestoreForResolveRow{ID: uuid.New(), State: "failed", Outcome: cmp.Or(tt.outcome, "failed_gone"), Before: before, IsLatest: true},
				node:    restoretest.NewNode(config(uid, 512)),
				vm:      &db.Vm{Uid: uid, Type: "lxc"},
			}
			w.node.Container, w.node.Options = true, map[string]string{"enable": "1"}
			w.node.Rules = []proxmox.FirewallRule{{Type: "in", Action: "DROP", Enable: 1}}
			if tt.mutate != nil {
				tt.mutate(w)
			}
			status, answer := w.send(t, tt.drop, cmp.Or(tt.body, "{}"))
			answer += strings.Join(w.audit, "")
			if status != tt.wantStatus || !strings.Contains(answer, tt.wantSays) || w.resolved != (status == 200) || w.confirmed != w.resolved {
				t.Errorf("status %d (%s), resolved %v, review ended %v; want %d saying %q, and both or neither",
					status, answer, w.resolved, w.confirmed, tt.wantStatus, tt.wantSays)
			}
			if w.resolved && w.node.Options["enable"] != "1" {
				t.Error("resolved without its firewall")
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
