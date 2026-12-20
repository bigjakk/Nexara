package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// The PBS handler harness: the real BackupHandler on a Fiber app, a real
// proxmox.PBSClient built as production builds it, and on the far end a
// stand-in PBS that answers each test in PBS's own shape and records what it was
// asked. newPBSHarness is the bare pipeline every new PBS handler test starts
// from; newPBSUPIDHarness adds the routes of this file's and
// backup_pbs_audit_test.go's tests.

// The PBS task routes (GET /pbs-servers/:pbs_id/tasks/:upid and its /log) must decode the
// UPID once: its colons arrive as %3A, Fiber passes them on undecoded, and escaping them
// again asked PBS for "UPID%253A…", missing every task. The assertion is on the raw
// RequestURI, because r.URL.Path decodes both forms to ":" and hides the defect.

// pbsUPIDEncKey is the AES-256 key the fake PBS server row's token is encrypted
// with. Fixed, and a test fixture only.
const pbsUPIDEncKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// pbsUPIDSample is a PBS UPID in the shape PBS itself emits: the literal
// "UPID", the node, three hex fields, the start time, the worker type, the
// worker id, and the user@realm that started it. Nine colons and an "@", every
// one of which encodeURIComponent percent-encodes.
const pbsUPIDSample = "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:garbage_collection:datastore01:root@pam:"

// pbsAnswer is one answer of the stand-in PBS, in the shape proxmox-rest-server
// gives it: a success is {"data": …}, and a refusal is its status with the
// error's text as the whole body, which is how PBS's own client reads it
// (pbs-client src/http_client.rs api_response).
type pbsAnswer struct {
	status int
	body   string
	// hold keeps the request unanswered until the client gives up on it.
	hold bool
}

// pbsData is a success carrying data, a JSON document. A config read also
// answers its file's digest, BESIDE data (rpcenv["digest"]): pass it as digest.
func pbsData(data string, digest ...string) pbsAnswer {
	body := `{"data":` + data
	for _, d := range digest {
		body += `,"digest":"` + d + `"`
	}
	return pbsAnswer{status: http.StatusOK, body: body + "}"}
}

// pbsRefusal is PBS refusing: a bail! is a 400, an http_bail! its own status.
func pbsRefusal(status int, message string) pbsAnswer {
	return pbsAnswer{status: status, body: message}
}

// pbsCall is one request the stand-in PBS received: Target is the raw request
// target, query included, and Form the form body the client sends on a write.
type pbsCall struct {
	Method, Target string
	Form           url.Values
}

// pbsRoute is what a test told the stand-in PBS to answer.
type pbsRoute struct {
	method, suffix string
	answers        []pbsAnswer
	served         int
}

// pbsUPIDCapture is the stand-in PBS's state: the answers tests set and the
// calls it received.
type pbsUPIDCapture struct {
	mu     sync.Mutex
	calls  []pbsCall
	routes []*pbsRoute
}

func (p *pbsUPIDCapture) record(call pbsCall) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, call)
}

// answerFor picks the route answering method whose suffix is the longest that
// ends path, the later of two alike, and its next answer, the last repeating.
// With none it is PBS's own 404 (proxmox-rest-server, a path it does not serve).
func (p *pbsUPIDCapture) answerFor(method, path string) pbsAnswer {
	p.mu.Lock()
	defer p.mu.Unlock()
	var best *pbsRoute
	for _, r := range p.routes {
		if r.method == method && strings.HasSuffix(path, r.suffix) && (best == nil || len(r.suffix) >= len(best.suffix)) {
			best = r
		}
	}
	if best == nil {
		return pbsRefusal(http.StatusNotFound, "Path '"+path+"' not found.")
	}
	answer := best.answers[min(best.served, len(best.answers)-1)]
	best.served++
	return answer
}

func (p *pbsUPIDCapture) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = nil
}

// only returns the single target the request produced, failing if the handler
// made no PBS call or more than one.
func (p *pbsUPIDCapture) only(t *testing.T) string {
	t.Helper()
	calls := p.received()
	if len(calls) != 1 {
		t.Fatalf("the handler made %d PBS calls, want exactly 1: %v", len(calls), calls)
	}
	return calls[0].Target
}

// seen returns the targets recorded since the last reset.
func (p *pbsUPIDCapture) seen() []string {
	calls := p.received()
	targets := make([]string, 0, len(calls))
	for _, c := range calls {
		targets = append(targets, c.Target)
	}
	return targets
}

// received returns the calls recorded since the last reset.
func (p *pbsUPIDCapture) received() []pbsCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// newPBSUPIDCaptureServer stands up the stand-in PBS: it records every request
// and answers it from the routes tests set (pbsUPIDHarness.answer).
//
// http.HandlerFunc rather than http.ServeMux, for the reason the sibling suite
// records: ServeMux cleans and redirects paths, so a target carrying an encoded
// slash would come back as a 301 to the cleaned form — normalising away the
// very thing under test. Routes match the target before its "?", never
// r.URL.Path, which is the decoded form this suite never trusts.
func newPBSUPIDCaptureServer(t *testing.T) (string, *pbsUPIDCapture) {
	t.Helper()
	capture := &pbsUPIDCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		capture.record(pbsCall{Method: r.Method, Target: r.RequestURI, Form: form})
		target, _, _ := strings.Cut(r.RequestURI, "?")
		answer := capture.answerFor(r.Method, target)
		if answer.hold {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, capture
}

// errPBSUPIDUnexpectedQuery is what the stand-in DBTX answers for a query no
// test allowed. A handler that starts reading something else fails loudly here
// rather than being handed a row that happens to satisfy it.
var errPBSUPIDUnexpectedQuery = errors.New("unexpected query")

// pbsUPIDDBTX answers GetPBSServer with one standalone server row and records
// the audit inserts. Every other query fails unless a test allowed it by its
// sqlc name (allow), which records each call's arguments (queried).
type pbsUPIDDBTX struct {
	row     db.PbsServer
	mu      sync.Mutex
	audits  []capturedQuery
	allowed map[string][]any
	calls   map[string][][]any
}

// allow lets the sqlc query name run: a :one answers rows[0] (pgx.ErrNoRows
// when there is none), a :many rows, and an :exec one row affected. A row is
// the struct the query selects into, a single column a one-field struct
// (replayRow and structRows replay them).
func (d *pbsUPIDDBTX) allow(name string, rows ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.allowed == nil {
		d.allowed = map[string][]any{}
	}
	d.allowed[name] = rows
}

// queried returns the arguments of every call of the allowed query name.
func (d *pbsUPIDDBTX) queried(name string) [][]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls[name])
}

// take records a call of an allowed query and returns its rows; ok is false
// for a query no test allowed. sqlc heads each query "-- name: <Name> :<kind>".
func (d *pbsUPIDDBTX) take(sql string, args []any) (rows []any, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for name, rows := range d.allowed {
		if strings.Contains(sql, "-- name: "+name+" ") {
			if d.calls == nil {
				d.calls = map[string][][]any{}
			}
			d.calls[name] = append(d.calls[name], args)
			return rows, true
		}
	}
	return nil, false
}

func (d *pbsUPIDDBTX) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if strings.Contains(sql, "INSERT INTO audit_log") {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.audits = append(d.audits, capturedQuery{sql: sql, args: args})
		return pgconn.NewCommandTag("INSERT 0 1"), nil
	}
	if _, ok := d.take(sql, args); ok {
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	return pgconn.CommandTag{}, errPBSUPIDUnexpectedQuery
}

func (d *pbsUPIDDBTX) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	if rows, ok := d.take(sql, args); ok {
		return &structRows{rows: rows}, nil
	}
	return nil, errPBSUPIDUnexpectedQuery
}

// auditInserts decodes the audit rows the handler wrote.
func (d *pbsUPIDDBTX) auditInserts(t *testing.T) []db.InsertAuditLogParams {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	return (&captureDBTX{calls: d.audits}).auditInserts(t)
}

func (d *pbsUPIDDBTX) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if rows, ok := d.take(sql, args); ok {
		if len(rows) == 0 {
			return failRow{err: pgx.ErrNoRows}
		}
		return replayRow{row: rows[0]}
	}
	if !strings.Contains(sql, "FROM pbs_servers") {
		return failRow{err: errPBSUPIDUnexpectedQuery}
	}
	return replayRow{row: d.row}
}

// pbsUPIDHarness is one wired-up request pipeline. engine is the caller's
// permissions, every one by default: a test may set it to newGrantEngine(...).
type pbsUPIDHarness struct {
	t       *testing.T
	app     *fiber.App
	pbsID   uuid.UUID
	capture *pbsUPIDCapture
	dbtx    *pbsUPIDDBTX
	handler *BackupHandler
	engine  permissionEngine
	mounted map[string]bool
	// rdb and pubsub carry what the handler publishes (published).
	rdb    *redis.Client
	pubsub *redis.PubSub
}

// pbsTaskUPIDMirror mirrors the :pbs_id and :upid parameters the two task
// routes declare in internal/api/registry_backup.go. pbs_id comes from the
// shared standard option rather than being retyped, so what these cases are
// validated against is the route's real vocabulary.
//
// The :upid pattern is pbsTaskUPIDParam's, anchor and all: a leading
// alphanumeric, which a UPID satisfies in both its raw and its percent-encoded
// form. Mirrored rather than imported because package api imports this package,
// not the other way round.
func pbsTaskUPIDMirror(t *testing.T) apischema.Properties {
	t.Helper()
	return compiledMirror(t, apischema.Properties{
		"pbs_id": apischema.StdOption("pbs-id"),
		"upid": {
			Type:      apischema.String,
			Pattern:   `^[A-Za-z0-9]`,
			MinLength: apischema.Ptr(1),
			MaxLength: apischema.Ptr(512),
		},
	})
}

// pbsTaskLogMirror is pbsTaskUPIDMirror with the log route's paging, start and
// limit, as registry_backup.go declares them.
func pbsTaskLogMirror(t *testing.T) apischema.Properties {
	t.Helper()
	props := pbsTaskUPIDMirror(t)
	props["start"] = apischema.Property{Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0)}
	props["limit"] = apischema.Property{Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0)}
	props["test_status"] = apischema.Property{Type: apischema.Boolean, Optional: true}
	return compiledMirror(t, props)
}

// newPBSHarness builds the pipeline with no route on it and PBS answering only
// GET /version, as 4.2.14. A test mounts the routes it drives (mount), says
// what PBS answers (answer) and which queries may run (dbtx.allow), and reads
// back what was published (published).
func newPBSHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()

	baseURL, capture := newPBSUPIDCaptureServer(t)
	encrypted, err := crypto.Encrypt("token-secret-value", pbsUPIDEncKey)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	h := &pbsUPIDHarness{
		t: t, pbsID: uuid.New(), capture: capture,
		// requirePBSPerm runs on every route; an admin holds every permission,
		// which keeps a test about its route rather than about RBAC.
		engine:  &stubEngine{role: "admin"},
		mounted: map[string]bool{},
	}
	// ClusterID left invalid on purpose: a standalone PBS server takes
	// requirePBSPerm's instance-wide branch, so the harness needs no cluster row.
	h.dbtx = &pbsUPIDDBTX{row: db.PbsServer{
		ID:                   h.pbsID,
		Name:                 "pbs01",
		ApiUrl:               baseURL,
		TokenID:              "nexara@pbs!token01",
		TokenSecretEncrypted: encrypted,
	}}
	// A real Publisher over miniredis, as the ACME and storage harnesses use: a
	// nil one publishes nothing, so no test could see an event go missing.
	h.rdb = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = h.rdb.Close() })
	h.pubsub = h.rdb.PSubscribe(context.Background(), "nexara:*")
	t.Cleanup(func() { _ = h.pubsub.Close() })
	if _, err := h.pubsub.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	h.handler = NewBackupHandler(db.New(h.dbtx), pbsUPIDEncKey,
		events.NewPublisher(h.rdb, slog.New(slog.DiscardHandler)))

	// fiber.New() with no Config is exactly production's UnescapePath: the
	// server never sets it (see buildFiberConfig in internal/api/server.go), so
	// the default of false is what runs here and there alike.
	h.app = fiber.New()
	h.app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		c.Locals("rbac_engine", h.engine)
		return c.Next()
	})
	h.answer(http.MethodGet, "/version", pbsData(`{"version":"4.2","release":"14","repoid":"0123abcd"}`))
	// trackPBSTask's row; a test reads it back with dbtx.queried.
	h.dbtx.allow("InsertPBSTaskHistory")
	return h
}

// newPBSUPIDHarness is newPBSHarness with the task routes, the node status and
// the datastore actions mounted, and PBS answering them.
func newPBSUPIDHarness(t *testing.T) *pbsUPIDHarness {
	t.Helper()
	h := newPBSHarness(t)

	h.answer(http.MethodGet, "/status", pbsData(`{"upid":"","status":"stopped","exitstatus":"OK"}`))
	h.answer(http.MethodGet, "/log", pbsData(`[{"n":1,"t":"starting garbage collection"}]`))
	h.answer(http.MethodGet, "/notes", pbsData(`"first line\nsecond line"`))
	h.answer(http.MethodGet, "/nodes/localhost/status", pbsData(`{"cpu":0.05,"wait":0,"uptime":3600,`+
		`"loadavg":[0.1,0.2,0.3],"kversion":"Linux 6.8","memory":{"total":8,"used":4,"free":4},`+
		`"swap":{"total":0,"used":0,"free":0},"root":{"total":100,"used":50,"avail":50},`+
		`"cpuinfo":{"model":"cpu01","sockets":1,"cpus":4},"info":{"fingerprint":"AA:BB"},`+
		`"boot-info":{"mode":"efi","secureboot":false}}`))
	// A job or a garbage collection answers with the task it started.
	h.answer(http.MethodPost, "", pbsData(`"`+pbsUPIDSample+`"`))
	h.answer(http.MethodPut, "", pbsData("null"))
	h.answer(http.MethodDelete, "", pbsData("null"))

	mirror := pbsTaskUPIDMirror(t)
	h.mount(http.MethodGet, "/tasks/:upid", mirror, h.handler.GetTaskStatus)
	h.mount(http.MethodGet, "/tasks/:upid/log", pbsTaskLogMirror(t), h.handler.GetTaskLog)
	h.mount(http.MethodPost, "/tasks/:upid/stop", mirror, h.handler.StopTask)
	h.mount(http.MethodGet, "/node-status", nil, h.handler.GetNodeStatus)
	mountPBSAuditRoutes(h)
	return h
}

// answer makes PBS answer method requests whose path ends in suffix ("" ends
// every path) with answers in turn, the last repeating; see answerFor.
func (h *pbsUPIDHarness) answer(method, suffix string, answers ...pbsAnswer) {
	h.t.Helper()
	if len(answers) == 0 {
		h.t.Fatalf("answer %s %q with nothing", method, suffix)
	}
	h.capture.mu.Lock()
	defer h.capture.mu.Unlock()
	h.capture.routes = append(h.capture.routes, &pbsRoute{method: method, suffix: suffix, answers: answers})
}

// mount serves fn at method and path, relative to /api/v1/pbs-servers/:pbs_id,
// validating the request as the route's declaration does: props mirrors its
// parameters, for the reason pbsTaskUPIDMirror gives, pbs_id added when left
// out. A route mounted twice fails the test, since Fiber would serve only the
// first: build on newPBSHarness to mount one of newPBSUPIDHarness's anew.
func (h *pbsUPIDHarness) mount(method, path string, props apischema.Properties,
	fn func(fiber.Ctx, *apischema.Params) error) {
	h.t.Helper()
	full := "/api/v1/pbs-servers/:pbs_id" + path
	if h.mounted[method+" "+full] {
		h.t.Fatalf("%s %s is mounted twice", method, full)
	}
	h.mounted[method+" "+full] = true

	props = maps.Clone(props)
	if props == nil {
		props = apischema.Properties{}
	}
	if _, ok := props["pbs_id"]; !ok {
		props["pbs_id"] = apischema.StdOption("pbs-id")
	}
	var names []string
	for _, segment := range strings.Split(full, "/") {
		if name, ok := strings.CutPrefix(segment, ":"); ok {
			names = append(names, name)
		}
	}
	h.app.Add([]string{method}, full, withRequestParams(h.t, props, names, fn))
}

// published returns the events published since the last call, in order, the
// audit rows' audit_entry among them.
func (h *pbsUPIDHarness) published(t *testing.T) []events.Event {
	t.Helper()
	payloads := drainPublished(t, h.rdb, h.pubsub)
	out := make([]events.Event, 0, len(payloads))
	for _, payload := range payloads {
		var ev events.Event
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			t.Fatalf("a published payload is not an events.Event: %v (%s)", err, payload)
		}
		out = append(out, ev)
	}
	return out
}

// call sends one request, path relative to the server's own scope and body a
// JSON document or "", and returns the status and body of the answer.
func (h *pbsUPIDHarness) call(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/pbs-servers/"+h.pbsID.String()+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// send drives one request and returns the raw target the PBS side saw.
//
// target is checked against the request's own escaped path before it goes
// anywhere: httptest.NewRequest parses the string, net/url rewrites some
// targets on the way in, and only URL.EscapedPath says what will actually be
// written into the request line. A case that silently tests a different target
// than it spells is a false green.
func (h *pbsUPIDHarness) send(t *testing.T, target string) string {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	if got := req.URL.EscapedPath(); got != target {
		t.Fatalf("the request would go out as %q, not the %q this case means to send — "+
			"net/url rewrote the target, so the case is testing something else", got, target)
	}

	h.capture.reset()
	resp, err := h.app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s: status = %d (%s), want a success — the request never reached PBS",
			target, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return h.capture.only(t)
}

func pbsTaskStatusTarget(pbsID, segment string) string {
	return "/api/v1/pbs-servers/" + pbsID + "/tasks/" + segment
}

func pbsTaskStopTarget(pbsID, segment string) string {
	return "/api/v1/pbs-servers/" + pbsID + "/tasks/" + segment + "/stop"
}

func pbsTaskLogTarget(pbsID, segment string) string {
	return "/api/v1/pbs-servers/" + pbsID + "/tasks/" + segment + "/log"
}

// browserEncodeURIComponent reproduces the browser function the SPA calls on a UPID
// before it puts one in a path (frontend/src/features/backup/api/backup-queries.ts).
//
// url.PathEscape is NOT the same function and cannot stand in for it: PathEscape
// leaves ":" and "@" unescaped because they are legal in a path segment, which
// is exactly the two characters a UPID is full of. Using it here would send a
// target with no escapes in it at all and the defect would not reproduce.
func browserEncodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		case strings.IndexByte("-_.!~*'()", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// TestPBSTaskRoutesReachPBSAsTheTaskTheCallerMeant is the end-to-end proof for
// both PBS task routes.
//
// Each case names a UPID, encodes it the way the SPA does, drives the real
// router into the real handler, and asserts on the bytes the PBS side receives.
// The want is url.PathEscape of the UPID because that is what the client emits
// once it holds the real value — colons and "@" left alone, which is precisely
// what PBS's own UI sends.
func TestPBSTaskRoutesReachPBSAsTheTaskTheCallerMeant(t *testing.T) {
	h := newPBSUPIDHarness(t)

	upids := []string{
		pbsUPIDSample,
		// Verify and a prune job on a plain datastore: different worker
		// types, the same nine colons, and — on the second — a different
		// realm, so the "@" is exercised twice over. (A prune job's worker id
		// is the bare store name; a manual prune's is "<store>:<ns>", which
		// escapes.)
		"UPID:pbs-01:00001234:0000ABCD:00000000:66F00001:verify:datastore01:root@pam:",
		"UPID:pbs-01:00009ABC:0000CAFE:00000000:66F00003:prunejob:datastore01:backup@pbs:",
		// The shapes most PBS tasks actually carry. PBS writes the worker id
		// through escape_id (proxmox-schema src/upid.rs), which turns every
		// byte outside [A-Za-z0-9_.], and a leading ".", into "\xNN": a
		// backup's "<store>:<type>/<id>"
		// becomes "datastore01\x3avm-100", a verification job's
		// "<store>:<job id>" escapes its colon and the id's dash, and a GC on
		// a dashed datastore escapes the dash. encodeURIComponent sends each
		// backslash as "%5C", the handler decodes it back, and the client has
		// to pass it — refusing a backslash answered 400 for all three.
		`UPID:pbs-01:0000ABCD:00012345:0000001D:66F00004:backup:datastore01\x3avm-100:root@pam:`,
		`UPID:pbs-01:0000ABCE:00012346:0000001E:66F00005:verificationjob:datastore01\x3av\x2d0001:root@pam:`,
		`UPID:pbs-01:0000ABCF:00012347:0000001F:66F00006:garbage_collection:datastore\x2d01:root@pam:`,
	}

	for _, upid := range upids {
		segment := browserEncodeURIComponent(upid)

		t.Run("status/"+upid, func(t *testing.T) {
			got := h.send(t, pbsTaskStatusTarget(h.pbsID.String(), segment))
			want := "/api2/json/nodes/localhost/tasks/" + url.PathEscape(upid) + "/status"
			if got != want {
				t.Errorf("PBS was asked for %q,\n                 want %q\n"+
					"— the task whose status is reported is not the task named", got, want)
			}
		})

		t.Run("log/"+upid, func(t *testing.T) {
			got := h.send(t, pbsTaskLogTarget(h.pbsID.String(), segment))
			want := "/api2/json/nodes/localhost/tasks/" + url.PathEscape(upid) + "/log?start=0&limit=5000"
			if got != want {
				t.Errorf("PBS was asked for %q,\n                 want %q\n"+
					"— the task whose log is fetched is not the task named", got, want)
			}
		})
	}
}

// A caller that names start or limit pages the log as PBS's read_task_log does,
// each sent as given and nothing more (PBS counts lines from 1, limit 0 reads to
// the end, a limit left out is its 50), and is answered PBS's total.
func TestPBSTaskLogPagesAsTheCallerAsks(t *testing.T) {
	t.Parallel()
	mirror := pbsTaskLogMirror(t)
	log := "/api2/json/nodes/localhost/tasks/" + url.PathEscape(pbsUPIDSample) + "/log"
	for _, tt := range []struct{ query, wantTarget string }{
		{"?start=1&limit=0", log + "?limit=0&start=1"},
		{"?start=5001", log + "?start=5001"},
	} {
		h := newPBSHarness(t)
		h.mount(http.MethodGet, "/tasks/:upid/log", mirror, h.handler.GetTaskLog)
		// read_task_log's answer (src/api2/node/tasks.rs): total beside data.
		h.answer(http.MethodGet, "/log", pbsAnswer{status: http.StatusOK,
			body: `{"data":[{"n":5001,"t":"TASK OK"}],"total":5001,"success":1}`})

		status, body := h.call(t, http.MethodGet, "/tasks/"+browserEncodeURIComponent(pbsUPIDSample)+"/log"+tt.query, "")
		if status != http.StatusOK || !jsonEqual(body, `{"items":[{"n":5001,"t":"TASK OK"}],"total":5001}`) {
			t.Fatalf("%s: %d %s", tt.query, status, body)
		}
		if target := h.capture.only(t); target != tt.wantTarget {
			t.Errorf("%s: PBS was asked for %q, want %q", tt.query, target, tt.wantTarget)
		}
	}
}

// A log line and an exit status are the worker's text, read at view:backup: a
// token, a password and a URL's userinfo in them come back as "(set)".
func TestPBSTaskTextKeepsNoCredential(t *testing.T) {
	t.Parallel()
	const probe = "PROBE-PBS-TASK-SECRET"
	h := newPBSHarness(t)
	h.mount(http.MethodGet, "/tasks/:upid/log", pbsTaskLogMirror(t), h.handler.GetTaskLog)
	h.mount(http.MethodGet, "/tasks/:upid", pbsTaskUPIDMirror(t), h.handler.GetTaskStatus)
	h.answer(http.MethodGet, "/log", pbsAnswer{status: http.StatusOK,
		body: `{"data":[{"n":1,"t":"could not notify via target 'gotify01': token=` + probe + `"},` +
			`{"n":2,"t":"fetch https://u:` + probe + `@s3.example.com/b: 403"},{"n":3,"t":"upload 42.00% of store01:ct/100"}],"total":3}`})
	h.answer(http.MethodGet, "/status", pbsAnswer{status: http.StatusOK,
		body: `{"data":{"upid":"` + pbsUPIDSample + `","status":"stopped","exitstatus":"ERROR: password=` + probe + `","type":"gc","starttime":1}}`})

	upid := browserEncodeURIComponent(pbsUPIDSample)
	status, body := h.call(t, http.MethodGet, "/tasks/"+upid+"/log", "")
	wantLog := `{"items":[{"n":1,"t":"could not notify via target 'gotify01' (set)"},` +
		`{"n":2,"t":"fetch https://(set)@s3.example.com/b: 403"},{"n":3,"t":"upload 42.00% of store01:ct/100"}],"total":3}`
	if status != http.StatusOK || !jsonEqual(body, wantLog) {
		t.Errorf("log: %d %s, want %s", status, body, wantLog)
	}
	status, body = h.call(t, http.MethodGet, "/tasks/"+upid, "")
	if status != http.StatusOK || strings.Contains(body, probe) || !strings.Contains(body, "ERROR: password=(set)") {
		t.Errorf("status: %d %s", status, body)
	}
}

// A realm sync's log lists the directory's users, and PBS names a preview's worker as a
// sync's, so the log needs manage:access too; view:backup alone is refused before PBS is asked.
func TestPBSRealmSyncLogNeedsManageAccess(t *testing.T) {
	t.Parallel()
	const upid = "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:realm-sync:realm01:root@pam:"
	for _, tt := range []struct {
		grants []string
		want   int
	}{
		{[]string{"view:backup"}, http.StatusForbidden},
		{[]string{"view:backup", "manage:access"}, http.StatusOK},
	} {
		h := newPBSHarness(t)
		h.engine = newGrantEngine(tt.grants...)
		h.mount(http.MethodGet, "/tasks/:upid/log", pbsTaskLogMirror(t), h.handler.GetTaskLog)
		h.answer(http.MethodGet, "/log", pbsAnswer{status: http.StatusOK,
			body: `{"data":[{"n":1,"t":"creating user 'user01@realm01'"}],"total":1}`})
		status, body := h.call(t, http.MethodGet, "/tasks/"+browserEncodeURIComponent(upid)+"/log", "")
		if status != tt.want || (tt.want != http.StatusOK && len(h.capture.received()) != 0) {
			t.Errorf("%v: %d %s after %v, want %d", tt.grants, status, body, h.capture.received(), tt.want)
		}
	}
}

// test_status goes to PBS as test-status=1, only when true, whichever way the log is read,
// and PBS's active comes back beside the lines; without it the answer has no active.
func TestPBSTaskLogTestStatus(t *testing.T) {
	t.Parallel()
	mirror := pbsTaskLogMirror(t)
	log := "/api2/json/nodes/localhost/tasks/" + url.PathEscape(pbsUPIDSample) + "/log"
	for _, tt := range []struct{ query, wantTarget, wantBody string }{
		{"?test_status=true", log + "?start=0&limit=5000&test-status=1",
			`{"items":[{"n":1,"t":"verifying"}],"total":1,"active":true}`},
		{"?start=1&test_status=true", log + "?start=1&test-status=1",
			`{"items":[{"n":1,"t":"verifying"}],"total":1,"active":true}`},
		{"?test_status=false", log + "?start=0&limit=5000", `{"items":[{"n":1,"t":"verifying"}],"total":1}`},
	} {
		h := newPBSHarness(t)
		h.mount(http.MethodGet, "/tasks/:upid/log", mirror, h.handler.GetTaskLog)
		// read_task_log (src/api2/node/tasks.rs): active beside data only for test-status.
		body := `{"data":[{"n":1,"t":"verifying"}],"total":1,"success":1}`
		if strings.Contains(tt.wantTarget, "test-status") {
			body = `{"data":[{"n":1,"t":"verifying"}],"total":1,"success":1,"active":true}`
		}
		h.answer(http.MethodGet, "/log", pbsAnswer{status: http.StatusOK, body: body})

		status, got := h.call(t, http.MethodGet, "/tasks/"+browserEncodeURIComponent(pbsUPIDSample)+"/log"+tt.query, "")
		if status != http.StatusOK || !jsonEqual(got, tt.wantBody) {
			t.Fatalf("%s: %d %s, want %s", tt.query, status, got, tt.wantBody)
		}
		if target := h.capture.only(t); target != tt.wantTarget {
			t.Errorf("%s: PBS was asked for %q, want %q", tt.query, target, tt.wantTarget)
		}
	}
}

// TestPBSTaskUPIDDecodeRefusesWhatItNowMakesReachable: decoded, "A%2F.." carries a real
// slash, so the PBSClient guard must refuse it; each case starts with a letter to pass the
// route's pattern, which cannot see through an escape. Nothing may reach PBS: a dot piece
// between backslashes is refused (a normalising proxy reads it as a path), a backslash
// alone, in most real UPIDs, is not.
func TestPBSTaskUPIDDecodeRefusesWhatItNowMakesReachable(t *testing.T) {
	h := newPBSUPIDHarness(t)

	tests := []struct {
		name string
		// segment is the last path segment, written exactly as it goes on the
		// wire.
		segment string
	}{
		// "A/../../status" once decoded: a slash no real PBS UPID contains,
		// since escape_id writes every "/" in a worker id as "-".
		{"traversal through an encoded slash", "A%2F..%2F..%2Fstatus"},
		{"a single encoded separator", "A%2Fb"},
		{"a dot piece between encoded backslashes", "A%5C..%5Cstatus"},
		// A control byte no catalogued pattern can see: the rule matches the
		// value as it arrives, where "%0A" is three ordinary characters.
		{"encoded newline", "A%0Ab"},
		{"encoded NUL", "A%00b"},
		// A malformed escape is refused rather than guessed at: the contract is
		// that a path parameter is percent-encoded, so "%zz" is a bad request.
		{"malformed escape", "A%zzb"},
	}

	for _, tt := range tests {
		for _, route := range []struct {
			kind   string
			target func(pbsID, segment string) string
		}{
			{"status", pbsTaskStatusTarget},
			{"log", pbsTaskLogTarget},
			{"stop", pbsTaskStopTarget},
		} {
			t.Run(tt.name+"/"+route.kind, func(t *testing.T) {
				h.capture.reset()

				resp, err := h.app.Test(pbsUPIDRawRequest(route.target(h.pbsID.String(), tt.segment)))
				if err != nil {
					t.Fatalf("app.Test: %v", err)
				}
				defer func() { _ = resp.Body.Close() }()
				// 400 specifically, not "any error": a 404 would mean the route
				// stopped matching, which would refuse every case here for a
				// reason that has nothing to do with the guard under test.
				if resp.StatusCode != fiber.StatusBadRequest {
					t.Errorf("status = %d, want 400 — the value must be refused by a guard, not by the router",
						resp.StatusCode)
				}
				if sent := h.capture.seen(); len(sent) != 0 {
					t.Errorf("the request reached PBS as %q; it must be refused before it is sent", sent)
				}
			})
		}
	}

	// The control, without which a mistyped target above would refuse every
	// case for the wrong reason and the whole table would still pass.
	t.Run("control: a real UPID still gets through", func(t *testing.T) {
		segment := browserEncodeURIComponent(pbsUPIDSample)
		if got := h.send(t, pbsTaskStatusTarget(h.pbsID.String(), segment)); got == "" {
			t.Error("the control status request made no PBS call")
		}
		if got := h.send(t, pbsTaskLogTarget(h.pbsID.String(), segment)); got == "" {
			t.Error("the control log request made no PBS call")
		}
	})
}

// pbsUPIDRawRequest builds a request whose target goes out on the wire byte for
// byte.
//
// httptest.NewRequest cannot express the malformed-escape case: it runs
// url.Parse on the target and PANICS on "A%zzb" — "invalid URL escape". Setting
// URL.Opaque is what gets past that, because URL.RequestURI returns Opaque
// verbatim when it is set, and httputil.DumpRequest (which is how fiber's
// App.Test produces the request line) asks for exactly that. A real client can
// send such a target and fasthttp accepts it, so the case has to be reachable
// here too.
func pbsUPIDRawRequest(target string) *http.Request {
	method := http.MethodGet
	if strings.HasSuffix(target, "/stop") {
		method = http.MethodPost
	}
	return &http.Request{
		Method:     method,
		URL:        &url.URL{Opaque: target},
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
		Body:       http.NoBody,
		Host:       "nexara.example.com",
	}
}
