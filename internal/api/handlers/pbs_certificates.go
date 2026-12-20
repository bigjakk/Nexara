package handlers

import (
	"context"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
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
	// CAVerified is whether the system CAs vouch for it as the host's certificate (name and chain checked), the case in which an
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
	// trusted through the system CAs and has nothing to match.
	MatchesPin bool `json:"matches_pin"`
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
		return db.PbsServer{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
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
		MatchesPin: pinned && proxmox.NormalizeFingerprint(server.TlsFingerprint) == proxmox.NormalizeFingerprint(live.Fingerprint),
	})
}

// TrustPBSCertificate handles PUT /api/v1/pbs-servers/:pbs_id/pinned-certificate.
//
// The operator's explicit step to move a server's pin to the certificate it now
// serves, never a silent re-pin: the caller sends the fingerprint they compared,
// and the pin moves only if the server still serves exactly that one, and only
// from the pin the row held when this request read it (UpdatePBSServerTLSFingerprint).
// A server with no pin, trusted through the system CAs, is pinned this way once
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
			"This server is verified by the system CAs; there is no pin to change.")
	}
	if proxmox.NormalizeFingerprint(live.Fingerprint) != proxmox.NormalizeFingerprint(p.String("fingerprint")) {
		return fiber.NewError(fiber.StatusConflict, "The certificate changed again; reload and compare.")
	}
	if proxmox.NormalizeFingerprint(live.Fingerprint) == proxmox.NormalizeFingerprint(server.TlsFingerprint) {
		return c.JSON(pbsTrustedCertificate{Fingerprint: server.TlsFingerprint, PreviousFingerprint: server.TlsFingerprint})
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
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to update the pinned certificate")
	}
	if cache := proxmoxCacheFromCtx(c); cache != nil {
		cache.PublishInvalidation(c.Context(), proxmox.CacheKindPBS, pbsID)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_certificate_trusted", map[string]any{
		"previous_fingerprint": server.TlsFingerprint,
		"new_fingerprint":      live.Fingerprint,
	})
	return c.JSON(pbsTrustedCertificate{
		Fingerprint:         live.Fingerprint,
		PreviousFingerprint: server.TlsFingerprint,
		Updated:             true,
	})
}
