package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// mapPBSLogReadError answers a failed read of a log the PBS 4.2.15 brought. A
// server before it has no such route (404) or answers 501: either says what the
// screen needs ("The access log needs Proxmox Backup Server 4.2.15 or newer.")
// rather than "not found". A 503, PBS busy reading the log, stays a 503 for the
// caller to retry; anything else is mapPBSHostError's.
//
// A 404 means the route is missing only on the reads that name no object. The
// reads of one transaction or package (named) answer 404 for a missing one on a
// server that has the routes, so there it counts only when the server is known
// to be older than the floor.
func mapPBSLogReadError(ctx context.Context, client *proxmox.PBSClient, err error, needID, needs string, named bool) error {
	var apiErr *proxmox.APIError
	notImplemented := errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotImplemented
	if notImplemented || (pbsCallNotOffered(err) && (!named || pbsKnownBelow(ctx, client, proxmox.CapPBSAPTHistory))) {
		return fiber.NewError(fiber.StatusNotImplemented, needs+" or newer.")
	}
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusServiceUnavailable {
		mapped := mapPBSHostError(err, needID)
		var fe *fiber.Error
		if errors.As(mapped, &fe) {
			fe.Code = fiber.StatusServiceUnavailable
		}
		return mapped
	}
	return mapPBSHostError(err, needID)
}

// pbsKnownBelow is whether the server's version is read and below floor.
func pbsKnownBelow(ctx context.Context, client *proxmox.PBSClient, floor string) bool {
	// The read's own budget may be spent by now.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	ver, err := client.GetVersion(ctx)
	return err == nil && nodeKnownOlder(ver.Full(), floor)
}

// pbsReadClient is the start of a view:pbs read: the gate, the server's client
// and the read's time budget.
func (h *BackupHandler) pbsReadClient(c fiber.Ctx, p *apischema.Params) (*proxmox.PBSClient, context.Context, context.CancelFunc, error) {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return nil, nil, nil, err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return nil, nil, nil, err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return nil, nil, nil, err
	}
	ctx, cancel := h.readContext(c)
	return client, ctx, cancel, nil
}

// GetPBSAccessLog handles GET /api/v1/pbs-servers/:pbs_id/access-log
// (Sys.Audit on /system/log).
func (h *BackupHandler) GetPBSAccessLog(c fiber.Ctx, p *apischema.Params) error {
	client, ctx, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	defer cancel()
	page, err := client.GetAccessLog(ctx, accessLogQueryFromParams(p), p.String("user_agent"))
	if err != nil {
		return mapPBSLogReadError(ctx, client, err, "access-log", "The access log needs Proxmox Backup Server "+proxmox.CapPBSAccessLog, false)
	}
	return c.JSON(page)
}

// GetPBSAccessLogStats handles GET …/access-log/stats.
func (h *BackupHandler) GetPBSAccessLogStats(c fiber.Ctx, p *apischema.Params) error {
	client, ctx, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	defer cancel()
	stats, err := client.GetAccessLogStats(ctx, accessLogStatsQueryFromParams(p), p.String("user_agent"))
	if err != nil {
		return mapPBSLogReadError(ctx, client, err, "access-log", "The access log statistics need Proxmox Backup Server "+proxmox.CapPBSAccessLog, false)
	}
	return c.JSON(stats)
}

func pbsAptNeeds(what string) string {
	return fmt.Sprintf("%s needs Proxmox Backup Server %s", what, proxmox.CapPBSAPTHistory)
}

// GetPBSAptHistory handles GET …/apt/history (Sys.Audit on /).
func (h *BackupHandler) GetPBSAptHistory(c fiber.Ctx, p *apischema.Params) error {
	client, ctx, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	defer cancel()
	entries, err := client.GetAptHistory(ctx, aptHistoryQueryFromParams(p))
	if err != nil {
		return mapPBSLogReadError(ctx, client, err, "update-history", pbsAptNeeds("The update history"), false)
	}
	return RespondItems(c, entries)
}

// GetPBSAptTransactionChangelogs handles GET …/apt/transaction-changelogs.
func (h *BackupHandler) GetPBSAptTransactionChangelogs(c fiber.Ctx, p *apischema.Params) error {
	client, _, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	// A transaction's changelogs are read from the installed packages' local changelog files, which can be many: not the 5 s read budget.
	cancel()
	groups, err := client.GetAptTransactionChangelogs(c.Context(), p.Int("start_time"), int(p.Int("start_index")))
	if err != nil {
		return mapPBSLogReadError(c.Context(), client, err, "update-history", pbsAptNeeds("The transaction's changelogs"), true)
	}
	return RespondItems(c, groups)
}

// GetPBSAptTermlog handles GET …/apt/termlog, answered as {"text"}: always the
// styled form, which the page renders and escapes. PBS asks Sys.Audit on
// /system/log for it, not on /.
func (h *BackupHandler) GetPBSAptTermlog(c fiber.Ctx, p *apischema.Params) error {
	client, ctx, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	defer cancel()
	text, err := client.GetAptTermlog(ctx, p.Int("start_time"), int(p.Int("start_index")), true)
	if err != nil {
		return mapPBSLogReadError(ctx, client, err, "update-history-termlog", pbsAptNeeds("The terminal log"), true)
	}
	return c.JSON(fiber.Map{"text": text})
}

// GetPBSAptInstalledChangelog handles GET …/apt/installed-changelog.
func (h *BackupHandler) GetPBSAptInstalledChangelog(c fiber.Ctx, p *apischema.Params) error {
	client, ctx, cancel, err := h.pbsReadClient(c, p)
	if err != nil {
		return err
	}
	defer cancel()
	entries, err := client.GetAptInstalledChangelog(ctx, p.String("name"), p.String("since_version"), p.String("to_version"))
	if err != nil {
		return mapPBSLogReadError(ctx, client, err, "update-history", pbsAptNeeds("The installed changelog"), true)
	}
	return RespondItems(c, entries)
}
