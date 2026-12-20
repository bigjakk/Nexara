package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// runningTaskStart is when Proxmox says runningTask started.
const runningTaskStart = 1700000000

// runningTask answers the handler's read of a task from Proxmox: one the node
// runs, of the type its UPID names.
func runningTask(_ fiber.Ctx, _ uuid.UUID, node, upid string) (*proxmox.TaskStatus, error) {
	return &proxmox.TaskStatus{Status: "running", Type: strings.Split(upid, ":")[5], UPID: upid, Node: node,
		StartTime: runningTaskStart}, nil
}

// taskInsertDBTX answers InsertFiledTaskHistory with a row and records the
// arguments the insert was handed, and holds every node as a member — or, with
// members set, those alone. onRecord answers TaskUPIDOnRecord, and
// insertConflicts makes the insert find its UPID taken. With task set it is
// that task's row too: GetTaskByUpid answers it, and UpdateTaskHistory counts
// its writes and updates one row — or, with missed, none, after which
// GetTaskByUpid answers reread, or fails with rereadErr. With readErr the read
// before any write fails. audits counts the audit rows written, and details
// keeps the last one's.
type taskInsertDBTX struct {
	args            []any
	task            *db.TaskHistory
	updates         int
	missed          bool
	reread          *db.TaskHistory
	rereadErr       error
	readErr         error
	members         []string
	onRecord        bool
	insertConflicts bool
	audits          int
	details         map[string]any
}

func (d *taskInsertDBTX) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if d.task != nil && strings.Contains(sql, "-- name: UpdateTaskHistory :execrows") {
		d.updates++
		if d.missed {
			return pgconn.NewCommandTag("UPDATE 0"), nil
		}
		return pgconn.NewCommandTag("UPDATE 1"), nil
	}
	if strings.Contains(sql, "-- name: InsertAuditLog :exec") {
		d.audits++
		_ = json.Unmarshal(args[5].(json.RawMessage), &d.details)
		return pgconn.NewCommandTag("INSERT 0 1"), nil
	}
	return pgconn.CommandTag{}, errCaptured
}

func (*taskInsertDBTX) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errCaptured
}

func (d *taskInsertDBTX) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	if d.task != nil && strings.Contains(sql, "-- name: GetTaskByUpid :one") {
		switch {
		case d.updates == 0 && d.readErr != nil:
			return failRow{err: d.readErr}
		case d.updates == 0:
		case d.rereadErr != nil:
			return failRow{err: d.rereadErr}
		case d.reread != nil:
			return replayRow{row: *d.reread}
		}
		return replayRow{row: *d.task}
	}
	if strings.Contains(sql, "-- name: GetNodeByClusterAndName :one") {
		// The node is one of the cluster's; Create checks before it inserts.
		if d.members != nil && !slices.Contains(d.members, fmt.Sprint(args[1])) {
			return failRow{err: pgx.ErrNoRows}
		}
		return replayRow{row: db.Node{Name: "pve-01"}}
	}
	if strings.Contains(sql, "-- name: TaskUPIDOnRecord :one") {
		return replayRow{row: struct{ OnRecord bool }{d.onRecord}}
	}
	if !strings.Contains(sql, "-- name: InsertFiledTaskHistory :one") {
		return failRow{err: errCaptured}
	}
	if d.insertConflicts {
		return failRow{err: pgx.ErrNoRows}
	}
	d.args = args
	return replayRow{row: db.TaskHistory{ID: uuid.New()}}
}

// TestTaskCreateFilesAnEmptyStatusAsRunning drives the real Create with the
// status omitted, sent EMPTY and set, and checks each is filed (the insert
// writes running itself).
//
// Before the registry the handler substituted "running" for an empty status
// as well as an absent one. The declaration's Default covers the absent case,
// but a Default never applies to a key the caller sent, so an explicit "" has
// to be accepted by the handler as running.
func TestTaskCreateFilesAnEmptyStatusAsRunning(t *testing.T) {
	clusterID := uuid.New()
	mirror := compiledMirror(t, apischema.Properties{
		"task_cluster_id": {Type: apischema.String, Alias: "cluster_id", Format: "uuid"},
		"upid":            {Type: apischema.String, MaxLength: apischema.Ptr(512)},
		"description":     {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(512)},
		"status":          {Type: apischema.String, Optional: true, Default: "running", Enum: []string{"", "running"}},
		"node": {Type: apischema.String, Optional: true, Pattern: apischema.Rule("node-name-or-empty"),
			MaxLength: apischema.Ptr(63)},
		"task_type": {Type: apischema.String, Optional: true, MaxLength: apischema.Ptr(128)},
	})

	for _, tt := range []struct {
		name string
		// status is the JSON member the body carries for it, if any.
		status string
	}{
		{"omitted", ``},
		{"empty", `,"status":""`},
		{"set", `,"status":"running"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dbtx := &taskInsertDBTX{}
			handler := NewTaskHandler(db.New(dbtx), nil, 0)
			handler.taskStatus = runningTask
			handler.taskStatus = runningTask
			var seen *apischema.Params
			app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
			app.Use(func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.New())
				c.Locals("rbac_engine", clusterGrantEngine{"manage", "task", clusterID})
				return c.Next()
			})
			app.Post("/tasks", withRequestParams(t, mirror, nil, func(c fiber.Ctx, p *apischema.Params) error {
				seen = p
				return handler.Create(c, p)
			}))

			body := `{"cluster_id":"` + clusterID.String() + `","upid":"UPID:pve-01:0000A:qmstart::root@pam:",` +
				`"description":"start guest","node":"pve-01","task_type":"qmstart"` + tt.status + `}`
			req := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(body))
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			respBody, _ := io.ReadAll(resp.Body)

			if seen == nil {
				t.Fatalf("precondition: the handler never ran (%d %s)", resp.StatusCode, respBody)
			}
			if supplied := seen.Has("status"); supplied != (tt.status != "") {
				t.Fatalf("precondition: status reached the handler as supplied=%v, want %v", supplied, tt.status != "")
			}
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("status = %d (%s), want 201", resp.StatusCode, respBody)
			}
			if dbtx.args == nil {
				t.Fatal("the insert never ran")
			}
		})
	}
}

// A task is filed once, running, under a node of the body's cluster — the
// UPID's own, whether the body names one or not — and the filing is audited.
func TestTaskCreateRefusesWhatIsNotANewRunningTaskOfTheCluster(t *testing.T) {
	t.Parallel()
	clusterID := uuid.New()
	mirror := compiledMirror(t, apischema.Properties{
		"task_cluster_id": {Type: apischema.String, Alias: "cluster_id", Format: "uuid"},
		"upid":            {Type: apischema.String},
		"description":     {Type: apischema.String, Optional: true},
		"status":          {Type: apischema.String, Optional: true},
		"node":            {Type: apischema.String, Optional: true},
		"task_type":       {Type: apischema.String, Optional: true},
	})
	noSuchTask := func(fiber.Ctx, uuid.UUID, string, string) (*proxmox.TaskStatus, error) {
		return nil, &proxmox.APIError{StatusCode: http.StatusBadRequest, Fields: map[string]string{"upid": "no such task"}}
	}
	unreadable := func(fiber.Ctx, uuid.UUID, string, string) (*proxmox.TaskStatus, error) {
		return nil, proxmox.ErrConnectionFailed
	}
	for _, tt := range []struct {
		name, upid, body string
		dbtx             taskInsertDBTX
		status           func(fiber.Ctx, uuid.UUID, string, string) (*proxmox.TaskStatus, error)
		want, audits     int
	}{
		{"a new running task", "", `,"node":"pve-01","task_type":"forged","description":"forged too"`, taskInsertDBTX{}, nil,
			http.StatusCreated, 1},
		{"a status but running", "", `,"status":"failed"`, taskInsertDBTX{}, nil, http.StatusBadRequest, 0},
		{"a UPID on record", "", ``, taskInsertDBTX{onRecord: true}, nil, http.StatusConflict, 0},
		{"a UPID already filed", "", ``, taskInsertDBTX{insertConflicts: true}, nil, http.StatusConflict, 0},
		{"another cluster's node, the body naming none", "", ``, taskInsertDBTX{members: []string{"pve-02"}}, nil,
			http.StatusNotFound, 0},
		{"a UPID that names no node", "UPID::0000A:0001:66000001:qmcreate:105:root@pam:", ``, taskInsertDBTX{}, nil,
			http.StatusBadRequest, 0},
		// A node of the cluster's name, but another cluster's task.
		{"a task Proxmox does not run there", "", ``, taskInsertDBTX{}, noSuchTask, http.StatusBadRequest, 0},
		{"Proxmox unreadable", "", ``, taskInsertDBTX{}, unreadable, http.StatusBadGateway, 0},
	} {
		dbtx := tt.dbtx
		handler := NewTaskHandler(db.New(&dbtx), nil, 0)
		handler.taskStatus = runningTask
		if tt.status != nil {
			handler.taskStatus = tt.status
		}
		upid := "UPID:pve-01:0000A:0001:66000001:qmcreate:105:root@pam:"
		if tt.upid != "" {
			upid = tt.upid
		}
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error {
			c.Locals("user_id", uuid.New())
			c.Locals("rbac_engine", clusterGrantEngine{"manage", "task", clusterID})
			return c.Next()
		})
		app.Post("/tasks", withRequestParams(t, mirror, nil, handler.Create))
		req := httptest.NewRequest(http.MethodPost, "/tasks", strings.NewReader(`{"cluster_id":"`+clusterID.String()+
			`","upid":"`+upid+`"`+tt.body+`}`))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tt.want || dbtx.audits != tt.audits {
			t.Errorf("%s: status %d, %d audit rows; want %d, %d", tt.name, resp.StatusCode, dbtx.audits, tt.want, tt.audits)
		}
		// Filed with the type and start Proxmox reports, not the body's, and the
		// body's description in the audit entry, as the caller's, not as the task's.
		if tt.want == http.StatusCreated && (!slices.Contains(dbtx.args, any("qmcreate")) ||
			!slices.ContainsFunc(dbtx.args, func(a any) bool { at, ok := a.(time.Time); return ok && at.Unix() == runningTaskStart }) ||
			slices.Contains(dbtx.args, any("forged")) || slices.Contains(dbtx.args, any("forged too")) ||
			dbtx.details["description_set"] != true || slices.Contains(slices.Collect(maps.Values(dbtx.details)), any("forged too"))) {
			t.Errorf("%s: the insert was handed %v, the audit entry %v; want Proxmox's type, qmcreate, "+
				"description_set and never the description's text, and Proxmox's start", tt.name, dbtx.args, dbtx.details)
		}
	}
}

// A finished task's outcome, and a task the collector recorded from Proxmox,
// are the collector's: a guest's History starts where its lifecycle tasks say,
// so PUT /api/v1/tasks/:upid may only report a running task Nexara recorded
// still running — its progress — and never its end.
func TestTaskUpdateWritesOnlyARunningNexaraTask(t *testing.T) {
	t.Parallel()
	clusterID := uuid.New()
	mirror := compiledMirror(t, apischema.Properties{
		"upid":        {Type: apischema.String, MaxLength: apischema.Ptr(512)},
		"status":      {Type: apischema.String, Optional: true},
		"exit_status": {Type: apischema.String, Optional: true},
		"progress":    {Type: apischema.Number, Optional: true},
		"finished_at": {Type: apischema.String, Optional: true},
	})
	caller := uuid.New()
	for _, tt := range []struct {
		status, source, body string
		owner                uuid.UUID
		want                 int
		// missed: the write matched no row, and the re-read finds reread or rereadErr.
		missed    bool
		reread    *db.TaskHistory
		rereadErr error
	}{
		{"running", "filed", `{"progress":40}`, caller, http.StatusOK, false, nil, nil},
		{"completed", "filed", `{"progress":40}`, caller, http.StatusConflict, false, nil, nil},
		{"running", "filed", `{"status":"failed"}`, caller, http.StatusBadRequest, false, nil, nil},
		{"running", "filed", `{"finished_at":"2026-01-01T00:00:00Z"}`, caller, http.StatusBadRequest, false, nil, nil},
		// Only the caller's own filing: not a task Nexara or Proxmox recorded, nor another user's.
		{"running", "nexara", `{"progress":40}`, caller, http.StatusForbidden, false, nil, nil},
		{"running", "proxmox", `{"progress":40}`, caller, http.StatusForbidden, false, nil, nil},
		{"running", "filed", `{"exit_status":"forged"}`, uuid.New(), http.StatusForbidden, false, nil, nil},
		// The write found no running filing of the caller's: taken over, finished, or could not tell.
		{"running", "filed", `{"progress":40}`, caller, http.StatusForbidden, true,
			&db.TaskHistory{Status: "running", Source: "nexara", UserID: uuid.New()}, nil},
		{"running", "filed", `{"progress":40}`, caller, http.StatusConflict, true,
			&db.TaskHistory{Status: "completed", Source: "filed", UserID: caller}, nil},
		{"running", "filed", `{"progress":40}`, caller, http.StatusServiceUnavailable, true, nil, errors.New("db down")},
	} {
		dbtx := &taskInsertDBTX{task: &db.TaskHistory{ClusterID: clusterID, Status: tt.status, Source: tt.source, UserID: tt.owner},
			missed: tt.missed, reread: tt.reread, rereadErr: tt.rereadErr}
		handler := NewTaskHandler(db.New(dbtx), nil, 0)
		handler.taskStatus = runningTask
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error {
			c.Locals("user_id", caller)
			c.Locals("rbac_engine", clusterGrantEngine{"manage", "task", clusterID})
			return c.Next()
		})
		app.Put("/tasks/:upid", withRequestParams(t, mirror, []string{"upid"}, handler.Update))
		req := httptest.NewRequest(http.MethodPut, "/tasks/UPID:pve-01:0000A:qmcreate:100:root@pam:",
			strings.NewReader(tt.body))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tt.want || (dbtx.updates == 1) != (tt.want == http.StatusOK || tt.missed) {
			t.Errorf("a %s %s task, %s: status %d after %d writes, want %d", tt.status, tt.source, tt.body,
				resp.StatusCode, dbtx.updates, tt.want)
		}
	}
}

// PUT /tasks/:upid answers 404 for a task it has no row of (a UPID naming no
// node has none), and for a PBS task, which has no cluster to gate on and whose
// routes are its server's, even to a caller who may manage every task. A read
// that could not answer is 503.
func TestTaskUpdateKnowsNoPBSTask(t *testing.T) {
	t.Parallel()
	caller := uuid.New()
	pbsTask := db.TaskHistory{Status: "running", Source: "filed", UserID: caller,
		PbsServerID: pgtype.UUID{Bytes: uuid.New(), Valid: true}}
	mirror := compiledMirror(t, apischema.Properties{
		"upid":        {Type: apischema.String, MaxLength: apischema.Ptr(512)},
		"status":      {Type: apischema.String, Optional: true},
		"exit_status": {Type: apischema.String, Optional: true},
		"progress":    {Type: apischema.Number, Optional: true},
		"finished_at": {Type: apischema.String, Optional: true},
	})
	const pbsUPID = "UPID:pbs-01:0000A:0001:0002:6500AAAA:verify:datastore01:alice@pbs:"
	for _, tt := range []struct {
		name, upid string
		readErr    error
		want       int
	}{
		{"a PBS task", pbsUPID, nil, http.StatusNotFound},
		{"no such task", pbsUPID, pgx.ErrNoRows, http.StatusNotFound},
		{"a read that failed", pbsUPID, errors.New("db down"), http.StatusServiceUnavailable},
		// Postgres refuses a NUL with an error, not "no row": never asked.
		{"a UPID naming no node", "UPID:pve%0001:0000A:0001:0002:6500AAAA:qmstart:100:root@pam:",
			errors.New("SQLSTATE 22021"), http.StatusNotFound},
	} {
		dbtx := &taskInsertDBTX{task: &pbsTask, readErr: tt.readErr}
		handler := NewTaskHandler(db.New(dbtx), nil, 0)
		app := fiber.New(fiber.Config{ErrorHandler: testErrorHandler})
		app.Use(func(c fiber.Ctx) error {
			c.Locals("user_id", caller)
			// Grants the zero cluster a PBS row reads as, which is what the 404 must not rely on.
			c.Locals("rbac_engine", clusterGrantEngine{"manage", "task", uuid.Nil})
			return c.Next()
		})
		app.Put("/tasks/:upid", withRequestParams(t, mirror, []string{"upid"}, handler.Update))
		req := httptest.NewRequest(http.MethodPut, "/tasks/"+tt.upid, strings.NewReader(`{}`))
		req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tt.want || dbtx.updates != 0 {
			t.Errorf("%s: status %d after %d writes, want %d and none", tt.name, resp.StatusCode, dbtx.updates, tt.want)
		}
	}
}
