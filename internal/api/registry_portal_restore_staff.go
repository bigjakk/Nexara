package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerPortalRestoreStaffEndpoints declares staff's Resolve of a portal restore that flagged its machine.
func registerPortalRestoreStaffEndpoints(reg *Registry, h *handlers.PortalRestoreStaffHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   portalGuestScope + "/restores/:restore_id/resolve",
		Description: "Mark a portal restore that flagged its machine as dealt with. Reads the guest's firewall and compares it " +
			"with the one recorded before the restore: equal, the machine's flag is cleared and the restore records who " +
			"resolved it and when; different, 409 firewall_differs, unless the body sends restore_firewall true, which also needs manage:network on the guest and writes only while the guest is still the record's machine (409 identity_changed otherwise, 503 when the guest cannot be read), and which " +
			"first writes the recorded firewall back (options, then IP sets and aliases, then the rules in order; 502 " +
			"when it cannot be put back). Only the machine's newest restore, once it is over, and only while the machine " +
			"is flagged (409 not_flagged; 409 restore_running while it is going). 404 when the guest is not handed over " +
			"or the restore is not its own. Also needs manage and view on the machine's kind (vm or container) at the " +
			"cluster. A container whose restore ended failed_gone or failed_unknown is given back to the customer by this, " +
			"so it needs all the permissions a handover does, and staff restore the container first: 409 restore_first while there is " +
			"none on the VMID, machine_moving while a migration takes it to another cluster, container_busy while it is being restored or locked, other_container when the one there has " +
			"another identity, guest_is_template when it is a template, and settings_differ, with settings, the names of those that " +
			"are not as before the failed restore, and risks, the container's host-level access as a handover's container_risks names " +
			"it, unless accept_settings holds the same names. Audited as portal_restore_resolved, both lists included.",
		Group:       portalStaffGroup,
		Permissions: clusterCheck("manage", "portal"),
		Parameters: guestVMIDParams(apischema.Properties{
			"restore_id": {
				Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Typetext: "<uuid>",
				Description: "The restore's identifier, as the guest's portal handover lists it.",
			},
			"restore_firewall": optTristateBool("Write the firewall recorded before the restore back when the guest's differs."),
			"accept_settings": {
				Type: apischema.Array, Optional: true, Typetext: "<setting>[,<setting>…]", MaxLength: apischema.Ptr(1024),
				Items: &apischema.Property{Type: apischema.String, MaxLength: apischema.Ptr(64)},
				Description: "Give the customer a container whose settings differ from before the failed restore: the names the settings_differ " +
					"refusal gave as settings. Another list is refused with the names that differ now.",
			},
		}),
		Handler: h.Resolve,
	})
}
