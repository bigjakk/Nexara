package handlers

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// sdnStatusNodeTimeout bounds one node's read, so a hung node cannot hold the
// view open.
const sdnStatusNodeTimeout = 10 * time.Second

// sdnStatusNode is one node's zone statuses, or the reason they were not read.
// An unreadable node is never reported as an empty one.
type sdnStatusNode struct {
	Node  string                `json:"node"`
	Zones []proxmox.SDNNodeZone `json:"zones"`
	Error string                `json:"error,omitempty"`
	// Offline is a node Nexara knows is down: it is listed, not asked.
	Offline bool `json:"offline,omitempty"`
}

// SDNStatus handles GET /api/v1/clusters/:cluster_id/sdn/status: every node,
// an offline one marked and not asked, with the status of each zone on it. Proxmox lists the
// zones the token holds SDN.Audit on.
func (h *NetworkHandler) SDNStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list nodes")
	}
	results := make([]sdnStatusNode, len(nodes))
	reqCtx := c.Context()
	var wg sync.WaitGroup
	for i, n := range nodes {
		name := n.Name
		results[i] = sdnStatusNode{Node: name, Zones: []proxmox.SDNNodeZone{}}
		if n.Status == "offline" {
			results[i].Offline = true
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(reqCtx, sdnStatusNodeTimeout)
			defer cancel()
			zones, err := pxClient.GetNodeSDNZones(ctx, name)
			if err != nil {
				results[i].Error = "could not read this node's SDN status"
				slog.Warn("SDN status: node read failed", "node", name, "error", err)
				return
			}
			if zones != nil {
				results[i].Zones = zones
			}
		}()
	}
	wg.Wait()
	return c.JSON(fiber.Map{"nodes": results})
}

// sdnNodeRead is the shared shape of the four per-node reads: the client for
// the cluster, one call bounded like the fan-out's, the answer as a list. The
// node is checked against the cluster before this runs (the registry).
func sdnNodeRead[T any](h *NetworkHandler, c fiber.Ctx, p *apischema.Params, read func(context.Context, *proxmox.Client, string) ([]T, error)) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(c.Context(), sdnStatusNodeTimeout)
	defer cancel()
	out, err := read(ctx, pxClient, p.String("node_name"))
	if err != nil {
		return mapProxmoxError(err)
	}
	if out == nil {
		out = []T{}
	}
	return RespondItems(c, out)
}

// SDNZoneContent handles GET …/sdn/zones/:zone/nodes/:node_name/content.
func (h *NetworkHandler) SDNZoneContent(c fiber.Ctx, p *apischema.Params) error {
	return sdnNodeRead(h, c, p, func(ctx context.Context, px *proxmox.Client, node string) ([]proxmox.SDNZoneContentVNet, error) {
		return px.GetNodeSDNZoneContent(ctx, node, p.String("zone"))
	})
}

// SDNZoneBridges handles GET …/sdn/zones/:zone/nodes/:node_name/bridges.
func (h *NetworkHandler) SDNZoneBridges(c fiber.Ctx, p *apischema.Params) error {
	return sdnNodeRead(h, c, p, func(ctx context.Context, px *proxmox.Client, node string) ([]proxmox.SDNBridge, error) {
		return px.GetNodeSDNZoneBridges(ctx, node, p.String("zone"))
	})
}

// SDNZoneIPVRF handles GET …/sdn/zones/:zone/nodes/:node_name/ip-vrf.
func (h *NetworkHandler) SDNZoneIPVRF(c fiber.Ctx, p *apischema.Params) error {
	return sdnNodeRead(h, c, p, func(ctx context.Context, px *proxmox.Client, node string) ([]proxmox.SDNIPVRFRoute, error) {
		return px.GetNodeSDNZoneIPVRF(ctx, node, p.String("zone"))
	})
}

// SDNVNetMACVRF handles GET …/sdn/vnets/:vnet/nodes/:node_name/mac-vrf.
func (h *NetworkHandler) SDNVNetMACVRF(c fiber.Ctx, p *apischema.Params) error {
	return sdnNodeRead(h, c, p, func(ctx context.Context, px *proxmox.Client, node string) ([]proxmox.SDNMACVRFRoute, error) {
		return px.GetNodeSDNVNetMACVRF(ctx, node, p.String("vnet"))
	})
}
