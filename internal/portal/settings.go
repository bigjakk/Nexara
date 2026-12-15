package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
)

// SettingsQuerier is the one query the readers use.
type SettingsQuerier interface {
	GetSetting(ctx context.Context, arg db.GetSettingParams) (db.Setting, error)
}

// Defaults are copied onto a machine at handover.
type Defaults struct {
	SnapshotLimit   int
	MemorySnapshots bool
	MinFreePct      int
	InviteDays      int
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
	d := Defaults{SnapshotLimit: 3, MemorySnapshots: false, MinFreePct: 15, InviteDays: 7}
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
	setInt("snapshot_limit", &d.SnapshotLimit, 0, 100)
	setInt("min_free_pct", &d.MinFreePct, 0, 99)
	setInt("invite_days", &d.InviteDays, 1, 30)
	var mem *bool
	if json.Unmarshal(m["memory_snapshots"], &mem) == nil && mem != nil {
		d.MemorySnapshots = *mem
	}
	return d, nil
}
