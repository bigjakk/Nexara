package rolling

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
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/nodemember"
	"github.com/bigjakk/nexara/internal/proxmox"
	sshpkg "github.com/bigjakk/nexara/internal/ssh"
)

// memberDB is a db.DBTX that answers the node-membership lookup from members
// (or with lookErr), records every write by its sqlc name, and answers
// FailRollingUpdateNode with zero rows — "already terminal" — so failNode
// stops there instead of failing the whole job, which is not what these tests
// are about. With audits set it also records the audit rows and task rows the
// engine writes and accepts the two CRS markers. Anything else fails the test.
type memberDB struct {
	t        *testing.T
	cluster  uuid.UUID
	members  []string
	lookErr  error
	audits   bool
	mu       sync.Mutex
	asked    []string
	failures []string   // the reason of each FailRollingUpdateNode
	rows     []auditRow // each InsertAuditLog, when audits is set
	tasks    []string   // each InsertTaskHistory's "upid task_type", when audits is set

	// accept answers each write it names with that many rows and records it
	// in writes.
	accept  map[string]int64
	writes  []string
	values  []string // "Name=first argument" for each accepted write, beside writes
	reasons []string // its second argument when a string or bytes, beside writes
	// rowFor answers each single-row query it names with that value's fields,
	// or, for a func([]any) pgx.Row, with what it returns for the query's
	// arguments.
	rowFor map[string]any
	// jobStatus, when set, answers GetRollingUpdateJob with a job in it.
	jobStatus string
	// rowsFor answers each query it names with those rows, each one's columns
	// in order, and keeps the query's arguments in queried.
	rowsFor map[string][][]any
	queried map[string][]any
	// drs, when set, answers GetDRSConfig.
	drs *db.DrsConfig
	// clusterErr, when set, answers GetCluster: the engine cannot build a client.
	clusterErr error
	// ssh, when set, answers NodeSSHConfig's three lookups.
	ssh *sshAnswers
}

// fakeRows is a result set: each row's columns, in order.
type fakeRows struct {
	rows [][]any
	next int
}

func (r *fakeRows) Next() bool { r.next++; return r.next <= len(r.rows) }

func (r *fakeRows) Scan(dest ...any) error {
	row := r.rows[r.next-1]
	if len(row) != len(dest) {
		return fmt.Errorf("%d columns for %d destinations", len(row), len(dest))
	}
	for i, d := range dest {
		reflect.ValueOf(d).Elem().Set(reflect.ValueOf(row[i]))
	}
	return nil
}

func (*fakeRows) Close()                                       {}
func (*fakeRows) Err() error                                   { return nil }
func (*fakeRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (*fakeRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (*fakeRows) Values() ([]any, error)                       { return nil, nil }
func (*fakeRows) RawValues() [][]byte                          { return nil }
func (*fakeRows) TypeMap() *pgtype.Map                         { return nil }
func (*fakeRows) Conn() *pgx.Conn                              { return nil }

// engineOn returns an engine on d, a client of a stub Proxmox that answers
// with handler (every request a 500 when it is nil), and what the stub was sent.
func engineOn(t *testing.T, d *memberDB, handler http.HandlerFunc) (*Orchestrator, *proxmox.Client, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if handler == nil {
			http.Error(w, "unexpected", http.StatusInternalServerError)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	o := NewOrchestrator(context.Background(), db.New(d), "", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	// No test here has an SSH server: a node whose settings resolve logs in.
	o.sshProbe = func(context.Context, sshpkg.Config) error { return nil }
	return o, client, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

type auditRow struct {
	resourceType, resourceID, action string
	details                          map[string]any
}

var sqlcQueryName = regexp.MustCompile(`-- name: (\w+)`)

func queryName(sql string) string {
	if m := sqlcQueryName.FindStringSubmatch(sql); m != nil {
		return m[1]
	}
	return sql
}

func (d *memberDB) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	name := queryName(sql)
	if n, ok := d.accept[name]; ok {
		d.mu.Lock()
		d.writes = append(d.writes, name)
		var first, second any
		if len(args) > 1 {
			second = args[1]
		}
		if len(args) > 0 {
			first = args[0]
		}
		d.values = append(d.values, fmt.Sprintf("%s=%v", name, first))
		reason, _ := second.(string)
		if b, ok := second.([]byte); ok {
			reason = string(b)
		}
		d.reasons = append(d.reasons, reason)
		d.mu.Unlock()
		return pgconn.NewCommandTag(fmt.Sprintf("UPDATE %d", n)), nil
	}
	switch {
	case name == "FailRollingUpdateNode":
		reason, _ := args[1].(string)
		d.mu.Lock()
		d.failures = append(d.failures, reason)
		d.mu.Unlock()
		return pgconn.NewCommandTag("UPDATE 0"), nil
	case d.audits && name == "InsertAuditLog":
		row := auditRow{details: map[string]any{}}
		row.resourceType, _ = args[2].(string)
		row.resourceID, _ = args[3].(string)
		row.action, _ = args[4].(string)
		raw, _ := args[5].(json.RawMessage)
		_ = json.Unmarshal(raw, &row.details)
		d.mu.Lock()
		d.rows = append(d.rows, row)
		d.mu.Unlock()
	case d.audits && (name == "SetJobNativeCRSPaused" || name == "ClearJobNativeCRSPaused"):
	default:
		d.t.Errorf("unexpected write %s", name)
		return pgconn.CommandTag{}, errors.New("unexpected")
	}
	return pgconn.NewCommandTag("UPDATE 1"), nil
}

func (d *memberDB) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	name := queryName(sql)
	rows, ok := d.rowsFor[name]
	if !ok {
		d.t.Errorf("unexpected query %s", name)
		return nil, errors.New("unexpected")
	}
	d.mu.Lock()
	if d.queried == nil {
		d.queried = map[string][]any{}
	}
	d.queried[name] = args
	d.mu.Unlock()
	return &fakeRows{rows: rows}, nil
}

func (d *memberDB) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if v, ok := d.rowFor[queryName(sql)]; ok {
		if answer, ok := v.(func([]any) pgx.Row); ok {
			return answer(args)
		}
		return structRow{v}
	}
	switch name := queryName(sql); {
	case name == "GetRollingUpdateJob" && d.jobStatus != "":
		id, _ := args[0].(uuid.UUID)
		return structRow{db.RollingUpdateJob{ID: id, ClusterID: d.cluster, Status: d.jobStatus}}
	case name == "GetCluster" && d.clusterErr != nil:
		return rowErr{d.clusterErr}
	case name == "GetDRSConfig" && d.drs != nil:
		return structRow{*d.drs}
	case d.ssh != nil && slices.Contains(sshLookups, name):
		return d.ssh.row(d.cluster, name, args)
	case d.audits && name == "InsertTaskHistory":
		upid, _ := args[2].(string)
		taskType, _ := args[6].(string)
		d.mu.Lock()
		d.tasks = append(d.tasks, upid+" "+taskType)
		d.mu.Unlock()
		return structRow{db.TaskHistory{}}
	case name != "GetNodeByClusterAndName":
		d.t.Errorf("unexpected query row %s", name)
		return rowErr{errors.New("unexpected")}
	}
	cluster, _ := args[0].(uuid.UUID)
	node, _ := args[1].(string)
	d.mu.Lock()
	d.asked = append(d.asked, cluster.String()+"/"+node)
	d.mu.Unlock()
	switch {
	case d.lookErr != nil:
		return rowErr{d.lookErr}
	case cluster == d.cluster && slices.Contains(d.members, node):
		return rowErr{}
	}
	return rowErr{pgx.ErrNoRows}
}

// rowErr is a row that scans nothing and answers err.
type rowErr struct{ err error }

func (r rowErr) Scan(...any) error { return r.err }

// structRow scans the fields of v, a generated model, in order: the order sqlc
// scans a SELECT * row of its table in.
type structRow struct{ v any }

func (r structRow) Scan(dest ...any) error {
	rv := reflect.ValueOf(r.v)
	if rv.NumField() != len(dest) {
		return fmt.Errorf("%d columns for the %d fields of %T", len(dest), rv.NumField(), r.v)
	}
	for i, d := range dest {
		reflect.ValueOf(d).Elem().Set(rv.Field(i))
	}
	return nil
}

// columnsOf returns the fields of v, a generated model, in order: a rowsFor row
// of a SELECT * of its table.
func columnsOf(v any) []any {
	rv := reflect.ValueOf(v)
	cols := make([]any, rv.NumField())
	for i := range cols {
		cols[i] = rv.Field(i).Interface()
	}
	return cols
}

// rowsOf returns the audit rows the engine wrote for resourceType.
func (d *memberDB) rowsOf(resourceType string) []auditRow {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []auditRow
	for _, r := range d.rows {
		if r.resourceType == resourceType {
			out = append(out, r)
		}
	}
	return out
}

// TestNodeSteps_ANodeTheClusterDoesNotHoldIsNeverSentToProxmox: a rolling
// job's nodes are what the caller named at creation, and every step sends the
// name to Proxmox as /nodes/{node}/…, which pveproxy resolves and dials
// whatever it names. startNode (a pending node's first step), advanceNode
// (every automatic step after it) and ConfirmUpgrade (the step an operator
// confirms) send nothing for a node the cluster does not hold, and fail it
// with the reason; a failed lookup sends nothing and fails nothing, leaving
// the node for the next tick.
func TestNodeSteps_ANodeTheClusterDoesNotHoldIsNeverSentToProxmox(t *testing.T) {
	cluster := uuid.New()
	const stranger = "192.0.2.10"
	wantReason := "not one of this cluster's nodes; it was not contacted"

	type run func(t *testing.T, o *Orchestrator, client *proxmox.Client, job db.RollingUpdateJob, node db.RollingUpdateNode)
	entries := map[string]run{
		"startNode, pending": func(_ *testing.T, o *Orchestrator, c *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
			n.Step = "pending"
			o.startNode(context.Background(), c, j, n)
		},
	}
	entries["ConfirmUpgrade, awaiting_upgrade with a reboot"] = func(t *testing.T, o *Orchestrator, _ *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
		// Confirming builds its own client — from the cluster row, which this
		// database fails the test for reading — and sends the node to the
		// drain check and the reboot. Its error is what the handler maps to
		// 409 (a stranger) or 500 (a failed lookup), so its type is pinned.
		n.Step = "awaiting_upgrade"
		j.Status, j.RebootAfterUpdate = "running", true
		err := o.ConfirmUpgrade(context.Background(), j, n)
		lookupFailed := strings.HasSuffix(t.Name(), "a_failed_lookup")
		if got := errors.As(err, new(*nodemember.LookupError)); got != lookupFailed ||
			(!lookupFailed && !errors.As(err, new(*nodemember.NotMemberError))) {
			t.Errorf("ConfirmUpgrade = %#v, want a *nodemember.%s", err,
				map[bool]string{true: "LookupError", false: "NotMemberError"}[lookupFailed])
		}
	}
	for _, step := range []string{"draining", "upgrading", "rebooting", "health_check", "restoring"} {
		entries["advanceNode, "+step] = func(_ *testing.T, o *Orchestrator, c *proxmox.Client, j db.RollingUpdateJob, n db.RollingUpdateNode) {
			n.Step = step
			o.advanceNode(context.Background(), c, j, n)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(entries)) {
		for _, tt := range []struct {
			label        string
			lookErr      error
			wantFailures []string
		}{
			{label: "a stranger", wantFailures: []string{wantReason}},
			{label: "a failed lookup", lookErr: errors.New("connection refused")},
		} {
			t.Run(name+": "+tt.label, func(t *testing.T) {
				var requests []string
				var mu sync.Mutex
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					requests = append(requests, r.Method+" "+r.URL.Path)
					mu.Unlock()
					http.Error(w, "unexpected", http.StatusInternalServerError)
				}))
				defer srv.Close()
				client, err := proxmox.NewClient(proxmox.ClientConfig{BaseURL: srv.URL, TokenID: "nexara@pve!api", TokenSecret: "secret"})
				if err != nil {
					t.Fatal(err)
				}

				d := &memberDB{t: t, cluster: cluster, members: []string{"pve-01"}, lookErr: tt.lookErr}
				o := NewOrchestrator(context.Background(), db.New(d), "", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
				job := db.RollingUpdateJob{ID: uuid.New(), ClusterID: cluster}
				node := db.RollingUpdateNode{ID: uuid.New(), JobID: job.ID, NodeName: stranger}

				entries[name](t, o, client, job, node)

				mu.Lock()
				defer mu.Unlock()
				if len(requests) != 0 {
					t.Errorf("sent %v to Proxmox for a node it could not confirm", requests)
				}
				if want := []string{cluster.String() + "/" + stranger}; !slices.Equal(d.asked, want) {
					t.Errorf("asked %v, want %v", d.asked, want)
				}
				if !slices.Equal(d.failures, tt.wantFailures) {
					t.Errorf("failed the node with %q, want %q", d.failures, tt.wantFailures)
				}
			})
		}
	}

	// A member passes the gate; nothing else is asked or written.
	d := &memberDB{t: t, cluster: cluster, members: []string{"pve-01"}}
	o := NewOrchestrator(context.Background(), db.New(d), "", slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	if err := o.requireDialableNode(context.Background(), db.RollingUpdateJob{ClusterID: cluster}, db.RollingUpdateNode{NodeName: "pve-01"}); err != nil {
		t.Errorf("a member was refused: %v", err)
	}
	if len(d.failures) != 0 {
		t.Errorf("a member failed the node: %q", d.failures)
	}
}
