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

// GET …/machine-types and …/cpu-models answered only id/type and name/vendor/custom.
// They pass on Proxmox's version and a +pve revision's changes (API2/Qemu/Machine.pm
// :33-100) and a model's abstract flag, 1 on Proxmox's own profiles and absent on the
// rest (QemuServer/CPUConfig.pm get_cpu_models :576-600).
func TestNodeCapabilityListsKeepProxmoxsFields(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, suffix, proxmoxPath, answer, want string
		handler                                 func(*handlers.VMHandler) func(fiber.Ctx, *apischema.Params) error
	}{
		{
			"machine types", "/machine-types", "/nodes/pve-01/capabilities/qemu/machines",
			`[{"id":"pc-q35-11.0+pve2","type":"q35","version":"11.0+pve2",` +
				`"changes":"Enable hv_emcs for Windows 11/2022/2025 to mitigate issues with VBS."},` +
				`{"id":"pc-q35-11.0","type":"q35","version":"11.0"}]`,
			`{"items":[{"id":"pc-q35-11.0+pve2","type":"q35","version":"11.0+pve2",` +
				`"changes":"Enable hv_emcs for Windows 11/2022/2025 to mitigate issues with VBS."},` +
				`{"id":"pc-q35-11.0","type":"q35","version":"11.0"}],"total":2}`,
			func(h *handlers.VMHandler) func(fiber.Ctx, *apischema.Params) error { return h.ListMachineTypes },
		},
		{
			"cpu models", "/cpu-models", "/nodes/pve-01/capabilities/qemu/cpu",
			`[{"name":"x86-64-v3","custom":0,"abstract":1,"vendor":"GenuineIntel"},` +
				`{"name":"host","custom":0,"vendor":"default"}]`,
			`{"items":[{"name":"x86-64-v3","vendor":"GenuineIntel","custom":false,"abstract":true},` +
				`{"name":"host","vendor":"default","custom":false,"abstract":false}],"total":2}`,
			func(h *handlers.VMHandler) func(fiber.Ctx, *apischema.Params) error { return h.ListCPUModels },
		},
		{
			"migration capabilities", "/migration-capabilities", "/nodes/pve-01/capabilities/qemu/migration",
			`{"has-dbus-vmstate":1}`, `{"has_dbus_vmstate":true}`,
			func(h *handlers.VMHandler) func(fiber.Ctx, *apischema.Params) error {
				return h.GetMigrationCapabilities
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stub := &pve93Stub{answers: map[string]string{"GET " + tt.proxmoxPath: `{"data":` + tt.answer + `}`}}
			path := clusterScope + "/nodes/:node_name" + tt.suffix
			app, _ := newPVEAppAs(t, stub.pve(), grantsOf("view:node"), fiber.MethodGet, path,
				func(q *db.Queries) func(fiber.Ctx, *apischema.Params) error {
					return tt.handler(handlers.NewVMHandler(q, backupRunEncKey, nil))
				})
			target := strings.NewReplacer(":cluster_id", testClusterID, ":node_name", "pve-01").Replace(path)
			status, body := sendAs(t, app, http.MethodGet, target, "")
			if status != http.StatusOK || strings.TrimSpace(string(body)) != tt.want {
				t.Errorf("answered %d %s, want 200 %s", status, body, tt.want)
			}
		})
	}
}
