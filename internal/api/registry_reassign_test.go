package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// reassignDB answers the target guest's lookup and each guest's node.
type reassignDB struct {
	blockJobsDB
	target db.Vm
	nodes  map[uuid.UUID]db.Node
}

func (d reassignDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	switch {
	case strings.Contains(sql, "-- name: GetVMByClusterAndVmid :one"):
		return structRow{d.target}
	case strings.Contains(sql, "-- name: GetNode :one"):
		return structRow{d.nodes[args[0].(uuid.UUID)]}
	}
	return d.blockJobsDB.QueryRow(ctx, sql, args...)
}

// A reassignment writes a second guest: both digests and both keys reach
// Proxmox, the audit row names both guests, and every refusal Proxmox's
// dialog makes is answered before any call is made.
func TestReassignRoute(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, kind, path, handler, body string
		mutate                          func(*db.Vm)
		sourceType                      string
		otherNode, stale                bool
		want                            int
		wantBody                        string
	}{
		{name: "VM disk", kind: "qemu", path: clusterScope + "/vms/:vm_id/disks/reassign", handler: "disk_reassign",
			body: `{"disk":"scsi0","target_vmid":102,"target_disk":"scsi1","digest":"aa","target_digest":"bb"}`, want: 200},
		{name: "CT volume", kind: "lxc", path: containerScope + "/:ct_id/volumes/reassign", handler: "volume_reassign",
			body: `{"volume":"mp0","target_vmid":102,"target_volume":"mp1","digest":"aa","target_digest":"bb"}`, want: 200},
		{name: "another node", kind: "qemu", path: clusterScope + "/vms/:vm_id/disks/reassign", otherNode: true,
			body: `{"disk":"scsi0","target_vmid":102}`, want: 400, wantBody: "Both VMs need to be on the same node (pve-01 != pve-02)"},
		{name: "template target", kind: "lxc", path: containerScope + "/:ct_id/volumes/reassign",
			mutate: func(v *db.Vm) { v.Template = true },
			body:   `{"volume":"mp0","target_vmid":102}`, want: 400, wantBody: "Can't move volumes from or to template CT"},
		{name: "the guest itself", kind: "qemu", path: clusterScope + "/vms/:vm_id/disks/reassign",
			body: `{"disk":"scsi0","target_vmid":101}`, want: 400, wantBody: "must be different than source VMID"},
		{name: "a target of the other kind", kind: "qemu", path: clusterScope + "/vms/:vm_id/disks/reassign",
			mutate: func(v *db.Vm) { v.Type = "lxc" },
			body:   `{"disk":"scsi0","target_vmid":102}`, want: 400, wantBody: "could not find target VM 102"},
		{name: "a container's id on the VM route", kind: "qemu", path: clusterScope + "/vms/:vm_id/disks/reassign",
			sourceType: "lxc", body: `{"disk":"scsi0","target_vmid":102}`, want: 404, wantBody: "VM not found"},
		{name: "rootfs", kind: "lxc", path: containerScope + "/:ct_id/volumes/reassign",
			body: `{"volume":"rootfs","target_vmid":102}`, want: 400, wantBody: "Cannot move to/from 'rootfs'"},
		{name: "a stale digest", kind: "qemu", path: clusterScope + "/vms/:vm_id/disks/reassign", stale: true,
			body: `{"disk":"scsi0","target_vmid":102,"target_digest":"bb"}`, want: 409, wantBody: "detected modified configuration"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			endpoint := "move_disk"
			worker, src, dst := "qmmove", "scsi0", "scsi1"
			if tt.kind == "lxc" {
				endpoint, worker, src, dst = "move_volume", "move_volume", "mp0", "mp1"
			}
			guest := "/api2/json/nodes/pve-01/" + tt.kind + "/101/" + endpoint
			pve := &accessUpdatePVE{}
			if tt.stale {
				pve.refuse(guest, 500, `{"data":null,"message":"VM 102: detected modified configuration - file changed by other user? Try again.\n"}`)
			} else {
				pve.reply(guest, `{"data":"UPID:pve-01:0000A1B2:00C0FFEE:66F1A2B3:`+worker+`:101-`+src+`>102-`+dst+`:user@pam!test:"}`)
			}
			store := newClusterStore(t, pve.serve(t), "", "")
			node1, node2 := db.Node{ID: uuid.New(), ClusterID: store.cluster.ID, Name: "pve-01"}, db.Node{ID: uuid.New(), ClusterID: store.cluster.ID, Name: "pve-02"}
			guestID := uuid.New()
			source := db.Vm{ID: guestID, ClusterID: store.cluster.ID, NodeID: node1.ID, Vmid: 101, Name: "linux01", Type: tt.kind}
			target := db.Vm{ID: uuid.New(), ClusterID: store.cluster.ID, NodeID: node1.ID, Vmid: 102, Name: "linux02", Type: tt.kind}
			if tt.sourceType != "" {
				source.Type = tt.sourceType
			}
			if tt.otherNode {
				target.NodeID = node2.ID
			}
			if tt.mutate != nil {
				tt.mutate(&target)
			}
			d := reassignDB{
				blockJobsDB: blockJobsDB{accessUpdateDB: store, vm: source, node: node1},
				target:      target,
				nodes:       map[uuid.UUID]db.Node{node1.ID: node1, node2.ID: node2},
			}
			e := declaredEndpoint(t, fiber.MethodPost, tt.path)
			if tt.kind == "qemu" {
				e.Handler = handlers.NewVMHandler(db.New(d), accessUpdateEncKey, nil).ReassignDisk
			} else {
				e.Handler = handlers.NewContainerHandler(db.New(d), accessUpdateEncKey, nil).ReassignVolume
			}
			e.Permissions = Permissions{SelfService: "route fixture; authorization is exercised separately"}
			app := newRegistryApp(t, noAuth(), e)

			url := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", guestID.String(), ":ct_id", guestID.String()).Replace(tt.path)
			status, raw := sendBody(t, app, jsonRequest(http.MethodPost, url, tt.body))
			out := string(raw)
			if status != tt.want || !strings.Contains(out, tt.wantBody) {
				t.Fatalf("status = %d (%s), want %d containing %q", status, out, tt.want, tt.wantBody)
			}
			if tt.want != 200 {
				if tt.stale {
					return
				}
				if n := len(pve.requests()); n != 0 {
					t.Errorf("a refused reassignment reached Proxmox %d times", n)
				}
				return
			}
			var sent map[string]string
			for _, r := range pve.requests() {
				if r.method == http.MethodPost {
					sent = map[string]string{}
					for k := range r.form {
						sent[k] = r.form.Get(k)
					}
				}
			}
			for k, v := range map[string]string{"target-vmid": "102", "digest": "aa", "target-digest": "bb"} {
				if sent[k] != v {
					t.Errorf("Proxmox got %s = %q, want %q (form %v)", k, sent[k], v, sent)
				}
			}
			if tt.kind == "qemu" && sent["target-disk"] != "scsi1" || tt.kind == "lxc" && sent["target-volume"] != "mp1" {
				t.Errorf("Proxmox got the wrong target key: %v", sent)
			}
			row := oneAccessAuditRow(t, store.auditRows())
			var details map[string]any
			if err := json.Unmarshal([]byte(row.details), &details); err != nil {
				t.Fatalf("details: %v", err)
			}
			if row.action != tt.handler || details["target_vmid"] != float64(102) || details["target_name"] != "linux02" || details["vmid"] != float64(101) {
				t.Errorf("audit row = %s (%s), want both guests named under %s", row.details, row.action, tt.handler)
			}
		})
	}
}
