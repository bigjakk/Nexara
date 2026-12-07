package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// backupJobDetailRouteCount is how many endpoints registerBackupJobDetailEndpoints declares.
const backupJobDetailRouteCount = 1

// Job Detail reads the job's included_volumes live and answers the whole tree:
// an excluded disk keeps Proxmox's reason, and view:backup is the gate.
func TestBackupJobVolumesAnswersTheTreeBehindViewBackup(t *testing.T) {
	t.Parallel()
	const tree = `{"data":{"children":[{"id":101,"type":"qemu","name":"linux01","leaf":0,"children":[` +
		`{"id":"101:scsi0","name":"store01:vm-101-disk-0","included":1,"reason":"backup=yes","leaf":1},` +
		`{"id":"101:scsi1","name":"store01:vm-101-disk-1","included":0,"reason":"backup=no","leaf":1}]}]}}`
	path := clusterScope + "/backup-jobs/:job_id/included-volumes"
	for _, tt := range []struct {
		name   string
		grants []string
		want   int
	}{
		{"view:backup", []string{"view:backup"}, http.StatusOK},
		{"without view:backup", []string{"view:vm"}, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var asked string
			pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
				if !strings.HasSuffix(r.URL.Path, "/included_volumes") {
					return false
				}
				asked = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tree))
				return true
			}}
			app, _ := newPVEAppAs(t, pve, grantsOf(tt.grants...), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewBackupHandler(q, backupRunEncKey, nil).GetBackupJobVolumes
				})
			status, body := sendAs(t, app, http.MethodGet, backupRoute(path), "")
			if status != tt.want {
				t.Fatalf("answered %d %s, want %d", status, body, tt.want)
			}
			if tt.want != http.StatusOK {
				return
			}
			if asked != "/api2/json/cluster/backup/backup-1a2b3c4d/included_volumes" {
				t.Errorf("asked %q, want the job's included_volumes", asked)
			}
			if !strings.Contains(string(body), `"id":"scsi1","name":"store01:vm-101-disk-1","included":false,"reason":"backup=no"`) {
				t.Errorf("body %s does not carry the excluded disk's reason", body)
			}
		})
	}
}
