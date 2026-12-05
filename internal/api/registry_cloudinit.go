package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerCloudInitEndpoints declares the VM cloud-init image routes. They are
// declared from registerVMEndpoints, which VMHandler also serves, so they count
// toward vmRouteCount.
func registerCloudInitEndpoints(reg *Registry, h *handlers.VMHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/cloudinit",
		Description: "Read a VM's cloud-init options as its config drive has them: each key's value in the " +
			"current image, the value the configuration holds now (pending) and delete 1 for a key removed " +
			"since the image was made. cipassword is masked. Proxmox pairs an image value with a pending one only for " +
			"its cloud-init options other than ipconfigN, so a changed IP config is not reported as pending.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.GetVMCloudInit,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/vms/:vm_id/cloudinit",
		Description: "Regenerate a VM's cloud-init drive from its configuration, so a changed option is in the " +
			"image before the guest next starts. Proxmox refuses a locked VM; on one without a cloud-init drive it answers 200 and does nothing.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("manage", "vm"),
		Parameters:  vmParams(nil),
		Handler:     h.RegenerateVMCloudInit,
	})
}
