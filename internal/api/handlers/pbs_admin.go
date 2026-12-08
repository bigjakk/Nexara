package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The server page's administration (Phase 5, group BA): services, logs,
// updates, changelogs and repositories of a PBS server, each a route of
// registry_pbs_admin.go. Every one is gated on the server's host (resource
// pbs, requirePBSHostPerm) and speaks to the one node a PBS has, "localhost".

// pbsServiceVerbs are the words a service task is described and audited with.
var pbsServiceVerbs = map[string]string{
	"start": "Start", "stop": "Stop", "restart": "Restart", "reload": "Reload",
}

// GetPBSServices handles GET /api/v1/pbs-servers/:pbs_id/services: PBS's
// services with their state (Sys.Audit on /system/services).
func (h *BackupHandler) GetPBSServices(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	services, err := client.GetServices(ctx)
	if err != nil {
		return mapPBSHostError(err, "services")
	}
	return RespondItems(c, services)
}

// RunPBSService handles POST /api/v1/pbs-servers/:pbs_id/services/:service/:action:
// start, stop, restart or reload one service. PBS runs it as a task
// (srv<action>), which is tracked; the call needs Sys.Modify on
// /system/services/{service}.
func (h *BackupHandler) RunPBSService(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	// The schema's enum is proxmox.PBSServiceCommands, so an action outside
	// the four is a 400 before this runs.
	service, action := p.String("service"), p.String("action")
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	upid, err := client.RunServiceCommand(c.Context(), service, action)
	if err != nil {
		return mapPBSHostError(err, "services-act")
	}
	h.trackPBSTask(c, pbsTaskParams{
		Cluster: scope, PBSID: pbsID, Action: "pbs_service_" + action, UPID: upid,
		Description: pbsServiceVerbs[action] + " service " + service,
		Extra:       map[string]any{"service": service, "resource_name": service},
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// pbsTimeTimeout bounds the clock read that renders a relative syslog window:
// best-effort, since a failure degrades to UTC and the read itself goes on.
const pbsTimeTimeout = nodeTimeTimeout

// pbsHostOffset is the PBS server's UTC offset, read from its clock (open to any
// token, src/api2/node/time.rs); UTC when it cannot be read or is implausible.
func pbsHostOffset(ctx context.Context, client *proxmox.PBSClient) time.Duration {
	nt, err := client.GetTime(ctx)
	if err != nil || nt == nil {
		slog.Warn("could not read the PBS server's time; treating syslog timestamps as UTC", "error", err)
		return 0
	}
	offset, ok := utcOffsetFrom(proxmox.NodeTime(*nt))
	if !ok {
		slog.Warn("PBS reported an implausible UTC offset; treating syslog timestamps as UTC", "offset", offset)
		return 0
	}
	return offset
}

// pbsJournalFilterRefusal refuses, before PBS is asked, the journal filters a
// server known to be older than 4.2.3 would refuse as unknown parameters. A
// server whose version cannot be read is asked, and judges for itself.
func pbsJournalFilterRefusal(ctx context.Context, client *proxmox.PBSClient, sent []string) error {
	if len(sent) == 0 {
		return nil
	}
	ver, err := client.GetVersion(ctx)
	if err != nil {
		return nil
	}
	if _, _, _, ok := proxmox.ParseVersion(ver.Full()); ok && !proxmox.VersionAtLeast(ver.Full(), proxmox.CapPBSJournalFilters) {
		return fiber.NewError(fiber.StatusBadRequest, strings.Join(sent, ", ")+
			" requires Proxmox Backup Server "+proxmox.CapPBSJournalFilters+" or newer")
	}
	return nil
}

// GetPBSJournal handles GET /api/v1/pbs-servers/:pbs_id/journal: the server's
// systemd journal by line count or cursor (Sys.Audit on /system/log). It and
// GetPBSSyslog ask manage, not view: PBS writes the error text of a failed
// notification Test there (proxmox-notify), which a webhook template can fill
// with a secret. A task's own log (view:backup) is not covered by this gate.
func (h *BackupHandler) GetPBSJournal(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "manage"); err != nil {
		return err
	}
	opts, structured, err := journalOptionsFromParams(p)
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	if err := pbsJournalFilterRefusal(ctx, client, journalFiltersSent(opts, structured)); err != nil {
		return err
	}
	if structured {
		records, err := client.GetJournalRecords(ctx, opts)
		if err != nil {
			return mapPBSHostError(err, "log")
		}
		return c.JSON(records)
	}
	lines, err := client.GetJournal(ctx, opts)
	if err != nil {
		return mapPBSHostError(err, "log")
	}
	return RespondItems(c, lines)
}

// GetPBSSyslog handles GET /api/v1/pbs-servers/:pbs_id/syslog: a page of the
// server's syslog over a time window (Sys.Audit on /system/log). A relative
// since or until is rendered in the server's own clock.
func (h *BackupHandler) GetPBSSyslog(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	// manage, as the journal (see GetPBSJournal).
	if _, err := h.requirePBSHostPerm(c, pbsID, "manage"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	since, until, err := resolveSyslogWindow(p.String("since"), p.String("until"), func() time.Duration {
		tctx, cancelTime := context.WithTimeout(ctx, pbsTimeTimeout)
		defer cancelTime()
		return pbsHostOffset(tctx, client)
	})
	if err != nil {
		return err
	}
	entries, total, err := client.GetSyslog(ctx, int(p.Int("start")), int(p.Int("limit")), since, until, p.String("service"))
	if err != nil {
		return mapPBSHostError(err, "log")
	}
	return RespondList(c, entries, int64(total))
}

// GetPBSPackages handles GET /api/v1/pbs-servers/:pbs_id/packages: the pending
// updates (Sys.Audit on /).
func (h *BackupHandler) GetPBSPackages(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	updates, err := client.GetAptUpdates(ctx)
	if err != nil {
		return mapPBSHostError(err, "apt-read")
	}
	return RespondItems(c, updates)
}

// RefreshPBSPackages handles POST /api/v1/pbs-servers/:pbs_id/packages/refresh:
// apt-get update on the server, PBS's Updates › Refresh, a task (aptupdate)
// that needs Sys.Modify on /. notify and quiet are sent only when set.
func (h *BackupHandler) RefreshPBSPackages(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	upid, err := client.UpdateAptDatabase(c.Context(), proxmox.AptUpdateOptions{
		Notify: p.Bool("notify"),
		Quiet:  p.Bool("quiet"),
	})
	if err != nil {
		return mapPBSHostError(err, "apt-write")
	}
	h.trackPBSTask(c, pbsTaskParams{
		Cluster: scope, PBSID: pbsID, Action: "pbs_apt_update", UPID: upid,
		Description: "Refresh package lists",
	})
	return c.JSON(fiber.Map{"status": "ok", "upid": upid})
}

// GetPBSPackageVersions handles GET /api/v1/pbs-servers/:pbs_id/packages/versions:
// the installed versions of PBS's important packages, ExtraInfo naming what is
// running (Sys.Audit on /).
func (h *BackupHandler) GetPBSPackageVersions(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	versions, err := client.GetAptVersions(ctx)
	if err != nil {
		return mapPBSHostError(err, "apt-read")
	}
	return RespondItems(c, versions)
}

// GetPBSPackageChangelog handles GET /api/v1/pbs-servers/:pbs_id/packages/changelog:
// one package's changelog as text, as {changelog}. PBS downloads it from the
// repositories, so it asks Sys.Modify on /, as a refresh does.
func (h *BackupHandler) GetPBSPackageChangelog(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "manage"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	text, err := client.GetAptChangelog(c.Context(), p.String("name"), p.String("version"))
	if err != nil {
		return mapPBSHostError(err, "apt-write")
	}
	return c.JSON(fiber.Map{"changelog": text})
}

// pbsChangelogsResponse is the list envelope with whether the server has the
// call: Offered is false for a PBS older than apt/update-changelogs, which
// answers 404 or 501, and Items is then empty.
type pbsChangelogsResponse struct {
	Items   []proxmox.AptChangelogGroup `json:"items"`
	Total   int64                       `json:"total"`
	Offered bool                        `json:"offered"`
}

// pbsCallNotOffered reports whether PBS answered a call it does not have: a 404
// for a path it does not serve or a 501, as an older server does for a call
// added later.
func pbsCallNotOffered(err error) bool {
	var apiErr *proxmox.APIError
	return errors.Is(err, proxmox.ErrNotFound) ||
		(errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotImplemented)
}

// GetPBSPackageChangelogs handles GET /api/v1/pbs-servers/:pbs_id/packages/changelogs:
// the changelog entries of every pending update, grouped by source package. A
// server that lacks the call answers {offered: false} rather than failing.
func (h *BackupHandler) GetPBSPackageChangelogs(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "manage"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	groups, err := client.GetAptUpdateChangelogs(c.Context())
	if pbsCallNotOffered(err) {
		return c.JSON(pbsChangelogsResponse{Items: []proxmox.AptChangelogGroup{}})
	}
	if err != nil {
		return mapPBSHostError(err, "apt-write")
	}
	if groups == nil {
		groups = []proxmox.AptChangelogGroup{}
	}
	return c.JSON(pbsChangelogsResponse{Items: groups, Total: int64(len(groups)), Offered: true})
}

// pbsAptStalePhrases are PBS's two words for a repository change made on a
// stale read: the common digest (detect_modification) and the file's own on write.
var pbsAptStalePhrases = append([]string{"digest mismatch"}, staleDigestPhrases...)

// mapPBSAptWriteError answers a failed repository write: a stale digest is 409,
// PBS's refusal names the privilege, anything else is mapProxmoxError's.
func mapPBSAptWriteError(err error) error {
	if errors.Is(err, proxmox.ErrForbidden) {
		return mapPBSHostError(err, "apt-write")
	}
	return pbsClientRefusal(err, mapProxmoxDieError(fiber.StatusConflict, pbsConfigChangedMessage, pbsAptStalePhrases, err))
}

// GetPBSAptRepositories handles GET /api/v1/pbs-servers/:pbs_id/apt/repositories:
// the repository files, the standard repositories and their status, and the
// digest to send back with a change (Sys.Audit on /).
func (h *BackupHandler) GetPBSAptRepositories(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()

	repos, err := client.GetAptRepositories(ctx)
	if err != nil {
		return mapPBSHostError(err, "apt-read")
	}
	return c.JSON(repos)
}

// AddPBSAptRepository handles PUT /api/v1/pbs-servers/:pbs_id/apt/repositories:
// adds one of the standard repositories by handle (Sys.Modify on /).
func (h *BackupHandler) AddPBSAptRepository(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	handle := p.String("handle")
	if err := client.AddAptStandardRepository(c.Context(), handle, p.String("digest")); err != nil {
		return mapPBSAptWriteError(err)
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_apt_repository_added",
		map[string]any{"handle": handle, "resource_name": handle})
	return c.JSON(fiber.Map{"status": "ok"})
}

// SetPBSAptRepository handles POST /api/v1/pbs-servers/:pbs_id/apt/repositories:
// enables or disables one entry, named by its file and index (Sys.Modify on /).
func (h *BackupHandler) SetPBSAptRepository(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	path, index := p.String("path"), int(p.Int("index"))
	var enabled *bool
	if on, supplied := p.OptBool("enabled"); supplied {
		enabled = &on
	}
	if err := client.SetAptRepository(c.Context(), path, index, enabled, p.String("digest")); err != nil {
		return mapPBSAptWriteError(err)
	}
	details := map[string]any{"path": path, "index": index, "resource_name": path}
	if enabled != nil {
		details["enabled"] = *enabled
	}
	h.auditPBS(c, scope, pbsID, "", "pbs_apt_repository_changed", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
