package handlers

import (
	"regexp"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// nodeReportTimeout bounds the Proxmox call behind GetNodeReport on the
// uncached path.
//
// `pvereport` shells out to a long list of commands on the node — pvesm, zpool,
// lvs, pveversion, a dump of /etc/pve and more — so it routinely takes tens of
// seconds on a busy host and the default client timeout is not enough.
//
// It applies only when CreateProxmoxClient falls through to building a client:
// a cached client keeps the cache's own timeout (proxmox.CachedClientTimeout,
// currently 5 minutes) and ignores this, which the server does wire up. Both
// bounds are comfortably longer than a report takes, so the request is bounded
// either way — but this constant is not the number in force in production.
const nodeReportTimeout = 3 * time.Minute

// GetNodeReport handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/report.
//
// It returns the node's `pvereport` bundle as a plain-text download — the
// artefact to attach when asking for help with a cluster, so an operator does
// not have to SSH in to produce one.
//
// Gated on manage:node rather than view:node, and audited. The bundle is a full
// disclosure of the host: storage configuration including backing paths,
// network layout, the installed package inventory and every guest's config. A
// read-only account that can legitimately watch a node's CPU graph has no
// business exporting all of that, so this sits with the other operator actions
// (evacuate, reboot, shutdown) that migration 000044 defined manage:node for.
func (h *NodeHandler) GetNodeReport(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}

	pxClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID, nodeReportTimeout)
	if err != nil {
		return err
	}

	// The datacenter notes in the bundle are read under manage:cluster elsewhere
	// (GetDescription). A failed check fails the download.
	canManageCluster, err := hasClusterPerm(c, "manage", "cluster", clusterID)
	if err != nil {
		return err
	}

	report, err := pxClient.GetNodeReport(c.Context(), nodeName)
	if err != nil {
		// Mapped rather than flattened to 502: the likeliest real failure is the
		// cluster's API token lacking Sys.Audit on this node, and mapProxmoxError
		// surfaces Proxmox's own sentence with a 403 instead of an opaque gateway
		// error the operator cannot act on.
		return mapProxmoxError(err)
	}

	// Audited after the fetch succeeds: a failed attempt produced no
	// disclosure, and recording it as one would misreport what happened.
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "node", nodeName, "download_report", nil)

	c.Set("Content-Type", "text/plain; charset=utf-8")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Disposition", "attachment; filename=\""+nodeReportFilename(nodeName)+"\"")
	return c.SendString(redactPVEReport(report, canManageCluster))
}

// nodeReportFilename builds the download filename for a node's report.
func nodeReportFilename(nodeName string) string {
	return reportFilename("nexara-report", nodeName, time.Now())
}

// reportFilename builds a report's download filename, prefix-name-<UTC stamp>.txt.
//
// The name reaches a Content-Disposition header here, so everything that
// is not plainly safe in a quoted filename is folded to "-". That covers the
// header-injection characters (CR, LF, ") as a class rather than by listing
// them, and keeps the result a sane filename on every platform. An empty or
// fully-stripped name still yields a usable download rather than a bare
// extension.
func reportFilename(prefix, name string, t time.Time) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '-', r == '_', r == '.':
			return r
		default:
			return '-'
		}
	}, name)

	safe = strings.Trim(safe, "-.")
	if safe == "" {
		safe = "node"
	}
	return prefix + "-" + safe + "-" + t.UTC().Format("20060102-150405") + ".txt"
}

// pvereport redacts credentials itself only from pve-manager 9.2.29 (PVE/Report.pm
// redact_credentials and the schema-driven config redaction), so the rules are
// applied here on every version; on a newer one they find nothing left.
var (
	pveReportCipassword = regexp.MustCompile(`^(\s*cipassword:\s*)\S.*$`)
	pveReportSDNSecret  = regexp.MustCompile(`^(\s+(?:token|key)\s+)\S.*$`)

	// A credential-named name=value pair, as Report.pm's $credential_name_re.
	// RE2 has no look-behind: group 1 is the character before the name.
	pveReportCredName = `(?:(?:[a-z0-9]+_)*(?:password2?|passwd|pass|secret|token)(?:_[a-z0-9]+)*|(?:[a-z0-9]+_)+key)`
	pveReportPair     = regexp.MustCompile(`(?i)(^|[^a-z0-9])(` + pveReportCredName + `=)(?:,,|[^\s,])+`)
	pveReportEnv      = regexp.MustCompile(`(?i)^((?:lxc\.environment(?:\.\w+)?(?::|\s*=)|env:)\s*` + pveReportCredName + `=).+$`)
	pveReportOption   = regexp.MustCompile(`(?i)password|passwd|secret|token|key`)
)

// redactPVEReport masks what the node's `pvereport` bundle prints in clear: the
// subscription key, server ID and signature; the credentials of any URL; a
// guest's cloud-init password; SDN IPAM and DNS tokens and keys; container
// environment variables and name=value pairs (mount options) named like a
// credential; and the values of `ceph config dump` options named like one. The
// datacenter's notes (datacenter.cfg comment lines, readable under
// manage:cluster) are blanked unless canManageCluster. Each command's rules
// apply only to its own output.
func redactPVEReport(report string, canManageCluster bool) string {
	lines := strings.Split(report, "\n")
	section, notes := "", false
	cephValueFrom, cephOptionFrom, cephOptionTo := -1, -1, -1
	for i, line := range lines {
		if notes {
			if strings.HasPrefix(line, "#") {
				lines[i] = "#"
				continue
			}
			notes = false
		}
		if strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "==== ") {
			section = line
			cephValueFrom = -1
			notes = !canManageCluster && line == "# cat /etc/pve/datacenter.cfg"
			if notes {
				continue
			}
		}
		switch {
		case strings.HasPrefix(section, "# pvesubscription get") && pbsReportSubscriptionLine.MatchString(line):
			line = pbsReportSubscriptionLine.ReplaceAllString(line, "${1}"+pbsReportMarker)
		case strings.HasPrefix(section, "# cat /etc/pve/sdn/") && pveReportSDNSecret.MatchString(line) &&
			(strings.HasSuffix(section, "/ipams.cfg") || strings.HasSuffix(section, "/dns.cfg")):
			line = pveReportSDNSecret.ReplaceAllString(line, "${1}"+pbsReportMarker)
		case section == "# ceph config dump":
			line, cephOptionFrom, cephOptionTo, cephValueFrom = redactCephConfigRow(line, cephOptionFrom, cephOptionTo, cephValueFrom)
		}
		// Anywhere: a guest's own notes (stored as "# " lines) look like a command
		// header and would end its section before a plain cipassword.
		line = pveReportCipassword.ReplaceAllString(line, "${1}"+pbsReportMarker)
		line = pveReportEnv.ReplaceAllString(line, "${1}"+pbsReportMarker)
		line = pveReportPair.ReplaceAllString(line, "${1}${2}"+pbsReportMarker)
		lines[i] = pbsReportURLUserinfo.ReplaceAllString(line, "${1}"+pbsReportMarker+"@")
	}
	return strings.Join(lines, "\n")
}

// redactCephConfigRow masks the VALUE column of a `ceph config dump` row whose
// OPTION names a credential. The header line gives the column offsets, which it
// returns (option start, value start, and value end or -1 for none) for the rows.
func redactCephConfigRow(line string, optFrom, optTo, valFrom int) (masked string, newOptFrom, newOptTo, newValFrom int) {
	if o, v := strings.Index(line, "OPTION"), strings.Index(line, "VALUE"); strings.HasPrefix(strings.TrimSpace(line), "WHO") && o >= 0 && v > o {
		optFrom, optTo, valFrom = o, v, v
		return line, optFrom, optTo, valFrom
	}
	if valFrom < 0 || len(line) <= valFrom || !pveReportOption.MatchString(line[optFrom:min(optTo, len(line))]) {
		return line, optFrom, optTo, valFrom
	}
	return line[:valFrom] + pbsReportMarker, optFrom, optTo, valFrom
}
