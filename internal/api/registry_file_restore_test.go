package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// fileRestoreRouteCount is how many endpoints registerFileRestoreEndpoints declares.
const fileRestoreRouteCount = 2

// The file listing asks the archive's node for its volume and the base64
// filepath, answers Proxmox's 503 (the restore VM starting) as 503, and takes
// manage:backup plus view on the archive's kind.
func TestFileRestoreList(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vm/101/2026-11-24T01:00:04Z"
	list := "GET /api2/json/nodes/pve-01/storage/store01/file-restore/list"
	for _, tc := range []struct {
		name     string
		grants   map[string]bool
		starting bool
		status   int
		calls    []string
	}{
		{"a directory", grantsOf("manage:backup", "view:vm"), false, 200, []string{list}},
		{"a restore VM still starting", grantsOf("manage:backup", "view:vm"), true, 503, []string{list}},
		{"without view on the guest kind", grantsOf("manage:backup"), false, 403, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{fileRestoreStarting: tc.starting}
			app, dbtx := newBackupAppAs(t, &backupRunPVE{handle: pve.handle}, tc.grants,
				fiber.MethodGet, clusterScope+"/backup-archives/file-restore", (*handlers.BackupHandler).ListArchiveFiles)
			pve01 := uuid.New()
			dbtx.lookups = map[string]any{"GetPVEBackupArchive": db.GetPVEBackupArchiveRow{
				ClusterID: uuid.MustParse(testClusterID), Storage: "store01", Volid: volid, GuestType: "qemu",
				Vmid: pgtype.Int4{Int32: 101, Valid: true}, ListingState: "listed", ListingReadNode: "pve-01"}}
			dbtx.lists = map[string][]any{
				"ListNodesByCluster":        {db.Node{ID: pve01, Name: "pve-01", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true}},
			}
			q := url.Values{"volid": {volid}, "node": {""}, "filepath": {"L2V0Yw=="}}
			req := httptest.NewRequest(http.MethodGet, backupRoute(clusterScope+"/backup-archives/file-restore")+"?"+q.Encode(), nil)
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
			if tc.status == 200 {
				if got := pve.fileRestoreQuery; got.Get("volume") != volid || got.Get("filepath") != "L2V0Yw==" {
					t.Errorf("Proxmox was asked %v, want the volume and the base64 path", got)
				}
				if !strings.Contains(string(answer), `"leaf":true`) || !strings.Contains(string(answer), `"total":2`) {
					t.Errorf("answer %s, want two entries with a boolean leaf", answer)
				}
			}
		})
	}
}

// A path is "/" or base64 up to 4096 characters, which bounds what a mint parks in Redis.
func TestFileRestorePathBounds(t *testing.T) {
	t.Parallel()
	e := declaredEndpoint(t, fiber.MethodGet, clusterScope+"/backup-archives/file-restore")
	prop := e.Parameters["filepath"]
	if prop.MaxLength == nil || *prop.MaxLength != 4096 {
		t.Errorf("filepath MaxLength = %v, want 4096", prop.MaxLength)
	}
	re := regexp.MustCompile(prop.Pattern)
	for path, want := range map[string]bool{"/": true, "L2V0Yw==": true, "not base64!": false, "../etc": false, "": false} {
		if re.MatchString(path) != want {
			t.Errorf("filepath %q accepted = %v, want %v", path, !want, want)
		}
	}
}
