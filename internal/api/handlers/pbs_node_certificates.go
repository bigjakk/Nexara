package handlers

import (
	"crypto/tls"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsCertificatesNeed is the pbsTokenNeeds entry a refused certificate or ACME
// call names: PBS asks Sys.Modify on /system/certificates even to read.
const pbsCertificatesNeed = "certificates"

// requirePBSCertificateWrite is the gate of every route that changes a PBS
// server's certificate or its ACME settings: manage:pbs, then manage:certificate
// on the same scope, so a role that may edit the server but not certificates is
// refused. It returns the scope for the audit row.
func (h *BackupHandler) requirePBSCertificateWrite(c fiber.Ctx, pbsID uuid.UUID) (pgtype.UUID, error) {
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return scope, err
	}
	return scope, requirePBSScopePerm(c, scope, "manage", "certificate")
}

// pbsCertificateUploadResult is POST …/node/certificates/custom's answer: the
// certificates PBS answered once its proxy had reloaded, and the fingerprint of
// the one it serves now, which PBS itself named. The Trust step compares the
// address's live certificate with it, and the server keeps it for an hour, so a
// Trust of it needs no token secret (pbsAttestationLife).
type pbsCertificateUploadResult struct {
	AttestedFingerprint string                       `json:"attested_fingerprint"`
	Certificates        []proxmox.PBSCertificateInfo `json:"certificates"`
}

// GetPBSCertificates handles GET /api/v1/pbs-servers/:pbs_id/node/certificates.
func (h *BackupHandler) GetPBSCertificates(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	infos, err := client.GetPBSCertificateInfo(ctx)
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	return RespondItems(c, infos)
}

// UploadPBSCertificate handles POST /api/v1/pbs-servers/:pbs_id/node/certificates/custom.
//
// A key that does not belong to the chain would leave PBS's proxy without a
// usable certificate, so it is refused unless the caller confirms; PBS itself
// accepts it. The key goes to PBS and nowhere else: not into the audit row, not
// into an error text (extraSecretFormKeys).
func (h *BackupHandler) UploadPBSCertificate(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}

	certificates := p.String("certificates")
	key, _ := p.OptString("key")
	confirmed := p.Bool("confirm_key_mismatch")
	if key != "" && !confirmed {
		if _, pairErr := tls.X509KeyPair([]byte(certificates), []byte(key)); pairErr != nil &&
			strings.Contains(pairErr.Error(), "does not match") {
			return fiber.NewError(fiber.StatusConflict,
				"The key does not match the certificate; PBS's proxy may not start with it. "+
					"Confirm to upload it anyway.")
		}
	}

	server, err := h.pbsServerRow(c, pbsID) // the pin the upload goes through
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	infos, err := client.UploadPBSCertificate(c.Context(), certificates, key, p.Bool("force"))
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}

	attested := ""
	for _, info := range infos {
		if attested == "" || info.Filename == "proxy.pem" {
			attested = info.Fingerprint
		}
	}
	details := map[string]any{"fingerprint": attested, "key_supplied": key != "", "key_mismatch_confirmed": key != "" && confirmed}
	for _, info := range infos {
		if info.Filename == "proxy.pem" {
			details["subject"] = auditSafe(info.Subject)
		}
	}
	h.rememberPBSAttestation(c.Context(), pbsID, server.TlsFingerprint, attested)
	h.auditPBS(c, scope, pbsID, "", "pbs_certificate_uploaded", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_certificate_uploaded")
	return c.JSON(pbsCertificateUploadResult{AttestedFingerprint: attested, Certificates: infos})
}

// DeletePBSCertificate handles DELETE /api/v1/pbs-servers/:pbs_id/node/certificates/custom:
// PBS goes back to a self-signed certificate of its own.
func (h *BackupHandler) DeletePBSCertificate(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.DeletePBSCertificate(c.Context()); err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_certificate_deleted", nil)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_certificate_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// OrderPBSCertificate handles POST /api/v1/pbs-servers/:pbs_id/node/certificates/acme.
// The task replaces the certificate and reloads PBS's proxy, so Nexara's pin
// stops matching while it runs: trackPBSTask records "outcome unknown" for a
// task whose server refuses the pin.
func (h *BackupHandler) OrderPBSCertificate(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	upid, err := client.OrderPBSCertificate(c.Context(), p.Bool("force"))
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_certificate_ordered",
		UPID: upid, Description: "Order an ACME certificate", Extra: map[string]any{"force": p.Bool("force")}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_certificate_ordered")
	return c.JSON(fiber.Map{"upid": upid})
}

// RenewPBSCertificate handles PUT /api/v1/pbs-servers/:pbs_id/node/certificates/acme,
// the renewal PBS's CLI and daily timer do; its GUI only orders.
func (h *BackupHandler) RenewPBSCertificate(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSCertificateWrite(c, pbsID)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	upid, err := client.RenewPBSCertificate(c.Context(), p.Bool("force"))
	if err != nil {
		return mapPBSHostError(err, pbsCertificatesNeed)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Action: "pbs_certificate_renewed",
		UPID: upid, Description: "Renew the ACME certificate", Extra: map[string]any{"force": p.Bool("force")}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_certificate_renewed")
	return c.JSON(fiber.Map{"upid": upid})
}
