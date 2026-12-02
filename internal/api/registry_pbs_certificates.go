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
			"seconds, subject, issuer, whether the system CAs vouch for it) and matches_pin. Requires view:pbs on " +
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
			"compared. Refused with 409 when the server serves another certificate by then, when it has no pin " +
			"(the system CAs verify it), or when the pin or the address changed meanwhile. Never done by itself. " +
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
}
