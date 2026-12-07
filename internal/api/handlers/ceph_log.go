package handlers

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// cephLogPage is one page of the Ceph log and the node it came from.
type cephLogPage struct {
	Node  string
	Lines []proxmox.SyslogEntry
	Total int
}

type cephLogResponse struct {
	Node  string                `json:"node"`
	Lines []proxmox.SyslogEntry `json:"lines"`
	Total int                   `json:"total"`
}

// logNode is the node the log is read from when none is named: the first one
// running a monitor, since only a monitor's node has a ceph.log (any other
// answers "unable to open file"). "" means none could be found, and the caller
// walks the members instead.
func (h *CephHandler) logNode(c fiber.Ctx, clusterID uuid.UUID) string {
	mons, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephMonitors)
	if err != nil {
		return ""
	}
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return ""
	}
	for _, running := range []bool{true, false} {
		for _, m := range mons {
			if (m.State == "running") != running {
				continue
			}
			for _, n := range nodes {
				if n.Name == m.Host {
					return m.Host
				}
			}
		}
	}
	return ""
}

// GetLog handles GET /api/v1/clusters/:cluster_id/ceph/log. With node, that
// node's cluster log; without, the first node running a monitor (logNode), else
// the first member running Ceph (cephWalk). The
// page is the newest by default (start -1), as Proxmox's own log view opens.
func (h *CephHandler) GetLog(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	start, limit := int(p.Int("start")), int(p.Int("limit"))
	read := func(client *proxmox.Client, ctx context.Context, node string) (cephLogPage, error) {
		lines, total, err := client.GetCephLog(ctx, node, start, limit)
		return cephLogPage{Node: node, Lines: lines, Total: total}, err
	}
	var page cephLogPage
	if node, ok := p.OptString("node"); ok {
		px, err := h.createProxmoxClient(c, clusterID)
		if err != nil {
			return err
		}
		if page, err = read(px, c.Context(), node); err != nil {
			if proxmox.IsCephNotInstalled(err) {
				return slugError{slug: CephNotInstalledCode, err: fiber.NewError(fiber.StatusConflict,
					"That node runs no Ceph, so it has no Ceph log")}
			}
			return mapProxmoxError(err)
		}
	} else if node := h.logNode(c, clusterID); node != "" {
		px, err := h.createProxmoxClient(c, clusterID)
		if err != nil {
			return err
		}
		if page, err = read(px, c.Context(), node); err != nil {
			return mapProxmoxError(err)
		}
	} else if page, _, _, err = cephWalk(h, c, clusterID, false, read); err != nil {
		return err
	}
	if page.Lines == nil {
		page.Lines = []proxmox.SyslogEntry{}
	}
	return c.JSON(cephLogResponse(page))
}
