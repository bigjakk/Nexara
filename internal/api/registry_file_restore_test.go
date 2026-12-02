package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// fileRestoreRouteCount is how many endpoints registerFileRestoreEndpoints declares.
const fileRestoreRouteCount = 4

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

// A file restore download is minted on the archive route and redeemed once, in
// the browser that minted it: Proxmox is asked for the volume and the base64
// path (tar=1 only when asked), the bytes arrive as sent, a directory is named
// by its archive kind, and the download is audited with its path.
func TestFileRestoreDownload(t *testing.T) {
	t.Parallel()
	const volid = "store01:backup/vm/101/2026-11-24T01:00:04Z"
	download := "GET /api2/json/nodes/pve-01/storage/store01/file-restore/download"
	for _, tc := range []struct {
		name, filepath, path, file string
		tar, directory             bool
		wantTar                    string
	}{
		{"a file", "L2V0Yy9ob3N0cw==", "/etc/hosts", "hosts", false, false, ""},
		{"a directory as tar.zst", "L2V0Yw==", "/etc", "etc.tar.zst", true, true, "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pve := &restorePVE{}
			run := &backupRunPVE{handle: pve.handle}
			dbtx, auth := newPVEStack(t, run, grantsOf("manage:backup", "view:vm"))
			encrypted, err := crypto.Encrypt("token-secret-value", backupRunEncKey)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}
			pve01 := uuid.New()
			dbtx.lookups = map[string]any{
				"GetPVEBackupArchive": db.GetPVEBackupArchiveRow{ClusterID: uuid.MustParse(testClusterID), Storage: "store01",
					Volid: volid, GuestType: "qemu", ListingState: "listed", ListingReadNode: "pve-01"},
				"GetCluster": db.Cluster{ID: uuid.MustParse(testClusterID), Name: "cluster01", ApiUrl: run.srv.URL,
					TokenID: "user@pam!test", TokenSecretEncrypted: encrypted, IsActive: true},
			}
			dbtx.lists = map[string][]any{
				"ListNodesByCluster":        {db.Node{ID: pve01, Name: "pve-01", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: pve01, Active: true}},
			}
			q := db.New(dbtx)
			backup := handlers.NewBackupHandler(q, backupRunEncKey, nil)
			tickets := handlers.NewDownloadTickets(redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()}),
				everySessionIsLive(), &stubRBACEngine{grants: grantsOf("manage:backup", "view:vm")})
			backup.UseDownloads(tickets)
			mint := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/backup-archives/file-restore/download")
			mint.Handler = backup.MintArchiveFileDownload
			redeem := declaredEndpoint(t, fiber.MethodGet, pathPrefix+"downloads/:ticket")
			redeem.Handler = tickets.Redeem
			app := newRegistryApp(t, auth, mint, redeem)

			body, _ := json.Marshal(map[string]any{"volid": volid, "node": "", "filepath": tc.filepath, "tar": tc.tar, "directory": tc.directory})
			req := httptest.NewRequest(http.MethodPost, backupRoute(clusterScope+"/backup-archives/file-restore/download"), strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Test-User", "yes")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != 200 {
				t.Fatalf("mint: %v, status %d", err, resp.StatusCode)
			}
			var minted struct{ Ticket string }
			_ = json.NewDecoder(resp.Body).Decode(&minted)
			if len(pve.requests()) != 0 {
				t.Fatalf("minting asked Proxmox %q, want nothing until the redeem", pve.requests())
			}
			get := httptest.NewRequest(http.MethodGet, "/api/v1/downloads/"+minted.Ticket, nil)
			for _, c := range resp.Cookies() {
				get.AddCookie(c)
			}
			got, err := app.Test(get)
			if err != nil {
				t.Fatalf("redeem: %v", err)
			}
			data, _ := io.ReadAll(got.Body)
			if got.StatusCode != 200 || string(data) != "file-bytes" ||
				!strings.Contains(got.Header.Get("Content-Disposition"), `filename="`+tc.file+`"`) {
				t.Fatalf("redeem: status %d, %q, %q", got.StatusCode, data, got.Header.Get("Content-Disposition"))
			}
			if !slices.Equal(pve.requests(), []string{download}) {
				t.Fatalf("Proxmox was asked %q", pve.requests())
			}
			if q := pve.fileRestoreQuery; q.Get("volume") != volid || q.Get("filepath") != tc.filepath || q.Get("tar") != tc.wantTar {
				t.Errorf("Proxmox's query %v, want the volume, the base64 path and tar=%q", q, tc.wantTar)
			}
			audits := dbtx.decodedAudits(t)
			if len(audits) != 1 || audits[0].action != "file_restore_download" || audits[0].details["path"] != tc.path {
				t.Errorf("audit rows %+v, want one file_restore_download naming %s", audits, tc.path)
			}
		})
	}
}
