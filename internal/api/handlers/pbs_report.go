package handlers

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// pbsReportTimeout bounds the PBS call behind GetPBSReport on the uncached
// path, as nodeReportTimeout does for a node: PBS runs a list of commands to
// build the report.
const pbsReportTimeout = 3 * time.Minute

// GetPBSReport handles GET /api/v1/pbs-servers/:pbs_id/report: the server's
// system report as a plain-text download. It is gated on manage:pbs, not
// view:pbs, and audited without its content: the report discloses the host's
// configuration. PBS wraps the text in its JSON envelope, so it is buffered
// (bounded by the client's response cap), not streamed.
func (h *BackupHandler) GetPBSReport(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}
	client, err := h.createPBSClientWithTimeout(c, pbsID, pbsReportTimeout)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), pbsReportTimeout)
	defer cancel()
	report, err := client.GetReport(ctx)
	if err != nil {
		return mapPBSHostError(err, "status")
	}

	// After the fetch, as the node report is: a failed attempt disclosed nothing.
	h.auditPBS(c, scope, pbsID, "", "pbs_report_downloaded", nil)

	c.Set("Content-Type", "text/plain; charset=utf-8")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Cache-Control", "no-store")
	c.Set("Content-Disposition", "attachment; filename=\""+reportFilename("nexara-pbs-report", server.Name, time.Now())+"\"")
	return c.SendString(redactPBSReport(report))
}

// pbsReportMarker replaces a secret in the report.
const pbsReportMarker = "<redacted>"

// pbsReportPasswordLine matches a "password <value>" line, as SectionConfig
// writes remote.cfg (indented by a tab or spaces), wherever it appears.
var pbsReportPasswordLine = regexp.MustCompile(`(?i)^(\s*password\s+)\S.*$`)

// pbsReportSubscriptionLine matches a subscription's key, serverid or
// signature, bare or in the table `proxmox-backup-manager subscription get`
// prints (a border and a column gap before the value).
var pbsReportSubscriptionLine = regexp.MustCompile(`(?i)^(\s*[|│]?\s*(?:key|serverid|signature)\s*[|│:]?\s+)\S.*$`)

// pbsReportProxyLine matches the user:password@ of node.cfg's http-proxy, with
// or without a scheme.
var pbsReportProxyLine = regexp.MustCompile(`(?i)^(\s*http-proxy\s*[:=]?\s*(?:[a-z][a-z0-9+.-]*://)?)[^\s/@]+@`)

// pbsReportURLUserinfo matches the user:password@ of a URL.
var pbsReportURLUserinfo = regexp.MustCompile(`(?i)(\b[a-z][a-z0-9+.-]*://)[^\s/@]+@`)

// redactPBSReport blanks what PBS's own report prints in clear (proxmox-backup
// src/server/report.rs): every "password" line (remote.cfg, whatever its
// section or a stray comment before it), the subscription key, server id and
// signature in the `subscription get` output, and the credentials of any URL,
// http-proxy included. The key, serverid and signature lines are matched only
// in that command's output, so another file's line that begins "key" stays.
func redactPBSReport(report string) string {
	lines := strings.Split(report, "\n")
	inSubscription := false
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "### "), strings.HasPrefix(line, "$ `"):
			inSubscription = strings.HasPrefix(line, "$ `proxmox-backup-manager subscription get`")
		}
		switch {
		case pbsReportPasswordLine.MatchString(line):
			line = pbsReportPasswordLine.ReplaceAllString(line, "${1}"+pbsReportMarker)
		case pbsReportProxyLine.MatchString(line):
			line = pbsReportProxyLine.ReplaceAllString(line, "${1}"+pbsReportMarker+"@")
		case inSubscription && pbsReportSubscriptionLine.MatchString(line):
			line = pbsReportSubscriptionLine.ReplaceAllString(line, "${1}"+pbsReportMarker)
		}
		lines[i] = pbsReportURLUserinfo.ReplaceAllString(line, "${1}"+pbsReportMarker+"@")
	}
	return strings.Join(lines, "\n")
}
