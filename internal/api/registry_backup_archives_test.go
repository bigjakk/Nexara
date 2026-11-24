package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/auth"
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
