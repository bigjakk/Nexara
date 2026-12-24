package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The portal's global settings rows.
const (
	KeyEnabled     = "portal.enabled"
	KeyDefaults    = "portal.defaults"
	KeyPublicURL   = "portal.public_url"
	KeyMailChannel = "portal.mail_channel_id"
	// KeyStaffChannel is the channel staff are told through when a customer's machine needs them.
	KeyStaffChannel = "portal.staff_channel_id"
)

// SettingsQuerier is the one query the readers use.
type SettingsQuerier interface {
	GetSetting(ctx context.Context, arg db.GetSettingParams) (db.Setting, error)
}

// The ranges of the defaults, as LoadDefaults and the settings route accept them.
const (
	MaxSnapshotLimit = 100
	// MaxPeopleLimit is the ceiling of a machine's people limit (people besides its owner).
	MaxPeopleLimit = 20
	MaxMinFreePct  = 99
	MinInviteDays  = 1
	MaxInviteDays  = 30
	// MaxRestoreLimit is the ceiling of a machine's restores a day; MaxRestoreConcurrency of the portal
	// restores open on one cluster at once (1 at least).
	MaxRestoreLimit       = 10
	MinRestoreConcurrency = 1
	MaxRestoreConcurrency = 10
	// MaxRestoreBWLimit is what a restore's bandwidth limit may be in KiB/s: any whole number from 0.
	MaxRestoreBWLimit = math.MaxInt32
	// MaxBackupLimit is the ceiling of a machine's customer-made backups kept; the open backups per
	// cluster at once are 1 to MaxBackupConcurrency.
	MaxBackupLimit       = 20
	MinBackupConcurrency = 1
	MaxBackupConcurrency = 10
)

// Defaults are copied onto a machine at handover.
type Defaults struct {
	SnapshotLimit   int
	PeopleLimit     int
	MemorySnapshots bool
	MinFreePct      int
	InviteDays      int
	// RestoreLimit is a machine's restores a day (0 turns them off for it), RestoreConcurrency the
	// portal restores open on one cluster at once, RestoreBWLimit the bandwidth limit sent with each
	// restore in KiB/s (0: none sent, Proxmox's own limit).
	RestoreLimit       int
	RestoreConcurrency int
	RestoreBWLimit     int
	// BackupLimit is a machine's customer-made backups kept (0 turns them off for it), BackupConcurrency
	// the portal backups open on one cluster at once.
	BackupLimit       int
	BackupConcurrency int
	// DeniedPermissions is what a new handover starts with turned off for its customer.
	DeniedPermissions []Permission
}

// global reads one shared-scope row. Each caller builds the params itself so
// that the key is a constant at the query call, which is how
// TestGuard_GlobalSettingKeysClassified sees it.
func global(ctx context.Context, q SettingsQuerier, p db.GetSettingParams) (value json.RawMessage, found bool, err error) {
	// Whatever the caller built, this reads the shared row, never a user's.
	p.Scope, p.ScopeID = "global", pgtype.UUID{}
	s, err := q.GetSetting(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read setting %s: %w", p.Key, err)
	}
	return s.Value, true, nil
}

// Enabled reports whether the portal is on. Unset, or a value that is not a
// JSON boolean, is off; a query error is returned so callers fail closed.
func Enabled(ctx context.Context, q SettingsQuerier) (bool, error) {
	raw, ok, err := global(ctx, q, db.GetSettingParams{Key: KeyEnabled, Scope: "global", ScopeID: pgtype.UUID{}})
	if err != nil || !ok {
		return false, err
	}
	var on bool
	if json.Unmarshal(raw, &on) != nil {
		return false, nil
	}
	return on, nil
}

// LoadDefaults returns the handover defaults: the built-in ones, with each
// field the stored value has and that is in range laid over them.
func LoadDefaults(ctx context.Context, q SettingsQuerier) (Defaults, error) {
	d := Defaults{SnapshotLimit: 3, PeopleLimit: 5, MemorySnapshots: false, MinFreePct: 15, InviteDays: 7,
		RestoreLimit: 3, RestoreConcurrency: 2, BackupLimit: 3, BackupConcurrency: 2}
	raw, ok, err := global(ctx, q, db.GetSettingParams{Key: KeyDefaults, Scope: "global", ScopeID: pgtype.UUID{}})
	if err != nil || !ok {
		return d, err
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return d, nil
	}
	// A pointer decodes JSON null, a wrong type and a missing key alike to
	// "absent", so each field falls back on its own.
	setInt := func(key string, dst *int, lo, hi int) {
		var v *int
		if json.Unmarshal(m[key], &v) == nil && v != nil && *v >= lo && *v <= hi {
			*dst = *v
		}
	}
	setInt("snapshot_limit", &d.SnapshotLimit, 0, MaxSnapshotLimit)
	setInt("people_limit", &d.PeopleLimit, 0, MaxPeopleLimit)
	setInt("min_free_pct", &d.MinFreePct, 0, MaxMinFreePct)
	setInt("invite_days", &d.InviteDays, MinInviteDays, MaxInviteDays)
	setInt("restore_limit", &d.RestoreLimit, 0, MaxRestoreLimit)
	setInt("restore_concurrency", &d.RestoreConcurrency, MinRestoreConcurrency, MaxRestoreConcurrency)
	setInt("restore_bwlimit", &d.RestoreBWLimit, 0, MaxRestoreBWLimit)
	setInt("backup_limit", &d.BackupLimit, 0, MaxBackupLimit)
	setInt("backup_concurrency", &d.BackupConcurrency, MinBackupConcurrency, MaxBackupConcurrency)
	var mem *bool
	if json.Unmarshal(m["memory_snapshots"], &mem) == nil && mem != nil {
		d.MemorySnapshots = *mem
	}
	var denied []Permission
	if json.Unmarshal(m["denied_permissions"], &denied) == nil {
		if off, derr := NormalizeDenied(denied); derr == nil {
			d.DeniedPermissions = off
		}
	}
	return d, nil
}

// Settings is the install-wide portal configuration as the admin page shows it.
type Settings struct {
	Enabled       bool
	PublicURL     string    // "" until set; stored without a trailing slash
	MailChannelID uuid.UUID // uuid.Nil: none chosen
	// StaffChannelID is any channel, told of machines that need staff (uuid.Nil: nobody is told).
	StaffChannelID uuid.UUID
	Defaults       Defaults
}

// ConfigQuerier reads the settings and the channel the portal mails through.
type ConfigQuerier interface {
	SettingsQuerier
	GetNotificationChannel(ctx context.Context, id uuid.UUID) (db.NotificationChannel, error)
}

// LoadSettings reads the five rows. A row that is unset, or holds a value of
// the wrong shape, reads as its default; a query error is returned.
func LoadSettings(ctx context.Context, q SettingsQuerier) (Settings, error) {
	var s Settings
	var err error
	if s.Enabled, err = Enabled(ctx, q); err != nil {
		return Settings{}, err
	}
	if s.Defaults, err = LoadDefaults(ctx, q); err != nil {
		return Settings{}, err
	}
	raw, ok, err := global(ctx, q, db.GetSettingParams{Key: KeyPublicURL, Scope: "global", ScopeID: pgtype.UUID{}})
	if err != nil {
		return Settings{}, err
	}
	if ok {
		var u string
		if json.Unmarshal(raw, &u) == nil {
			if n, nerr := NormalizePublicURL(u); nerr == nil {
				s.PublicURL = n
			}
		}
	}
	raw, ok, err = global(ctx, q, db.GetSettingParams{Key: KeyMailChannel, Scope: "global", ScopeID: pgtype.UUID{}})
	if err != nil {
		return Settings{}, err
	}
	if ok {
		s.MailChannelID = channelID(raw)
	}
	if s.StaffChannelID, err = StaffChannel(ctx, q); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// channelID reads a stored channel id; anything else is none.
func channelID(raw json.RawMessage) uuid.UUID {
	var v string
	if json.Unmarshal(raw, &v) == nil {
		if id, err := uuid.Parse(v); err == nil {
			return id
		}
	}
	return uuid.Nil
}

// StaffChannel is the channel staff are told through, uuid.Nil when none is chosen.
func StaffChannel(ctx context.Context, q SettingsQuerier) (uuid.UUID, error) {
	raw, ok, err := global(ctx, q, db.GetSettingParams{Key: KeyStaffChannel, Scope: "global", ScopeID: pgtype.UUID{}})
	if err != nil || !ok {
		return uuid.Nil, err
	}
	return channelID(raw), nil
}

// Ready says whether invites can go out: the address a link points at is set,
// and the chosen channel is an enabled email channel.
type Ready struct {
	PublicURL bool
	Mail      bool
}

// Invites reports whether both halves are in place.
func (r Ready) Invites() bool { return r.PublicURL && r.Mail }

// CheckReady computes Ready for s. The channel is read now, not trusted from
// the setting: the setting has no foreign key (it can name a deleted or
// disabled channel). A lookup that cannot answer is an error.
func CheckReady(ctx context.Context, q ConfigQuerier, s Settings) (Ready, error) {
	r := Ready{PublicURL: s.PublicURL != ""}
	if s.MailChannelID == uuid.Nil {
		return r, nil
	}
	ch, err := q.GetNotificationChannel(ctx, s.MailChannelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return Ready{}, fmt.Errorf("read mail channel: %w", err)
	}
	r.Mail = ch.Enabled && ch.ChannelType == "email"
	return r, nil
}

// NormalizePublicURL checks the address portal links point at and returns it
// without a trailing slash: http or https, a host, an optional port and path,
// and no credentials, query or fragment. "" is valid and means unset.
func NormalizePublicURL(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if len(raw) > 2048 {
		return "", errors.New("is too long")
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || r == '\\' || r == '#' || r == '?' {
			return "", errors.New("must be an http or https address with no spaces, query or fragment")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return "", errors.New("must be an http or https address with a host, and no credentials, query or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// SettingsWriter is the query the portal's settings are written with.
type SettingsWriter interface {
	UpsertSetting(ctx context.Context, arg db.UpsertSettingParams) (db.Setting, error)
}

// SettingsUpdate is a subset of the writable settings; nil leaves a field
// alone. MailChannelID and StaffChannelID point at uuid.Nil to clear the channel.
type SettingsUpdate struct {
	Enabled        *bool
	PublicURL      *string // already normalized
	MailChannelID  *uuid.UUID
	StaffChannelID *uuid.UUID
	Defaults       *Defaults // the complete merged set
}

// SaveSettings writes the update. These five keys are written only here (the
// generic settings routes refuse them), and the caller has validated every
// field; run it in one transaction so a partial write cannot be seen.
func SaveSettings(ctx context.Context, w SettingsWriter, u SettingsUpdate) error {
	put := func(p db.UpsertSettingParams, v any) error {
		raw, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("encode %s: %w", p.Key, err)
		}
		p.Value = raw
		if _, err := w.UpsertSetting(ctx, p); err != nil {
			return fmt.Errorf("save %s: %w", p.Key, err)
		}
		return nil
	}
	if u.Enabled != nil {
		if err := put(db.UpsertSettingParams{Key: KeyEnabled, Scope: "global", ScopeID: pgtype.UUID{}}, *u.Enabled); err != nil {
			return err
		}
	}
	if u.PublicURL != nil {
		if err := put(db.UpsertSettingParams{Key: KeyPublicURL, Scope: "global", ScopeID: pgtype.UUID{}}, *u.PublicURL); err != nil {
			return err
		}
	}
	if u.MailChannelID != nil {
		var v any // JSON null clears
		if *u.MailChannelID != uuid.Nil {
			v = u.MailChannelID.String()
		}
		if err := put(db.UpsertSettingParams{Key: KeyMailChannel, Scope: "global", ScopeID: pgtype.UUID{}}, v); err != nil {
			return err
		}
	}
	if u.StaffChannelID != nil {
		var v any // JSON null clears
		if *u.StaffChannelID != uuid.Nil {
			v = u.StaffChannelID.String()
		}
		if err := put(db.UpsertSettingParams{Key: KeyStaffChannel, Scope: "global", ScopeID: pgtype.UUID{}}, v); err != nil {
			return err
		}
	}
	if u.Defaults != nil {
		d := map[string]any{
			"snapshot_limit":      u.Defaults.SnapshotLimit,
			"people_limit":        u.Defaults.PeopleLimit,
			"memory_snapshots":    u.Defaults.MemorySnapshots,
			"min_free_pct":        u.Defaults.MinFreePct,
			"invite_days":         u.Defaults.InviteDays,
			"restore_limit":       u.Defaults.RestoreLimit,
			"restore_concurrency": u.Defaults.RestoreConcurrency,
			"restore_bwlimit":     u.Defaults.RestoreBWLimit,
			"backup_limit":        u.Defaults.BackupLimit,
			"backup_concurrency":  u.Defaults.BackupConcurrency,
			"denied_permissions":  u.Defaults.DeniedPermissions,
		}
		if err := put(db.UpsertSettingParams{Key: KeyDefaults, Scope: "global", ScopeID: pgtype.UUID{}}, d); err != nil {
			return err
		}
	}
	return nil
}
