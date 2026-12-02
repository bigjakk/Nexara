package proxmox

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// pbsReply is a route value that answers from the request itself: it picks the
// data and, for the paged lists, the envelope's total.
type pbsReply func(r *http.Request) (data any, total *int)

// pbsTestServer creates an httptest server that responds with the given data for the given path.
func pbsTestServer(t *testing.T, routes map[string]interface{}) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Strip the /api2/json prefix
		path := r.URL.Path
		if len(path) > 10 && path[:10] == "/api2/json" {
			path = path[10:]
		}

		data, ok := routes[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(response{Data: json.RawMessage(`null`)})
			return
		}

		var total *int
		if reply, ok := data.(pbsReply); ok {
			data, total = reply(r)
		}
		raw, _ := json.Marshal(data)
		_ = json.NewEncoder(w).Encode(response{Data: raw, Total: total})
	}))
}

// pbsTestClient is a PBSClient aimed at a pbsTestServer.
func pbsTestClient(srv *httptest.Server) *PBSClient {
	return &PBSClient{apiClient: &apiClient{
		httpClient: srv.Client(),
		baseURL:    srv.URL,
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}
}

func TestPBSClient_GetDatastores(t *testing.T) {
	tests := []struct {
		name      string
		data      []PBSDatastore
		wantCount int
	}{
		{
			name:      "two datastores",
			data:      []PBSDatastore{{Name: "store1"}, {Name: "store2"}},
			wantCount: 2,
		},
		{
			name:      "empty",
			data:      []PBSDatastore{},
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := pbsTestServer(t, map[string]interface{}{
				"/admin/datastore": tt.data,
			})
			defer srv.Close()

			// Use insecure client for test TLS server
			client := &PBSClient{apiClient: &apiClient{
				httpClient: srv.Client(),
				baseURL:    srv.URL,
				authHeader: "PBSAPIToken=test@pam!token:secret",
			}}

			stores, err := client.GetDatastores(context.Background())
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(stores) != tt.wantCount {
				t.Errorf("got %d stores, want %d", len(stores), tt.wantCount)
			}
		})
	}
}

// The list item is PBS's DataStoreListItem (admin/datastore.rs get_datastore_list):
// what Nexara answers keeps its mount status, maintenance mode and backend.
func TestPBSClient_GetDatastoresKeepsTheListItem(t *testing.T) {
	t.Parallel()
	const list = `[{"store":"datastore01","comment":"first line","mount-status":"nonremovable",` +
		`"maintenance":"type=read-only,message=\"disk swap\"","backend-type":"filesystem"},` +
		`{"store":"datastore02","mount-status":"notmounted","backend-type":"filesystem"}]`
	srv := pbsTestServer(t, map[string]interface{}{"/admin/datastore": json.RawMessage(list)})
	defer srv.Close()

	stores, err := pbsTestClient(srv).GetDatastores(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got, want any
	answered, _ := json.Marshal(stores)
	if json.Unmarshal(answered, &got) != nil || json.Unmarshal([]byte(list), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("answered %s, want %s", answered, list)
	}
}

func TestPBSClient_GetDatastoreStatus(t *testing.T) {
	// The second store is unmounted: PBS omits its sizes.
	data := json.RawMessage(`[{"store":"store1","total":1000,"used":500,"avail":500},{"store":"store2","mount-status":"notmounted"}]`)

	srv := pbsTestServer(t, map[string]interface{}{
		"/status/datastore-usage": data,
	})
	defer srv.Close()

	client := &PBSClient{apiClient: &apiClient{
		httpClient: srv.Client(),
		baseURL:    srv.URL,
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}

	status, err := client.GetDatastoreStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(status) != 2 || status[0].Store != "store1" || !status[0].Sized() || status[1].Sized() || status[1].MountStatus != "notmounted" {
		t.Errorf("got %+v, want store1 sized and an unmounted store2 without sizes", status)
	}
}

// What Nexara answers keeps what PBS reckons from a month of the datastore's
// RRD (status/mod.rs datastore_status): the usage history, null where it has no
// sample, the estimated full date, and the last GC's figures, bad chunks among them.
func TestPBSClient_GetDatastoreStatusKeepsPBSsEstimate(t *testing.T) {
	t.Parallel()
	const list = `[{"store":"datastore01","total":1000,"used":400,"avail":600,"mount-status":"nonremovable",` +
		`"history":[0.38,null,0.4],"history-start":1764000000,"history-delta":1800,"estimated-full-date":1790000000,` +
		`"gc-status":{"upid":null,"index-file-count":2,"index-data-bytes":4096,"disk-bytes":1024,"disk-chunks":3,` +
		`"removed-bytes":0,"removed-chunks":0,"pending-bytes":0,"pending-chunks":0,"removed-bad":1,"still-bad":2},` +
		`"backend-type":"filesystem"}]`
	srv := pbsTestServer(t, map[string]interface{}{"/status/datastore-usage": json.RawMessage(list)})
	defer srv.Close()

	status, err := pbsTestClient(srv).GetDatastoreStatus(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got, want any
	answered, _ := json.Marshal(status)
	if json.Unmarshal(answered, &got) != nil || json.Unmarshal([]byte(list), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("answered %s, want %s", answered, list)
	}
}

// PBS lists one namespace a call, the one ns names (none: the root).
func TestPBSClient_GetSnapshots(t *testing.T) {
	data := []PBSSnapshot{
		{BackupType: "vm", BackupID: "100", BackupTime: 1700000000, Size: 1024},
		{BackupType: "ct", BackupID: "200", BackupTime: 1700000001, Size: 2048},
	}

	var asked []string
	srv := pbsTestServer(t, map[string]interface{}{
		"/admin/datastore/store1/snapshots": pbsReply(func(r *http.Request) (any, *int) {
			asked = append(asked, r.URL.RawQuery)
			return data, nil
		}),
	})
	defer srv.Close()

	client := &PBSClient{apiClient: &apiClient{
		httpClient: srv.Client(),
		baseURL:    srv.URL,
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}

	for _, ns := range []string{"", "ns01/ns02"} {
		snaps, err := client.GetSnapshots(context.Background(), "store1", ns)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(snaps) != 2 || snaps[0].BackupType != "vm" {
			t.Fatalf("got %+v, want the two snapshots", snaps)
		}
	}
	if want := []string{"", "ns=ns01%2Fns02"}; !slices.Equal(asked, want) {
		t.Errorf("asked %q, want %q", asked, want)
	}
}

// The crypt mode is PBS's Content view's sum of the archives, index.json.blob
// left out; verify_state is the verification's state. PBS sends file objects,
// though its schema calls them names, so a bare name is read as one too.
func TestPBSSnapshotCryptModeAndVerifyState(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		snapshot, crypt, verify string
	}{
		{`{"files":[{"filename":"index.json.blob","crypt-mode":"none"},{"filename":"drive-scsi0.img.fidx","crypt-mode":"encrypt"}],
			"verification":{"state":"failed","upid":"x"}}`, "encrypt", "failed"},
		{`{"files":[{"filename":"index.json.blob","crypt-mode":"sign-only"},{"filename":"root.pxar.didx","crypt-mode":"sign-only"}],
			"verification":{"state":"ok"}}`, "sign-only", "ok"},
		{`{"files":[{"filename":"a.fidx","crypt-mode":"encrypt"},{"filename":"b.fidx","crypt-mode":"none"}]}`, "mixed", ""},
		{`{"files":[{"filename":"a.fidx","crypt-mode":"none"},{"filename":"client.log.blob"}]}`, "none", ""},
		{`{"files":["index.json.blob","a.fidx"]}`, "none", ""},
	} {
		var snap PBSSnapshot
		if err := json.Unmarshal([]byte(tc.snapshot), &snap); err != nil {
			t.Fatalf("%s: %v", tc.snapshot, err)
		}
		if got, state := snap.CryptMode(), snap.VerifyState(); got != tc.crypt || state != tc.verify {
			t.Errorf("%s: crypt mode %q, verify state %q; want %q, %q", tc.snapshot, got, state, tc.crypt, tc.verify)
		}
	}
}

// A job keeps its whole configuration: the object /admin/sync or /admin/verify
// answers, less the run state PBS adds to it (pbs-api-types JobScheduleStatus),
// which is read into its own fields.
func TestPBSClient_JobsKeepTheirConfiguration(t *testing.T) {
	t.Parallel()
	run := `"last-run-state":"OK","last-run-upid":"UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:syncjob:x:root@pam:",` +
		`"last-run-endtime":1700000100,"next-run":1700003600`
	srv := pbsTestServer(t, map[string]interface{}{
		"/admin/sync": json.RawMessage(`[{"id":"s-0000000a-0001","store":"datastore01","remote":"remote01",` +
			`"remote-store":"datastore02","remove-vanished":true,"group-filter":["type:ct","exclude:group:vm/100"],` + run + `}]`),
		"/admin/verify": json.RawMessage(`[{"id":"v-0000000a-0001","store":"datastore01","ns":"ns01","max-depth":0,` +
			`"ignore-verified":true,"outdated-after":30,` + run + `}]`),
	})
	defer srv.Close()
	client := pbsTestClient(srv)

	syncJobs, err := client.GetSyncJobs(context.Background())
	if err != nil || len(syncJobs) != 1 {
		t.Fatalf("GetSyncJobs = %+v, %v", syncJobs, err)
	}
	verifyJobs, err := client.GetVerifyJobs(context.Background())
	if err != nil || len(verifyJobs) != 1 {
		t.Fatalf("GetVerifyJobs = %+v, %v", verifyJobs, err)
	}
	s, v := syncJobs[0], verifyJobs[0]
	for _, tc := range []struct {
		name, config, wantConfig string
		endtime, nextRun         int64
		upid                     string
	}{
		{"sync", string(s.Config), `{"group-filter":["type:ct","exclude:group:vm/100"],"id":"s-0000000a-0001",` +
			`"remote":"remote01","remote-store":"datastore02","remove-vanished":true,"store":"datastore01"}`,
			s.LastRunEndtime, s.NextRun, s.LastRunUpid},
		{"verify", string(v.Config), `{"id":"v-0000000a-0001","ignore-verified":true,"max-depth":0,"ns":"ns01",` +
			`"outdated-after":30,"store":"datastore01"}`, v.LastRunEndtime, v.NextRun, v.LastRunUpid},
	} {
		if tc.config != tc.wantConfig {
			t.Errorf("%s config %s, want %s", tc.name, tc.config, tc.wantConfig)
		}
		if tc.endtime != 1700000100 || tc.nextRun != 1700003600 || !strings.HasPrefix(tc.upid, "UPID:pbs-01:") {
			t.Errorf("%s run state: endtime %d, next run %d, upid %q", tc.name, tc.endtime, tc.nextRun, tc.upid)
		}
	}
}

// A task list is filtered and paged on PBS: statusfilter is an array PBS reads
// from a repeated key, and total (start + rows, +1 while the page was full) is
// the only way to know more exist.
func TestPBSClient_GetTasks(t *testing.T) {
	var gotQuery url.Values
	total := 51
	srv := pbsTestServer(t, map[string]interface{}{
		"/nodes/localhost/tasks": pbsReply(func(r *http.Request) (any, *int) {
			gotQuery = r.URL.Query()
			return []PBSTask{{UPID: "UPID:node:001", Type: "garbage_collection"}}, &total
		}),
	})
	defer srv.Close()

	since := int64(1700000000)
	tasks, gotTotal, err := pbsTestClient(srv).GetTasks(context.Background(), PBSTaskQuery{
		Start: 50, Limit: 50, Since: &since, Store: "datastore01", TypeFilter: "gc",
		UserFilter: "alice@pve", StatusFilter: []string{"ok", "error"}, Running: true, Errors: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tasks) != 1 || gotTotal != 51 {
		t.Fatalf("got %d tasks and total %d, want 1 and 51", len(tasks), gotTotal)
	}
	want := url.Values{
		"start": {"50"}, "limit": {"50"}, "since": {"1700000000"}, "store": {"datastore01"},
		"typefilter": {"gc"}, "userfilter": {"alice@pve"}, "statusfilter": {"ok", "error"},
		"running": {"1"}, "errors": {"1"},
	}
	if !maps.EqualFunc(gotQuery, want, slices.Equal[[]string]) {
		t.Fatalf("PBS was asked %v, want %v", gotQuery, want)
	}

	// An empty query sends nothing, so PBS applies its own defaults.
	if _, _, err := pbsTestClient(srv).GetTasks(context.Background(), PBSTaskQuery{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(gotQuery) != 0 {
		t.Fatalf("an empty query sent %v, want nothing", gotQuery)
	}
}

// PBS counts a log's lines from 1 and answers total as the whole count. A log
// longer than one page loses its last line, which says how the task ended,
// unless the tail is read too.
func TestPBSClient_GetTaskLogReadsTheTailOfALongLog(t *testing.T) {
	const upid = "UPID:pbs-01:0000ABCD:00012345:00000000:66F00000:verify:datastore01:alice@pve:"
	tests := []struct {
		name       string
		lines      int
		wantStarts []string
		wantFirstN int
	}{
		{"short log is one read", 3, []string{"0"}, 1},
		{"long log adds the tail", 6000, []string{"0", "1001"}, 1001},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var starts []string
			srv := pbsTestServer(t, map[string]interface{}{
				"/nodes/localhost/tasks/" + upid + "/log": pbsReply(func(r *http.Request) (any, *int) {
					q := r.URL.Query()
					starts = append(starts, q.Get("start"))
					start, _ := strconv.Atoi(q.Get("start"))
					limit, _ := strconv.Atoi(q.Get("limit"))
					var out []PBSTaskLogEntry
					for n := max(start, 1); n <= tt.lines && len(out) < limit; n++ {
						out = append(out, PBSTaskLogEntry{N: n, T: "line"})
					}
					return out, &tt.lines
				}),
			})
			defer srv.Close()

			entries, total, _, err := pbsTestClient(srv).GetTaskLog(context.Background(), upid, false)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if total != tt.lines || !slices.Equal(starts, tt.wantStarts) {
				t.Fatalf("total %d from reads at %v, want %d from %v", total, starts, tt.lines, tt.wantStarts)
			}
			if entries[0].N != tt.wantFirstN || entries[len(entries)-1].N != tt.lines {
				t.Fatalf("log runs %d to %d, want %d to %d", entries[0].N, entries[len(entries)-1].N, tt.wantFirstN, tt.lines)
			}
		})
	}
}

func TestPBSClient_EmptyStoreName(t *testing.T) {
	client := &PBSClient{apiClient: &apiClient{
		baseURL:    "https://example.com",
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}

	_, err := client.GetSnapshots(context.Background(), "", "")
	if err == nil {
		t.Error("expected error for empty store name")
	}

	_, err = client.GetBackupGroups(context.Background(), "")
	if err == nil {
		t.Error("expected error for empty store name")
	}

	_, err = client.TriggerGC(context.Background(), "")
	if err == nil {
		t.Error("expected error for empty store name")
	}
}

func TestNewPBSClient_Validation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     ClientConfig
		wantErr bool
	}{
		{
			name:    "empty base URL",
			cfg:     ClientConfig{TokenID: "t", TokenSecret: "s"},
			wantErr: true,
		},
		{
			name:    "empty token ID",
			cfg:     ClientConfig{BaseURL: "https://example.com", TokenSecret: "s"},
			wantErr: true,
		},
		{
			name:    "empty token secret",
			cfg:     ClientConfig{BaseURL: "https://example.com", TokenID: "t"},
			wantErr: true,
		},
		{
			name:    "valid config",
			cfg:     ClientConfig{BaseURL: "https://example.com", TokenID: "t", TokenSecret: "s"},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewPBSClient(tt.cfg)
			if (err != nil) != tt.wantErr {
				t.Errorf("NewPBSClient() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// TestPBSClient_GetDatastoreConfigUsesConfigEndpoint: the config is read from
// /config/datastore/{store}; /admin/datastore/{store} answers its subdir list, which failed to
// decode into a 500 (see GetDatastoreConfig). The fixtures are what a live PBS 3.x returned
// for both paths, so this fails again the moment the leading segment goes back.
func TestPBSClient_GetDatastoreConfigUsesConfigEndpoint(t *testing.T) {
	const store = "datastore01"

	srv := pbsTestServer(t, map[string]interface{}{
		// The directory index, served where the old code looked.
		"/admin/datastore/" + store: []map[string]string{
			{"subdir": "catalog"}, {"subdir": "gc"}, {"subdir": "groups"},
			{"subdir": "prune"}, {"subdir": "rrd"}, {"subdir": "snapshots"},
		},
		"/config/datastore/" + store: map[string]interface{}{
			"name":           store,
			"path":           "/mnt/backup",
			"gc-schedule":    "daily",
			"prune-schedule": "weekly",
			"keep-last":      3,
			"verify-new":     true,
		},
	})
	defer srv.Close()

	client := &PBSClient{apiClient: &apiClient{
		httpClient: srv.Client(),
		baseURL:    srv.URL,
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}

	cfg, err := client.GetDatastoreConfig(context.Background(), store)
	if err != nil {
		t.Fatalf("GetDatastoreConfig: %v", err)
	}

	// Every field the UI's DatastoreConfigCard renders. Reading the directory
	// index instead would leave all of them zero — the symptom this locks.
	if cfg.Path != "/mnt/backup" {
		t.Errorf("Path = %q, want /mnt/backup", cfg.Path)
	}
	if cfg.GCSchedule != "daily" {
		t.Errorf("GCSchedule = %q, want daily", cfg.GCSchedule)
	}
	if cfg.PruneSchedule != "weekly" {
		t.Errorf("PruneSchedule = %q, want weekly", cfg.PruneSchedule)
	}
	if cfg.KeepLast != 3 {
		t.Errorf("KeepLast = %d, want 3", cfg.KeepLast)
	}
	if !cfg.VerifyNew {
		t.Error("VerifyNew = false, want true")
	}
}

// TestPBSClient_GetPruneJobs covers the read behind the datastore panel's prune
// section. /admin/prune rather than /config/prune because only the former
// carries last-run/next-run, and PBS rejects a ?store= filter on either — so
// the client returns every job and callers narrow it themselves.
func TestPBSClient_GetPruneJobs(t *testing.T) {
	// Shape taken from a live PBS 4.x response.
	srv := pbsTestServer(t, map[string]interface{}{
		"/admin/prune": []map[string]interface{}{
			{
				"id":               "default-datastore01-4f",
				"store":            "datastore01",
				"schedule":         "daily",
				"keep-daily":       14,
				"last-run-state":   "OK",
				"last-run-endtime": 1787683680,
				"next-run":         1787727600,
			},
			{
				"id":         "default-PBS-Test-Datastore-24a8b",
				"store":      "PBS-Test-Datastore",
				"schedule":   "daily",
				"keep-daily": 14,
				"keep-last":  14,
			},
		},
	})
	defer srv.Close()

	client := &PBSClient{apiClient: &apiClient{
		httpClient: srv.Client(),
		baseURL:    srv.URL,
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}

	jobs, err := client.GetPruneJobs(context.Background())
	if err != nil {
		t.Fatalf("GetPruneJobs: %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("got %d jobs, want 2", len(jobs))
	}

	j := jobs[0]
	if j.Store != "datastore01" || j.Schedule != "daily" || j.KeepDaily != 14 {
		t.Errorf("job = %+v, want store/schedule/keep-daily from the fixture", j)
	}
	// The reason for preferring /admin/prune: /config/prune carries none of these.
	if j.LastRunState != "OK" || j.LastRunEndtime != 1787683680 || j.NextRun != 1787727600 {
		t.Errorf("run state = %q/%d/%d, want OK/1787683680/1787727600 — /admin/prune's added fields",
			j.LastRunState, j.LastRunEndtime, j.NextRun)
	}
	// A job with no run recorded yet must not invent one.
	if jobs[1].LastRunState != "" || jobs[1].LastRunEndtime != 0 {
		t.Errorf("never-run job carries a last run: %+v", jobs[1])
	}
}

// A group's owner changes with a POST to the datastore's change-owner, the
// group and the new owner as form fields, as PBS's API takes them.
func TestPBSClient_ChangeBackupOwnerPostsTheGroupAndOwner(t *testing.T) {
	t.Parallel()
	var method, path string
	var form url.Values
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = r.ParseForm()
		form = r.PostForm
		_ = json.NewEncoder(w).Encode(response{Data: json.RawMessage(`null`)})
	}))
	defer srv.Close()
	client := &PBSClient{apiClient: &apiClient{
		httpClient: srv.Client(),
		baseURL:    srv.URL,
		authHeader: "PBSAPIToken=test@pam!token:secret",
	}}

	if err := client.ChangeBackupOwner(context.Background(), "datastore01", "", "vm", "121", "backup@pbs!test"); err != nil {
		t.Fatalf("ChangeBackupOwner: %v", err)
	}
	want := url.Values{"backup-type": {"vm"}, "backup-id": {"121"}, "new-owner": {"backup@pbs!test"}}
	if method != http.MethodPost || path != "/api2/json/admin/datastore/datastore01/change-owner" ||
		form.Encode() != want.Encode() {
		t.Errorf("PBS received %s %s %v, want POST /api2/json/admin/datastore/datastore01/change-owner %v",
			method, path, form, want)
	}
}

// A note travels in the form body (as PBS's own editor sends it), a group prune
// names its group and may keep hourlies, and a prune without a group is refused.
func TestPBSClient_NotesBodyAndGroupPrune(t *testing.T) {
	t.Parallel()
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got = append(got, r.Method+" "+r.URL.RawQuery+" | "+r.PostForm.Encode())
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	c := &PBSClient{apiClient: &apiClient{httpClient: srv.Client(), baseURL: srv.URL}}
	ctx := context.Background()

	if err := c.UpdateSnapshotNotes(ctx, "datastore01", "", "vm", "100", 1700000000, "line 1\nline 2"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PruneDatastore(ctx, "datastore01", PBSPruneParams{BackupType: "vm", BackupID: "100", KeepHourly: 3, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"PUT  | backup-id=100&backup-time=1700000000&backup-type=vm&notes=line+1%0Aline+2",
		"POST  | backup-id=100&backup-type=vm&dry-run=true&keep-hourly=3",
	}
	if !slices.Equal(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
	if _, err := c.PruneDatastore(ctx, "datastore01", PBSPruneParams{KeepLast: 1}); err == nil {
		t.Error("a prune without a backup group was sent")
	}
}

// Push jobs list only with sync-direction=all, which a PBS older than 3.3.0
// rejects: the parameter goes out only after /version shows a PBS that knows it.
func TestPBSClient_GetSyncJobsDirection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, version, release string
		wantQuery              string
	}{
		{"push-aware", "3.3", "7", "sync-direction=all"},
		{"first release", "3.3", "0", "sync-direction=all"},
		{"push test build", "3.2", "14", ""},
		{"no version", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var gotQuery string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api2/json/version":
					if tt.version == "" {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					raw, _ := json.Marshal(map[string]string{"version": tt.version, "release": tt.release})
					_ = json.NewEncoder(w).Encode(response{Data: raw})
				case "/api2/json/admin/sync":
					gotQuery = r.URL.RawQuery
					_ = json.NewEncoder(w).Encode(response{Data: json.RawMessage(`[{"id":"sync-1","store":"datastore01"}]`)})
				}
			}))
			defer srv.Close()
			client := &PBSClient{apiClient: &apiClient{httpClient: srv.Client(), baseURL: srv.URL, authHeader: "PBSAPIToken=test@pam!token:secret"}}

			jobs, err := client.GetSyncJobs(context.Background())
			if err != nil || len(jobs) != 1 {
				t.Fatalf("GetSyncJobs = %v, %v", jobs, err)
			}
			if gotQuery != tt.wantQuery {
				t.Errorf("query = %q, want %q", gotQuery, tt.wantQuery)
			}
		})
	}
}

// PBS's task status carries the type as "type"; the task list uses worker_type.
func TestPBSTaskStatusType(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{"type":"verificationjob"}`, `{"worker_type":"verificationjob"}`} {
		var s PBSTaskStatus
		if err := json.Unmarshal([]byte(body), &s); err != nil || s.Type != "verificationjob" {
			t.Errorf("%s -> %+v, %v", body, s, err)
		}
	}
}
