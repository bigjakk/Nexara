package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The single SDN reads an editor opens with: the object as edited, and the
// digest of its file that the editor's save sends back, so Proxmox refuses
// the save once someone else changed the file (sdnConfigStaleMessage). IPAM
// and DNS plugins have none: their files hold the plugins' credentials, and
// their digest is not handed out (registry_sdn.go, sdnPluginDigestParam).

// GetSDNZone handles GET /api/v1/clusters/:cluster_id/sdn/zones/:zone.
func (h *NetworkHandler) GetSDNZone(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	zone, err := pxClient.GetSDNZone(c.Context(), p.String("zone"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(zone)
}

// GetSDNVNet handles GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet.
func (h *NetworkHandler) GetSDNVNet(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	vnet, err := pxClient.GetSDNVNet(c.Context(), p.String("vnet"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(vnet)
}

// GetSDNSubnet handles GET /api/v1/clusters/:cluster_id/sdn/vnets/:vnet/subnets/:subnet.
func (h *NetworkHandler) GetSDNSubnet(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	subnet, err := pxClient.GetSDNSubnet(c.Context(), p.String("vnet"), p.String("subnet"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(subnet)
}

// GetSDNController handles GET /api/v1/clusters/:cluster_id/sdn/controllers/:controller.
func (h *NetworkHandler) GetSDNController(c fiber.Ctx, p *apischema.Params) error {
	pxClient, err := h.sdnReadClient(c, p)
	if err != nil {
		return err
	}
	controller, err := pxClient.GetSDNController(c.Context(), p.String("controller"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(controller)
}

// sdnReadClient is the Proxmox client of the cluster in the path.
func (h *NetworkHandler) sdnReadClient(c fiber.Ctx, p *apischema.Params) (*proxmox.Client, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return nil, err
	}
	return h.createProxmoxClient(c, clusterID)
}
