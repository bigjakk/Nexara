package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// downloadRedeemReason is the redeem's Public reason, carried verbatim from
// publicRoutes in rbac_route_guard_test.go.
const downloadRedeemReason = "a one-use ticket bound to the browser that minted it; the redeem re-checks the credential and every permission the mint checked"

// registerDownloadEndpoints declares the redeem of a streamed download. The
// mints are each feature's own routes (handlers.DownloadTickets.Mint).
func registerDownloadEndpoints(reg *Registry, t *handlers.DownloadTickets) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pathPrefix + "downloads/:ticket",
		Description: "Stream the file a download ticket was minted for, once. A feature's own route mints the " +
			"ticket (answered as {ticket, expires_in}, good for 60 seconds) and sets a cookie only the minting " +
			"browser holds; this route needs both, then checks again that the minter's session is live and " +
			"that every permission the mint checked is still granted. The answer is an attachment, streamed " +
			"and never held whole. A second redeem, an expired ticket and a ticket whose cookie does not " +
			"match are refused (404, 404, 403).",
		Group:       "Downloads",
		Permissions: Permissions{Public: downloadRedeemReason},
		Parameters: apischema.Properties{
			"ticket": {
				Type:        apischema.String,
				Source:      apischema.SourcePath,
				Pattern:     "^[A-Za-z0-9_-]{43}$",
				MinLength:   apischema.Ptr(43),
				MaxLength:   apischema.Ptr(43),
				Typetext:    "<ticket>",
				Description: "The ticket a download's mint answered.",
			},
		},
		Handler: t.Redeem,
	})
}
