package api

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// POST /cluster/backup answers null, not the id it gave the job, so a create
// names the job itself — the caller's id, or one made as Proxmox's GUI makes
// them — sends it, and files its row under it, with no list read around it.
// The job's options reach Proxmox's form under their own names.
func TestCreateBackupJobAuditsTheIDItSent(t *testing.T) {
	t.Parallel()
	generated := regexp.MustCompile(`^backup-[0-9a-f]{8}-[0-9a-f]{4}$`)
	options := map[string][]string{
		"notification-mode": {"none"}, "notes-template": {`{{guestname}}\n{{vmid}}`}, "prune-backups": {"keep-last=3"},
		"fleecing": {"enabled=1,storage=local-lvm"}, "performance": {"max-workers=8"}, "bwlimit": {"0"}, "zstd": {"2"},
		"repeat-missed": {"1"}, "pbs-change-detection-mode": {"data"},
		"exclude-path": {"/tmp/hz", "/var/log/hz"}, "ionice": {"5"}, "lockwait": {"30"}, "stopwait": {"0"}, "pigz": {"2"},
		"stdexcludes": {"0"}, "protected": {"1"}, "remove": {"0"}, "stop": {"1"},
	}
	for _, tt := range []struct{ name, body, wantID string }{
		{"the caller's id, with every option", `{"schedule":"sat 02:00","storage":"store01","all":1,"job_id":"nightly-db",` +
			`"notification-mode":"none","notes-template":"{{guestname}}\\n{{vmid}}","prune-backups":"keep-last=3",` +
			`"fleecing":"enabled=1,storage=local-lvm","performance":"max-workers=8","bwlimit":0,"zstd":2,"repeat-missed":1,` +
			`"pbs-change-detection-mode":"data","exclude-path":["/tmp/hz","/var/log/hz"],"ionice":5,"lockwait":30,` +
			`"stopwait":0,"pigz":2,"stdexcludes":false,"protected":true,"remove":false,"stop":true}`, "nightly-db"},
		{"an id made for it", `{"schedule":"sat 02:00","storage":"store01","all":1}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{}
			app, dbtx := newBackupJobApp(t, pve, fiber.MethodPost, clusterScope+"/backup-jobs",
				(*handlers.BackupHandler).CreateBackupJob)
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup-jobs"), strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			var answer struct{ ID string }
			if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d (%v), want 200 with the job's id", resp.StatusCode, err)
			}

			created := pve.createdForms()
			if len(created) != 1 {
				t.Fatalf("the create reached Proxmox %d times, want exactly once", len(created))
			}
			sent := created[0].Get("id")
			if tt.wantID != "" && sent != tt.wantID || tt.wantID == "" && !generated.MatchString(sent) {
				t.Errorf("sent id = %q, want %q", sent, cmp.Or(tt.wantID, generated.String()))
			}
			if tt.wantID != "" {
				for key, want := range options {
					if got := created[0][key]; !slices.Equal(got, want) {
						t.Errorf("form %s = %q, want %q", key, got, want)
					}
				}
			}
			rows := dbtx.decodedAudits(t)
			if len(rows) != 1 {
				t.Fatalf("the create wrote %d audit rows, want exactly 1", len(rows))
			}
			got := rows[0]
			if !got.cluster.Valid || uuid.UUID(got.cluster.Bytes) != uuid.MustParse(testClusterID) ||
				got.resourceType != "backup" || got.resourceID != sent || got.action != "backup_job_created" ||
				got.details["job_id"] != sent || answer.ID != sent {
				t.Errorf("row is (%v, %q, %q, %q, %s) and the answer names %q, want (%s, backup, %s, backup_job_created) with job_id %[3]s",
					got.cluster, got.resourceType, got.resourceID, got.action, got.raw, answer.ID, testClusterID, sent)
			}
		})
	}
}

// The rows of a job's change and removal name it in details as well as in the
// resource id, which is also the shape of a guest's VMID and a node's name: the
// job's History tells its rows from theirs by that and the action. A change's
// delete list reaches Proxmox's form.
func TestBackupJobChangeRowsNameTheJob(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		method, body, action string
		handler              func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error
	}{
		{fiber.MethodPut, `{"enabled":0,"delete":["bwlimit"]}`, "backup_job_updated", (*handlers.BackupHandler).UpdateBackupJob},
		{fiber.MethodDelete, ``, "backup_job_deleted", (*handlers.BackupHandler).DeleteBackupJob},
	} {
		t.Run(tt.action, func(t *testing.T) {
			t.Parallel()
			puts := make(chan url.Values, 1)
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api2/json/cluster/backup/"+backupRunJobID {
					return false
				}
				if r.Method == http.MethodPut && r.ParseForm() == nil {
					puts <- r.PostForm
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":null}`))
				return true
			}}
			path := clusterScope + "/backup-jobs/:job_id"
			app, dbtx := newBackupAppAs(t, pve, grantsOf("manage:backup", "delete:backup", "manage:cluster", "execute:vm", "execute:container"),
				tt.method, path, tt.handler)

			req := httptest.NewRequest(tt.method, backupRoute(path), strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}

			rows := dbtx.decodedAudits(t)
			if len(rows) != 1 || rows[0].action != tt.action || rows[0].resourceID != backupRunJobID ||
				rows[0].details["job_id"] != backupRunJobID {
				t.Errorf("audit rows are %+v, want one %s row for %s naming it as job_id", rows, tt.action, backupRunJobID)
			}
			if tt.method == fiber.MethodPut {
				select {
				case form := <-puts:
					if form.Get("delete") != "bwlimit" || form.Get("enabled") != "0" {
						t.Errorf("update form = %v, want enabled=0 and delete=bwlimit", form)
					}
				default:
					t.Error("the update reached Proxmox with no form")
				}
			}
		})
	}
}

// A job's delete records what the job was, read before the delete, and never
// its comment, which is free text a Viewer may not read.
func TestBackupJobDeleteRowSaysWhatTheJobWas(t *testing.T) {
	t.Parallel()
	pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/api2/json/cluster/backup/"+backupRunJobID {
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"data":{"id":"` + backupRunJobID + `","schedule":"sun 01:00","storage":"store01",` +
				`"mode":"snapshot","pool":"pool01","enabled":0,"comment":"sentinel-comment"}}`))
			return true
		}
		_, _ = w.Write([]byte(`{"data":null}`))
		return true
	}}
	path := clusterScope + "/backup-jobs/:job_id"
	app, dbtx := newBackupAppAs(t, pve, grantsOf("delete:backup"), fiber.MethodDelete, path, (*handlers.BackupHandler).DeleteBackupJob)
	req := httptest.NewRequest(fiber.MethodDelete, backupRoute(path), nil)
	req.Header.Set("X-Test-User", "yes")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	_ = resp.Body.Close()
	rows := dbtx.decodedAudits(t)
	want := map[string]any{"job_id": backupRunJobID, "schedule": "sun 01:00", "storage": "store01", "mode": "snapshot",
		"selection": "pool pool01", "enabled": false}
	if resp.StatusCode != http.StatusOK || len(rows) != 1 || !reflect.DeepEqual(rows[0].details, want) {
		t.Errorf("status %d, rows %+v; want one row with details %v", resp.StatusCode, rows, want)
	}
}

// A job write or a one-off backup that can make vzdump delete backups is held
// by the handler itself to handlers.BackupPrunePermission (delete:backup). The
// caller holds manage:backup, which passes the route, and is refused for want of it.
func TestBackupJobPruningIsHeldToThePrunePermission(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, method, path, body string
		handler                  func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error
		prunes                   bool
	}{
		// The dialog's create: its runs prune by vzdump's remove=1 and the storage's retention.
		{"a create naming neither remove nor a retention", fiber.MethodPost, clusterScope + "/backup-jobs",
			`{"schedule":"sat 02:00","storage":"store01","all":1}`, (*handlers.BackupHandler).CreateBackupJob, true},
		{"a create that prunes", fiber.MethodPost, clusterScope + "/backup-jobs", `{"remove":true}`,
			(*handlers.BackupHandler).CreateBackupJob, true},
		{"a change that clears the retention", fiber.MethodPut, clusterScope + "/backup-jobs/:job_id",
			`{"delete":["prune-backups"]}`, (*handlers.BackupHandler).UpdateBackupJob, true},
		{"a create that keeps every backup", fiber.MethodPost, clusterScope + "/backup-jobs",
			`{"prune-backups":"keep-all=1"}`, (*handlers.BackupHandler).CreateBackupJob, false},
		{"a backup now that prunes", fiber.MethodPost, clusterScope + "/backup",
			`{"vmid":"101","node":"pve-01","prune-backups":"keep-last=3"}`, (*handlers.BackupHandler).TriggerBackup, true},
		{"a backup now without remove", fiber.MethodPost, clusterScope + "/backup",
			`{"vmid":"101","node":"pve-01","storage":"store01"}`, (*handlers.BackupHandler).TriggerBackup, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{job: `{}`}
			dbtx, auth := newPVEStack(t, pve, grantsOf("view:backup", "manage:backup", "execute:vm", "execute:container"))
			e := declaredEndpoint(t, tt.method, tt.path)
			e.Permissions = clusterCheck("view", "backup")
			backup := handlers.NewBackupHandler(db.New(dbtx), backupRunEncKey, nil)
			e.Handler = func(c fiber.Ctx, p *apischema.Params) error { return tt.handler(backup, c, p) }
			req := jsonRequest(tt.method, backupRoute(tt.path), tt.body)
			req.Header.Set("X-Test-User", "yes")
			status, env := send(t, newRegistryApp(t, auth, e), req)
			if tt.prunes && (status != fiber.StatusForbidden || !strings.Contains(env.Message, handlers.BackupPrunePermission)) {
				t.Errorf("status %d (%q), want 403 naming %s", status, env.Message, handlers.BackupPrunePermission)
			}
			if !tt.prunes && (status != fiber.StatusOK || len(pve.createdForms()) != 1) {
				t.Errorf("status %d (%q), want the create made", status, env.Message)
			}
		})
	}
}

// Each of these is refused by the handler itself, past a route gate lowered to view:backup, to
// what the request needs beyond manage:backup: stop needs manage:node, stop or suspend mode,
// or none (vzdump.conf's may be either), execute on the guests' kind, a stored job that
// prunes (Run now, or any change to it) delete:backup. A stop-only backup prunes nothing,
// and a pool with exclude is a 400.
func TestBackupHandlerHoldsWhatTheRequestNeeds(t *testing.T) {
	t.Parallel()
	const (
		now   = "/backup"
		jobs  = "/backup-jobs/:job_id"
		prune = `{"id":"backup-1a2b3c4d","remove":1}`
		keeps = `{"id":"backup-1a2b3c4d","mode":"snapshot","prune-backups":"keep-all=1"}`
	)
	tests := []struct {
		name, method, path, body, job string
		handler                       func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error
		grants                        []string
		status                        int
		names                         string // the permission the 403 names
	}{
		{"stop needs manage:node", fiber.MethodPost, now, `{"node":"pve-01","stop":true}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup", "delete:backup"}, fiber.StatusForbidden, "manage:node"},
		{"stop alone prunes nothing", fiber.MethodPost, now, `{"node":"pve-01","stop":true}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup", "manage:node"}, fiber.StatusOK, ""},
		{"stop mode needs execute on the kind", fiber.MethodPost, now, `{"node":"pve-01","pool":"pool01","mode":"stop","remove":false}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup"}, fiber.StatusForbidden, "execute:vm"},
		{"an omitted mode needs execute on the kind", fiber.MethodPost, now, `{"node":"pve-01","pool":"pool01","remove":false}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup"}, fiber.StatusForbidden, "execute:vm"},
		{"snapshot mode asks no execute", fiber.MethodPost, now, `{"node":"pve-01","pool":"pool01","mode":"snapshot","remove":false}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup"}, fiber.StatusConflict, ""}, // past the checks: vzdump's "OK"
		{"a pool with exclude", fiber.MethodPost, now, `{"node":"pve-01","pool":"pool01","exclude":"101"}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup", "delete:backup"}, fiber.StatusBadRequest, ""},
		{"nothing named", fiber.MethodPost, now, `{"node":"pve-01"}`, "",
			(*handlers.BackupHandler).TriggerBackup, []string{"manage:backup", "delete:backup"}, fiber.StatusBadRequest, ""},
		{"run now of a job that prunes", fiber.MethodPost, jobs + "/run", ``, prune,
			(*handlers.BackupHandler).RunBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "delete:backup"},
		{"run now of a job that stops", fiber.MethodPost, jobs + "/run", ``, `{"id":"backup-1a2b3c4d","stop":1,"prune-backups":"keep-all=1"}`,
			(*handlers.BackupHandler).RunBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "manage:node"},
		{"a comment edit of a job that prunes", fiber.MethodPut, jobs, `{"comment":"nightly"}`, prune,
			(*handlers.BackupHandler).UpdateBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "delete:backup"},
		{"run now of a stop-mode job", fiber.MethodPost, jobs + "/run", ``, `{"id":"backup-1a2b3c4d","mode":"stop","prune-backups":"keep-all=1"}`,
			(*handlers.BackupHandler).RunBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "execute:vm"},
		{"a create in stop mode", fiber.MethodPost, "/backup-jobs", `{"mode":"stop","all":1,"prune-backups":"keep-all=1"}`, "",
			(*handlers.BackupHandler).CreateBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "execute:vm"},
		{"a change to suspend mode", fiber.MethodPut, jobs, `{"mode":"suspend"}`, keeps,
			(*handlers.BackupHandler).UpdateBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "execute:vm"},
		// The merged job keeps all, so only the body's own remove=true shows that it prunes.
		{"a body alone that turns remove on", fiber.MethodPut, jobs, `{"remove":true}`, keeps,
			(*handlers.BackupHandler).UpdateBackupJob, []string{"manage:backup"}, fiber.StatusForbidden, "delete:backup"},
		{"a comment edit of a job that keeps all", fiber.MethodPut, jobs, `{"comment":"nightly"}`, keeps,
			(*handlers.BackupHandler).UpdateBackupJob, []string{"manage:backup"}, fiber.StatusOK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{job: tt.job, replies: map[string]string{"pve-01": `"OK"`}, nodes: `[]`}
			if tt.job == "" {
				pve.job = `{}`
			}
			dbtx, auth := newPVEStack(t, pve, grantsOf(append([]string{"view:backup"}, tt.grants...)...))
			e := declaredEndpoint(t, tt.method, clusterScope+tt.path)
			e.Permissions = clusterCheck("view", "backup")
			backup := handlers.NewBackupHandler(db.New(dbtx), backupRunEncKey, nil)
			e.Handler = func(c fiber.Ctx, p *apischema.Params) error { return tt.handler(backup, c, p) }
			req := jsonRequest(tt.method, backupRoute(clusterScope+tt.path), tt.body)
			req.Header.Set("X-Test-User", "yes")
			status, env := send(t, newRegistryApp(t, auth, e), req)
			if status != tt.status || (tt.names != "" && !strings.Contains(env.Message, tt.names)) {
				t.Errorf("status %d (%q), want %d naming %q", status, env.Message, tt.status, tt.names)
			}
		})
	}
}

// A storage's own prune-backups is what vzdump prunes by when a backup names no
// retention, so setting one that keeps less than everything needs delete:backup.
func TestStorageRetentionThatPrunesNeedsDeleteBackup(t *testing.T) {
	t.Parallel()
	dbtx, auth := newPVEStack(t, &backupRunPVE{job: `{}`}, grantsOf("manage:storage"))
	e := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/storage")
	storage := handlers.NewStorageHandler(db.New(dbtx), backupRunEncKey, nil)
	e.Handler = func(c fiber.Ctx, p *apischema.Params) error { return storage.Create(c, p) }
	req := jsonRequest(fiber.MethodPost, backupRoute(clusterScope+"/storage"),
		`{"storage":"store01","type":"dir","params":{"path":"/srv/store01","prune-backups":"keep-last=3"}}`)
	req.Header.Set("X-Test-User", "yes")
	status, env := send(t, newRegistryApp(t, auth, e), req)
	if status != fiber.StatusForbidden || !strings.Contains(env.Message, "delete:backup") {
		t.Errorf("status %d (%q), want 403 naming delete:backup", status, env.Message)
	}
}

// A backup's bandwidth limit, I/O priority or performance options need manage:cluster,
// as Proxmox asks Sys.Modify on / for them: set on a backup run now or a job, cleared
// from a job, or stored on the job Run now starts. Nothing reaches Proxmox's write.
func TestBackupTuningNeedsManageCluster(t *testing.T) {
	t.Parallel()
	jobPath, run := clusterScope+"/backup-jobs/:job_id", clusterScope+"/backup-jobs/:job_id/run"
	for _, tt := range []struct {
		name, method, path, body string
		handler                  func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error
	}{
		{"a backup run now with a bandwidth limit", fiber.MethodPost, clusterScope + "/backup",
			`{"vmid":"101","node":"pve-01","mode":"snapshot","bwlimit":1000}`, (*handlers.BackupHandler).TriggerBackup},
		{"a job created with an I/O priority", fiber.MethodPost, clusterScope + "/backup-jobs",
			`{"schedule":"sat 02:00","storage":"store01","all":1,"mode":"snapshot","ionice":5}`, (*handlers.BackupHandler).CreateBackupJob},
		{"a job's performance options cleared", fiber.MethodPut, jobPath, `{"delete":["performance"]}`, (*handlers.BackupHandler).UpdateBackupJob},
		{"Run now of a job with a bandwidth limit", fiber.MethodPost, run, ``, (*handlers.BackupHandler).RunBackupJob},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var wrote atomic.Bool
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method != http.MethodGet {
					wrote.Store(true)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":{"id":"` + backupRunJobID + `","mode":"snapshot","storage":"store01","all":1,"bwlimit":1000}}`))
				return true
			}}
			app, _ := newBackupAppAs(t, pve, grantsOf("manage:backup", "delete:backup", "execute:vm", "execute:container"),
				tt.method, tt.path, tt.handler)
			status, body := sendAs(t, app, tt.method, backupRoute(tt.path), tt.body)
			if status != fiber.StatusForbidden || !strings.Contains(string(body), "manage:cluster") || wrote.Load() {
				t.Errorf("answered %d %s, wrote to Proxmox %t; want 403 naming manage:cluster, nothing written", status, body, wrote.Load())
			}
		})
	}
}
