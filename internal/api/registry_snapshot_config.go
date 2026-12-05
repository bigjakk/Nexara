package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// snapshotDescriptionParam is the one thing Proxmox lets a snapshot's config route
// change. Proxmox declares no length bound; 64 KiB is Nexara's, above the 4096 the
// create routes take, so a longer note written in Proxmox's own GUI can be kept.
var snapshotDescriptionParam = apischema.Property{
	Type:        apischema.String,
	MaxLength:   apischema.Ptr(65536),
	Typetext:    "<string>",
	Description: "Free-text note stored with the snapshot; empty clears it.",
}

// registerVMSnapshotConfigEndpoints and registerContainerSnapshotConfigEndpoints
// declare the routes behind a snapshot's Edit window: read the snapshot's
// configuration and change its description. The permissions are the snapshot create
// route's. Each is called at the start of its guest kind's registrar.
func registerVMSnapshotConfigEndpoints(reg *Registry, vm *handlers.VMHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   clusterScope + "/vms/:vm_id/snapshots/:snap_name/config",
		Description: "Read one of a VM's snapshots as Proxmox keeps it: the configuration the VM had, with its " +
			"description, time and parent. A cloud-init password is always masked. \"current\" is no snapshot: 400.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("view", "vm"),
		Parameters:  vmParams(apischema.Properties{"snap_name": snapshotNameParam}),
		Handler:     vm.GetSnapshotConfig,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/vms/:vm_id/snapshots/:snap_name/config",
		Description: "Change the description of one of a VM's snapshots, the only thing Proxmox lets be changed. " +
			"The audit row names the snapshot, not the text.",
		Group:       "Virtual Machines",
		Permissions: clusterCheck("execute", "vm"),
		Parameters: vmParams(apischema.Properties{
			"snap_name":   snapshotNameParam,
			"description": snapshotDescriptionParam,
		}),
		Handler: vm.SetSnapshotDescription,
	})
}

func registerContainerSnapshotConfigEndpoints(reg *Registry, ct *handlers.ContainerHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   containerScope + "/:ct_id/snapshots/:snap_name/config",
		Description: "Read one of a container's snapshots as Proxmox keeps it: the configuration the container had, " +
			"with its description, time and parent. Its env is masked without manage:container. " +
			"\"current\" is no snapshot: 400.",
		Group:       "Containers",
		Permissions: clusterCheck("view", "container"),
		Parameters:  ctParams(apischema.Properties{"snap_name": snapshotNameParam}),
		Handler:     ct.GetSnapshotConfig,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   containerScope + "/:ct_id/snapshots/:snap_name/config",
		Description: "Change the description of one of a container's snapshots, the only thing Proxmox lets be " +
			"changed. The audit row names the snapshot, not the text.",
		Group:       "Containers",
		Permissions: clusterCheck("execute", "container"),
		Parameters: ctParams(apischema.Properties{
			"snap_name":   snapshotNameParam,
			"description": snapshotDescriptionParam,
		}),
		Handler: ct.SetSnapshotDescription,
	})
}
