package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// instanceWideVeeamViewer is a caller who holds view:veeam on the whole install,
// which the run listing reads from the permission engine's list.
type instanceWideVeeamViewer struct{ *stubRBACEngine }

func (*instanceWideVeeamViewer) LoadUserPermissions(context.Context, uuid.UUID) (*auth.UserPermissions, error) {
	return &auth.UserPermissions{Permissions: []auth.ScopedPermission{
		{Action: "view", Resource: "veeam", ScopeType: "global"},
	}}, nil
}

// A job's History lists its own runs, which only the listing can promise on a
// busy server: it cuts at the newest few hundred runs of every job. So a job
// named in the request reaches the query as that job, and none as every run.
func TestVeeamRunListIsNarrowedToTheJobNamed(t *testing.T) {
	t.Parallel()
	server, job := uuid.New(), uuid.New()
	for _, tt := range []struct {
		name, query string
		want        pgtype.UUID
	}{
		{"a job named", "?job_id=" + job.String(), pgtype.UUID{Bytes: job, Valid: true}},
		{"no job named", "", pgtype.UUID{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dbtx := &backupRunDBTX{
				lookups: map[string]any{"GetVeeamServer": db.VeeamServer{ID: server}},
				lists:   map[string][]any{"ListVeeamClustersByServer": nil, "ListVeeamSessionsByServer": nil},
			}
			e := declaredEndpoint(t, fiber.MethodGet, veeamScope+"/:id/sessions")
			e.Handler = handlers.NewVeeamHandler(db.New(dbtx), "", nil).ListSessions
			viewer := func(c fiber.Ctx) error {
				c.Locals("user_id", uuid.MustParse(testUserID))
				c.Locals("rbac_engine", &instanceWideVeeamViewer{&stubRBACEngine{}})
				asSession(c)
				return c.Next()
			}
			app := newRegistryApp(t, viewer, e)

			status, env := send(t, app, authedRequest(fiber.MethodGet, "/api/v1/veeam-servers/"+server.String()+"/sessions"+tt.query))

			if status != http.StatusOK {
				t.Fatalf("answered %d (%q), want 200", status, env.Message)
			}
			args := dbtx.queried["ListVeeamSessionsByServer"]
			if len(args) < 3 || args[2] != tt.want {
				t.Errorf("the listing asked for the job %v, want %v", args, tt.want)
			}
		})
	}
}

// oneClusterVeeamCaller holds view:veeam and execute:veeam on one cluster only.
type oneClusterVeeamCaller struct {
	*stubRBACEngine
	cluster uuid.UUID
}

func (e *oneClusterVeeamCaller) LoadUserPermissions(context.Context, uuid.UUID) (*auth.UserPermissions, error) {
	return &auth.UserPermissions{Permissions: []auth.ScopedPermission{
		{Action: "view", Resource: "veeam", ScopeType: "cluster", ScopeID: e.cluster.String()},
		{Action: "execute", Resource: "veeam", ScopeType: "cluster", ScopeID: e.cluster.String()},
	}}, nil
}

// One Veeam server protecting two clusters: a caller scoped to the first sees
// only its job, and asking to start the other cluster's job is a 404 — the
// leak this attribution exists to close, through the real routes and handlers.
func TestVeeamJobOfAnotherClusterIsNeitherListedNorStartable(t *testing.T) {
	t.Parallel()
	server, clusterA, clusterB := uuid.New(), uuid.New(), uuid.New()
	refA, refB := uuid.New(), uuid.New()
	jobA, jobB, jobUnplaced := uuid.New(), uuid.New(), uuid.New()
	mapped := []any{
		db.VeeamCluster{ID: refA, VeeamServerID: server, ClusterID: pgtype.UUID{Bytes: clusterA, Valid: true}},
		db.VeeamCluster{ID: refB, VeeamServerID: server, ClusterID: pgtype.UUID{Bytes: clusterB, Valid: true}},
	}
	type ref struct{ ID uuid.UUID }
	caller := func(c fiber.Ctx) error {
		c.Locals("user_id", uuid.MustParse(testUserID))
		c.Locals("rbac_engine", &oneClusterVeeamCaller{&stubRBACEngine{}, clusterA})
		asSession(c)
		return c.Next()
	}

	listDB := &backupRunDBTX{
		lookups: map[string]any{"GetVeeamServer": db.VeeamServer{ID: server}},
		lists: map[string][]any{"ListVeeamClustersByServer": mapped, "ListVeeamJobsByServer": {
			db.ListVeeamJobsByServerRow{VeeamID: jobA, Name: "job-a", VeeamClusterRefs: []uuid.UUID{refA}},
			db.ListVeeamJobsByServerRow{VeeamID: jobB, Name: "job-b", VeeamClusterRefs: []uuid.UUID{refB}},
			// A guest Nexara could not place: listed, but with no cluster_id,
			// which is what the UI offers the job's control on.
			db.ListVeeamJobsByServerRow{VeeamID: jobUnplaced, Name: "job-unplaced", VeeamClusterRefs: []uuid.UUID{refA}, ClustersUnresolved: true},
		}},
	}
	list := declaredEndpoint(t, fiber.MethodGet, veeamScope+"/:id/jobs")
	list.Handler = handlers.NewVeeamHandler(db.New(listDB), "", nil).ListJobs
	resp, err := newRegistryApp(t, caller, list).Test(authedRequest(fiber.MethodGet, "/api/v1/veeam-servers/"+server.String()+"/jobs"))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	var listed struct {
		Items []struct {
			Name      string     `json:"name"`
			ClusterID *uuid.UUID `json:"cluster_id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(body, &listed)
	got := map[string]*uuid.UUID{}
	for _, j := range listed.Items {
		got[j.Name] = j.ClusterID
	}
	if want := map[string]*uuid.UUID{"job-a": &clusterA, "job-unplaced": nil}; resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("job listing answered %d %s, want 200 with job-a on its cluster and job-unplaced on none", resp.StatusCode, body)
	}

	startDB := &backupRunDBTX{
		lookups: map[string]any{"GetVeeamServer": db.VeeamServer{ID: server}, "GetVeeamJobByVeeamID": db.VeeamJob{VeeamID: jobB, Name: "job-b"}},
		lists:   map[string][]any{"ListVeeamClustersByServer": mapped, "ListVeeamJobClusterRefs": {ref{refB}}},
	}
	start := declaredEndpoint(t, fiber.MethodPost, veeamScope+"/:id/jobs/:job_id/start")
	start.Handler = handlers.NewVeeamHandler(db.New(startDB), "", nil).StartJob
	status, env := send(t, newRegistryApp(t, caller, start),
		authedRequest(fiber.MethodPost, "/api/v1/veeam-servers/"+server.String()+"/jobs/"+jobB.String()+"/start"))
	if status != http.StatusNotFound {
		t.Errorf("starting the other cluster's job answered %d (%q), want 404", status, env.Message)
	}
}

// A job that reached two clusters, seen by a caller scoped to one of them: the
// job and its runs are listed, but starting it, reading a run's log and the
// run's message all need every cluster the job reached.
func TestVeeamSharedJobNeedsEveryClusterItReached(t *testing.T) {
	t.Parallel()
	server, clusterA, clusterB := uuid.New(), uuid.New(), uuid.New()
	refA, refB, job, run := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	type ref struct{ ID uuid.UUID }
	mapped := []any{
		db.VeeamCluster{ID: refA, VeeamServerID: server, ClusterID: pgtype.UUID{Bytes: clusterA, Valid: true}},
		db.VeeamCluster{ID: refB, VeeamServerID: server, ClusterID: pgtype.UUID{Bytes: clusterB, Valid: true}},
	}
	jobPath := pgtype.UUID{Bytes: job, Valid: true}
	lookups := map[string]any{
		"GetVeeamServer":           db.VeeamServer{ID: server},
		"GetVeeamJobByVeeamID":     db.VeeamJob{VeeamID: job, Name: "job-shared"},
		"GetVeeamSessionByVeeamID": db.VeeamSession{VeeamID: run, JobVeeamID: jobPath},
	}
	lists := map[string][]any{
		"ListVeeamClustersByServer": mapped,
		"ListVeeamJobClusterRefs":   {ref{refA}, ref{refB}},
		"ListVeeamSessionsByServer": {db.ListVeeamSessionsByServerRow{
			VeeamID: run, JobVeeamID: jobPath, ResultMessage: "linux02 failed", VeeamClusterRefs: []uuid.UUID{refA, refB},
		}},
	}
	caller := func(c fiber.Ctx) error {
		c.Locals("user_id", uuid.MustParse(testUserID))
		c.Locals("rbac_engine", &oneClusterVeeamCaller{&stubRBACEngine{}, clusterA})
		asSession(c)
		return c.Next()
	}
	base := "/api/v1/veeam-servers/" + server.String()
	for _, tt := range []struct {
		name, method, route, target string
		handler                     func(*handlers.VeeamHandler) Handler
		wantStatus                  int
	}{
		{"start the job", fiber.MethodPost, veeamScope + "/:id/jobs/:job_id/start", base + "/jobs/" + job.String() + "/start",
			func(h *handlers.VeeamHandler) Handler { return h.StartJob }, http.StatusForbidden},
		{"read a run's log", fiber.MethodGet, veeamScope + "/:id/sessions/:session_id/logs", base + "/sessions/" + run.String() + "/logs",
			func(h *handlers.VeeamHandler) Handler { return h.GetSessionLogs }, http.StatusForbidden},
		{"list the runs", fiber.MethodGet, veeamScope + "/:id/sessions", base + "/sessions",
			func(h *handlers.VeeamHandler) Handler { return h.ListSessions }, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dbtx := &backupRunDBTX{lookups: lookups, lists: lists}
			e := declaredEndpoint(t, tt.method, tt.route)
			e.Handler = tt.handler(handlers.NewVeeamHandler(db.New(dbtx), "", nil))
			resp, err := newRegistryApp(t, caller, e).Test(authedRequest(tt.method, tt.target))
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("answered %d %s, want %d", resp.StatusCode, body, tt.wantStatus)
			}
			if strings.Contains(string(body), "linux02 failed") {
				t.Errorf("the run's message reached a caller who cannot see every cluster: %s", body)
			}
		})
	}
}

// A pin of a backup object to a guest is filed under the object's own cluster,
// the one its manage:veeam was checked on, so an auditor scoped to that
// cluster sees it. Filed under none, only an install-wide reader could.
func TestVeeamGuestPinIsAuditedOnItsCluster(t *testing.T) {
	t.Parallel()
	server, clusterA, refA, object := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	dbtx := &backupRunDBTX{
		lookups: map[string]any{
			"GetVeeamServer":            db.VeeamServer{ID: server, ProductVersion: "13.0.1.1071", LicenseEdition: "Enterprise"},
			"GetVeeamBackupObject":      db.VeeamBackupObject{ID: object, VeeamServerID: server, Name: "linux01", VeeamClusterRef: pgtype.UUID{Bytes: refA, Valid: true}},
			"GetVMByClusterAndVmid":     db.Vm{ClusterID: clusterA, Vmid: 101, Name: "linux01"},
			"SetVeeamBackupObjectGuest": db.VeeamBackupObject{ID: object, VeeamServerID: server, Name: "linux01", MatchMethod: "manual"},
		},
		lists: map[string][]any{"ListVeeamClustersByServer": {
			db.VeeamCluster{ID: refA, VeeamServerID: server, ClusterID: pgtype.UUID{Bytes: clusterA, Valid: true}},
		}},
	}
	e := declaredEndpoint(t, fiber.MethodPut, veeamScope+"/:id/backup-objects/:object_id/guest")
	e.Handler = handlers.NewVeeamHandler(db.New(dbtx), "", nil).MapBackupObjectGuest
	caller := stubAuthWith(&stubRBACEngine{
		grants: map[string]bool{"manage:veeam@" + clusterA.String(): true},
		listed: []auth.ScopedPermission{{Action: "view", Resource: "veeam", ScopeType: "cluster", ScopeID: clusterA.String()}},
	})
	req := authedRequest(fiber.MethodPut, "/api/v1/veeam-servers/"+server.String()+"/backup-objects/"+object.String()+"/guest")
	req.Body = io.NopCloser(strings.NewReader(`{"cluster_id":"` + clusterA.String() + `","vmid":101}`))
	req.Header.Set("Content-Type", "application/json")
	status, env := send(t, newRegistryApp(t, caller, e), req)
	if status != http.StatusOK {
		t.Fatalf("the pin answered %d (%q), want 200", status, env.Message)
	}
	audits := dbtx.decodedAudits(t)
	if len(audits) != 1 || audits[0].action != "veeam_object_mapped" || audits[0].cluster != (pgtype.UUID{Bytes: clusterA, Valid: true}) {
		t.Fatalf("audit rows = %+v, want one veeam_object_mapped filed under the object's cluster %s", audits, clusterA)
	}
	// The server's build and licence are install-wide reads; this row reaches the cluster's auditors.
	if strings.Contains(audits[0].raw, "13.0.1.1071") || strings.Contains(audits[0].raw, "Enterprise") {
		t.Errorf("the pin's audit details carry the server's build or licence: %s", audits[0].raw)
	}
}
