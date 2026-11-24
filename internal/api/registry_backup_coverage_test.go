package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// jobsPVE answers the cluster's backup jobs (backup-a enabled, backup-b
// disabled) and the guests each covers, or fails every job read when down.
func jobsPVE(down bool) func(w http.ResponseWriter, r *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		reply := map[string]string{
			"/api2/json/cluster/backup":                           `[{"id":"backup-a","enabled":1},{"id":"backup-b","enabled":0}]`,
			"/api2/json/cluster/backup/backup-a/included_volumes": `{"children":[{"id":101,"type":"qemu","name":"linux01"}]}`,
			"/api2/json/cluster/backup/backup-b/included_volumes": `{"children":[{"id":102,"type":"qemu","name":"linux02"}]}`,
		}[r.URL.Path]
		if r.Method != http.MethodGet || reply == "" {
			return false
		}
		if down {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":` + reply + `}`))
		return true
	}
}

// Coverage says, per guest, whether a backup job that runs covers it — null
// when the cluster's jobs could not be read — and how its newest runs went,
// counting none from before an earlier guest under its VMID was destroyed.
func TestBackupCoverageAddsJobsAndRuns(t *testing.T) {
	t.Parallel()
	cluster := uuid.MustParse(testClusterID)
	for _, tc := range []struct {
		name string
		down bool
		in   map[int32]*bool // in_backup_job per VMID
	}{
		{"jobs read", false, map[int32]*bool{101: new(true), 102: new(false), 103: new(false)}},
		{"jobs unread", true, map[int32]*bool{101: nil, 102: nil, 103: nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pve := &backupRunPVE{handle: jobsPVE(tc.down), listed: []auth.ScopedPermission{
				{Action: "view", Resource: "backup", ScopeType: "cluster", ScopeID: testClusterID},
			}}
			app, dbtx := newBackupAppAs(t, pve, grantsOf("view:backup"), fiber.MethodGet, pathPrefix+"backup-coverage",
				(*handlers.BackupHandler).GetBackupCoverage)
			guest := func(vmid int32) any {
				return db.ListAllVMsRow{ID: uuid.New(), ClusterID: cluster, Vmid: vmid, Name: "linux01", Type: "qemu",
					Status: "running", ClusterName: "cluster01"}
			}
			finished := func(day int) time.Time { return time.Date(2026, 11, day, 1, 0, 0, 0, time.UTC) }
			dbtx.lists = map[string][]any{
				"ListAllVMs":                            {guest(101), guest(102), guest(103)},
				"ListClusters":                          {db.Cluster{ID: cluster, Name: "cluster01", IsActive: true}},
				"ListStoragePoolsByCluster":             {},
				"ListPVEBackupListingsByCluster":        {},
				"ListPBSServers":                        {},
				"ListPVEBackupArchiveSummaryForCluster": {},
				"ListGuestBackupRuns": {
					db.ListGuestBackupRunsRow{ClusterID: cluster, Vmid: 101, Status: "failed", FinishedAt: finished(23)},
					db.ListGuestBackupRunsRow{ClusterID: cluster, Vmid: 101, Status: "failed", FinishedAt: finished(22)},
					db.ListGuestBackupRunsRow{ClusterID: cluster, Vmid: 101, Status: "completed", FinishedAt: finished(21)},
				},
				"ListGuestLifecycleEvents": {db.ListGuestLifecycleEventsRow{Vmid: 101, IsDestroy: true,
					CreatedAt: finished(22).Add(time.Hour), TaskStatus: "completed", TaskExitStatus: "OK"}},
			}

			req := httptest.NewRequest(http.MethodGet, pathPrefix+"backup-coverage", nil)
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 30 * time.Second, FailOnTimeout: true})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			var body struct {
				Items []struct {
					VMID        int32 `json:"vmid"`
					InBackupJob *bool `json:"in_backup_job"`
					LastRun     *struct {
						Status string `json:"status"`
					} `json:"last_run"`
					FailedRuns int `json:"failed_runs"`
				} `json:"items"`
			}
			err = json.NewDecoder(resp.Body).Decode(&body)
			_ = resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusOK || len(body.Items) != 3 {
				t.Fatalf("status %d, %d entries, decode %v; want 200 and 3", resp.StatusCode, len(body.Items), err)
			}
			for _, e := range body.Items {
				if want := tc.in[e.VMID]; (want == nil) != (e.InBackupJob == nil) || (want != nil && *want != *e.InBackupJob) {
					t.Errorf("VMID %d: in_backup_job = %v, want %v", e.VMID, ptrText(e.InBackupJob), ptrText(want))
				}
				if e.VMID == 101 && (e.LastRun == nil || e.LastRun.Status != "failed" || e.FailedRuns != 1) {
					t.Errorf("VMID 101: last run %+v, %d failures in a row; want failed, 1 since the destroy",
						e.LastRun, e.FailedRuns)
				}
			}
			if args := dbtx.queried["ListGuestBackupRuns"]; len(args) == 0 || !slices.Equal(args[0].([]uuid.UUID), []uuid.UUID{cluster}) {
				t.Errorf("the runs were read for %v, want the caller's cluster", args)
			}
		})
	}
}

// With a VMID the job list is the jobs that cover that guest, by Proxmox's own
// answer (which jobs count is TestMembership's).
func TestBackupJobsOfAGuest(t *testing.T) {
	t.Parallel()
	pve := &backupRunPVE{handle: jobsPVE(false)}
	app, _ := newBackupAppAs(t, pve, grantsOf("view:backup"), fiber.MethodGet, clusterScope+"/backup-jobs",
		(*handlers.BackupHandler).ListBackupJobs)
	for vmid, want := range map[string][]string{"101": {"backup-a"}} {
		req := httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/backup-jobs")+"?vmid="+vmid, nil)
		req.Header.Set("X-Test-User", "yes")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("app.Test: %v", err)
		}
		var body struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		err = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		got := make([]string, 0, len(body.Items))
		for _, j := range body.Items {
			got = append(got, j.ID)
		}
		if err != nil || resp.StatusCode != http.StatusOK || !slices.Equal(got, want) {
			t.Errorf("vmid %s: status %d, jobs %v (%v); want %v", vmid, resp.StatusCode, got, err, want)
		}
	}
}

func ptrText(b *bool) string {
	if b == nil {
		return "null"
	}
	return strconv.FormatBool(*b)
}
