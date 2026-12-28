package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// portalAdminScope is the staff side of the self-service portal: its install-wide
// settings here, and the machine list in registry_portal_staff.go.
const portalAdminScope = pathPrefix + "portal-admin"

// registerPortalAdminEndpoints declares the portal's install-wide settings routes. All
// three need manage:portal instance-wide, which only the built-in Admin role holds. The
// five settings rows behind them are reserved from the generic settings routes.
func registerPortalAdminEndpoints(reg *Registry, h *handlers.PortalAdminHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   portalAdminScope + "/settings",
		Description: "Read the portal's install-wide settings: whether it is on, the public address links point " +
			"at, the email channel invites go through, the channel staff are told through, the defaults a handed-over machine starts with, and " +
			"whether invites can be sent yet (ready).",
		Group:       "Portal administration",
		Permissions: globalCheck("manage", "portal"),
		Handler:     h.GetSettings,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   portalAdminScope + "/settings",
		Description: "Change any subset of the portal's settings. public_url is an http or https address with a host " +
			"and no credentials, query or fragment (stored without a trailing slash); mail_channel_id is an enabled " +
			"email channel; staff_channel_id is an enabled channel of any type; an empty string or null clears either; defaults takes any subset of snapshot_limit " +
			"(0 to 100), people_limit (0 to 20), memory_snapshots, min_free_pct (0 to 99), invite_days (1 to 30), restore_limit (a machine's own-backup restores a day, 0 to 10, 0 turning them off; copied onto a machine at handover), restore_concurrency (the portal restores open on one cluster at once, 1 to 10), restore_bwlimit (KiB/s sent with each restore, 0 or more, 0 sending none; changing it to a value above 0 also needs manage:storage instance-wide, 403 otherwise), backup_limit (the backups a machine's people may keep, 0 to 20, 0 turning them off; copied onto a machine at handover), backup_concurrency (the portal backups open on one cluster at once, 1 to 10) and denied_permissions (the portal permissions turned off for a new handover's customer; copied onto a machine at handover). Answers 422 with one " +
			"message per field under details, and writes nothing, when any field is invalid. A plain-http public_url " +
			"answers 422 insecure_url_confirmation_required until the body carries allow_insecure_url true.",
		Group:       "Portal administration",
		Permissions: globalCheck("manage", "portal"),
		Parameters: apischema.Properties{
			"enabled":    {Type: apischema.Boolean, Optional: true, Typetext: "<boolean>", Description: "Switch the portal on or off."},
			"public_url": optString(2048, "<url>", "The address links in portal emails point at. An empty value clears it."),
			"mail_channel_id": {
				Type: apischema.String, Optional: true, Pattern: emptyOrUUID, Typetext: "<uuid>",
				Description: "The email channel invites are sent through. An empty string or null clears it.",
			},
			"mail_channel_updated_at": optString(64, "<timestamp>", "The updated_at of the channel as the page showed it. When it differs from the stored one the save answers 409 channel_changed."),
			"staff_channel_id": {
				Type: apischema.String, Optional: true, Pattern: emptyOrUUID, Typetext: "<uuid>",
				Description: "The channel staff are told through when a customer's machine needs them. An empty string or null clears it.",
			},
			"staff_channel_updated_at": optString(64, "<timestamp>", "The updated_at of the staff channel as the page showed it. When it differs from the stored one the save answers 409 channel_changed."),
			"allow_insecure_url":       optFlag("Confirm a plain-http public_url: the set-password links in invite emails then lead to a page that is not encrypted."),
			"defaults": {
				Type: apischema.Object, Optional: true, Typetext: "<object>",
				Description: "A subset of snapshot_limit, people_limit, memory_snapshots, min_free_pct, invite_days, restore_limit, restore_concurrency, restore_bwlimit, backup_limit, backup_concurrency and denied_permissions.",
			},
		},
		Handler: h.UpdateSettings,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   portalAdminScope + "/settings/test-mail",
		Description: "Send a fixed test email to the caller's own address (sent_to) through the mail channel, the one invites use. 409 " +
			"invites_not_set_up when no usable email channel is chosen; 502 send_failed, with a fixed message, " +
			"when the mail server refuses it.",
		Group:       "Portal administration",
		Permissions: globalCheck("manage", "portal"),
		Handler:     h.TestMail,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   portalAdminScope + "/settings/test-notice",
		Description: "Send a fixed test notice through the staff channel, whose name is sent_to. 409 " +
			"staff_channel_not_set_up when none is chosen or it is disabled or deleted; 502 send_failed, with the " +
			"failure's class and nothing the target said, when it is not delivered.",
		Group:       "Portal administration",
		Permissions: globalCheck("manage", "portal"),
		Handler:     h.TestNotice,
	})
}
