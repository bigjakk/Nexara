package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// monitorDeferredReason is why the monitor route is Deferred: the second grant
// follows the command's class, which only the body names.
const monitorDeferredReason = "console:vm always, plus manage:cluster, manage:vm, execute:vm and delete:vm for a " +
	"command Proxmox lists as Sys.Modify; which class a command is only the body says"

// monitorInteractiveReason is why both routes are interactive-only.
const monitorInteractiveReason = "types into a guest's console: a leaked key must not be able to type into the estate's consoles"

// registerMonitorEndpoints declares the QEMU monitor route and the key sender.
func registerMonitorEndpoints(reg *Registry, h *handlers.VMHandler, limiter fiber.Handler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   clusterScope + "/vms/:vm_id/monitor",
		// A Deferred route renders as the bare word "deferred", so the grants are spelled out here.
		Description: "Run one QEMU monitor (HMP) command on a VM and answer what it printed, as Proxmox's Monitor " +
			"tab does. Interactive session only, 60 calls a minute per user. Requires console:vm; help, ? and info need " +
			"nothing more. A command Proxmox lists as Sys.Modify (stop, cont, system_reset, block_resize, eject, " +
			"savevm, delvm, qemu-io ...: 68 of them) can stop or reset the guest and destroy its disks, so it also " +
			"needs manage:cluster, manage:vm, execute:vm and delete:vm. A root-only command (device_add, migrate, " +
			"change, drive_mirror, qom-set ...: 48) or one Proxmox does not list is refused with 400, unsent, and " +
			"audited as refused: Proxmox VE before 9.0.3 has no command classes, so this refusal is the only barrier " +
			"there. An answer over 1 MiB is cut, with a marker. A QEMU failure answers Proxmox's own text. The audit " +
			"row names the command and its class and keeps the first 200 characters of the line, except for " +
			"set_password, expire_password, ringbuf_write and sendkey. Refuses a container.",
		Group:           "Virtual Machines",
		Permissions:     Permissions{Deferred: monitorDeferredReason},
		InteractiveOnly: monitorInteractiveReason,
		RateLimiter:     limiter,
		Parameters: vmParams(apischema.Properties{
			"command": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(4096),
				Typetext:    "<monitor command>",
				Description: `The command line ("info version"): one line, whose first word names the command.`,
			},
		}),
		Handler: h.RunMonitorCommand,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   clusterScope + "/vms/:vm_id/sendkey",
		Description: "Press a key or key combination on a running VM's keyboard, in QEMU's encoding (ctrl-alt-delete). " +
			"Proxmox's sendkey; interactive session only, 60 calls a minute per user; the audit log gets no row naming a key and one row at most per user, guest and minute, so it cannot count keystrokes; " +
			"the monitor's own sendkey command shares that row. " +
			"Refuses a container.",
		Group:           "Virtual Machines",
		Permissions:     clusterCheck("console", "vm"),
		InteractiveOnly: monitorInteractiveReason,
		RateLimiter:     limiter,
		Parameters: vmParams(apischema.Properties{
			// QEMU's key names are words joined by "-"; a space would add the monitor's hold-time argument.
			"key": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(64),
				Pattern:     `^[A-Za-z0-9_]+(-[A-Za-z0-9_]+)*$`,
				Typetext:    "<key>[-<key>...]",
				Description: `QEMU's key names joined by "-", e.g. "ctrl-alt-delete" or "ctrl-alt-f2".`,
			},
		}),
		Handler: h.SendVMKey,
	})
}
