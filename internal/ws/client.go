package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gofiber/contrib/v3/websocket"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/auth"
)

// PermissionChecker resolves "does this user have <action>:<resource>
// at the given scope". Injected into each Client at construction time
// so the WS package doesn't depend on a concrete RBAC engine type and
// the subscribe-time check is testable without spinning up the real
// engine. In production, NewServer wires this from
// `*auth.RBACEngine.HasPermission`. In tests, pass a closure.
type PermissionChecker func(
	ctx context.Context,
	userID uuid.UUID,
	action, resource, scopeType string,
	scopeID uuid.UUID,
) (bool, error)

const (
	// Maximum message size allowed from peer.
	maxMessageSize = 4096

	// Time allowed to write a message to the peer.
	writeWait = 10 * time.Second

	// Maximum time spent on a single subscribe-time RBAC check. The
	// engine reads from Redis (cached) or falls back to Postgres; both
	// should resolve in single-digit ms in normal operation.
	subscribeAuthTimeout = 3 * time.Second
)

// Client represents a single WebSocket connection.
type Client struct {
	id        string
	conn      *websocket.Conn
	hub       *Hub
	send      chan []byte
	closing   chan struct{} // closed by closeSend to signal the writer to exit
	done      chan struct{} // closed when writePump exits
	closeOnce sync.Once
	logger    *slog.Logger

	// closeMu guards closeCode and closeReason: the Close writePump sends when it
	// is told to stop, set by closeWith. Zero sends a bare Close.
	closeMu     sync.Mutex
	closeCode   int
	closeReason string

	pingInterval time.Duration
	pongTimeout  time.Duration

	// userID identifies the authenticated user behind this connection.
	// Set at construction time from the JWT validated by authMiddleware.
	// Used for the subscribe-time RBAC check.
	userID uuid.UUID

	// checkPermission resolves "can this user view this specific cluster"
	// per-subscribe. May be nil in test setups that exercise non-RBAC
	// paths; in production NewServer always populates it from the API
	// server's RBAC engine. When nil, cluster channel subscribes fail
	// closed — there is no synthetic-admin fallback (that path was
	// removed in 5.1 along with the handlers' requireAdmin fallback).
	checkPermission PermissionChecker

	// subMu guards subs: the channels this client is subscribed to, each with
	// the generation it was subscribed at, which recheckSubscriptions re-checks.
	// It is held across each hub Subscribe/Unsubscribe send, so the hub applies
	// them in the order the records changed.
	subMu  sync.Mutex
	subs   map[string]uint64
	subGen uint64

	// loadPermissions loads the user's permissions once per re-check
	// (recheckSubscriptions). Server.handleWS sets it; nil fails the re-check.
	loadPermissions PermissionLoader

	// portal, set on a /ws/portal socket, decides its channels instead of RBAC: only
	// the person's own portal rooms exist for it (portal_socket.go). RBAC is never
	// consulted for such a socket, and its staff channels are not even valid names.
	portal *portalPolicy
}

// PermissionLoader loads every permission a user holds, as
// auth.RBACEngine.LoadUserPermissions does, to be asked many times in memory.
type PermissionLoader func(ctx context.Context, userID uuid.UUID) (*auth.UserPermissions, error)

// maxSubscriptions caps one client's subscriptions; each is re-checked on every
// tick, and a channel can name any cluster id.
const maxSubscriptions = 256

// closeSend signals the writer to exit. Idempotent.
//
// The send channel itself is never closed — closing it would race with any
// goroutine that holds a reference to the client (e.g. handleWS sending the
// welcome message, or readPump dispatching an error response) and is
// concurrently calling trySend. Instead, closing `closing` tells writePump to
// stop and trySend to drop the message; the send buffer is GC'd with the
// Client.
func (c *Client) closeSend() {
	c.closeOnce.Do(func() {
		close(c.closing)
	})
}

// closeWith tells the writer to close the socket with code and reason — the
// credential watcher's end (Server.handleWS). Idempotent, as closeSend is.
func (c *Client) closeWith(code int, reason string) {
	c.closeMu.Lock()
	if c.closeCode == 0 {
		c.closeCode, c.closeReason = code, reason
	}
	c.closeMu.Unlock()
	c.closeSend()
}

// closeFrame is the payload of the Close writePump sends when it is told to stop.
func (c *Client) closeFrame() []byte {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closeCode == 0 {
		return nil
	}
	return websocket.FormatCloseMessage(c.closeCode, c.closeReason)
}

// NewClient creates a new WebSocket client.
//
// `userID` and `checkPermission` are required for cross-tenant
// subscription safety (security review H1): without them, any
// authenticated user could subscribe to any cluster's metric / event /
// alert channel just by knowing the cluster UUID. Tests that don't
// exercise the subscribe gate may pass nil — cluster channels then
// fail closed (a server-side warning is logged on each attempt).
func NewClient(
	id string,
	conn *websocket.Conn,
	hub *Hub,
	logger *slog.Logger,
	pingInterval, pongTimeout time.Duration,
	userID uuid.UUID,
	checkPermission PermissionChecker,
) *Client {
	return &Client{
		id:              id,
		conn:            conn,
		hub:             hub,
		send:            make(chan []byte, clientSendBuffer),
		closing:         make(chan struct{}),
		done:            make(chan struct{}),
		logger:          logger,
		pingInterval:    pingInterval,
		pongTimeout:     pongTimeout,
		userID:          userID,
		checkPermission: checkPermission,
		subs:            make(map[string]uint64),
	}
}

// readPump reads messages from the WebSocket and dispatches them.
func (c *Client) readPump() {
	defer func() {
		c.hub.Unregister(c)
		c.conn.Close()
	}()

	c.conn.SetReadLimit(maxMessageSize)
	if err := c.conn.SetReadDeadline(time.Now().Add(c.pongTimeout)); err != nil {
		c.logger.Error("failed to set read deadline", "client", c.id, "error", err)
		return
	}
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(c.pongTimeout))
	})

	for {
		_, message, err := c.conn.ReadMessage()
		if err != nil {
			// 1005 is a close with no code, which is what a page's plain close() sends.
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure, websocket.CloseNoStatusReceived) {
				c.logger.Warn("unexpected close", "client", c.id, "error", err)
			}
			return
		}

		var msg IncomingMessage
		if err := json.Unmarshal(message, &msg); err != nil {
			c.trySend(newErrorMsg("invalid JSON"))
			continue
		}

		c.handleMessage(msg)
	}
}

// writePump writes messages from the send channel to the WebSocket.
func (c *Client) writePump() {
	ticker := time.NewTicker(c.pingInterval)
	defer func() {
		ticker.Stop()
		c.conn.Close()
		close(c.done)
	}()

	for {
		select {
		case <-c.closing:
			// Hub asked us to shut down (or the connection's readPump exited
			// and the hub unregistered us). Send a graceful close frame and
			// exit. Any buffered messages in c.send are discarded.
			_ = c.conn.WriteControl(websocket.CloseMessage, c.closeFrame(), time.Now().Add(writeWait))
			return

		case message := <-c.send:
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, message); err != nil {
				return
			}

		case <-ticker.C:
			if err := c.conn.SetWriteDeadline(time.Now().Add(writeWait)); err != nil {
				return
			}
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// handleMessage processes a parsed incoming message.
func (c *Client) handleMessage(msg IncomingMessage) {
	switch msg.Type {
	case MsgTypePing:
		c.trySend(newPongMsg())

	case MsgTypeSubscribe:
		if c.portal != nil {
			c.subscribePortal(msg.Channels)
			return
		}
		for _, ch := range msg.Channels {
			if !ValidateChannel(ch) {
				c.trySend(newErrorMsg("invalid channel format"))
				continue
			}
			if !c.canSubscribe(ch) {
				// Generic error message — don't reveal whether the
				// cluster exists, just that this user can't subscribe.
				// The actual reason (no view:cluster, RBAC engine
				// errored, etc.) is logged server-side only.
				c.trySend(newErrorMsg("forbidden"))
				continue
			}
			c.subMu.Lock()
			if _, already := c.subs[ch]; !already && len(c.subs) >= maxSubscriptions {
				c.subMu.Unlock()
				c.trySend(newErrorMsg("too many subscriptions"))
				continue
			}
			c.subGen++
			c.subs[ch] = c.subGen
			c.hub.Subscribe(c, ch)
			c.subMu.Unlock()
		}

	case MsgTypeUnsubscribe:
		for _, ch := range msg.Channels {
			c.subMu.Lock()
			delete(c.subs, ch)
			c.hub.Unsubscribe(c, ch)
			c.subMu.Unlock()
		}

	default:
		c.trySend(newErrorMsg("unknown message type"))
	}
}

// subscribePortal is a portal socket's subscribe. Everything that needs no lookup is
// decided first: a frame naming more channels than a socket may hold, or one over the
// socket's frame budget, closes it (1008); a name that is no portal channel is
// invalid; another person's channel is refused; one already held is left as it is.
// What remains costs one lookup for the whole frame (portalPolicy.allowed); a lookup
// that fails refuses nothing, and the page asks again.
func (c *Client) subscribePortal(channels []string) {
	if len(channels) > maxPortalSubscriptions || !c.portal.budget.take(time.Now()) {
		c.closeWith(websocket.ClosePolicyViolation, "too many subscribe requests")
		return
	}
	var ask []string
	for _, ch := range channels {
		pc, ok := parsePortalChannel(ch)
		if !ok {
			c.trySend(newErrorMsg("invalid channel format"))
			continue
		}
		if pc.user != c.portal.userID {
			c.trySend(newForbiddenChannelMsg(ch))
			continue
		}
		c.subMu.Lock()
		_, held := c.subs[ch]
		c.subMu.Unlock()
		if !held {
			ask = append(ask, ch)
		}
	}
	if len(ask) == 0 {
		return
	}
	allowed, err := c.portal.allowed(ask)
	if err != nil {
		// Not a refusal: the page keeps the channels unconfirmed and asks again.
		c.trySend(newErrorMsg("subscribe check failed"))
		return
	}
	for _, ch := range ask {
		if !allowed[ch] {
			c.trySend(newForbiddenChannelMsg(ch))
			continue
		}
		c.subMu.Lock()
		if _, already := c.subs[ch]; !already && len(c.subs) >= maxPortalSubscriptions {
			c.subMu.Unlock()
			c.trySend(newErrorMsg("too many subscriptions"))
			continue
		}
		c.subGen++
		c.subs[ch] = c.subGen
		c.hub.Subscribe(c, ch)
		c.subMu.Unlock()
	}
}

// channelGrant is the permission a subscription to a channel needs.
type channelGrant struct {
	action, resource, scopeType string
	scopeID                     uuid.UUID
	// anyPermission: the channel needs no particular permission, only that the
	// user holds one at any scope (an account with no staff role gets nothing).
	anyPermission bool
}

// grantFor says what a subscription to channel needs (security review H1): a
// grant, or refusal outright (ok false). No channel is open to everyone.
//
// Cluster-scoped channels (`cluster:<uuid>:metrics|alerts|events`) require
// `view:cluster` on that specific cluster. Without this gate, any
// authenticated user could subscribe to any cluster whose UUID they can guess
// and stream live metrics, events and alerts — a cross-tenant disclosure.
// cluster:<uuid>:audit carries the cluster's audit entries, so it takes
// view:audit on that cluster — mirroring AuditHandler.List, which filters
// rows through accessibleClusters(c, "view", "audit").
//
// `system:audit` requires global `view:audit`: it carries the audit entries for
// non-cluster administrative actions, naming the user whose password changed,
// the setting that was written, the role that was granted.
//
// `system:events` needs only that the user holds some permission at any scope.
// It carries operational events with no audit-style subject — task updates,
// report completion, PBS changes — so a narrower grant would cut the task feed
// for roles that legitimately cannot read the audit log; but an account with no
// permission at all (a portal user) gets nothing of the backend.
//
// Non-cluster channels are an allow-list, never a default-allow: a channel added
// to channelPattern later must be classified here deliberately. Defaulting to
// allow is exactly how system:events came to be ungated in the first place.
func grantFor(channel string) (g channelGrant, ok bool) {
	clusterID, isCluster := ChannelClusterID(channel)
	if !isCluster {
		switch channel {
		case SystemEventsChannel:
			return channelGrant{anyPermission: true}, true
		case SystemAuditChannel:
			return channelGrant{action: "view", resource: "audit", scopeType: "global", scopeID: uuid.Nil}, true
		}
		return channelGrant{}, false
	}
	clusterUUID, err := uuid.Parse(clusterID)
	if err != nil {
		// Should be caught by ValidateChannel already, but be defensive.
		return channelGrant{}, false
	}
	resource := "cluster"
	if ChannelKind(channel) == AuditChannelKind {
		resource = "audit"
	}
	return channelGrant{action: "view", resource: resource, scopeType: "cluster", scopeID: clusterUUID}, true
}

// canSubscribe enforces the subscribe-time RBAC check (grantFor).
//
// If the RBAC engine is nil (test fixtures only — production main.go always
// wires it), gated subscribes fail CLOSED. This is the 5.1-aligned behaviour:
// there is no synthetic-admin fallback in either the HTTP or WS path. A
// server with a missing engine in production is a misconfiguration that must
// surface loudly. An engine error fails closed too: a transient RBAC failure
// must not open a stream.
func (c *Client) canSubscribe(channel string) bool {
	g, ok := grantFor(channel)
	switch {
	case !ok:
		c.logger.Warn("ws subscribe: unclassified or invalid channel, denying",
			"client", c.id,
			"channel", channel,
		)
		return false
	case g.anyPermission:
		return c.holdsAnyPermission(channel)
	case c.checkPermission == nil:
		c.logger.Warn("ws subscribe: no permission checker, denying channel",
			"client", c.id,
			"channel", channel,
		)
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), subscribeAuthTimeout)
	defer cancel()

	allowed, err := c.checkPermission(ctx, c.userID, g.action, g.resource, g.scopeType, g.scopeID)
	if err != nil {
		c.logger.Warn("ws subscribe: rbac check errored",
			"client", c.id,
			"user_id", c.userID,
			"channel", channel,
			"error", err,
		)
		return false
	}
	if !allowed {
		c.logger.Info("ws subscribe: forbidden",
			"client", c.id,
			"user_id", c.userID,
			"channel", channel,
			"required", g.action+":"+g.resource,
		)
	}
	return allowed
}

// holdsAnyPermission is the subscribe-time check of a channel that needs only some
// permission: it fails closed with no loader and on a load error.
func (c *Client) holdsAnyPermission(channel string) bool {
	if c.loadPermissions == nil {
		c.logger.Warn("ws subscribe: no permission loader, denying channel",
			"client", c.id, "channel", channel)
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), subscribeAuthTimeout)
	defer cancel()
	perms, err := c.loadPermissions(ctx, c.userID)
	if err != nil {
		c.logger.Warn("ws subscribe: rbac load errored",
			"client", c.id, "user_id", c.userID, "channel", channel, "error", err)
		return false
	}
	if !perms.Any() {
		c.logger.Info("ws subscribe: forbidden",
			"client", c.id, "user_id", c.userID, "channel", channel, "required", "any permission")
		return false
	}
	return true
}

// recheckSubscriptions asks again, for every channel this client is subscribed
// to, whether it may still be, and drops each it may not, telling the client
// with a "forbidden" error naming the channel. The hub's credential watcher calls
// it on each tick (Server.handleWS), so a revoked grant stops the stream within
// a tick of RBAC seeing it. The user's permissions are loaded once per tick,
// whatever the number of subscriptions, and not at all when there are none. A load
// that fails drops nothing: it is returned, and the watcher counts it as it
// counts a failed liveness check. It answers true when it could look, as the
// watcher's permission check.
func (c *Client) recheckSubscriptions(ctx context.Context) (bool, error) {
	c.subMu.Lock()
	snapshot := make(map[string]uint64, len(c.subs))
	for ch, gen := range c.subs {
		snapshot[ch] = gen
	}
	c.subMu.Unlock()

	drop, err := c.channelsToDrop(ctx, snapshot)
	if err != nil {
		return false, err
	}

	c.subMu.Lock()
	defer c.subMu.Unlock()
	for _, ch := range drop {
		// A channel subscribed again since the snapshot passed a newer check.
		if c.subs[ch] != snapshot[ch] {
			continue
		}
		delete(c.subs, ch)
		c.hub.Unsubscribe(c, ch)
		c.trySend(newForbiddenChannelMsg(ch))
		c.logger.Info("ws: dropped a subscription its user may no longer hold",
			"client", c.id, "user_id", c.userID, "channel", ch)
	}
	return true, nil
}

// channelsToDrop is the channels of snapshot this client may no longer hold: the
// portal's re-check for a portal socket, else one RBAC permission load for them all.
// An error drops nothing.
func (c *Client) channelsToDrop(ctx context.Context, snapshot map[string]uint64) ([]string, error) {
	if c.portal != nil {
		held := make([]string, 0, len(snapshot))
		for ch := range snapshot {
			held = append(held, ch)
		}
		return c.portal.recheck(ctx, held)
	}
	var perms *auth.UserPermissions
	var drop []string
	for ch := range snapshot {
		g, ok := grantFor(ch)
		if ok && perms == nil {
			if c.loadPermissions == nil {
				return nil, errors.New("no permission loader configured")
			}
			var err error
			if perms, err = c.loadPermissions(ctx, c.userID); err != nil {
				return nil, fmt.Errorf("re-checking subscriptions: %w", err)
			}
		}
		if !ok || !grantHeld(perms, g) {
			drop = append(drop, ch)
		}
	}
	return drop, nil
}

// grantHeld reports whether perms satisfy g.
func grantHeld(perms *auth.UserPermissions, g channelGrant) bool {
	if g.anyPermission {
		return perms.Any()
	}
	return perms.Has(g.action, g.resource, g.scopeType, g.scopeID)
}

// trySend performs a non-blocking send to the client's send channel.
//
// The `closing` case prevents a race against closeSend: if the client is
// shutting down, the send is dropped instead of going into a buffer no one
// will drain. Because c.send is never closed (see closeSend), there is no
// possibility of a send-on-closed-channel panic here.
func (c *Client) trySend(data []byte) {
	select {
	case <-c.closing:
		// Client is shutting down; drop the message.
	case c.send <- data:
	default:
		// Buffer full — message dropped. The hub will evict if needed.
	}
}
