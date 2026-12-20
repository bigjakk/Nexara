package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsCheckTimeout bounds a whole probe (probePBS): the version read and one
// permissions read per distinct path of pbsTokenNeeds, the registration check's
// against an address the caller named and a registered server's on its page.
const pbsCheckTimeout = 20 * time.Second

// secretMissingMessage is what the check answers for a new server with no secret.
const secretMissingMessage = "Enter the token secret to check the server."

// secretAgainMessage is what the check answers when an edit moves the address
// or the pin and sends no secret.
const secretAgainMessage = "Type the secret again to check a new address."

// Check handles POST /api/v1/pbs-servers/check: whether a PBS server would be
// reachable, would take the token, and would grant what Nexara needs, before
// the server is saved. It stores nothing and writes no audit row, because it
// changes nothing.
//
// Declared Deferred like Create: the cluster to authorize is in the body. With
// pbs_server_id (an edit) the server's own scope is held to manage:pbs as well,
// since the check may use its stored secret.
//
// The stored secret is used only when the request carries no secret AND names
// the address and the pin the secret was saved for, in full. Anything else is
// a stored credential sent to a place it was never entrusted to, which the
// answer refuses without a request leaving (credential_redirect.go).
func (h *PBSHandler) Check(c fiber.Ctx, p *apischema.Params) error {
	if raw := p.String("attached_cluster_id"); raw != "" {
		parsed, err := parseParamUUID(raw)
		if err != nil {
			return err
		}
		if err := requireClusterPerm(c, "manage", "pbs", parsed); err != nil {
			return err
		}
	} else if err := requirePerm(c, "manage", "pbs"); err != nil {
		return err
	}

	apiURL := p.String("api_url")
	tokenID := p.String("token_id")
	secret := p.String("token_secret")
	fingerprint := p.String("tls_fingerprint")

	// Update skips the address policy for an address nobody changed; so does this.
	addressUnchanged := false
	var editingID uuid.UUID
	if rawID, editing := p.OptString("pbs_server_id"); editing && rawID != "" {
		id, err := parseParamUUID(rawID)
		if err != nil {
			return err
		}
		editingID = id
		existing, err := h.queries.GetPBSServer(c.Context(), id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, "PBS server not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
		}
		if existing.ClusterID.Valid {
			if err := requireClusterPerm(c, "manage", "pbs", uuid.UUID(existing.ClusterID.Bytes)); err != nil {
				return err
			}
		} else if err := requirePerm(c, "manage", "pbs"); err != nil {
			return err
		}
		addressUnchanged = apiURL == existing.ApiUrl
		if !p.Has("tls_fingerprint") {
			fingerprint = existing.TlsFingerprint
		}
		if secret == "" {
			// credentialRedirected for the address, and the same rule for the
			// pin: the secret was saved for this certificate too.
			if credentialRedirected(apiURL, existing.ApiUrl, existing.TokenSecretEncrypted, secret) ||
				fingerprint != existing.TlsFingerprint {
				if apiURL != existing.ApiUrl {
					// As Update does: one request that tries to point a stored
					// credential somewhere new is worth a row.
					redirectDetails, _ := json.Marshal(map[string]any{
						"attempted_api_url": auditSafe(apiURL),
						"previous_api_url":  auditSafe(existing.ApiUrl),
					})
					AuditLog(c, h.queries, h.eventPub, existing.ClusterID, "pbs_server", id.String(),
						"pbs_credential_redirect_refused", redirectDetails)
				}
				return c.JSON(pbsProbe{Code: "secret_again", Message: secretAgainMessage, Needs: []pbsProbeNeed{}})
			}
			stored, err := crypto.Decrypt(existing.TokenSecretEncrypted, h.encryptionKey)
			if err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to decrypt PBS credentials")
			}
			secret = stored
		}
	}

	if err := validateURLFormat(apiURL); err != nil {
		return err
	}
	if secret == "" {
		return c.JSON(pbsProbe{Code: "secret_missing", Message: secretMissingMessage, Needs: []pbsProbeNeed{}})
	}
	if !addressUnchanged {
		if err := enforceURLAddressPolicy(c.Context(), apiURL, p.Bool("allow_private_address")); err != nil {
			return renderAddressPolicyError(c, err)
		}
	}

	client, err := proxmox.NewPBSClient(proxmox.ClientConfig{
		BaseURL:        apiURL,
		TokenID:        tokenID,
		TokenSecret:    secret,
		TLSFingerprint: fingerprint,
		Timeout:        pbsCheckTimeout,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "The address or token could not be used")
	}
	ctx, cancel := context.WithTimeout(c.Context(), pbsCheckTimeout)
	defer cancel()
	probe := probePBS(ctx, client)
	if probe.Authenticated {
		probe.SameAs = h.registeredTwin(ctx, c, client, probe.Version, editingID)
	}
	return c.JSON(probe)
}

// registeredTwin is the name of a registered server that reports the same
// instance id as the candidate, for a candidate at PBS 4.1.10 or later (older
// servers have no id) and a server the caller may view; "" when there is none or
// anything cannot be read: it is a warning, so a failure to find out is silence.
// The server being edited is not its own twin.
func (h *PBSHandler) registeredTwin(ctx context.Context, c fiber.Ctx, client *proxmox.PBSClient, version string, editing uuid.UUID) string {
	if !proxmox.VersionAtLeast(version, proxmox.CapPBSIdentity) {
		return ""
	}
	id, err := client.GetIdentity(ctx)
	if err != nil || id == "" {
		return ""
	}
	access, err := accessibleClusters(c, "view", "pbs")
	if err != nil {
		return ""
	}
	servers, err := h.queries.ListPBSServers(ctx)
	if err != nil {
		return ""
	}
	for _, s := range servers {
		if s.ID == editing || s.InstanceID != id {
			continue
		}
		if s.ClusterID.Valid && !access.PermitsCluster(uuid.UUID(s.ClusterID.Bytes)) ||
			!s.ClusterID.Valid && !access.HasGlobal {
			continue
		}
		return s.Name
	}
	return ""
}
