package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	fiberWs "github.com/gofiber/contrib/v3/websocket"
	"github.com/google/uuid"
	gorillaWs "github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// A console is held to the sign-in it was opened under — the session, or the API
// key, that minted its console token — for as long as it is open. Every way a
// sign-in ends is a row in the database: a sign-out or a revoke from the session
// list, every revoke-all, a deactivation (by an admin or LDAP sync), an expiry, a
// revoked key. So each console asks the database whether its credential is still
// live (IsConsoleCredentialLive) when it opens and every credentialCheckEvery
// after, and is closed when the answer is no. Asking, rather than being told,
// needs no publish in each of the paths that end a sign-in, no event for an
// expiry, and no message that a replica can miss.
//
// The /ws hub socket is held to its sign-in the same way (Server.handleWS).
// On the same tick a console also asks RBAC whether its user still holds the
// console permission it was opened with (consoleAllowed). RBAC's cache can lag a
// revoke by its TTL; that is accepted.

// consoleCredentialLocal is the Locals key under which the console gate hands
// HandleConsole and HandleVNC the credential the console token was minted under.
const consoleCredentialLocal = "consoleCredential"

const (
	// credentialCheckEvery is how often an open console asks again.
	credentialCheckEvery = 5 * time.Second
	// credentialCheckTimeout bounds one question.
	credentialCheckTimeout = 2 * time.Second
	// maxFailedChecks ends a console whose credential could not be checked this
	// many times in a row (about a minute): a broken query, or a replica cut off
	// from the database, must not leave every console open for good.
	maxFailedChecks = 12
)

const (
	// closeSessionEnded is the Close code a console gets when its credential has
	// ended: 3000, registered with IANA as "Unauthorized".
	closeSessionEnded  = 3000
	sessionEndedReason = "session ended"
	// checkFailedReason ends a console whose credential could not be checked. Its
	// code is 1011, as for any other failure, so the browser may try again.
	checkFailedReason = "could not check the session"
	// closeAccessRemoved is the Close code a console gets when its user no longer
	// holds the permission to it: 3003, registered with IANA as "Forbidden". Unlike
	// closeSessionEnded it says nothing of the sign-in, which stays.
	closeAccessRemoved  = 3003
	accessRemovedReason = "console access removed"
	// slotLostReason ends a portal console whose open-console entry vanished while its
	// access still stands (Redis restarted, or a refresh came over 30 s late): 1011, so
	// the browser may reconnect.
	slotLostReason = "console slot lost"
)

// endCheck is a check's error that ends the socket at once with its own close, where any
// other error counts as one failed check.
type endCheck struct {
	code   int
	reason string
}

func (e *endCheck) Error() string { return "ending the socket: " + e.reason }

// consoleCredential is who a console is held to: the user its token names, and
// the session or API key the token was minted under.
type consoleCredential struct {
	UserID uuid.UUID
	auth.ConsoleCredential
}

// liveCheck asks whether a console's credential is still live: yes, no, or an
// error when it could not look.
type liveCheck func(ctx context.Context) (bool, error)

// credentialLive asks the database.
func credentialLive(q *db.Queries, cred consoleCredential) liveCheck {
	return func(ctx context.Context) (bool, error) {
		return q.IsConsoleCredentialLive(ctx, db.IsConsoleCredentialLiveParams{
			UserID:    cred.UserID,
			SessionID: nullableUUID(cred.SessionID),
			ApiKeyID:  nullableUUID(cred.APIKeyID),
		})
	}
}

func nullableUUID(id uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: id, Valid: id != uuid.Nil}
}

// admitCredential is a console's check at open, before anything is looked up or
// a Proxmox ticket minted, and the hub socket's before anything is sent on it. A
// credential that is missing, or names both a session and a key or neither (a hub
// token minted before hub tokens named one), is refused as any failure is; then
// stillLive. It returns the user, the check to
// repeat, and the logger to log the credential's events with.
func admitCredential(conn *fiberWs.Conn, queries *db.Queries, logger *slog.Logger) (uuid.UUID, liveCheck, *slog.Logger, bool) {
	cred, ok := conn.Locals(consoleCredentialLocal).(consoleCredential)
	if !ok || cred.UserID == uuid.Nil || !cred.Valid() {
		writeRefusal(conn, "console credential missing")
		return uuid.Nil, nil, nil, false
	}
	logger = logger.With("user_id", cred.UserID)
	if cred.SessionID != uuid.Nil {
		logger = logger.With("session_id", cred.SessionID)
	} else {
		logger = logger.With("api_key_id", cred.APIKeyID)
	}
	live := credentialLive(queries, cred)
	return cred.UserID, live, logger, stillLive(conn, live, logger)
}

// stillLive asks live once, and refuses the console when its credential could not
// be checked, as any failure is, or has ended: told so (writeSessionEnded), which
// the browser takes as final. Asked at open and again just before the console is
// announced: Proxmox can take seconds to set it up, and the next check is
// credentialCheckEvery away.
func stillLive(conn *fiberWs.Conn, live liveCheck, logger *slog.Logger) bool {
	ctx, cancel := context.WithTimeout(context.Background(), credentialCheckTimeout)
	isLive, err := live(ctx)
	cancel()
	switch {
	case err != nil:
		logger.Warn("console: could not check its session; refusing it", "error", err)
		writeRefusal(conn, checkFailedReason)
		return false
	case !isLive:
		logger.Info("console: refusing it, as its session has ended")
		writeSessionEnded(conn)
		return false
	}
	return true
}

// stillAllowed asks allowed once, when a staff console opens, before anything is
// looked up or a Proxmox ticket minted. The mint checked the permission and the
// watcher asks again every credentialCheckEvery, but a token outlives the mint by
// up to its minute, and one signed with a leaked key never met the mint at all:
// either must not get a console until the first tick. A no is told as access
// removed (3003, which the browser does not read as a sign-out) and filed through
// refused; a check that could not be made refuses the console as any failure does.
func stillAllowed(conn *fiberWs.Conn, allowed liveCheck, logger *slog.Logger, refused func()) bool {
	ctx, cancel := context.WithTimeout(context.Background(), credentialCheckTimeout)
	held, err := allowed(ctx)
	cancel()
	switch {
	case err != nil:
		logger.Warn("console: could not check its permission; refusing it", "error", err)
		writeRefusal(conn, checkFailedReason)
		return false
	case !held:
		logger.Info("console: refusing it, as its user does not hold the console permission")
		refused()
		writeAccessRemoved(conn)
		return false
	}
	return true
}

// auditConsolePermissionRefusal files a staff console refused at open for want of
// its permission: audit.ConsoleOpenRefusal, one row a minute per user, cluster and
// reason, the cluster and type the signed token's. The reason is its own
// (ConsoleRefusedPermissionAtOpen), not the mint's, since such a token was stale or
// forged. A PBS shell's row names no cluster or server, as the gate's refusals of
// PBS tokens don't. Written on its own bounded context, so a socket already gone
// does not lose the row. A failed write is logged; the refusal stands either way.
func auditConsolePermissionRefusal(q *db.Queries, pub audit.Publisher, rdb *redis.Client, logger *slog.Logger,
	userID uuid.UUID, scope *auth.ConsoleScope, ip string) {
	ctx, cancel := context.WithTimeout(audit.WithClientIP(context.Background(), ip), portalAuditTimeout)
	defer cancel()
	cluster, details, write := audit.ConsoleOpenRefusal(ctx, q, rdb, userID, scope.ClusterID,
		audit.ConsoleRefusedPermissionAtOpen, scope.Type)
	if !write {
		return
	}
	if err := audit.Write(ctx, q, pub, db.InsertAuditLogParams{
		ClusterID:    cluster,
		UserID:       pgtype.UUID{Bytes: userID, Valid: userID != uuid.Nil},
		ResourceType: audit.ConsoleRefusalResource,
		ResourceID:   userID.String(),
		Action:       audit.ConsoleOpenRefused,
		Details:      details,
	}); err != nil {
		logger.Warn("console: could not audit a console refused for its permission", "user_id", userID, "error", err)
	}
}

// writeRefusal is the handlers' writeError, for refusals made here.
func writeRefusal(conn *fiberWs.Conn, msg string) {
	_ = conn.WriteMessage(fiberWs.TextMessage, []byte(`{"type":"error","message":`+strconv.Quote(msg)+`}`))
	_ = conn.WriteMessage(fiberWs.CloseMessage,
		fiberWs.FormatCloseMessage(fiberWs.CloseInternalServerErr, msg))
}

// writeSessionEnded tells a console opened for a credential that has ended why it
// is refused, with a code the browser stops on.
func writeSessionEnded(conn *fiberWs.Conn) {
	_ = conn.WriteMessage(fiberWs.TextMessage,
		[]byte(`{"type":"error","code":"session_ended","message":`+strconv.Quote(sessionEndedReason)+`}`))
	_ = conn.WriteMessage(fiberWs.CloseMessage,
		fiberWs.FormatCloseMessage(closeSessionEnded, sessionEndedReason))
}

// writeAccessRemoved tells a console whose user no longer holds the access it was
// opened with, with the code the browser stops on without signing out or
// reconnecting.
func writeAccessRemoved(conn *fiberWs.Conn) {
	_ = conn.WriteMessage(fiberWs.TextMessage,
		[]byte(`{"type":"error","code":"access_removed","message":`+strconv.Quote(accessRemovedReason)+`}`))
	_ = conn.WriteMessage(fiberWs.CloseMessage,
		fiberWs.FormatCloseMessage(closeAccessRemoved, accessRemovedReason))
}

// watchCredential asks live, then allowed (when it is not nil), at every tick until
// ctx is done, and calls end — once — when the credential has ended, when allowed
// says no, or when a check could not be made maxFailedChecks times in a row: a
// failing permission lookup counts as a failing liveness check, never as a removed
// permission. It reports whether it called end. A panic in a check ends it too.
func watchCredential(ctx context.Context, ticks <-chan time.Time, live, allowed liveCheck, end func(code int, reason string), logger *slog.Logger) (ended bool) {
	finish := func(code int, reason string) {
		ended = true // first: an end that panics is not called again
		end(code, reason)
	}
	defer func() {
		if r := recover(); r != nil {
			logger.Error("console: checking its session panicked; ending it", "panic", r)
			if !ended {
				defer func() { _ = recover() }()
				finish(gorillaWs.CloseInternalServerErr, checkFailedReason)
			}
		}
	}()
	failed := 0
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticks:
		}
		ok, err := askBounded(ctx, live)
		code, reason := closeSessionEnded, sessionEndedReason
		if err == nil && ok && allowed != nil {
			ok, err = askBounded(ctx, allowed)
			code, reason = closeAccessRemoved, accessRemovedReason
		}
		switch {
		case err != nil && ctx.Err() != nil:
			return false // the socket ended while it asked
		case errors.As(err, new(*endCheck)):
			var e *endCheck
			errors.As(err, &e)
			finish(e.code, e.reason)
			return true
		case err != nil:
			failed++
			logger.Warn("ws: could not check a socket's session or permission", "error", err, "failed_in_a_row", failed)
			if failed >= maxFailedChecks {
				finish(gorillaWs.CloseInternalServerErr, checkFailedReason)
				return true
			}
		case !ok:
			finish(code, reason)
			return true
		default:
			failed = 0
		}
	}
}

// askBounded asks check once, bounded by credentialCheckTimeout.
func askBounded(ctx context.Context, check liveCheck) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, credentialCheckTimeout)
	defer cancel()
	return check(cctx)
}

// consoleResource is the RBAC resource whose console permission a console of
// scopeType needs: the mapping AuthHandler.ConsoleToken mints it under.
func consoleResource(scopeType string) string {
	switch scopeType {
	case "node_shell":
		return "node"
	case "vm_serial", "vm_vnc":
		return "vm"
	case "ct_attach", "ct_vnc":
		return "container"
	}
	return ""
}

// consolePermitted asks RBAC whether userID holds console:<resource> on the
// scope's cluster: what the console token was minted for. It is what a console
// asks when it opens (stillAllowed); whether the cluster is still there is the
// handler's own lookup at that point, which answers "cluster not found". With no
// checker, or a scope it cannot name, it answers an error, never a yes.
func consolePermitted(check PermissionChecker, userID uuid.UUID, scope *auth.ConsoleScope) liveCheck {
	return func(ctx context.Context) (bool, error) {
		clusterID, err := uuid.Parse(scope.ClusterID)
		resource := consoleResource(scope.Type)
		switch {
		case check == nil:
			return false, errors.New("no permission checker configured")
		case err != nil || resource == "":
			return false, fmt.Errorf("console scope names no permission: %q on %q", scope.Type, scope.ClusterID)
		}
		return check(ctx, userID, "console", resource, "cluster", clusterID)
	}
}

// consoleAllowed is what an open console asks on every tick: consolePermitted,
// then whether that cluster is still there, as a global grant holds on a deleted
// cluster's id and its console must close too. With no checker or queries, or a
// scope it cannot name, it answers an error, never a yes.
func consoleAllowed(check PermissionChecker, queries *db.Queries, userID uuid.UUID, scope *auth.ConsoleScope) liveCheck {
	permitted := consolePermitted(check, userID, scope)
	return func(ctx context.Context) (bool, error) {
		if queries == nil {
			return false, errors.New("no permission checker configured")
		}
		held, err := permitted(ctx)
		if err != nil || !held {
			return held, err
		}
		clusterID := uuid.MustParse(scope.ClusterID) // consolePermitted refused one that does not parse
		if _, err := queries.GetCluster(ctx, clusterID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return false, fmt.Errorf("look up the console's cluster: %w", err)
		}
		return true, nil
	}
}

// relayWatch holds an open relay to its credential. The watcher never writes a
// data frame — the Proxmox-to-browser leg is the browser's one data writer — so it
// ends a console by closing the Proxmox leg, which stops the browser's input at
// once, after recording why; that leg's reader then fails, and the leg closes the
// browser with the reason recorded (browserClose).
type relayWatch struct {
	mu     sync.Mutex
	code   int
	reason string
	cancel context.CancelFunc
	done   chan struct{}
}

// watchRelay starts watching, asking live and allowed every `every`. stop must be
// called once both legs have returned.
func watchRelay(live, allowed liveCheck, every time.Duration, browser *fiberWs.Conn, px *gorillaWs.Conn, logger *slog.Logger) *relayWatch {
	if every <= 0 {
		every = credentialCheckEvery
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &relayWatch{code: gorillaWs.CloseNormalClosure, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(w.done)
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		end := func(code int, reason string) {
			w.mu.Lock()
			w.code, w.reason = code, reason
			w.mu.Unlock()
			// The Close waits for the leg writing to Proxmox; if that write is stuck,
			// the socket is closed instead, so the browser's input stops at once.
			if !closeRelayLeg(px, gorillaWs.CloseNormalClosure, "") {
				_ = px.Close()
			}
			logger.Info("console: closed it, as its session or access has ended or could not be checked", "reason", reason)
		}
		if !watchCredential(ctx, ticker.C, live, allowed, end, logger) {
			return
		}
		// A leg stuck writing to a browser that has stopped reading holds the
		// relay open past the Close; after a generous wait the sockets are closed
		// under it.
		select {
		case <-ctx.Done():
		case <-time.After(2 * closeDrainTimeout):
			_ = px.Close()
			_ = browser.NetConn().Close()
		}
	}()
	return w
}

// browserClose is the Close the Proxmox-to-browser leg sends the browser: the
// reason the watcher ended the console, or a normal closure.
func (w *relayWatch) browserClose() (code int, reason string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.code, w.reason
}

// stop ends the watcher and waits for it.
func (w *relayWatch) stop() {
	w.cancel()
	<-w.done
}

// portalResolveTimeout bounds a portal console's resolution at open: the switch,
// the access check and the node's name.
const portalResolveTimeout = 10 * time.Second

// portalCheckTimeout bounds the watcher's portal check, which is a few queries and
// a possible detach write: more than credentialCheckTimeout, which a loaded database
// would otherwise turn into a stream of failed checks.
const portalCheckTimeout = 5 * time.Second

// portalAuditTimeout bounds a portal audit row's write, made on a context of its own.
const portalAuditTimeout = 5 * time.Second

// portalAccess is what a portal console asks: whether the portal is on, what the
// user may do with the machine (portal.Load, the one place that settles the
// guest's identity), and the name of the guest's node.
type portalAccess interface {
	Enabled(ctx context.Context) (bool, error)
	Load(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error)
	NodeName(ctx context.Context, nodeID uuid.UUID) (string, error)
}

// dbPortal is portalAccess over the database. A Load that detaches the record
// writes the audit row the API's gate writes for the same event.
type dbPortal struct {
	q   *db.Queries
	pub audit.Publisher
}

func (p dbPortal) Enabled(ctx context.Context) (bool, error) { return portal.Enabled(ctx, p.q) }

func (p dbPortal) Load(ctx context.Context, userID, machineID uuid.UUID) (portal.Access, error) {
	a, err := portal.Load(ctx, p.q, userID, machineID)
	var d *portal.DetachedError
	if errors.As(err, &d) {
		details, _ := json.Marshal(d.AuditDetails(userID))
		// Not on ctx: a closed socket, or the check's budget, must not lose the row.
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), portalAuditTimeout)
		defer cancel()
		if werr := audit.Write(wctx, p.q, p.pub, db.InsertAuditLogParams{
			ClusterID:    pgtype.UUID{Bytes: d.ClusterID, Valid: true},
			ResourceType: "portal_machine",
			ResourceID:   d.MachineID.String(),
			Action:       "portal_machine_detached",
			Details:      details,
		}); werr != nil {
			slog.Error("portal console: auditing a detach failed", "machine_id", d.MachineID, "error", werr)
		}
	}
	return a, err
}

func (p dbPortal) NodeName(ctx context.Context, nodeID uuid.UUID) (string, error) {
	n, err := p.q.GetNode(ctx, nodeID)
	if err != nil {
		return "", fmt.Errorf("look up the node: %w", err)
	}
	return n.Name, nil
}

// errPortalRefused says the user no longer holds the console of a portal machine:
// the portal is off, they have no part in the machine, it is detached, suspended
// or unavailable, they lack control.console, or the guest is another kind. It is
// the only error that means "removed"; a failed lookup is a different error.
var errPortalRefused = errors.New("portal console access refused")

// portalScopeType is the console type a guest of that kind opens.
func portalScopeType(guestType string) string {
	switch guestType {
	case "qemu":
		return "vm_vnc"
	case "lxc":
		return "ct_vnc"
	}
	return ""
}

// portalGuest resolves the guest a portal console of scopeType opens for userID,
// only through portal.Load and Guest (available only), and only while the portal
// is on and the user holds control.console on a machine that is not suspended. It
// returns errPortalRefused when that no longer holds, and any other error when it
// could not look.
func portalGuest(ctx context.Context, p portalAccess, userID, machineID uuid.UUID, scopeType string) (*db.Vm, error) {
	on, err := p.Enabled(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the portal switch: %w", err)
	}
	if !on {
		return nil, errPortalRefused
	}
	a, err := p.Load(ctx, userID, machineID)
	if errors.Is(err, portal.ErrNoAccess) {
		return nil, errPortalRefused
	}
	if err != nil {
		return nil, fmt.Errorf("load the portal machine: %w", err)
	}
	if a.Allow(portal.ControlConsole) != nil {
		return nil, errPortalRefused
	}
	g, err := a.Guest()
	if err != nil || portalScopeType(g.Type) != scopeType {
		return nil, errPortalRefused
	}
	return g, nil
}

// portalConsoleAllowed is consoleAllowed for a portal console: asked on every
// tick of the one watcher, it answers no only when portalGuest says the access is
// gone, and an error, never a no, when the lookup failed.
func portalConsoleAllowed(p portalAccess, userID, machineID uuid.UUID, scopeType string, clusterID uuid.UUID, vmid int32) liveCheck {
	return func(ctx context.Context) (bool, error) {
		if p == nil {
			return false, errors.New("no portal access configured")
		}
		// The watcher's 2 s budget is for the credential; this check has its own.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), portalCheckTimeout)
		defer cancel()
		g, err := portalGuest(ctx, p, userID, machineID, scopeType)
		switch {
		case errors.Is(err, errPortalRefused):
			return false, nil
		case err != nil:
			return false, err
		}
		// The session is to the guest where it was dialled: a record moved since is another one.
		return g.ClusterID == clusterID && g.Vmid == vmid, nil
	}
}

// portalAccess is the handler's source of portal answers.
func (h *VNCHandler) portalAccess() portalAccess {
	if h.portal != nil {
		return h.portal
	}
	return dbPortal{q: h.queries, pub: h.auditPub}
}

// How many portal consoles may be open: each is a vncproxy process on a node, and a
// portal token is cheap to mint.
const (
	portalConsolesPerMachine = 2 // one person, one machine
	portalConsolesPerUser    = 4
	portalConsolesPerNode    = 4  // one machine, all its people
	portalOpensPerMinute     = 30 // one person, one machine: a member cannot spend the owner's
	// portalMachineOpensPerMinute still bounds a machine's opens, whoever its people are:
	// a few people's share, so no one person reaches it alone.
	portalMachineOpensPerMinute = 4 * portalOpensPerMinute
	// portalSlotLife is how long an open socket's entry counts without being refreshed:
	// the 5 s watcher tick refreshes it, so an entry whose process died ends by itself.
	portalSlotLife = 30 * time.Second
	// portalSlotKeyTTL removes a set nobody has touched, so Redis keeps no dead keys. Every
	// refresh renews it, so a set outlives its open consoles by a little.
	portalSlotKeyTTL = 2 * time.Minute
)

// errPortalTooMany says a portal console would pass one of the caps.
var errPortalTooMany = errors.New("too many portal consoles open")

// portalSlots is one open portal console's entries in Redis: a member of three sorted
// sets (the person's consoles on the machine, the person's, the machine's), scored with
// the time it stops counting. Entries are pruned by score, never trusted to be released.
type portalSlots struct {
	rdb    *redis.Client
	keys   []string
	member string
	once   sync.Once
}

// acquirePortalSlots adds an entry for a console of userID on machineID and refuses it
// past the caps (and past portalOpensPerMinute opens of the machine by the person, or
// portalMachineOpensPerMinute by all its people). It fails closed when Redis is missing
// or does not answer.
func acquirePortalSlots(ctx context.Context, rdb *redis.Client, userID, machineID uuid.UUID) (*portalSlots, error) {
	if rdb == nil {
		return nil, errors.New("no Redis to count portal consoles")
	}
	ctx, cancel := context.WithTimeout(ctx, credentialCheckTimeout)
	defer cancel()
	now := time.Now()

	// The person's first: an open past their own cap spends nothing of the machine's.
	minute := strconv.FormatInt(now.Unix()/60, 10)
	for _, c := range []struct {
		key   string
		limit int64
	}{
		{"portal-console:opens:um:" + userID.String() + ":" + machineID.String() + ":" + minute, portalOpensPerMinute},
		{"portal-console:opens:machine:" + machineID.String() + ":" + minute, portalMachineOpensPerMinute},
	} {
		n, err := rdb.Incr(ctx, c.key).Result()
		if err != nil {
			return nil, fmt.Errorf("count the opens: %w", err)
		}
		rdb.Expire(ctx, c.key, 2*time.Minute)
		if n > c.limit {
			return nil, errPortalTooMany
		}
	}

	s := &portalSlots{rdb: rdb, member: uuid.NewString(), keys: []string{
		"portal-console:open:um:" + userID.String() + ":" + machineID.String(),
		"portal-console:open:user:" + userID.String(),
		"portal-console:open:machine:" + machineID.String(),
	}}
	caps := []int64{portalConsolesPerMachine, portalConsolesPerUser, portalConsolesPerNode}
	pipe := rdb.Pipeline()
	for _, k := range s.keys {
		pipe.ZRemRangeByScore(ctx, k, "-inf", strconv.FormatInt(now.Unix(), 10))
		pipe.ZAdd(ctx, k, redis.Z{Score: float64(now.Add(portalSlotLife).Unix()), Member: s.member})
	}
	counts := make([]*redis.IntCmd, len(s.keys))
	for i, k := range s.keys {
		counts[i] = pipe.ZCard(ctx, k)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		s.release()
		return nil, fmt.Errorf("count the consoles: %w", err)
	}
	for i, c := range counts {
		if c.Val() > caps[i] {
			s.release()
			return nil, errPortalTooMany
		}
	}
	// Only an admitted open touches the TTL: a refused one must not keep a set alive.
	ttl := rdb.Pipeline()
	for _, k := range s.keys {
		ttl.Expire(ctx, k, portalSlotKeyTTL)
	}
	if _, err := ttl.Exec(ctx); err != nil {
		s.release()
		return nil, fmt.Errorf("set the consoles' expiry: %w", err)
	}
	return s, nil
}

// errPortalEntryGone says the console's entry is no longer in a set (pruned or expired):
// it is not put back, which would let it pass a cap, and the console is closed.
var errPortalEntryGone = errors.New("the portal console's entry is gone")

// refresh moves the entry's score on and renews the sets' expiry, so it keeps counting
// while its socket is open. It only updates an entry that is there (ZADD XX); one that is
// gone is errPortalEntryGone. On a context of its own, whatever the check before it used.
func (s *portalSlots) refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), credentialCheckTimeout)
	defer cancel()
	pipe := s.rdb.Pipeline()
	score := float64(time.Now().Add(portalSlotLife).Unix())
	scores := make([]*redis.FloatCmd, len(s.keys))
	for i, k := range s.keys {
		pipe.ZAddXX(ctx, k, redis.Z{Score: score, Member: s.member})
		scores[i] = pipe.ZScore(ctx, k, s.member)
		pipe.Expire(ctx, k, portalSlotKeyTTL)
	}
	if _, err := pipe.Exec(ctx); err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("refresh the console's entry: %w", err)
	}
	for _, c := range scores {
		if errors.Is(c.Err(), redis.Nil) {
			return errPortalEntryGone
		}
		if c.Err() != nil {
			return fmt.Errorf("refresh the console's entry: %w", c.Err())
		}
	}
	return nil
}

// release removes the entry. Once, and on a context of its own; if it fails, the entry
// ends by itself within portalSlotLife.
func (s *portalSlots) release() {
	s.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), credentialCheckTimeout)
		defer cancel()
		for _, k := range s.keys {
			_ = s.rdb.ZRem(ctx, k, s.member).Err()
		}
	})
}
