package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// portalGuestScope is a guest's portal handover, keyed on the Proxmox VMID like its History:
// the handover outlives the inventory row, which the collector re-issues.
const portalGuestScope = clusterScope + "/guests/:vmid/portal"

const portalStaffGroup = "Portal administration"

var portalUserIDParam = apischema.Property{
	Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Typetext: "<uuid>",
	Description: "The person's account identifier, as the handover's owner or people list gives it.",
}

// registerPortalStaffEndpoints declares the staff side of one handed-over machine and the
// install's list of them. Every guest route is a Check on manage:portal at the path's cluster
// (the holder of it there may hand that cluster's guests to an outside person); the list is
// Advisory, filtered to the clusters where the caller holds it.
func registerPortalStaffEndpoints(reg *Registry, h *handlers.PortalStaffHandler) {
	route := func(method, suffix, description string, handler Handler, extra apischema.Properties) {
		reg.Register(Endpoint{
			Method: method, Path: portalGuestScope + suffix, Description: description, Group: portalStaffGroup,
			Permissions: clusterCheck("manage", "portal"), Parameters: guestVMIDParams(extra), Handler: handler,
		})
	}
	userParam := apischema.Properties{"user_id": portalUserIDParam}
	denied := portalPermissionList("The portal permissions turned off for everyone on the machine, its owner included",
		"A read turned off takes what needs it along. The list replaces the one before: an empty one turns everything back on. "+
			"422 invalid_request for any other string.")
	denied.Optional = true

	route(fiber.MethodGet, "", "Read a guest's portal handover: its owner and people (each with their real status, "+
		"invited until they set a password), the machine's state, suspension and snapshot limits, and the identity "+
		"check's two sides: what the record stored and the guest now on the VMID, denied_permissions (what staff turned off for everyone on the machine, its owner included; people's permissions leave it out), the restore limit, the backup limit and the customer's backup schedule (backup_schedule, backup_weekday and backup_hour in UTC, backup_next_at; read-only), the machine's last 5 own-backup restores "+
		"(id, state, outcome, backup_time, created_at, finished_at, and volid and storage, where a container was before, for a caller who may view the cluster's storage), restore_attention_at, set while a restore left the machine needing staff, and tenure_started_at, when its owner got it. Needs view on the guest's kind, and on the "+
		"record's when a guest of the other kind now holds the VMID. A guest that is "+
		"not handed over answers handed_over false and the install's defaults for a handover (restore_limit, backup_limit and denied_permissions among them). For a container, risks lists "+
		"its host-level access (privileged, host_mount, device, raw_lxc), empty when none; it is left out when the "+
		"configuration could not be read.", h.Get, nil)
	route(fiber.MethodPut, "", "Hand a guest over, change its owner, its limits, or what its people may do (denied_permissions). The first handover needs "+
		"owner_email; an omitted limit (snapshot, people, restore or backup) or denied_permissions takes the install default on a new handover and stays as it is after. A "+
		"different owner_email makes that person the owner and removes every person the old owner had added. The "+
		"record, the owner and the invite are one transaction: when the invite cannot be made, the record and the "+
		"account are not written, and the email itself is sent after it commits. A handover, a new owner and "+
		"confirm-identity also need view, execute, console, manage and delete on the guest's kind (vm or container) "+
		"at the cluster: nobody hands over what they do not hold. A new owner is refused with 409 restore_running while an own-backup restore of the machine is open. While a migration is taking the machine to another cluster, a new owner, an added person and confirm-identity are refused with 409 machine_moving; confirm-identity is also refused, with 409 guest_migrating, for a guest a migration holds locked. Any change needs view on the record's kind as well, "+
		"when a guest of the other kind now holds the VMID. The answer is the handover plus mail: sent, failed (the person is added, use Resend), skipped "+
		"(the address already had a password and mail is not set up) or none (no email was involved). 404 when the "+
		"guest is not in the cluster; 409 guest_is_template, or invites_not_set_up when a new address needs an "+
		"invite and the portal address or mail channel is not set; 422 invalid_request with one message per field. "+
		"Every change here needs the full handover set, view included. A container with host-level access (privileged, "+
		"a host bind mount, a passed-through device or raw lxc.* settings) is handed over, or given a new owner, only "+
		"with acknowledge_risks: otherwise 422 container_risks with the risks; 503 when its configuration cannot be read, "+
		"and 409 identity_changed when a new owner is set on a container gone from the VMID.",
		h.Put, apischema.Properties{
			"owner_email": optString(254, "<email>", "The person the machine is handed to. Needed for the first handover."),
			"snapshot_limit": {
				Type: apischema.Integer, Optional: true, Typetext: "<integer>",
				Description: "The most snapshots the owner may keep, 0 to 100. Out of range answers 422.",
			},
			"people_limit": {
				Type: apischema.Integer, Optional: true, Typetext: "<integer>",
				Description: "The most people the owner may have on the machine besides themselves, 0 to 20. Out of range answers 422.",
			},
			"restore_limit": {
				Type: apischema.Integer, Optional: true, Typetext: "<integer>",
				Description: "The most own-backup restores the machine may start in a day, 0 to 10; 0 turns them off for it. Out of range answers 422.",
			},
			"backup_limit": {
				Type: apischema.Integer, Optional: true, Typetext: "<integer>",
				Description: "The most backups made in the portal the machine keeps (the oldest is replaced past it), 0 to 20; 0 turns them off for it. Out of range answers 422.",
			},
			"denied_permissions": denied,
			"memory_snapshots":   optTristateBool("Whether the owner may take snapshots that include memory."),
			"acknowledge_risks":  optTristateBool("Hand a container over although it carries host-level access (the container_risks refusal)."),
		})
	// Every action on a handed-over machine also needs view on its kind (requireMachineView).
	const machineView = " Needs view on the machine's kind (vm or container) at the cluster as well."
	route(fiber.MethodPost, "/suspend", "Suspend a handed-over machine: its people keep reading but cannot "+
		"change anything until it is resumed. 404 when the guest is not handed over."+machineView, h.Suspend, nil)
	route(fiber.MethodPost, "/resume", "Lift a suspension. 404 when the guest is not handed over."+machineView, h.Resume, nil)
	route(fiber.MethodPost, "/confirm-identity", "Confirm that the guest now on this VMID is the machine that was handed "+
		"over: the record takes its uid and first-seen time and leaves review. The body names the guest staff "+
		"reviewed (GET's identity.current); 409 identity_changed when the guest on the VMID differs, is gone, is a "+
		"template or is of another type, and 409 not_in_review when the machine's identity check is not waiting for "+
		"it. Needs view, execute, console, manage and delete on the guest's kind at the cluster. A container with "+
		"host-level access needs acknowledge_risks, as a handover does (422 container_risks, 503 when unreadable)."+machineView, h.ConfirmIdentity,
		apischema.Properties{
			"expected_uid":      optString(256, "<string>", "The uid of the guest staff reviewed; empty when it has none."),
			"acknowledge_risks": optTristateBool("Confirm a container although it carries host-level access (the container_risks refusal)."),
			"expected_created_at": {
				Type: apischema.String, Typetext: "<datetime>", MaxLength: apischema.Ptr(64),
				Description: "When the guest staff reviewed was created, as GET's identity.current.created_at gave it (RFC 3339).",
			},
		})
	route(fiber.MethodDelete, "", "Detach a handed-over machine: every person's access ends and the record and its "+
		"history stay. 404 when the guest is not handed over."+machineView, h.Detach, nil)
	route(fiber.MethodPost, "/users", "Add a person to a handed-over machine with the portal permissions given, through "+
		"the invite an owner's goes through: an address with no account gets one and an email with a set-password "+
		"link, and an account that has one is added and notified. The person counts toward the machine's people limit "+
		"(409 too_many_people: raise people_limit first). Needs view, execute, console, manage and delete on the "+
		"machine's kind at the cluster, as a handover does: nobody grants through the portal what they do not hold. "+
		"Giving the console of a container with host-level access needs acknowledge_risks (422 container_risks, 503 "+
		"when its configuration cannot be read, 409 identity_changed when the container is gone from the VMID). "+
		"Answers mail: sent, failed (the person is added, use Resend) or "+
		"skipped (the address already had a password and mail is not set up). 404 when the guest is not handed "+
		"over; 409 conflict when the machine's owner is no longer expected_owner_id, already_member when the "+
		"address is the owner's or a person's on the machine, invites_not_set_up when the address needs a "+
		"set-password link and the portal address or mail channel is not set; 422 invalid_request with one message "+
		"per field; 429 too_many_invites.", h.AddPerson,
		apischema.Properties{
			"email":       {Type: apischema.String, MaxLength: apischema.Ptr(254), Typetext: "<email>", Description: "The person's email address."},
			"permissions": portalPermissionsParam("422 invalid_request for any other string, and for one turned off for the machine (denied_permissions)."),
			"expected_owner_id": {
				Type: apischema.String, Format: "uuid", Typetext: "<uuid>",
				Description: "The owner the caller saw, as GET's owner.user_id gave it: a new owner starts with nobody.",
			},
			"acknowledge_risks": optTristateBool("Give the console of a container although it carries host-level access " +
				"(the container_risks refusal)."),
		})
	route(fiber.MethodDelete, "/users/:user_id", "Remove a person from a handed-over machine. The owner cannot be "+
		"removed this way (409 is_owner): hand the machine to another owner instead."+machineView, h.RemovePerson, userParam)
	route(fiber.MethodPost, "/users/:user_id/resend", "Send a fresh set-password link to a person who has not set a "+
		"password yet (the earlier link stops working). Answers mail sent or failed. 409 not_invited when the "+
		"account has a password already, invites_not_set_up when mail is not set up."+machineView, h.Resend, userParam)
	route(fiber.MethodPost, "/users/:user_id/password-reset", "Email the owner or a person of a handed-over machine a "+
		"password-reset link: it works once, for 24 hours, while the account stays a portal customer account and its "+
		"credentials do not change, and a newer link replaces it; the current password keeps working until it is used, "+
		"and using it ends every session of the account. Answers mail sent or failed (the link was made; send another). "+
		"404 when the guest is not handed over or the account is not its owner or one of its people; 409 no_password_yet "+
		"when the person has not set a password yet (Resend instead), not_customer_account when the account holds a role, "+
		"signs in through a directory or single sign-on, or is deactivated, invites_not_set_up when mail is not set up; "+
		"429 too_many_reset_links after staff sent the account 5 links in an hour (its own requests count apart)."+
		machineView, h.SendPasswordReset, userParam)

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   portalAdminScope + "/machines",
		Description: "List the machines handed over through the portal, in the clusters where the caller holds " +
			"manage:portal: guest, guest_id (the guest as /vms names it, null when none of its kind is on the VMID), " +
			"cluster, owner and the owner's status, the number of people, the machine's state, whether it is " +
			"suspended and restore_attention_at (when a restore left it needing staff, else null).",
		Group: portalStaffGroup,
		Permissions: Permissions{Advisory: &AdvisoryCheck{
			Check: Check{Action: "manage", Resource: "portal", Scope: ScopeCluster},
			Reason: "accessibleClusters(\"manage\", \"portal\") builds the scope: the rows are queried only for the " +
				"clusters it holds and access.PermitsCluster is applied to each one; the list spans every cluster, so " +
				"there is none for a gate to resolve",
		}},
		Handler: h.Machines,
	})
}
