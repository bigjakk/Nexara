package handlers

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/pkg/redisutil"
)

// pbsLiveCertificate is the certificate a PBS server's address serves right
// now, read over an unpinned handshake: so it is readable whether or not it is
// the one Nexara pins. Times are Unix seconds, as PBS's own certificate info.
type pbsLiveCertificate struct {
	Fingerprint string `json:"fingerprint"`
	NotBefore   int64  `json:"not_before"`
	NotAfter    int64  `json:"not_after"`
	Subject     string `json:"subject"`
	Issuer      string `json:"issuer"`
	// CAVerified is whether the CAs Nexara trusts vouch for it as the host's certificate (name and chain checked), the case in which an
	// unpinned server is trusted at all.
	CAVerified bool `json:"ca_verified"`
}

// pbsPinnedCertificate is GET …/pinned-certificate: the pin Nexara holds for a
// server and the certificate the server serves now.
type pbsPinnedCertificate struct {
	Pinned            bool               `json:"pinned"`
	PinnedFingerprint string             `json:"pinned_fingerprint"`
	Live              pbsLiveCertificate `json:"live"`
	// MatchesPin is true only for a pinned server whose live certificate is
	// the pin (compared as hex, whatever the spelling). An unpinned server is
	// trusted through a CA and has nothing to match.
	MatchesPin bool `json:"matches_pin"`
	// SecretNeeded is whether trusting the live certificate needs the API token
	// secret again (TrustPBSCertificate): a server with a stored secret, serving
	// anything but what PBS attested after an upload through Nexara.
	SecretNeeded bool `json:"secret_needed"`
	// StorageFingerprint is what a Proxmox storage of this server needs (pbsStorageFingerprint).
	StorageFingerprint string `json:"storage_fingerprint"`
}

// A certificate uploaded through Nexara is the one exception to "a new pin needs the
// secret": PBS answers the upload, over the connection the pin (or a trusted CA)
// vouched for, with the fingerprint of what it serves from then on. That answer, and
// the pin it came through, are kept here for pbsAttestationLife, server side only, and
// a Trust of exactly that fingerprint from that pin needs no secret. An ACME order
// gives none: PBS answers it with a task and replaces the certificate afterwards.
const pbsAttestationLife = time.Hour

func pbsAttestationKey(pbsID uuid.UUID) string { return "pbs:attested-certificate:" + pbsID.String() }

func pbsAttestation(pin, fingerprint string) string {
	return proxmox.NormalizeFingerprint(pin) + "|" + proxmox.NormalizeFingerprint(fingerprint)
}

// rememberPBSAttestation keeps the fingerprint PBS named in its answer to an upload
// made through pin. Best effort: without it a Trust asks for the secret.
func (h *BackupHandler) rememberPBSAttestation(ctx context.Context, pbsID uuid.UUID, pin, fingerprint string) {
	if h.consoleRDB == nil || fingerprint == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := redisutil.BoundedByContext(ctx, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, h.consoleRDB.Set(ctx, pbsAttestationKey(pbsID), pbsAttestation(pin, fingerprint), pbsAttestationLife).Err()
	}); err != nil {
		slog.Warn("pbs certificate: could not keep the fingerprint PBS attested; trusting it will ask for the token secret",
			"pbs_server_id", pbsID, "error", err)
	}
}

// pbsAttested reports whether PBS attested live after an upload through pin. Nothing
// read, or Redis not answering, is not attested.
func (h *BackupHandler) pbsAttested(ctx context.Context, pbsID uuid.UUID, pin, live string) bool {
	if h.consoleRDB == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	got, err := redisutil.BoundedByContext(ctx, func(ctx context.Context) (string, error) {
		return h.consoleRDB.Get(ctx, pbsAttestationKey(pbsID)).Result()
	})
	return err == nil && subtle.ConstantTimeCompare([]byte(got), []byte(pbsAttestation(pin, live))) == 1
}

// requirePBSTrustSecret refuses moving a stored token secret to a certificate it was
// not saved for, unless the caller re-enters it (the Update rule, errCredentialRepinned)
// or PBS attested the certificate (above). A server holding no secret risks none. It
// answers what allowed it, for the audit row.
func (h *BackupHandler) requirePBSTrustSecret(c fiber.Ctx, p *apischema.Params, server db.PbsServer, live string) (string, error) {
	if server.TokenSecretEncrypted == "" {
		return "no_secret_stored", nil
	}
	if h.pbsAttested(c.Context(), server.ID, server.TlsFingerprint, live) {
		return "attested_upload", nil
	}
	supplied, _ := p.OptString("token_secret")
	if supplied == "" {
		return "", errCredentialRepinned("API token secret")
	}
	stored, err := crypto.Decrypt(server.TokenSecretEncrypted, h.encryptionKey)
	if err != nil {
		return "", InternalError(err, "Failed to read the stored token secret")
	}
	if subtle.ConstantTimeCompare([]byte(supplied), []byte(stored)) != 1 {
		return "", fiber.NewError(fiber.StatusBadRequest, "The API token secret is not the one stored for this server.")
	}
	return "token_secret", nil
}

// pbsTrustedCertificate is PUT …/pinned-certificate's answer.
type pbsTrustedCertificate struct {
	Fingerprint         string `json:"fingerprint"`
	PreviousFingerprint string `json:"previous_fingerprint"`
	// Updated is false when the server was already pinned to it.
	Updated bool `json:"updated"`
}

// pbsLiveLeaf is the certificate a PBS server's stored address serves. The
// address was accepted when the server was registered, so the private-address
// decision is not asked again (VerifyCertificate's reasoning); the always
// blocked classes still are, and the dial control closes the rebinding window.
func pbsLiveLeaf(c fiber.Ctx, server db.PbsServer) (tlsLeafInfo, error) {
	if err := validateURLFormat(server.ApiUrl); err != nil {
		return tlsLeafInfo{}, err
	}
	if err := enforceURLAddressPolicy(c.Context(), server.ApiUrl, true); err != nil {
		return tlsLeafInfo{}, renderAddressPolicyError(c, err)
	}
	ctx, cancel := context.WithTimeout(c.Context(), 15*time.Second)
	defer cancel()
	return tlsLeaf(ctx, server.ApiUrl)
}

func (h *BackupHandler) pbsServerRow(c fiber.Ctx, pbsID uuid.UUID) (db.PbsServer, error) {
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.PbsServer{}, fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return db.PbsServer{}, InternalError(err, "Failed to get PBS server")
	}
	return server, nil
}

// GetPBSPinnedCertificate handles GET /api/v1/pbs-servers/:pbs_id/pinned-certificate.
//
// It dials the server's address itself rather than asking PBS, so it answers
// when the server's certificate has changed and Nexara's own calls are refused
// by the pin. That is exactly when it is needed.
func (h *BackupHandler) GetPBSPinnedCertificate(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	server, err := h.pbsServerRow(c, pbsID)
	if err != nil {
		return err
	}
	live, err := pbsLiveLeaf(c, server)
	if err != nil {
		return err
	}
	pinned := server.TlsFingerprint != ""
	return c.JSON(pbsPinnedCertificate{
		Pinned:            pinned,
		PinnedFingerprint: server.TlsFingerprint,
		Live: pbsLiveCertificate{
			Fingerprint: live.Fingerprint,
			NotBefore:   live.NotBefore.Unix(),
			NotAfter:    live.NotAfter.Unix(),
			Subject:     live.Subject,
			Issuer:      live.Issuer,
			CAVerified:  live.HostVerified,
		},
		MatchesPin:   pinned && proxmox.NormalizeFingerprint(server.TlsFingerprint) == proxmox.NormalizeFingerprint(live.Fingerprint),
		SecretNeeded: server.TokenSecretEncrypted != "" && !h.pbsAttested(c.Context(), pbsID, server.TlsFingerprint, live.Fingerprint),

		StorageFingerprint: pbsStorageFingerprint(server.TlsFingerprint, live),
	})
}

// TrustPBSCertificate handles PUT /api/v1/pbs-servers/:pbs_id/pinned-certificate.
//
// The operator's explicit step to move a server's pin to the certificate it now
// serves, never a silent re-pin: the caller sends the fingerprint they compared,
// and the pin moves only if the server still serves exactly that one, and only
// from the pin the row held when this request read it (UpdatePBSServerTLSFingerprint).
// A server with no pin, trusted through a CA, is pinned this way once
// they no longer vouch for what it serves (a custom certificate deleted, or one
// no CA signed uploaded): Nexara's calls to it are refused until then.
func (h *BackupHandler) TrustPBSCertificate(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	server, err := h.pbsServerRow(c, pbsID)
	if err != nil {
		return err
	}
	// The pin moves only from the one the operator saw.
	if proxmox.NormalizeFingerprint(p.String("pinned_fingerprint")) != proxmox.NormalizeFingerprint(server.TlsFingerprint) {
		return fiber.NewError(fiber.StatusConflict, "The pinned certificate changed; reload and compare.")
	}
	live, err := pbsLiveLeaf(c, server)
	if err != nil {
		return err
	}
	if server.TlsFingerprint == "" && live.HostVerified {
		return fiber.NewError(fiber.StatusConflict,
			"This server is verified by a CA Nexara trusts; there is no pin to change.")
	}
	if proxmox.NormalizeFingerprint(live.Fingerprint) != proxmox.NormalizeFingerprint(p.String("fingerprint")) {
		return fiber.NewError(fiber.StatusConflict, "The certificate changed again; reload and compare.")
	}
	if proxmox.NormalizeFingerprint(live.Fingerprint) == proxmox.NormalizeFingerprint(server.TlsFingerprint) {
		return c.JSON(pbsTrustedCertificate{Fingerprint: server.TlsFingerprint, PreviousFingerprint: server.TlsFingerprint})
	}
	allowedBy, err := h.requirePBSTrustSecret(c, p, server, live.Fingerprint)
	if err != nil {
		return err
	}

	if _, err := h.queries.UpdatePBSServerTLSFingerprint(c.Context(), db.UpdatePBSServerTLSFingerprintParams{
		ID:              pbsID,
		ApiUrl:          server.ApiUrl,
		SeenFingerprint: server.TlsFingerprint,
		NewFingerprint:  live.Fingerprint,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusConflict,
				"The server's address or pin changed while its certificate was being trusted; reload and compare.")
		}
		return InternalError(err, "Failed to update the pinned certificate")
	}
	if cache := proxmoxCacheFromCtx(c); cache != nil {
		cache.PublishInvalidation(c.Context(), proxmox.CacheKindPBS, pbsID)
	}
	if h.consoleRDB != nil { // the attestation is spent; best effort, it names the old pin anyway
		ctx, cancel := context.WithTimeout(c.Context(), time.Second)
		_, _ = redisutil.BoundedByContext(ctx, func(ctx context.Context) (int64, error) {
			return h.consoleRDB.Del(ctx, pbsAttestationKey(pbsID)).Result()
		})
		cancel()
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_certificate_trusted", map[string]any{
		"previous_fingerprint": server.TlsFingerprint,
		"new_fingerprint":      live.Fingerprint,
		"authorized_by":        allowedBy,
	})
	return c.JSON(pbsTrustedCertificate{
		Fingerprint:         live.Fingerprint,
		PreviousFingerprint: server.TlsFingerprint,
		Updated:             true,
	})
}
