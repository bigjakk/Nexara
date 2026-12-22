package ws

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/auth"
)

// TestAuthMiddleware_ConsolePathScopeEnforcement: /ws/console and /ws/vnc require a ConsoleScope
// matching the upgrade's query parameters; /ws requires WSScope "hub" and refuses access and
// console tokens. The token comes in Sec-WebSocket-Protocol (nexara.token, nexara.token.<jwt>);
// one in the URL is refused, however good it is.
func TestAuthMiddleware_ConsolePathScopeEnforcement(t *testing.T) {
	logger := testLogger()
	jwtSvc := auth.NewJWTService("test-secret-key-for-testing-only", 15*time.Minute, 168*time.Hour)

	// We only need a Server with the JWT service and logger wired up; the
	// Fiber app and Hub aren't exercised. Construct directly to avoid the
	// "no RBAC engine" startup warning that NewServer would log.
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	server := &Server{jwt: jwtSvc, logger: logger, redis: rdb}

	// Sentinel handler that records reaching past the middleware. Using a
	// regular HTTP handler (not websocket.New) sidesteps the WS hijack
	// machinery that app.Test can't fully drive — the middleware is what
	// we're actually testing here.
	var reached bool
	passHandler := func(c fiber.Ctx) error {
		reached = true
		return c.SendStatus(fiber.StatusOK)
	}

	// Mounted through mountGated — the function production uses — with the
	// sentinel in place of each websocket handler. This test used to build
	// its own copy of the route table, which is exactly how the trailing-slash
	// bypass stayed invisible: the copy had the same Use-prefix shape as the
	// real one, and nothing tested the real one.
	app := fiber.New()
	server.mountGated(app, passHandler, passHandler, passHandler, passHandler)

	userID := uuid.New()

	accessToken, _, err := jwtSvc.GenerateAccessToken(userID, "user@example.com", "admin", uuid.New())
	if err != nil {
		t.Fatalf("generate access token: %v", err)
	}

	hubToken, _, err := jwtSvc.GenerateWSHubToken(userID, "user@example.com", "admin", auth.ConsoleCredential{SessionID: uuid.New()}, 60*time.Second)
	if err != nil {
		t.Fatalf("generate hub token: %v", err)
	}
	portalSocketToken, _, err := jwtSvc.GeneratePortalSocketToken(userID, "user@example.com", "", uuid.New(), 60*time.Second)
	if err != nil {
		t.Fatalf("generate portal socket token: %v", err)
	}

	const targetCluster = "550e8400-e29b-41d4-a716-446655440000"
	const otherCluster = "11111111-2222-3333-4444-555555555555"

	consoleScope := auth.ConsoleScope{
		ClusterID: targetCluster,
		Node:      "pve1",
		Type:      "node_shell",
	}
	consoleToken, _, err := jwtSvc.GenerateConsoleToken(
		userID, "user@example.com", "admin", auth.ConsoleCredential{SessionID: uuid.New()}, consoleScope, 60*time.Second,
	)
	if err != nil {
		t.Fatalf("generate console token: %v", err)
	}

	vmVNCScope := auth.ConsoleScope{
		ClusterID: targetCluster,
		Node:      "pve1",
		VMID:      100,
		Type:      "vm_vnc",
	}
	vmVNCToken, _, err := jwtSvc.GenerateConsoleToken(
		userID, "user@example.com", "admin", auth.ConsoleCredential{SessionID: uuid.New()}, vmVNCScope, 60*time.Second,
	)
	if err != nil {
		t.Fatalf("generate vm vnc console token: %v", err)
	}

	// Portal console tokens: the machine and a graphical type, and nothing else. The
	// forged ones carry a node shell type or a cluster, which the portal never mints.
	const portalMachine = "7c0a5f3e-0d0e-4a39-8d6a-5a4f4e1b0c01"
	portalToken := func(scope auth.ConsoleScope) string {
		tok, _, err := jwtSvc.GenerateConsoleToken(userID, "user@example.com", "admin",
			auth.ConsoleCredential{SessionID: uuid.New()}, scope, 60*time.Second)
		if err != nil {
			t.Fatalf("generate portal token: %v", err)
		}
		return tok
	}
	portalVNC := portalToken(auth.ConsoleScope{PortalMachineID: portalMachine, Type: "vm_vnc"})
	portalShell := portalToken(auth.ConsoleScope{PortalMachineID: portalMachine, Type: "node_shell"})
	portalWithCluster := portalToken(auth.ConsoleScope{PortalMachineID: portalMachine, ClusterID: targetCluster, Node: "pve1", VMID: 100, Type: "vm_vnc"})

	// Expired tokens — minted with a negative TTL so `exp` is already in the
	// past at validation time. Closes the A5 coverage gap: until 3.10, no
	// test exercised the validator's expiry branch on the WS upgrade path,
	// which is exactly the path Finding #1 lived in.
	expiredConsoleToken, _, err := jwtSvc.GenerateConsoleToken(
		userID, "user@example.com", "admin", auth.ConsoleCredential{SessionID: uuid.New()}, consoleScope, -1*time.Minute,
	)
	if err != nil {
		t.Fatalf("generate expired console token: %v", err)
	}
	expiredVMVNCToken, _, err := jwtSvc.GenerateConsoleToken(
		userID, "user@example.com", "admin", auth.ConsoleCredential{SessionID: uuid.New()}, vmVNCScope, -1*time.Minute,
	)
	if err != nil {
		t.Fatalf("generate expired vm vnc console token: %v", err)
	}
	expiredHubToken, _, err := jwtSvc.GenerateWSHubToken(
		userID, "user@example.com", "admin", auth.ConsoleCredential{SessionID: uuid.New()}, -1*time.Minute,
	)
	if err != nil {
		t.Fatalf("generate expired hub token: %v", err)
	}

	tests := []struct {
		name       string
		path       string
		token      string
		extra      string // query string fragment
		inURL      bool   // send the token as ?token=, which is refused whatever it is
		wantStatus int
		wantReach  bool
	}{
		{
			name:       "regular access token rejected on /ws/console",
			path:       "/ws/console",
			token:      accessToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "regular access token rejected on /ws/vnc",
			path:       "/ws/vnc",
			token:      accessToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "scoped console token rejected on generic /ws",
			path:       "/ws",
			token:      consoleToken,
			extra:      "",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "regular access token rejected on /ws (was previously allowed)",
			path:       "/ws",
			token:      accessToken,
			extra:      "",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "hub-scoped token in the URL rejected on /ws",
			path:       "/ws",
			token:      hubToken,
			inURL:      true,
			wantStatus: fiber.StatusUnauthorized,
		},
		{
			name:       "hub-scoped token allowed on /ws",
			path:       "/ws",
			token:      hubToken,
			wantStatus: fiber.StatusOK,
			wantReach:  true,
		},
		// /ws/portal takes only a portal socket token, and only from the subprotocol;
		// a portal socket token opens nothing else.
		{name: "portal socket token allowed on /ws/portal", path: "/ws/portal", token: portalSocketToken,
			wantStatus: fiber.StatusOK, wantReach: true},
		{name: "portal socket token in the URL rejected on /ws/portal", path: "/ws/portal", token: portalSocketToken,
			inURL: true, wantStatus: fiber.StatusUnauthorized},
		{name: "hub token rejected on /ws/portal", path: "/ws/portal", token: hubToken,
			wantStatus: fiber.StatusForbidden},
		{name: "access token rejected on /ws/portal", path: "/ws/portal", token: accessToken,
			wantStatus: fiber.StatusForbidden},
		{name: "portal console token rejected on /ws/portal", path: "/ws/portal", token: portalVNC,
			wantStatus: fiber.StatusForbidden},
		{name: "portal socket token rejected on /ws", path: "/ws", token: portalSocketToken,
			wantStatus: fiber.StatusForbidden},
		{name: "portal socket token rejected on /ws/vnc", path: "/ws/vnc", token: portalSocketToken,
			extra: "&portal_machine_id=" + portalMachine + "&type=vm_vnc", wantStatus: fiber.StatusForbidden},
		{
			name:       "hub-scoped token rejected on /ws/console",
			path:       "/ws/console",
			token:      hubToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "hub-scoped token rejected on /ws/vnc",
			path:       "/ws/vnc",
			token:      hubToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "scoped node_shell token allowed on /ws/console with matching params",
			path:       "/ws/console",
			token:      consoleToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell",
			wantStatus: fiber.StatusOK,
			wantReach:  true,
		},
		{
			name:       "scoped node_shell token in the URL rejected on /ws/console",
			path:       "/ws/console",
			token:      consoleToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell",
			inURL:      true,
			wantStatus: fiber.StatusUnauthorized,
		},
		{
			name:       "scoped vm_vnc token allowed on /ws/vnc with matching params",
			path:       "/ws/vnc",
			token:      vmVNCToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100",
			wantStatus: fiber.StatusOK,
			wantReach:  true,
		},
		{
			name:       "scoped console token with cross-cluster mismatch rejected",
			path:       "/ws/console",
			token:      consoleToken,
			extra:      "&cluster_id=" + otherCluster + "&node=pve1&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "scoped console token with node mismatch rejected",
			path:       "/ws/console",
			token:      consoleToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve2&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "scoped vm_vnc token with vmid mismatch rejected",
			path:       "/ws/vnc",
			token:      vmVNCToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=999",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		// Expired-token cases: ValidateAccessToken returns
		// jwt.ErrTokenExpired, the middleware maps that to 401 + "invalid
		// token" (same shape as a malformed-signature reject). All three
		// scoped paths exercise this so a future jwt-lib upgrade or claim-
		// validation refactor can't quietly drop the exp check on one path.
		{
			name:       "expired scoped console token rejected on /ws/console",
			path:       "/ws/console",
			token:      expiredConsoleToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell",
			wantStatus: fiber.StatusUnauthorized,
			wantReach:  false,
		},
		{
			name:       "expired scoped vnc token rejected on /ws/vnc",
			path:       "/ws/vnc",
			token:      expiredVMVNCToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100",
			wantStatus: fiber.StatusUnauthorized,
			wantReach:  false,
		},
		{
			name:       "expired hub token rejected on /ws",
			path:       "/ws",
			token:      expiredHubToken,
			extra:      "",
			wantStatus: fiber.StatusUnauthorized,
			wantReach:  false,
		},
		{
			name:       "missing token on /ws/console returns 401",
			path:       "/ws/console",
			token:      "",
			extra:      "&cluster_id=" + targetCluster,
			wantStatus: fiber.StatusUnauthorized,
			wantReach:  false,
		},
		{
			name:       "missing token on /ws/vnc returns 401",
			path:       "/ws/vnc",
			token:      "",
			extra:      "&cluster_id=" + targetCluster,
			wantStatus: fiber.StatusUnauthorized,
			wantReach:  false,
		},
		{
			name:       "missing token on /ws returns 401",
			path:       "/ws",
			token:      "",
			extra:      "",
			wantStatus: fiber.StatusUnauthorized,
			wantReach:  false,
		},
		// Trailing-slash routing bypass. Fiber's default StrictRouting=false
		// routes "/ws/console/" to the /ws/console handler, but the gate used
		// to choose its token shape from c.Path(), where the slash made the
		// path not equal "/ws/console" — so it took the HUB branch and accepted
		// the hub token any signed-in user can mint. That was a node shell on
		// any node for any account. The gate is now chosen by the route.
		{
			name:       "hub token rejected on trailing-slash /ws/console/",
			path:       "/ws/console/",
			token:      hubToken,
			extra:      "&cluster_id=" + otherCluster + "&node=pve9&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "hub token rejected on trailing-slash /ws/vnc/",
			path:       "/ws/vnc/",
			token:      hubToken,
			extra:      "&cluster_id=" + otherCluster + "&node=pve9&vmid=999",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "hub token rejected on case- and slash-variant /WS/CONSOLE/",
			path:       "/WS/CONSOLE/",
			token:      hubToken,
			extra:      "&cluster_id=" + otherCluster + "&node=pve9&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		// The legitimate token still works on the slash variant: the route
		// decides the shape, and the scope TYPE is checked against the
		// route's registered path, not the spelling that reached it.
		{
			name:       "scoped vm_vnc token allowed on trailing-slash /ws/vnc/",
			path:       "/ws/vnc/",
			token:      vmVNCToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100",
			wantStatus: fiber.StatusOK,
			wantReach:  true,
		},
		// A repeated scope key. The gate reads the first copy and the
		// websocket handler's own capture of the query keeps the last, so a
		// token for (targetCluster, pve1) plus a second cluster_id and node
		// used to open a console on the second pair.
		{
			name:  "duplicate cluster_id and node rejected",
			path:  "/ws/console",
			token: consoleToken,
			extra: "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell" +
				"&cluster_id=" + otherCluster + "&node=pve9",
			wantStatus: fiber.StatusBadRequest,
			wantReach:  false,
		},
		{
			name:       "duplicate type rejected on /ws/vnc",
			path:       "/ws/vnc",
			token:      vmVNCToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100&type=&type=lxc",
			wantStatus: fiber.StatusBadRequest,
			wantReach:  false,
		},
		{"portal token on /ws/vnc with its machine", "/ws/vnc", portalVNC, "&portal_machine_id=" + portalMachine, false, fiber.StatusOK, true},
		// Single-use: the row above claimed the token.
		{"the same portal token again", "/ws/vnc", portalVNC, "&portal_machine_id=" + portalMachine, false, fiber.StatusForbidden, false},
		{"staff token with a portal_machine_id", "/ws/vnc", vmVNCToken,
			"&cluster_id=" + targetCluster + "&node=pve1&vmid=100&portal_machine_id=" + portalMachine, false, fiber.StatusForbidden, false},
		{"staff token with a pbs_server_id", "/ws/console", consoleToken,
			"&cluster_id=" + targetCluster + "&node=pve1&type=node_shell&pbs_server_id=" + portalMachine, false, fiber.StatusForbidden, false},
		{"portal token naming another machine", "/ws/vnc", portalVNC, "&portal_machine_id=11111111-2222-3333-4444-555555555555", false, fiber.StatusForbidden, false},
		{"portal token that also names a cluster, node and vmid", "/ws/vnc", portalVNC,
			"&portal_machine_id=" + portalMachine + "&cluster_id=" + targetCluster + "&node=pve1&vmid=100", false, fiber.StatusForbidden, false},
		{"portal token on /ws/console", "/ws/console", portalVNC, "&portal_machine_id=" + portalMachine, false, fiber.StatusForbidden, false},
		{"portal token with a node shell type", "/ws/console", portalShell, "&portal_machine_id=" + portalMachine + "&type=node_shell", false, fiber.StatusForbidden, false},
		{"portal token carrying a cluster", "/ws/vnc", portalWithCluster, "&portal_machine_id=" + portalMachine, false, fiber.StatusForbidden, false},
		{"duplicate portal_machine_id", "/ws/vnc", portalVNC, "&portal_machine_id=" + portalMachine + "&portal_machine_id=" + portalMachine, false, fiber.StatusBadRequest, false},
		// Case-insensitive routing: Fiber's default CaseSensitive=false routes
		// /WS/Console to the /ws/console handler. The gate once chose its token
		// shape by comparing c.Path(), which is why it had to compare
		// case-insensitively; it is now chosen by the route it is mounted on
		// (mountGated), so these rows hold whatever the spelling.
		{
			name:       "regular access token rejected on case-variant /WS/Console",
			path:       "/WS/Console",
			token:      accessToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&type=node_shell",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
		{
			name:       "regular access token rejected on case-variant /WS/VNC",
			path:       "/WS/VNC",
			token:      accessToken,
			extra:      "&cluster_id=" + targetCluster + "&node=pve1&vmid=100",
			wantStatus: fiber.StatusForbidden,
			wantReach:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reached = false

			url := tt.path + "?_=1" + tt.extra // the scope is checked against the query
			if tt.inURL {
				url += "&token=" + tt.token
			}
			req := httptest.NewRequest(fiber.MethodGet, url, nil)
			// authMiddleware short-circuits with 426 when the request isn't a
			// WS upgrade, so emulate the upgrade headers gorilla/websocket
			// sends. The downstream pass-handler is a plain HTTP handler so
			// no real upgrade happens; it just returns 200 if the middleware
			// let the request through.
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			req.Header.Set("Sec-WebSocket-Version", "13")
			if !tt.inURL && tt.token != "" {
				req.Header.Set(
					"Sec-WebSocket-Protocol",
					"nexara.token, nexara.token."+tt.token,
				)
			}

			resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
			if err != nil {
				t.Fatalf("app.Test: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if reached != tt.wantReach {
				t.Errorf("reached = %v, want %v (middleware should %s the request)",
					reached, tt.wantReach,
					map[bool]string{true: "allow", false: "block"}[tt.wantReach],
				)
			}
		})
	}
}

// TestTokenFromSubprotocol is a focused unit test on the header parser. The
// integration cases above exercise the happy path; this covers the edge
// cases (missing prefix, whitespace tolerance, malformed entries).
func TestTokenFromSubprotocol(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{"empty", "", ""},
		{"only static negotiation entry", "nexara.token", ""},
		{"static + token entry", "nexara.token, nexara.token.abc.def.ghi", "abc.def.ghi"},
		{"reversed order", "nexara.token.abc.def.ghi, nexara.token", "abc.def.ghi"},
		{"extra whitespace around entries tolerated", "  nexara.token  ,  nexara.token.abc.def.ghi  ", "abc.def.ghi"},
		{"unrelated subprotocol ignored", "graphql-ws, nexara.token.xyz", "xyz"},
		{"no token entry returns empty", "graphql-ws, mqtt", ""},
		{"prefix-only entry has empty token", "nexara.token.", ""},
		// Stricter parser: M2 hardening from the security review.
		{"empty entry between commas", "nexara.token,,nexara.token.abc.def", "abc.def"},
		{"case-different prefix rejected", "Nexara.Token.abc.def", ""},
		{"whitespace inside JWT segment rejected", "nexara.token.abc def.ghi", ""},
		// Trailing whitespace on the ENTRY is stripped by TrimSpace; only
		// whitespace inside the JWT itself is rejected. Documenting the
		// boundary so a future reader doesn't accidentally tighten the
		// outer trim.
		{"trailing whitespace on entry trimmed", "nexara.token.abc ", "abc"},
		{"control char inside JWT segment rejected", "nexara.token.abc\tdef", ""},
		{"non-base64url char inside JWT rejected", "nexara.token.abc=def", ""},
		// Skipping a malformed entry should still let a later valid one win.
		{"malformed first, valid second", "nexara.token.abc def, nexara.token.xyz123", "xyz123"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tokenFromSubprotocol(tt.header)
			if got != tt.want {
				t.Errorf("tokenFromSubprotocol(%q) = %q, want %q", tt.header, got, tt.want)
			}
		})
	}
}

// TestTokenFromSubprotocolHeader_MultiLine covers the M1 finding: clients
// MAY split a comma-separated header across multiple `Sec-WebSocket-Protocol:`
// lines (RFC 7230 §3.2.2). Fasthttp stores each as a distinct kv entry; the
// helper joins them before delegating to the parser.
func TestTokenFromSubprotocolHeader_MultiLine(t *testing.T) {
	app := fiber.New()
	var got string
	app.Get("/probe", func(c fiber.Ctx) error {
		got = tokenFromSubprotocolHeader(c)
		return c.SendStatus(fiber.StatusOK)
	})

	req := httptest.NewRequest(fiber.MethodGet, "/probe", nil)
	// Two distinct lines — fasthttp will treat as two kv entries.
	req.Header.Add("Sec-WebSocket-Protocol", "nexara.token")
	req.Header.Add("Sec-WebSocket-Protocol", "nexara.token.abc.def.ghi")

	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if got != "abc.def.ghi" {
		t.Errorf("multi-line subprotocol parse = %q, want %q", got, "abc.def.ghi")
	}
}

// A refused upgrade is logged with the address it came from and, once the token says,
// the account; a token in the URL is never logged, or read.
func TestRefusedUpgradeIsLoggedWithItsAddress(t *testing.T) {
	t.Parallel()
	jwtSvc := auth.NewJWTService("test-secret-key-for-testing-only", 15*time.Minute, 168*time.Hour)
	userID := uuid.New()
	token, _, err := jwtSvc.GenerateAccessToken(userID, "user@example.com", "admin", uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, query, protocol, want string }{
		{"no token", "", "", "missing token"},
		{"a token in the URL", "?token=" + token, "", "a token in the URL is refused"},
		{"a bad token", "", "nexara.token, nexara.token.bad", "token validation failed"},
		{"an access token", "", "nexara.token, nexara.token." + token, "user_id=" + userID.String()},
	} {
		var out bytes.Buffer
		server := &Server{jwt: jwtSvc, logger: slog.New(slog.NewTextHandler(&out, nil))}
		app := fiber.New()
		unreached := func(fiber.Ctx) error { t.Errorf("%s: let through", tt.name); return nil }
		server.mountGated(app, unreached, unreached, unreached, unreached)
		req := httptest.NewRequest(fiber.MethodGet, "/ws"+tt.query, nil)
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		if tt.protocol != "" {
			req.Header.Set("Sec-WebSocket-Protocol", tt.protocol)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if line := out.String(); !strings.Contains(line, "ip=0.0.0.0") || !strings.Contains(line, tt.want) || strings.Contains(line, token) {
			t.Errorf("%s: logged %q, want the address and %q, never the token", tt.name, line, tt.want)
		}
	}
}
