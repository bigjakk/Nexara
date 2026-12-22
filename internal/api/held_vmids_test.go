package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// A VMID kept for a customer's container goes to no new guest, whichever route makes one: a guest there
// would end the customer's machine. Only a restore of a container, the way back, may use it. Why it is kept
// is told only to those who may see the portal's containers.
func TestAHeldVMIDGoesToNoNewGuest(t *testing.T) {
	t.Parallel()
	const (
		volid = "store01:backup/vzdump-lxc-9001-2026_11_24-01_00_04.tar.zst"
		upid  = `{"data":"UPID:pve-01:00001234:0001ABCD:65000000:vzcreate:9001:user@pam!test:"}`
		kept  = "VMID 9001 is kept for a customer's container whose restore failed. Restore its backup there, or detach it in Admin > Portal first."
		vmVol = "store01:backup/vzdump-qemu-9001-2026_11_24-01_00_04.vma.zst"
		pbs   = `{"pbs_server_id":"` + testPBSServerID + `","backup_type":"vm","backup_id":"9001","backup_time":1700000000,` +
			`"datastore":"datastore01","target_node":"pve-01","vmid":9001}`
		imp = `{"node":"pve-01","storage":"store01","volume":"store01:import/linux01.ova","target_node":"pve-01","target_storage":"store02"`
	)
	type handler = func(fiber.Ctx, *apischema.Params) error
	vm := func(q *db.Queries) *handlers.VMHandler { return handlers.NewVMHandler(q, backupRunEncKey, nil) }
	ct := func(q *db.Queries) *handlers.ContainerHandler {
		return handlers.NewContainerHandler(q, backupRunEncKey, nil)
	}
	start := func(q *db.Queries) handler {
		return handlers.NewVMImportHandler(q, backupRunEncKey, nil).StartVMImport
	}
	restore := func(q *db.Queries) handler {
		return handlers.NewBackupHandler(q, backupRunEncKey, nil).RestoreBackupArchive
	}
	vms := clusterScope + "/vms"
	for _, tt := range []struct {
		name, method, path, grants, body string
		bind                             func(*db.Queries) handler
		status                           int
		says                             string // in the answer
	}{
		{"VM create", "POST", vms, "manage:vm", `{"node":"pve-01","vmid":9001}`,
			func(q *db.Queries) handler { return vm(q).CreateVM }, 409, kept},
		{"container create", "POST", containerScope, "manage:container",
			`{"node":"pve-01","vmid":9001,"hostname":"linux01","ostemplate":"store01:vztmpl/linux.tar.zst"}`,
			func(q *db.Queries) handler { return ct(q).CreateContainer }, 409, kept},
		{"VM clone", "POST", vms + "/:vm_id/clone", "manage:vm", `{"new_id":9001}`,
			func(q *db.Queries) handler { return vm(q).CloneVM }, 409, kept},
		{"container clone", "POST", containerScope + "/:ct_id/clone", "manage:container", `{"new_id":9001}`,
			func(q *db.Queries) handler { return ct(q).CloneContainer }, 409, kept},
		{"VM clone to template", "POST", vms + "/:vm_id/clone-to-template", "manage:vm", `{"new_id":9001}`,
			func(q *db.Queries) handler { return vm(q).CloneToTemplate }, 409, kept},
		{"container clone to template", "POST", containerScope + "/:ct_id/clone-to-template", "manage:container", `{"new_id":9001}`,
			func(q *db.Queries) handler { return ct(q).CloneToTemplate }, 409, kept},
		{"import", "POST", importScope, "manage:vm_import manage:vm", imp + `,"vmid":9001}`, start, 409, kept},
		{"migration from another cluster", "POST", migrationScope, "manage:migration", `{"source_cluster_id":"` + testTargetClusterID +
			`","target_cluster_id":"` + testClusterID + `","source_node":"pve-01","target_node":"pve-01","vmid":101,` +
			`"vm_type":"lxc","migration_type":"cross-cluster","target_vmid":9001}`,
			func(q *db.Queries) handler {
				return handlers.NewMigrationHandler(context.Background(), q, backupRunEncKey, nil, nil).Create
			}, 409, kept},

		{"restore of a VM's archive", "POST", clusterScope + "/backup-archives/restore", "manage:backup",
			`{"volid":"` + vmVol + `","backup_type":"vm","target_node":"pve-01","vmid":9001}`, restore, 409, kept},
		{"restore of a VM from PBS", "POST", clusterScope + "/restore", "manage:backup view:backup", pbs,
			func(q *db.Queries) handler { return handlers.NewBackupHandler(q, backupRunEncKey, nil).RestoreBackup }, 409, kept},
		{"VM create, by one who may not see the portal", "POST", vms, "manage:vm view:container", `{"node":"pve-01","vmid":9001}`,
			func(q *db.Queries) handler { return vm(q).CreateVM }, 409, "VMID 9001 is reserved. Choose another."},
		{"VM create, the kept VMIDs unread", "POST", vms, "manage:vm", `{"node":"pve-01","vmid":9001}`,
			func(q *db.Queries) handler { return vm(q).CreateVM }, 503, "could not be read"},

		// Proxmox suggests 9001, and 9002 is a guest's.
		{"next VMID", "GET", clusterScope + "/next-vmid", "view:vm", "", func(q *db.Queries) handler { return vm(q).GetNextVMID },
			200, `{"vmid":9003}`},
		{"import with no VMID", "POST", importScope, "manage:vm_import manage:vm", imp + `}`, start, 500, "record import job"},

		{"staff restore", "POST", clusterScope + "/backup-archives/restore", "manage:backup",
			`{"volid":"` + volid + `","backup_type":"ct","target_node":"pve-01","vmid":9001,"target_storage":"store01"}`, restore, 200, "restoring"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"GET /cluster/nextid":                                `{"data":"9001"}`,
				"GET /cluster/resources":                             `{"data":[{"type":"qemu","vmid":9002,"node":"pve-01"}]}`,
				"GET /nodes/pve-01/storage/store01/import-metadata":  `{"data":{"type":"vm","source":"ova","create-args":{},"disks":{},"net":{}}}`,
				"GET /nodes/pve-01/storage/store01/content/" + volid: `{"data":{"format":"tar.zst","size":1024}}`,
				"GET /nodes/pve-01/storage/store01/content/" + vmVol: `{"data":{"format":"vma.zst","size":1024}}`,
				"GET /storage":                      `{"data":[{"storage":"store02","type":"pbs","server":"pbs01.example.com","datastore":"datastore01","content":"backup"}]}`,
				"POST /nodes/pve-01/qemu":           upid,
				"POST /nodes/pve-01/lxc":            upid,
				"POST /nodes/pve-01/qemu/101/clone": upid,
				"POST /nodes/pve-01/lxc/101/clone":  upid,
			}}
			if tt.says == kept {
				tt.grants += " manage:portal view:container"
			}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(strings.Fields(tt.grants)...), tt.method, tt.path, tt.bind)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			archive := db.GetPVEBackupArchiveRow{ClusterID: cluster, Storage: "store01", Volid: volid, GuestType: "lxc", ListingState: "listed", ListingReadNode: "pve-01"}
			if strings.Contains(tt.body, vmVol) {
				archive.Volid, archive.GuestType = vmVol, "qemu"
			}
			pbs01 := db.PbsServer{ID: uuid.MustParse(testPBSServerID), Name: "pbs01", ApiUrl: "https://pbs01.example.com:8007"}
			guest := db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: "qemu"}
			dbtx.lookups = map[string]any{
				"GetVM": guest, "GetContainer": guest, "GetCluster": db.Cluster{ID: cluster},
				"GetNode":                 db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
				"GetNodeByClusterAndName": db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
				"InsertVMImportJob":       errors.New("the import stops at the row it asked to write"),
				"GetPVEBackupArchive":     archive, "GetPBSServer": pbs01,
			}
			dbtx.lists = map[string][]any{
				"ListHeldPortalVMIDs":       {db.ListHeldPortalVMIDsRow{Vmid: 9001}},
				"ListNodesByCluster":        {db.Node{ID: node, Name: "pve-01", Status: "online"}},
				"ListStoragePoolsByCluster": {db.StoragePool{Storage: "store01", NodeID: node, Active: true}},
				"ListPBSServers":            {pbs01},
			}
			if tt.status == 503 {
				dbtx.lists["ListHeldPortalVMIDs"] = []any{errors.New("connection refused")}
			}
			target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID, ":ct_id", testVMID).Replace(tt.path)
			status, body := sendAs(t, app, tt.method, target, tt.body)

			wayBack, sent := tt.name == "staff restore", stub.sent()
			answer := strings.ReplaceAll(string(body), `\u003e`, ">")
			if status != tt.status || !strings.Contains(answer, tt.says) || (len(sent) == 1) != wayBack {
				t.Errorf("answered %d %s after sending %v; want %d saying %q", status, answer, sent, tt.status, tt.says)
			}
			// The VMIDs asked about are those of the cluster the new guest goes to.
			if asked := dbtx.queried["ListHeldPortalVMIDs"]; !wayBack && !slices.Equal(asked, []any{cluster}) {
				t.Errorf("asked for the held VMIDs of %v, want %s", asked, cluster)
			}
			if job := dbtx.askedWith["InsertVMImportJob"]; job != nil && !slices.Contains(job, any(int32(9003))) {
				t.Errorf("the import recorded %v, want VMID 9003", job)
			}
		})
	}
}
