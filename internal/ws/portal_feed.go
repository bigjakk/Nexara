package ws

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// The portal socket's feeder (PORTAL-LIVE-PLAN.md §4.4). One runs on every replica
// for the rooms of that replica's portal hub. A message the Redis subscriber relays
// for a cluster (its events, metrics and audit entries) marks dirty the rooms whose
// machines are on that cluster; every feedDrainEvery the dirty rooms are rebuilt with
// the same code as the GET routes (internal/portal, view.go) and sent when the bytes
// changed. Every feedSweepEvery each room is rebuilt and sent anyway, which catches
// what no message announces and tells the page the feed is alive.

const (
	feedDrainEvery = 500 * time.Millisecond
	feedSweepEvery = 30 * time.Second
	feedBuildLimit = 5 * time.Second
	feedWorkers    = 4
	feedTriggerBuf = 256
	// feedTriggersFresh is how recent the last relayed message must be for the sweep
	// to send unchanged frames. Every cluster's metrics pass sends one, so a quiet
	// minute means the triggers stopped (Redis down, no collector): the sweep then
	// sends nothing, the pages see no frame for 75 s and poll, as they would have.
	feedTriggersFresh = 60 * time.Second
)

// PortalFeedSource is what the feeder reads: the portal's answers and its switch.
type PortalFeedSource interface {
	portal.Directory
	Enabled(ctx context.Context) (bool, error)
}

// PortalFeed builds and sends the portal hub's frames.
type PortalFeed struct {
	hub    *Hub
	src    PortalFeedSource
	auditQ audit.Inserter
	pub    audit.Publisher
	logger *slog.Logger
	now    func() time.Time

	triggers chan feedTrigger
	// overflow is set when a trigger could not be queued: the next step rebuilds every room.
	overflow atomic.Bool
	// lastTrigger is when the last relayed message arrived, in Unix nanoseconds.
	lastTrigger atomic.Int64

	// Only the goroutine that runs step touches rooms.
	rooms map[string]*feedRoom
}

// feedTrigger is one relayed message: its cluster, and whether it was an audit
// entry, which is how a machine newly handed over or shared announces itself.
type feedTrigger struct {
	cluster uuid.UUID
	audit   bool
}

type feedRoom struct {
	ch portalChannel
	// gen is the hub's generation of the room: a room emptied and joined again is a
	// new one, built and sent afresh.
	gen uint64
	// clusters is the clusters of the room's machines from its last build: a message
	// from one marks it dirty. A list with no machine waits for the sweep.
	clusters map[uuid.UUID]bool
	built    bool
	last     []byte
	dirty    bool
}

// NewPortalFeed creates the feeder of hub. A detach a build makes is audited through
// auditQ and pub, as the REST gate audits one.
func NewPortalFeed(hub *Hub, src PortalFeedSource, auditQ audit.Inserter, pub audit.Publisher, logger *slog.Logger) *PortalFeed {
	return &PortalFeed{
		hub: hub, src: src, auditQ: auditQ, pub: pub, logger: logger, now: time.Now,
		triggers: make(chan feedTrigger, feedTriggerBuf),
		rooms:    map[string]*feedRoom{},
	}
}

// Observe is the Redis subscriber's observer: a message on a cluster's events,
// metrics or audit channel queues that cluster. It never blocks the staff fan-out.
func (f *PortalFeed) Observe(redisChannel string) {
	rest, ok := strings.CutPrefix(redisChannel, "nexara:")
	if !ok {
		return
	}
	kind, id, ok := strings.Cut(rest, ":")
	if !ok || (kind != "events" && kind != "metrics" && kind != "audit") {
		return
	}
	cluster, err := uuid.Parse(id) // "system" and "system-audit" are no cluster
	if err != nil {
		return
	}
	f.lastTrigger.Store(time.Now().UnixNano())
	select {
	case f.triggers <- feedTrigger{cluster: cluster, audit: kind == "audit"}:
	default:
		f.overflow.Store(true)
	}
}

// Run feeds the hub until ctx is done.
func (f *PortalFeed) Run(ctx context.Context) {
	drain := time.NewTicker(feedDrainEvery)
	defer drain.Stop()
	sweep := time.NewTicker(feedSweepEvery)
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-drain.C:
			f.step(ctx, false)
		case <-sweep.C:
			f.step(ctx, true)
		}
	}
}

// step takes the queued triggers, follows the hub's rooms, rebuilds the dirty ones
// (every one on a sweep) and sends what changed (everything rebuilt, on a sweep whose
// triggers are fresh: see feedTriggersFresh).
func (f *PortalFeed) step(ctx context.Context, sweep bool) {
	if sweep {
		sweep = time.Since(time.Unix(0, f.lastTrigger.Load())) <= feedTriggersFresh
	}
	all := sweep || f.overflow.Swap(false)
	touched := map[uuid.UUID]bool{}
	audited := false
	for more := true; more; {
		select {
		case t := <-f.triggers:
			touched[t.cluster] = true
			audited = audited || t.audit
		default:
			more = false
		}
	}

	current := f.hub.Rooms()
	for name, gen := range current {
		pc, ok := parsePortalChannel(name)
		if !ok {
			continue
		}
		r, seen := f.rooms[name]
		if !seen || r.gen != gen {
			f.rooms[name] = &feedRoom{ch: pc, gen: gen, dirty: true}
			continue
		}
		if all || !r.built || touchesAny(touched, r.clusters) || (r.ch.list && audited) {
			r.dirty = true
		}
	}
	for name := range f.rooms {
		if _, ok := current[name]; !ok {
			delete(f.rooms, name)
		}
	}

	var dirty []string
	for name, r := range f.rooms {
		if r.dirty {
			dirty = append(dirty, name)
		}
	}
	if len(dirty) == 0 {
		return
	}
	on, err := f.src.Enabled(ctx)
	if err != nil {
		f.logger.Warn("portal feed: reading the portal switch failed", "error", err)
		return
	}
	if !on {
		// Nothing is sent while the portal is off; the sockets' re-check drops the rooms.
		for _, name := range dirty {
			f.rooms[name].dirty = false
		}
		return
	}

	results := f.buildAll(ctx, dirty)
	for i, name := range dirty {
		r, res := f.rooms[name], results[i]
		r.dirty = false
		switch {
		case res.err != nil:
			f.logger.Warn("portal feed: building a frame failed", "room", name, "error", res.err)
			continue
		case res.payload == nil:
			continue // no longer theirs: the socket's re-check drops the room
		}
		r.built = true
		r.clusters = make(map[uuid.UUID]bool, len(res.clusters))
		for _, c := range res.clusters {
			r.clusters[c] = true
		}
		if !sweep && bytes.Equal(res.payload, r.last) {
			continue
		}
		r.last = res.payload
		f.hub.Broadcast(name, res.payload)
	}
}

type feedResult struct {
	payload  []byte
	clusters []uuid.UUID
	err      error
}

// touchesAny reports whether a message came from one of the clusters.
func touchesAny(touched, clusters map[uuid.UUID]bool) bool {
	for c := range clusters {
		if touched[c] {
			return true
		}
	}
	return false
}

// buildAll builds the rooms, feedWorkers at a time, each within feedBuildLimit.
func (f *PortalFeed) buildAll(ctx context.Context, names []string) []feedResult {
	results := make([]feedResult, len(names))
	sem := make(chan struct{}, feedWorkers)
	var wg sync.WaitGroup
	for i, name := range names {
		ch := f.rooms[name].ch
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			bctx, cancel := context.WithTimeout(ctx, feedBuildLimit)
			defer cancel()
			results[i] = f.build(bctx, ch)
		}()
	}
	wg.Wait()
	return results
}

// build is the answer of the room's GET route, for the room's person: the list, or
// the machine after portal.Load settled its identity. A machine that is no longer
// theirs has no payload; a detach the read made is audited.
func (f *PortalFeed) build(ctx context.Context, ch portalChannel) feedResult {
	if ch.list {
		list, err := portal.List(ctx, f.src, ch.user, f.now())
		for _, d := range list.Detached {
			f.auditDetach(ctx, ch.user, d)
		}
		if err != nil {
			return feedResult{err: err}
		}
		payload, err := json.Marshal(list.Items)
		return feedResult{payload: payload, clusters: list.Clusters, err: err}
	}
	a, err := f.src.Load(ctx, ch.user, ch.machine)
	if err != nil {
		var d *portal.DetachedError
		if errors.As(err, &d) {
			f.auditDetach(ctx, ch.user, d)
		}
		if errors.Is(err, portal.ErrNoAccess) {
			return feedResult{}
		}
		return feedResult{err: fmt.Errorf("loading machine %s: %w", ch.machine, err)}
	}
	payload, err := json.Marshal(portal.Detail(ctx, f.src, a, f.now()))
	return feedResult{payload: payload, clusters: []uuid.UUID{a.ClusterID}, err: err}
}

// auditDetach writes the row the REST gate writes for a detach its read made
// (handlers.portalDirectory.AuditDetached): the system as actor, the machine's cluster.
// The detach has committed, so the row gets its own time, apart from the build's
// limit or a shutdown: a detached record never comes back to be audited later.
func (f *PortalFeed) auditDetach(ctx context.Context, requestedBy uuid.UUID, d *portal.DetachedError) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), feedBuildLimit)
	defer cancel()
	details, err := portal.DetachAuditDetails(requestedBy, d)
	if err == nil {
		err = audit.Write(ctx, f.auditQ, f.pub, db.InsertAuditLogParams{
			ClusterID:    pgtype.UUID{Bytes: d.ClusterID, Valid: true},
			ResourceType: portal.AuditResourceMachine,
			ResourceID:   d.MachineID.String(),
			Action:       portal.AuditActionDetached,
			Details:      details,
		})
	}
	if err != nil {
		f.logger.Error("portal feed: auditing a detach failed; the detach stands", "machine_id", d.MachineID, "error", err)
	}
}
