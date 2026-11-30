package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/nut"
	"github.com/bigjakk/nexara/internal/veeam"
)

// VeeamHandler serves the Veeam Backup & Replication server registry.
//
// Every route here is gated on GLOBAL view/manage/delete:veeam rather than
// per-cluster, because one Veeam server can protect N Proxmox clusters —
// unlike a PBS server, which maps to at most one. Knowing a Veeam server
// exists therefore reveals infrastructure spanning clusters the caller may not
// otherwise see, so the registry itself is a global-scope resource. The
// per-cluster scoping the plan calls for applies to the data those servers
// produce (jobs, sessions, restore points), which lands in Phase 2 keyed on
// veeam_platforms.platform_id.
type VeeamHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
	syncTrigger   VeeamSyncTrigger
}

// VeeamSyncTrigger asks the collector for an inventory pass now rather than at
// the next tick. Satisfied by *collector.InventoryTrigger; an interface here so
// the handler package does not depend on the collector.
type VeeamSyncTrigger interface {
	TriggerInventory()
}

// NewVeeamHandler creates a Veeam server handler.
func NewVeeamHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *VeeamHandler {
	return &VeeamHandler{
		queries:       queries,
		encryptionKey: encryptionKey,
		eventPub:      eventPub,
	}
}

// SetSyncTrigger wires the collector's inventory trigger in.
//
// Set after construction because the API server is built before the collector
// exists, mirroring how the syncer receives its event publisher. Optional: it
// stays nil when the collector is disabled (VEEAM_SYNC_INTERVAL=0) or in tests,
// and Create must degrade to the old wait-for-the-tick behaviour rather than
// panic — registering a server has to keep working with no collector running.
func (h *VeeamHandler) SetSyncTrigger(t VeeamSyncTrigger) { h.syncTrigger = t }

// probeTimeout bounds a connection test. Generous relative to the three calls
// it makes, because a first contact often pays a DNS and TLS-handshake cost
// against a server that is not warm.
const veeamProbeTimeout = 45 * time.Second

// veeamServerResponse is the only shape a Veeam server is ever serialized in.
// It has no password field at all — not an empty one, not a redacted one —
// so no future edit can accidentally populate it.
type veeamServerResponse struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	BaseURL        string     `json:"base_url"`
	Username       string     `json:"username"`
	APIRevision    string     `json:"api_revision"`
	ProductVersion string     `json:"product_version"`
	LicenseEdition string     `json:"license_edition"`
	TLSFingerprint string     `json:"tls_fingerprint"`
	VerifyTLS      bool       `json:"verify_tls"`
	Enabled        bool       `json:"enabled"`
	LastSyncAt     *time.Time `json:"last_sync_at"`
	LastSyncError  string     `json:"last_sync_error"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// toVeeamResponse maps a stored row to its wire shape. includeUsername is
// false for read-only callers — see callerSeesUsername.
func toVeeamResponse(s db.VeeamServer, includeUsername bool) veeamServerResponse {
	username := s.Username
	if !includeUsername {
		username = ""
	}
	resp := veeamServerResponse{
		ID:             s.ID,
		Name:           s.Name,
		BaseURL:        s.BaseUrl,
		Username:       username,
		APIRevision:    s.ApiRevision,
		ProductVersion: s.ProductVersion,
		LicenseEdition: s.LicenseEdition,
		TLSFingerprint: s.TlsFingerprint,
		VerifyTLS:      s.VerifyTls,
		Enabled:        s.Enabled,
		LastSyncError:  s.LastSyncError,
		CreatedAt:      s.CreatedAt,
		UpdatedAt:      s.UpdatedAt,
	}
	if s.LastSyncAt.Valid {
		t := s.LastSyncAt.Time
		resp.LastSyncAt = &t
	}
	return resp
}

// Create handles POST /api/v1/veeam-servers.
//
// The server is probed before it is stored, and a failed probe is a failed
// create. That is stricter than the PBS equivalent, deliberately: the probe is
// what produces api_revision, and a row with no pinned revision would fall
// back to whatever schema the server chooses to default to — the exact drift
// the header exists to prevent. Adding a Veeam server already requires the
// host to be reachable (the fingerprint fetch precedes it), so this costs no
// workflow that was otherwise available.
func (h *VeeamHandler) Create(c fiber.Ctx, p *apischema.Params) error {
	name := p.String("name")
	baseURL := p.String("base_url")
	username := p.String("username")
	password := p.String("password")
	fingerprint := p.String("tls_fingerprint")
	verifyTLS := p.Bool("verify_tls")

	if err := validateURLFormat(baseURL); err != nil {
		return err
	}
	if err := enforceURLAddressPolicy(c.Context(), baseURL, p.Bool("allow_private_address")); err != nil {
		return renderAddressPolicyError(c, err)
	}

	if err := requireInsecureTLSAck(!verifyTLS && fingerprint == "", p.Bool("acknowledge_insecure_tls")); err != nil {
		return err
	}

	probe, err := h.probe(c.Context(), veeam.Config{
		BaseURL:        baseURL,
		Username:       username,
		Password:       password,
		TLSFingerprint: fingerprint,
		VerifyTLS:      verifyTLS,
	})
	if err != nil {
		return renderVeeamProbeError(c, err)
	}

	encrypted, err := crypto.Encrypt(password, h.encryptionKey)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to encrypt password")
	}

	server, err := h.queries.CreateVeeamServer(c.Context(), db.CreateVeeamServerParams{
		Name:              name,
		BaseUrl:           baseURL,
		Username:          username,
		PasswordEncrypted: encrypted,
		ApiRevision:       auditTruncate(probe.APIRevision, maxVeeamUpstreamField),
		ProductVersion:    auditTruncate(probe.BuildVersion, maxVeeamUpstreamField),
		LicenseEdition:    auditTruncate(probe.LicenseEdition, maxVeeamUpstreamField),
		TlsFingerprint:    fingerprint,
		VerifyTls:         verifyTLS,
		Enabled:           true,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create Veeam server")
	}

	h.audit(c, server, "veeam_server_created", nil)

	// Ask for an inventory pass now. Without this the server sits with empty
	// jobs, runs and repositories until the next collector tick — up to
	// VeeamSyncInterval — which reads as a broken integration rather than a
	// pending one. The UI shows "Syncing" for exactly this window.
	if h.syncTrigger != nil {
		h.syncTrigger.TriggerInventory()
	}

	return c.Status(fiber.StatusCreated).JSON(toVeeamResponse(server, true))
}

// List handles GET /api/v1/veeam-servers.
func (h *VeeamHandler) List(c fiber.Ctx, _ *apischema.Params) error {
	full, err := h.callerSeesUsername(c)
	if err != nil {
		return err
	}

	servers, err := h.queries.ListVeeamServers(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam servers")
	}

	resp := make([]veeamServerResponse, len(servers))
	for i, s := range servers {
		resp[i] = toVeeamResponse(s, full)
	}
	return RespondItems(c, resp)
}

// Get handles GET /api/v1/veeam-servers/:id.
func (h *VeeamHandler) Get(c fiber.Ctx, p *apischema.Params) error {
	full, err := h.callerSeesUsername(c)
	if err != nil {
		return err
	}

	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}
	return c.JSON(toVeeamResponse(server, full))
}

// callerSeesUsername reports whether the caller may see the configured Veeam
// account name.
//
// The username is half of a domain administrator credential, which is why the
// audit path already keeps it out of a details blob every Viewer can read (see
// the audit doc comment). Returning it from the read endpoints would defeat
// that control through the front door: view:veeam is seeded to the built-in
// Viewer, and 000016 gives Viewer every view action.
//
// manage:veeam holders keep it, because they can already rotate the credential
// and therefore gain nothing from being shown it.
func (h *VeeamHandler) callerSeesUsername(c fiber.Ctx) (bool, error) {
	return hasGlobalPerm(c, "manage", "veeam")
}

// Update handles PUT /api/v1/veeam-servers/:id.
//
// Any change to how we connect — URL, credentials, TLS handling — re-probes
// and refreshes the stored revision, version and edition. Renaming a server or
// toggling `enabled` does not, so an operator can disable an unreachable
// server without first having to make it reachable.
func (h *VeeamHandler) Update(c fiber.Ctx, p *apischema.Params) error {
	existing, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	params := db.UpdateVeeamServerParams{
		ID:                existing.ID,
		Name:              existing.Name,
		BaseUrl:           existing.BaseUrl,
		Username:          existing.Username,
		PasswordEncrypted: existing.PasswordEncrypted,
		ApiRevision:       existing.ApiRevision,
		ProductVersion:    existing.ProductVersion,
		LicenseEdition:    existing.LicenseEdition,
		TlsFingerprint:    existing.TlsFingerprint,
		VerifyTls:         existing.VerifyTls,
		Enabled:           existing.Enabled,
	}

	if name, supplied := p.OptString("name"); supplied {
		// The empty refusal stays HERE rather than becoming a MinLength on the
		// declaration: "name must not be empty" says what to do, and a bare
		// "must be at least 1 character" would not.
		if name == "" {
			return fiber.NewError(fiber.StatusBadRequest, "name must not be empty")
		}
		params.Name = name
	}
	if enabled, supplied := p.OptBool("enabled"); supplied {
		params.Enabled = enabled
	}

	connectionChanged := false
	if baseURL, supplied := p.OptString("base_url"); supplied && baseURL != existing.BaseUrl {
		if err := validateURLFormat(baseURL); err != nil {
			return err
		}
		if err := enforceURLAddressPolicy(c.Context(), baseURL, p.Bool("allow_private_address")); err != nil {
			return renderAddressPolicyError(c, err)
		}
		params.BaseUrl = baseURL
		connectionChanged = true
	}
	if username, supplied := p.OptString("username"); supplied && username != existing.Username {
		if username == "" {
			return fiber.NewError(fiber.StatusBadRequest, "username must not be empty")
		}
		params.Username = username
		connectionChanged = true
	}
	if fingerprint, supplied := p.OptString("tls_fingerprint"); supplied && fingerprint != existing.TlsFingerprint {
		params.TlsFingerprint = fingerprint
		connectionChanged = true
	}
	if verifyTLS, supplied := p.OptBool("verify_tls"); supplied && verifyTLS != existing.VerifyTls {
		params.VerifyTls = verifyTLS
		connectionChanged = true
	}

	// Dropping to a connection with NO verification at all has to be
	// deliberate: the stored password rides on every request to this host, so
	// it would then be in reach of anyone on the path. Neither field is ever
	// sent by the UI, so without this the only callers exercising them are the
	// ones nobody is watching.
	//
	// The predicate is the END STATE, not the individual fields. A pin always
	// outranks verify_tls in the transport, so turning verification off on a
	// pinned server changes nothing and needs no ceremony — and clearing a pin
	// while verification stays on is a legitimate move to a CA-signed address,
	// which is exactly what the edit dialog does when a server is re-homed.
	// Gating on either field alone would block that.
	pinRemoved := params.TlsFingerprint == "" && existing.TlsFingerprint != ""
	wasUnverified := existing.TlsFingerprint == "" && !existing.VerifyTls
	nowUnverified := params.TlsFingerprint == "" && !params.VerifyTls

	// The redirect gate's sibling, as on a NUT server (nut_servers.go Update):
	// an acknowledgement alone must not send the stored password over a
	// connection that is no longer verified, where whoever sits on the path
	// reads it; nor to a certificate the caller just pinned, which counts as
	// verified but is whichever one they chose. Re-entering it shows the caller
	// holds it already. Pinning a server that was unverified is an upgrade and
	// passes. The pins are compared as the transport reads them, so the stored
	// one in another case or with other separators is not a new one. A move of
	// the address is left to the redirect gate below, which answers it, and
	// audits it, under its own name.
	pinChanged := params.TlsFingerprint != "" &&
		nut.NormalizeFingerprint(params.TlsFingerprint) != nut.NormalizeFingerprint(existing.TlsFingerprint)
	if p.String("password") == "" && params.BaseUrl == existing.BaseUrl && !wasUnverified &&
		(nowUnverified || pinChanged) {
		h.audit(c, existing, "veeam_server_credential_downgrade_refused", map[string]any{
			"verify_tls":      params.VerifyTls,
			"tls_pin_changed": pinChanged,
		})
		return fiber.NewError(fiber.StatusBadRequest,
			"Changing how the server's certificate is checked requires re-entering the password. "+
				"The stored one is only ever sent as protected as when it was saved.")
	}

	if err := requireInsecureTLSAck(nowUnverified && !wasUnverified, p.Bool("acknowledge_insecure_tls")); err != nil {
		return err
	}

	// The plaintext password lives only in these two locals, only for as long
	// as the probe needs it. Neither is ever assigned to params.
	//
	// They are TWO rather than one because `password` is REASSIGNED below to
	// the decrypted stored one when the caller sent none, so testing it
	// afterwards would report a rotation for a request that only re-probed.
	// suppliedPassword is what the caller actually sent, and an EMPTY value
	// counts as "sent nothing" here exactly as the *string pointer's
	// `*req.Password != ""` did.
	suppliedPassword := p.String("password")
	password := suppliedPassword
	if password != "" {
		connectionChanged = true
	}

	// ANY change to the address, not merely a change of origin — see
	// credentialRedirected in credential_redirect.go for why, and for the four
	// other stored-credential/mutable-address pairs held to the same rule.
	//
	// Its storedSecret clause is a no-op here and must stay that way: Create
	// requires a non-empty password (and Update only ever assigns a fresh
	// encryption), so PasswordEncrypted is never empty on a reachable row. If
	// that ever stopped holding, an empty ciphertext would fall through to the
	// decrypt below and surface as a 500 rather than this refusal.
	credentialRedirect := credentialRedirected(
		params.BaseUrl, existing.BaseUrl, existing.PasswordEncrypted, password)

	if connectionChanged {
		if password == "" {
			// The stored credential was entrusted to ONE server. Re-using it
			// against a different origin would post a decrypted domain
			// administrator password to whatever is listening there — which
			// is a credential-exfiltration primitive, not an address change:
			// the caller never has to know the password to steal it. Requiring
			// it to be re-typed means the caller can only send a credential
			// they already hold.
			if credentialRedirect {
				// Audited, because this is the one request that is
				// unambiguously an attempt to point a stored domain-admin
				// credential somewhere new. Refusing it silently would make
				// an enumeration of this path invisible.
				h.audit(c, existing, "veeam_server_credential_redirect_refused", map[string]any{
					"attempted_base_url": auditSafe(params.BaseUrl),
				})
				return errCredentialRedirect("server address", "password")
			}

			decrypted, derr := crypto.Decrypt(existing.PasswordEncrypted, h.encryptionKey)
			if derr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to decrypt stored password")
			}
			password = decrypted
		}

		probe, perr := h.probe(c.Context(), veeam.Config{
			BaseURL:        params.BaseUrl,
			Username:       params.Username,
			Password:       password,
			TLSFingerprint: params.TlsFingerprint,
			VerifyTLS:      params.VerifyTls,
		})
		if perr != nil {
			// Audit the FAILED attempt, not just the successful save. A
			// connection that sends a credential somewhere new is worth a row
			// whether or not it worked — otherwise the only trace of a
			// redirected credential is its absence.
			h.audit(c, existing, "veeam_server_connect_failed", map[string]any{
				// Truncated: nothing bounds the length of a URL a caller can
				// submit, and this row is readable by every Viewer.
				"attempted_base_url": auditSafe(params.BaseUrl),
				"base_url_changed":   params.BaseUrl != existing.BaseUrl,
				"username_changed":   params.Username != existing.Username,
				"password_supplied":  suppliedPassword != "",
			})
			return renderVeeamProbeError(c, perr)
		}
		params.ApiRevision = auditTruncate(probe.APIRevision, maxVeeamUpstreamField)
		params.ProductVersion = auditTruncate(probe.BuildVersion, maxVeeamUpstreamField)
		params.LicenseEdition = auditTruncate(probe.LicenseEdition, maxVeeamUpstreamField)

		if suppliedPassword != "" {
			encrypted, eerr := crypto.Encrypt(suppliedPassword, h.encryptionKey)
			if eerr != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to encrypt password")
			}
			params.PasswordEncrypted = encrypted
		}
	}

	server, err := h.queries.UpdateVeeamServer(c.Context(), params)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to update Veeam server")
	}

	// What a later security review will want: whether the credential moved,
	// whether it was rotated, and whether the transport protecting it was
	// weakened. None of it reveals a secret — the username is deliberately
	// absent (see the audit doc comment).
	h.audit(c, server, "veeam_server_updated", map[string]any{
		"password_rotated": suppliedPassword != "",
		"verify_tls":       server.VerifyTls,
		"tls_pin_removed":  pinRemoved,
		"base_url_changed": server.BaseUrl != existing.BaseUrl,
		"username_changed": server.Username != existing.Username,
	})

	return c.JSON(toVeeamResponse(server, true))
}

// Delete handles DELETE /api/v1/veeam-servers/:id.
func (h *VeeamHandler) Delete(c fiber.Ctx, p *apischema.Params) error {
	existing, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	if err := h.queries.DeleteVeeamServer(c.Context(), existing.ID); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to delete Veeam server")
	}

	// After the delete, not before: audit_log has no foreign key to
	// veeam_servers, so the row survives on its own, and auditing first would
	// leave a "deleted" record for a delete that failed.
	h.audit(c, existing, "veeam_server_deleted", nil)

	return c.SendStatus(fiber.StatusNoContent)
}

// Test handles POST /api/v1/veeam-servers/:id/test.
//
// Gated on manage rather than view: it makes an outbound authenticated
// connection using stored admin credentials, which is not a read of Nexara's
// own state. Persists nothing — an operator diagnosing a broken server should
// not have the act of diagnosing it rewrite the row.
func (h *VeeamHandler) Test(c fiber.Ctx, p *apischema.Params) error {
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	password, err := crypto.Decrypt(server.PasswordEncrypted, h.encryptionKey)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to decrypt stored password")
	}

	probe, err := h.probe(c.Context(), veeam.Config{
		BaseURL:        server.BaseUrl,
		Username:       server.Username,
		Password:       password,
		APIRevision:    server.ApiRevision,
		TLSFingerprint: server.TlsFingerprint,
		VerifyTLS:      server.VerifyTls,
	})

	// Audited either way: this is the endpoint that spends a real logon
	// against the stored account, so a burst of failures here is what an
	// account lockout looks like from Nexara's side.
	h.audit(c, server, "veeam_server_tested", map[string]any{"succeeded": err == nil})

	if err != nil {
		return renderVeeamProbeError(c, err)
	}

	return c.JSON(probe)
}

// fetch loads the server named by :id, mapping a missing row to 404.
func (h *VeeamHandler) fetch(c fiber.Ctx, p *apischema.Params) (db.VeeamServer, error) {
	id, err := veeamServerID(p)
	if err != nil {
		return db.VeeamServer{}, err
	}
	server, err := h.queries.GetVeeamServer(c.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.VeeamServer{}, fiber.NewError(fiber.StatusNotFound, "Veeam server not found")
		}
		return db.VeeamServer{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get Veeam server")
	}
	return server, nil
}

// probe builds a throwaway client, runs the connection test, and releases the
// token it minted.
//
// The client is not cached: Phase 1 has no sync loop, and a per-probe client
// means the plaintext password has no lifetime beyond this call.
func (h *VeeamHandler) probe(ctx context.Context, cfg veeam.Config) (*veeam.ProbeResult, error) {
	cfg.Timeout = veeamProbeTimeout

	client, err := veeam.New(cfg)
	if err != nil {
		return nil, err
	}

	probeCtx, cancel := context.WithTimeout(ctx, veeamProbeTimeout)
	defer cancel()

	result, err := client.Probe(probeCtx)
	// Release the session even when the probe failed part-way — a successful
	// auth followed by a failed version check still left a token on the
	// server. Best-effort: it expires on its own in 15 minutes.
	_ = client.Logout(probeCtx)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// audit records a Veeam server mutation.
//
// clusterID is deliberately the zero (NULL) pgtype.UUID: a Veeam server is not
// a per-cluster resource, and attributing it to one cluster would both be
// wrong and narrow the row out of a scoped reader's view.
//
// Details never carry the password, and never carry the username either.
// view:audit is granted to every Viewer by default, and the username is half
// of a domain administrator credential — a fact worth keeping out of a row
// every read-only account can list.
func (h *VeeamHandler) audit(c fiber.Ctx, server db.VeeamServer, action string, extra map[string]any) {
	AuditLog(c, h.queries, h.eventPub,
		pgtype.UUID{}, "veeam_server", server.ID.String(), action,
		veeamAuditDetails(server, extra))
}

// auditOnCluster records a Veeam mutation of one cluster's data, such as a
// guest pin, under that cluster: an auditor scoped to it then sees it, where
// audit's server-wide rows reach only an install-wide reader. Like auditJob's,
// its details name the server but leave out its build and licence, which are
// served only install-wide.
func (h *VeeamHandler) auditOnCluster(c fiber.Ctx, server db.VeeamServer, clusterID uuid.UUID, action string, extra map[string]any) {
	details := map[string]any{"name": auditSafe(server.Name)}
	for k, v := range extra {
		details[k] = v
	}
	AuditLog(c, h.queries, h.eventPub,
		ClusterUUID(clusterID), "veeam_server", server.ID.String(), action,
		marshalAuditDetails(details))
}

// veeamAuditDetails builds the details blob for a Veeam audit row. Split out
// from audit so TestVeeamAuditDetailsCarryNoSecrets can assert its contents
// without a database.
func veeamAuditDetails(server db.VeeamServer, extra map[string]any) json.RawMessage {
	details := map[string]any{
		"name": server.Name,
		// Both come off the wire from a server the caller chose, and nothing
		// upstream bounds either — buildVersion only has to start with two
		// numeric components to pass the version gate. audit_log.details is
		// written once per request, never trimmed, and readable by every
		// Viewer, so upstream text is capped here as it is everywhere else.
		"product_version": auditSafe(server.ProductVersion),
		"license_edition": auditSafe(server.LicenseEdition),
	}
	for k, v := range extra {
		details[k] = v
	}

	// Marshal rather than concatenate: a server name containing a quote would
	// otherwise produce a malformed details blob.
	blob, err := json.Marshal(details)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return blob
}

// maxVeeamUpstreamField bounds a value read off a Veeam server before it is
// stored — see veeam.MaxUpstreamField, which the sync's refresh also applies.
const maxVeeamUpstreamField = veeam.MaxUpstreamField

// requireInsecureTLSAck refuses a request that would store or keep a
// credential against an unverified connection unless the caller says so
// explicitly.
//
// A confirm-and-proceed gate rather than a refusal, matching how this project
// handles private addresses: a lab with an unreachable internal CA is a real
// case. What it removes is doing it by accident, or by a request the UI never
// makes and nobody reviews.
func requireInsecureTLSAck(insecure, acknowledged bool) error {
	if !insecure || acknowledged {
		return nil
	}
	return fiber.NewError(fiber.StatusUnprocessableEntity,
		"This would send the stored administrator password over a connection whose "+
			"certificate is never verified. Pin the certificate instead, or re-submit "+
			"with acknowledge_insecure_tls=true to confirm.")
}

// renderVeeamProbeError turns a client error into the most actionable HTTP
// response available. Each branch exists because the operator's next action
// differs: fix the credential, upgrade the server, fix the URL, or trust the
// certificate.
func renderVeeamProbeError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, veeam.ErrAuthFailed):
		// 422, never 401. A 401 from Nexara's own API means "your session is
		// invalid", and the SPA's api-client acts on that: it burns a token
		// refresh and REPLAYS the request, which runs the probe a second time
		// and spends a second failed logon against what is usually a domain
		// admin account — halving the operator's lockout budget per click.
		// If that refresh happens to be refused, the client clears the session
		// and logs the operator out because their *Veeam* password was wrong.
		// clusters_bootstrap.go takes the same 422 line for PVE.
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
			"error":   "veeam_auth_failed",
			"message": err.Error(),
		})
	case errors.Is(err, veeam.ErrVersionUnsupported):
		return fiber.NewError(fiber.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, veeam.ErrRevisionUnknown):
		return fiber.NewError(fiber.StatusUnprocessableEntity,
			"Could not negotiate a supported Veeam API version with this server. "+err.Error())
	case errors.Is(err, veeam.ErrUnreachable):
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	case errors.Is(err, veeam.ErrInvalidInput):
		return fiber.NewError(fiber.StatusBadRequest, err.Error())
	default:
		return fiber.NewError(fiber.StatusBadGateway, err.Error())
	}
}
