package handlers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/config"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/logfile"
	"github.com/bigjakk/nexara/internal/loglevel"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/timings"
)

// supportCacheRows is what the Proxmox client cache builds its clients from.
type supportCacheRows map[uuid.UUID]db.Cluster

func (r supportCacheRows) GetCluster(_ context.Context, id uuid.UUID) (db.Cluster, error) {
	return r[id], nil
}

func (supportCacheRows) GetPBSServer(context.Context, uuid.UUID) (db.PbsServer, error) {
	return db.PbsServer{}, errors.New("connect to pbs01: PBSAPIToken=nexara@pbs!token01:hunter2 was refused")
}

func (supportCacheRows) ListNodeEndpoints(context.Context, uuid.UUID) ([]db.ListNodeEndpointsRow, error) {
	return nil, nil
}

// supportGrants holds everything, and remembers what it was asked.
type supportGrants struct {
	downloadGrants
	mu    sync.Mutex
	asked []string
}

func (g *supportGrants) HasGlobalPermission(_ context.Context, _ uuid.UUID, action, resource string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, action+":"+resource)
	return true, nil
}

var supportCaller = uuid.MustParse("00000000-0000-4000-8000-0000000000c1")

// supportApp serves the routes for a caller who holds what the bundle's route asks and
// manage:audit, but not manage:portal.
func supportApp(t *testing.T, logs *logfile.Logs) (*fiber.App, *auditRowsDBTX, *supportGrants) {
	t.Helper()
	const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pve := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"version":"9.2.4","release":"9.2","repoid":"0"}}`)
	}))
	t.Cleanup(pve.Close)
	secret, err := crypto.Encrypt("hunter2", key)
	if err != nil {
		t.Fatal(err)
	}
	up := db.Cluster{ID: uuid.New(), Name: "cluster01", ApiUrl: pve.URL, TokenID: "nexara@pve!t", TokenSecretEncrypted: secret, IsActive: true}
	down := db.Cluster{ID: uuid.New(), Name: "cluster02", ApiUrl: "http://127.0.0.1:1", TokenID: "nexara@pve!t", TokenSecretEncrypted: secret, IsActive: true}
	now := time.Now()
	asked := &supportGrants{}
	dbtx := &auditRowsDBTX{execOK: map[string]bool{"InsertAuditLog": true}, rowsFor: map[string][]any{
		"ListClusters":           {up, down},
		"ListNodeConnections":    {db.ListNodeConnectionsRow{ClusterID: up.ID, Name: "pve-01", Status: "online", LastSeenAt: now, Guests: 12}},
		"ListPBSServers":         {db.PbsServer{ID: uuid.New(), Name: "pbs01", ApiUrl: "https://192.0.2.7:8007"}},
		"ListVeeamServers":       {db.VeeamServer{Name: "vbr01", BaseUrl: "https://192.0.2.8:9419", LastSyncError: "token=hunter2 refused"}},
		"ListLeaderHeartbeats":   {db.ListLeaderHeartbeatsRow{Role: "collector", LastHeartbeat: now}},
		"ListFailedTasksSince":   {db.ListFailedTasksSinceRow{Location: "cluster01", TaskType: "vzdump", ExitStatus: "login password=hunter2 failed", Vmid: pgtype.Int4{Int32: 101, Valid: true}, StartedAt: now}},
		"ListNonQuorateClusters": nil,
		"ListGlobalSettings": {
			db.Setting{Key: "branding.app_title", Value: json.RawMessage(`"Rack"`)},
			db.Setting{Key: syslogSettingKey, Value: json.RawMessage(`{"host":"192.0.2.9","auth_token":"hunter2"}`)},
			db.Setting{Key: "portal.public_url", Value: json.RawMessage(`"https://portal.example.com"`)},
			db.Setting{Key: "custom.note", Value: json.RawMessage(`"hunter2"`)},
		},
	}}
	times := timings.New(slog.New(slog.NewJSONHandler(logfile.Tee(io.Discard, logs.Server()), nil)), nil)
	times.Pass("cluster sync", "cluster01", time.Second, false)
	h := NewSupportHandler(SupportDeps{Queries: db.New(dbtx), Logs: logs, Level: loglevel.New(slog.LevelDebug), Timings: times, Build: SupportBuild{Version: "v9.9.9"},
		Config: &config.Config{LogLevel: "debug", JWTSecret: "hunter2-hunter2", EncryptionKey: key, DatabaseURL: "postgres://nexara:hunter2@db/nexara"}})
	cache := proxmox.NewClientCache(supportCacheRows{up.ID: up, down.ID: down}, key, nil, slog.New(slog.DiscardHandler))
	t.Cleanup(cache.Close)

	tickets := NewDownloadTickets(redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()}), &downloadLive{}, asked)
	h.UseDownloads(tickets)

	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals(proxmoxCacheLocalsKey, cache)
		return c.Next()
	})
	// Public, as the real one is: whatever the bundle needs of the caller is in the ticket.
	app.Get("/dl/:ticket", func(c fiber.Ctx) error { return tickets.redeem(c, c.Params("ticket")) })
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", supportCaller)
		c.Locals(LocalsSessionID, uuid.New())
		c.Locals("rbac_engine", newGrantEngine("manage:audit"))
		return c.Next()
	})
	params := apischema.Properties{
		"range":      {Type: apischema.String, Optional: true, Default: "24h", Enum: SupportRangeKeys(), Description: "x"},
		"access_log": {Type: apischema.Boolean, Optional: true, Default: false, Description: "x"},
	}
	app.Get("/logs", withRequestParams(t, apischema.Properties{}, nil, h.GetLogs))
	app.Get("/bundle", withRequestParams(t, params, nil, h.GetBundle))
	app.Post("/bundle", withRequestParams(t, params, nil, h.MintBundle))
	return app, dbtx, asked
}

// bundleFiles requests a bundle, with the cookies given, and returns its files by name.
func bundleFiles(t *testing.T, app *fiber.App, target string, cookies ...*http.Cookie) map[string]string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Disposition"), "nexara-support-") {
		t.Fatalf("%d, %v, Content-Disposition %q: %.300s", resp.StatusCode, err, resp.Header.Get("Content-Disposition"), body)
	}
	z, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r)
		out[f.Name] = string(b)
	}
	return out
}

func TestSupportBundle(t *testing.T) {
	t.Parallel()
	logs := logfile.Open(t.TempDir(), logfile.Options{})
	t.Cleanup(func() { logs.Close(context.Background()) })
	server := logfile.Tee(io.Discard, logs.Server())
	stamp := func(ago time.Duration) string { return time.Now().Add(-ago).Format(time.RFC3339Nano) }
	_, _ = io.WriteString(server, `{"time":"`+stamp(2*time.Hour)+`","level":"INFO","msg":"two hours ago"}`+"\n")
	_, _ = io.WriteString(server, `{"time":"`+stamp(0)+`","level":"ERROR","msg":"just now","error":"password=hunter2","node":"pve-01"}`+"\n")
	_, _ = io.WriteString(logfile.Tee(io.Discard, logs.Access()), time.Now().Format(logfile.AccessTime)+" | 200 | GET /healthz\n")
	app, dbtx, _ := supportApp(t, logs) // whose timings go to the same log

	files := bundleFiles(t, app, "/bundle?range=1h&access_log=true")
	for name, want := range map[string][]string{
		"about.txt":         {"v9.9.9", "DEBUG", "nexara.log", "(set)"},
		"nexara.log":        {"just now", `"error":"password=(set)","node":"pve-01"}`, `"msg":"timings","work":"cluster sync"`},
		"access.log":        {"GET /healthz"},
		"failed-tasks.json": {`"location": "cluster01"`, `"vmid": 101`, "password=(set)"},
		"connections.json": {`"version": "9.2.4"`, "127.0.0.1:1: connect: connection refused", `"name": "pve-01"`, `"guests": 12`, `"role": "collector"`,
			`"name": "pbs01"`, "token=(set)"},
		"settings.json": {`"JWT_SECRET": "(set)"`, `"DATABASE_URL": "(set)"`, `"LOG_LEVEL": "debug"`, `"branding.app_title": "Rack"`,
			`"host": "192.0.2.9"`, `"portal.public_url": "(needs manage:portal)"`, `"custom.note": "(set)"`},
	} {
		for _, w := range want {
			if !strings.Contains(files[name], w) {
				t.Errorf("%s has no %q:\n%s", name, w, files[name])
			}
		}
	}
	for name, content := range files {
		if strings.Contains(content, "hunter2") {
			t.Errorf("%s holds a secret:\n%s", name, content)
		}
	}
	if strings.Contains(files["connections.json"], "answered_by") {
		t.Errorf("each cluster was asked at its own address, and answered_by says otherwise:\n%s", files["connections.json"])
	}
	if strings.Contains(files["nexara.log"], "two hours ago") {
		t.Errorf("a one-hour bundle has an older line:\n%s", files["nexara.log"])
	}
	audits := dbtx.execsOf("InsertAuditLog")
	if len(audits) != 1 || audits[0][4] != "support_bundle_downloaded" || audits[0][1] != (pgtype.UUID{Bytes: supportCaller, Valid: true}) || !strings.Contains(string(audits[0][5].(json.RawMessage)), `"range":"1h"`) {
		t.Errorf("audit rows = %+v, want the one download with its range", audits)
	}

	if names := bundleFiles(t, app, "/bundle"); names["access.log"] != "" || !strings.Contains(names["nexara.log"], "two hours ago") {
		t.Error("the default bundle is a day's, without the access log")
	}
}

// The page's way: a ticket, redeemed by a request that carries no session. The bundle is the
// one asked for, shows no setting its minter may not see, and is audited as theirs.
func TestSupportBundleByTicket(t *testing.T) {
	t.Parallel()
	logs := logfile.Open(t.TempDir(), logfile.Options{})
	t.Cleanup(func() { logs.Close(context.Background()) })
	_, _ = io.WriteString(logfile.Tee(io.Discard, logs.Access()), time.Now().Format(logfile.AccessTime)+" | 200 | GET /healthz\n")
	app, dbtx, asked := supportApp(t, logs)

	mint := httptest.NewRequest(http.MethodPost, "/bundle", strings.NewReader(`{"range":"all","access_log":true}`))
	mint.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(mint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	ticket := between(string(body), `"ticket":"`, `"`)
	if resp.StatusCode != http.StatusOK || ticket == "" {
		t.Fatalf("mint = %d %s", resp.StatusCode, body)
	}
	asked.asked = nil
	files := bundleFiles(t, app, "/dl/"+ticket, resp.Cookies()...)
	for _, need := range []string{"manage:settings", "view:audit", "view:cluster", "manage:audit"} {
		if !slices.Contains(asked.asked, need) { // manage:audit is what shows the syslog setting
			t.Errorf("the redeem checked %v again, not %s", asked.asked, need)
		}
	}
	if !strings.Contains(files["access.log"], "GET /healthz") || !strings.Contains(files["about.txt"], "everything kept") {
		t.Errorf("not the bundle asked for: about.txt:\n%s", files["about.txt"])
	}
	if s := files["settings.json"]; !strings.Contains(s, `"portal.public_url": "(needs manage:portal)"`) || !strings.Contains(s, `"host": "192.0.2.9"`) {
		t.Errorf("settings shown to someone else's permissions:\n%s", s)
	}
	audits := dbtx.execsOf("InsertAuditLog")
	if len(audits) != 1 || audits[0][1] != (pgtype.UUID{Bytes: supportCaller, Valid: true}) {
		t.Errorf("audit rows = %+v, want one download, by the one who asked", audits)
	}
}

// Without log files the bundle still answers, and says why the log is not in it.
func TestSupportWithoutLogFiles(t *testing.T) {
	t.Parallel()
	app, _, _ := supportApp(t, nil)
	files := bundleFiles(t, app, "/bundle")
	if _, ok := files["nexara.log"]; ok || !strings.Contains(files["about.txt"], "LOG_RETENTION is 0") {
		t.Errorf("files = %v, about.txt:\n%s", slices.Sorted(maps.Keys(files)), files["about.txt"])
	}
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/logs", nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if body, _ := io.ReadAll(resp.Body); !strings.Contains(string(body), `"kept":false`) || !strings.Contains(string(body), `"since":null`) {
		t.Errorf("GET /logs = %s, want nothing kept", body)
	}
}

// A file that fails half-way must fail the download: a chunked answer that merely ended
// would leave a zip that opens with an error, or not at all.
func TestSupportBundleCutShortIsAFailedDownload(t *testing.T) {
	t.Parallel()
	app := fiber.New()
	app.Get("/", func(c fiber.Ctx) error {
		return c.SendStream(supportZip(time.Now(), []supportFile{{name: "nexara.log", write: func(w io.Writer) error {
			_, _ = io.WriteString(w, "some lines\n")
			return errors.New("the disk went away")
		}}}))
	})
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil))
	if err != nil {
		return // the answer broke off before its headers were read whole
	}
	defer func() { _ = resp.Body.Close() }()
	if body, err := io.ReadAll(resp.Body); err == nil {
		t.Errorf("read %d bytes and a clean end, want an error", len(body))
	}
}

// TestVerboseLogging turns it on and off over HTTP: the level follows at once, the page says until
// when, another replica's change shows on the next look, and both changes are audited.
func TestVerboseLogging(t *testing.T) {
	t.Parallel()
	dbtx := &auditRowsDBTX{execOK: map[string]bool{"InsertAuditLog": true, "DeleteSetting": true},
		rowFor: map[string]any{"UpsertSetting": db.Setting{}}}
	level := loglevel.New(slog.LevelInfo)
	h := NewSupportHandler(SupportDeps{Queries: db.New(dbtx), Level: level, Config: &config.Config{LogRetention: "all"}})
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("user_id", supportCaller)
		return c.Next()
	})
	app.Get("/logs", withRequestParams(t, apischema.Properties{}, nil, h.GetLogs))
	app.Put("/verbose", withRequestParams(t, apischema.Properties{"duration": {Type: apischema.String, Source: apischema.SourceBody, Enum: VerboseDurationKeys(), Description: "x"}}, nil, h.TurnOnVerbose))
	app.Delete("/verbose", withRequestParams(t, apischema.Properties{}, nil, h.TurnOffVerbose))
	ask := func(method, target, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("%s %s = %d %s, want %d", method, target, resp.StatusCode, out, want)
		}
		return string(out)
	}

	ask(http.MethodPut, "/verbose", `{"duration":"15m"}`, http.StatusOK)
	until := level.VerboseUntil()
	if left := time.Until(until); level.Level() != slog.LevelDebug || left < 14*time.Minute || left > 15*time.Minute {
		t.Errorf("level %v for another %v, want debug for 15 minutes", level.Level(), left)
	}
	stored, _ := json.Marshal(until)
	dbtx.rowFor["GetSetting"] = db.Setting{Value: stored}
	if got := ask(http.MethodGet, "/logs", "", http.StatusOK); !strings.Contains(got, `"level":"info","verbose_until":`+string(stored)) {
		t.Errorf("the page is told %s, want until %s", got, stored)
	}
	ask(http.MethodDelete, "/verbose", "", http.StatusNoContent)
	if level.Level() != slog.LevelInfo {
		t.Errorf("level %v after it was turned off, want info", level.Level())
	}
	// The setting is still there: another replica has turned it on again.
	ask(http.MethodGet, "/logs", "", http.StatusOK)
	if level.Level() != slog.LevelDebug {
		t.Error("a look at the page did not follow what another replica stored")
	}
	audits := dbtx.execsOf("InsertAuditLog")
	if len(audits) != 2 || audits[0][4] != "verbose_logging_on" || audits[1][4] != "verbose_logging_off" {
		t.Errorf("audit rows = %+v, want it turned on, then off", audits)
	}
}
