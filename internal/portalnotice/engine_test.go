package portalnotice

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/notifications"
)

var t0 = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// fake is one machine, its chosen channel and the sender, with the queries' own predicates:
// marking compares the flag and stores its time. It lists its one machine always; the engine filters.
type fake struct {
	channel uuid.UUID
	m       db.ListPortalNoticesDueRow
	now     time.Time
	refuse  bool
	fails   int                // sends still to fail
	refusal error              // what a refused send answers; nil is a plain failure
	took    int                // sends the channel took
	off     bool               // the channel is disabled
	edited  time.Time          // the channel's updated_at
	lose    context.CancelFunc // ends the pass's context while the notice is being sent
	closed  []string
	sent    []notifications.AlertPayload
	audits  []db.InsertAuditLogParams
}

func (f *fake) GetSetting(context.Context, db.GetSettingParams) (db.Setting, error) {
	if f.channel == uuid.Nil {
		return db.Setting{}, pgx.ErrNoRows
	}
	return db.Setting{Value: []byte(`"` + f.channel.String() + `"`)}, nil
}

func (f *fake) GetNotificationChannel(context.Context, uuid.UUID) (db.NotificationChannel, error) {
	return db.NotificationChannel{Enabled: !f.off, UpdatedAt: f.edited}, nil
}

func (f *fake) ListPortalNoticesDue(context.Context) ([]db.ListPortalNoticesDueRow, error) {
	return []db.ListPortalNoticesDueRow{f.m}, nil
}

func (f *fake) MarkPortalRestoreNotified(ctx context.Context, a db.MarkPortalRestoreNotifiedParams) (int64, error) {
	if ctx.Err() != nil || !a.FlagAt.Equal(f.m.RestoreAttentionAt.Time) {
		return 0, ctx.Err()
	}
	f.m.RestoreAttentionNotifiedAt = f.m.RestoreAttentionAt
	return 1, nil
}

func (f *fake) MarkPortalReviewNotified(ctx context.Context, a db.MarkPortalReviewNotifiedParams) (int64, error) {
	if ctx.Err() != nil || !a.FlagAt.Equal(f.m.ReviewNeededAt.Time) {
		return 0, ctx.Err()
	}
	f.m.ReviewNotifiedAt = f.m.ReviewNeededAt
	return 1, nil
}

func (f *fake) ResolveNotificationDLQByDedupKey(_ context.Context, key string) (int64, error) {
	f.closed = append(f.closed, key)
	return 0, nil
}

func (f *fake) InsertAuditLog(_ context.Context, p db.InsertAuditLogParams) error {
	f.audits = append(f.audits, p)
	return nil
}

func (f *fake) DeliverNotice(_ context.Context, _, _ uuid.UUID, p notifications.AlertPayload) error {
	f.sent = append(f.sent, p)
	if f.lose != nil {
		f.lose()
	}
	if f.refuse || f.fails > 0 {
		f.fails--
		if f.refusal != nil {
			return f.refusal
		}
		return errors.New("refused")
	}
	f.took++
	return nil
}

func TestRun(t *testing.T) {
	t.Parallel()
	flag := func(d time.Duration) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t0.Add(d), Valid: true} }
	// Each step changes the world and runs a pass; sent counts the notices of that pass.
	type step struct {
		after time.Duration
		edit  func(f *fake)
		sent  int
	}
	for _, tc := range []struct {
		name  string
		edit  func(f *fake)
		steps []step
		first string // the metric of the first notice sent, where the order matters
	}{
		{"told once, and again for a newer flag", nil, []step{
			{0, nil, 1}, {time.Minute, nil, 0},
			{time.Minute, func(f *fake) { f.m.RestoreAttentionAt = flag(90 * time.Second) }, 1},
		}, ""},
		{"no channel: nothing sent or written", func(f *fake) { f.channel = uuid.Nil }, []step{
			{0, nil, 0}, {time.Minute, func(f *fake) { f.channel = uuid.New() }, 1},
		}, ""},
		{"a failed send waits 10 minutes, then an hour; another channel, an edit and a newer flag try at once", func(f *fake) { f.refuse = true }, []step{
			{0, nil, 1}, {9 * time.Minute, nil, 0}, {time.Minute, nil, 1},
			{59 * time.Minute, nil, 0}, {time.Minute, nil, 1}, {59 * time.Minute, nil, 0}, {time.Minute, nil, 1},
			{time.Minute, func(f *fake) { f.channel = uuid.New() }, 1},
			{time.Minute, func(f *fake) { f.edited = t0 }, 1},
			{time.Minute, func(f *fake) { f.m.RestoreAttentionAt = flag(time.Hour) }, 1},
		}, ""},
		{"a rate-limit refusal waits 10 minutes each time", func(f *fake) { f.refuse, f.refusal = true, notifications.ErrRateLimited }, []step{
			{0, nil, 1}, {10 * time.Minute, nil, 1}, {9 * time.Minute, nil, 0}, {time.Minute, nil, 1},
		}, ""},
		{"a notice that goes out drops the channel's waits", func(f *fake) { f.fails, f.m.ReviewNeededAt = 1, flag(-2*time.Minute) }, []step{
			{0, nil, 1}, {time.Minute, nil, 1}, {time.Minute, nil, 1},
		}, ""},
		{"a disabled channel is not tried, and no wait builds up", func(f *fake) { f.off = true }, []step{
			{0, nil, 0}, {time.Minute, func(f *fake) { f.off = false }, 1},
		}, ""},
		{"one attempt a pass, oldest flag first", func(f *fake) { f.m.ReviewNeededAt = flag(-2 * time.Minute) }, []step{
			{0, nil, 1}, {time.Minute, nil, 1}, {time.Minute, nil, 0},
		}, notifications.MetricPortalMachineReview},
		{"staff's restore of a lost container is no review of its own until it is resolved", func(f *fake) {
			f.m.GuestType, f.m.RestoreOutcome, f.m.ReviewNeededAt = "lxc", "failed_unknown", flag(0)
		}, []step{
			{0, nil, 1}, {time.Minute, nil, 0}, {time.Minute, func(f *fake) { f.m.RestoreAttentionAt = pgtype.Timestamptz{} }, 1},
		}, notifications.MetricPortalRestoreAttention},
		{"a VM's restore with an unknown end and its review are told of", func(f *fake) { f.m.RestoreOutcome, f.m.ReviewNeededAt = "failed_unknown", flag(0) }, []step{
			{0, nil, 1}, {time.Minute, nil, 1}, {time.Minute, nil, 0},
		}, ""},
		{"a held notice blocks no other", func(f *fake) { f.refuse, f.m.ReviewNeededAt = true, flag(-2*time.Minute) }, []step{
			{0, nil, 1}, {time.Minute, nil, 1}, {time.Minute, nil, 0},
		}, ""},
		{"recorded though leadership was lost while it was sent", func(f *fake) { f.lose = func() {} }, []step{
			{0, nil, 1}, {time.Minute, nil, 0},
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &fake{channel: uuid.New(), now: t0, m: db.ListPortalNoticesDueRow{ID: uuid.New(), ClusterID: uuid.New(), ClusterName: "cluster01",
				Vmid: 101, GuestType: "qemu", GuestName: "linux01", GuestRowType: pgtype.Text{String: "qemu", Valid: true},
				RestoreAttentionAt: flag(-time.Minute), RestoreOutcome: "failed_empty"}}
			if tc.edit != nil {
				tc.edit(f)
			}
			e := New(f, f, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
			e.now = func() time.Time { return f.now }
			for i, s := range tc.steps {
				f.now = f.now.Add(s.after)
				if s.edit != nil {
					s.edit(f)
				}
				before, audited, took := len(f.sent), len(f.audits), f.took
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if f.lose != nil {
					f.lose = cancel
				}
				e.Run(ctx)
				wantAudited := f.took - took
				if got := len(f.sent) - before; got != s.sent || len(f.audits)-audited != wantAudited {
					t.Fatalf("step %d: %d sent, %d audited; want %d, %d", i, got, len(f.audits)-audited, s.sent, wantAudited)
				}
				if i == 0 && tc.first != "" && f.sent[0].Metric != tc.first {
					t.Fatalf("sent %s first, want the oldest flag's %s", f.sent[0].Metric, tc.first)
				}
			}
		})
	}
}

// A review names the machine as handed over, not whatever sits on the VMID now.
func TestPayload(t *testing.T) {
	t.Parallel()
	m := db.ListPortalNoticesDueRow{ID: uuid.New(), ClusterName: "cluster01", Vmid: 101, GuestType: "lxc", DisplayName: "linux01",
		GuestName: "linux02", GuestRowType: pgtype.Text{String: "lxc", Valid: true}}
	for _, tc := range []struct {
		kind       kind
		name, want string
	}{
		{kindRestore, "linux02", "Resolve"},
		{kindReview, "linux01", "Confirm it's the same machine"},
	} {
		p := payload(m, tc.kind, t0, t0)
		if p.ResourceName != tc.name || p.GuestKind != "container" || p.Severity != "warning" ||
			!strings.Contains(p.Message, "Machine "+tc.name+" (VMID 101) on cluster01.") || !strings.Contains(p.Message, tc.want) {
			t.Errorf("%s: %+v", tc.kind, p)
		}
	}
	// Not there, as one that is known to be gone: it has no page to open.
	m.RestoreOutcome, m.RestoreAttentionAt, m.GuestRowType, m.TenureStartedAt = "failed_unknown", pgtype.Timestamptz{Time: t0, Valid: true}, pgtype.Text{}, t0
	if p := payload(m, kindRestore, t0, t0); !strings.Contains(p.Message, "backups to VMID 101 with Unique off. Use one taken after "+t0.UTC().Format("2006-01-02 15:04")+" UTC:") {
		t.Errorf("a lost container: %s", p.Message)
	}
}

// An unusable channel is said once, not every pass, and again if it breaks again.
func TestRunWarnsOnceOfAnUnusableChannel(t *testing.T) {
	t.Parallel()
	var log strings.Builder
	f := &fake{channel: uuid.New(), off: true, m: db.ListPortalNoticesDueRow{RestoreAttentionAt: pgtype.Timestamptz{Time: t0, Valid: true}}}
	e := New(f, f, nil, slog.New(slog.NewTextHandler(&log, nil)))
	for _, off := range []bool{true, true, false, true} {
		f.off, f.refuse = off, true
		e.Run(context.Background())
	}
	if n := strings.Count(log.String(), "level=WARN"); n != 2 {
		t.Errorf("warnings = %d, want 2: %s", n, log.String())
	}
}

// The words are the restore's past: a late notice may describe a state the machine has left.
func TestPayloadOutcomeWords(t *testing.T) {
	t.Parallel()
	for outcome, want := range map[string]string{
		"restored": "left the machine's settings different", "failed_unchanged": "left the machine needing a look",
		"failed_empty": "left the machine without disks", "failed_locked": "left the machine locked",
		"failed_unknown": "its result was unknown", "finalize_failed": "could not all be put back",
		"failed_gone": "removed the container.\nOn the Backup page, restore",
		"":            "A restore needed your attention.",
	} {
		p := payload(db.ListPortalNoticesDueRow{RestoreOutcome: outcome}, kindRestore, t0, t0)
		if !strings.Contains(p.Message, want) {
			t.Errorf("%q: %s", outcome, p.Message)
		}
	}
}
