package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

const (
	migrateUPID = "UPID:pve-01:00001234:0001ABCD:65000000:qmigrate:101:user@pam!test:"
	// runningWithLocalDisk is qemu-server's preconditions answer for a running VM
	// with a disk on storage that is not shared.
	runningWithLocalDisk = `{"data":{"running":1,"local_resources":[],"local_disks":` +
		`[{"volid":"store01:vm-101-disk-0","cdrom":0,"is_unused":0,"is_attached":1}]}}`
)

// The VM migrate route moves a running VM's local disks as Proxmox's Migrate
// window does, and sends an option of a later Proxmox only to nodes that have it.
func TestMigrateVMRoute_LocalDisksAndVersionedOptions(t *testing.T) {
	t.Parallel()
	const (
		old = "pve-manager/9.2.32/0123abcd"
		now = "pve-manager/9.3.1/0123abcd"
	)
	for _, tt := range []struct {
		name, body, source, target string
		wantStatus                 int
		want                       []string
	}{
		{"local disks to a target storage", `{"target":"pve-02","online":true,"target_storage":"store02"}`, old, old,
			http.StatusOK, []string{"online=1&target=pve-02&targetstorage=store02&with-local-disks=1"}},
		{"skip_config_check, source on 9.2.32", `{"target":"pve-02","skip_config_check":true}`, old, now,
			http.StatusBadRequest, nil},
		{"skip_config_check, source on 9.3.1", `{"target":"pve-02","skip_config_check":true}`, now, old,
			http.StatusOK, []string{"skip-config-check=1&target=pve-02&with-local-disks=1"}},
		{"with_conntrack_state, target on 8.4", `{"target":"pve-02","with_conntrack_state":true}`, now,
			"pve-manager/8.4.14/0123abcd", http.StatusBadRequest, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"GET /nodes/pve-01/qemu/101/migrate":  runningWithLocalDisk,
				"POST /nodes/pve-01/qemu/101/migrate": `{"data":"` + migrateUPID + `"}`,
			}}
			path := clusterScope + "/vms/:vm_id/migrate"
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("execute:vm"), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewVMHandler(q, backupRunEncKey, nil).MigrateVM
				})
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				"GetVM":                   db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101},
				"GetNode":                 db.Node{ID: node, ClusterID: cluster, Name: "pve-01", PveVersion: tt.source},
				"GetCluster":              db.Cluster{ID: cluster},
				"GetNodeByClusterAndName": db.Node{ClusterID: cluster, Name: "pve-02", PveVersion: tt.target},
			}
			status, body := sendAs(t, app, http.MethodPost, strings.Replace(backupRoute(path), ":vm_id", testVMID, 1), tt.body)
			if status != tt.wantStatus || !slices.Equal(stub.sent(), tt.want) {
				t.Errorf("answered %d %s after sending %v; want %d after %v", status, body, stub.sent(), tt.wantStatus, tt.want)
			}
		})
	}
}

// Evacuate lets a running VM's local disks move unless the option is off; then
// the VM stays, and its result says why, instead of a task Proxmox fails.
func TestEvacuate_LocalDiskMigrationOption(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, body, wantError string
		want                  []string
	}{
		{"on by default", `{"target_node":"pve-02"}`, "", []string{"online=1&target=pve-02&with-local-disks=1"}},
		{"off", `{"target_node":"pve-02","with_local_disks":false}`, "local disk migration is off", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"GET /nodes":                          `{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`,
				"GET /nodes/pve-01/qemu":              `{"data":[{"vmid":101,"name":"linux01","status":"running"}]}`,
				"GET /nodes/pve-01/lxc":               `{"data":[]}`,
				"GET /nodes/pve-02/qemu":              `{"data":[]}`,
				"GET /nodes/pve-02/lxc":               `{"data":[]}`,
				"GET /nodes/pve-01/qemu/101/migrate":  runningWithLocalDisk,
				"POST /nodes/pve-01/qemu/101/migrate": `{"data":"` + migrateUPID + `"}`,
			}}
			path := clusterScope + "/nodes/:node_name/evacuate"
			app, _ := newPVEAppAs(t, stub.pve(), grantsOf("manage:node"), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).EvacuateNode
				})
			status, body := sendAs(t, app, http.MethodPost, strings.Replace(backupRoute(path), ":node_name", "pve-01", 1), tt.body)
			if status != http.StatusOK || !slices.Equal(stub.sent(), tt.want) {
				t.Errorf("answered %d %s after sending %v; want 200 after %v", status, body, stub.sent(), tt.want)
			}
			if tt.wantError != "" && !strings.Contains(string(body), tt.wantError) {
				t.Errorf("answered %s, want the VM's result to say %q", body, tt.wantError)
			}
		})
	}
}

// The Migrate dialog asks this before it offers a target storage.
func TestVMMigratePreconditionsRoute(t *testing.T) {
	t.Parallel()
	stub := &pve93Stub{answers: map[string]string{"GET /nodes/pve-01/qemu/101/migrate": runningWithLocalDisk}}
	path := clusterScope + "/vms/:vm_id/migrate"
	app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("view:vm"), fiber.MethodGet, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMHandler(q, backupRunEncKey, nil).GetVMMigratePreconditions
		})
	cluster, node := uuid.MustParse(testClusterID), uuid.New()
	dbtx.lookups = map[string]any{
		"GetVM":      db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101},
		"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
		"GetCluster": db.Cluster{ID: cluster},
	}
	status, body := sendAs(t, app, http.MethodGet, strings.Replace(backupRoute(path), ":vm_id", testVMID, 1), "")
	const want = `{"running":true,"local_disks":[{"volid":"store01:vm-101-disk-0","cdrom":false,"unused":false}],` +
		`"moves_local_disks":true}`
	if status != http.StatusOK || strings.TrimSpace(string(body)) != want {
		t.Errorf("answered %d %s, want 200 %s", status, body, want)
	}
}
