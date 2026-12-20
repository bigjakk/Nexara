package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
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
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/backuparchive"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The listing of every cluster's Proxmox VE backups answers only for the
// clusters the caller holds view:backup on: the query is asked for those, a
// row of any other is dropped anyway, and naming another cluster is refused.
func TestBackupArchivesAreScopedToTheCallersClusters(t *testing.T) {
	t.Parallel()
	own := uuid.MustParse(testClusterID)
	other := uuid.MustParse("6a5b4c3d-2e1f-4a0b-9c8d-000000000002")
	pve := &backupRunPVE{listed: []auth.ScopedPermission{
		{Action: "view", Resource: "backup", ScopeType: "cluster", ScopeID: testClusterID},
	}}
	app, dbtx := newBackupAppAs(t, pve, grantsOf("view:backup"), fiber.MethodGet, pathPrefix+"backup-archives",
		(*handlers.BackupHandler).ListBackupArchives)
	row := func(cluster uuid.UUID, guest pgtype.Text) db.ListAllPVEBackupArchivesRow {
		return db.ListAllPVEBackupArchivesRow{ClusterID: cluster, Storage: "store01",
			Volid: "store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst", Vmid: pgtype.Int4{Int32: 107, Valid: true},
			GuestType: "qemu", Format: "vma.zst", ClusterName: "cluster01", GuestName: guest}
	}
	dbtx.lists = map[string][]any{"ListAllPVEBackupArchives": {
		row(own, pgtype.Text{}), // no guest holds VMID 107 here
		row(other, pgtype.Text{String: "linux07", Valid: true}),
	}}
	get := func(query string) (int, []map[string]any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, pathPrefix+"backup-archives"+query, nil)
		req.Header.Set("X-Test-User", "yes")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body.Items
	}

	status, items := get("")
	if status != http.StatusOK || len(items) != 1 || items[0]["cluster_id"] != testClusterID {
		t.Fatalf("status %d, items %v: want only the caller's cluster", status, items)
	}
	if guest, present := items[0]["guest_name"]; !present || guest != nil {
		t.Errorf("guest_name = %v (present %v), want null for a VMID no guest holds", guest, present)
	}
	if args := dbtx.queried["ListAllPVEBackupArchives"]; len(args) == 0 || !slices.Equal(args[0].([]uuid.UUID), []uuid.UUID{own}) {
		t.Errorf("the query was scoped to %v, want only the caller's cluster", args)
	}
	if status, _ := get("?cluster_id=" + other.String()); status != http.StatusForbidden {
		t.Errorf("naming a cluster the caller may not see answered %d, want 403", status)
	}
}

// An archive's volume routes act only on an archive the inventory holds, from
// a storage read at its last listing, through a node that can reach it, and
// still there when Proxmox is asked. A protected archive is not deleted, and a
// note reaches the inventory as the first line the next listing will read,
// never in the audit row.
func TestBackupArchiveVolumeRoutes(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst"
	vol := func(node string) string { return "/api2/json/nodes/" + node + "/storage/store01/content/" + volid }
	pve01, pve02 := uuid.New(), uuid.New()
	read01 := "GET " + vol("pve-01")
	tests := []struct {
		name      string
		method    string
		route     string
		body      map[string]any
		local     string // the archive's node, "" for a shared storage
		state     string // its listing's state; "" when Nexara has not listed it
		protected bool
		gone      bool // Proxmox no longer has it
		status    int
		calls     []string
		action    string // the audit row's action; "" when refused
	}{
		{"a delete, through the node it was listed through", fiber.MethodDelete, "/backup-archives", nil, "", "listed",
			false, false, 200, []string{read01, "DELETE " + vol("pve-01")}, "delete_content"},
		{"a protected archive is not deleted", fiber.MethodDelete, "/backup-archives", nil, "", "listed", true, false,
			409, []string{read01}, ""},
		{"a protection", fiber.MethodPut, "/backup-archives/protected", map[string]any{"protected": true}, "", "listed",
			false, false, 200, []string{read01, "PUT " + vol("pve-01")}, "backup_archive_protected"},
		{"a local archive, through its own node", fiber.MethodGet, "/backup-archives/notes", nil, "pve-02", "listed",
			false, false, 200, []string{"GET " + vol("pve-02")}, ""},
		{"a note in full to Proxmox, as its first line to the inventory", fiber.MethodPut, "/backup-archives/notes",
			map[string]any{"notes": "line one\nline two"}, "", "listed", false, false, 200, []string{read01, "PUT " + vol("pve-01")},
			"backup_archive_notes_updated"},
		// Proxmox writes a note beside a volume that is not there.
		{"a note for an archive gone since the listing", fiber.MethodPut, "/backup-archives/notes",
			map[string]any{"notes": "line one"}, "", "listed", false, true, 404, []string{read01}, ""},
		{"an archive Nexara has not listed", fiber.MethodGet, "/backup-archives/notes", nil, "", "", false, false, 404, nil, ""},
		{"a storage not read at its last listing", fiber.MethodPut, "/backup-archives/protected",
			map[string]any{"protected": false}, "", "unreadable", false, false, 409, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{protected: tt.protected, volumeGone: tt.gone}
			handler := map[string]func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error{
				fiber.MethodDelete + "/backup-archives":        (*handlers.BackupHandler).DeleteBackupArchive,
				fiber.MethodGet + "/backup-archives/notes":     (*handlers.BackupHandler).GetBackupArchiveNotes,
				fiber.MethodPut + "/backup-archives/notes":     (*handlers.BackupHandler).UpdateBackupArchiveNotes,
				fiber.MethodPut + "/backup-archives/protected": (*handlers.BackupHandler).SetBackupArchiveProtected,
			}[tt.method+tt.route]
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle},
				grantsOf("view:backup", "manage:backup", "delete:backup"), tt.method, clusterScope+tt.route, handler)
			clusterID := uuid.MustParse(testClusterID)
			var archive any = pgx.ErrNoRows
			if tt.state != "" {
				archive = db.GetPVEBackupArchiveRow{ClusterID: clusterID, Storage: "store01", Node: tt.local, Volid: volid,
					Vmid: pgtype.Int4{Int32: 107, Valid: true}, GuestType: "qemu", ListingState: tt.state,
					ListingReadNode: cmp.Or(tt.local, "pve-01")}
			}
			dbtx.lookups = map[string]any{"GetPVEBackupArchive": archive}
			dbtx.lists = map[string][]any{
				"ListNodesByCluster": {
					db.Node{ID: pve01, Name: "pve-01", Status: "online"},
					db.Node{ID: pve02, Name: "pve-02", Status: "online"},
				},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true}},
			}
			dbtx.execs = []string{"UpdatePVEBackupArchiveAttributes"}

			fields := map[string]any{"volid": volid, "node": tt.local}
			maps.Copy(fields, tt.body)
			target := backupRoute(clusterScope + tt.route)
			var req *http.Request
			if tt.method == fiber.MethodGet {
				q := url.Values{"volid": {volid}, "node": {tt.local}}
				req = httptest.NewRequest(tt.method, target+"?"+q.Encode(), nil)
			} else {
				raw, _ := json.Marshal(fields)
				req = httptest.NewRequest(tt.method, target, bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
			}
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Fatalf("status = %d (%s), want %d", resp.StatusCode, answer, tt.status)
			}
			if got := pve.requests(); !slices.Equal(got, tt.calls) {
				t.Errorf("requests to Proxmox = %q, want %q", got, tt.calls)
			}
			if tt.route == "/backup-archives/notes" && tt.method == fiber.MethodGet && tt.status == 200 &&
				!strings.Contains(string(answer), `"notes":"line one\nline two"`) {
				t.Errorf("answer %s, want the whole note", answer)
			}
			audits := dbtx.decodedAudits(t)
			if tt.action == "" {
				if len(audits) != 0 {
					t.Errorf("recorded %d audit rows, want none", len(audits))
				}
				return
			}
			last := audits[len(audits)-1]
			if last.action != tt.action || last.details["storage"] != "store01" || strings.Contains(last.raw, "line") {
				t.Errorf("audit row %s, want %s on store01 with no note text", last.raw, tt.action)
			}
			if notes, ok := tt.body["notes"]; ok {
				if got := pve.volumeForm.Get("notes"); got != notes {
					t.Errorf("sent notes %q, want %q", got, notes)
				}
				if got := dbtx.execArgs["UpdatePVEBackupArchiveAttributes"][0]; got != (pgtype.Text{String: "line one", Valid: true}) {
					t.Errorf("inventory notes = %v, want the first line", got)
				}
			}
		})
	}
}

// A backup's configuration is the guest's, so reading it takes view on the
// backup's kind besides view:backup, and on both kinds for a backup of no
// known kind, checked before Proxmox is asked. Its cloud-init password is
// always masked, and a container's env unless the caller may manage
// containers (maskArchiveConfig), as in Proxmox's own config read.
func TestBackupArchiveConfig(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vzdump-qemu-107-2026_11_24-01_00_04.vma.zst"
	extract := []string{"GET /api2/json/nodes/pve-01/vzdump/extractconfig"}
	for _, tc := range []struct {
		name, kind string
		grants     map[string]bool
		status     int
		calls      []string
		config     string
	}{
		{"a VM's backup, with view:vm", "qemu", grantsOf("view:backup", "view:vm"), 200, extract,
			`cipassword: **********\nlxc.environment.runtime: **********\nname: linux07\n`},
		{"a container's backup, by one who may only view containers", "lxc",
			grantsOf("view:backup", "view:container"), 200, extract,
			`cipassword: **********\nlxc.environment.runtime: **********\nname: linux07\n`},
		{"a container's backup, by one who may manage containers", "lxc",
			grantsOf("view:backup", "view:container", "manage:container"), 200, extract,
			`cipassword: **********\nlxc.environment.runtime: DB_PASSWORD=Passw0rd\nname: linux07\n`},
		{"a backup of no known kind, without view:container", "", grantsOf("view:backup", "view:vm"), 403, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{}
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, tc.grants,
				fiber.MethodGet, clusterScope+"/backup-archives/config", (*handlers.BackupHandler).GetBackupArchiveConfig)
			pve01 := uuid.New()
			dbtx.lookups = map[string]any{"GetPVEBackupArchive": db.GetPVEBackupArchiveRow{
				ClusterID: uuid.MustParse(testClusterID), Storage: "store01", Volid: volid, GuestType: tc.kind,
				ListingState: "listed", ListingReadNode: "pve-01"}}
			dbtx.lists = map[string][]any{
				"ListNodesByCluster":        {db.Node{ID: pve01, Name: "pve-01", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true}},
			}
			q := url.Values{"volid": {volid}, "node": {""}}
			req := httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/backup-archives/config")+"?"+q.Encode(), nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.status || !slices.Equal(pve.requests(), tc.calls) {
				t.Fatalf("status %d (%s), requests %q; want %d, %q", resp.StatusCode, answer, pve.requests(), tc.status, tc.calls)
			}
			if tc.status == 200 && !strings.Contains(string(answer), `"config":"`+tc.config+`"`) {
				t.Errorf("answer %s, want the configuration %s", answer, tc.config)
			}
		})
	}
}

// A prune goes through the node its storage is listed through, sends the counts
// as Proxmox's prune-backups (none for the storage's own retention), and is a
// task, sent only when a dry run just before it marks what its preview did; a
// storage Nexara lists no backups on, or could not read, is refused unsent,
// and one with no retention of its own says so.
func TestBackupArchivePrune(t *testing.T) {
	t.Parallel()
	prune := "/api2/json/nodes/pve-01/storage/store01/prunebackups"
	removed := "store01:backup/vzdump-qemu-107-2026_11_23-01_00_04.vma.zst" // the fake's one remove mark
	for _, tc := range []struct {
		name, method string
		keep         map[string]any
		state        string // the listing's state; "" when Nexara lists none
		noRetention  bool
		status       int
		calls        []string
		sentKeep     string
	}{
		{"a preview keeping two and a day's for a week", fiber.MethodGet, map[string]any{"keep_last": 2, "keep_daily": 7},
			"listed", false, 200, []string{"GET " + prune}, "keep-last=2,keep-daily=7"},
		{"a prune by the storage's own retention, as previewed", fiber.MethodDelete,
			map[string]any{"expect_remove": []string{removed}}, "listed", false, 200,
			[]string{"GET " + prune, "DELETE " + prune}, ""},
		{"a prune that would now remove other than its preview", fiber.MethodDelete,
			map[string]any{"expect_remove": []string{}}, "listed", false, 409, []string{"GET " + prune}, ""},
		{"a storage Nexara lists no backups on", fiber.MethodGet, nil, "", false, 404, nil, ""},
		{"a storage not read at its last listing", fiber.MethodDelete, map[string]any{"expect_remove": []string{}},
			"unreadable", false, 409, nil, ""},
		{"a storage with no retention of its own", fiber.MethodGet, nil, "listed", true, 409, []string{"GET " + prune}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{noRetention: tc.noRetention}
			handler := map[string]func(*handlers.BackupHandler, fiber.Ctx, *apischema.Params) error{
				fiber.MethodGet:    (*handlers.BackupHandler).PreviewPruneBackups,
				fiber.MethodDelete: (*handlers.BackupHandler).PruneBackups,
			}[tc.method]
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, grantsOf("view:backup", "delete:backup"),
				tc.method, clusterScope+"/backup-archives/prune", handler)
			cluster, pve01 := uuid.MustParse(testClusterID), uuid.New()
			var listings []any
			if tc.state != "" {
				listings = []any{db.PveBackupListing{ClusterID: cluster, Storage: "store01", State: tc.state, ReadNode: "pve-01"}}
			}
			dbtx.lists = map[string][]any{
				"ListPVEBackupListingsByCluster": listings,
				"ListNodesByCluster":             {db.Node{ID: pve01, Name: "pve-01", Status: "online"}},
				"ListStoragePoolsByCluster":      {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true}},
			}

			fields := map[string]any{"storage": "store01", "node": "", "vmid": 107, "type": "qemu"}
			maps.Copy(fields, tc.keep)
			target := backupRoute(clusterScope + "/backup-archives/prune")
			var req *http.Request
			if tc.method == fiber.MethodGet {
				q := url.Values{}
				for k, v := range fields {
					q.Set(k, fmt.Sprint(v))
				}
				req = httptest.NewRequest(tc.method, target+"?"+q.Encode(), nil)
			} else {
				raw, _ := json.Marshal(fields)
				req = httptest.NewRequest(tc.method, target, bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
			}
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.status || !slices.Equal(pve.requests(), tc.calls) {
				t.Fatalf("status %d (%s), requests %q; want %d, %q", resp.StatusCode, answer, pve.requests(), tc.status, tc.calls)
			}
			if tc.noRetention && !strings.Contains(string(answer), "no retention of its own") {
				t.Errorf("answer %s, want it to say the storage has no retention", answer)
			}
			if tc.status != 200 {
				return
			}
			if got := pve.pruneQuery.Get("prune-backups"); got != tc.sentKeep || pve.pruneQuery.Get("vmid") != "107" ||
				pve.pruneQuery.Get("type") != "qemu" {
				t.Errorf("sent %v, want prune-backups %q for VMID 107 (qemu)", pve.pruneQuery, tc.sentKeep)
			}
			if tc.method == fiber.MethodGet && !strings.Contains(string(answer), `"mark":"remove"`) {
				t.Errorf("answer %s, want the preview's marks", answer)
			}
			if tc.method == fiber.MethodDelete {
				audits := dbtx.decodedAudits(t)
				if len(audits) == 0 || audits[len(audits)-1].action != "prune_backups" {
					t.Errorf("audit rows %v, want the prune's task", audits)
				}
			}
		})
	}
}

// Refresh runs a pass of the cluster in the path through the process's
// inventory and waits for it: 200 when it ends in time, 202 when it outlives
// the wait (it goes on, and its event updates every open list).
func TestBackupArchiveRefreshListsTheCluster(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		blocked bool
		status  int
	}{
		{"the pass ends in time", false, http.StatusOK},
		{"the pass outlives the wait", true, http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			release, reached := make(chan struct{}), make(chan struct{})
			var once sync.Once
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if r.Method == http.MethodGet && r.URL.Path == "/api2/json/access/permissions" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"data":{"/":{"Datastore.Allocate":1}}}`))
					return true
				}
				if r.Method != http.MethodGet || r.URL.Path != "/api2/json/storage" {
					return false
				}
				once.Do(func() { close(reached) })
				if tc.blocked {
					<-release
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"storage":"local","type":"dir","content":"iso"}]}`))
				return true
			}}
			app, dbtx := newPVEAppAs(t, pve, grantsOf("view:backup"), fiber.MethodPost, clusterScope+"/backup-archives/refresh",
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					h := handlers.NewBackupHandler(q, backupRunEncKey, nil)
					h.SetBackupArchives(backuparchive.NewInventory(context.Background(), q, nil, slog.New(slog.DiscardHandler)))
					h.SetRefreshWait(map[bool]time.Duration{true: 20 * time.Millisecond, false: time.Minute}[tc.blocked])
					return func(c fiber.Ctx, p *apischema.Params) error { return h.RefreshBackupArchives(c, p) }
				})
			t.Cleanup(func() { close(release) })
			dbtx.lookups = map[string]any{"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID), IsActive: true}}
			dbtx.lists = map[string][]any{"ListNodesByCluster": {}, "ListStoragePoolsByCluster": {}, "ListActivePBSServers": {},
				"ListPBSSnapshotDatastores": {}, "ListPVEBackupListingsByCluster": {}}
			dbtx.execs = []string{"DeletePVEBackupArchivesOutsidePlan", "DeletePVEBackupListingsOutsidePlan"}

			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup-archives/refresh"), nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			answer, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Errorf("status %d (%s), want %d", resp.StatusCode, answer, tc.status)
			}
			select {
			case <-reached:
			case <-time.After(30 * time.Second):
				t.Error("the pass never listed this cluster's storages")
			}
		})
	}
}

// Both reads of a backup's configuration run extractconfig in pvedaemon, so they share
// one bucket per user: 20 alternating calls spend alice's, her 21st is 429 on either
// route, and bob behind the same address is unaffected.
func TestBackupConfigReadsShareAPerUserLimiter(t *testing.T) {
	t.Parallel()
	identity := declaredEndpoint(t, fiber.MethodGet, clusterScope+"/pbs-snapshots/identity").RateLimiter
	config := declaredEndpoint(t, fiber.MethodGet, clusterScope+"/backup-archives/config").RateLimiter
	if identity == nil || config == nil {
		t.Fatal("a route carries no limiter")
	}
	get := usageProbe(t, []string{"alice", "bob"}, map[string]fiber.Handler{"/identity": identity, "/config": config})
	for i := range 20 {
		path := []string{"/identity", "/config"}[i%2]
		if status := get(path, "alice"); status != fiber.StatusOK {
			t.Fatalf("call %d on %s = %d, want 200", i+1, path, status)
		}
	}
	if a, b := get("/identity", "alice"), get("/config", "alice"); a != fiber.StatusTooManyRequests || b != fiber.StatusTooManyRequests {
		t.Errorf("alice's 21st calls = %d and %d, want 429 on both routes", a, b)
	}
	if status := get("/config", "bob"); status != fiber.StatusOK {
		t.Errorf("bob's first call = %d, want 200", status)
	}
}
