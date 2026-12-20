package ws

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// The portal's live socket, /ws/portal (PORTAL-LIVE-PLAN.md). A customer's page
// follows its own machines here instead of polling. It has its own token scope, its
// own hub and its own channels, so it never reaches a staff room:
//
//   - portal:<user-id>:machines            the person's machine list;
//   - portal:<user-id>:machine:<machine-id> one machine as the person sees it.
//
// A room is one person's, named with their id, so its frames can carry their own
// permissions; the feeder (portal_feed.go) sends each room the answer of the matching
// GET route.

const (
	// maxPortalSubscriptions caps one portal socket's channels, and the names one
	// subscribe frame may carry: a page holds one or two.
	maxPortalSubscriptions = 16
	// portalSocketsPerPerson caps one person's open portal sockets on a replica, a
	// socket a tab. A tab over it polls.
	portalSocketsPerPerson = 8
	// A portal socket's subscribe frames: a burst of frameBudgetBurst, then one each
	// 1/frameBudgetRate seconds. A page sends one a channel it mounts, and one with
	// all of them after a reconnect.
	frameBudgetBurst = 8
	frameBudgetRate  = 1.0
)

// frameBudget is a token bucket over one socket's subscribe frames. Only the socket's
// read loop uses it.
type frameBudget struct {
	tokens float64
	last   time.Time
}

// take spends one frame, or reports that none is left.
func (b *frameBudget) take(now time.Time) bool {
	if b.last.IsZero() {
		b.tokens = frameBudgetBurst
	} else {
		b.tokens = min(frameBudgetBurst, b.tokens+now.Sub(b.last).Seconds()*frameBudgetRate)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

const uuidPattern = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`

var portalChannelPattern = regexp.MustCompile(`^portal:(` + uuidPattern + `):(?:(machines)|machine:(` + uuidPattern + `))$`)

// portalChannel is a parsed portal channel name.
type portalChannel struct {
	user    uuid.UUID
	machine uuid.UUID // uuid.Nil for the list
	list    bool
}

// parsePortalChannel reads a portal channel name; ok is false for anything else.
func parsePortalChannel(ch string) (portalChannel, bool) {
	m := portalChannelPattern.FindStringSubmatch(ch)
	if m == nil {
		return portalChannel{}, false
	}
	user, err := uuid.Parse(m[1])
	if err != nil {
		return portalChannel{}, false
	}
	if m[2] != "" {
		return portalChannel{user: user, list: true}, true
	}
	machine, err := uuid.Parse(m[3])
	if err != nil {
		return portalChannel{}, false
	}
	return portalChannel{user: user, machine: machine}, true
}

// PortalMachinesChannel and PortalMachineChannel name a person's portal rooms.
func PortalMachinesChannel(userID uuid.UUID) string {
	return fmt.Sprintf("portal:%s:machines", userID)
}

// PortalMachineChannel names one machine's room of one person.
func PortalMachineChannel(userID, machineID uuid.UUID) string {
	return fmt.Sprintf("portal:%s:machine:%s", userID, machineID)
}

// PortalSource is what the portal socket reads to authorize a channel: the portal
// switch and the active records a person owns or was added to.
type PortalSource interface {
	Enabled(ctx context.Context) (bool, error)
	ListMachines(ctx context.Context, userID uuid.UUID) ([]db.ListPortalMachinesForUserRow, error)
}

// portalPolicy decides a portal socket's channels: only rooms named with the socket's
// own user, for a machine that person owns or was added to, while the portal is on.
// It never asks RBAC and has no side effects; the guest's identity is settled by the
// feeder through portal.Load, as on a REST read.
type portalPolicy struct {
	userID uuid.UUID
	src    PortalSource
	logger *slog.Logger
	budget frameBudget
}

// held is the machines the person may follow now; on is false while the portal is off.
// With listOnly it reads only the switch: a list channel needs no machine.
func (p *portalPolicy) held(ctx context.Context, listOnly bool) (machines map[uuid.UUID]struct{}, on bool, err error) {
	on, err = p.src.Enabled(ctx)
	if err != nil || !on || listOnly {
		return nil, on && err == nil, err
	}
	rows, err := p.src.ListMachines(ctx, p.userID)
	if err != nil {
		return nil, false, err
	}
	machines = make(map[uuid.UUID]struct{}, len(rows))
	for _, r := range rows {
		machines[r.ID] = struct{}{}
	}
	return machines, true, nil
}

// onlyLists reports whether every channel named is a list, which needs no machine.
func onlyLists(channels []string) bool {
	for _, ch := range channels {
		if pc, ok := parsePortalChannel(ch); ok && !pc.list {
			return false
		}
	}
	return true
}

// permits says whether the person may hold ch, given what held answered.
func (p *portalPolicy) permits(ch string, machines map[uuid.UUID]struct{}, on bool) bool {
	pc, ok := parsePortalChannel(ch)
	if !ok || !on || pc.user != p.userID {
		return false
	}
	if pc.list {
		return true
	}
	_, ok = machines[pc.machine]
	return ok
}

// allowed is the subscribe-time check of one frame's channels, with one lookup for
// all of them. A lookup that fails allows none and is returned: it is no refusal, and
// the page asks again.
func (p *portalPolicy) allowed(channels []string) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), subscribeAuthTimeout)
	defer cancel()
	machines, on, err := p.held(ctx, onlyLists(channels))
	if err != nil {
		p.logger.Warn("ws portal: subscribe check failed", "user_id", p.userID, "error", err)
		return nil, err
	}
	out := make(map[string]bool, len(channels))
	for _, ch := range channels {
		if p.permits(ch, machines, on) {
			out[ch] = true
		} else {
			p.logger.Debug("ws portal: subscribe refused", "user_id", p.userID, "channel", ch)
		}
	}
	return out, nil
}

// recheck is the 5 s re-check: one switch read and one listing, whatever the number of
// channels. A failed lookup drops nothing and is returned.
func (p *portalPolicy) recheck(ctx context.Context, channels []string) ([]string, error) {
	if len(channels) == 0 {
		return nil, nil
	}
	machines, on, err := p.held(ctx, onlyLists(channels))
	if err != nil {
		return nil, fmt.Errorf("re-checking portal channels: %w", err)
	}
	var drop []string
	for _, ch := range channels {
		if !p.permits(ch, machines, on) {
			drop = append(drop, ch)
		}
	}
	return drop, nil
}

// socketCount counts one replica's open portal sockets per person.
type socketCount struct {
	mu  sync.Mutex
	n   map[uuid.UUID]int
	max int
}

func newSocketCount(maxPerPerson int) *socketCount {
	return &socketCount{n: map[uuid.UUID]int{}, max: maxPerPerson}
}

// take counts one more socket of the person, unless they hold the most already.
func (s *socketCount) take(user uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n[user] >= s.max {
		return false
	}
	s.n[user]++
	return true
}

// release counts one socket of the person less.
func (s *socketCount) release(user uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n[user] <= 1 {
		delete(s.n, user)
		return
	}
	s.n[user]--
}
