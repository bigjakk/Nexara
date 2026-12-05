package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// sdnAuditDBTX keeps the audit rows a handler writes.
type sdnAuditDBTX struct {
	pathParamDBTX
	mu    sync.Mutex
	audit [][]any
}

func (d *sdnAuditDBTX) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "-- name: InsertAuditLog ") {
		d.mu.Lock()
		d.audit = append(d.audit, args)
		d.mu.Unlock()
	}
	return pgconn.NewCommandTag("INSERT 1"), nil
}

// The lock token reaches Proxmox on a write (query on a DELETE, form on a POST),
// a refusal for it is a 423 that names the way out, the token never comes back
// in an error, and a revert discards only what the caller saw: its confirm is
// the pending list's fingerprint, and the audit row lists what went, also on failure.
func TestSDNLockRoutes(t *testing.T) {
	t.Parallel()
	const tok = "0197-lock-token"
	zone := func(mtu string) map[string][]sdnPendingItem {
		return map[string][]sdnPendingItem{"zones": {{ID: "zone01", State: "changed",
			Values: map[string]json.RawMessage{"mtu": json.RawMessage(mtu)}}}}
	}
	fp := sdnPendingFingerprint(zone("1400"))
	str := apischema.Property{Type: apischema.String, Optional: true}
	boolean := apischema.Property{Type: apischema.Boolean, Optional: true}
	tests := []struct {
		name, method, route, body, call, reply string
		status                                 int
		props                                  apischema.Properties
		handler                                func(*NetworkHandler) func(fiber.Ctx, *apischema.Params) error
		form, query                            string // what Proxmox must receive on the call
		wantStatus                             int
		wantIn                                 string
		audit                                  string // substring of the audit details, "" for none
	}{
		{name: "write relays the token on a DELETE", method: "DELETE", route: "/sdn/vnets/vnet01",
			body: `{"lock-token":"` + tok + `"}`, call: "/api2/json/cluster/sdn/vnets/vnet01", reply: `{"data":null}`, status: 200,
			props:   apischema.Properties{"vnet": {Type: apischema.String, Source: apischema.SourcePath}, "lock-token": str},
			handler: func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.DeleteSDNVNet },
			query:   "lock-token=" + tok, wantStatus: 200},
		{name: "a held lock is a 423 naming the way out", method: "DELETE", route: "/sdn/vnets/vnet01",
			call: "/api2/json/cluster/sdn/vnets/vnet01", reply: `{"data":null,"message":"invalid lock token provided!\n"}`, status: 500,
			props:      apischema.Properties{"vnet": {Type: apischema.String, Source: apischema.SourcePath}, "lock-token": str},
			handler:    func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.DeleteSDNVNet },
			wantStatus: 423, wantIn: "force=true"},
		{name: "acquire answers the token", method: "POST", route: "/sdn/lock", body: `{"allow-pending":true}`,
			call: "/api2/json/cluster/sdn/lock", reply: `{"data":"` + tok + `"}`, status: 200,
			props:   apischema.Properties{"allow-pending": boolean},
			handler: func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.AcquireSDNLock },
			form:    "allow-pending=1", wantStatus: 200, wantIn: `"lock_token":"` + tok + `"`, audit: "allow_pending"},
		{name: "revert sends token and release-lock, audits what it discarded", method: "POST", route: "/sdn/rollback",
			body: `{"confirm":"` + fp + `","lock-token":"` + tok + `","release-lock":false}`,
			call: "/api2/json/cluster/sdn/rollback", reply: `{"data":null}`, status: 200,
			props:   apischema.Properties{"confirm": str, "lock-token": str, "release-lock": boolean},
			handler: func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.RevertSDN },
			form:    "lock-token=" + tok + "&release-lock=0", wantStatus: 200, audit: `"unlisted":["fabrics","route-maps","prefix-lists"]`},
		{name: "a moved pending list is a 409 and discards nothing", method: "POST", route: "/sdn/rollback",
			body: `{"confirm":"stale"}`, call: "/api2/json/cluster/sdn/rollback", reply: `{"data":null}`, status: 200,
			props:      apischema.Properties{"confirm": str, "lock-token": str, "release-lock": boolean},
			handler:    func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.RevertSDN },
			wantStatus: 409, wantIn: sdnPendingMoved},
		{name: "a second edit of a changed zone is a 409", method: "POST", route: "/sdn/rollback",
			body: `{"confirm":"` + sdnPendingFingerprint(zone("1500")) + `"}`, call: "/api2/json/cluster/sdn/rollback",
			reply: `{"data":null}`, status: 200,
			props:      apischema.Properties{"confirm": str, "lock-token": str, "release-lock": boolean},
			handler:    func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.RevertSDN },
			wantStatus: 409, wantIn: sdnPendingMoved},
		{name: "a refusal is audited as not partial", method: "POST", route: "/sdn/rollback",
			body: `{"confirm":"` + fp + `"}`, call: "/api2/json/cluster/sdn/rollback",
			reply: `{"data":null,"message":"not implemented\n"}`, status: 501,
			props:      apischema.Properties{"confirm": str, "lock-token": str, "release-lock": boolean},
			handler:    func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.RevertSDN },
			wantStatus: 422, audit: `"partial":false`},
		{name: "a failed revert is audited as partial", method: "POST", route: "/sdn/rollback",
			body: `{"confirm":"` + fp + `"}`, call: "/api2/json/cluster/sdn/rollback",
			reply: `{"data":null,"message":"write failed\n"}`, status: 500,
			props:      apischema.Properties{"confirm": str, "lock-token": str, "release-lock": boolean},
			handler:    func(h *NetworkHandler) func(fiber.Ctx, *apischema.Params) error { return h.RevertSDN },
			wantStatus: 502, audit: `"partial":true`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var gotForm, gotQuery string
			called := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == tt.call {
					b, _ := io.ReadAll(r.Body)
					f, _ := url.ParseQuery(string(b))
					mu.Lock()
					gotForm, gotQuery, called = f.Encode(), r.URL.RawQuery, true
					mu.Unlock()
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(tt.reply))
					return
				}
				// The pending reads of a revert: one new zone, nothing else.
				if r.URL.Path == "/api2/json/cluster/sdn/zones" {
					_, _ = w.Write([]byte(`{"data":[{"zone":"zone01","type":"simple","state":"changed","pending":{"mtu":1400}}]}`))
					return
				}
				_, _ = w.Write([]byte(`{"data":[]}`))
			}))
			t.Cleanup(srv.Close)
			encrypted, err := crypto.Encrypt("token-secret-value", pathParamEncKey)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}
			cluster := db.Cluster{ID: uuid.New(), Name: "cluster01", ApiUrl: srv.URL,
				TokenID: "user@pam!test", TokenSecretEncrypted: encrypted, IsActive: true}
			cache := proxmox.NewClientCache(pathParamCacheQueries{cluster: cluster}, pathParamEncKey, nil, nil)
			dbtx := &sdnAuditDBTX{}
			h := NewNetworkHandler(db.New(dbtx), pathParamEncKey, nil)
			props := apischema.Properties{"cluster_id": apischema.StdOption("cluster-id")}
			for k, v := range tt.props {
				props[k] = v
			}
			app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
			app.Use(func(c fiber.Ctx) error {
				SetProxmoxCacheLocal(c, cache)
				c.Locals("user_id", uuid.New())
				return c.Next()
			})
			path := []string{"cluster_id"}
			if strings.Contains(tt.route, "/vnets/") {
				path = append(path, "vnet")
			}
			route := strings.Replace(tt.route, "/vnets/vnet01", "/vnets/:vnet", 1)
			app.Add([]string{tt.method}, "/clusters/:cluster_id"+route,
				withRequestParams(t, compiledMirror(t, props), path, tt.handler(h)))
			req := httptest.NewRequest(tt.method, "/clusters/"+cluster.ID.String()+tt.route, strings.NewReader(tt.body))
			if tt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tt.wantStatus || !strings.Contains(string(body), tt.wantIn) {
				t.Errorf("got %d %s, want %d containing %q", resp.StatusCode, body, tt.wantStatus, tt.wantIn)
			}
			mu.Lock()
			defer mu.Unlock()
			if tt.wantStatus == 409 {
				if called {
					t.Errorf("Proxmox was called despite the mismatch")
				}
			} else if called && (gotForm != tt.form || gotQuery != tt.query) {
				t.Errorf("Proxmox got form %q query %q, want %q %q", gotForm, gotQuery, tt.form, tt.query)
			}
			if tt.audit != "" {
				dbtx.mu.Lock()
				defer dbtx.mu.Unlock()
				if len(dbtx.audit) != 1 || !strings.Contains(string(dbtx.audit[0][5].(json.RawMessage)), tt.audit) {
					t.Errorf("audit %v, want details containing %s", dbtx.audit, tt.audit)
				}
			}
			if tt.name != "acquire answers the token" {
				if strings.Contains(string(body), tok) {
					t.Errorf("token in response: %s", body)
				}
			} else if resp.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control = %q", resp.Header.Get("Cache-Control"))
			}
			for _, a := range dbtx.audit {
				if strings.Contains(string(a[5].(json.RawMessage)), tok) {
					t.Errorf("token in audit: %v", a)
				}
			}
		})
	}
}
