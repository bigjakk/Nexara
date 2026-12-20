package api

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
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
	"github.com/jackc/pgx/v5"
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
		row     string // the existing guest's row's status; running when empty
	}{
		{"the storage of the requested server and datastore, on the node asked for", both, restoreStorages, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/qemu"}, "store04", "address", false, false, "", ""},
		{"start after restore is asked of Proxmox with the restore itself", withExec, restoreStorages, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/qemu"}, "store04", "address", true, false, "", ""},
		// Restoring is not starting: the start needs what the VM's power route needs.
		{"start after restore without execute:vm: refused, nothing asked of Proxmox", both, restoreStorages, false, 403, nil, "", "", true, false, "", ""},
		{"a container's start needs execute:container", withExec, restoreStorages, false, 403, nil, "", "", true, true, "", ""},
		{"execute:vm held on another cluster does not count", grantsOf("manage:backup", "view:backup", "execute:vm@"+otherCluster),
			restoreStorages, false, 403, nil, "", "", true, false, "", ""},
		// Proxmox refuses a restore over a guest of the other kind, so it is
		// refused before the guest is stopped for nothing.
		{"a VM backup over a container: refused before anything is stopped", withExecDel, restoreStorages, true, 409,
			nil, "", "", false, false, "lxc", ""},
		{"over a running guest whose stop fails: nothing is restored", withExecDel, restoreStopFails, true, 409,
			[]string{storageGet, stopPost, stopPoll}, "", "", false, false, "", ""},
		// The stop is sent only once the caller holds what the power route asks.
		{"over a running VM without execute:vm: nothing is stopped", withDel, restoreStorages, true, 403,
			nil, "", "", false, false, "", ""},
		// An HA-managed guest's stop task only queues the stop: the restore waits
		// for the guest itself to be stopped.
		{"over an HA-managed VM: the restore waits until it is stopped", withExecDel, restoreHAStop, true, 200,
			[]string{storageGet, stopPost, stopPoll, listed, listed, restore}, "store02", "address", false, false, "", ""},
		// pve-container refuses to stop a container that is not running, which a
		// lagging row can still say it is: the restore goes on.
		{"over a container its row says is running but is stopped: restored", grantsOf("manage:backup", "view:backup",
			"execute:container", "delete:container"), restoreCTNotRunning, true, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-02/lxc/101/status/stop", "GET /api2/json/nodes/pve-02/lxc",
				"POST /api2/json/nodes/pve-02/lxc"}, "store02", "address", false, true, "lxc", ""},
		// A suspended container is stopped too, and the restore voids its checkpoint.
		{"over a suspended container: restored, and suspended no longer", grantsOf("manage:backup", "view:backup",
			"execute:container", "delete:container"), restoreCTNotRunning, true, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-02/lxc/101/status/stop", "GET /api2/json/nodes/pve-02/lxc",
				"POST /api2/json/nodes/pve-02/lxc"}, "store02", "address", false, true, "lxc", "suspended"},
		// Overwriting is deleting: delete on the archive's kind, from the request
		// alone, before the PBS server or any row is read (so a 403, not this caller's 404).
		// No force needs none: the first row.
		{"force without delete:vm: refused before the PBS server, nothing asked of Proxmox", grantsOf("manage:backup"),
			restoreStorages, true, 403, nil, "", "", false, false, "", ""},
		{"a stopped container's overwrite needs delete:container", withDel, restoreStorages, true, 403, nil, "", "", false, true, "lxc", "stopped"},
		// A row that says stopped needs no execute, and sends no stop: Proxmox
		// refuses the restore itself if the guest is running after all.
		{"over a guest whose row says stopped: restored without a stop", withDel, restoreStorages, true, 200,
			[]string{storageGet, restore}, "store02", "address", false, false, "", "stopped"},
		{"another Nexara PBS server owns the only pbs storage: nothing is dispatched", both, restoreOtherServerOnly, false, 400,
			[]string{storageGet}, "", "", false, false, "", ""},
		{"the only candidate is used, and recorded as such", both, restoreAliasOnly, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/qemu"}, "store05", "only_candidate", false, false, "", ""},
		{"over an existing guest: the storage is chosen on the guest's node, then the stop, then the restore", withExecDel, restoreStorages, true, 200,
			[]string{storageGet, stopPost, stopPoll, listed, restore}, "store02", "address", false, false, "", ""},
		{"over an existing guest with no such storage: it is not stopped", withExecDel, restoreOtherServerOnly, true, 400,
			[]string{storageGet}, "", "", false, false, "", ""},
		{"a storage list that never answers: refused in time, and the guest is not stopped", withExecDel, restoreHangs, true, 502,
			[]string{storageGet}, "", "", false, false, "", ""},
		// pct restore with no storage would put the disks on "local".
		{"a container restore without a storage: refused, nothing asked of Proxmox", both, restoreStorages, false, 400, nil, "", "", false, true, "", ""},
		{"a container restore with a storage: it reaches Proxmox's lxc route", both, restoreStorages, false, 200,
			[]string{storageGet, "POST /api2/json/nodes/pve-01/lxc"}, "store04", "address", false, true, "", ""},
		// A server the caller may not view is a missing one, and nothing is asked of Proxmox.
		{"a caller who may manage backups here but not view the PBS server", grantsOf("manage:backup"), restoreStorages, false, 404, nil, "", "", false, false, "", ""},
		{"a caller who may view the PBS server but not manage backups here", grantsOf("view:backup"), restoreStorages, false, 403, nil, "", "", false, false, "", ""},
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
			status := cmp.Or(tt.row, "running")
			if tt.guest != "" {
				guest = tt.guest
			}
			if tt.ct {
				backupType = "ct"
			}
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			pbs02 := db.PbsServer{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000007"), Name: "pbs02", ApiUrl: "https://pbs02.example.com:8007"}
			dbtx.lists = map[string][]any{"ListPBSServers": {pbs01, pbs02}}
			dbtx.execs = []string{"UpdateVMStatus"}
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
			stopSent := tt.force && tt.row != "stopped" && tt.storage != restoreCTNotRunning
			if marked := slices.Contains(dbtx.executed, "UpdateVMStatus"); marked != (tt.row == "suspended") ||
				(marked && dbtx.execArgs["UpdateVMStatus"][1] != "stopped") {
				t.Errorf("marked the guest stopped: %v (%v), want it only for a suspended container", marked, dbtx.execArgs["UpdateVMStatus"])
			}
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
// the stop, and a backup archive's own calls, and keeps the order they arrived in.
type restorePVE struct {
	storage string
	// volumeGone makes a backup archive's own read answer as pve-storage does
	// for a volume that is not there.
	volumeGone bool
	protected  bool // the archive's protection, as its own read reports it
	// noRetention makes a prune that sends no retention die as Proxmox does
	// on a storage with none of its own.
	noRetention bool
	pruneQuery  url.Values // the last prune or preview's query

	mu          sync.Mutex
	calls       []string
	restoreForm url.Values
	volumeForm  url.Values // the last change sent to an archive
	listings    int        // the node's guests listed so far
	extracted   string     // the volume of the last configuration read
	// guestMeta and backupMeta are the meta of the guest's config and of the
	// backup's, for a guest identity check; extractFails fails the backup's read.
	guestMeta, backupMeta string
	extractFails          bool
	// fileRestoreStarting makes a file-restore list answer 503; fileRestoreQuery is the last one's query.
	fileRestoreStarting bool
	fileRestoreQuery    url.Values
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
	case strings.HasSuffix(path, "/prunebackups"):
		record()
		p.mu.Lock()
		p.pruneQuery = r.URL.Query()
		// Only the dry run dies at once: the prune dies in its task.
		noRetention := p.noRetention && r.Method == http.MethodGet && !r.URL.Query().Has("prune-backups")
		p.mu.Unlock()
		if noRetention {
			http.Error(w, "no prune-backups options configured for storage 'store01'", http.StatusInternalServerError)
			return true
		}
		if r.Method == http.MethodDelete {
			reply(`"UPID:pve-01:0000A1B4:00C0FFF0:66F1A2B5:prunebackups::user@pam!test:"`)
			return true
		}
		reply(`[{"volid":"store01:backup/vzdump-qemu-107-2026_11_23-01_00_04.vma.zst","ctime":1795395604,"mark":"remove","type":"qemu","vmid":107},
			{"volid":"store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst","ctime":1795482004,"mark":"keep","type":"qemu","vmid":107}]`)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/file-restore/download"):
		// pveproxy streams the worker's fifo as an octet-stream, not a JSON envelope.
		record()
		p.mu.Lock()
		p.fileRestoreQuery = r.URL.Query()
		p.mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("file-bytes"))
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/file-restore/list"):
		// pve-storage's file-restore list: a "leaf" of 1/0, the path in base64, 503 while the restore VM starts.
		record()
		p.mu.Lock()
		p.fileRestoreQuery = r.URL.Query()
		starting := p.fileRestoreStarting
		p.mu.Unlock()
		if starting {
			http.Error(w, "restore VM is not ready yet", http.StatusServiceUnavailable)
			return true
		}
		reply(`[{"filepath":"L2V0Yw==","type":"d","text":"etc","leaf":0,"mtime":1700000000},` +
			`{"filepath":"L2hvc3RzMQ==","type":"f","text":"hosts","leaf":1,"size":174,"mtime":1700000001}]`)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/vzdump/extractconfig"):
		record()
		p.mu.Lock()
		p.extracted = r.URL.Query().Get("volume")
		p.mu.Unlock()
		if p.extractFails {
			http.Error(w, "command '/usr/bin/proxmox-backup-client restore' failed: nexara@pve!token on "+
				"pbs01.example.com: unable to open /mnt/datastore/datastore01/vm/101", http.StatusInternalServerError)
			return true
		}
		// The backup's config file as stored: a container's env is one
		// lxc.environment.runtime line per variable there, never an env line.
		config := "cipassword: Passw0rd\nlxc.environment.runtime: DB_PASSWORD=Passw0rd\nname: linux07\n"
		if p.backupMeta != "" {
			config = "meta: " + p.backupMeta + "\n" + config
		}
		raw, _ := json.Marshal(config)
		reply(string(raw))
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/config") &&
		(strings.Contains(path, "/qemu/") || strings.Contains(path, "/lxc/")):
		record()
		raw, _ := json.Marshal(map[string]string{"name": "linux01", "meta": p.guestMeta})
		reply(string(raw))
	case strings.Contains(path, "/content/"):
		record()
		switch r.Method {
		case http.MethodGet:
			if p.volumeGone {
				http.Error(w, "volume_size_info on 'store01:backup/a.vma.zst' failed - no format", http.StatusInternalServerError)
				return true
			}
			reply(fmt.Sprintf(`{"format":"vma.zst","size":7408779264,"notes":"line one\nline two","protected":%d}`,
				map[bool]int{true: 1}[p.protected]))
		case http.MethodDelete:
			reply(`"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:imgdel:107@store01:user@pam!test:"`)
		default:
			_ = r.ParseForm()
			p.mu.Lock()
			p.volumeForm = r.PostForm
			p.mu.Unlock()
			reply(`null`)
		}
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

// An archive Proxmox VE lists is restored through the same rules as a PBS
// snapshot (TestRestoreReadsThroughTheRequestedServersStorage), with its own:
// the archive is read on the node that restores it before any guest is
// stopped, and a local archive restores on its own node only.
func TestRestoreFromABackupArchive(t *testing.T) {
	t.Parallel()
	const (
		vmVolid = "store01:backup/vzdump-qemu-101-2026_11_24-01_00_04.vma.zst"
		ctVolid = "store01:backup/vzdump-lxc-101-2026_11_24-01_00_04.tar.zst"
		read01  = "GET /api2/json/nodes/pve-01/storage/store01/content/" + vmVolid
		read02  = "GET /api2/json/nodes/pve-02/storage/store01/content/" + vmVolid
	)
	manage := grantsOf("manage:backup")
	overwrite := grantsOf("manage:backup", "delete:vm", "execute:vm")
	tests := []struct {
		name     string
		grants   map[string]bool
		ct       bool   // backup_type ct
		rowKind  string // the archive row's guest_type; the request's when empty
		local    string // the archive's node: "" for a shared storage
		storage  string // target_storage
		force    bool
		guest    string // the guest holding the VMID: "", "qemu running", "qemu stopped"
		inactive bool   // Proxmox reports store01 not active on pve-01
		gone     bool   // Proxmox no longer has it
		status   int
		calls    []string
		restored string // the node the restore was sent to; "" when refused
	}{
		{"a shared archive, on the node asked for", manage, false, "", "", "", false, "", false, false, 200,
			[]string{read01, "POST /api2/json/nodes/pve-01/qemu"}, "pve-01"},
		{"a container archive, onto the storage given", manage, true, "", "", "store02", false, "", false, false, 200,
			[]string{"GET /api2/json/nodes/pve-01/storage/store01/content/" + ctVolid, "POST /api2/json/nodes/pve-01/lxc"}, "pve-01"},
		{"a container with no storage: refused", manage, true, "", "", "", false, "", false, false, 400, nil, ""},
		{"a local archive onto another node: refused", manage, false, "", "pve-02", "", false, "", false, false, 400, nil, ""},
		{"over a guest on another node than the local archive's: refused", overwrite, false, "", "pve-01", "", true,
			"qemu stopped", false, false, 409, nil, ""},
		{"over a running guest: read on its node, then the stop, then the restore", overwrite, false, "", "", "", true,
			"qemu running", false, false, 200, []string{read02, "POST /api2/json/nodes/pve-02/qemu/101/status/stop",
				"GET /api2/json/nodes/pve-02/tasks/" + restoreStopUPID + "/status", "GET /api2/json/nodes/pve-02/qemu",
				"POST /api2/json/nodes/pve-02/qemu"}, "pve-02"},
		// Proxmox's read answers a node that cannot reach the storage as it
		// answers an archive that is gone: the first is refused before it.
		{"onto a node the storage is not active on: refused", manage, false, "", "", "", false, "", true, false, 409, nil, ""},
		{"an archive Proxmox no longer has: nothing is stopped", overwrite, false, "", "", "", true, "qemu running", false, true,
			404, []string{read02}, ""},
		{"an archive whose row is a container's, asked as a VM: refused", manage, false, "lxc", "", "", false, "", false, false,
			400, nil, ""},
		// Overwriting is deleting, decided from the request before the archive is read.
		{"force without delete:vm", manage, false, "", "", "", true, "", false, false, 403, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{storage: restoreStorages, volumeGone: tt.gone}
			base := &backupRunPVE{handle: pve.handle, stopPoll: time.Millisecond}
			app, dbtx := newBackupAppAs(t, base, tt.grants, fiber.MethodPost, clusterScope+"/backup-archives/restore",
				(*handlers.BackupHandler).RestoreBackupArchive)
			clusterID, nodeID := uuid.MustParse(testClusterID), uuid.MustParse("5c4b3a29-1817-4615-9413-000000000002")
			volid, backupType, kind := vmVolid, "vm", "qemu"
			if tt.ct {
				volid, backupType, kind = ctVolid, "ct", "lxc"
			}
			archive := db.GetPVEBackupArchiveRow{ClusterID: clusterID, Storage: "store01", Node: tt.local, Volid: volid,
				GuestType: cmp.Or(tt.rowKind, kind), ListingState: "listed", ListingReadNode: cmp.Or(tt.local, "pve-01")}
			var guest any = pgx.ErrNoRows
			if tt.guest != "" {
				gType, gStatus, _ := strings.Cut(tt.guest, " ")
				guest = db.Vm{ID: uuid.MustParse("5c4b3a29-1817-4615-9413-000000000003"), ClusterID: clusterID, NodeID: nodeID,
					Vmid: 101, Name: "linux01", Type: gType, Status: gStatus}
			}
			pve01 := uuid.MustParse("5c4b3a29-1817-4615-9413-000000000004")
			dbtx.lookups = map[string]any{
				"GetPVEBackupArchive":     archive,
				"GetVMByClusterAndVmid":   guest,
				"GetNode":                 db.Node{ID: nodeID, ClusterID: clusterID, Name: "pve-02"},
				"GetNodeByClusterAndName": db.Node{ID: pve01, ClusterID: clusterID, Name: "pve-01"},
			}
			dbtx.lists = map[string][]any{
				"ListNodesByCluster": {db.Node{ID: pve01, Name: "pve-01", Status: "online"},
					db.Node{ID: nodeID, Name: "pve-02", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: !tt.inactive},
					db.StoragePool{Storage: "store01", NodeID: nodeID, Active: true}},
			}

			body, _ := json.Marshal(map[string]any{"volid": volid, "node": tt.local, "backup_type": backupType,
				"target_node": "pve-01", "vmid": 101, "target_storage": tt.storage, "force": tt.force})
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup-archives/restore"), bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Errorf("status = %d (%s), want %d", resp.StatusCode, answer, tt.status)
			}
			if got := pve.requests(); !slices.Equal(got, tt.calls) {
				t.Errorf("requests to Proxmox = %q, want %q", got, tt.calls)
			}
			if tt.status == 403 && slices.Contains(dbtx.asked, "GetPVEBackupArchive") {
				t.Error("the archive was read before the caller was refused")
			}
			if tt.restored == "" {
				return
			}
			if got := pve.restoreForm.Get(map[bool]string{true: "ostemplate", false: "archive"}[tt.ct]); got != volid {
				t.Errorf("archive = %q, want %q", got, volid)
			}
			if got := pve.restoreForm.Get("storage"); got != tt.storage {
				t.Errorf("storage = %q, want %q", got, tt.storage)
			}
			audits := dbtx.decodedAudits(t)
			last := audits[len(audits)-1]
			if last.action != "backup_restored" || last.details["archive"] != volid || last.details["from_storage"] != "store01" ||
				last.details["target_node"] != tt.restored {
				t.Errorf("restore audit row = %s, want backup_restored of %s from store01 on %s", last.raw, volid, tt.restored)
			}
		})
	}
}

// allow-identity-mismatch reaches Proxmox only on an overwrite that asks for
// it, and only on a node whose pve-manager checks a restore's guest identity
// (9.2.33): an older one refuses the key. The node is the one the restore runs
// on, the overwritten guest's own. Over a running guest whose uid is known to
// differ, a restore that does not ask is refused before the guest is stopped.
func TestRestoreSendsAllowIdentityMismatchOnlyToANodeThatKnowsIt(t *testing.T) {
	t.Parallel()
	const ctVolid = "store01:backup/vzdump-lxc-101-2026_11_24-01_00_04.tar.zst"
	newer, older := "pve-manager/9.3.1/1a2b3c4d", "pve-manager/9.2.32/1a2b3c4d"
	for _, tt := range []struct {
		name    string
		archive bool   // a container's restore from an archive; else a VM's from PBS
		force   bool   // an overwrite
		allow   bool   // allow_identity_mismatch as asked
		running bool   // the guest is running, so the restore stops it first
		version string // pve_version of the node the restore runs on
		status  int
		want    string // allow-identity-mismatch as Proxmox got it
	}{
		{"from PBS, asked, onto a 9.3 node", false, true, true, false, newer, 200, "1"},
		{"from PBS, asked, onto a 9.2.32 node", false, true, true, false, older, 200, ""},
		{"from PBS, not asked", false, true, false, false, newer, 200, ""},
		{"from PBS, asked without an overwrite", false, false, true, false, newer, 200, ""},
		{"from PBS over a running guest, not asked: refused before the stop", false, true, false, true, newer, 409, ""},
		{"from an archive, asked, onto a 9.3 node", true, true, true, false, newer, 200, "1"},
		{"from an archive, asked, onto a 9.2.32 node", true, true, true, false, older, 200, ""},
		{"from an archive over a running guest, not asked: refused before the stop", true, true, false, true, newer, 409, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The guest's uid and the backup's differ in every row.
			pve := &restorePVE{storage: restoreStorages, guestMeta: "ctime=1700000000,uid=bbbbbbbbbbbbbbbbbbbb",
				backupMeta: "ctime=1700000000,uid=aaaaaaaaaaaaaaaaaaaa"}
			path, handler := clusterScope+"/restore", (*handlers.BackupHandler).RestoreBackup
			grants, kind := grantsOf("manage:backup", "view:backup", "delete:vm", "execute:vm"), "qemu"
			body := map[string]any{"pbs_server_id": testPBSServerID, "backup_type": "vm", "backup_id": "101",
				"backup_time": 1700000000, "datastore": "datastore01"}
			if tt.archive {
				path, handler = clusterScope+"/backup-archives/restore", (*handlers.BackupHandler).RestoreBackupArchive
				grants, kind = grantsOf("manage:backup", "delete:container", "execute:container"), "lxc"
				body = map[string]any{"volid": ctVolid, "node": "", "backup_type": "ct", "target_storage": "store02"}
			}
			vmid := map[bool]int{true: 101, false: 102}[tt.force]
			maps.Copy(body, map[string]any{"target_node": "pve-01", "vmid": vmid, "force": tt.force, "allow_identity_mismatch": tt.allow})
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, grants, fiber.MethodPost, path, handler)
			clusterID := uuid.MustParse(testClusterID)
			pve01, pve02 := uuid.MustParse("5c4b3a29-1817-4615-9413-000000000004"), uuid.MustParse("5c4b3a29-1817-4615-9413-000000000002")
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			dbtx.lookups = map[string]any{
				"GetPBSServer": pbs01,
				"GetCluster":   db.Cluster{ID: clusterID},
				"GetPVEBackupArchive": db.GetPVEBackupArchiveRow{ClusterID: clusterID, Storage: "store01", Volid: ctVolid,
					GuestType: "lxc", ListingState: "listed", ListingReadNode: "pve-01"},
				// A guest on pve-02 holds the VMID, so an overwrite runs there.
				"GetVMByClusterAndVmid": db.Vm{ID: uuid.New(), ClusterID: clusterID, NodeID: pve02, Vmid: 101,
					Name: "linux01", Type: kind, Status: map[bool]string{true: "running", false: "stopped"}[tt.running]},
				"GetNode":                 db.Node{ID: pve02, ClusterID: clusterID, Name: "pve-02"},
				"GetNodeByClusterAndName": db.Node{ID: pve02, ClusterID: clusterID, Name: "pve-02", PveVersion: tt.version},
			}
			dbtx.lists = map[string][]any{
				"ListPBSServers":     {pbs01},
				"ListNodesByCluster": {db.Node{ID: pve01, Name: "pve-01", Status: "online"}, db.Node{ID: pve02, Name: "pve-02", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true},
					db.StoragePool{Storage: "store01", NodeID: pve02, Active: true}},
			}
			raw, _ := json.Marshal(body)
			req := httptest.NewRequest(http.MethodPost, backupRoute(path), bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Fatalf("status %d (%s), want %d", resp.StatusCode, answer, tt.status)
			}
			if tt.status != http.StatusOK {
				sent := slices.ContainsFunc(pve.requests(), func(r string) bool { return strings.HasPrefix(r, "POST ") })
				if sent || !strings.Contains(string(answer), "allow_identity_mismatch overwrites it anyway") {
					t.Errorf("answer %s after %q, want the refusal and no stop or restore sent", answer, pve.requests())
				}
				return
			}
			if got := pve.restoreForm.Get("allow-identity-mismatch"); got != tt.want {
				t.Errorf("allow-identity-mismatch = %q, want %q", got, tt.want)
			}
			if asked := dbtx.askedWith["GetNodeByClusterAndName"]; tt.want == "1" && !slices.Contains(asked, any("pve-02")) {
				t.Errorf("the version read was of %v, want pve-02's, the node the restore runs on", asked)
			}
			audits := dbtx.decodedAudits(t)
			if last := audits[len(audits)-1]; last.details["allow_identity_mismatch"] != (tt.want == "1") {
				t.Errorf("restore audit row = %s, want allow_identity_mismatch %v", last.raw, tt.want == "1")
			}
		})
	}
}

// A PBS snapshot's guest uid is read as a restore on target_node reads the
// snapshot, through the storage for its server and datastore there, and it is
// all that is answered. It takes view on the snapshot's kind and view:backup on
// the PBS server, checked before Proxmox is asked; a read Proxmox fails is a
// 502 that carries none of Proxmox's text.
func TestClusterSnapshotIdentity(t *testing.T) {
	t.Parallel()
	read := []string{"GET /api2/json/storage", "GET /api2/json/nodes/pve-01/vzdump/extractconfig"}
	for _, tt := range []struct {
		name   string
		grants map[string]bool
		fails  bool // Proxmox fails the read
		status int
		calls  []string
		answer string
	}{
		{"with view:vm", grantsOf("view:backup", "view:vm"), false, 200, read, `{"uid":"aaaaaaaaaaaaaaaaaaaa"}`},
		{"without view:vm", grantsOf("view:backup"), false, 403, nil, ""},
		// The server is standalone: viewing it takes view:backup instance-wide.
		{"a PBS server the caller may not view", grantsOf("view:backup@"+testClusterID, "view:vm"), false, 404, nil, ""},
		{"a read Proxmox fails", grantsOf("view:backup", "view:vm"), true, 502, read,
			`"Proxmox could not read this snapshot's configuration."`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{storage: restoreStorages, backupMeta: "ctime=1700000000,uid=aaaaaaaaaaaaaaaaaaaa",
				extractFails: tt.fails}
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, tt.grants, fiber.MethodGet,
				clusterScope+"/pbs-snapshots/identity", (*handlers.BackupHandler).GetClusterSnapshotIdentity)
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			dbtx.lookups = map[string]any{"GetPBSServer": pbs01}
			dbtx.lists = map[string][]any{"ListPBSServers": {pbs01}}
			q := url.Values{"pbs_server_id": {testPBSServerID}, "datastore": {"datastore01"}, "backup_type": {"vm"},
				"backup_id": {"101"}, "backup_time": {"1700000000"}, "target_node": {"pve-01"}}
			req := httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/pbs-snapshots/identity")+"?"+q.Encode(), nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status || !slices.Equal(pve.requests(), tt.calls) {
				t.Fatalf("status %d (%s), requests %q; want %d, %q", resp.StatusCode, answer, pve.requests(), tt.status, tt.calls)
			}
			if !strings.Contains(string(answer), tt.answer) || strings.Contains(string(answer), "example.com") {
				t.Errorf("answer %s, want %s and nothing of Proxmox's text", answer, tt.answer)
			}
			if want := "store04:backup/vm/101/2023-11-14T22:13:20Z"; tt.calls != nil && pve.extracted != want {
				t.Errorf("read %q, want %q", pve.extracted, want)
			}
		})
	}
}

// A snapshot in a namespace is read through the storage of that namespace, by
// the restore and by the identity read alike: through the datastore's root
// storage the root's snapshot of the same type, id and time would be restored.
func TestRestoreReadsThroughTheSnapshotsNamespace(t *testing.T) {
	t.Parallel()
	const storages = `[{"storage":"store04","type":"pbs","server":"pbs01.example.com","datastore":"datastore01","nodes":"pve-01"},` +
		`{"storage":"store07","type":"pbs","server":"pbs01.example.com","datastore":"datastore01","namespace":"ns01","nodes":"pve-01"}]`
	const want = "store07:backup/vm/101/2023-11-14T22:13:20Z"
	pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
	for _, restore := range []bool{true, false} {
		pve := &restorePVE{storage: storages, backupMeta: "ctime=1700000000,uid=aaaaaaaaaaaaaaaaaaaa"}
		var req *http.Request
		var dbtx *backupRunDBTX
		var app *fiber.App
		if restore {
			app, dbtx = newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, grantsOf("manage:backup", "view:backup"),
				fiber.MethodPost, clusterScope+"/restore", (*handlers.BackupHandler).RestoreBackup)
			req = httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/restore"), strings.NewReader(`{"pbs_server_id":"`+
				testPBSServerID+`","ns":"ns01","backup_type":"vm","backup_id":"101","backup_time":1700000000,`+
				`"target_node":"pve-01","vmid":101,"datastore":"datastore01"}`))
			req.Header.Set("Content-Type", "application/json")
		} else {
			app, dbtx = newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, grantsOf("view:backup", "view:vm"),
				fiber.MethodGet, clusterScope+"/pbs-snapshots/identity", (*handlers.BackupHandler).GetClusterSnapshotIdentity)
			q := url.Values{"pbs_server_id": {testPBSServerID}, "datastore": {"datastore01"}, "ns": {"ns01"},
				"backup_type": {"vm"}, "backup_id": {"101"}, "backup_time": {"1700000000"}, "target_node": {"pve-01"}}
			req = httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/pbs-snapshots/identity")+"?"+q.Encode(), nil)
		}
		dbtx.lists = map[string][]any{"ListPBSServers": {pbs01}}
		dbtx.lookups = map[string]any{"GetPBSServer": pbs01, "GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID)},
			"GetNodeByClusterAndName": db.Node{ID: uuid.New(), ClusterID: uuid.MustParse(testClusterID), Name: "pve-01"}}
		req.Header.Set("X-Test-User", "yes")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		answer, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		got := pve.extracted
		if restore {
			got = pve.restoreForm.Get("archive")
		}
		if resp.StatusCode != http.StatusOK || got != want {
			t.Errorf("restore %v: status %d (%s), read %q; want 200 and %q", restore, resp.StatusCode, answer, got, want)
		}
	}
}

// Each restore option reaches Proxmox under Proxmox's own name: a container's
// name as its hostname, and a live restore with no start, which Proxmox's window
// never sends with it. Every refusal answers before anything is sent, so the
// running guest a force restore would overwrite is never stopped for it.
func TestRestoreForwardsItsOptionsByProxmoxName(t *testing.T) {
	t.Parallel()
	const (
		vmaVolid = "store01:backup/vzdump-qemu-101-2026_11_24-01_00_04.vma.zst"
		pbsVolid = "store01:backup/vm/101/2026-11-24T01:00:04Z"
		ctVolid  = "store01:backup/vzdump-lxc-101-2026_11_24-01_00_04.tar.zst"
	)
	formats := map[string]string{vmaVolid: "vma.zst", pbsVolid: "pbs-vm", ctVolid: "tar.zst"}
	all := []string{"manage:backup", "view:backup", "delete:vm", "execute:vm", "manage:vm",
		"delete:container", "execute:container", "manage:container"}
	without := func(perm string) map[string]bool {
		grants := grantsOf(all...)
		delete(grants, perm)
		return grants
	}
	tests := []struct {
		name   string
		volid  string // the archive restored; "" for a PBS snapshot
		ct     bool
		body   map[string]any
		grants map[string]bool
		status int
		says   string            // what a refusal names
		want   map[string]string // the restore form; "" for a key it must not carry
		audit  map[string]any
	}{
		{"a VM from PBS, live, with its overrides", "", false, map[string]any{"live_restore": true,
			"start_after_restore": true, "bwlimit": 10240, "name": "linux09", "memory": 2048, "cores": 2, "sockets": 2},
			grantsOf(all...), 200, "", map[string]string{"live-restore": "1", "start": "", "bwlimit": "10240",
				"name": "linux09", "memory": "2048", "cores": "2", "sockets": "2"},
			map[string]any{"live_restore": true, "bwlimit": json.Number("10240"), "name": "linux09", "sockets": json.Number("2")}},
		{"a container archive, named and privileged", ctVolid, true, map[string]any{"target_storage": "store02",
			"name": "linux09", "unprivileged": false, "cores": 1}, grantsOf(all...), 200, "",
			map[string]string{"hostname": "linux09", "name": "", "unprivileged": "0", "cores": "1"}, nil},
		{"a VM archive on a PBS storage, live", pbsVolid, false, map[string]any{"live_restore": true},
			grantsOf(all...), 200, "", map[string]string{"live-restore": "1"}, nil},
		// "" has always meant the archive's own storages, as an omitted storage does.
		{"an empty storage, as if left out", "", false, map[string]any{"storage": ""},
			grantsOf(all...), 200, "", map[string]string{"storage": ""}, nil},
		{"live restore of a vma archive", vmaVolid, false, map[string]any{"live_restore": true, "force": true},
			grantsOf(all...), 400, "live_restore", nil, nil},
		{"live restore of a container", "", true, map[string]any{"live_restore": true, "storage": "store02", "force": true},
			grantsOf(all...), 400, "live_restore", nil, nil},
		{"sockets for a container", ctVolid, true, map[string]any{"sockets": 2, "target_storage": "store02", "force": true},
			grantsOf(all...), 400, "sockets", nil, nil},
		{"the privilege level of a VM", "", false, map[string]any{"unprivileged": true, "force": true},
			grantsOf(all...), 400, "unprivileged", nil, nil},
		{"a storage that is no storage id", "", false, map[string]any{"storage": "store/01", "force": true},
			grantsOf(all...), 400, "storage", nil, nil},
		{"live restore without execute:vm", "", false, map[string]any{"live_restore": true},
			without("execute:vm"), 403, "execute:vm", nil, nil},
		{"an override without manage:container", ctVolid, true, map[string]any{"memory": 512, "target_storage": "store02"},
			without("manage:container"), 403, "manage:container", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{storage: restoreStorages}
			kind, backupType := map[bool]string{true: "lxc", false: "qemu"}[tt.ct], map[bool]string{true: "ct", false: "vm"}[tt.ct]
			path, handler := clusterScope+"/restore", (*handlers.BackupHandler).RestoreBackup
			body := map[string]any{"pbs_server_id": testPBSServerID, "backup_type": backupType, "backup_id": "101",
				"backup_time": 1700000000, "datastore": "datastore01", "target_node": "pve-01", "vmid": 101}
			if tt.volid != "" {
				path, handler = clusterScope+"/backup-archives/restore", (*handlers.BackupHandler).RestoreBackupArchive
				body = map[string]any{"volid": tt.volid, "node": "", "backup_type": backupType, "target_node": "pve-01", "vmid": 101}
			}
			maps.Copy(body, tt.body)
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle, stopPoll: time.Millisecond}, tt.grants,
				fiber.MethodPost, path, handler)
			clusterID := uuid.MustParse(testClusterID)
			pve01, pve02 := uuid.MustParse("5c4b3a29-1817-4615-9413-000000000004"), uuid.MustParse("5c4b3a29-1817-4615-9413-000000000002")
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			dbtx.lookups = map[string]any{
				"GetPBSServer": pbs01,
				"GetCluster":   db.Cluster{ID: clusterID},
				"GetPVEBackupArchive": db.GetPVEBackupArchiveRow{ClusterID: clusterID, Storage: "store01", Volid: tt.volid,
					GuestType: kind, Format: formats[tt.volid], ListingState: "listed", ListingReadNode: "pve-01"},
				// A running guest of the backup's kind holds the VMID on pve-02.
				"GetVMByClusterAndVmid": db.Vm{ID: uuid.New(), ClusterID: clusterID, NodeID: pve02, Vmid: 101,
					Name: "linux01", Type: kind, Status: "running"},
				"GetNode":                 db.Node{ID: pve02, ClusterID: clusterID, Name: "pve-02"},
				"GetNodeByClusterAndName": db.Node{ID: pve01, ClusterID: clusterID, Name: "pve-01"},
			}
			dbtx.lists = map[string][]any{
				"ListPBSServers":     {pbs01},
				"ListNodesByCluster": {db.Node{ID: pve01, Name: "pve-01", Status: "online"}, db.Node{ID: pve02, Name: "pve-02", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true},
					db.StoragePool{Storage: "store01", NodeID: pve02, Active: true}},
			}
			raw, _ := json.Marshal(body)
			req := httptest.NewRequest(http.MethodPost, backupRoute(path), bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Fatalf("status %d (%s) after %q, want %d", resp.StatusCode, answer, pve.requests(), tt.status)
			}
			if tt.want == nil {
				sent := slices.ContainsFunc(pve.requests(), func(r string) bool { return strings.HasPrefix(r, "POST ") })
				if sent || !strings.Contains(string(answer), tt.says) {
					t.Errorf("answer %s after %q, want one naming %s and nothing stopped or restored", answer, pve.requests(), tt.says)
				}
				return
			}
			for key, want := range tt.want {
				if got, sent := pve.restoreForm[key]; (want == "" && sent) || (want != "" && pve.restoreForm.Get(key) != want) {
					t.Errorf("%s = %q, want %q (form %v)", key, got, want, pve.restoreForm)
				}
			}
			audits := dbtx.decodedAudits(t)
			for key, want := range tt.audit {
				if got := audits[len(audits)-1].details[key]; got != want {
					t.Errorf("audit %s = %v, want %v", key, got, want)
				}
			}
		})
	}
}

// A bwlimit of 0 lifts the cluster's restore limit, which Proxmox reserves for a caller
// who may change it: without manage:storage the archive restore is refused before any
// guest is read, stopped or restored.
func TestRestoreFromABackupArchiveHoldsALiftedBandwidthLimit(t *testing.T) {
	t.Parallel()
	pve := &restorePVE{storage: restoreStorages}
	base := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api2/json/cluster/options":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case "/api2/json/storage":
			_, _ = w.Write([]byte(`{"data":[{"storage":"store02","type":"dir","bwlimit":"restore=1000"}]}`))
		default:
			return pve.handle(w, r)
		}
		return true
	}}
	app, dbtx := newBackupAppAs(t, base, grantsOf("manage:backup"), fiber.MethodPost, clusterScope+"/backup-archives/restore",
		(*handlers.BackupHandler).RestoreBackupArchive)
	const volid = "store01:backup/vzdump-qemu-101-2026_11_24-01_00_04.vma.zst"
	dbtx.lookups = map[string]any{"GetPVEBackupArchive": db.GetPVEBackupArchiveRow{ClusterID: uuid.MustParse(testClusterID),
		Storage: "store01", Volid: volid, GuestType: "qemu", ListingState: "listed", ListingReadNode: "pve-01"}}
	body := `{"volid":"` + volid + `","backup_type":"vm","target_node":"pve-01","vmid":101,"bwlimit":0}`
	status, answer := sendAs(t, app, fiber.MethodPost, backupRoute(clusterScope+"/backup-archives/restore"), body)
	if status != fiber.StatusForbidden || !strings.Contains(string(answer), "manage:storage") || len(pve.requests()) != 0 {
		t.Errorf("%d %s after %v; want 403 naming manage:storage, and nothing else asked of Proxmox", status, answer, pve.requests())
	}
}
