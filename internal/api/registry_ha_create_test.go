package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The tests in registry_ha_test.go swap the handler for a capture, which shows
// what the schema hands over but not what the handler does with it. This file
// keeps the REAL handler behind the REAL declaration and its permission gate,
// with stubAuth in place of the session check as elsewhere in this package, and
// puts stand-ins only at the two edges the handler reaches out to — Proxmox and
// the database — so a value can be followed from the request body to the form
// Proxmox receives and the audit row that records it.

// haCreateEncKey is the AES-256 key the stand-in cluster row's token secret is
// encrypted with. Fixed, and a test fixture only.
const haCreateEncKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// errHACreateUnexpectedQuery is what the stand-in database's Exec and Query
// answer for a statement the create handler is not expected to run.
var errHACreateUnexpectedQuery = errors.New("unexpected query")

// haCreatePVERequest is one request the stand-in Proxmox received.
type haCreatePVERequest struct {
	method string
	path   string
	form   url.Values
}

// haCreatePVE stands in for the cluster's Proxmox API: it records every
// request and answers each with an empty success envelope — or, for a request
// named in replies ("METHOD /api2/json/path"), with that JSON as its data.
// sequence answers the same request differently each time it comes, in order, before
// replies does; the word "refuse" in it refuses that one request, and "unrouted"
// (in either) answers PVE's 501 for a path it does not have.
type haCreatePVE struct {
	mu       sync.Mutex
	seen     []haCreatePVERequest
	replies  map[string]string
	sequence map[string][]string
	refuse   bool // answer every request with a refusal
}

func (p *haCreatePVE) serve(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("stand-in Proxmox: ParseForm: %v", err)
		}
		p.mu.Lock()
		p.seen = append(p.seen, haCreatePVERequest{method: r.Method, path: r.URL.Path, form: r.PostForm})
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if p.refuse {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"data":null,"message":"refused\n"}`))
			return
		}
		key := r.Method + " " + r.URL.Path
		data, ok := p.replies[key]
		if !ok {
			data = "null"
		}
		p.mu.Lock()
		if queue := p.sequence[key]; len(queue) > 0 {
			data, p.sequence[key] = queue[0], queue[1:]
		}
		p.mu.Unlock()
		if data == "refuse" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"data":null,"message":"refused\n"}`))
			return
		}
		if data == "toolarge" { // pveproxy refusing a body over its post limit
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write([]byte("for data too large"))
			return
		}
		if status, msg, ok := strings.Cut(strings.TrimPrefix(data, "fail"), ":"); ok && strings.HasPrefix(data, "fail") {
			code, _ := strconv.Atoi(status) // "fail<status>:<message>", Proxmox refusing in its words
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"data":null,"message":` + strconv.Quote(msg+"\n") + `}`))
			return
		}
		if data == "unrouted" { // PVE's dispatcher on a path it has no handler for
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write([]byte(`{"data":null,"message":"Method '` + key + `' not implemented\n"}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":` + data + `}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// only returns the form of the one create the handler sent, failing unless
// exactly one POST to the resources collection arrived.
func (p *haCreatePVE) only(t *testing.T) url.Values {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.seen) != 1 {
		t.Fatalf("the handler made %d Proxmox calls, want exactly 1: %+v", len(p.seen), p.seen)
	}
	got := p.seen[0]
	if got.method != http.MethodPost || got.path != "/api2/json/cluster/ha/resources" {
		t.Fatalf("the handler sent %s %s, want POST /api2/json/cluster/ha/resources", got.method, got.path)
	}
	return got.form
}

// haCreateCacheQueries is the proxmox.CacheQueries a ClientCache needs: one
// cluster, pointed at the stand-in Proxmox.
type haCreateCacheQueries struct{ cluster db.Cluster }

func (q haCreateCacheQueries) GetCluster(_ context.Context, id uuid.UUID) (db.Cluster, error) {
	if id != q.cluster.ID {
		return db.Cluster{}, pgx.ErrNoRows
	}
	return q.cluster, nil
}

func (haCreateCacheQueries) GetPBSServer(context.Context, uuid.UUID) (db.PbsServer, error) {
	return db.PbsServer{}, pgx.ErrNoRows
}

// No node endpoints, so the client keeps the configured api_url — the stand-in
// — rather than failing over to a member address.
func (haCreateCacheQueries) ListNodeEndpoints(context.Context, uuid.UUID) ([]db.ListNodeEndpointsRow, error) {
	return nil, nil
}

// haCreateDBTX stands in for the database behind the handler. CreateResource
// touches it twice, both after Proxmox has answered: resolveSIDName's guest
// lookup, answered with no rows so the audit row carries no guest name, and
// AuditLog's insert, whose arguments are recorded. Any other Exec (but those
// named in updates) or Query fails.
type haCreateDBTX struct {
	mu     sync.Mutex
	audits [][]any
	rows   []string // the SQL of every QueryRow
	// models answers a QueryRow whose SQL names the key (as "-- name: GetVMByClusterAndVmid")
	// with that model; any other QueryRow finds no row.
	models map[string]any
	// updates answers an Exec whose SQL names the key with that many rows,
	// recording its arguments in updateArgs.
	updates    map[string]int64
	updateArgs [][]any
}

func (d *haCreateDBTX) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	for name, n := range d.updates {
		if strings.Contains(sql, "-- name: "+name+" ") {
			d.mu.Lock()
			d.updateArgs = append(d.updateArgs, args)
			d.mu.Unlock()
			return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", n)), nil
		}
	}
	if !strings.Contains(sql, "INSERT INTO audit_log") {
		return pgconn.CommandTag{}, errHACreateUnexpectedQuery
	}
	d.mu.Lock()
	d.audits = append(d.audits, args)
	d.mu.Unlock()
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (*haCreateDBTX) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errHACreateUnexpectedQuery
}

func (d *haCreateDBTX) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	d.mu.Lock()
	d.rows = append(d.rows, sql)
	d.mu.Unlock()
	for name, model := range d.models {
		if strings.Contains(sql, "-- name: "+name) {
			return haCreateModelRow{model}
		}
	}
	return haCreateNoRow{}
}

// haCreateModelRow is a QueryRow result holding one model row. sqlc scans a
// model's query into the struct's fields in declaration order, which is how this
// fills them.
type haCreateModelRow struct{ model any }

func (r haCreateModelRow) Scan(dest ...any) error {
	v := reflect.ValueOf(r.model)
	if len(dest) != v.NumField() {
		return fmt.Errorf("scanning %d columns into a model of %d fields", len(dest), v.NumField())
	}
	for i, d := range dest {
		reflect.ValueOf(d).Elem().Set(v.Field(i))
	}
	return nil
}

// haCreateNoRow is a QueryRow result with nothing in it.
type haCreateNoRow struct{}

func (haCreateNoRow) Scan(...any) error { return pgx.ErrNoRows }

// onlyAudit returns the details of the one audit row the request wrote,
// decoded with UseNumber so a count reads back as the digits that were stored.
// It fails unless exactly one row was written and it is the create's.
//
// The argument positions are InsertAuditLog's (internal/db/generated): cluster,
// user, resource type, resource id, action, details, routine. A regenerated query that
// moved them fails here, on a type or a value, rather than reading the wrong one.
func (d *haCreateDBTX) onlyAudit(t *testing.T) map[string]any {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.audits) != 1 {
		t.Fatalf("the request wrote %d audit rows, want exactly 1", len(d.audits))
	}
	args := d.audits[0]
	if len(args) != 7 {
		t.Fatalf("the audit insert took %d arguments, want InsertAuditLog's 7", len(args))
	}
	resourceType, _ := args[2].(string)
	resourceID, _ := args[3].(string)
	action, _ := args[4].(string)
	if resourceType != "ha_resource" || resourceID != "vm:109" || action != "created" {
		t.Fatalf("the audit row is (%q, %q, %q), want (ha_resource, vm:109, created)", resourceType, resourceID, action)
	}
	raw, ok := args[5].(json.RawMessage)
	if !ok {
		t.Fatalf("the audit details argument is %T, want json.RawMessage", args[5])
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var details map[string]any
	if err := dec.Decode(&details); err != nil {
		t.Fatalf("the audit details are not a JSON object (%s): %v", raw, err)
	}
	return details
}

// newHACreateApp mounts the real POST .../ha/resources declaration, with its
// real permission, on a fresh app — carrying the real HAHandler.CreateResource,
// wired to the two stand-ins, in place of the one newRouteStubServer bound to an
// empty HAHandler.
func newHACreateApp(t *testing.T) (*fiber.App, *haCreatePVE, *haCreateDBTX) {
	t.Helper()
	pve := &haCreatePVE{}
	dbtx := &haCreateDBTX{}
	e := declaredEndpoint(t, fiber.MethodPost, haScope+"/resources")
	e.Handler = handlers.NewHAHandler(db.New(dbtx), haCreateEncKey, nil).CreateResource
	return newHAStandInApp(t, e, pve, dbtx, haPowerGrants), pve, dbtx
}

// newHAStandInApp mounts one real declaration, with its real permission, on a
// fresh app wired to the two stand-ins — the real handler in e.Handler built on
// db.New(dbtx), Proxmox answering as pve says — for a caller holding grants.
func newHAStandInApp(t *testing.T, e Endpoint, pve *haCreatePVE, dbtx *haCreateDBTX, grants map[string]bool) *fiber.App {
	t.Helper()
	baseURL := pve.serve(t)

	encrypted, err := crypto.Encrypt("token-secret-value", haCreateEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cache := proxmox.NewClientCache(haCreateCacheQueries{cluster: db.Cluster{
		ID:                   uuid.MustParse(testClusterID),
		Name:                 "cluster01",
		ApiUrl:               baseURL,
		TokenID:              "user@pam!test",
		TokenSecretEncrypted: encrypted,
		IsActive:             true,
	}}, haCreateEncKey, nil, nil)

	// stubAuth sets the user AuditLog needs — without one it writes nothing —
	// and grants what the route declares. The cache is what CreateProxmoxClient
	// reads the cluster through, so no database is needed for the client.
	authed := stubAuth(grants)
	auth := func(c fiber.Ctx) error {
		handlers.SetProxmoxCacheLocal(c, cache)
		return authed(c)
	}
	return newRegistryApp(t, auth, e)
}

// TestHACreateResourceKeepsAnExplicitZeroRetryCount follows max_restart and
// max_relocate from the request body, through the declaration and the handler,
// to the form Proxmox receives and the audit row.
//
// Proxmox defaults both to 1 but applies that only to a key that is absent (see
// CreateHAResource in internal/proxmox/client_ha.go), so "omitted" and "0" are
// different requests and have to stay different at every hop. The handler used
// to read both with p.Int, which returns 0 for either, and the client sent a
// count only when it was > 0 — so an explicit 0 reached Proxmox as no key at
// all and became 1, while the audit row recorded neither.
func TestHACreateResourceKeepsAnExplicitZeroRetryCount(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
		// want is sent in the form AND recorded in the audit row, as these
		// digits; absent is in neither.
		want   map[string]string
		absent []string
	}{
		{
			name: "an explicit 0 for both",
			body: `{"sid":"vm:109","max_restart":0,"max_relocate":0}`,
			want: map[string]string{"max_restart": "0", "max_relocate": "0"},
		},
		{
			name:   "both omitted",
			body:   `{"sid":"vm:109"}`,
			absent: []string{"max_restart", "max_relocate"},
		},
		{
			name: "positive counts",
			body: `{"sid":"vm:109","max_restart":3,"max_relocate":2}`,
			want: map[string]string{"max_restart": "3", "max_relocate": "2"},
		},
		{
			// Each count follows its own key: a 0 on one must neither bring
			// the other along nor land under the other's name.
			name:   "a 0 for max_restart alone",
			body:   `{"sid":"vm:109","max_restart":0}`,
			want:   map[string]string{"max_restart": "0"},
			absent: []string{"max_relocate"},
		},
		{
			name:   "a 0 for max_relocate alone",
			body:   `{"sid":"vm:109","max_relocate":0}`,
			want:   map[string]string{"max_relocate": "0"},
			absent: []string{"max_restart"},
		},
		// auto-rebalance's 0 is a policy too; its 1 is the default and is
		// never sent, as Proxmox's own editor leaves it out.
		{
			name: "auto-rebalance off",
			body: `{"sid":"vm:109","auto-rebalance":0}`,
			want: map[string]string{"auto-rebalance": "0"},
		},
		{
			name:   "auto-rebalance on is the default",
			body:   `{"sid":"vm:109","auto-rebalance":1}`,
			absent: []string{"auto-rebalance"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app, pve, dbtx := newHACreateApp(t)
			req := jsonRequest(http.MethodPost, haRoute(haScope+"/resources"), tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != fiber.StatusCreated {
				t.Fatalf("status = %d (%q), want 201", status, env.Message)
			}

			// Both readers first establish that what they are reading is the
			// create's own form and row, or an absence below would pass for
			// want of anything to look at.
			form := pve.only(t)
			if got := form.Get("sid"); got != "vm:109" {
				t.Fatalf("sid reached Proxmox as %q, want vm:109", got)
			}
			details := dbtx.onlyAudit(t)
			if details["sid"] != "vm:109" {
				t.Fatalf("the audit row's sid is %v, want vm:109", details["sid"])
			}

			for key, want := range tt.want {
				if got, ok := form[key]; !ok || len(got) != 1 || got[0] != want {
					t.Errorf("%s reached Proxmox as %q (present=%v), want [%q]", key, got, ok, want)
				}
				if got, ok := details[key].(json.Number); !ok || got.String() != want {
					t.Errorf("the audit row records %s as %v, want %s", key, details[key], want)
				}
			}
			for _, key := range tt.absent {
				if _, ok := form[key]; ok {
					t.Errorf("%s reached Proxmox as %q for a body that omitted it; Proxmox's default "+
						"applies only to a key it is not sent", key, form.Get(key))
				}
				if v, ok := details[key]; ok {
					t.Errorf("the audit row records %s as %v for a body that omitted it", key, v)
				}
			}
		})
	}
}

// Proxmox refusing a rule (one its checks find invalid, or one naming a resource
// HA does not manage) is the caller's to fix: 400 in its words, not 502.
func TestHARuleRefusalsAnswerInProxmoxsWords(t *testing.T) {
	t.Parallel()
	// As lock_ha_domain hands them on: a plain 500, the check's own 400 inside.
	invalid := "create ha rule failed: 400 Rule 'rule01' is invalid. resources: resource 'vm:101' is already used in another node affinity rule"
	unmanaged := "create ha rule failed: cannot use unmanaged resource(s) vm:100."
	create := `{"rule":"rule01","type":"node-affinity","resources":"vm:101","nodes":"pve-01"}`
	for _, tt := range []struct {
		name, method, route, path, body, key, reply, want string
	}{
		{"a create Proxmox finds invalid", fiber.MethodPost, haScope + "/rules", "/rules", create,
			"POST /api2/json/cluster/ha/rules", "fail500:" + invalid, invalid},
		{"a create naming an unmanaged guest", fiber.MethodPost, haScope + "/rules", "/rules", create,
			"POST /api2/json/cluster/ha/rules", "fail500:" + unmanaged, unmanaged},
		{"an update Proxmox finds invalid", fiber.MethodPut, haScope + "/rules/:rule", "/rules/rule01",
			`{"type":"node-affinity","resources":"vm:101","nodes":"pve-01"}`, "PUT /api2/json/cluster/ha/rules/rule01",
			"fail500:update ha rule failed: 400 Rule 'rule01' is invalid. resources: resource 'vm:101' is already used in another node affinity rule",
			"update ha rule failed: 400 Rule 'rule01' is invalid. resources: resource 'vm:101' is already used in another node affinity rule"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve, dbtx := &haCreatePVE{replies: map[string]string{tt.key: tt.reply}}, &haCreateDBTX{}
			e := declaredEndpoint(t, tt.method, tt.route)
			h := handlers.NewHAHandler(db.New(dbtx), haCreateEncKey, nil)
			e.Handler = map[string]Handler{fiber.MethodPost: h.CreateRule, fiber.MethodPut: h.UpdateRule}[tt.method]
			app := newHAStandInApp(t, e, pve, dbtx, map[string]bool{"manage:ha": true})
			req := jsonRequest(tt.method, haRoute(haScope+tt.path), tt.body)
			req.Header.Set("X-Test-User", "yes")
			if status, env := send(t, app, req); status != fiber.StatusBadRequest || env.Message != tt.want {
				t.Errorf("status = %d (%q), want 400 with Proxmox's words", status, env.Message)
			}
		})
	}
}

// A rule created with Enable off reaches Proxmox as disable=1, through the
// real declaration and handler; omitted, none is sent, which Proxmox creates
// enabled. disable was not declared on the create.
func TestHACreateRuleForwardsDisable(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ disable, want string }{
		{`,"disable":1`, "1"},
		{"", ""},
	} {
		pve, dbtx := &haCreatePVE{}, &haCreateDBTX{}
		e := declaredEndpoint(t, fiber.MethodPost, haScope+"/rules")
		e.Handler = handlers.NewHAHandler(db.New(dbtx), haCreateEncKey, nil).CreateRule
		app := newHAStandInApp(t, e, pve, dbtx, map[string]bool{"manage:ha": true})
		body := `{"rule":"rule01","type":"resource-affinity","resources":"vm:100,vm:101","affinity":"negative"` + tt.disable + `}`
		req := jsonRequest(http.MethodPost, haRoute(haScope+"/rules"), body)
		req.Header.Set("X-Test-User", "yes")
		if status, env := send(t, app, req); status != fiber.StatusCreated {
			t.Fatalf("%s: status = %d (%q), want 201", body, status, env.Message)
		}
		if len(pve.seen) != 1 {
			t.Fatalf("%s: Proxmox received %+v, want one POST", body, pve.seen)
		}
		if got := pve.seen[0].form.Get("disable"); got != tt.want {
			t.Errorf("%s: disable = %q, want %q", body, got, tt.want)
		}
	}
}
