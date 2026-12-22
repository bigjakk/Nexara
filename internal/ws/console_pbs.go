package ws

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	fiberWs "github.com/gofiber/contrib/v3/websocket"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsShellNode is PBS's one node, the one its termproxy and vncwebsocket
// routes are under.
const pbsShellNode = "localhost"

// maxPBSRefusalText caps the sentence a PBS refusal repeats to the browser; a
// Close frame's reason holds 123 bytes.
const maxPBSRefusalText = 99

// handlePBSShell opens the shell of the PBS server the validated scope names:
// PBS's termproxy, then the same relay as a node shell. PBS gives an API token
// its login prompt, as PVE does.
func (h *ConsoleHandler) handlePBSShell(conn *fiberWs.Conn, scope *auth.ConsoleScope) {
	logger := h.logger.With("pbs_server_id", scope.PBSServerID, "type", scope.Type)
	pbsID, err := uuid.Parse(scope.PBSServerID)
	if err != nil || scope.Node != pbsShellNode {
		h.writeError(conn, "invalid PBS server")
		return
	}
	userID, live, credLogger, admitted := admitCredential(conn, h.queries, logger)
	if !admitted {
		return
	}
	logger = logger.With("user_id", userID)
	allowed := pbsShellAllowed(h.checkPermission, h.queries, userID, pbsID)
	if !stillAllowed(conn, allowed, credLogger, func() {
		auditConsolePermissionRefusal(h.queries, h.auditPub, h.rdb, credLogger, userID, scope, conn.IP())
	}) {
		return
	}

	ctx := context.Background()
	pbsClient, err := h.pbsClientFor(ctx, pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			h.writeError(conn, "PBS server not found")
		} else {
			logger.Warn("console: no client for the PBS server", "error", err)
			h.writeError(conn, "failed to create console session")
		}
		return
	}

	ticket, err := pbsClient.TermProxy(ctx)
	if err != nil {
		logger.Error("PBS termproxy failed", "error", pbsClient.RedactConsoleError(err, ""))
		// PBS before 4.0.20 refuses a token's termproxy with a 400 (bail!), not a 403.
		var apiErr *proxmox.APIError
		if errors.Is(err, proxmox.ErrForbidden) || (errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest) {
			writePBSRefusal(conn, pbsRefusalReason(pbsClient.RedactConsoleError(err, "")))
		} else {
			h.writeError(conn, "failed to create console session")
		}
		return
	}
	logger.Info("PBS termproxy", "port", int(ticket.Port), "user", ticket.User)

	pxConn, err := pbsClient.DialTerminal(ctx, pbsShellNode, ticket.Ticket, int(ticket.Port), "", ticket.User)
	if err != nil {
		logger.Error("dial websocket failed", "error", pbsClient.RedactConsoleError(err, ticket.Ticket))
		h.writeError(conn, "failed to connect to console")
		return
	}
	defer pxConn.Close()

	logger.Info("console session established")
	if !stillLive(conn, live, credLogger) {
		return
	}
	_ = conn.WriteMessage(fiberWs.TextMessage, []byte(`{"type":"connected"}`))

	watch := watchRelay(live, allowed, h.checkEvery, conn, pxConn, credLogger)
	defer watch.stop()
	relayTerminal(conn, pxConn, true, watch, logger, func(err error) error {
		return pbsClient.RedactConsoleError(err, ticket.Ticket)
	})
}

// pbsClientFor returns the PBS server's client from the shared cache, or builds
// one when there is none.
func (h *ConsoleHandler) pbsClientFor(ctx context.Context, pbsID uuid.UUID) (*proxmox.PBSClient, error) {
	if h.cache != nil {
		client, err := h.cache.GetPBS(ctx, pbsID)
		if err == nil {
			return client, nil
		}
		h.logger.Warn("console: PBS cache get failed, building per-call", "pbs_server_id", pbsID, "error", err)
	}
	server, err := h.queries.GetPBSServer(ctx, pbsID)
	if err != nil {
		return nil, fmt.Errorf("look up the PBS server: %w", err)
	}
	secret, err := crypto.Decrypt(server.TokenSecretEncrypted, h.encryptionKey)
	if err != nil {
		return nil, errors.New("decrypt the PBS server's credentials")
	}
	return proxmox.NewPBSClient(proxmox.ClientConfig{
		BaseURL:        server.ApiUrl,
		TokenID:        server.TokenID,
		TokenSecret:    secret,
		TLSFingerprint: server.TlsFingerprint,
		Timeout:        30 * time.Second,
	})
}

// pbsRefusalReason is what the browser reads when PBS refuses the shell: for
// the usual refusal, the privilege Nexara's token lacks; for any other
// sentence (an older PBS's refusal of a token), PBS's own.
func pbsRefusalReason(err error) string {
	const lacks = "Nexara's token lacks Sys.Console on /system"
	_, sentence, _ := strings.Cut(err.Error(), proxmox.ErrForbidden.Error()+": ")
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) {
		sentence = apiErr.Message
	}
	sentence = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(sentence))
	if sentence == "" || strings.Contains(strings.ToLower(sentence), "permission check failed") {
		sentence = lacks
	}
	if len(sentence) > maxPBSRefusalText {
		sentence = strings.ToValidUTF8(sentence[:maxPBSRefusalText], "")
	}
	return "PBS refused the shell: " + strings.TrimSuffix(sentence, ".") + "."
}

// writePBSRefusal tells the browser PBS refused the shell, with the code
// closeAccessRemoved says the console's permission is the problem.
func writePBSRefusal(conn *fiberWs.Conn, reason string) {
	_ = conn.WriteMessage(fiberWs.TextMessage,
		[]byte(`{"type":"error","code":"pbs_refused","message":`+strconv.Quote(reason)+`}`))
	_ = conn.WriteMessage(fiberWs.CloseMessage, fiberWs.FormatCloseMessage(closeAccessRemoved, reason))
}

// pbsShellAllowed is consoleAllowed for a PBS shell: whether userID still holds
// console:pbs where the console was minted, resolved on every ask from the
// server's row: on its cluster, or instance-wide when it is standalone. A server
// that is gone answers no. With no checker or queries it answers an error, never
// a yes.
func pbsShellAllowed(check PermissionChecker, queries *db.Queries, userID, pbsID uuid.UUID) liveCheck {
	return func(ctx context.Context) (bool, error) {
		if check == nil || queries == nil {
			return false, errors.New("no permission checker configured")
		}
		server, err := queries.GetPBSServer(ctx, pbsID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return false, fmt.Errorf("look up the console's PBS server: %w", err)
		}
		if server.ClusterID.Valid {
			return check(ctx, userID, "console", "pbs", "cluster", uuid.UUID(server.ClusterID.Bytes))
		}
		return check(ctx, userID, "console", "pbs", "global", uuid.Nil)
	}
}
