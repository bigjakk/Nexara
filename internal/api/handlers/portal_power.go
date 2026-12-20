package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/singleflight"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	// portalAddressBudget bounds the guest read behind the addresses route.
	portalAddressBudget = 5 * time.Second
	// portalAddressTTL is how long one guest's answer is reused, whoever asks.
	portalAddressTTL = 20 * time.Second
	// portalAddressMaxBody caps the interface list read from Proxmox: it is whatever the guest says.
	portalAddressMaxBody = 1 << 20
	// What an answer keeps of it: interfaces, addresses per interface, and a name's bytes.
	portalMaxInterfaces, portalMaxAddresses, portalMaxNameBytes = 32, 32, 64
	// portalPowerInFlight is how long a power task counts as running when the collector has not closed it.
	portalPowerInFlight = 5 * time.Minute
	// portalLiveStateBudget bounds the node read behind a power refusal (portalStateRefusal).
	portalLiveStateBudget = 5 * time.Second
)

// portalPowerTaskTypes are the worker types of a guest's power tasks.
var portalPowerTaskTypes = []string{
	"qmstart", "qmstop", "qmshutdown", "qmreboot", "qmreset", "qmsuspend", "qmresume",
	"vzstart", "vzstop", "vzshutdown", "vzreboot", "vzsuspend", "vzresume", "hastart", "hastop",
}

// PortalGuestBackend is the Proxmox side of the portal's power and address
// routes. Nothing it returns reaches a portal user: the handler answers with
// fixed words.
type PortalGuestBackend interface {
	// Power sends one power action to the guest and records its task. The error
	// is whatever stopped it, Proxmox's text included.
	Power(c fiber.Ctx, guest db.Vm, action string, power proxmox.VMPowerParams) error
	// PowerInFlight reports whether a power task of the guest is still running; with
	// ignoreShutdown a running shutdown does not count.
	PowerInFlight(ctx context.Context, guest db.Vm, ignoreShutdown bool) (bool, error)
	// CanOverruleShutdown reports whether the guest's node takes a stop that overrules a
	// running shutdown: it is not known to be older than proxmox.CapNodeStopOverruleShutdown.
	CanOverruleShutdown(c fiber.Ctx, guest db.Vm) (bool, error)
	// LiveState reads the guest's status and lock from its node, where the stored row
	// trails by up to a poll.
	LiveState(c fiber.Ctx, guest db.Vm) (proxmox.GuestState, error)
	// Interfaces reads the guest's live interfaces: a VM's from its guest agent
	// (running false when the agent does not answer), a container's from its own.
	Interfaces(ctx context.Context, c fiber.Ctx, machineID uuid.UUID, guest db.Vm) (portalGuestInterfaces, error)
}

type portalGuestInterfaces struct {
	Running    bool
	Interfaces []proxmox.GuestNetworkInterface
}

type portalGuestBackend struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher

	// reads shares one interface read among the requests for a guest that arrive while it
	// runs, and answers is what it found, kept portalAddressTTL: a customer cannot make the
	// node's pvedaemon work faster than that, however often they ask or from how many tabs.
	reads   singleflight.Group
	mu      sync.Mutex
	answers map[string]cachedInterfaces
}

type cachedInterfaces struct {
	at  time.Time
	res portalGuestInterfaces
	err error
}

// resolve finds the guest's node and cluster rows and a client for the cluster.
func (b *portalGuestBackend) resolve(c fiber.Ctx, guest db.Vm) (db.Node, db.Cluster, *proxmox.Client, error) {
	node, err := b.queries.GetNode(c.Context(), guest.NodeID)
	if err != nil {
		return db.Node{}, db.Cluster{}, nil, err
	}
	cluster, err := b.queries.GetCluster(c.Context(), guest.ClusterID)
	if err != nil {
		return db.Node{}, db.Cluster{}, nil, err
	}
	px, err := CreateProxmoxClient(c, b.queries, b.encryptionKey, guest.ClusterID)
	if err != nil {
		return db.Node{}, db.Cluster{}, nil, err
	}
	return node, cluster, px, nil
}

func (b *portalGuestBackend) Power(c fiber.Ctx, guest db.Vm, action string, power proxmox.VMPowerParams) error {
	node, cluster, px, err := b.resolve(c, guest)
	if err == nil {
		_, err = performGuestPower(c, b.queries, b.eventPub, guestPowerCall{
			Client: px, Guest: guest, Node: node, Cluster: cluster, Container: guest.Type == "lxc",
			Action: action, Power: power, Via: "portal",
		})
	}
	if err != nil {
		// A request that never became a task still happened: staff see it, on the guest's
		// History, without Proxmox's text (that stays in the log).
		resourceType := "vm"
		if guest.Type == "lxc" {
			resourceType = "container"
		}
		details, _ := json.Marshal(map[string]any{"vmid": guest.Vmid, "via": "portal", "outcome": "refused"})
		AuditLog(c, b.queries, b.eventPub, ClusterUUID(guest.ClusterID), resourceType, guest.ID.String(), action+"_failed", details)
	}
	return err
}

func (b *portalGuestBackend) PowerInFlight(ctx context.Context, guest db.Vm, ignoreShutdown bool) (bool, error) {
	types := portalPowerTaskTypes
	if ignoreShutdown {
		types = slices.DeleteFunc(slices.Clone(types), func(t string) bool { return t == "qmshutdown" || t == "vzshutdown" })
	}
	n, err := b.queries.CountRunningGuestPowerTasks(ctx, db.CountRunningGuestPowerTasksParams{
		ClusterID: guest.ClusterID, Vmid: pgtype.Int4{Int32: guest.Vmid, Valid: true},
		Since: time.Now().Add(-portalPowerInFlight), TaskTypes: types,
	})
	return n > 0, err
}

func (b *portalGuestBackend) CanOverruleShutdown(c fiber.Ctx, guest db.Vm) (bool, error) {
	node, err := b.queries.GetNode(c.Context(), guest.NodeID)
	if err != nil {
		return false, err
	}
	return !nodeKnownOlder(node.PveVersion, proxmox.CapNodeStopOverruleShutdown), nil
}

func (b *portalGuestBackend) LiveState(c fiber.Ctx, guest db.Vm) (proxmox.GuestState, error) {
	node, _, px, err := b.resolve(c, guest)
	if err != nil {
		return proxmox.GuestState{}, err
	}
	ctx, cancel := context.WithTimeout(c.Context(), portalLiveStateBudget)
	defer cancel()
	return px.GetGuestState(ctx, node.Name, guest.Type == "lxc", int(guest.Vmid))
}

// portalInterfacesKey is what one read and its kept answer belong to: the machine and the
// guest's own identity, not its VMID. A guest re-created on the VMID inside the TTL is
// another guest and must not be served the first one's answer.
func portalInterfacesKey(machineID uuid.UUID, guest db.Vm) string {
	return machineID.String() + "/" + guest.ID.String() + "/" + guest.Uid
}

func (b *portalGuestBackend) Interfaces(ctx context.Context, c fiber.Ctx, machineID uuid.UUID, guest db.Vm) (portalGuestInterfaces, error) {
	key := portalInterfacesKey(machineID, guest)
	if hit, ok := b.cachedAnswer(key); ok {
		return hit.res, hit.err
	}
	node, _, px, err := b.resolve(c, guest) // in this request: the read below outlives it
	if err != nil {
		return portalGuestInterfaces{}, err
	}
	return b.sharedRead(ctx, key, px, node.Name, int(guest.Vmid), guest.Type == "lxc")
}

// cachedAnswer is what a read of the guest found within the TTL, a failure included: a
// hung or oversized agent is not asked again back to back.
func (b *portalGuestBackend) cachedAnswer(key string) (cachedInterfaces, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	hit, ok := b.answers[key]
	return hit, ok && time.Since(hit.at) < portalAddressTTL
}

// sharedRead is the one read of a guest's interfaces that every request for it waits on,
// and keeps its answer.
func (b *portalGuestBackend) sharedRead(ctx context.Context, key string, px *proxmox.Client, node string, vmid int, container bool) (portalGuestInterfaces, error) {
	ch := b.reads.DoChan(key, func() (any, error) {
		if hit, ok := b.cachedAnswer(key); ok { // a read that finished just before this one began
			return hit.res, hit.err
		}
		rctx, cancel := context.WithTimeout(context.Background(), portalAddressBudget)
		defer cancel()
		res, err := readPortalInterfaces(rctx, px, node, vmid, container)
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.answers == nil || len(b.answers) > 4096 {
			b.answers = map[string]cachedInterfaces{}
		}
		b.answers[key] = cachedInterfaces{at: time.Now(), res: res, err: err}
		return res, err
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			return portalGuestInterfaces{}, r.Err
		}
		res, _ := r.Val.(portalGuestInterfaces)
		return res, nil
	case <-ctx.Done():
		return portalGuestInterfaces{}, ctx.Err()
	}
}

// readPortalInterfaces is ONE Proxmox call: a VM's agent answers get-interfaces alone (no
// get-osinfo, no hostname), a container its interfaces. The answer is capped.
func readPortalInterfaces(ctx context.Context, px *proxmox.Client, node string, vmid int, container bool) (portalGuestInterfaces, error) {
	if container {
		ifaces, err := px.GetCTInterfacesBounded(ctx, node, vmid, portalAddressMaxBody)
		return portalGuestInterfaces{Running: true, Interfaces: ifaces}, err
	}
	ifaces, err := px.GetGuestAgentNetworkInterfacesBounded(ctx, node, vmid, portalAddressMaxBody)
	switch {
	case proxmox.IsAgentRefused(err):
		return portalGuestInterfaces{Running: true}, nil // there, and saying nothing a person can use
	case err != nil:
		return portalGuestInterfaces{}, err
	}
	return portalGuestInterfaces{Running: ifaces != nil, Interfaces: ifaces}, nil // nil: no agent answered
}

// PortalPowerHandler serves a machine's power and address routes. Its answers are
// fixed words and the addresses: no UPID, node, cluster or Proxmox text.
type PortalPowerHandler struct {
	backend PortalGuestBackend
	// guests holds one lock per guest row: the busy check and the dispatch are one step, so
	// parallel requests cannot all pass the check before the first task row exists. In this
	// process only; another replica is held by the limiter and Proxmox's own lock.
	guests guestLocks
}

// lockGuest serializes power requests for one guest; call the result to release.
func (h *PortalPowerHandler) lockGuest(id uuid.UUID) func() {
	return h.guests.lock(id)
}

// guestLocks hands out one lock per guest while a request holds or waits for it; the entry goes
// with the last of them, so the table holds only guests with a request in flight.
type guestLocks struct {
	mu sync.Mutex
	m  map[uuid.UUID]*guestLock
}

type guestLock struct {
	mu   sync.Mutex
	refs int // the request holding it and those waiting
}

// lock takes id's lock; call the result to release it.
func (g *guestLocks) lock(id uuid.UUID) func() {
	g.mu.Lock()
	l := g.m[id]
	if l == nil {
		if g.m == nil {
			g.m = map[uuid.UUID]*guestLock{}
		}
		l = &guestLock{}
		g.m[id] = l
	}
	l.refs++
	g.mu.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		g.mu.Lock()
		l.refs--
		if l.refs == 0 {
			delete(g.m, id)
		}
		g.mu.Unlock()
	}
}

// NewPortalPowerHandler creates the portal power handler over the database and Proxmox.
func NewPortalPowerHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *PortalPowerHandler {
	return &PortalPowerHandler{backend: &portalGuestBackend{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}}
}

const (
	portalOpStart   = "start"
	portalOpStop    = "stop"
	portalOpRestart = "restart"
)

// portalPowerPlan decides, from the guest's row (as stored, or with the node's live
// status and lock laid over it), which Proxmox action a portal request means, or why
// none is sent. flag is the request's fresh (start), force (stop) or hard (restart).
// Everything refused here is refused before any action is sent.
func portalPowerPlan(g db.Vm, op string, flag bool) (string, error) {
	if g.Template {
		return "", portalConflict("not_supported", "This machine cannot be started or stopped")
	}
	// A VM hibernated to disk holds the lock "suspended", and starting it is how it resumes.
	hibernated := op == portalOpStart && g.LockState == "suspended" && g.Type != "lxc"
	if g.LockState != "" && !hibernated {
		return "", portalConflict("machine_busy", "The machine is busy: try again in a minute")
	}
	switch op {
	case portalOpStart:
		// fresh boots a suspended container afresh, losing the state it was suspended
		// in, for when its resume fails. A VM's start only resumes a paused one.
		if flag && g.Type != "lxc" {
			return "", portalConflict("not_supported", "Only a container can start afresh")
		}
		switch g.Status {
		case "running":
			return "", portalConflict("already_running", "The machine is already running")
		case "suspended":
			if flag {
				return "start", nil
			}
			return "resume", nil
		case "stopped":
			return "start", nil
		}
	case portalOpStop, portalOpRestart:
		// A suspended container is stopped, its checkpoint on disk (UpsertVM).
		if g.Status == "stopped" || (g.Type == "lxc" && g.Status == "suspended") {
			return "", portalConflict("already_stopped", "The machine is already stopped")
		}
		if g.Status != "running" && g.Status != "suspended" {
			break
		}
		// A paused machine cannot shut down, reboot or reset: Proxmox refuses, and the answer
		// should say why. Switching it off works.
		if g.Status == "suspended" && (op != portalOpStop || !flag) {
			return "", portalConflict("machine_paused", "The machine is paused: start it first, or switch it off")
		}
		switch {
		case op == portalOpStop && flag:
			return "stop", nil
		case op == portalOpStop:
			return "shutdown", nil
		case flag && g.Type == "lxc":
			return "", portalConflict("not_supported", "A container cannot be reset: restart it instead")
		case flag:
			return "reset", nil
		default:
			return "reboot", nil
		}
	}
	return "", portalConflict("machine_busy", "The machine is busy: try again in a minute")
}

// portalStateRefusal reports whether portalPowerPlan refused on the guest's status or lock,
// which the stored row may hold stale, rather than on what the guest is (not_supported).
func portalStateRefusal(err error) bool {
	var named interface{ ErrorSlug() string }
	return errors.As(err, &named) && named.ErrorSlug() != "not_supported"
}

// portalRefusal is the answer the gate gives for an Allow error.
func portalRefusal(err error) error {
	switch {
	case errors.Is(err, portal.ErrSuspended):
		return portalConflict("machine_suspended", "This machine is suspended")
	case errors.Is(err, portal.ErrUnavailable):
		return portalConflict("machine_unavailable", "This machine is not available right now")
	case errors.Is(err, portal.ErrForbidden):
		return fiber.NewError(fiber.StatusForbidden, "You do not have permission to do this")
	}
	slog.Error("portal power: unexpected answer from Allow", "error", err)
	return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
}

// portalGuestFor is the caller's access, which the gate left in the request, held
// to p once more and reduced to the confirmed guest. Only Guest() reaches the row.
func portalGuestFor(c fiber.Ctx, p portal.Permission) (portal.Access, db.Vm, error) {
	a, ok := c.Locals(LocalsPortalAccess).(portal.Access)
	if !ok {
		slog.Error("portal power: the gate left no access in the request")
		return portal.Access{}, db.Vm{}, fiber.NewError(fiber.StatusInternalServerError, "Portal access not resolved")
	}
	if err := a.Allow(p); err != nil {
		return a, db.Vm{}, portalRefusal(err)
	}
	g, err := a.Guest()
	if err != nil {
		return a, db.Vm{}, portalRefusal(err)
	}
	return a, *g, nil
}

func (h *PortalPowerHandler) run(c fiber.Ctx, p *apischema.Params, perm portal.Permission, op, flagParam string) error {
	a, guest, err := portalGuestFor(c, perm)
	if err != nil {
		return err
	}
	if a.RestoreNeedsProvider() {
		return portalRestoreRefusal(portal.CodeNeedsProvider, "Ask your provider: the last restore needs their attention.")
	}
	if a.RestoreOpen() {
		return portalRestoreRunning()
	}
	flag, _ := p.OptBool(flagParam)
	action, err := portalPowerPlan(guest, op, flag)
	if err != nil && portalStateRefusal(err) {
		// The stored row trails the node by up to a poll (a Stop seconds after a Start still
		// finds "stopped"), so a refusal on the state is decided again on the node's own. A
		// read that fails leaves the stored row's answer.
		if live, lerr := h.backend.LiveState(c, guest); lerr == nil {
			// The node lists a suspended container stopped, and its row keeps
			// "suspended" (UpsertVM): so does this, or Start would boot it afresh.
			if guest.Type != "lxc" || guest.Status != "suspended" || live.Status != "stopped" {
				guest.Status = live.Status
			}
			guest.LockState = live.Lock
			action, err = portalPowerPlan(guest, op, flag)
		} else {
			slog.Warn("portal power: reading the guest's state failed", "machine_id", a.MachineID, "error", lerr)
		}
	}
	if err != nil {
		return err
	}
	defer h.lockGuest(guest.ID)()
	// A force off is how a customer ends a shutdown the machine ignores: a running shutdown
	// does not hold it back, and the stop overrules it, where the node knows how.
	var power proxmox.VMPowerParams
	overrule := false
	if action == "stop" && guest.HaState == "" { // Proxmox refuses the option for an HA resource
		if overrule, err = h.backend.CanOverruleShutdown(c, guest); err != nil {
			slog.Error("portal power: reading the node failed", "machine_id", a.MachineID, "error", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
		}
		power.OverruleShutdown = overrule
	}
	busy, err := h.backend.PowerInFlight(c.Context(), guest, overrule)
	if err != nil {
		slog.Error("portal power: reading the running tasks failed", "machine_id", a.MachineID, "error", err)
		return fiber.NewError(fiber.StatusServiceUnavailable, "Portal check failed")
	}
	if busy {
		return portalConflict("machine_busy", "The machine is busy: try again in a minute")
	}
	if err := h.backend.Power(c, guest, action, power); err != nil {
		slog.Warn("portal power: the action failed", "machine_id", a.MachineID, "action", action, "error", err)
		return slugError{err: fiber.NewError(fiber.StatusBadGateway, "The request could not be sent: try again in a minute"), slug: "power_failed"}
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"status": "requested"})
}

// Start handles POST /api/v1/portal/machines/:machine_id/power/start; a paused machine
// resumes, and so does a suspended container unless fresh is true.
func (h *PortalPowerHandler) Start(c fiber.Ctx, p *apischema.Params) error {
	return h.run(c, p, portal.ControlStart, portalOpStart, "fresh")
}

// Stop handles POST .../power/stop: a shutdown, or a force off when force is true.
func (h *PortalPowerHandler) Stop(c fiber.Ctx, p *apischema.Params) error {
	return h.run(c, p, portal.ControlStop, portalOpStop, "force")
}

// Restart handles POST .../power/restart: a reboot, or a reset when hard is true.
func (h *PortalPowerHandler) Restart(c fiber.Ctx, p *apischema.Params) error {
	return h.run(c, p, portal.ControlRestart, portalOpRestart, "hard")
}

type portalInterfaceAddresses struct {
	Name string   `json:"name"`
	IPv4 []string `json:"ipv4"`
	IPv6 []string `json:"ipv6"`
}

// portalAddresses keeps what a person can use to reach the machine: loopback and
// link-local addresses are dropped, and an interface left with none is too. What the
// guest reports is bounded: the first interfaces, addresses and bytes of a name.
func portalAddresses(ifaces []proxmox.GuestNetworkInterface) []portalInterfaceAddresses {
	out := []portalInterfaceAddresses{}
	for _, in := range ifaces[:min(len(ifaces), 2*portalMaxInterfaces)] {
		if len(out) == portalMaxInterfaces {
			break
		}
		item := portalInterfaceAddresses{Name: portalName(in.Name), IPv4: []string{}, IPv6: []string{}}
		for _, a := range in.IPAddresses[:min(len(in.IPAddresses), 2*portalMaxAddresses)] {
			if len(item.IPv4)+len(item.IPv6) == portalMaxAddresses {
				break
			}
			ip, err := netip.ParseAddr(a.IPAddress)
			if err != nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
				continue
			}
			ip = ip.WithZone("")
			if ip.Is4() || ip.Is4In6() {
				item.IPv4 = append(item.IPv4, ip.Unmap().String())
			} else {
				item.IPv6 = append(item.IPv6, ip.String())
			}
		}
		if len(item.IPv4)+len(item.IPv6) > 0 {
			out = append(out, item)
		}
	}
	return out
}

// portalName is an interface name cut to portalMaxNameBytes at a character boundary.
func portalName(name string) string {
	if len(name) <= portalMaxNameBytes {
		return name
	}
	cut := portalMaxNameBytes
	for cut > 0 && !utf8.RuneStart(name[cut]) {
		cut--
	}
	return strings.ToValidUTF8(name[:cut], "")
}

func portalAddressesUnavailable(c fiber.Ctx, reason string) error {
	return c.JSON(fiber.Map{"available": false, "reason": reason})
}

// Addresses handles GET /api/v1/portal/machines/:machine_id/addresses. A machine
// that is not running, or whose read fails or outlasts its budget, is "unavailable";
// a running VM whose guest agent does not answer is "agent_not_running".
func (h *PortalPowerHandler) Addresses(c fiber.Ctx, _ *apischema.Params) error {
	a, ok := c.Locals(LocalsPortalAccess).(portal.Access)
	if !ok {
		slog.Error("portal addresses: the gate left no access in the request")
		return fiber.NewError(fiber.StatusInternalServerError, "Portal access not resolved")
	}
	if err := a.Allow(portal.MachineRead); err != nil {
		return portalRefusal(err)
	}
	guest, err := a.Guest()
	if err != nil || guest.Template || guest.Status != "running" {
		return portalAddressesUnavailable(c, "unavailable")
	}
	ctx, cancel := context.WithTimeout(c.Context(), portalAddressBudget)
	defer cancel()
	res, err := h.backend.Interfaces(ctx, c, a.MachineID, *guest)
	if err != nil {
		slog.Debug("portal addresses: the read failed", "machine_id", a.MachineID, "error", err)
		return portalAddressesUnavailable(c, "unavailable")
	}
	if !res.Running {
		return portalAddressesUnavailable(c, "agent_not_running")
	}
	return c.JSON(fiber.Map{"available": true, "addresses": portalAddresses(res.Interfaces)})
}
