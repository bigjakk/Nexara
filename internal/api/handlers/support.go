package handlers

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/config"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/logfile"
	"github.com/bigjakk/nexara/internal/redact"
	"github.com/bigjakk/nexara/internal/timings"
)

// SupportBundlePath is the bundle's route. The compression middleware leaves it alone: a
// zip does not compress, and a compressed stream would hide that the bundle was cut short.
const SupportBundlePath = "/api/v1/support/bundle"

// supportRanges is the bundle's ?range= vocabulary and how far back each reaches; 0 is
// everything kept.
var supportRanges = map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "all": 0}

// SupportRangeKeys returns the accepted ?range= values, sorted, for the route's schema.
func SupportRangeKeys() []string { return slices.Sorted(maps.Keys(supportRanges)) }

// SupportBuild is what the running binary says of itself.
type SupportBuild struct{ Version, Commit, BuildTime string }

// SupportDeps is what a support bundle is made from.
type SupportDeps struct {
	Queries *db.Queries
	Pool    *pgxpool.Pool // nil in tests
	// Versions reads the database's own versions. It is internal/db's, which this package
	// cannot import, as internal/db's tests import this one.
	Versions func(context.Context) (any, error)
	Redis    *redis.Client // nil without Redis
	EventPub *events.Publisher
	Config   *config.Config
	Logs     *logfile.Logs // nil when no log files are kept
	Timings  *timings.Recorder
	Build    SupportBuild
}

// SupportHandler serves Admin > Logs: the log files Nexara keeps, and the support bundle.
type SupportHandler struct {
	SupportDeps
	started   time.Time
	downloads *DownloadTickets // nil without Redis
}

// NewSupportHandler creates the handler; it is made at start-up, which the bundle reports.
func NewSupportHandler(d SupportDeps) *SupportHandler {
	return &SupportHandler{SupportDeps: d, started: time.Now()}
}

// supportLog is what one log has on disk.
type supportLog struct {
	SizeBytes int64      `json:"size_bytes"`
	Since     *time.Time `json:"since"`   // when the oldest line kept was written, about; null for none
	Problem   string     `json:"problem"` // why it is not being written, "" while it is
}

func describeLog(l *logfile.Log) supportLog {
	out := supportLog{Problem: l.Problem()}
	kept, err := l.Kept()
	if err != nil && out.Problem == "" {
		out.Problem = err.Error()
	}
	out.SizeBytes = kept.Bytes
	if !kept.Since.IsZero() {
		out.Since = &kept.Since
	}
	return out
}

// GetLogs handles GET /api/v1/support/logs.
func (h *SupportHandler) GetLogs(c fiber.Ctx, _ *apischema.Params) error {
	_, keepFor, _ := h.Config.LogFiles() // config.Load has refused a bad value
	return c.JSON(struct {
		Kept             bool       `json:"kept"`              // false when LOG_RETENTION is 0
		RetentionSeconds int64      `json:"retention_seconds"` // 0 when every line is kept
		NearlyFull       bool       `json:"nearly_full"`       // the volume is, so the oldest files go
		ServerLog        supportLog `json:"server_log"`
		AccessLog        supportLog `json:"access_log"`
	}{h.Logs != nil, int64(keepFor.Seconds()), h.Logs.NearlyFull(), describeLog(h.Logs.Server()), describeLog(h.Logs.Access())})
}

// ReportUICrash handles POST /api/v1/support/ui-crashes. What it logs came from a browser, so
// anyone signed in can write it.
func (h *SupportHandler) ReportUICrash(c fiber.Ctx, p *apischema.Params) error {
	browser := c.Get(fiber.HeaderUserAgent)
	slog.Error("the web UI crashed", "page", p.String("page"), "error", p.String("error"), "stack", p.String("stack"),
		"component_stack", p.String("component_stack"), "user_id", c.Locals("user_id"), "browser", browser[:min(len(browser), 300)])
	return c.SendStatus(fiber.StatusNoContent)
}

// supportFile is one file of a bundle: its name, what about.txt says of it, and its content.
type supportFile struct {
	name, about string
	write       func(io.Writer) error
}

// SupportBundleNeeds is every permission a bundle's content is shown under elsewhere, each
// install-wide: the routes require them all, and a download ticket checks them again.
var SupportBundleNeeds = []DownloadCheck{
	{Action: "manage", Resource: "settings"}, {Action: "view", Resource: "audit"}, {Action: "view", Resource: "task"},
	{Action: "view", Resource: "cluster"}, {Action: "view", Resource: "node"}, {Action: "view", Resource: "pbs"},
	{Action: "view", Resource: "veeam"}, {Action: "view", Resource: "ups"},
}

const supportDownloadKind = "support-bundle"

// UseDownloads gives the handler the ticket service MintBundle issues on.
func (h *SupportHandler) UseDownloads(t *DownloadTickets) {
	h.downloads = t
	t.RegisterKind(supportDownloadKind, h.openBundle)
}

// supportAsk is the bundle someone asked for: a ticket's payload, or a direct request's.
type supportAsk struct {
	Range     string `json:"range"`
	AccessLog bool   `json:"access_log"`
	// Shows are the settings owners' permissions the caller holds (reservedGlobalSettings).
	Shows []DownloadCheck `json:"shows"`
}

func askForBundle(c fiber.Ctx, p *apischema.Params) (supportAsk, error) {
	ask := supportAsk{Range: p.String("range"), AccessLog: p.Bool("access_log")}
	for _, owner := range reservedGlobalSettings {
		need := DownloadCheck{Action: owner.Action, Resource: owner.Resource}
		if slices.Contains(ask.Shows, need) {
			continue
		}
		held, err := hasGlobalPerm(c, need.Action, need.Resource)
		if err != nil {
			return supportAsk{}, err
		}
		if held {
			ask.Shows = append(ask.Shows, need)
		}
	}
	return ask, nil
}

// GetBundle handles GET /api/v1/support/bundle, for a script, and for the page when there is
// no Redis to keep a ticket in.
func (h *SupportHandler) GetBundle(c fiber.Ctx, p *apischema.Params) error {
	ask, err := askForBundle(c, p)
	if err != nil {
		return err
	}
	user, _ := c.Locals("user_id").(uuid.UUID)
	name, body := h.bundle(c, ask, user)
	c.Set(fiber.HeaderContentType, "application/zip")
	c.Set(fiber.HeaderContentDisposition, attachmentDisposition(name))
	return c.SendStream(body)
}

// MintBundle handles POST /api/v1/support/bundle: a ticket the browser downloads the bundle
// with, straight to disk. Everything Nexara has logged can be too much for a tab to hold.
func (h *SupportHandler) MintBundle(c fiber.Ctx, p *apischema.Params) error {
	ask, err := askForBundle(c, p)
	if err != nil {
		return err
	}
	return h.downloads.Mint(c, supportDownloadKind, slices.Concat(SupportBundleNeeds, ask.Shows), ask)
}

func (h *SupportHandler) openBundle(c fiber.Ctx, g DownloadGrant) (*DownloadStream, error) {
	var ask supportAsk
	if err := json.Unmarshal(g.Payload, &ask); err != nil {
		return nil, InternalError(err, "The download could not be read")
	}
	name, body := h.bundle(c, ask, g.UserID)
	return &DownloadStream{Body: body, Size: -1, Filename: name}, nil
}

// bundle starts one zip that says what an install runs, what it is connected to and what went
// wrong lately, and returns its name and the stream of it. Everything but the logs is
// gathered here, so a failure there is a line of about.txt; the logs, which can be large, are
// streamed from their files. An error on the way breaks the stream off, so a browser never
// takes a zip that was cut short for a whole one.
func (h *SupportHandler) bundle(c fiber.Ctx, ask supportAsk, user uuid.UUID) (name string, body io.ReadCloser) {
	now := time.Now()
	var since time.Time
	covers := "everything kept"
	if d := supportRanges[ask.Range]; d > 0 {
		since = now.Add(-d)
		covers = "since " + since.UTC().Format(time.RFC3339)
	}
	h.Timings.Log() // up to now, not to the last full hour
	flushCtx, cancel := context.WithTimeout(c.Context(), 2*time.Second)
	flushed := h.Logs.Flush(flushCtx) // a disk that hangs costs the last lines, not the bundle
	cancel()
	if !flushed {
		covers += ", without the last lines: they were still being written"
	}
	files := []supportFile{logFile("nexara.log", "Nexara's own log, one JSON object a line", h.Logs.Server(), since)}
	if ask.AccessLog {
		files = append(files, logFile("access.log", "one line for each HTTP request", h.Logs.Access(), since))
	}
	files = append(files,
		jsonFile("failed-tasks.json", "the Proxmox and PBS tasks that failed", func() (any, error) { return h.failedTasks(c.Context(), since) }),
		jsonFile("connections.json", "each connection, checked just now, and what Nexara last saw", func() (any, error) {
			return h.connections(c.Context(), proxmoxCacheFromCtx(c))
		}),
		jsonFile("settings.json", "Nexara's settings", func() (any, error) {
			stored, err := h.storedSettings(c.Context(), ask.Shows)
			return map[string]any{"environment": h.Config.Shown(), "stored": stored}, err
		}),
	)
	files = append([]supportFile{h.aboutFile(now, covers, files)}, files...)

	details, _ := json.Marshal(map[string]any{"range": ask.Range, "access_log": ask.AccessLog}) // cannot fail: a string and a bool
	AuditLogAs(c, h.Queries, h.EventPub, user, pgtype.UUID{}, "support_bundle", "nexara", "support_bundle_downloaded", details)
	return "nexara-support-" + now.UTC().Format("20060102-150405") + ".zip", supportZip(now, files)
}

func supportZip(at time.Time, files []supportFile) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() { _ = pw.CloseWithError(writeSupportZip(pw, at, files)) }()
	return pr
}

func writeSupportZip(w io.Writer, at time.Time, files []supportFile) (err error) {
	defer func() {
		if r := recover(); r != nil { // outside any request, it would end the process
			slog.Error("support bundle: panic", "panic", r)
			err = errors.New("support bundle: panic")
		}
	}()
	z := zip.NewWriter(w)
	// Half as fast again as the default on a log, for a zip a few per cent larger.
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	for _, f := range files {
		if f.write == nil {
			continue
		}
		entry, err := z.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: at})
		if err == nil {
			err = f.write(entry)
		}
		if err != nil {
			if !errors.Is(err, io.ErrClosedPipe) { // the browser left
				slog.Warn("support bundle: cut short", "file", f.name, "error", err)
			}
			return fmt.Errorf("write %s: %w", f.name, err)
		}
	}
	return z.Close()
}

func logFile(name, about string, l *logfile.Log, since time.Time) supportFile {
	f := supportFile{name: name, about: about, write: func(w io.Writer) error { return l.CopySince(w, since) }}
	switch d := describeLog(l); {
	case l == nil:
		f.write, f.about = nil, "left out: Nexara keeps no log files (LOG_RETENTION is 0)"
	case d.Problem != "":
		f.about += "; lines are missing: " + d.Problem
	case d.Since != nil:
		f.about += ", kept since " + d.Since.Format(time.RFC3339)
	}
	return f
}

// jsonFile gathers a file's content now. One that fails is left out, and about.txt says why.
func jsonFile(name, about string, gather func() (any, error)) supportFile {
	v, err := gather()
	var body []byte
	if err == nil {
		body, err = json.MarshalIndent(v, "", "  ")
	}
	if err != nil {
		slog.Warn("support bundle: a file was left out", "file", name, "error", err)
		return supportFile{name: name, about: "left out: " + strings.ReplaceAll(redact.Text(err.Error()), "\n", "; ")}
	}
	return supportFile{name: name, about: about, write: func(w io.Writer) error {
		_, err := w.Write(append(body, '\n'))
		return err
	}}
}

func (h *SupportHandler) aboutFile(now time.Time, covers string, files []supportFile) supportFile {
	var b bytes.Buffer
	t := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	row := func(label, value string) { _, _ = fmt.Fprintf(t, "%s\t%s\n", label, value) } // to a buffer
	row("Nexara support bundle", now.UTC().Format(time.RFC3339))
	row("Covers", covers)
	row("Version", fmt.Sprintf("%s (commit %s, built %s)", h.Build.Version, h.Build.Commit, h.Build.BuildTime))
	row("Go", runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH)
	row("Running since", h.started.UTC().Format(time.RFC3339))
	row("Log level", h.Config.SlogLevel().String())
	row("", "")
	for _, f := range files {
		row(f.name, f.about)
	}
	_ = t.Flush()
	b.WriteString("\nPasswords, tokens and keys are replaced with (set). Names, email and IP addresses, and URLs\n" +
		"are not: read the files before you share them publicly.\n")
	return supportFile{name: "about.txt", write: func(w io.Writer) error {
		_, err := w.Write(b.Bytes())
		return err
	}}
}
