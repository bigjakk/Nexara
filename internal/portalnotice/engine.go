// Package portalnotice tells staff that a customer's machine needs them: a restore that left it
// flagged, or an identity check that put it in review. One notice for each flag, through the
// channel chosen in the portal's settings.
package portalnotice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/notifications"
	"github.com/bigjakk/nexara/internal/portal"
)

// retryAfter is how long a notice the channel failed waits after its first and later failures, so
// a broken channel does not write a dead letter every pass. A rate-limit refusal waits the first.
var retryAfter = []time.Duration{10 * time.Minute, time.Hour}

// Queries is what the engine reads and writes; *db.Queries satisfies it.
type Queries interface {
	portal.ConfigQuerier
	audit.Inserter
	ListPortalNoticesDue(ctx context.Context) ([]db.ListPortalNoticesDueRow, error)
	notifications.PortalNoticeStore
}

// Sender is the alert engine's channel dispatch (notifications.Engine).
type Sender interface {
	DeliverNotice(ctx context.Context, channelID, clusterID uuid.UUID, payload notifications.AlertPayload) error
}

type kind string

const (
	kindRestore kind = "restore_attention"
	kindReview  kind = "review"
)

type key struct {
	machine uuid.UUID
	kind    kind
	channel uuid.UUID // another channel is tried at once,
	edited  int64     // and so is this one after an edit
}

type hold struct {
	flag     time.Time // a newer flag is another notice
	until    time.Time
	failures int
}

// Engine is the pass. Run it on the leader only.
type Engine struct {
	q      Queries
	sender Sender
	pub    audit.Publisher
	logger *slog.Logger
	now    func() time.Time

	mu   sync.Mutex
	wait map[key]hold // the notices that did not go out

	unusable uuid.UUID // the unusable channel already logged; only Run touches it
}

// New creates the engine. pub may be nil.
func New(q Queries, sender Sender, pub audit.Publisher, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{q: q, sender: sender, pub: pub, logger: logger, now: time.Now, wait: map[key]hold{}}
}

type notice struct {
	m    db.ListPortalNoticesDueRow
	kind kind
	flag time.Time
}

// Run makes at most one send attempt, for the oldest flag that is not waiting; the next pass reads
// the machines and the channel afresh. So one pass cannot spend the channel's rate limit, or send
// for a machine staff have since resolved. With no enabled channel chosen it does and writes nothing.
func (e *Engine) Run(ctx context.Context) {
	defer func() {
		if r := recover(); r != nil {
			e.logger.Error("portal notice engine panicked", "panic", r)
		}
	}()
	channel, err := portal.StaffChannel(ctx, e.q)
	if err != nil {
		e.logger.Error("portal notices: reading the staff channel failed", "error", err)
		return
	}
	if channel == uuid.Nil {
		return
	}
	rows, err := e.q.ListPortalNoticesDue(ctx)
	if err != nil {
		e.logger.Error("portal notices: listing the machines failed", "error", err)
		return
	}
	var due []notice
	for _, m := range rows {
		if untold(m.RestoreAttentionAt, m.RestoreAttentionNotifiedAt) {
			due = append(due, notice{m, kindRestore, m.RestoreAttentionAt.Time})
		}
		if untold(m.ReviewNeededAt, m.ReviewNotifiedAt) && !lost(m) {
			due = append(due, notice{m, kindReview, m.ReviewNeededAt.Time})
		}
	}
	slices.SortStableFunc(due, func(a, b notice) int { return a.flag.Compare(b.flag) })
	// A disabled channel takes nothing: trying it would only lengthen the waits.
	ch, err := e.q.GetNotificationChannel(ctx, channel)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !ch.Enabled) {
		if len(due) > 0 && e.unusable != channel {
			e.logger.Warn("portal notices: the staff channel is disabled or deleted, so nobody is told", "channel_id", channel)
			e.unusable = channel
		}
		return
	}
	if err != nil {
		e.logger.Error("portal notices: reading the staff channel failed", "error", err)
		return
	}
	e.unusable = uuid.Nil
	for _, n := range due {
		if id := (key{n.m.ID, n.kind, channel, ch.UpdatedAt.UnixNano()}); e.due(id, n.flag) {
			e.tell(ctx, id, n)
			return
		}
	}
}

func untold(flag, told pgtype.Timestamptz) bool {
	return flag.Valid && (!told.Valid || !flag.Time.Equal(told.Time))
}

// lost reports a container that a restore removed, or may have, and that staff have not resolved. The
// restore staff make then puts it in review: that is part of what the restore's notice asks for.
func lost(m db.ListPortalNoticesDueRow) bool {
	return m.GuestType == portal.GuestLXC && m.RestoreAttentionAt.Valid &&
		(m.RestoreOutcome == "failed_gone" || m.RestoreOutcome == "failed_unknown")
}

func (e *Engine) tell(ctx context.Context, id key, n notice) {
	p := payload(n.m, n.kind, n.flag, e.now())
	if err := e.sender.DeliverNotice(ctx, id.channel, n.m.ClusterID, p); err != nil {
		e.hold(id, n.flag, !errors.Is(err, notifications.ErrRateLimited))
		return
	}
	e.forgetChannel(id.channel) // it works again, so nothing waits for it
	// The notice is out: it is recorded even if leadership has just been lost, or it goes twice.
	done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	told, err := notifications.SettlePortalNotice(done, e.q, p)
	if err != nil {
		e.logger.Error("portal notices: recording a notice failed", "machine_id", n.m.ID, "error", err)
		e.hold(id, n.flag, true) // or it would be sent again on the next pass
	}
	if told { // not told: the flag changed while it was sent, and the next pass tells the new one
		e.record(done, n.m, n.kind)
	}
}

// record files the notice in the audit log. Its audit_entry event is what makes an open portal
// page rebuild and say that the provider has been told.
func (e *Engine) record(ctx context.Context, m db.ListPortalNoticesDueRow, k kind) {
	details, err := json.Marshal(map[string]any{"vmid": m.Vmid, "machine_id": m.ID.String(), "about": string(k)})
	if err != nil {
		e.logger.Error("portal notices: encoding an audit row failed", "error", err)
		return
	}
	if err := audit.Write(ctx, e.q, e.pub, db.InsertAuditLogParams{
		ClusterID: pgtype.UUID{Bytes: m.ClusterID, Valid: true}, UserID: pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: "portal_machine", ResourceID: m.ID.String(), Action: "portal_staff_notified", Details: details,
		Routine: true, // the failure or review it tells of is what the Activity feed shows
	}); err != nil {
		e.logger.Error("portal notices: writing an audit row failed", "machine_id", m.ID, "error", err)
	}
}

func (e *Engine) due(k key, flag time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	h, ok := e.wait[k]
	return !ok || !h.flag.Equal(flag) || !e.now().Before(h.until)
}

func (e *Engine) hold(k key, flag time.Time, failed bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	h := e.wait[k]
	if !h.flag.Equal(flag) {
		h = hold{flag: flag}
	}
	if !failed {
		h.until = e.now().Add(retryAfter[0])
	} else {
		h.until = e.now().Add(retryAfter[min(h.failures, len(retryAfter)-1)])
		h.failures++
	}
	e.wait[k] = h
}

func (e *Engine) forgetChannel(channel uuid.UUID) {
	e.mu.Lock()
	defer e.mu.Unlock()
	maps.DeleteFunc(e.wait, func(k key, _ hold) bool { return k.channel == channel })
}

// restoreWords says what the restore did, by its outcome (portalrestore's). In the past tense: a
// notice that is late describes a state the machine may have left.
var restoreWords = map[string]string{
	"restored":         "The restore finished, but left the machine's settings different from before.",
	"failed_unchanged": "The restore failed and left the machine needing a look.",
	"failed_empty":     "The restore failed and left the machine without disks.",
	"failed_locked":    "The restore did not finish and left the machine locked.",
	"failed_gone":      "The restore failed and Proxmox removed the container.",
	"failed_unknown":   "The restore did not finish, and its result was unknown.",
	"finalize_failed":  "The restore finished, but the machine's earlier settings could not all be put back.",
}

// payload is one notice. A review names the machine as it was handed over: the guest on the VMID
// may be another one.
func payload(m db.ListPortalNoticesDueRow, k kind, flag, now time.Time) notifications.AlertPayload {
	guestKind := "vm"
	if m.GuestType == portal.GuestLXC {
		guestKind = "container"
	}
	current := ""
	if m.GuestRowType.Valid && m.GuestRowType.String == m.GuestType {
		current = m.GuestName
	}
	names := []string{current, m.DisplayName}
	title, metric := "Portal: a restore needs you", notifications.MetricPortalRestoreAttention
	what, ok := restoreWords[m.RestoreOutcome]
	if !ok {
		what = "A restore needed your attention."
	}
	todo := "Open the guest's Portal tab, look at the machine and select Resolve."
	if m.RestoreOutcome == "failed_gone" || lost(m) && !m.GuestRowType.Valid { // it has no page until it is restored
		todo = fmt.Sprintf("On the Backup page, restore one of its own backups to VMID %d with Unique off. Use one taken after %s: "+
			"an older one can hold an earlier owner's files. Then select Resolve on its Portal tab.",
			m.Vmid, m.TenureStartedAt.UTC().Format("2006-01-02 15:04 UTC"))
	}
	if k == kindReview {
		names = []string{m.DisplayName, current}
		title, metric = "Portal: a machine is in review", notifications.MetricPortalMachineReview
		what = "It may not be the machine that was handed over, so its people can't use it."
		todo = "Open the guest's Portal tab, then select \"Confirm it's the same machine\" or Detach."
	}
	name := "VMID " + strconv.Itoa(int(m.Vmid))
	for _, n := range names {
		if n != "" {
			name = n
			break
		}
	}
	return notifications.AlertPayload{
		RuleName:     title,
		Severity:     "warning",
		State:        "fired",
		Metric:       metric,
		ResourceName: name,
		ClusterID:    m.ClusterID.String(),
		Message: strings.Join([]string{
			fmt.Sprintf("Machine %s (VMID %d) on %s.", name, m.Vmid, m.ClusterName), what, todo,
		}, "\n"),
		FiredAt:   now.UTC().Format(time.RFC3339Nano),
		DedupKey:  notifications.PortalDedupKey(m.ID, string(k), flag),
		GuestKind: guestKind,
	}
}
