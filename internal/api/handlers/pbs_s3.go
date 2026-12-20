package handlers

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsS3SecretKeys are the form fields of an S3 endpoint write that are
// credentials. They go to PBS and nowhere else: not into an audit row (the rows
// name the other fields and say a key changed), not into a response, not into
// an error text (proxmox.extraSecretFormKeys scrubs both).
var pbsS3SecretKeys = []string{"access-key", "secret-key"}

// pbsS3Text, pbsS3Counts and pbsS3Flags are the endpoint settings a write may
// set, under PBS's names, by the kind of value.
var (
	pbsS3Text = []string{
		"endpoint", "region", "fingerprint", "access-key", "secret-key", "rate-in", "burst-in", "rate-out", "burst-out",
	}
	pbsS3Counts = []string{"port", "limit-active-requests", "limit-passive-requests"}
	pbsS3Flags  = []string{"path-style", "use-node-proxy"}
)

// pbsInUseSentence is what PBS says when an S3 endpoint is deleted while a
// datastore uses it (config/s3.rs delete_s3_client_config).
const pbsInUseSentence = "in-use by datastore"

// pbsS3Form is the form a create or an update sends PBS: each setting the caller
// named, a flag as true or false, and provider-quirks as repeated keys. The id,
// the delete list and the digest are the caller's to add.
func pbsS3Form(p *apischema.Params) url.Values {
	form := url.Values{}
	for _, key := range pbsS3Text {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range pbsS3Counts {
		if v, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(v, 10))
		}
	}
	for _, key := range pbsS3Flags {
		if v, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(v))
		}
	}
	for _, quirk := range p.Strings("provider-quirks") {
		form.Add("provider-quirks", quirk)
	}
	return form
}

// pbsS3RedirectKeys are the settings that decide where an endpoint's stored keys
// are sent, or how the connection is vouched for: changing, or clearing, any of
// them without a new secret key would aim the stored one somewhere the operator
// never entered it (the rule every address change has: errCredentialRedirect).
var pbsS3RedirectKeys = []string{"endpoint", "port", "region", "path-style", "fingerprint", "use-node-proxy"}

// pbsS3Redirected is the redirect keys an update sets or clears.
func pbsS3Redirected(form url.Values) []string {
	var keys []string
	for _, key := range pbsS3RedirectKeys {
		if form.Has(key) || slices.Contains(form["delete"], key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// pbsS3AuditFields are the names of the settings a write sent, the keys left out.
func pbsS3AuditFields(form url.Values) []string {
	return slices.DeleteFunc(auditFieldNames(form), func(name string) bool {
		return slices.Contains(pbsS3SecretKeys, name)
	})
}

// pbsS3Reader is the gate and client of a read: view:pbs on the server.
func (h *BackupHandler) pbsS3Reader(c fiber.Ctx, p *apischema.Params) (uuid.UUID, *proxmox.PBSClient, error) {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return uuid.Nil, nil, err
	}
	client, err := h.createPBSClient(c, pbsID)
	return pbsID, client, err
}

// pbsS3EndpointView is an endpoint as a read answers it: PBS's names, the keys
// left out, and the save token of s3.cfg in place of its digest.
type pbsS3EndpointView struct {
	proxmox.PBSS3Endpoint
	SaveToken string `json:"save_token"`
}

// ListPBSS3Endpoints handles GET /api/v1/pbs-servers/:pbs_id/s3-endpoints.
func (h *BackupHandler) ListPBSS3Endpoints(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsS3Reader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	endpoints, digest, err := client.ListS3Endpoints(ctx)
	if err != nil {
		return mapPBSHostError(err, "s3")
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgS3, digest)
	if err != nil {
		return err
	}
	views := make([]pbsS3EndpointView, 0, len(endpoints))
	for _, e := range endpoints {
		views = append(views, pbsS3EndpointView{PBSS3Endpoint: e, SaveToken: token})
	}
	return RespondItems(c, views)
}

// GetPBSS3Endpoint handles GET /api/v1/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id.
func (h *BackupHandler) GetPBSS3Endpoint(c fiber.Ctx, p *apischema.Params) error {
	pbsID, client, err := h.pbsS3Reader(c, p)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	endpoint, digest, err := client.GetS3Endpoint(ctx, p.String("endpoint_id"))
	if err != nil {
		return mapPBSHostError(err, "s3")
	}
	token, err := readPBSConfigToken(h.encryptionKey, pbsID, pbsCfgS3, digest)
	if err != nil {
		return err
	}
	return c.JSON(pbsS3EndpointView{PBSS3Endpoint: *endpoint, SaveToken: token})
}

// ListPBSS3Buckets handles GET /api/v1/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id/buckets.
func (h *BackupHandler) ListPBSS3Buckets(c fiber.Ctx, p *apischema.Params) error {
	_, client, err := h.pbsS3Reader(c, p)
	if err != nil {
		return err
	}
	// PBS asks the object store, which can be slow.
	ctx, cancel := h.readContext(c)
	defer cancel()
	buckets, err := client.ListS3Buckets(ctx, p.String("endpoint_id"))
	if err != nil {
		return pbsReachedHostError(err, "the S3 endpoint", mapPBSHostError(err, "s3-buckets"))
	}
	return RespondItems(c, buckets)
}

// CreatePBSS3Endpoint handles POST /api/v1/pbs-servers/:pbs_id/s3-endpoints.
func (h *BackupHandler) CreatePBSS3Endpoint(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	form := pbsS3Form(p)
	id := p.String("endpoint_id")
	form.Set("id", id)
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.CreateS3Endpoint(c.Context(), form); err != nil {
		return mapPBSHostError(err, "s3-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_s3_endpoint_created", map[string]any{
		"resource_name": id, "endpoint": auditSafe(form.Get("endpoint")), "region": auditSafe(form.Get("region"))})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_s3_endpoint_created")
	return c.JSON(fiber.Map{"status": "created"})
}

// UpdatePBSS3Endpoint handles PUT /api/v1/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id.
// A key left out stays as it is; the save token stands for the s3.cfg the form
// was read from, in place of its digest.
func (h *BackupHandler) UpdatePBSS3Endpoint(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	form := pbsS3Form(p)
	if err := pbsDeleteList(p, form); err != nil {
		return err
	}
	id := p.String("endpoint_id")
	if keys := pbsS3Redirected(form); len(keys) > 0 && (!form.Has("secret-key") || !form.Has("access-key")) {
		h.auditPBS(c, scope, pbsID, "", "pbs_credential_redirect_refused", map[string]any{
			"resource_name": id, "fields": keys})
		return errCredentialRedirect("endpoint's address or connection settings", "access key and secret key")
	}
	// A retarget points the datastores on the endpoint at another store, whose
	// backups are not theirs, so it needs delete:backup too (the operator's
	// decision). Whether one uses it is not asked: PBS lists only the
	// datastores the token may audit.
	if len(pbsS3Redirected(form)) > 0 {
		if err := requirePBSScopePerm(c, scope, "delete", "backup"); err != nil {
			return err
		}
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	digest, err := h.pbsS3SaveDigest(c.Context(), client, pbsID, id, optStr(p, "save_token"))
	if err != nil {
		return err
	}
	if digest != "" {
		form.Set("digest", digest)
	}
	if err := client.UpdateS3Endpoint(c.Context(), id, form); err != nil {
		return mapPBSConfigWriteError(err, "s3-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_s3_endpoint_updated", map[string]any{
		"resource_name": id, "fields": pbsS3AuditFields(form),
		"access_key_changed": form.Has("access-key"), "secret_key_changed": form.Has("secret-key")})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_s3_endpoint_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// pbsS3SaveDigest turns a save token into the digest of s3.cfg PBS compares.
func (h *BackupHandler) pbsS3SaveDigest(ctx context.Context, client *proxmox.PBSClient, pbsID uuid.UUID,
	id, token string) (string, error) {
	return pbsConfigSaveDigest(ctx, h.encryptionKey, pbsID, pbsCfgS3, token,
		func(ctx context.Context) (string, error) {
			_, fresh, err := client.GetS3Endpoint(ctx, id)
			return fresh, err
		})
}

// DeletePBSS3Endpoint handles DELETE /api/v1/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id.
func (h *BackupHandler) DeletePBSS3Endpoint(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	id := p.String("endpoint_id")
	digest, err := h.pbsS3SaveDigest(c.Context(), client, pbsID, id, optStr(p, "save_token"))
	if err != nil {
		return err
	}
	if err := client.DeleteS3Endpoint(c.Context(), id, digest); err != nil {
		var apiErr *proxmox.APIError
		if errors.As(err, &apiErr) && strings.Contains(apiErr.Message, pbsInUseSentence) {
			return fiber.NewError(fiber.StatusConflict, strings.TrimSpace(apiErr.Message))
		}
		return mapPBSConfigWriteError(err, "s3-write")
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_s3_endpoint_deleted", map[string]any{"resource_name": id})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_s3_endpoint_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// CheckPBSS3Endpoint handles POST /api/v1/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id/check.
func (h *BackupHandler) CheckPBSS3Endpoint(c fiber.Ctx, p *apischema.Params) error {
	return h.pbsS3Operation(c, p, "pbs_s3_endpoint_checked", (*proxmox.PBSClient).CheckS3Endpoint, "store-prefix")
}

// ResetPBSS3Counters handles POST /api/v1/pbs-servers/:pbs_id/s3-endpoints/:endpoint_id/reset-counters.
func (h *BackupHandler) ResetPBSS3Counters(c fiber.Ctx, p *apischema.Params) error {
	return h.pbsS3Operation(c, p, "pbs_s3_endpoint_counters_reset", (*proxmox.PBSClient).ResetS3Counters, "store")
}

// pbsS3Operation is check and reset-counters: one bucket, optionally one
// datastore's prefix in it, a PUT PBS answers null to. prefixKey is the
// parameter that names the datastore.
func (h *BackupHandler) pbsS3Operation(c fiber.Ctx, p *apischema.Params, action string,
	call func(*proxmox.PBSClient, context.Context, string, string, string) error, prefixKey string) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	id, bucket, prefix := p.String("endpoint_id"), p.String("bucket"), optStr(p, prefixKey)
	if err := call(client, c.Context(), id, bucket, prefix); err != nil {
		return pbsReachedHostError(err, "the S3 endpoint", mapPBSHostError(err, "s3-check"))
	}
	details := map[string]any{"resource_name": id, "bucket": auditSafe(bucket)}
	if prefix != "" {
		details["datastore"] = auditSafe(prefix)
	}
	h.auditPBS(c, scope, pbsID, "", action, details)
	return c.JSON(fiber.Map{"status": "ok"})
}
