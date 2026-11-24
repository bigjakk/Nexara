package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

const (
	restoreStopUPID    = "UPID:pve-02:0000A1B2:00C0FFEE:66F1A2B3:qmstop:101:user@pam!test:"
	restoreRestoreUPID = "UPID:pve-02:0000A1B3:00C0FFEF:66F1A2B4:qmrestore:101:user@pam!test:"
	// restoreStorages lists a pbs storage on another server first, then the
	// requested server's datastore01 as one storage per node, and its datastore02.
	restoreStorages = `[{"storage":"store01","type":"pbs","server":"pbs02.example.com","datastore":"datastore01"},` +
		`{"storage":"store02","type":"pbs","server":"pbs01.example.com","datastore":"datastore01","nodes":"pve-02"},` +
		`{"storage":"store04","type":"pbs","server":"pbs01.example.com","datastore":"datastore01","nodes":"pve-01"},` +
		`{"storage":"store03","type":"pbs","server":"pbs01.example.com","datastore":"datastore02"}]`
	// restoreOtherServerOnly is one pbs storage, which the second Nexara PBS server
	// the test knows of owns; restoreAliasOnly is one nothing but its being the only
	// candidate ties to the requested server.
	restoreOtherServerOnly = `[{"storage":"store01","type":"pbs","server":"pbs02.example.com","datastore":"datastore01"}]`
	restoreAliasOnly       = `[{"storage":"store05","type":"pbs","server":"pbs-alias.example.com","datastore":"datastore01"}]`
	// restoreHangs makes the storage list never answer. The others answer it
	// as restoreStorages does, and then: the guest's stop task fails; the
	// guest is listed running once after its stop task ended (HA stops it a
	// round later); the container's stop is refused because it is not running.
	restoreHangs        = "hangs"
	restoreStopFails    = "stop fails"
	restoreHAStop       = "ha stop"
	restoreCTNotRunning = "ct not running"
)

// A restore reads the snapshot through the Proxmox storage that points at the
// requested PBS server and datastore on the node it runs on, and decides that
// before it stops anything; the stop it makes over an existing guest is a task
// of its own. The matching rules are in TestRestoreStorage (handlers).
func TestRestoreReadsThroughTheRequestedServersStorage(t *testing.T) {
	t.Parallel()

	const (
		storageGet = "GET /api2/json/storage"
		stopPost   = "POST /api2/json/nodes/pve-02/qemu/101/status/stop"
		stopPoll   = "GET /api2/json/nodes/pve-02/tasks/" + restoreStopUPID + "/status"
		listed     = "GET /api2/json/nodes/pve-02/qemu" // the guest's status after its stop
		restore    = "POST /api2/json/nodes/pve-02/qemu"
	)
	both := grantsOf("manage:backup", "view:backup")
	withExec := grantsOf("manage:backup", "view:backup", "execute:vm")
	// force overwrites the guest, so it needs delete on the archive's kind as well.
	withDel := grantsOf("manage:backup", "view:backup", "delete:vm")
	withExecDel := grantsOf("manage:backup", "view:backup", "execute:vm", "delete:vm")
	otherCluster := "5c4b3a29-1817-4615-9413-0000000000aa"
	tests := []struct {
		name    string
		grants  map[string]bool
		storage string
		force   bool
		status  int
		calls   []string
		from    string // the storage the archive is read through; empty when refused
		by      string // how it was tied to the server
		start   bool   // start_after_restore, sent as Proxmox's own "start"
		ct      bool   // backup_type ct
		guest   string // the existing guest's type; qemu when empty
		stopped bool   // the existing guest's row says stopped
	}{
		{"the storage of the requested server and datastore, on the node asked for", both, restoreStorages, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/qemu"}, "store04", "address", false, false, "", false},
		{"start after restore is asked of Proxmox with the restore itself", withExec, restoreStorages, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/qemu"}, "store04", "address", true, false, "", false},
		// Restoring is not starting: the start needs what the VM's power route needs.
		{"start after restore without execute:vm: refused, nothing asked of Proxmox", both, restoreStorages, false, 403, nil, "", "", true, false, "", false},
		{"a container's start needs execute:container", withExec, restoreStorages, false, 403, nil, "", "", true, true, "", false},
		{"execute:vm held on another cluster does not count", grantsOf("manage:backup", "view:backup", "execute:vm@"+otherCluster),
			restoreStorages, false, 403, nil, "", "", true, false, "", false},
		// Proxmox refuses a restore over a guest of the other kind, so it is
		// refused before the guest is stopped for nothing.
		{"a VM backup over a container: refused before anything is stopped", withExecDel, restoreStorages, true, 409,
			nil, "", "", false, false, "lxc", false},
		{"over a running guest whose stop fails: nothing is restored", withExecDel, restoreStopFails, true, 409,
			[]string{storageGet, stopPost, stopPoll}, "", "", false, false, "", false},
		// The stop is sent only once the caller holds what the power route asks.
		{"over a running VM without execute:vm: nothing is stopped", withDel, restoreStorages, true, 403,
			nil, "", "", false, false, "", false},
		// An HA-managed guest's stop task only queues the stop: the restore waits
		// for the guest itself to be stopped.
		{"over an HA-managed VM: the restore waits until it is stopped", withExecDel, restoreHAStop, true, 200,
			[]string{storageGet, stopPost, stopPoll, listed, listed, restore}, "store02", "address", false, false, "", false},
		// pve-container refuses to stop a container that is not running, which a
		// lagging row can still say it is: the restore goes on.
		{"over a container its row says is running but is stopped: restored", grantsOf("manage:backup", "view:backup",
			"execute:container", "delete:container"), restoreCTNotRunning, true, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-02/lxc/101/status/stop", "GET /api2/json/nodes/pve-02/lxc",
				"POST /api2/json/nodes/pve-02/lxc"}, "store02", "address", false, true, "lxc", false},
		// Overwriting is deleting: delete on the archive's kind, from the request
		// alone, before the PBS server or any row is read (so a 403, not this caller's 404).
		// No force needs none: the first row.
		{"force without delete:vm: refused before the PBS server, nothing asked of Proxmox", grantsOf("manage:backup"),
			restoreStorages, true, 403, nil, "", "", false, false, "", false},
		{"a stopped container's overwrite needs delete:container", withDel, restoreStorages, true, 403, nil, "", "", false, true, "lxc", true},
		// A row that says stopped needs no execute, and sends no stop: Proxmox
		// refuses the restore itself if the guest is running after all.
		{"over a guest whose row says stopped: restored without a stop", withDel, restoreStorages, true, 200,
			[]string{storageGet, restore}, "store02", "address", false, false, "", true},
		{"another Nexara PBS server owns the only pbs storage: nothing is dispatched", both, restoreOtherServerOnly, false, 400,
			[]string{storageGet}, "", "", false, false, "", false},
		{"the only candidate is used, and recorded as such", both, restoreAliasOnly, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/qemu"}, "store05", "only_candidate", false, false, "", false},
		{"over an existing guest: the storage is chosen on the guest's node, then the stop, then the restore", withExecDel, restoreStorages, true, 200,
			[]string{storageGet, stopPost, stopPoll, listed, restore}, "store02", "address", false, false, "", false},
		{"over an existing guest with no such storage: it is not stopped", withExecDel, restoreOtherServerOnly, true, 400,
			[]string{storageGet}, "", "", false, false, "", false},
		{"a storage list that never answers: refused in time, and the guest is not stopped", withExecDel, restoreHangs, true, 502,
			[]string{storageGet}, "", "", false, false, "", false},
		// pct restore with no storage would put the disks on "local".
		{"a container restore without a storage: refused, nothing asked of Proxmox", both, restoreStorages, false, 400, nil, "", "", false, true, "", false},
		{"a container restore with a storage: it reaches Proxmox's lxc route", both, restoreStorages, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/lxc"}, "store04", "address", false, true, "", false},
		// A server the caller may not view is a missing one, and nothing is asked of Proxmox.
		{"a caller who may manage backups here but not view the PBS server", grantsOf("manage:backup"), restoreStorages, false, 404, nil, "", "", false, false, "", false},
		{"a caller who may view the PBS server but not manage backups here", grantsOf("view:backup"), restoreStorages, false, 403, nil, "", "", false, false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{storage: tt.storage}
			base := &backupRunPVE{handle: pve.handle, stopPoll: time.Millisecond}
			if tt.storage == restoreHangs {
				base.readTimeout = 300 * time.Millisecond
			}
			app, dbtx := newBackupAppAs(t, base, tt.grants, fiber.MethodPost, clusterScope+"/restore",
				(*handlers.BackupHandler).RestoreBackup)
			clusterID, nodeID := uuid.MustParse(testClusterID), uuid.MustParse("5c4b3a29-1817-4615-9413-000000000002")
			guest, backupType := "qemu", "vm"
			status := "running"
			if tt.stopped {
				status = "stopped"
			}
			if tt.guest != "" {
				guest = tt.guest
			}
			if tt.ct {
				backupType = "ct"
			}
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			pbs02 := db.PbsServer{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000007"), Name: "pbs02", ApiUrl: "https://pbs02.example.com:8007"}
			dbtx.lists = map[string][]any{"ListPBSServers": {pbs01, pbs02}}
			dbtx.lookups = map[string]any{
				"GetPBSServer": pbs01,
				"GetCluster":   db.Cluster{ID: clusterID},
				// The guest lives on pve-02; the request names pve-01.
				"GetVMByClusterAndVmid": db.Vm{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000003"), ClusterID: clusterID, NodeID: nodeID, Vmid: 101, Name: "linux01", Type: guest, Status: status},
				"GetNode":               db.Node{ID: nodeID, ClusterID: clusterID, Name: "pve-02"},
				// The node the request names is a member; the handler checks it itself.
				"GetNodeByClusterAndName": db.Node{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000004"), ClusterID: clusterID, Name: "pve-01"},
			}

			ctStorage := ""
			if tt.ct && tt.status == 200 {
				ctStorage = `"storage":"store02",`
			}
			body := `{"pbs_server_id":"` + testPBSServerID + `","backup_type":"` + backupType + `","backup_id":"101","backup_time":1700000000,` +
				`"target_node":"pve-01","vmid":101,"datastore":"datastore01",` + ctStorage + `"force":` + strconv.FormatBool(tt.force) +
				`,"start_after_restore":` + strconv.FormatBool(tt.start) + `}`
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/restore"), strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != tt.status {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.status)
			}
			want := map[bool]string{true: "execute:container", false: "execute:vm"}[tt.ct || tt.guest == "lxc"]
			if kind := map[bool]string{true: "delete:container", false: "delete:vm"}[tt.ct]; tt.force && !tt.grants[kind] {
				want = kind
			}
			if tt.status == 403 &&
				tt.grants["manage:backup"] && !strings.Contains(string(answer), want) {
				t.Errorf("answer %q, want it to name %s", answer, want)
			}
			if tt.status == 404 && !strings.Contains(string(answer), "PBS server not found") {
				t.Errorf("answer %q, want the missing-server message", answer)
			}
			if got := pve.requests(); !slices.Equal(got, tt.calls) {
				t.Errorf("requests to Proxmox = %q, want %q", got, tt.calls)
			}
			tasks, audits := dbtx.decodedTasks(t), dbtx.decodedAudits(t)
			if tt.from == "" {
				// A stop that was sent is recorded; nothing else is.
				stops := map[bool]int{true: 1}[tt.storage == restoreStopFails]
				if len(tasks) != stops || len(audits) != stops {
					t.Errorf("a refused restore recorded %d tasks and %d audit rows, want %d", len(tasks), len(audits), stops)
				}
				return
			}

			wantArchive := tt.from + ":backup/" + backupType + "/101/2023-11-14T22:13:20Z"
			if got, want := pve.restoreForm.Get("storage"), map[bool]string{true: "store02"}[tt.ct]; got != want {
				t.Errorf("storage = %q, want %q", got, want)
			}
			node := "pve-01"
			wantTasks := []string{restoreRestoreUPID}
			// A stop Proxmox refused (the container was already stopped) is no task.
			stopSent := tt.force && !tt.stopped && tt.storage != restoreCTNotRunning
			if tt.force {
				node = "pve-02"
			}
			if stopSent {
				wantTasks = []string{restoreStopUPID, restoreRestoreUPID}
			}
			if got, want := pve.restoreForm.Get("start"), map[bool]string{true: "1"}[tt.start]; got != want {
				t.Errorf("start = %q, want %q", got, want)
			}
			if got := pve.restoreForm.Get(map[bool]string{true: "ostemplate", false: "archive"}[tt.ct]); got != wantArchive {
				t.Errorf("archive = %q, want %q", got, wantArchive)
			}
			var gotTasks []string
			for _, task := range tasks {
				gotTasks = append(gotTasks, task.upid)
				if task.node != node {
					t.Errorf("task %s recorded on %q, want %q", task.upid, task.node, node)
				}
			}
			if !slices.Equal(gotTasks, wantTasks) {
				t.Errorf("tasks recorded = %q, want %q", gotTasks, wantTasks)
			}

			last := audits[len(audits)-1]
			if last.action != "backup_restored" || last.details["from_storage"] != tt.from || last.details["archive"] != wantArchive ||
				last.details["matched_by"] != tt.by {
				t.Errorf("restore audit row = %s (%s), want backup_restored reading through %s (%s) as %s", last.raw, last.action, tt.from, tt.by, wantArchive)
			}
			if stopSent {
				stop := audits[0]
				if len(audits) != 2 || stop.action != "stop" || stop.resourceType != "vm" || stop.resourceID != "5c4b3a29-1817-4615-9413-000000000003" ||
					stop.details["reason"] != "force restore" {
					t.Errorf("audit rows = %d, first %s (%s %s), want the guest's stop, reason force restore", len(audits), stop.raw, stop.resourceType, stop.action)
				}
			}
		})
	}
}

// restorePVE answers the storage list, the stop, the restore and the polling of
// the stop, and keeps the order they arrived in.
type restorePVE struct {
	storage string

	mu          sync.Mutex
	calls       []string
	restoreForm url.Values
	listings    int // the node's guests listed so far
}

func (p *restorePVE) requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

func (p *restorePVE) handle(w http.ResponseWriter, r *http.Request) bool {
	reply := func(data string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":` + data + `}`))
	}
	path := r.URL.Path
	record := func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.calls = append(p.calls, r.Method+" "+path)
	}
	switch {
	case r.Method == http.MethodGet && path == "/api2/json/storage":
		record()
		p.mu.Lock()
		storage := p.storage
		p.mu.Unlock()
		switch storage {
		case restoreHangs:
			<-r.Context().Done()
			return true
		case restoreStopFails, restoreHAStop, restoreCTNotRunning:
			storage = restoreStorages
		}
		reply(storage)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/status/stop"):
		record()
		p.mu.Lock()
		refused := p.storage == restoreCTNotRunning
		p.mu.Unlock()
		if refused {
			http.Error(w, "CT 101 not running", http.StatusInternalServerError)
			return true
		}
		reply(`"` + restoreStopUPID + `"`)
	case r.Method == http.MethodGet && (strings.HasSuffix(path, "/qemu") || strings.HasSuffix(path, "/lxc")):
		// The node's guests: 101 stopped, except once after an HA stop's task.
		record()
		p.mu.Lock()
		p.listings++
		status := map[bool]string{true: "running", false: "stopped"}[p.storage == restoreHAStop && p.listings == 1]
		p.mu.Unlock()
		reply(`[{"vmid":101,"status":"` + status + `"}]`)
	case r.Method == http.MethodGet && strings.Contains(path, "/tasks/") && strings.HasSuffix(path, "/status"):
		record()
		p.mu.Lock()
		failed := p.storage == restoreStopFails
		p.mu.Unlock()
		if failed {
			reply(`{"status":"stopped","exitstatus":"command 'qm stop 101' failed: got timeout"}`)
			return true
		}
		reply(`{"status":"stopped","exitstatus":"OK"}`)
	case r.Method == http.MethodPost && (strings.HasSuffix(path, "/qemu") || strings.HasSuffix(path, "/lxc")):
		record()
		_ = r.ParseForm()
		p.mu.Lock()
		p.restoreForm = r.PostForm
		p.mu.Unlock()
		reply(`"` + restoreRestoreUPID + `"`)
	default:
		return false
	}
	return true
}

// A guest's Backups tab lists a snapshot only when this cluster has a PBS
// storage reading its server and datastore: the same VMID on a datastore no
// storage here reads is another cluster's. The tie rules are TestClusterReadsDatastore's.
// With the storages unreadable it filters by the last reading that succeeded,
// marked read-only, and lists nothing when there has been none.
func TestClusterSnapshotsAreTheClustersOwn(t *testing.T) {
	t.Parallel()
	own := []string{"pbs01/datastore01", "pbs02/datastore01"}
	for _, tt := range []struct {
		name  string
		reads []string // the storage list's answer to each request in turn
		want  []string
	}{
		{"storages read", []string{restoreStorages}, own},
		{"storages unreadable after a reading", []string{restoreStorages, restoreHangs}, own},
		{"storages never read", []string{restoreHangs}, []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{}
			// Global, so that the standalone server is one the caller may see.
			listed := []auth.ScopedPermission{{Action: "view", Resource: "backup", ScopeType: "global"}}
			base := &backupRunPVE{handle: pve.handle, listed: listed, readTimeout: 300 * time.Millisecond}
			app, dbtx := newBackupAppAs(t, base, grantsOf("view:backup"), fiber.MethodGet,
				clusterScope+"/pbs-snapshots", (*handlers.BackupHandler).ListClusterSnapshotsByBackupID)
			// Two attached to this cluster, holding datastores another cluster
			// writes as well as this one's, and a standalone one.
			bound := pgtype.UUID{Bytes: uuid.MustParse(testClusterID), Valid: true}
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007", ClusterID: bound}
			pbs02 := db.PbsServer{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000007"), Name: "pbs02", ApiUrl: "https://pbs02.example.com:8007", ClusterID: bound}
			pbs03 := db.PbsServer{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000008"), Name: "pbs03", ApiUrl: "https://pbs03.example.com:8007"}
			snap := func(server uuid.UUID, store string) db.PbsSnapshot {
				return db.PbsSnapshot{ID: uuid.New(), PbsServerID: server, Datastore: store, BackupType: "vm", BackupID: "101", BackupTime: 1700000000}
			}
			dbtx.lists = map[string][]any{
				"ListPBSServers": {pbs01, pbs02, pbs03},
				"ListPBSSnapshotsByBackupID": {snap(pbs01.ID, "datastore01"), snap(pbs02.ID, "datastore01"),
					snap(pbs01.ID, "datastore09"), snap(pbs02.ID, "datastore02"), snap(pbs03.ID, "datastore01")},
			}
			names := map[uuid.UUID]string{pbs01.ID: "pbs01", pbs02.ID: "pbs02", pbs03.ID: "pbs03"}
			var where []string
			var unread bool
			for _, storage := range tt.reads {
				pve.mu.Lock()
				pve.storage = storage
				pve.mu.Unlock()
				req := httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/pbs-snapshots")+"?backup_id=101", nil)
				req.Header.Set("X-Test-User", "yes")
				resp, err := app.Test(req)
				if err != nil {
					t.Fatalf("app.Test: %v", err)
				}
				var got struct {
					Items         []db.PbsSnapshot `json:"items"`
					StorageUnread bool             `json:"storage_unread"`
				}
				err = json.NewDecoder(resp.Body).Decode(&got)
				_ = resp.Body.Close()
				if err != nil || resp.StatusCode != http.StatusOK {
					t.Fatalf("status %d, decode: %v", resp.StatusCode, err)
				}
				where = make([]string, 0, len(got.Items))
				for _, sn := range got.Items {
					where = append(where, names[sn.PbsServerID]+"/"+sn.Datastore)
				}
				unread = got.StorageUnread
			}
			// The last answer is the one that counts; it is read-only exactly
			// when the storages could not be read for it.
			wantUnread := tt.reads[len(tt.reads)-1] == restoreHangs
			if !slices.Equal(where, tt.want) || unread != wantUnread {
				t.Errorf("listed %q, storage_unread %v; want %q, %v", where, unread, tt.want, wantUnread)
			}
		})
	}
}
