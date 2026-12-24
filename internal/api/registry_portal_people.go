package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// portalPermissionsParam is a person's portal permissions in a request body; refusals is what the
// route answers for a list it refuses.
func portalPermissionsParam(refusals string) apischema.Property {
	return portalPermissionList("The portal permissions the person holds", "The implied reads are added. "+refusals)
}

// portalPermissionList is an array of portal permission strings.
func portalPermissionList(what, rules string) apischema.Property {
	return apischema.Property{
		Type: apischema.Array, Typetext: "<permission>[,<permission>…]", MaxLength: apischema.Ptr(32),
		Items: &apischema.Property{Type: apischema.String, MaxLength: apischema.Ptr(64)},
		Description: what + " (control.console, control.start, control.stop, " +
			"control.restart, snapshot.read, snapshot.create, snapshot.rollback, snapshot.delete, backup.read, backup.create, backup.restore, backup.delete, settings.password, " +
			"user.read, user.create, user.update, user.delete, activity.read). " + rules,
	}
}

// registerPortalPeopleEndpoints declares a portal machine's people routes: what the machine's own
// people see and do, never a staff name, node or cluster. The invite is the same service the
// staff handover uses, with the same caps.
func registerPortalPeopleEndpoints(reg *Registry, h *handlers.PortalPeopleHandler) {
	machine := apischema.Properties{"machine_id": portalMachineIDParam}
	with := func(extra apischema.Properties) apischema.Properties {
		out := apischema.Properties{"machine_id": portalMachineIDParam, "user_id": portalUserIDParam}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	permissions := portalPermissionsParam("422 invalid_permissions for any other string; 403 not_grantable for one " +
		"the caller does not hold.")
	const person = "A person is {id, email, is_owner, is_you, status (invited until they first open the machine, " +
		"for a new and an existing account alike), permissions, can_manage (the caller may change or remove them)}. "

	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "portal/machines/:machine_id/users",
		Description: "The machine's people: the owner first, then the members by address. " + person + "Answers " +
			"{items, limit (the most people a machine can have), invites_ready (false while the portal address or " +
			"mail channel is not set, when every invite is refused)}. A read: it works while the machine is suspended. " +
			"An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "user.read"},
		Parameters:  machine,
		Handler:     h.List,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/users",
		Description: "Invite a person: add them with permissions the caller holds, and email them. The same answer " +
			"for a new address, an existing account and a deactivated one: {person, mail (sent or failed: use Resend)}. " +
			"422 invalid_email, invalid_permissions; 403 not_grantable; 409 already_member, too_many_people (the machine " +
			"has as many people as staff allow it), invites_not_ready (for every address, while the portal address or mail " +
			"channel is not set), machine_suspended, machine_unavailable; 429 too_many_invites (20 an hour and 50 a day from " +
			"one person and on one machine, staff's invites not counted, and 3 a day to one address, staff's included). An interactive " +
			"session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "user.create"},
		Parameters: apischema.Properties{
			"machine_id":  portalMachineIDParam,
			"email":       {Type: apischema.String, MaxLength: apischema.Ptr(254), Typetext: "<email>", Description: "The person's email address."},
			"permissions": permissions,
		},
		Handler: h.Add,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pathPrefix + "portal/machines/:machine_id/users/:user_id",
		Description: "Change a person's permissions. Answers the person. The caller may change only someone whose " +
			"permissions are within their own, and give only what they hold: 403 not_allowed (themselves, the owner, " +
			"or someone holding more), not_grantable; 404 person_not_found; 422 invalid_permissions. An interactive " +
			"session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "user.update"},
		Parameters:  with(apischema.Properties{"permissions": permissions}),
		Handler:     h.Update,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pathPrefix + "portal/machines/:machine_id/users/:user_id",
		Description: "Remove a person: their access and open consoles end. Answers 204, and works while the machine is " +
			"suspended or unavailable. Same rules as changing a person: 403 not_allowed, 404 person_not_found. An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "user.delete"},
		Parameters:  with(nil),
		Handler:     h.Remove,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pathPrefix + "portal/machines/:machine_id/users/:user_id/resend",
		Description: "Send an invited person (one who has not opened the machine) the invite again: a new " +
			"set-password link when they have no password yet (the old one stops working), the access notice " +
			"otherwise. Answers {mail: sent or failed}. Only for someone whose permissions are within the caller's " +
			"(403 not_allowed). 409 not_invited, invites_not_ready; 404 person_not_found; 429 too_many_invites. An interactive session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "user.create"},
		Parameters:  with(nil),
		Handler:     h.Resend,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pathPrefix + "portal/machines/:machine_id/membership",
		Description: "Leave the machine: the caller's own access and open consoles end. Answers 204. The owner " +
			"cannot leave (409 is_owner). A read, so it works while the machine is suspended. An interactive " +
			"session only: an API key gets 403.",
		Group:       "Portal",
		Permissions: Permissions{Portal: "machine.read"},
		Parameters:  machine,
		Handler:     h.Leave,
	})
}
