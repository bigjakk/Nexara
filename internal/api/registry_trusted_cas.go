package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// registerTrustedCAEndpoints declares Admin > Trusted CAs. All three take manage:settings, as the
// change is the install's, and manage:user, which guards LDAP and SSO: whoever chooses the CAs can,
// from a place on the network, answer for the directory or the provider, and so decide who signs in.
func registerTrustedCAEndpoints(reg *Registry, h *handlers.TrustedCAHandler) {
	const scope = pathPrefix + "trusted-cas"
	permissions := Permissions{AllOf: []Check{
		{Action: "manage", Resource: "settings", Scope: ScopeGlobal},
		{Action: "manage", Resource: "user", Scope: ScopeGlobal},
	}}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   scope,
		Description: "List the imported CA certificates, which Nexara trusts beside the system's own on every TLS " +
			"connection it opens. is_ca is false for a server's self-signed certificate, which vouches for that server alone.",
		Group:       "Settings",
		Permissions: permissions,
		Parameters:  apischema.Properties{},
		Handler:     h.List,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   scope,
		Description: "Import CA certificates. All of the text is taken or none of it: a private key, an expired " +
			"or version 1 certificate, or one a CA issued to a server answers 400 naming the problem. New connections trust them at " +
			"once, and those of other Nexara replicas within a minute. items holds the ones added, already_trusted counts " +
			"the ones that were there; 201 when any was added, else 200.",
		Group:       "Settings",
		Permissions: permissions,
		Parameters: apischema.Properties{
			"certificates": {
				Type: apischema.String, Source: apischema.SourceBody, MinLength: apischema.Ptr(1),
				MaxLength: apischema.Ptr(262144), Typetext: "<PEM>",
				Description: "One or more certificates in PEM: a root CA, an intermediate CA, or a server's self-signed certificate.",
			},
		},
		Handler: h.Import,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   scope + "/:id",
		Description: "Stop trusting an imported CA certificate. New connections to a server whose certificate it issued " +
			"fail, unless a pinned fingerprint vouches for the server; an open console lasts until it closes.",
		Group:       "Settings",
		Permissions: permissions,
		Parameters: apischema.Properties{"id": {
			Type: apischema.String, Format: "uuid", Source: apischema.SourcePath, Typetext: "<uuid>",
			Description: "The certificate's identifier in the list.",
		}},
		Handler: h.Delete,
	})
}
