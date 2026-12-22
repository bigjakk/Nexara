package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	gorillaWs "github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"

	fiberWs "github.com/gofiber/contrib/v3/websocket"
	"github.com/google/uuid"
)

// VNCHandler manages VNC proxy connections for graphical VM consoles.
type VNCHandler struct {
	queries       *db.Queries
	encryptionKey string
	cache         *proxmox.ClientCache // nil-safe; falls back to per-call construction
	jwt           *auth.JWTService
	logger        *slog.Logger
	// checkEvery is how often an open console re-checks its credential
	// (console_credential.go); tests shorten it.
	checkEvery time.Duration
	// checkPermission re-checks, on the same tick, that the user still holds the
	// console permission (consoleAllowed). NewServer sets it; nil fails closed.
	checkPermission PermissionChecker
	// portal answers a portal console's access (portalAccess); nil reads the database,
	// whose Load writes its detach audit row through auditPub (NewServer sets it).
	portal   portalAccess
	auditPub audit.Publisher
	// rdb holds the portal consoles' open-socket counters; NewServer sets it. nil refuses
	// every portal console (portalSlots).
	rdb *redis.Client
}

// NewVNCHandler creates a new VNCHandler.
func NewVNCHandler(queries *db.Queries, encryptionKey string, jwt *auth.JWTService, logger *slog.Logger) *VNCHandler {
	return &VNCHandler{
		queries:       queries,
		encryptionKey: encryptionKey,
		jwt:           jwt,
		logger:        logger,
		checkEvery:    credentialCheckEvery,
	}
}

// SetProxmoxCache wires a shared cache into the handler. Called from
// cmd/nexara/main.go after construction.
func (h *VNCHandler) SetProxmoxCache(cache *proxmox.ClientCache) {
	h.cache = cache
}

// vncTarget is the guest a VNC console opens and what holds it open: resolved
// from the scope's own fields, or, for a portal scope, at open from the portal.
type vncTarget struct {
	clusterID  uuid.UUID
	node       string
	vmid       int
	guestType  string // "qemu" or "lxc"
	live       liveCheck
	allowed    liveCheck
	portal     bool // allowed is the portal re-check, asked once more before the console is announced
	userID     uuid.UUID
	machineID  uuid.UUID
	clientIP   string       // of a portal console: its rows are written once the request is gone
	slots      *portalSlots // the portal console's entries in the open-console sets
	logger     *slog.Logger
	credLogger *slog.Logger
}

// HandleVNC proxies a browser noVNC session to Proxmox via the vncwebsocket endpoint.
// The flow matches ProxCenter's approach: connect to vncwebsocket with the ticket
// in the URL query params, then bidirectionally forward all WebSocket messages.
func (h *VNCHandler) HandleVNC(conn *fiberWs.Conn) {
	// Cap any single browser→backend frame; see MaxBrowserConsoleMessageBytes.
	conn.SetReadLimit(MaxBrowserConsoleMessageBytes)

	// Close the browser socket on every return; see closeBrowserSocket.
	defer closeBrowserSocket(conn)

	// From the validated scope, not the query — for the reason HandleConsole
	// gives: the gate checks the first copy of a repeated key and conn.Query
	// holds the last. That includes the guest kind below, which a duplicate
	// ?type=lxc used to flip from the VM the token named to a container
	// sharing its VMID.
	scope, _ := conn.Locals(consoleScopeLocal).(*auth.ConsoleScope)
	if scope == nil {
		h.writeError(conn, "console scope missing")
		return
	}
	var t vncTarget
	var ok bool
	if scope.PortalMachineID != "" {
		t, ok = h.portalTarget(conn, scope)
	} else {
		t, ok = h.scopeTarget(conn, scope)
	}
	if !ok {
		return
	}
	if t.slots != nil {
		defer t.slots.release()
	}
	h.relay(conn, t)
}

// scopeTarget is the target a staff console token names: the cluster, node and
// VMID of its scope.
func (h *VNCHandler) scopeTarget(conn *fiberWs.Conn, scope *auth.ConsoleScope) (vncTarget, bool) {
	clusterIDStr := scope.ClusterID
	node := scope.Node
	vmidStr := strconv.Itoa(scope.VMID)

	logger := h.logger.With(
		"cluster_id", clusterIDStr,
		"node", node,
		"vmid", vmidStr,
	)

	clusterID, err := uuid.Parse(clusterIDStr)
	if err != nil {
		h.writeError(conn, "invalid cluster_id")
		return vncTarget{}, false
	}

	if node == "" {
		h.writeError(conn, "node is required")
		return vncTarget{}, false
	}

	vmid, err := strconv.Atoi(vmidStr)
	if err != nil {
		h.writeError(conn, "invalid vmid")
		return vncTarget{}, false
	}

	// The guest kind is the scope's, and only the two VNC types name one. Any
	// other type is refused rather than read as a VM, before anything is
	// looked up.
	var guestType string
	switch scope.Type {
	case "vm_vnc":
		guestType = "qemu"
	case "ct_vnc":
		guestType = "lxc"
	default:
		h.writeError(conn, "invalid console type")
		return vncTarget{}, false
	}

	userID, live, credLogger, admitted := admitCredential(conn, h.queries, logger)
	if !admitted {
		return vncTarget{}, false
	}
	logger = logger.With("user_id", userID)
	if !stillAllowed(conn, consolePermitted(h.checkPermission, userID, scope), credLogger, func() {
		auditConsolePermissionRefusal(h.queries, h.auditPub, h.rdb, credLogger, userID, scope, conn.IP())
	}) {
		return vncTarget{}, false
	}
	return vncTarget{
		clusterID: clusterID, node: node, vmid: vmid, guestType: guestType, live: live,
		allowed: consoleAllowed(h.checkPermission, h.queries, userID, scope), logger: logger, credLogger: credLogger,
	}, true
}

// portalTarget resolves a portal console's guest at open, only through the
// portal's access check (portal.Load, then Guest: available only): the token
// names the machine and nothing else. Access that is gone closes with 3003.
func (h *VNCHandler) portalTarget(conn *fiberWs.Conn, scope *auth.ConsoleScope) (vncTarget, bool) {
	logger := h.logger.With("portal_machine_id", scope.PortalMachineID)
	machineID, err := uuid.Parse(scope.PortalMachineID)
	if err != nil {
		h.writeError(conn, "invalid portal machine")
		return vncTarget{}, false
	}
	userID, live, credLogger, admitted := admitCredential(conn, h.queries, logger)
	if !admitted {
		return vncTarget{}, false
	}
	logger = logger.With("user_id", userID)
	p := h.portalAccess()
	ctx, cancel := context.WithTimeout(context.Background(), portalResolveTimeout)
	defer cancel()
	g, err := portalGuest(ctx, p, userID, machineID, scope.Type)
	switch {
	case errors.Is(err, errPortalRefused):
		credLogger.Info("console: refusing a portal console, as the access is gone")
		h.auditPortalRefusal(userID, machineID, scope.Type, conn.IP(), pgtype.UUID{}, audit.ConsoleRefusedAccess)
		writeAccessRemoved(conn)
		return vncTarget{}, false
	case err != nil:
		credLogger.Warn("console: could not check a portal console's access; refusing it", "error", err)
		writeRefusal(conn, checkFailedReason)
		return vncTarget{}, false
	}
	node, err := p.NodeName(ctx, g.NodeID)
	if err != nil || node == "" {
		credLogger.Warn("console: could not look up a portal console's node", "error", err)
		h.writeError(conn, "failed to look up the machine")
		return vncTarget{}, false
	}
	slots, err := acquirePortalSlots(ctx, h.rdb, userID, machineID)
	switch {
	case errors.Is(err, errPortalTooMany):
		h.auditPortalRefusal(userID, machineID, scope.Type, conn.IP(), pgtype.UUID{Bytes: g.ClusterID, Valid: true}, audit.ConsoleRefusedLimit)
		credLogger.Info("console: refusing a portal console, as too many are open")
		h.writeErrorCode(conn, "too_many_consoles", "Too many consoles are open. Close one and try again.")
		return vncTarget{}, false
	case err != nil:
		credLogger.Warn("console: could not count a portal person's consoles; refusing it", "error", err)
		writeRefusal(conn, checkFailedReason)
		return vncTarget{}, false
	}
	logger = logger.With("cluster_id", g.ClusterID, "node", node, "vmid", g.Vmid)
	allowed := portalConsoleAllowed(p, userID, machineID, scope.Type, g.ClusterID, g.Vmid)
	// The watcher's tick that finds the access held also keeps the entry counting.
	counted := func(ctx context.Context) (bool, error) {
		if ok, err := allowed(ctx); err != nil || !ok {
			return ok, err
		}
		switch err := slots.refresh(ctx); {
		case errors.Is(err, errPortalEntryGone):
			// Never re-counted over a cap; access still stands, so not "removed".
			return false, &endCheck{code: gorillaWs.CloseInternalServerErr, reason: slotLostReason}
		default:
			return err == nil, err
		}
	}
	return vncTarget{userID: userID, machineID: machineID, clientIP: conn.IP(), slots: slots,
		clusterID: g.ClusterID, node: node, vmid: int(g.Vmid), guestType: g.Type, live: live,
		allowed: counted, portal: true,
		logger: logger, credLogger: credLogger.With("cluster_id", g.ClusterID, "vmid", g.Vmid),
	}, true
}

// relay opens the target's vncproxy and relays it to the browser until either
// side ends or the console's credential or access does.
func (h *VNCHandler) relay(conn *fiberWs.Conn, t vncTarget) {
	clusterID, node, vmid, guestType := t.clusterID, t.node, t.vmid, t.guestType
	logger, live, credLogger := t.logger, t.live, t.credLogger

	ctx := context.Background()

	// Look up cluster and create Proxmox client.
	cluster, err := h.queries.GetCluster(ctx, clusterID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			h.relayError(conn, t, "cluster not found")
		} else {
			h.relayError(conn, t, "failed to look up cluster")
		}
		return
	}

	pxClient, err := h.proxmoxClientFor(ctx, clusterID, cluster)
	if err != nil {
		h.relayError(conn, t, err.Error())
		return
	}

	// Request VNC proxy ticket — support both QEMU VMs and LXC containers.
	var vncResp *proxmox.TermProxyResponse
	var vncPath string
	switch guestType {
	case "lxc":
		vncResp, err = pxClient.CTVNCProxy(ctx, node, vmid)
		vncPath = "lxc/" + strconv.Itoa(vmid)
	default:
		vncResp, err = pxClient.VMVNCProxy(ctx, node, vmid)
		vncPath = "qemu/" + strconv.Itoa(vmid)
	}
	if err != nil {
		// Logged through RedactConsoleError, with no ticket yet: see there for
		// what a refused ticket request's error can carry. Whether the guest
		// is off is still read from the error as it came back.
		logger.Error("vncproxy request failed", "error", pxClient.RedactConsoleError(err, ""))
		if proxmox.IsGuestNotRunningError(err) {
			// Tell the browser the guest is powered off so it can park the
			// console instead of reconnect-looping against a dead guest.
			h.writeErrorCode(conn, "guest_not_running", "guest is not running")
		} else {
			h.relayError(conn, t, "failed to create VNC session")
		}
		return
	}

	// Connect to Proxmox vncwebsocket endpoint (ticket in URL query params).
	pxConn, err := pxClient.DialVNCWebSocket(ctx, node, vncResp.Ticket, int(vncResp.Port), vncPath)
	if err != nil {
		logger.Error("dial VNC websocket failed", "error", err)
		h.relayError(conn, t, "failed to connect to VNC")
		return
	}
	defer pxConn.Close()

	logger.Info("VNC session established")

	// Send connected status with the password noVNC's RFB auth needs.
	//
	// Current qemu-server and pve-container generate an eight-character VNC
	// password whenever websocket=1, which the vncproxy calls always send,
	// return it as "password", and put it in front of the ticket too, for
	// clients that still send the whole ticket (src/PVE/API2/Qemu.pm and
	// src/PVE/API2/LXC.pm, vncproxy; the prefix is marked FIXME for a major
	// release). The password is all RFB authentication checks, so the browser
	// is sent that and not the ticket. A PVE that returns no password predates
	// that change (qemu-server 282ec11d): there the ticket itself was the VNC
	// password, so it is what is sent.
	password := vncResp.Password
	if password == "" {
		password = vncResp.Ticket
	}
	if !stillLive(conn, live, credLogger) {
		return
	}
	if t.portal {
		// The password goes to the browser next: ask once more, not after the first tick.
		held, err := askBounded(ctx, t.allowed)
		switch {
		case err != nil:
			credLogger.Warn("console: could not check a portal console's access; refusing it", "error", err)
			writeRefusal(conn, checkFailedReason)
			return
		case !held:
			h.auditPortalRefusal(t.userID, t.machineID, portalScopeType(t.guestType), t.clientIP, pgtype.UUID{Bytes: t.clusterID, Valid: true}, audit.ConsoleRefusedAccess)
			writeAccessRemoved(conn)
			return
		}
	}
	if t.portal {
		h.auditPortal(t, "portal_console_opened")
	}
	connectedMsg := `{"type":"connected","password":` + strconv.Quote(password) + `}`
	_ = conn.WriteMessage(fiberWs.TextMessage, []byte(connectedMsg))

	watch := watchRelay(live, t.allowed, h.checkEvery, conn, pxConn, credLogger)
	defer watch.stop()

	// A portal console's desktop name never reaches the browser: see rfbNameFilter.
	var names *rfbNameFilter
	if t.portal {
		names = &rfbNameFilter{}
	}

	// Bidirectional proxy: browser WebSocket ↔ Proxmox WebSocket.
	var wg sync.WaitGroup
	wg.Add(2)

	// Browser → Proxmox: forward all messages.
	go func() {
		defer wg.Done()
		defer closeRelayLeg(pxConn, gorillaWs.CloseNormalClosure, "")
		for {
			msgType, msg, readErr := conn.ReadMessage()
			if readErr != nil {
				return
			}
			if names != nil {
				if err := names.fromClient(msg); err != nil {
					logger.Warn("console: ending a portal console over its RFB handshake", "error", err)
					return
				}
			}
			if writeErr := pxConn.WriteMessage(msgType, msg); writeErr != nil {
				return
			}
		}
	}()

	// Proxmox → Browser: forward all messages.
	go func() {
		defer wg.Done()
		defer func() {
			code, reason := watch.browserClose()
			closeRelayLeg(conn, code, reason)
		}()
		for {
			msgType, msg, readErr := pxConn.ReadMessage()
			if readErr != nil {
				return
			}
			if names != nil {
				var err error
				if msg, err = names.fromServer(msg); err != nil {
					logger.Warn("console: ending a portal console over its RFB handshake", "error", err)
					return
				}
				if len(msg) == 0 {
					continue
				}
			}
			if writeErr := conn.WriteMessage(msgType, msg); writeErr != nil {
				return
			}
		}
	}()

	wg.Wait()
	if t.portal {
		switch code, reason := watch.browserClose(); {
		case code == closeAccessRemoved:
			h.auditPortal(t, "portal_console_access_removed")
		case code == gorillaWs.CloseInternalServerErr && reason == slotLostReason:
			h.auditPortal(t, "portal_console_slot_lost")
		}
	}
	logger.Info("VNC session closed")
}

// portalConsoleFailure is the one message a portal browser gets for a failure on the
// backend's side: no cluster, credential or client detail reaches a customer.
const portalConsoleFailure = "The console is not available right now."

// relayError is writeError for the relay's failures; a portal console's are one fixed message.
func (h *VNCHandler) relayError(conn *fiberWs.Conn, t vncTarget, msg string) {
	if t.portal {
		msg = portalConsoleFailure
	}
	h.writeError(conn, msg)
}

// auditPortal records a portal console's open or its close for lost access, on the guest's
// cluster and VMID so its History shows it. Written on its own bounded context: the
// socket having closed, or the tick's budget having run out, must not lose the row.
func (h *VNCHandler) auditPortal(t vncTarget, action string) {
	details, _ := json.Marshal(map[string]any{
		"vmid": t.vmid, "type": portalScopeType(t.guestType), "via": "portal", "portal_machine_id": t.machineID.String(),
	})
	ctx, cancel := context.WithTimeout(audit.WithClientIP(context.Background(), t.clientIP), portalAuditTimeout)
	defer cancel()
	if err := audit.Write(ctx, h.queries, h.auditPub, db.InsertAuditLogParams{
		ClusterID:    pgtype.UUID{Bytes: t.clusterID, Valid: true},
		UserID:       pgtype.UUID{Bytes: t.userID, Valid: t.userID != uuid.Nil},
		ResourceType: "portal_machine",
		ResourceID:   t.machineID.String(),
		Action:       action,
		Details:      details,
	}); err != nil {
		h.logger.Error("portal console: auditing failed", "action", action, "machine_id", t.machineID, "error", err)
	}
}

// auditPortalRefusal files a portal console the handler refused (its access gone at open or
// before the password, or the caps), as the gate files its own: reason, type, via "portal"
// and the machine, once a minute per user, machine and reason.
func (h *VNCHandler) auditPortalRefusal(userID, machineID uuid.UUID, consoleType, ip string, cluster pgtype.UUID, reason string) {
	ctx, cancel := context.WithTimeout(audit.WithClientIP(context.Background(), ip), portalAuditTimeout)
	defer cancel()
	details, write := audit.PortalConsoleRefusal(ctx, h.rdb, userID, machineID.String(), reason, consoleType)
	if !write {
		return
	}
	if err := audit.Write(ctx, h.queries, h.auditPub, db.InsertAuditLogParams{
		ClusterID:    cluster,
		UserID:       pgtype.UUID{Bytes: userID, Valid: userID != uuid.Nil},
		ResourceType: audit.ConsoleRefusalResource,
		ResourceID:   userID.String(),
		Action:       audit.ConsoleOpenRefused,
		Details:      details,
	}); err != nil {
		h.logger.Error("portal console: auditing a refusal failed", "machine_id", machineID, "error", err)
	}
}

// writeError sends a JSON error message to the browser, then a Close frame.
// It does not close the connection: closeBrowserSocket, which the handler
// defers, does that once the handler returns.
func (h *VNCHandler) writeError(conn *fiberWs.Conn, msg string) {
	errMsg := `{"type":"error","message":` + strconv.Quote(msg) + `}`
	_ = conn.WriteMessage(fiberWs.TextMessage, []byte(errMsg))
	_ = conn.WriteMessage(fiberWs.CloseMessage,
		fiberWs.FormatCloseMessage(fiberWs.CloseInternalServerErr, msg))
}

// writeErrorCode is writeError with a machine-readable code the frontend can
// branch on (e.g. "guest_not_running").
func (h *VNCHandler) writeErrorCode(conn *fiberWs.Conn, code, msg string) {
	errMsg := `{"type":"error","code":` + strconv.Quote(code) + `,"message":` + strconv.Quote(msg) + `}`
	_ = conn.WriteMessage(fiberWs.TextMessage, []byte(errMsg))
	_ = conn.WriteMessage(fiberWs.CloseMessage,
		fiberWs.FormatCloseMessage(fiberWs.CloseInternalServerErr, msg))
}

// proxmoxClientFor returns a Proxmox client backed by the shared cache when
// available; falls back to per-call construction otherwise.
func (h *VNCHandler) proxmoxClientFor(ctx context.Context, clusterID uuid.UUID, cluster db.Cluster) (*proxmox.Client, error) {
	if h.cache != nil {
		client, err := h.cache.Get(ctx, clusterID)
		if err == nil {
			return client, nil
		}
		h.logger.Warn("vnc: proxmox cache get failed, building per-call",
			"cluster_id", clusterID, "error", err)
	}

	tokenSecret, err := crypto.Decrypt(cluster.TokenSecretEncrypted, h.encryptionKey)
	if err != nil {
		return nil, errors.New("failed to decrypt cluster credentials")
	}
	client, err := proxmox.NewClient(proxmox.ClientConfig{
		BaseURL:        cluster.ApiUrl,
		TokenID:        cluster.TokenID,
		TokenSecret:    tokenSecret,
		TLSFingerprint: cluster.TlsFingerprint,
		Timeout:        30 * time.Second,
	})
	if err != nil {
		return nil, errors.New("failed to create Proxmox client")
	}
	return client, nil
}
