package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// accessTFAIDParam is a second factor's id (TFA.pm $TFA_ID_SCHEMA), a path
// segment. The first character excludes "." so that "." and ".." never reach
// the outbound path, as every identifier in this domain does. The rule is the
// catalogue's tfa-entry-id, which the PBS routes share.
var accessTFAIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     apischema.Rule("tfa-entry-id"),
	MaxLength:   apischema.Ptr(128),
	Typetext:    "<id>",
	Description: "A second factor's id, as the listing gives it.",
}

// registerAccessTFAEndpoints declares the second-factor reads and Unlock TFA.
// Nexara never adds, changes or removes a second factor: Proxmox refuses those
// to an API token (allowtoken => 0), so only the user signed in to Proxmox's own
// GUI can.
func registerAccessTFAEndpoints(reg *Registry, h *handlers.AccessHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/tfa",
		Description: "List the second factors Proxmox shows Nexara's token: every user's with User.Modify or " +
			"Sys.Audit on /access/groups, else those of the groups' members it holds one on. Each user carries " +
			"its entries (id, type, description, created, enable; never a key or a recovery code) and the " +
			"lock state: totp-locked and tfa-locked-until, which is 0 when nothing is locked.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  clusterParams(nil),
		Handler:     h.ListTFA,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/tfa/:userid",
		Description: "List one user's second factors, as the listing shapes them.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  accessUserParams(nil),
		Handler:     h.ListUserTFA,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodGet,
		Path:        accessScope + "/tfa/:userid/:id",
		Description: "Get one second factor of a user: 404 when it has none by that id.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  accessUserParams(apischema.Properties{"id": accessTFAIDParam}),
		Handler:     h.GetTFAEntry,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   accessScope + "/users/:userid/tfa",
		Description: "The second-factor types of a user: realm is the type its realm demands (oath or yubico), " +
			"types the ones the user has configured.",
		Group:       "Proxmox Access Control",
		Permissions: accessView(),
		Parameters:  accessUserParams(nil),
		Handler:     h.GetUserTFATypes,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   accessScope + "/users/:userid/unlock-tfa",
		Description: "Unlock a user's second factors, locked after too many failed attempts. Answers was_locked: false when nothing was locked, including a user with no second factor at all, and 404 when the PVE user does not exist. Needs User.Modify on the user's " +
			"group; the audit row names the user and whether it was locked.",
		Group:       "Proxmox Access Control",
		Permissions: accessManage(),
		Parameters:  accessUserParams(nil),
		Handler:     h.UnlockUserTFA,
	})
}
