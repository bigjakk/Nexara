package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// monitorRouteCount is how many endpoints registerMonitorEndpoints declares.
const monitorRouteCount = 2

const monitorPath = "/api2/json/nodes/pve-01/qemu/101/monitor"

// The monitor route is gated by its handler: console:vm for every command, and
// manage:cluster on top of it for a Sys.Modify one. A root-only or unlisted
// command is refused for a caller holding both and never reaches Proxmox. The
// audit row names the command and its class, and never an argument.
func TestMonitorRoute(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t-vnc-Pa55"
	console := map[string]bool{"console:vm": true}
	all := map[string]bool{"console:vm": true, "manage:cluster": true, "manage:vm": true, "execute:vm": true, "delete:vm": true}
	noDelete := map[string]bool{"console:vm": true, "manage:cluster": true, "manage:vm": true, "execute:vm": true}
	long := "info " + strings.Repeat("a", 300)
	tests := []struct {
		name, command string
		grants        map[string]bool
		answer        string
		wantStatus    int
		wantSent      bool
		audit         string // the audit row's details; empty = no row
	}{
		{"info needs console only", "info version", console, `{"data":"QEMU 9.2\n"}`, 200, true,
			`{"class":"info","command":"info","line":"info version","outcome":"ok"}`},
		{"no console", "info version", nil, "", 403, false, ""},
		{"stop needs all five", "stop", console, "", 403, false, ""},
		{"stop without delete:vm", "stop", noDelete, "", 403, false, ""},
		{"stop with all", "stop", all, `{"data":""}`, 200, true, `{"class":"modify","command":"stop","line":"stop","outcome":"ok"}`},
		{"the line is cut", long, console, `{"data":""}`, 200, true,
			`{"class":"info","command":"info","line":"` + long[:200] + `...","outcome":"ok"}`},
		{"root-only is audited as refused", "migrate -d exec:cat", all, "", 400, false,
			`{"class":"refused","command":"migrate","outcome":"refused"}`},
		{"unlisted is audited as refused", "frobnicate", console, "", 400, false,
			`{"class":"refused","command":"(unlisted)","outcome":"refused"}`},
		{"a typed secret is not stored as a name", secret, console, "", 400, false,
			`{"class":"refused","command":"(unlisted)","outcome":"refused"}`},
		{"set_password keeps its arguments out", "set_password vnc " + secret, all, `{"data":""}`, 200, true,
			`{"class":"modify","command":"set_password","outcome":"ok"}`},
		{"QEMU failed", "info version", console, `{"data":"ERROR: VM 101 not running\n"}`, 500, true,
			`{"class":"info","command":"info","line":"info version","outcome":"error"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			if tt.answer != "" {
				pve.reply(monitorPath, tt.answer)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			path := clusterScope + "/vms/:vm_id/monitor"
			e := declaredEndpoint(t, fiber.MethodPost, path)
			e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).RunMonitorCommand
			app := newRegistryApp(t, stubAuth(tt.grants), e)

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(path)
			body := fmt.Sprintf(`{"command":%q}`, tt.command)
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			req.Header.Set("X-Test-User", "yes")
			status, raw := sendBody(t, app, req)
			sent := pve.requests()
			statusOK := status == tt.wantStatus || tt.wantStatus == 500 && status >= 500
			if !statusOK || (len(sent) == 1) != tt.wantSent {
				t.Fatalf("status = %d (%s), sent %d; want %d, sent=%v", status, raw, len(sent), tt.wantStatus, tt.wantSent)
			}
			if tt.wantSent && !sameForm(sent[0].form, url.Values{"command": {tt.command}}) {
				t.Errorf("Proxmox received %v, want the command verbatim", sent[0].form)
			}
			rows := store.auditRows()
			if tt.audit == "" {
				if len(rows) != 0 {
					t.Errorf("wrote audit rows %v, want none", rows)
				}
				return
			}
			want := auditRow("vm", guestID.String(), "monitor_command", tt.audit)
			if row := oneAccessAuditRow(t, rows); row != want || strings.Contains(fmt.Sprint(rows), secret) {
				t.Errorf("audit row = %+v, want %+v without the argument", row, want)
			}
		})
	}
}

// sendkey is console:vm as Proxmox's VM.Console, sends only QEMU's key spelling (a space would add the
// monitor's hold-time argument), and audits no key.
func TestSendKeyRoute(t *testing.T) {
	t.Parallel()
	e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/vms/:vm_id/sendkey")
	if got := e.Permissions.Check.String(); got != "console:vm" {
		t.Errorf("sendkey needs %s, want console:vm", got)
	}
	for _, tt := range []struct {
		key        string
		wantStatus int
		audit      bool
	}{
		{"ctrl-alt-delete", 200, true},
		{"ctrl-alt-delete 5000", 400, false},
		{"a\nstop", 400, false},
	} {
		pve := &accessUpdatePVE{}
		store := newClusterStore(t, pve.serve(t), "", "")
		nodeID, guestID := uuid.New(), uuid.New()
		d := blockJobsDB{
			accessUpdateDB: store,
			vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
			node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
		}
		e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).SendVMKey
		app := newRegistryApp(t, stubAuth(map[string]bool{"console:vm": true}), e)
		target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(e.Path)
		req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(fmt.Sprintf(`{"key":%q}`, tt.key)))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		req.Header.Set("X-Test-User", "yes")
		started := time.Now().Unix() / 60
		status, raw := sendBody(t, app, req)
		sent := pve.requests()
		if status != tt.wantStatus || (len(sent) == 1) != tt.audit {
			t.Fatalf("%q: status = %d (%s), sent %d; want %d", tt.key, status, raw, len(sent), tt.wantStatus)
		}
		if !tt.audit {
			continue
		}
		if sent[0].method != "PUT" || sent[0].path != "/api2/json/nodes/pve-01/qemu/101/sendkey" ||
			!sameForm(sent[0].form, url.Values{"key": {tt.key}}) {
			t.Errorf("Proxmox received %+v, want PUT sendkey with the key", sent[0])
		}
		if row := oneAccessAuditRow(t, store.auditRows()); row != auditRow("vm", guestID.String(), "sendkey", `{}`) {
			t.Errorf("audit row = %+v, want sendkey with no key", row)
		}
		// A second key in the same minute writes no row, so the log cannot count keys.
		if minute := time.Now().Unix() / 60; minute == started {
			req2 := httptest.NewRequest(http.MethodPut, target, strings.NewReader(fmt.Sprintf(`{"key":%q}`, tt.key)))
			req2.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			req2.Header.Set("X-Test-User", "yes")
			if status, raw := sendBody(t, app, req2); status != 200 || len(store.auditRows()) != 1 {
				t.Errorf("second key: status %d (%s), %d audit rows; want 200 and still 1", status, raw, len(store.auditRows()))
			}
		}
	}
}

// The monitor's sendkey is a keystroke, audited once a minute as the sendkey
// route's is; failures take a minute of their own, so the keystroke that works
// after one is recorded too.
func TestMonitorSendKeyThatFailedTakesNoMinute(t *testing.T) {
	t.Parallel()
	pve := &accessUpdatePVE{}
	pve.replyEach(monitorPath, `{"data":"ERROR: VM 101 not running\n"}`, `{"data":""}`,
		`{"data":"ERROR: VM 101 not running\n"}`)
	store := newClusterStore(t, pve.serve(t), "", "")
	nodeID, guestID := uuid.New(), uuid.New()
	d := blockJobsDB{
		accessUpdateDB: store,
		vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
		node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
	}
	path := clusterScope + "/vms/:vm_id/monitor"
	e := declaredEndpoint(t, fiber.MethodPost, path)
	e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).RunMonitorCommand
	app := newRegistryApp(t, stubAuth(map[string]bool{"console:vm": true, "manage:cluster": true, "manage:vm": true,
		"execute:vm": true, "delete:vm": true}), e)
	target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(path)
	started := time.Now().Unix() / 60
	for range 3 {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"command":"sendkey ctrl-alt-delete"}`))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		req.Header.Set("X-Test-User", "yes")
		sendBody(t, app, req)
	}
	// A second failure in the minute writes none: rows cannot count keys.
	if rows := store.auditRows(); time.Now().Unix()/60 == started && len(rows) != 2 {
		t.Errorf("wrote %d audit rows %v, want the failed keystroke's and the next one's", len(rows), rows)
	}
}

// Both routes carry the limiter, one bucket per user: 30 monitor and 30 key calls spend
// alice's 60, her 61st is 429 on either route, and bob behind the same address is unaffected.
func TestMonitorAndSendKeyShareAPerUserLimiter(t *testing.T) {
	mon := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/vms/:vm_id/monitor").RateLimiter
	key := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/vms/:vm_id/sendkey").RateLimiter
	if mon == nil || key == nil {
		t.Fatal("a route carries no limiter")
	}
	get := usageProbe(t, []string{"alice", "bob"}, map[string]fiber.Handler{"/mon": mon, "/key": key})
	for i := range 60 {
		path := []string{"/mon", "/key"}[i%2]
		if status := get(path, "alice"); status != fiber.StatusOK {
			t.Fatalf("call %d on %s = %d, want 200", i+1, path, status)
		}
	}
	if a, b := get("/mon", "alice"), get("/key", "alice"); a != fiber.StatusTooManyRequests || b != fiber.StatusTooManyRequests {
		t.Errorf("alice's 61st calls = %d and %d, want 429 on both routes", a, b)
	}
	if status := get("/mon", "bob"); status != fiber.StatusOK {
		t.Errorf("bob's first call = %d, want 200", status)
	}
}

// Both ways of pressing a key (the sendkey route and the monitor's sendkey command) share
// one audit row per user, guest and minute, across replicas through Redis; a Redis that
// is down leaves each replica its own gate, so the row is written, not lost.
func TestKeyAuditIsOneRowAMinuteAcrossReplicas(t *testing.T) {
	t.Parallel()
	all := map[string]bool{"console:vm": true, "manage:cluster": true, "manage:vm": true, "execute:vm": true, "delete:vm": true}
	for _, redisUp := range []bool{true, false} {
		t.Run(fmt.Sprintf("redis up %v", redisUp), func(t *testing.T) {
			t.Parallel()
			mr := miniredis.RunT(t)
			rdb := redis.NewClient(&redis.Options{Addr: mr.Addr(), MaxRetries: -1})
			if !redisUp {
				mr.Close()
			}
			pve := &accessUpdatePVE{}
			pve.reply(monitorPath, `{"data":""}`)
			pve.reply("/api2/json/nodes/pve-01/qemu/101/sendkey", `{"data":null}`)
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Type: "qemu"},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			replica := func() *handlers.VMHandler {
				h := handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil)
				h.SetSendKeyGate(rdb)
				return h
			}
			press := func(h *handlers.VMHandler, route, body string, fn func(fiber.Ctx, *apischema.Params) error) {
				e := declaredEndpoint(t, fiber.MethodPut, clusterScope+"/vms/:vm_id/sendkey")
				if route != "sendkey" {
					e = declaredEndpoint(t, fiber.MethodPost, clusterScope+"/vms/:vm_id/monitor")
				}
				e.Handler = fn
				app := newRegistryApp(t, stubAuth(all), e)
				target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(e.Path)
				req := httptest.NewRequest(e.Method, target, strings.NewReader(body))
				req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
				req.Header.Set("X-Test-User", "yes")
				if status, raw := sendBody(t, app, req); status != 200 {
					t.Fatalf("%s answered %d %s", route, status, raw)
				}
			}
			started := time.Now().Unix() / 60
			one, two := replica(), replica()
			press(one, "sendkey", `{"key":"a"}`, one.SendVMKey)
			press(two, "sendkey", `{"key":"b"}`, two.SendVMKey)
			press(two, "monitor", `{"command":"sendkey c"}`, two.RunMonitorCommand)
			if time.Now().Unix()/60 != started {
				t.Skip("the minute changed mid-test")
			}
			want := 1
			if !redisUp {
				want = 2 // replica two has no memory of replica one's key
			}
			if rows := store.auditRows(); len(rows) != want {
				t.Errorf("%d audit rows, want %d: %v", len(rows), want, rows)
			}
		})
	}
}
