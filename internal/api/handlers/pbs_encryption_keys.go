package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// A PBS server's sync encryption keys (proxmox-backup src/api2/config/
// encryption_keys.rs). The key is the create's answer and nowhere else: it is
// never read back, audited, logged or put into an error text. An imported key
// is request-only (proxmox.extraSecretFormKeys scrubs it from PBS's errors, and
// importRefusal, which passes on only known sentences).

const (
	pbsEncryptionKeysNeed = "Encryption keys need Proxmox Backup Server " + proxmox.CapPBSEncryptionKeys + " or newer."
	// pbsKeyInUseSentence is what PBS says when a key a sync job uses is archived
	// or deleted (check_encryption_key_in_use).
	pbsKeyInUseSentence = "in use by sync job"
)

// mapPBSEncryptionKeyError answers a failed key call. A server before 4.1.9 has
// no route (404, or 501): that is the version sentence, but for a call that
// names a key only when the server's version is known to be older, as a 404 may
// be a missing key. A key a sync job uses is 409 in PBS's words.
func mapPBSEncryptionKeyError(ctx context.Context, client *proxmox.PBSClient, err error, needID string, named bool) error {
	if pbsCallNotOffered(err) && (!named || pbsKnownBelow(ctx, client, proxmox.CapPBSEncryptionKeys)) {
		return fiber.NewError(fiber.StatusNotImplemented, pbsEncryptionKeysNeed)
	}
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && strings.Contains(apiErr.Message, pbsKeyInUseSentence) {
		return fiber.NewError(fiber.StatusConflict, strings.TrimSpace(apiErr.Message))
	}
	return mapPBSConfigWriteError(err, needID)
}

// pbsEncryptionKeyView is a key as the list answers it, with the digest of the
// configuration a change to it is sent with.
type pbsEncryptionKeyView struct {
	proxmox.PBSSyncEncryptionKey
	Digest string `json:"digest"`
}

// ListPBSEncryptionKeys handles GET /api/v1/pbs-servers/:pbs_id/encryption-keys.
func (h *BackupHandler) ListPBSEncryptionKeys(c fiber.Ctx, p *apischema.Params) error {
	client, ctx, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	defer cancel()
	archived, _ := p.OptBool("include_archived")
	keys, digest, err := client.ListEncryptionKeys(ctx, archived)
	if err != nil {
		return mapPBSEncryptionKeyError(ctx, client, err, "encryption-keys", false)
	}
	views := make([]pbsEncryptionKeyView, 0, len(keys))
	for _, k := range keys {
		views = append(views, pbsEncryptionKeyView{PBSSyncEncryptionKey: k, Digest: digest})
	}
	return RespondItems(c, views)
}

// importRefusal is what an import's refusal says: PBS's text can quote parts of
// the key (a parse error), in any spelling, so only the sentences PBS is known to
// give are passed on, each as Nexara words it, and anything else is a fixed message.
func importRefusal(msg string) string {
	for _, known := range []struct{ phrase, say string }{
		{"already exists", "An encryption key with that id already exists."},
		{"protected keys not supported", "PBS does not take a key protected by a password."},
		{"failed to parse provided key", "PBS could not parse that key file."},
		{"failed to load provided key", "PBS could not load that key file."},
	} {
		if strings.Contains(msg, known.phrase) {
			return known.say
		}
	}
	return "PBS refused the key."
}

// pbsKeyFileValid is PBS's GUI check of an uploaded key: JSON, an object, with data.
func pbsKeyFileValid(key string) bool {
	var parts map[string]json.RawMessage
	if json.Unmarshal([]byte(key), &parts) != nil {
		return false
	}
	_, ok := parts["data"]
	return ok
}

// CreatePBSEncryptionKey handles POST /api/v1/pbs-servers/:pbs_id/encryption-keys.
// The answer is {id, key}: the key file as PBS sent it, shown once.
func (h *BackupHandler) CreatePBSEncryptionKey(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	id := p.String("key_id")
	key, _ := p.OptString("key")
	imported := key != ""
	if imported && !pbsKeyFileValid(key) {
		return fiber.NewError(fiber.StatusBadRequest, "That does not look like a Proxmox Backup key file.")
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	raw, err := client.CreateEncryptionKey(c.Context(), id, key)
	if err != nil {
		mapped := mapPBSEncryptionKeyError(c.Context(), client, err, "encryption-keys-write", false)
		var fe *fiber.Error
		if imported && errors.As(mapped, &fe) && !slices.Contains([]int{fiber.StatusForbidden, fiber.StatusNotImplemented, fiber.StatusBadGateway,
			fiber.StatusServiceUnavailable, fiber.StatusGatewayTimeout}, fe.Code) {
			fe.Message = importRefusal(fe.Message)
		}
		return mapped
	}
	var info struct {
		Fingerprint string `json:"fingerprint"`
	}
	_ = json.Unmarshal(raw, &info)
	h.auditPBS(c, scope, pbsID, "", "pbs_encryption_key_created", map[string]any{
		"resource_name": id, "fingerprint": auditSafe(info.Fingerprint), "imported": imported})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_encryption_key_created")
	return c.JSON(fiber.Map{"id": id, "key": raw})
}

// UpdatePBSEncryptionKey handles PUT /api/v1/pbs-servers/:pbs_id/encryption-keys/:key_id.
// PBS only toggles, so the key's state is read and the toggle sent when it
// differs: a repeat, or a second tab's, changes nothing. The digest sent is the
// caller's, else the read's, which pins the toggle to the state it decided on.
func (h *BackupHandler) UpdatePBSEncryptionKey(c fiber.Ctx, p *apischema.Params) error {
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
	id, archive := p.String("key_id"), p.Bool("archived")
	ctx, cancel := h.readContext(c)
	keys, digest, err := client.ListEncryptionKeys(ctx, true)
	cancel()
	if err != nil {
		return mapPBSEncryptionKeyError(c.Context(), client, err, "encryption-keys", false)
	}
	var current *proxmox.PBSSyncEncryptionKey
	for i := range keys {
		if keys[i].ID == id {
			current = &keys[i]
		}
	}
	if current == nil {
		return fiber.NewError(fiber.StatusNotFound, "Encryption key not found.")
	}
	if (current.ArchivedAt != nil) == archive {
		return c.JSON(fiber.Map{"status": "unchanged", "archived": archive})
	}
	if sent, ok := p.OptString("digest"); ok {
		digest = sent
	}
	if err := client.ToggleEncryptionKeyArchive(c.Context(), id, digest); err != nil {
		return mapPBSEncryptionKeyError(c.Context(), client, err, "encryption-keys-write", true)
	}
	action := "pbs_encryption_key_restored"
	if archive {
		action = "pbs_encryption_key_archived"
	}
	h.auditPBS(c, scope, pbsID, "", action, map[string]any{"resource_name": id})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, action)
	return c.JSON(fiber.Map{"status": "updated", "archived": archive})
}

// DeletePBSEncryptionKey handles DELETE /api/v1/pbs-servers/:pbs_id/encryption-keys/:key_id.
// Backups encrypted with the key become unreadable, so delete:backup is needed too.
func (h *BackupHandler) DeletePBSEncryptionKey(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	if err := requirePBSScopePerm(c, scope, "delete", "backup"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	id := p.String("key_id")
	digest, _ := p.OptString("digest")
	if err := client.DeleteEncryptionKey(c.Context(), id, digest); err != nil {
		return mapPBSEncryptionKeyError(c.Context(), client, err, "encryption-keys-write", true)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_encryption_key_deleted", map[string]any{"resource_name": id})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_encryption_key_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}
