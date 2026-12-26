package handlers

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/castore"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
)

// TrustedCAHandler serves Admin > Trusted CAs: the CA certificates Nexara trusts beside the
// system's (internal/castore).
type TrustedCAHandler struct {
	queries  *db.Queries
	eventPub *events.Publisher
}

// NewTrustedCAHandler constructs a TrustedCAHandler.
func NewTrustedCAHandler(queries *db.Queries, eventPub *events.Publisher) *TrustedCAHandler {
	return &TrustedCAHandler{queries: queries, eventPub: eventPub}
}

type trustedCAResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Subject     string    `json:"subject"`
	Issuer      string    `json:"issuer"`
	Fingerprint string    `json:"fingerprint"`
	NotBefore   time.Time `json:"not_before"`
	NotAfter    time.Time `json:"not_after"`
	// IsCA is false for a server's self-signed certificate, which vouches for that server alone.
	IsCA      bool      `json:"is_ca"`
	CreatedAt time.Time `json:"created_at"`
}

// trustedCAOf reads what the stored certificate says of itself. One that cannot be read, which
// an import never stores, keeps its row in the list so that it can be removed.
func trustedCAOf(row db.TrustedCaCertificate) trustedCAResponse {
	res := trustedCAResponse{ID: row.ID, Name: row.Fingerprint, Fingerprint: row.Fingerprint, CreatedAt: row.CreatedAt}
	block, _ := pem.Decode([]byte(row.CertificatePem))
	if block == nil {
		return res
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return res
	}
	res.Name, res.Subject, res.Issuer = castore.Name(c), c.Subject.String(), c.Issuer.String()
	res.NotBefore, res.NotAfter = c.NotBefore, c.NotAfter
	res.IsCA = castore.IsCA(c)
	return res
}

// List handles GET /api/v1/trusted-cas.
func (h *TrustedCAHandler) List(c fiber.Ctx, _ *apischema.Params) error {
	rows, err := h.queries.ListTrustedCAs(c.Context())
	if err != nil {
		return InternalError(err, "Failed to list the trusted CA certificates")
	}
	items := make([]trustedCAResponse, len(rows))
	for i, row := range rows {
		items[i] = trustedCAOf(row)
	}
	return RespondItems(c, items)
}

type trustedCAImportResponse struct {
	Items          []trustedCAResponse `json:"items"`
	AlreadyTrusted int                 `json:"already_trusted"`
}

// Import handles POST /api/v1/trusted-cas.
func (h *TrustedCAHandler) Import(c fiber.Ctx, p *apischema.Params) error {
	certs, problem := castore.Parse(p.String("certificates"), time.Now())
	if problem != "" {
		return fiber.NewError(fiber.StatusBadRequest, problem)
	}
	var arg db.AddTrustedCAsParams
	for _, cert := range certs {
		arg.CertificatePems = append(arg.CertificatePems,
			string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})))
		arg.Fingerprints = append(arg.Fingerprints, castore.Fingerprint(cert))
	}
	rows, err := h.queries.AddTrustedCAs(c.Context(), arg)
	if err != nil {
		return InternalError(err, "Failed to store the CA certificates")
	}
	h.apply(c.Context())

	res := trustedCAImportResponse{Items: make([]trustedCAResponse, len(rows)), AlreadyTrusted: len(certs) - len(rows)}
	for i, row := range rows {
		res.Items[i] = trustedCAOf(row)
		h.audit(c, "trusted_ca_imported", res.Items[i])
	}
	if len(rows) == 0 {
		return c.JSON(res)
	}
	return c.Status(fiber.StatusCreated).JSON(res)
}

// Delete handles DELETE /api/v1/trusted-cas/:id.
func (h *TrustedCAHandler) Delete(c fiber.Ctx, p *apischema.Params) error {
	id, err := parseParamUUID(p.String("id"))
	if err != nil {
		return err
	}
	row, err := h.queries.DeleteTrustedCA(c.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "CA certificate not found")
	}
	if err != nil {
		return InternalError(err, "Failed to remove the CA certificate")
	}
	h.apply(c.Context())
	h.audit(c, "trusted_ca_removed", trustedCAOf(row))
	return c.SendStatus(fiber.StatusNoContent)
}

// apply makes this replica trust what is stored now. The others follow within a minute, as does
// this one when the read fails (castore.Follow).
func (h *TrustedCAHandler) apply(ctx context.Context) {
	if err := castore.Load(ctx, h.queries.ListTrustedCAPEMs); err != nil {
		slog.Warn("a change of the trusted CA certificates is not in use here yet; it is read again within a minute", "error", err)
	}
}

func (h *TrustedCAHandler) audit(c fiber.Ctx, action string, ca trustedCAResponse) {
	details, _ := json.Marshal(map[string]any{ // strings and a time: cannot fail
		"resource_name": auditTruncate(ca.Name, 200), "subject": auditTruncate(ca.Subject, 500), "issuer": auditTruncate(ca.Issuer, 500),
		"fingerprint": ca.Fingerprint, "not_after": ca.NotAfter,
	})
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, "trusted_ca", ca.ID.String(), action, details)
}
