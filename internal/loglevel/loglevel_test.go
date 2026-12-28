package loglevel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// memory is a Store: the stored value, and what a read fails with.
type memory struct {
	value json.RawMessage
	err   error
}

func (m *memory) GetSetting(context.Context, db.GetSettingParams) (db.Setting, error) {
	if m.err == nil && m.value == nil {
		return db.Setting{}, pgx.ErrNoRows
	}
	return db.Setting{Value: m.value}, m.err
}

func (m *memory) UpsertSetting(_ context.Context, arg db.UpsertSettingParams) (db.Setting, error) {
	m.value = arg.Value
	return db.Setting{}, m.err
}

func (m *memory) DeleteSetting(context.Context, db.DeleteSettingParams) error {
	m.value = nil
	return m.err
}

// A logger made before the change follows it, as every engine's is: made once, with With.
func TestLoggersFollowTheLevel(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	level, store := New(slog.LevelWarn), &memory{}
	logger := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: level})).With("component", "x")
	logger.Debug("before")
	if _, err := level.TurnOn(t.Context(), store, time.Hour); err != nil {
		t.Fatal(err)
	}
	logger.Debug("while")
	if err := level.TurnOff(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	logger.Debug("after")
	if got := out.String(); strings.Contains(got, "before") || !strings.Contains(got, "while") || strings.Contains(got, "after") {
		t.Errorf("logged %q, want the line written while it was on", got)
	}
}

// What another replica stored is followed, and it ends by itself when its time has come, read
// again or not. A read that fails changes nothing.
func TestLoadFollowsWhatIsStored(t *testing.T) {
	t.Parallel()
	at := func(d time.Duration) json.RawMessage {
		raw, _ := json.Marshal(time.Now().Add(d))
		return raw
	}
	for name, tt := range map[string]struct {
		store   memory
		wasOn   bool
		want    slog.Level
		wantErr bool
	}{
		"nothing stored":        {memory{}, true, slog.LevelInfo, false},
		"on for another hour":   {memory{value: at(time.Hour)}, false, slog.LevelDebug, false},
		"its time has passed":   {memory{value: at(-time.Second)}, true, slog.LevelInfo, false},
		"unreadable while on":   {memory{err: errors.New("no database")}, true, slog.LevelDebug, true},
		"not a time, while off": {memory{value: json.RawMessage(`"soon"`)}, false, slog.LevelInfo, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			level := New(slog.LevelInfo)
			if tt.wasOn {
				level.set(time.Now().Add(time.Hour))
			}
			if err := level.Load(t.Context(), &tt.store); (err != nil) != tt.wantErr {
				t.Errorf("Load = %v, want an error: %v", err, tt.wantErr)
			}
			if got := level.Level(); got != tt.want {
				t.Errorf("level %v, want %v", got, tt.want)
			}
		})
	}

	level := New(slog.LevelInfo)
	level.until.Store(time.Now().Add(-time.Nanosecond).UnixNano())
	if level.Level() != slog.LevelInfo || !level.VerboseUntil().IsZero() {
		t.Error("verbose logging did not end when its time came")
	}
}

// Follow reads what is stored at once, so a restart does not end verbose logging, and again
// every minute, which is how the other replicas learn of a change.
func TestFollowReadsAtOnceAndEveryMinute(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stored, _ := json.Marshal(time.Now().Add(time.Hour))
		level := New(slog.LevelInfo)
		level.Follow(t.Context(), &memory{value: stored}, slog.New(slog.DiscardHandler))
		if level.Level() != slog.LevelDebug {
			t.Error("not on after the first read")
		}
		level.until.Store(0)
		time.Sleep(refreshEvery + time.Second)
		if level.Level() != slog.LevelDebug {
			t.Error("not read again after a minute")
		}
	})
}
