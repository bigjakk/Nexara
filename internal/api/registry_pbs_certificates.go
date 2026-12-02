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
}
