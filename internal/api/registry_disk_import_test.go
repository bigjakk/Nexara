package api

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// vmDiskImportRouteCount is how many endpoints registerVMDiskImportEndpoint declares.
const vmDiskImportRouteCount = 1

// Import Hard Disk needs manage:vm and manage:vm_import together: the second is what
// keeps a manage:vm holder from reading an import source it has no grant on.
func TestDiskImportNeedsBothGrants(t *testing.T) {
	t.Parallel()
	e := declaredEndpoint(t, fiber.MethodPost, clusterScope+"/vms/:vm_id/disks/import")
	got := make([]string, 0, len(e.Permissions.AllOf))
	for _, c := range e.Permissions.AllOf {
		got = append(got, c.String())
	}
	if !slices.Equal(got, []string{"manage:vm", "manage:vm_import"}) {
		t.Errorf("the route needs %v, want manage:vm and manage:vm_import", got)
	}
}

// The route lists the source on the VM's node, reads the config, posts the drive
// string to the asynchronous config API and tracks its task; a source the node does
// not list is refused before anything is posted.
func TestDiskImportRoute(t *testing.T) {
	t.Parallel()
	const node = "/api2/json/nodes/pve-01/"
	tests := []struct {
		name, body  string
		wantStatus  int
		wantPosted  string // the scsi1 value; "" means nothing was posted
		wantRequest []string
		guestType   string // "" is qemu
		postStatus  int    // Proxmox's answer to the POST; 0 is success
		postBody    string
	}{
		{"listed image", `{"source":"store02:import/disk.qcow2","target_storage":"store01","bus":"scsi","format":"raw","options":"discard=on,cache=none"}`,
			200, "store01:0,import-from=store02:import/disk.qcow2,format=raw,cache=none,discard=on",
			[]string{"GET " + node + "storage/store02/content", "GET " + node + "qemu/101/config", "POST " + node + "qemu/101/config"}, "", 0, ""},
		{name: "a container", guestType: "lxc", body: `{"source":"store02:import/disk.qcow2","target_storage":"store01","bus":"scsi"}`, wantStatus: 404},
		{name: "a stale digest at Proxmox", postStatus: 500, postBody: `{"data":null,"message":"checksum mismatch (file change by other user?)"}`,
			body: `{"source":"store02:import/disk.qcow2","target_storage":"store01","bus":"scsi"}`, wantStatus: 409, wantPosted: "store01:0,import-from=store02:import/disk.qcow2"},
		{"another volume", `{"source":"store02:import/other.qcow2","target_storage":"store01","bus":"scsi"}`, 400, "",
			[]string{"GET " + node + "storage/store02/content"}, "", 0, ""},
		{"a guest's disk", `{"source":"store01:101/vm-101-disk-0.raw","target_storage":"store01","bus":"scsi"}`, 400, "", nil, "", 0, ""},
		{"a second import-from", `{"source":"store02:import/disk.qcow2","target_storage":"store01","bus":"scsi","options":"import-from=store01:101/vm-9-disk-0.raw"}`, 400, "", nil, "", 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pve := &accessUpdatePVE{}
			pve.reply(node+"storage/store02/content", `{"data":[{"volid":"store02:import/disk.qcow2","format":"qcow2","content":"import","size":1024}]}`)
			pve.reply(node+"qemu/101/config", `{"data":{"digest":"aabbccddeeff00112233445566778899aabbccdd","scsi0":"store01:vm-101-disk-0,size=8G"}}`)
			pve.reply("POST "+node+"qemu/101/config", `{"data":"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:qmconfig:101:user@pam!test:"}`)
			if tt.postStatus != 0 {
				pve.refuse("POST "+node+"qemu/101/config", tt.postStatus, tt.postBody)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			nodeID, guestID := uuid.New(), uuid.New()
			d := blockJobsDB{
				accessUpdateDB: store,
				vm:             db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: nodeID, Vmid: 101, Name: "linux01", Type: cmp.Or(tt.guestType, "qemu")},
				node:           db.Node{ID: nodeID, ClusterID: store.cluster.ID, Name: "pve-01"},
			}
			path := clusterScope + "/vms/:vm_id/disks/import"
			e := declaredEndpoint(t, fiber.MethodPost, path)
			e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).ImportDisk
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			app := newRegistryApp(t, noAuth(), e)

			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String()).Replace(path)
			req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(tt.body))
			req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			if status, body := sendBody(t, app, req); status != tt.wantStatus {
				t.Fatalf("status = %d (%s), want %d", status, body, tt.wantStatus)
			}
			posted := ""
			for _, r := range pve.requests() {
				if r.method == http.MethodPost {
					posted = r.form.Get("scsi1")
					if r.form.Get("digest") == "" {
						t.Error("the import was posted without the digest of the read that chose its slot")
					}
				}
			}
			if posted != tt.wantPosted {
				t.Errorf("scsi1 = %q, want %q", posted, tt.wantPosted)
			}
			if tt.wantRequest != nil && !slices.Equal(pve.lines(), tt.wantRequest) {
				t.Errorf("requests to Proxmox = %q, want %q", pve.lines(), tt.wantRequest)
			}
			if tt.wantStatus == 200 {
				row := oneAccessAuditRow(t, store.auditRows())
				// source and upid are what removing the import source counts a running disk import by.
				if row.action != "disk_import" || !strings.Contains(row.details, `"options":"discard=on,cache=none"`) ||
					!strings.Contains(row.details, `"format":"raw"`) || !strings.Contains(row.details, `"source":`) ||
					!strings.Contains(row.details, `"upid":`) {
					t.Errorf("audit row = %+v, want disk_import with the format, options, source and upid", row)
				}
			}
		})
	}
}
