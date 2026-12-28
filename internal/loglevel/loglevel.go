// Package loglevel is how much Nexara logs: what LOG_LEVEL says, and everything while verbose
// logging is on (Admin > Logs). That is a setting with an end, which every replica reads once a
// minute, so it takes no restart, and nobody has to remember to turn it off.
package loglevel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// SettingKey is the setting that says until when verbose logging is on. None is stored while it
// is off, though one whose time has passed can still be there.
const SettingKey = "logging.verbose_until"

// refreshEvery is how soon a change made through another replica is followed here.
const refreshEvery = time.Minute

// storeTimeout bounds each use of the database, as the next one waits for it.
const storeTimeout = 10 * time.Second

// Store is the part of *db.Queries that keeps the setting.
type Store interface {
	GetSetting(context.Context, db.GetSettingParams) (db.Setting, error)
	UpsertSetting(context.Context, db.UpsertSettingParams) (db.Setting, error)
	DeleteSetting(context.Context, db.DeleteSettingParams) error
}

// Level is a slog.Leveler, so every logger made with it follows a change at once.
type Level struct {
	base  slog.Level
	until atomic.Int64 // Unix nanoseconds; 0 while verbose logging is off
	// changing keeps a slower, older read of the setting from replacing a newer one's result.
	changing sync.Mutex
}

// New is a Level that logs from base up while verbose logging is off.
func New(base slog.Level) *Level { return &Level{base: base} }

// Level is the lowest level logged now.
func (l *Level) Level() slog.Level {
	if !l.VerboseUntil().IsZero() {
		return slog.LevelDebug
	}
	return l.base
}

// Base is the level LOG_LEVEL asks for.
func (l *Level) Base() slog.Level { return l.base }

// VerboseUntil is when verbose logging ends, zero while it is off.
func (l *Level) VerboseUntil() time.Time {
	until := l.until.Load()
	if until == 0 || time.Now().UnixNano() >= until {
		return time.Time{}
	}
	return time.Unix(0, until).UTC()
}

// TurnOn turns verbose logging on for d from now, here at once and in the other replicas within
// a minute, and returns when it ends.
func (l *Level) TurnOn(ctx context.Context, store Store, d time.Duration) (time.Time, error) {
	l.changing.Lock()
	defer l.changing.Unlock()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	until := time.Now().Add(d).UTC().Truncate(time.Second)
	value, _ := json.Marshal(until) // a time in this era: cannot fail
	if _, err := store.UpsertSetting(ctx, db.UpsertSettingParams{Key: SettingKey, Value: value, Scope: "global"}); err != nil {
		return time.Time{}, fmt.Errorf("store until when verbose logging is on: %w", err)
	}
	l.set(until)
	return until, nil
}

// TurnOff ends verbose logging, here at once and in the other replicas within a minute.
func (l *Level) TurnOff(ctx context.Context, store Store) error {
	l.changing.Lock()
	defer l.changing.Unlock()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := store.DeleteSetting(ctx, db.DeleteSettingParams{Key: SettingKey, Scope: "global"}); err != nil {
		return fmt.Errorf("remove until when verbose logging is on: %w", err)
	}
	l.set(time.Time{})
	return nil
}

// Load follows what is stored. On an error the level stays as it is.
func (l *Level) Load(ctx context.Context, store Store) error {
	l.changing.Lock()
	defer l.changing.Unlock()
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	var until time.Time
	row, err := store.GetSetting(ctx, db.GetSettingParams{Key: SettingKey, Scope: "global"})
	if err == nil {
		err = json.Unmarshal(row.Value, &until)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read until when verbose logging is on: %w", err)
	}
	l.set(until)
	return nil
}

// set makes until the end of verbose logging; one that has passed turns it off. The log says
// so, for whoever reads why it got longer.
func (l *Level) set(until time.Time) {
	var next int64
	if until.After(time.Now()) {
		next = until.UnixNano()
	}
	switch was := l.until.Swap(next); {
	case was == next:
	case next == 0:
		slog.Info("verbose logging is off")
	default:
		slog.Info("verbose logging is on", "until", until)
	}
}

// Follow loads what is stored, then again every minute until ctx ends.
func (l *Level) Follow(ctx context.Context, store Store, logger *slog.Logger) {
	load := func() {
		if err := l.Load(ctx, store); err != nil && ctx.Err() == nil {
			logger.Warn("whether verbose logging is on could not be read; it stays as it is", "error", err)
		}
	}
	load()
	go func() {
		ticker := time.NewTicker(refreshEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				load()
			}
		}
	}()
}
