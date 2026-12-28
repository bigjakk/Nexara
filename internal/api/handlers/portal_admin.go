package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/notifications"
	"github.com/bigjakk/nexara/internal/portal"
)

// PortalAdminHandler is the staff side of the self-service portal's install-wide
// settings: the switch, the address links point at, the mail channel, the staff
// channel and the defaults. The five settings rows are written only here (the generic settings
// routes refuse them).
type PortalAdminHandler struct {
	pool     txOptionsBeginner
	queries  *db.Queries
	eventPub *events.Publisher
	mailer   portal.Mailer // nil: no encryption key, so no way to read a channel
	// registry and encryptionKey send the test notice through the staff channel.
	registry      *notifications.Registry
	encryptionKey string
}

// NewPortalAdminHandler creates the handler. pool begins the settings
// transaction; mailer sends the test email, registry the test notice.
func NewPortalAdminHandler(pool *pgxpool.Pool, queries *db.Queries, eventPub *events.Publisher, mailer portal.Mailer, registry *notifications.Registry, encryptionKey string) *PortalAdminHandler {
	h := &PortalAdminHandler{queries: queries, eventPub: eventPub, mailer: mailer, registry: registry, encryptionKey: encryptionKey}
	if pool != nil { // a nil *pgxpool.Pool in the interface would not compare equal to nil
		h.pool = pool
	}
	return h
}

type portalDefaultsJSON struct {
	SnapshotLimit   int  `json:"snapshot_limit"`
	PeopleLimit     int  `json:"people_limit"`
	MemorySnapshots bool `json:"memory_snapshots"`
	MinFreePct      int  `json:"min_free_pct"`
	InviteDays      int  `json:"invite_days"`
	// RestoreLimit, RestoreConcurrency and RestoreBWLimit are the own-backup restore's: a machine's
	// restores a day, the portal restores open on a cluster at once, and the bandwidth limit (KiB/s,
	// 0 for none) sent with each.
	RestoreLimit       int `json:"restore_limit"`
	RestoreConcurrency int `json:"restore_concurrency"`
	RestoreBWLimit     int `json:"restore_bwlimit"`
	// BackupLimit and BackupConcurrency are the customer-made backups': a machine's backups kept, and
	// the portal backups open on a cluster at once.
	BackupLimit       int `json:"backup_limit"`
	BackupConcurrency int `json:"backup_concurrency"`
	// DeniedPermissions is what a new handover starts with turned off for its customer.
	DeniedPermissions []string `json:"denied_permissions"`
}

func portalDefaultsFrom(d portal.Defaults) portalDefaultsJSON {
	return portalDefaultsJSON{
		SnapshotLimit: d.SnapshotLimit, PeopleLimit: d.PeopleLimit, MemorySnapshots: d.MemorySnapshots,
		MinFreePct: d.MinFreePct, InviteDays: d.InviteDays,
		RestoreLimit: d.RestoreLimit, RestoreConcurrency: d.RestoreConcurrency, RestoreBWLimit: d.RestoreBWLimit,
		BackupLimit: d.BackupLimit, BackupConcurrency: d.BackupConcurrency, DeniedPermissions: portalStrings(d.DeniedPermissions),
	}
}

type portalSettingsResponse struct {
	Enabled       bool       `json:"enabled"`
	PublicURL     string     `json:"public_url"`
	MailChannelID *uuid.UUID `json:"mail_channel_id"`
	// StaffChannelID is who is told when a customer's machine needs staff; null is nobody.
	StaffChannelID *uuid.UUID         `json:"staff_channel_id"`
	Defaults       portalDefaultsJSON `json:"defaults"`
	Ready          struct {
		PublicURL bool `json:"public_url"`
		Mail      bool `json:"mail"`
	} `json:"ready"`
}

func (h *PortalAdminHandler) settingsResponse(c fiber.Ctx) (portalSettingsResponse, error) {
	s, err := portal.LoadSettings(c.Context(), h.queries)
	if err != nil {
		return portalSettingsResponse{}, InternalError(err, "Failed to read the portal settings")
	}
	ready, err := portal.CheckReady(c.Context(), h.queries, s)
	if err != nil {
		return portalSettingsResponse{}, InternalError(err, "Failed to read the portal settings")
	}
	resp := portalSettingsResponse{
		Enabled: s.Enabled, PublicURL: s.PublicURL,
		Defaults: portalDefaultsFrom(s.Defaults),
	}
	if s.MailChannelID != uuid.Nil {
		resp.MailChannelID = &s.MailChannelID
	}
	if s.StaffChannelID != uuid.Nil {
		resp.StaffChannelID = &s.StaffChannelID
	}
	resp.Ready.PublicURL, resp.Ready.Mail = ready.PublicURL, ready.Mail
	return resp, nil
}

// GetSettings handles GET /api/v1/portal-admin/settings.
func (h *PortalAdminHandler) GetSettings(c fiber.Ctx, _ *apischema.Params) error {
	resp, err := h.settingsResponse(c)
	if err != nil {
		return err
	}
	return c.JSON(resp)
}

// portalFieldErrors answers 422 with one message per field.
func portalFieldErrors(c fiber.Ctx, fields map[string]string) error {
	return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
		"error": "invalid_settings", "message": "Some of the settings are not valid.", "details": fields,
	})
}

// bodyHasNull reports whether the JSON body names key with the value null. The
// parameter engine reads null as "not sent", which cannot tell clearing the mail
// channel from leaving it alone.
func bodyHasNull(c fiber.Ctx, key string) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(c.Body(), &m) != nil {
		return false
	}
	return bytes.Equal(bytes.TrimSpace(m[key]), []byte("null"))
}

// defaultsFromObject applies the sent subset of defaults over base.
func defaultsFromObject(obj map[string]any, base portal.Defaults) (merged portal.Defaults, errs map[string]string) {
	errs = map[string]string{}
	ranged := func(key string, v any, lo, hi int, dst *int) {
		var n float64
		switch x := v.(type) {
		case json.Number:
			f, err := x.Float64()
			if err != nil {
				errs["defaults."+key] = "must be a whole number"
				return
			}
			n = f
		case float64:
			n = x
		default:
			errs["defaults."+key] = "must be a whole number"
			return
		}
		if n != math.Trunc(n) || n < float64(lo) || n > float64(hi) {
			errs["defaults."+key] = "must be a whole number from " + strconv.Itoa(lo) + " to " + strconv.Itoa(hi)
			return
		}
		*dst = int(n)
	}
	for key, v := range obj {
		switch key {
		case "snapshot_limit":
			ranged(key, v, 0, portal.MaxSnapshotLimit, &base.SnapshotLimit)
		case "people_limit":
			ranged(key, v, 0, portal.MaxPeopleLimit, &base.PeopleLimit)
		case "min_free_pct":
			ranged(key, v, 0, portal.MaxMinFreePct, &base.MinFreePct)
		case "invite_days":
			ranged(key, v, portal.MinInviteDays, portal.MaxInviteDays, &base.InviteDays)
		case "restore_limit":
			ranged(key, v, 0, portal.MaxRestoreLimit, &base.RestoreLimit)
		case "restore_concurrency":
			ranged(key, v, portal.MinRestoreConcurrency, portal.MaxRestoreConcurrency, &base.RestoreConcurrency)
		case "backup_limit":
			ranged(key, v, 0, portal.MaxBackupLimit, &base.BackupLimit)
		case "backup_concurrency":
			ranged(key, v, portal.MinBackupConcurrency, portal.MaxBackupConcurrency, &base.BackupConcurrency)
		case "restore_bwlimit":
			ranged(key, v, 0, portal.MaxRestoreBWLimit, &base.RestoreBWLimit)
		case "memory_snapshots":
			b, ok := v.(bool)
			if !ok {
				errs["defaults."+key] = "must be true or false"
				continue
			}
			base.MemorySnapshots = b
		case "denied_permissions":
			off, ok := deniedFromAny(v)
			if !ok {
				errs["defaults."+key] = "must be a list of portal permissions"
				continue
			}
			base.DeniedPermissions = off
		default:
			errs["defaults."+key] = "is not a setting"
		}
	}
	return base, errs
}

// deniedFromAny reads a JSON list of portal permissions to turn off.
func deniedFromAny(v any) ([]portal.Permission, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	names := make([]portal.Permission, len(list))
	for i, e := range list {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		names[i] = portal.Permission(s)
	}
	off, err := portal.NormalizeDenied(names)
	return off, err == nil
}

// portalChannelFields are the two settings that name a notification channel. They differ only in
// which channels fit.
var portalChannelFields = []struct {
	param, seen, name, mustBe string
	fits                      func(db.NotificationChannel) bool
	set                       func(*portal.SettingsUpdate, uuid.UUID)
	chosen                    func(portal.SettingsUpdate) *uuid.UUID
}{
	{
		param: "mail_channel_id", seen: "mail_channel_updated_at", name: "mail channel",
		mustBe: "must be an enabled email channel",
		fits:   func(ch db.NotificationChannel) bool { return ch.Enabled && ch.ChannelType == "email" },
		set:    func(u *portal.SettingsUpdate, id uuid.UUID) { u.MailChannelID = &id },
		chosen: func(u portal.SettingsUpdate) *uuid.UUID { return u.MailChannelID },
	},
	{
		param: "staff_channel_id", seen: "staff_channel_updated_at", name: "staff channel",
		mustBe: "must be an enabled channel",
		fits:   func(ch db.NotificationChannel) bool { return ch.Enabled },
		set:    func(u *portal.SettingsUpdate, id uuid.UUID) { u.StaffChannelID = &id },
		chosen: func(u portal.SettingsUpdate) *uuid.UUID { return u.StaffChannelID },
	},
}

// UpdateSettings handles PUT /api/v1/portal-admin/settings: any subset of the
// writable fields. Validated whole, then written in one transaction; an invalid
// field answers 422 and writes nothing.
func (h *PortalAdminHandler) UpdateSettings(c fiber.Ctx, p *apischema.Params) error {
	if h.pool == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Settings are unavailable")
	}
	current, err := portal.LoadSettings(c.Context(), h.queries)
	if err != nil {
		return InternalError(err, "Failed to read the portal settings")
	}

	var upd portal.SettingsUpdate
	changed := map[string]any{}
	errs := map[string]string{}

	if v, ok := p.OptBool("enabled"); ok {
		upd.Enabled = &v
		changed["enabled"] = v
	}
	if v, ok := p.OptString("public_url"); ok {
		n, err := portal.NormalizePublicURL(v)
		if err != nil {
			errs["public_url"] = err.Error()
		} else {
			upd.PublicURL = &n
			changed["public_url"] = n
		}
	}
	for _, f := range portalChannelFields {
		v, ok := p.OptString(f.param)
		if !ok && !bodyHasNull(c, f.param) {
			continue
		}
		id := uuid.Nil
		if v != "" {
			id, err = uuid.Parse(v)
			if err != nil {
				errs[f.param] = "must be a channel id"
				continue
			}
			ch, cerr := h.queries.GetNotificationChannel(c.Context(), id)
			switch {
			case errors.Is(cerr, pgx.ErrNoRows):
				errs[f.param] = f.mustBe
				continue
			case cerr != nil:
				return InternalError(cerr, "Failed to read the "+f.name)
			case !f.fits(ch):
				errs[f.param] = f.mustBe
				continue
			}
		}
		f.set(&upd, id)
		if id == uuid.Nil {
			changed[f.param] = nil
		} else {
			changed[f.param] = id.String()
		}
	}
	if p.Has("defaults") {
		merged, derrs := defaultsFromObject(p.Object("defaults"), current.Defaults)
		for k, m := range derrs {
			errs[k] = m
		}
		if len(derrs) == 0 {
			upd.Defaults = &merged
			changed["defaults"] = portalDefaultsFrom(merged)
		}
	}
	if len(errs) > 0 {
		return portalFieldErrors(c, errs)
	}
	// A restore bandwidth limit above 0 rides on every portal restore on every cluster and can lift the
	// limits configured there, which a staff restore may do only with manage:storage (bwlimit.go): so a
	// new one needs it install-wide. 0 sends none, and the stored limit can be saved back unchanged.
	if upd.Defaults != nil && upd.Defaults.RestoreBWLimit > 0 && upd.Defaults.RestoreBWLimit != current.Defaults.RestoreBWLimit {
		allowed, err := hasGlobalPerm(c, "manage", "storage")
		if err != nil {
			return err
		}
		if !allowed {
			return fiber.NewError(fiber.StatusForbidden, "A restore bandwidth limit of "+strconv.Itoa(upd.Defaults.RestoreBWLimit)+
				" KiB/s can lift the restore limits configured on the clusters, which requires manage:storage across "+
				"the whole install. Keep the stored one, or send 0 for none.")
		}
	}
	// Plain http puts the set-password link, which is a credential, in mail that points at
	// an unencrypted page: asked for deliberately, as the virtio-win mirror asks.
	// An address already stored is not asked about again; one that was confirmed is recorded.
	insecure := upd.PublicURL != nil && strings.HasPrefix(*upd.PublicURL, "http://")
	if insecure && *upd.PublicURL != current.PublicURL && !p.Bool("allow_insecure_url") {
		return renderConfirmRequired(c, &confirmRequiredError{
			Code: "insecure_url_confirmation_required",
			Message: "This address uses plain http, so the set-password links in invite emails lead to a page " +
				"that is not encrypted. Re-submit with allow_insecure_url=true to confirm.",
			AcknowledgeField: "allow_insecure_url",
		})
	}

	if insecure && *upd.PublicURL != current.PublicURL {
		changed["allow_insecure_url"] = true
	}

	if len(changed) > 0 {
		tx, err := h.pool.BeginTx(c.Context(), pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return InternalError(err, "Failed to save the portal settings")
		}
		defer func() { _ = tx.Rollback(c.Context()) }()
		for _, f := range portalChannelFields {
			id := f.chosen(upd)
			if id == nil || *id == uuid.Nil {
				continue
			}
			// FOR SHARE: a change of this channel (which locks it FOR UPDATE and re-runs
			// the portal guard) either finishes before we read it or waits for this commit.
			ch, cerr := h.queries.WithTx(tx).GetNotificationChannelForShare(c.Context(), *id)
			switch {
			case errors.Is(cerr, pgx.ErrNoRows) || (cerr == nil && !f.fits(ch)):
				return portalFieldErrors(c, map[string]string{f.param: f.mustBe})
			case cerr != nil:
				return InternalError(cerr, "Failed to read the "+f.name)
			}
			// The page chose the channel as it showed it: another edit since then (its host, its sender)
			// may point messages somewhere the staff did not see.
			if seen, ok := p.OptString(f.seen); ok && seen != "" {
				if at, perr := time.Parse(time.RFC3339Nano, seen); perr != nil || !at.Equal(ch.UpdatedAt) {
					return c.Status(fiber.StatusConflict).JSON(fiber.Map{
						"error": "channel_changed", "message": "The " + f.name + " changed since you chose it. Reload and choose it again.",
					})
				}
			}
		}
		if err := portal.SaveSettings(c.Context(), h.queries.WithTx(tx), upd); err != nil {
			return InternalError(err, "Failed to save the portal settings")
		}
		if err := tx.Commit(c.Context()); err != nil {
			return InternalError(err, "Failed to save the portal settings")
		}
		details, _ := json.Marshal(map[string]any{"changed": changed})
		AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, settingResourceType, "portal", "portal_settings_update", details)
	}

	resp, err := h.settingsResponse(c)
	if err != nil {
		return err
	}
	return c.JSON(resp)
}

// portalTestMailFailed is the only thing a failed test send tells the caller: the
// mail server's own answer can name hosts and accounts.
const portalTestMailFailed = "The test email could not be sent. Check the mail channel."

// TestMail handles POST /api/v1/portal-admin/settings/test-mail: a fixed message to
// the caller's own address through the chosen channel.
func (h *PortalAdminHandler) TestMail(c fiber.Ctx, _ *apischema.Params) error {
	callerID, _ := c.Locals("user_id").(uuid.UUID)
	s, err := portal.LoadSettings(c.Context(), h.queries)
	if err != nil {
		return InternalError(err, "Failed to read the portal settings")
	}
	ready, err := portal.CheckReady(c.Context(), h.queries, s)
	if err != nil {
		return InternalError(err, "Failed to read the portal settings")
	}
	if !ready.Mail || h.mailer == nil {
		return portalInvitesNotSetUp(c)
	}
	user, err := h.queries.GetUserByID(c.Context(), callerID)
	if err != nil {
		return InternalError(err, "Failed to read your account")
	}
	msg, err := portal.RenderTest(portal.ProviderName(c.Context(), h.queries))
	if err == nil {
		err = h.mailer.Send(c.Context(), user.Email, msg)
	}
	if err != nil {
		slog.Warn("portal test email failed", "user_id", callerID, "error", err)
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": "send_failed", "message": portalTestMailFailed})
	}
	details, _ := json.Marshal(map[string]any{})
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, settingResourceType, "portal", "portal_test_mail", details)
	return c.JSON(fiber.Map{"sent": true, "sent_to": user.Email})
}

// TestNotice handles POST /api/v1/portal-admin/settings/test-notice: a fixed notice through the
// staff channel, drawn as the ones a machine that needs staff sends (internal/portalnotice).
func (h *PortalAdminHandler) TestNotice(c fiber.Ctx, _ *apischema.Params) error {
	id, err := portal.StaffChannel(c.Context(), h.queries)
	if err != nil {
		return InternalError(err, "Failed to read the portal settings")
	}
	ch, err := h.queries.GetNotificationChannel(c.Context(), id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return InternalError(err, "Failed to read the staff channel")
	}
	if err != nil || !ch.Enabled {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": "staff_channel_not_set_up", "message": "No enabled channel is chosen under Tell staff through, so nobody is told.",
		})
	}
	failure, err := sendTestNotification(c.Context(), h.registry, h.encryptionKey, ch, notifications.AlertPayload{
		RuleName:     "Portal: test notice",
		Severity:     "warning",
		State:        "fired",
		Metric:       "portal_test",
		ResourceName: "Nexara",
		Message:      "This is a test. Nexara tells you here when a customer's machine needs you.",
		FiredAt:      time.Now().UTC().Format(time.RFC3339Nano),
		DedupKey:     "nexara-portal-test",
	})
	if err != nil {
		return err
	}
	if failure != "" {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": "send_failed", "message": "The test notice was not delivered: " + failure})
	}
	details, _ := json.Marshal(map[string]any{"channel": ch.Name})
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{}, settingResourceType, "portal", "portal_test_notice", details)
	return c.JSON(fiber.Map{"sent": true, "sent_to": ch.Name})
}

// portalInvitesNotSetUp is the 409 for a mail the install cannot send yet.
func portalInvitesNotSetUp(c fiber.Ctx) error {
	return c.Status(fiber.StatusConflict).JSON(fiber.Map{
		"error": "invites_not_set_up", "message": "Set the portal address and an email channel first.",
	})
}

// requirePortalForMailChannel adds a second check to changing or deleting a notification
// channel the portal uses: the one it sends invites through, or the one staff are told through
// (whoever may edit it could silence those notices). For invites the portal reads that channel's host and
// credentials at send time, so whoever may edit it could route every invite link to a server
// of their own. It then needs manage:portal as well, which the caller asked before its
// transaction (portalPerm: a cache miss must not take a second connection under the row lock).
// A setting that cannot be read fails closed.
func requirePortalForMailChannel(c fiber.Ctx, q portal.SettingsQuerier, channelID uuid.UUID, portalPerm error) error {
	s, err := portal.LoadSettings(c.Context(), q)
	if err != nil {
		return InternalError(err, "Failed to read the portal settings")
	}
	if s.MailChannelID != channelID && s.StaffChannelID != channelID {
		return nil
	}
	return portalPerm
}
