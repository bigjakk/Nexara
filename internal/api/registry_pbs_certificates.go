package api

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/api/handlers"
)

// pbsFingerprintPattern is a SHA-256 certificate fingerprint as hex, colon
// separated or bare: the two spellings the pin is compared in
// (proxmox.NormalizeFingerprint).
const pbsFingerprintPattern = `^(?:[0-9A-Fa-f]{2}:){31}[0-9A-Fa-f]{2}$|^[0-9A-Fa-f]{64}$`

// pbsCertificateWriteReason is the Deferred reason of a route that changes a PBS
// server's certificate or its ACME settings: requirePBSHostPerm's, and a second
// permission, manage:certificate, which requirePBSScopePerm checks on the scope
// the first one returned.
const pbsCertificateWriteReason = pbsHostDeferredReason + "; manage:certificate is then checked on that same " +
	"scope through requirePBSScopePerm"

// pbsCertificateWriteRequires is the sentence every such route's Description ends with.
const pbsCertificateWriteRequires = "Requires manage:pbs and manage:certificate on the server's cluster, or both " +
	"instance-wide when it is standalone."

// registerPBSCertificateEndpoints declares the certificate routes of a PBS
// server: the pin Nexara holds and the certificate the server serves, the
// certificate PBS's own panel manages, and its ACME accounts, plugins and
// domains. Each is gated through requirePBSHostPerm (resource pbs), a write
// that changes a certificate or ACME also through requirePBSScopePerm
// (manage:certificate).
func registerPBSCertificateEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/pinned-certificate",
		Description: "Compare the TLS certificate Nexara pins for a PBS server with the one the server serves now, " +
			"read over a handshake of its own, so it answers when the server's certificate has changed and Nexara's " +
			"calls are refused: pinned, pinned_fingerprint, live (fingerprint, not_before and not_after in Unix " +
			"seconds, subject, issuer, whether a CA Nexara trusts vouches for it), matches_pin, storage_fingerprint (what a Proxmox storage of " +
			"this server needs: empty when a public CA vouches for it), and secret_needed: whether " +
			"trusting the live certificate needs the API token secret again. Requires view:pbs on " +
			"the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSPinnedCertificate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/pinned-certificate",
		Description: "Trust the certificate a PBS server serves now: move its pin to the fingerprint the caller " +
			"compared, or pin a server that had none once no CA Nexara trusts vouches for what it serves. " +
			"Refused with 409 when the server serves another certificate by then, when it has no pin and the " +
			"CAs Nexara trusts still verify it, or when the pin or the address changed meanwhile. Never done by itself. " +
			"A server with a stored token secret needs token_secret, the stored one, as an Update that changes the " +
			"pin does (400 without it or for another), unless the certificate is the one PBS named in its answer to " +
			"a certificate upload through Nexara within the last hour, from the same pin. " +
			"Requires manage:pbs on the server's cluster, or the instance-wide manage:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters: pbsParams(apischema.Properties{
			"fingerprint": {
				Type:        apischema.String,
				Pattern:     pbsFingerprintPattern,
				Typetext:    "<SHA256 fingerprint>",
				Description: "The SHA-256 fingerprint of the certificate the caller compared, as GET pinned-certificate showed it.",
			},
			"pinned_fingerprint": {
				Type:        apischema.String,
				MaxLength:   apischema.Ptr(128),
				Typetext:    "<SHA256 fingerprint>",
				Description: "The pin the caller saw in GET pinned-certificate (empty for none). The pin moves only from it; 409 when it has changed.",
			},
			"token_secret": {
				Type:        apischema.String,
				Optional:    true,
				MaxLength:   apischema.Ptr(1024),
				Typetext:    "<secret>",
				Description: "The API token secret stored for the server, when secret_needed says so. Checked, not stored.",
			},
		}),
		Handler: h.TrustPBSCertificate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/node/certificates",
		Description: "Read the certificate a PBS server serves, in PBS's own shape: file name, fingerprint, subject, " +
			"issuer, validity (Unix seconds), names, public key type and size, and the public chain as PEM, never a " +
			"key. PBS asks Sys.Modify on /system/certificates even for this read; a refusal names it. Requires " +
			"view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsHostDeferredReason},
		Parameters:  pbsParams(nil),
		Handler:     h.GetPBSCertificates,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/node/certificates/custom",
		Description: "Replace the certificate a PBS server serves with a custom chain (PEM) and, when given, its " +
			"private key; without a key PBS keeps the one it has. A key that does not belong to the chain is refused " +
			"with 409 unless confirm_key_mismatch is set. The answer carries the certificates PBS answered after its " +
			"proxy reloaded and attested_fingerprint, the one PBS names for what it serves now, for the Trust step; " +
			"Nexara's pin does not move by itself, so its calls are refused until the new certificate is trusted. The " +
			"key is never returned, stored, logged or audited. " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"certificates": {
				Type:        apischema.String,
				MinLength:   apischema.Ptr(1),
				MaxLength:   apischema.Ptr(65536),
				Typetext:    "<PEM>",
				Description: "The certificate chain, PEM encoded.",
			},
			"key":                  optString(16384, "<PEM>", "The private key, PEM encoded. Write-only."),
			"force":                optFlag("Replace the existing certificate files."),
			"confirm_key_mismatch": optFlag("Upload a key that does not belong to the certificate anyway."),
		}),
		Handler: h.UploadPBSCertificate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/node/certificates/custom",
		Description: "Delete the custom certificate: PBS generates a self-signed one in its place and reloads its " +
			"proxy, which changes the fingerprint Nexara pins. " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters:  pbsParams(nil),
		Handler:     h.DeletePBSCertificate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/node/certificates/acme",
		Description: "Order a certificate through the server's ACME account and domains, as a task whose UPID is " +
			"answered. The task replaces the certificate and reloads PBS's proxy, which changes the fingerprint " +
			"Nexara pins. " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"force": optFlag("Replace the existing certificate files."),
		}),
		Handler: h.OrderPBSCertificate,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/node/certificates/acme",
		Description: "Renew the server's ACME certificate when it is within its renewal window, or whatever its age " +
			"with force, as a task whose UPID is answered (PBS's own interface only orders). " +
			pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"force": optFlag("Renew a certificate that is not yet due."),
		}),
		Handler: h.RenewPBSCertificate,
	})
	registerPBSACMEEndpoints(reg, h)
}

// pbsACMENameParam is an ACME account's name as a PATH parameter: PBS's
// PROXMOX_SAFE_ID, anchored so that "." and ".." are refused (the client builds
// the path by concatenation).
var pbsACMENameParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MaxLength:   apischema.Ptr(64),
	Typetext:    "<name>",
	Description: "ACME account name, as the accounts list reports it.",
}

// pbsACMEPluginIDParam is an ACME plugin's id, PLUGIN_ID_SCHEMA: PROXMOX_SAFE_ID of 1 to 32.
var pbsACMEPluginIDParam = apischema.Property{
	Type:        apischema.String,
	Pattern:     pbsSafeIDPattern,
	MinLength:   apischema.Ptr(1),
	MaxLength:   apischema.Ptr(32),
	Typetext:    "<id>",
	Description: "ACME plugin id, as the plugins list reports it.",
}

// pbsACMEPluginParams are the settings a plugin create and a plugin update share,
// PBS's names. create makes the DNS API and its data required, as PBS does.
func pbsACMEPluginParams(create bool) apischema.Properties {
	api := optString(64, "<dns api>", "The DNS API the plugin uses, as the challenge schemas name it (an id such as cf).")
	data := optString(65536, "<KEY=value lines>", "The DNS API's credentials, one KEY=value per line. Write-only: a "+
		"read answers only the names of the keys, and a change replaces all of the data.")
	if create {
		api.Optional, data.Optional = false, false
	}
	return apischema.Properties{
		"api":  api,
		"data": data,
		"disable": {
			Type: apischema.Boolean, Optional: true, Typetext: "<boolean>",
			Description: "Disable the plugin: domains that name it are not validated.",
		},
		"validation-delay": {
			Type: apischema.Integer, Optional: true, Minimum: apischema.Ptr(0.0), Maximum: apischema.Ptr(172800.0),
			Typetext:    "<0-172800>",
			Description: "Seconds to wait for the DNS record to spread before validating; PBS's default is 30.",
		},
	}
}

// pbsNodeACMEKeys are the node settings an ACME write may set or clear.
var pbsNodeACMEKeys = []string{"acme", "acmedomain0", "acmedomain1", "acmedomain2", "acmedomain3", "acmedomain4"}

// registerPBSACMEEndpoints declares the ACME routes of a PBS server: accounts
// (registered, changed and removed as tasks), DNS challenge plugins and the
// account and domains of the node's settings. PBS asks Sys.Modify on
// /system/certificates for all of them, a read included; the domains are part of
// the node configuration (Sys.Audit and Sys.Modify on /system).
func registerPBSACMEEndpoints(reg *Registry, h *handlers.BackupHandler) {
	reads := []struct {
		path, description string
		params            apischema.Properties
		handler           func(fiber.Ctx, *apischema.Params) error
	}{
		{"/acme/accounts", "List the ACME accounts of a PBS server: their names, as PBS lists them.", nil, h.ListPBSACMEAccounts},
		{"/acme/accounts/:name", "Read one ACME account as PBS reads it from its ACME directory: the directory's own " +
			"account object (contact, status), the directory and the account's URL there, and the terms agreed to.",
			apischema.Properties{"name": pbsACMENameParam}, h.GetPBSACMEAccount},
		{"/acme/directories", "List the ACME directories PBS knows by name, with their URLs.", nil, h.ListPBSACMEDirectories},
		{"/acme/challenge-schema", "List the DNS challenge plugin schemas PBS holds: the id a plugin names as its api, " +
			"a name, and the fields its data takes.", nil, h.ListPBSACMEChallengeSchemas},
		{"/acme/plugins", "List the ACME challenge plugins. A plugin's credentials are never read: each carries " +
			"data_keys, the names of the credentials it holds, and a save_token to send back with a change.",
			nil, h.ListPBSACMEPlugins},
		{"/acme/plugins/:plugin_id", "Read one ACME challenge plugin, its credentials left out as in the list.",
			apischema.Properties{"plugin_id": pbsACMEPluginIDParam}, h.GetPBSACMEPlugin},
		{"/node/acme-config", "Read the server's ACME settings out of its node configuration: acme (the account, " +
			"account=<name>) and acmedomain0 to acmedomain4 (domain=<name>[,plugin=<id>][,alias=<name>]), and the " +
			"save_token of the file. The rest of the node configuration is not returned.", nil, h.GetPBSNodeACMEConfig},
	}
	for _, r := range reads {
		reg.Register(Endpoint{
			Method: fiber.MethodGet,
			Path:   pbsBackupScope + r.path,
			Description: r.description + " PBS asks Sys.Modify on /system/certificates for this read (Sys.Audit on /system " +
				"for the node settings). Requires view:pbs on the server's cluster, or the instance-wide view:pbs when " +
				"it is standalone.",
			Group:       "PBS Server",
			Permissions: Permissions{Deferred: pbsHostDeferredReason},
			Parameters:  pbsParams(r.params),
			Handler:     r.handler,
		})
	}
	reg.Register(Endpoint{
		Method: fiber.MethodGet,
		Path:   pbsBackupScope + "/acme/tos",
		Description: "Read the terms of service URL of an ACME directory: PBS's default one, or the one named by " +
			"directory. PBS fetches that directory, so naming one also takes manage:pbs and manage:certificate. " +
			"Requires view:pbs on the server's cluster, or the instance-wide view:pbs when it is standalone.",
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"directory": {
				Type: apischema.String, Optional: true, Pattern: emptyOrACMEURL, MaxLength: apischema.Ptr(1024),
				Typetext:    "<url>",
				Description: "The ACME directory URL. Omitted, PBS's default.",
			},
		}),
		Handler: h.GetPBSACMETOS,
	})

	registerAccountName := pbsACMENameParam
	registerAccountName.Optional = true
	registerAccountName.Description = "The account's name. Omitted, PBS names it default."
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/acme/accounts",
		Description: "Register an ACME account with its directory, as a task whose UPID is answered. eab_kid and " +
			"eab_hmac_key (External Account Binding, PBS 3.1.3) go together; the key is write-only: never returned, " +
			"logged or audited. " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"name": registerAccountName,
			"contact": {
				Type: apischema.String, MinLength: apischema.Ptr(1), MaxLength: apischema.Ptr(512),
				Typetext: "<email>[,<email>...]", Description: "E-mail addresses of the account's contacts.",
			},
			"directory": {
				Type: apischema.String, Optional: true, Pattern: emptyOrACMEURL, MaxLength: apischema.Ptr(1024),
				Typetext: "<url>", Description: "The ACME directory URL. Omitted, PBS's default (Let's Encrypt).",
			},
			"tos_url": {
				Type: apischema.String, Optional: true, Pattern: emptyOrACMEURL, MaxLength: apischema.Ptr(1024),
				Typetext:    "<url>",
				Description: "The directory's terms of service URL: sending it states that they are agreed to.",
			},
			"eab_kid":      optString(256, "<key id>", "External Account Binding key identifier."),
			"eab_hmac_key": optString(1024, "<key>", "External Account Binding HMAC key. Write-only."),
		}),
		Handler: h.RegisterPBSACMEAccount,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/acme/accounts/:name",
		Description: "Change an ACME account's contact addresses, as a task whose UPID is answered. " +
			pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"name":    pbsACMENameParam,
			"contact": optString(512, "<email>[,<email>...]", "E-mail addresses of the account's contacts."),
		}),
		Handler: h.UpdatePBSACMEAccount,
	})
	reg.Register(Endpoint{
		Method: fiber.MethodDelete,
		Path:   pbsBackupScope + "/acme/accounts/:name",
		Description: "Deactivate an ACME account with its directory and remove it, as a task whose UPID is " +
			"answered; with force PBS removes it even when the directory refuses to deactivate it. " +
			pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters: pbsParams(apischema.Properties{
			"name":  pbsACMENameParam,
			"force": optFlag("Remove the account even if the ACME directory refuses to deactivate it."),
		}),
		Handler: h.DeactivatePBSACMEAccount,
	})

	createParams := pbsACMEPluginParams(true)
	createParams["plugin_id"] = pbsACMEPluginIDParam
	createParams["type"] = apischema.Property{
		Type: apischema.String, Enum: []string{"dns"}, Typetext: "<dns>",
		Description: "The plugin type. PBS has DNS plugins and its own fixed standalone one.",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPost,
		Path:   pbsBackupScope + "/acme/plugins",
		Description: "Add an ACME DNS challenge plugin. Its data is write-only and never audited. " +
			pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters:  pbsParams(createParams),
		Handler:     h.CreatePBSACMEPlugin,
	})
	updateParams := pbsACMEPluginParams(false)
	updateParams["plugin_id"] = pbsACMEPluginIDParam
	updateParams["save_token"] = pbsSaveTokenParam
	updateParams["delete"] = apischema.Property{
		Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(2),
		Items:       &apischema.Property{Type: apischema.String, Enum: []string{"disable", "validation-delay"}},
		Typetext:    "<property>[,<property>...]",
		Description: "Settings to clear: disable, validation-delay.",
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/acme/plugins/:plugin_id",
		Description: "Change an ACME plugin: what is named is set, delete clears settings, and data replaces all of the " +
			"plugin's data. save_token, from the plugin read, makes the change refuse a plugin file that changed since " +
			"(409). " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters:  pbsParams(updateParams),
		Handler:     h.UpdatePBSACMEPlugin,
	})
	reg.Register(Endpoint{
		Method:      fiber.MethodDelete,
		Path:        pbsBackupScope + "/acme/plugins/:plugin_id",
		Description: "Delete an ACME plugin. " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters:  pbsParams(apischema.Properties{"plugin_id": pbsACMEPluginIDParam}),
		Handler:     h.DeletePBSACMEPlugin,
	})

	configParams := apischema.Properties{
		"save_token": pbsSaveTokenParam,
		"delete": {
			Type: apischema.Array, Optional: true, MaxLength: apischema.Ptr(len(pbsNodeACMEKeys)),
			Items:       &apischema.Property{Type: apischema.String, Enum: append([]string(nil), pbsNodeACMEKeys...)},
			Typetext:    "<setting>[,<setting>...]",
			Description: "Settings to clear. A setting cannot be set and cleared in one request.",
		},
	}
	for _, key := range pbsNodeACMEKeys {
		configParams[key] = optString(1024, "<property string>", "The "+key+" setting, as PBS stores it.")
	}
	reg.Register(Endpoint{
		Method: fiber.MethodPut,
		Path:   pbsBackupScope + "/node/acme-config",
		Description: "Set the server's ACME account (acme: account=<name>) and its domains (acmedomain0 to acmedomain4: " +
			"domain=<name>[,plugin=<id>][,alias=<name>]). Only these settings of the node configuration can be " +
			"written here. save_token, from the settings read, makes the change refuse a node configuration that " +
			"changed since (409). PBS asks Sys.Modify on /system. " + pbsCertificateWriteRequires,
		Group:       "PBS Server",
		Permissions: Permissions{Deferred: pbsCertificateWriteReason},
		Parameters:  pbsParams(configParams),
		Handler:     h.UpdatePBSNodeACMEConfig,
	})
}
