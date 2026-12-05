package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// GET …/cloudinit answers Proxmox's rows with cipassword masked even if a node
// sent it in clear; PUT regenerates the drive and files one audit row.
func TestVMCloudInitReadAndRegenerate(t *testing.T) {
	t.Parallel()
	stub := &pve93Stub{answers: map[string]string{
		"GET /nodes/pve-01/qemu/101/cloudinit": `{"data":[{"key":"ciuser","value":"alice","pending":"bob"},` +
			`{"key":"cipassword","value":"old-secret","pending":"new-secret"},{"key":"searchdomain","delete":1}]}`,
		"PUT /nodes/pve-01/qemu/101/cloudinit": `{"data":null}`,
	}}
	getPath, putPath := clusterScope+"/vms/:vm_id/cloudinit", clusterScope+"/vms/:vm_id/cloudinit"
	bind := func(method string) func(*db.Queries) func(fiber.Ctx, *apischema.Params) error {
		return func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
			h := handlers.NewVMHandler(q, backupRunEncKey, nil)
			if method == fiber.MethodPut {
				return h.RegenerateVMCloudInit
			}
			return h.GetVMCloudInit
		}
	}
	cluster, node := uuid.MustParse(testClusterID), uuid.New()
	lookups := map[string]any{
		"GetVM":      db.Vm{ID: uuid.MustParse(testVMID), ClusterID: cluster, NodeID: node, Vmid: 101},
		"GetNode":    db.Node{ID: node, ClusterID: cluster, Name: "pve-01"},
		"GetCluster": db.Cluster{ID: cluster},
	}
	target := strings.NewReplacer(":cluster_id", testClusterID, ":vm_id", testVMID).Replace(getPath)

	app, dbtx := newPVEAppAs(t, stub.pve(), grantsOf("view:vm"), fiber.MethodGet, getPath, bind(fiber.MethodGet))
	dbtx.lookups = lookups
	status, body := sendAs(t, app, http.MethodGet, target, "")
	want := `{"items":[{"key":"ciuser","value":"alice","pending":"bob"},` +
		`{"key":"cipassword","value":"**********","pending":"**********"},{"key":"searchdomain","delete":1}],"total":3}`
	if status != http.StatusOK || strings.TrimSpace(string(body)) != want {
		t.Errorf("GET answered %d %s, want 200 %s", status, body, want)
	}

	app, dbtx = newPVEAppAs(t, stub.pve(), grantsOf("manage:vm"), fiber.MethodPut, putPath, bind(fiber.MethodPut))
	dbtx.lookups = lookups
	if status, body = sendAs(t, app, http.MethodPut, target, ""); status != http.StatusOK {
		t.Fatalf("PUT answered %d %s", status, body)
	}
	if audits := dbtx.decodedAudits(t); len(audits) != 1 || audits[0].resourceType != "vm" ||
		audits[0].action != "cloudinit_regenerated" {
		t.Errorf("audited %+v, want one vm/cloudinit_regenerated row", audits)
	}
	if len(stub.forms) != 1 {
		t.Errorf("Proxmox saw %d writes, want 1", len(stub.forms))
	}
}
