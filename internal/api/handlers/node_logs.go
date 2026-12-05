package handlers

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// mapLogReadError answers a failed read of a log Proxmox VE 9.2.31 brought. It is
// for a PVE node: only a PVE 501 (a node before 9.2.31) is worded, as `needs` plus
// " on <node>." (e.g. "The access log needs Proxmox VE 9.2.31"); a 503 stays a 503
// (Proxmox is busy reading the log); anything else is mapProxmoxError's.
func mapLogReadError(err error, node, needs string) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case fiber.StatusNotImplemented:
			return fiber.NewError(fiber.StatusNotImplemented, fmt.Sprintf("%s on %s.", needs, node))
		case fiber.StatusServiceUnavailable:
			mapped := mapProxmoxError(err)
			var fe *fiber.Error
			if errors.As(mapped, &fe) {
				fe.Code = fiber.StatusServiceUnavailable
			}
			return mapped
		}
	}
	return mapProxmoxError(err)
}

// accessLogFilterFromParams reads the filters the access log and its statistics
// share, on a node and on a PBS server. A parameter the caller did not name is
// not sent (OptX, never a declared default).
func accessLogFilterFromParams(p *apischema.Params) proxmox.AccessLogQuery {
	q := proxmox.AccessLogQuery{
		AuthID:      p.String("auth_id"),
		AuthIDExact: p.Bool("auth_id_exact"),
		Client:      p.String("client"),
		Method:      p.String("method"),
		Path:        p.String("path"),
		PathGroup:   p.String("path_group"),
		Search:      p.String("search"),
	}
	if n, ok := p.OptInt("min_status"); ok {
		q.MinStatus = int(n)
	}
	if n, ok := p.OptInt("max_status"); ok {
		q.MaxStatus = int(n)
	}
	q.Since = optInt64Ptr(p.OptInt("since"))
	q.Until = optInt64Ptr(p.OptInt("until"))
	return q
}

// accessLogQueryFromParams is the filters with the log's paging: after, cursor
// and limit.
func accessLogQueryFromParams(p *apischema.Params) proxmox.AccessLogQuery {
	q := accessLogFilterFromParams(p)
	q.After, q.Cursor = p.String("after"), p.String("cursor")
	if n, ok := p.OptInt("limit"); ok {
		q.Limit = int(n)
	}
	return q
}

// accessLogStatsQueryFromParams is the filters with the statistics' bucket and top.
func accessLogStatsQueryFromParams(p *apischema.Params) proxmox.AccessLogQuery {
	q := accessLogFilterFromParams(p)
	if n, ok := p.OptInt("bucket"); ok {
		q.Bucket = n
	}
	if n, ok := p.OptInt("top"); ok {
		q.Top = int(n)
	}
	return q
}

// GetNodeAccessLog handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/access-log.
func (h *NodeHandler) GetNodeAccessLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	page, err := pxClient.GetNodeAccessLog(c.Context(), nodeName, accessLogQueryFromParams(p))
	if err != nil {
		slog.Error("node access log read failed", "cluster_id", clusterID, "node", nodeName, "error", err)
		return mapLogReadError(err, nodeName, "The access log needs Proxmox VE "+proxmox.CapAccessLog)
	}
	return c.JSON(page)
}

// GetNodeAccessLogStats handles GET …/nodes/:node_name/access-log/stats.
func (h *NodeHandler) GetNodeAccessLogStats(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	stats, err := pxClient.GetNodeAccessLogStats(c.Context(), nodeName, accessLogStatsQueryFromParams(p))
	if err != nil {
		slog.Error("node access log statistics read failed", "cluster_id", clusterID, "node", nodeName, "error", err)
		return mapLogReadError(err, nodeName, "The access log statistics need Proxmox VE "+proxmox.CapAccessLog)
	}
	return c.JSON(stats)
}

// aptHistoryQueryFromParams reads the filters of an apt history route, which a
// node and a PBS server share.
func aptHistoryQueryFromParams(p *apischema.Params) proxmox.AptHistoryQuery {
	q := proxmox.AptHistoryQuery{Package: p.String("package")}
	if n, ok := p.OptInt("limit"); ok {
		q.Limit = int(n)
	}
	q.Since = optInt64Ptr(p.OptInt("since"))
	q.Until = optInt64Ptr(p.OptInt("until"))
	return q
}

// GetNodeAptHistory handles GET …/nodes/:node_name/apt/history.
func (h *NodeHandler) GetNodeAptHistory(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entries, err := pxClient.GetNodeAptHistory(c.Context(), nodeName, aptHistoryQueryFromParams(p))
	if err != nil {
		slog.Error("node apt history read failed", "cluster_id", clusterID, "node", nodeName, "error", err)
		return mapLogReadError(err, nodeName, "The update history needs Proxmox VE "+proxmox.CapAPTHistory)
	}
	return RespondItems(c, entries)
}

// GetNodeAptTransactionChangelogs handles GET …/nodes/:node_name/apt/transaction-changelogs.
func (h *NodeHandler) GetNodeAptTransactionChangelogs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	groups, err := pxClient.GetNodeAptTransactionChangelogs(c.Context(), nodeName, p.Int("start_time"), int(p.Int("start_index")))
	if err != nil {
		slog.Error("node transaction changelogs read failed", "cluster_id", clusterID, "node", nodeName, "error", err)
		return mapLogReadError(err, nodeName, "The transaction's changelogs need Proxmox VE "+proxmox.CapAPTHistory)
	}
	return RespondItems(c, groups)
}

// GetNodeAptTermlog handles GET …/nodes/:node_name/apt/termlog, answered as
// {"text"}: always the styled form, which the page renders and escapes.
func (h *NodeHandler) GetNodeAptTermlog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	text, err := pxClient.GetNodeAptTermlog(c.Context(), nodeName, p.Int("start_time"), int(p.Int("start_index")), true)
	if err != nil {
		slog.Error("node apt termlog read failed", "cluster_id", clusterID, "node", nodeName, "error", err)
		return mapLogReadError(err, nodeName, "The terminal log needs Proxmox VE "+proxmox.CapAPTHistory)
	}
	return c.JSON(fiber.Map{"text": text})
}

// GetNodeAptInstalledChangelog handles GET …/nodes/:node_name/apt/installed-changelog.
func (h *NodeHandler) GetNodeAptInstalledChangelog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, nodeName, err := clusterAndNodeName(p)
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	entries, err := pxClient.GetNodeAptInstalledChangelog(c.Context(), nodeName, p.String("name"), p.String("since_version"), p.String("to_version"))
	if err != nil {
		slog.Error("node installed changelog read failed", "cluster_id", clusterID, "node", nodeName, "error", err)
		return mapLogReadError(err, nodeName, "The installed changelog needs Proxmox VE "+proxmox.CapAPTHistory)
	}
	return RespondItems(c, entries)
}
