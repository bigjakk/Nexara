package api

import (
	"context"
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

// The guest migrate routes send Proxmox's options: a running VM's local disks move
// as Proxmox's Migrate window does, bwlimit goes whenever given (0 too), a
// container's restart migration takes its storage, timeout and config check, and
// an option of a later Proxmox goes only to nodes that have it.
func TestMigrateRoutes_LocalDisksAndVersionedOptions(t *testing.T) {
	t.Parallel()
	const (
		old = "pve-manager/9.2.30/0123abcd"
		now = "pve-manager/9.3.1/0123abcd"
	)
	for _, tt := range []struct {
		name, kind, body, source, target string
		wantStatus                       int
		want                             []string
	}{
		{"local disks to a target storage", "qemu", `{"target":"pve-02","online":true,"target_storage":"store02"}`,
			old, old, http.StatusOK, []string{"online=1&target=pve-02&targetstorage=store02&with-local-disks=1"}},
		{"skip_config_check, source on 9.2.30", "qemu", `{"target":"pve-02","skip_config_check":true}`, old, now,
			http.StatusBadRequest, nil},
		{"skip_config_check, source on 9.3.1", "qemu", `{"target":"pve-02","skip_config_check":true}`, now, old,
			http.StatusOK, []string{"skip-config-check=1&target=pve-02&with-local-disks=1"}},
		{"with_conntrack_state, target on 8.4", "qemu", `{"target":"pve-02","with_conntrack_state":true}`, now,
			"pve-manager/8.4.14/0123abcd", http.StatusBadRequest, nil},
		{"no bandwidth limit", "qemu", `{"target":"pve-02","bwlimit":0}`, old, old, http.StatusOK,
			[]string{"bwlimit=0&target=pve-02&with-local-disks=1"}},
		{"container restart migration", "lxc", `{"target":"pve-02","online":true,"target_storage":"store02",` +
			`"bwlimit":10240,"timeout":60,"skip_config_check":true}`, now, old, http.StatusOK,
			[]string{"bwlimit=10240&restart=1&skip-config-check=1&target=pve-02&target-storage=store02&timeout=60"}},
		{"container skip_config_check, source on 9.2.30", "lxc", `{"target":"pve-02","skip_config_check":true}`,
			old, now, http.StatusBadRequest, nil},
		{"container skip_config_check, source of unknown version", "lxc", `{"target":"pve-02","skip_config_check":true}`,
			"", now, http.StatusBadRequest, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"GET /nodes/pve-01/qemu/101/migrate":             runningWithLocalDisk,
				"POST /nodes/pve-01/" + tt.kind + "/101/migrate": `{"data":"` + migrateUPID + `"}`,
				// No bandwidth limit is configured, so any bwlimit lifts none.
				"GET /cluster/options": `{"data":{}}`, "GET /storage": `{"data":[]}`,
			}}
			path, grant, lookup := clusterScope+"/vms/:vm_id/migrate", "execute:vm", "GetVM"
			bind := func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewVMHandler(q, backupRunEncKey, nil).MigrateVM
			}
			if tt.kind == "lxc" {
				path, grant, lookup = containerScope+"/:ct_id/migrate", "execute:container", "GetContainer"
				bind = func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewContainerHandler(q, backupRunEncKey, nil).MigrateContainer
				}
			}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(grant), fiber.MethodPost, path, bind)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				lookup:                    db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: tt.kind},
				"GetNode":                 db.Node{ID: node, ClusterID: cluster, Name: "pve-01", PveVersion: tt.source},
				"GetCluster":              db.Cluster{ID: cluster},
				"GetNodeByClusterAndName": db.Node{ClusterID: cluster, Name: "pve-02", PveVersion: tt.target},
			}
			target := strings.NewReplacer(":vm_id", testVMID, ":ct_id", testVMID).Replace(backupRoute(path))
			status, body := sendAs(t, app, http.MethodPost, target, tt.body)
			if status != tt.wantStatus || !slices.Equal(stub.sent(), tt.want) {
				t.Errorf("answered %d %s after sending %v; want %d after %v", status, body, stub.sent(), tt.wantStatus, tt.want)
			}
		})
	}
}

// Proxmox lets a caller who may not change the configured bandwidth limits only lower
// them, and Nexara's token usually may: a bwlimit above the cluster's migration limit
// needs manage:cluster as well, on either migrate route, and is refused before Proxmox
// is asked to migrate.
func TestMigrateRoutesHoldABandwidthLimitAboveTheClusters(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		kind, grant string
		want        int
	}{
		{"qemu", "execute:vm", http.StatusForbidden},
		{"lxc", "execute:container", http.StatusForbidden},
		{"qemu", "manage:cluster", http.StatusOK},
	} {
		stub := &pve93Stub{answers: map[string]string{
			"GET /nodes/pve-01/qemu/101/migrate":             `{"data":{"running":0}}`,
			"POST /nodes/pve-01/" + tt.kind + "/101/migrate": `{"data":"` + migrateUPID + `"}`,
			"GET /cluster/options":                           `{"data":{"bwlimit":"migration=5000"}}`, "GET /storage": `{"data":[]}`,
		}}
		path, lookup, handler := clusterScope+"/vms/:vm_id/migrate", "GetVM", func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewVMHandler(q, backupRunEncKey, nil).MigrateVM
		}
		if tt.kind == "lxc" {
			path, lookup, handler = containerScope+"/:ct_id/migrate", "GetContainer", func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewContainerHandler(q, backupRunEncKey, nil).MigrateContainer
			}
		}
		app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("execute:vm", "execute:container", tt.grant), fiber.MethodPost, path, handler)
		cluster, node := uuid.MustParse(testClusterID), uuid.New()
		dbtx.lookups = map[string]any{
			lookup:       db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: tt.kind},
			"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
			"GetCluster": db.Cluster{ID: cluster},
		}
		target := strings.NewReplacer(":vm_id", testVMID, ":ct_id", testVMID).Replace(backupRoute(path))
		status, body := sendAs(t, app, http.MethodPost, target, `{"target":"pve-02","bwlimit":10240}`)
		if status != tt.want || (len(stub.sent()) != 0) != (tt.want == http.StatusOK) {
			t.Errorf("%s with %s: %d %s after sending %v; want %d", tt.kind, tt.grant, status, body, stub.sent(), tt.want)
		}
	}
}

// A clone, a disk or volume move and a container's create (its template is extracted
// under the restore limit) hold a bandwidth limit as a restore does: one that lifts the
// cluster's limit for the route's own op needs manage:storage, and with it the request
// goes through. Each stub configures that op's limit alone.
func TestGuestCopiesHoldABandwidthLimitAboveTheClusters(t *testing.T) {
	t.Parallel()
	vm := func(q *db.Queries) *handlers.VMHandler { return handlers.NewVMHandler(q, backupRunEncKey, nil) }
	ct := func(q *db.Queries) *handlers.ContainerHandler {
		return handlers.NewContainerHandler(q, backupRunEncKey, nil)
	}
	type bind = func(*db.Queries) func(fiber.Ctx, *apischema.Params) error
	clone := `{"new_id":201,"bwlimit":10240}`
	for _, tt := range []struct {
		name, path, kind, limit, body, send string
		grants                              []string
		handler                             bind
		want                                int
	}{
		{"a VM's clone", clusterScope + "/vms/:vm_id/clone", "qemu", "clone=5000", `{"new_id":201,"bwlimit":0}`,
			"POST /nodes/pve-01/qemu/101/clone", []string{"manage:vm"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).CloneVM }, 403},
		{"a VM's clone by a manage:storage holder", clusterScope + "/vms/:vm_id/clone", "qemu", "clone=5000", `{"new_id":201,"bwlimit":0}`,
			"POST /nodes/pve-01/qemu/101/clone", []string{"manage:vm", "manage:storage"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).CloneVM }, 200},
		{"a VM's clone to a template", clusterScope + "/vms/:vm_id/clone-to-template", "qemu", "clone=5000", clone,
			"POST /nodes/pve-01/qemu/101/clone", []string{"manage:vm"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).CloneToTemplate }, 403},
		{"a container's clone", containerScope + "/:ct_id/clone", "lxc", "clone=5000", clone,
			"POST /nodes/pve-01/lxc/101/clone", []string{"manage:container"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return ct(q).CloneContainer }, 403},
		{"a container's clone to a template", containerScope + "/:ct_id/clone-to-template", "lxc", "clone=5000", clone,
			"POST /nodes/pve-01/lxc/101/clone", []string{"manage:container"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return ct(q).CloneToTemplate }, 403},
		{"a VM's disk move", clusterScope + "/vms/:vm_id/disks/move", "qemu", "move=5000", `{"disk":"scsi0","storage":"store02","bwlimit_kib":10240}`,
			"POST /nodes/pve-01/qemu/101/move_disk", []string{"manage:vm"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return vm(q).MoveDisk }, 403},
		{"a container's volume move", containerScope + "/:ct_id/volumes/move", "lxc", "move=5000", `{"volume":"rootfs","storage":"store02","bwlimit_kib":10240}`,
			"POST /nodes/pve-01/lxc/101/move_volume", []string{"execute:container"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return ct(q).MoveVolume }, 403},
		{"a container's create", containerScope, "", "restore=5000", `{"vmid":201,"node":"pve-01","ostemplate":"local:vztmpl/debian-12.tar.zst","extra":{"bwlimit":"10240"}}`,
			"POST /nodes/pve-01/lxc", []string{"manage:container"}, func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error { return ct(q).CreateContainer }, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{
				"GET /cluster/options": `{"data":{"bwlimit":"` + tt.limit + `"}}`, "GET /storage": `{"data":[]}`,
				tt.send: `{"data":"` + migrateUPID + `"}`,
			}}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(tt.grants...), fiber.MethodPost, tt.path, tt.handler)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			guest := db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101, Type: tt.kind}
			dbtx.lookups = map[string]any{"GetVM": guest, "GetContainer": guest,
				"GetNode": db.Node{ID: node, ClusterID: cluster, Name: "pve-01"}, "GetCluster": db.Cluster{ID: cluster}}
			target := strings.NewReplacer(":vm_id", testVMID, ":ct_id", testVMID).Replace(backupRoute(tt.path))
			status, body := sendAs(t, app, http.MethodPost, target, tt.body)
			if status != tt.want || (len(stub.sent()) != 0) != (tt.want == http.StatusOK) ||
				tt.want == http.StatusForbidden && !strings.Contains(string(body), "manage:storage") {
				t.Errorf("%d %s after sending %v; want %d", status, body, stub.sent(), tt.want)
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
				"GET /nodes/pve-01/version":           `{"data":{"version":"9.3.1","release":"9.3","repoid":"0123abcd"}}`,
				"GET /nodes/pve-02/version":           `{"data":{"version":"9.3.1","release":"9.3","repoid":"0123abcd"}}`,
			}}
			path := clusterScope + "/nodes/:node_name/evacuate"
			app, _ := newPVEAppAs(t, stub.pve(), grantsOf("manage:node", "execute:vm"), fiber.MethodPost, path,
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

// Evacuate migrates each guest, so manage:node alone is refused before anything
// is sent, naming the guest the caller may not execute.
func TestEvacuate_NeedsExecuteOnTheGuestsItMoves(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name       string
		grants     []string
		wantStatus int
	}{
		{"manage:node alone", []string{"manage:node"}, http.StatusForbidden},
		{"execute:container is not execute:vm", []string{"manage:node", "execute:container"}, http.StatusForbidden},
		{"with execute:vm", []string{"manage:node", "execute:vm"}, http.StatusOK},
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
				"GET /nodes/pve-01/version":           `{"data":{"version":"9.3.1","release":"9.3","repoid":"0123abcd"}}`,
				"GET /nodes/pve-02/version":           `{"data":{"version":"9.3.1","release":"9.3","repoid":"0123abcd"}}`,
			}}
			path := clusterScope + "/nodes/:node_name/evacuate"
			app, _ := newPVEAppAs(t, stub.pve(), grantsOf(tt.grants...), fiber.MethodPost, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return handlers.NewNodeHandler(q, backupRunEncKey, nil).EvacuateNode
				})
			status, body := sendAs(t, app, http.MethodPost, strings.Replace(backupRoute(path), ":node_name", "pve-01", 1),
				`{"target_node":"pve-02"}`)
			if status != tt.wantStatus {
				t.Fatalf("answered %d %s, want %d", status, body, tt.wantStatus)
			}
			if status == http.StatusForbidden && (!strings.Contains(string(body), "linux01") || len(stub.sent()) != 0) {
				t.Errorf("refusal %s must name linux01 and send nothing, sent %v", body, stub.sent())
			}
		})
	}
}

// The Migrate dialog asks this when it opens: whether a live move copies local
// disks, and why each node Proxmox refuses is refused, in Nexara's spelling.
func TestMigratePreconditionsRoutes(t *testing.T) {
	t.Parallel()
	const identity = `"guest-identity-unsupported":{"version":"9.2.32","required-version":"9.2.33"}`
	for _, tt := range []struct {
		name, path, proxmox, answer, grant, lookup string
		handler                                    func(*db.Queries) func(fiber.Ctx, *apischema.Params) error
	}{
		{"VM", clusterScope + "/vms/:vm_id/migrate", "GET /nodes/pve-01/qemu/101/migrate",
			`{"data":{"running":1,"local_disks":[{"volid":"store01:vm-101-disk-0","cdrom":0,"is_unused":0,"is_vmstate":1}],` +
				`"allowed_nodes":["pve-03"],"not_allowed_nodes":{"pve-02":{` + identity +
				`,"blocking-ha-resources":[{"sid":"vm:102","cause":"resource-affinity"}]},"pve-03":{}}}}`,
			"view:vm", "GetVM",
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewVMHandler(q, backupRunEncKey, nil).GetVMMigratePreconditions
			}},
		{"container", containerScope + "/:ct_id/migrate", "GET /nodes/pve-01/lxc/101/migrate",
			`{"data":{"running":1,"not-allowed-nodes":{"pve-02":{` + identity + `}}}}`,
			"view:container", "GetContainer",
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewContainerHandler(q, backupRunEncKey, nil).GetCTMigratePreconditions
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{tt.proxmox: tt.answer}}
			app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf(tt.grant), fiber.MethodGet, tt.path, tt.handler)
			cluster, node := uuid.MustParse(testClusterID), uuid.New()
			dbtx.lookups = map[string]any{
				tt.lookup:    db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101},
				"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
				"GetCluster": db.Cluster{ID: cluster},
			}
			target := strings.NewReplacer(":vm_id", testVMID, ":ct_id", testVMID).Replace(backupRoute(tt.path))
			status, body := sendAs(t, app, http.MethodGet, target, "")
			want := map[string]string{
				"VM": `{"running":true,"has_dbus_vmstate":false,"local_disks":[{"volid":"store01:vm-101-disk-0","cdrom":false,"unused":false,"vmstate":true}],` +
					`"moves_local_disks":true,"not_allowed_nodes":{"pve-02":{"blocking_ha_resources":` +
					`[{"sid":"vm:102","cause":"resource-affinity"}],"guest_identity_unsupported":` +
					`{"version":"9.2.32","required_version":"9.2.33"}}},"allowed_nodes":["pve-03"]}`,
				"container": `{"running":true,"has_dbus_vmstate":false,"local_disks":[],"moves_local_disks":false,"not_allowed_nodes":` +
					`{"pve-02":{"guest_identity_unsupported":{"version":"9.2.32","required_version":"9.2.33"}}},"allowed_nodes":null}`,
			}[tt.name]
			if status != http.StatusOK || strings.TrimSpace(string(body)) != want {
				t.Errorf("answered %d %s, want 200 %s", status, body, want)
			}
		})
	}
}

// An explicit Evacuate target the source would refuse for a guest with a uid is
// refused once, saying why, before anything is sent.
func TestEvacuate_RefusesATargetThatWouldDropTheGuestsIdentity(t *testing.T) {
	t.Parallel()
	stub := &pve93Stub{answers: map[string]string{
		"GET /nodes":                `{"data":[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"}]}`,
		"GET /nodes/pve-01/qemu":    `{"data":[{"vmid":101,"name":"linux01","status":"running"}]}`,
		"GET /nodes/pve-01/lxc":     `{"data":[]}`,
		"GET /nodes/pve-02/qemu":    `{"data":[]}`,
		"GET /nodes/pve-02/lxc":     `{"data":[]}`,
		"GET /nodes/pve-01/version": `{"data":{"version":"9.3.1","release":"9.3","repoid":"0123abcd"}}`,
		"GET /nodes/pve-02/version": `{"data":{"version":"9.2.32","release":"9.2","repoid":"0123abcd"}}`,
	}}
	path := clusterScope + "/nodes/:node_name/evacuate"
	app, _ := newPVEAppAs(t, stub.pve(), grantsOf("manage:node", "execute:vm"), fiber.MethodPost, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewNodeHandler(q, backupRunEncKey, nil).EvacuateNode
		})
	status, body := sendAs(t, app, http.MethodPost, strings.Replace(backupRoute(path), ":node_name", "pve-01", 1),
		`{"target_node":"pve-02"}`)
	if status != http.StatusBadRequest || !strings.Contains(string(body), "pve-02 runs Proxmox VE 9.2.32") || len(stub.sent()) != 0 {
		t.Errorf("answered %d %s after sending %v; want 400 naming pve-02's version, nothing sent", status, body, stub.sent())
	}
}

// A cross-cluster job from a source on 9.2.33 or later into a target cluster
// whose node at its API address is older is refused at create, saying why, with
// nothing recorded or sent.
func TestMigrationCreate_RefusesATargetTooOldForTheSourcesTunnel(t *testing.T) {
	t.Parallel()
	path := migrationScope
	app, dbtx := newPVEAppAs(t, &backupRunPVE{}, grantsOf("manage:migration"), fiber.MethodPost, path,
		func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			return handlers.NewMigrationHandler(context.Background(), q, backupRunEncKey, nil, nil).Create
		})
	// One list stands for both clusters' nodes: the source is pve-01; the
	// target's API address is pve-02's, whatever node the job names.
	dbtx.lookups = map[string]any{
		"GetNodeByClusterAndName": db.Node{Name: "pve-01"},
		"GetClusterAPIURL":        struct{ APIURL string }{"https://192.0.2.12:8006"},
	}
	dbtx.lists = map[string][]any{"ListNodesByCluster": {
		db.Node{Name: "pve-01", Address: "192.0.2.11", PveVersion: "pve-manager/9.3.1/0123abcd"},
		db.Node{Name: "pve-02", Address: "192.0.2.12", PveVersion: "pve-manager/9.2.32/0123abcd"},
	}}
	body := `{"source_cluster_id":"` + testClusterID + `","target_cluster_id":"` + uuid.NewString() + `",` +
		`"source_node":"pve-01","target_node":"pve-01","vmid":101,"vm_type":"qemu","migration_type":"cross-cluster"}`
	status, resp := sendAs(t, app, http.MethodPost, "/api/v1/migrations", body)
	if status != http.StatusBadRequest || !strings.Contains(string(resp), "pve-02, the target cluster's node at its API address") ||
		slices.Contains(dbtx.asked, "CreateMigrationJob") {
		t.Errorf("answered %d %s after asking %v; want 400 naming pve-02's version, no job", status, resp, dbtx.asked)
	}
}

// A migration job's bwlimit_kib above the cluster's migration limit needs manage:cluster,
// as on the migrate routes: refused before the job is stored.
func TestMigrationCreate_HoldsABandwidthLimitAboveTheClusters(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ mode, extra, limits, needs string }{
		{"live", `"target_node":"pve-02"`, `{"migration":"5000"}`, "manage:cluster"},
		{"storage", `"migration_mode":"storage","target_storage":"store02"`, `{"move":"5000"}`, "manage:storage"},
		// both migrates, then moves the disks: the move limit holds it too
		{"both", `"migration_mode":"both","target_node":"pve-02","target_storage":"store02"`, `{"migration":"100000","move":"5000"}`, "manage:storage"},
	} {
		pve := &backupRunPVE{handle: func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api2/json/cluster/options":
				_, _ = w.Write([]byte(`{"data":{"bwlimit":` + tt.limits + `}}`))
			case "/api2/json/storage":
				_, _ = w.Write([]byte(`{"data":[]}`))
			default:
				return false
			}
			return true
		}}
		app, dbtx := newPVEAppAs(t, pve, grantsOf("manage:migration"), fiber.MethodPost, migrationScope,
			func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
				return handlers.NewMigrationHandler(context.Background(), q, backupRunEncKey, nil, nil).Create
			})
		dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{Name: "pve-01"}}
		body := `{"source_cluster_id":"` + testClusterID + `","target_cluster_id":"` + testClusterID + `",` +
			`"source_node":"pve-01",` + tt.extra + `,"vmid":101,"vm_type":"qemu","migration_type":"intra-cluster",` +
			`"bwlimit_kib":10240}`
		status, resp := sendAs(t, app, http.MethodPost, "/api/v1/migrations", body)
		if status != http.StatusForbidden || !strings.Contains(string(resp), tt.needs) || slices.Contains(dbtx.asked, "CreateMigrationJob") {
			t.Errorf("%s job: answered %d %s after asking %v; want 403 naming %s, no job", tt.mode, status, resp, dbtx.asked, tt.needs)
		}
	}
}

// Across clusters the target's own migration limit holds the transfer too: one above it
// needs manage:cluster on the target, though the source configures none.
func TestCrossClusterMigrationHoldsTheTargetsBandwidthLimit(t *testing.T) {
	t.Parallel()
	limits := func(bwlimit string) *backupRunPVE {
		return (&pve93Stub{answers: map[string]string{
			"GET /cluster/options": `{"data":{"bwlimit":` + bwlimit + `}}`, "GET /storage": `{"data":[]}`,
		}}).pve()
	}
	dbtx, auth := newPVEStack(t, limits(`{}`), grantsOf("manage:migration"), limits(`{"migration":"5000"}`))
	e := declaredEndpoint(t, fiber.MethodPost, migrationScope)
	e.Handler = handlers.NewMigrationHandler(context.Background(), db.New(dbtx), backupRunEncKey, nil, nil).Create
	e.RateLimiter = nil
	app := newRegistryApp(t, auth, e)
	dbtx.lookups = map[string]any{"GetNodeByClusterAndName": db.Node{Name: "pve-01"}}
	body := `{"source_cluster_id":"` + testClusterID + `","target_cluster_id":"` + testTargetClusterID + `",` +
		`"source_node":"pve-01","target_node":"pve-02","vmid":101,"vm_type":"qemu","migration_type":"cross-cluster",` +
		`"target_storage":"store02","bwlimit_kib":10240}`
	status, resp := sendAs(t, app, http.MethodPost, "/api/v1/migrations", body)
	if status != http.StatusForbidden || !strings.Contains(string(resp), "manage:cluster on the target cluster") || slices.Contains(dbtx.asked, "CreateMigrationJob") {
		t.Errorf("answered %d %s after asking %v; want 403 naming manage:cluster on the target, no job", status, resp, dbtx.asked)
	}
}

// A NIC picker lists a node's SDN VNets only to a caller who may see them on the SDN pages or
// attach a NIC to one, as Proxmox lists a VNet only to whoever may audit or use it.
func TestNodeBridgesListVNetsToWhoMayUseThem(t *testing.T) {
	t.Parallel()
	route := clusterScope + "/nodes/:node_name/bridges"
	bind := func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
		return handlers.NewVMHandler(q, backupRunEncKey, nil).ListBridges
	}
	for _, tc := range []struct {
		grants []string
		vnet   bool
	}{
		{[]string{"view:node"}, false},
		{[]string{"view:node", "view:network"}, true},
		{[]string{"view:node", "manage:container"}, true},
	} {
		stub := &pve93Stub{answers: map[string]string{"GET /nodes/pve-01/network": `{"data":[` +
			`{"iface":"vmbr0","type":"bridge","active":1},{"iface":"vnet01","type":"vnet","active":"1"}]}`}}
		app, _ := newPVEAppAs(t, stub.pve(), grantsOf(tc.grants...), fiber.MethodGet, route, bind)
		status, body := sendAs(t, app, http.MethodGet, strings.Replace(backupRoute(route), ":node_name", "pve-01", 1), "")
		if status != http.StatusOK || !strings.Contains(string(body), "vmbr0") || strings.Contains(string(body), "vnet01") != tc.vnet {
			t.Errorf("%v: answered %d %s, want vnet01 listed %v", tc.grants, status, body, tc.vnet)
		}
	}
}
