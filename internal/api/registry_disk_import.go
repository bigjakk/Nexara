package api

import (
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// registerVMDiskImportEndpoint declares Import Hard Disk (Proxmox's
// HardwareView Add menu, HDEdit.js with the import tab).
//
// AllOf, not one grant: manage:vm because it writes the VM's configuration,
// and manage:vm_import because it reads an import source, which a config write
// alone may not do (handlers.refuseImportFrom refuses import-from on every
// other route for that reason).
func registerVMDiskImportEndpoint(reg *Registry, h *handlers.VMHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/disks/import",
		Description: "Import an image of an import storage (a qcow2, vmdk or raw file under <storage>:import/) as a new " +
			"disk of a VM, on the chosen bus and its lowest free slot unless index is given. Answers the Proxmox task. " +
			"Needs manage:vm_import besides manage:vm, because it reads the import source; the source must be listed " +
			"by the VM's node in an import storage, so no path and no other volume is accepted.",
		Group: "Virtual Machines",
		Permissions: Permissions{AllOf: []Check{
			{Action: "manage", Resource: "vm", Scope: ScopeCluster},
			{Action: "manage", Resource: "vm_import", Scope: ScopeCluster},
		}},
		Parameters: vmParams(apischema.Properties{
			"source": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(512),
				Typetext:    "<storage>:import/<file>",
				Description: "The image to import, as the import storage lists it, e.g. store01:import/disk.qcow2.",
			},
			"target_storage": requiredStorage("Storage to allocate the new disk on."),
			"bus": {
				Type:        apischema.String,
				Enum:        slices.Clone(proxmox.DiskBuses),
				Typetext:    "<scsi|sata|virtio|ide>",
				Description: "Controller to attach the disk to.",
			},
			"index": {
				Type:     apischema.Integer,
				Optional: true,
				Minimum:  apischema.Ptr(0.0),
				Maximum:  apischema.Ptr(30.0),
				Typetext: "<integer>",
				Description: "Slot on the bus. Omit to take the lowest free one. " +
					"Per-bus ceilings: ide 3, sata 5, virtio 15, scsi 30.",
			},
			"format": imageFormatParam("Format of the new image. Leave unset to let the storage decide."),
			"options": optString(512, "<key=value,...>", "The new disk's own options as a drive string's keys, e.g. "+
				"cache=none,discard=on,iothread=1. import-from, file, volume and format cannot be given here."),
			"digest": optString(40, "<digest>", "The digest of the VM configuration the slot was chosen on: "+
				"Proxmox refuses the import if the configuration has changed since."),
		}),
		Handler: h.ImportDisk,
	})
}
