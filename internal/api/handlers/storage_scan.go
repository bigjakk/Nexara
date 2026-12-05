package handlers

import (
	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The Add storage dialog's scans (see registerStorageScanEndpoints). They write
// nothing and audit nothing. CIFS carries a password: it is read from the
// body, handed to the client and nowhere else, and an error text is the
// client's, already cleaned of it. The server is what the caller typed, so no
// stored secret travels and no credential-redirect gate applies.

// scanClient is the client and node a scan runs on: the node the request names
// (serve has already held it to the cluster), else the first online one.
func (h *StorageHandler) scanClient(c fiber.Ctx, p *apischema.Params) (*proxmox.Client, string, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return nil, "", err
	}
	if node, ok := p.OptString("node"); ok && node != "" {
		pxClient, err := h.createProxmoxClient(c, clusterID)
		return pxClient, node, err
	}
	return h.resolveOnlineNode(c, clusterID)
}

// ScanNFS handles GET /clusters/:cluster_id/scan/nfs.
func (h *StorageHandler) ScanNFS(c fiber.Ctx, p *apischema.Params) error {
	px, node, err := h.scanClient(c, p)
	if err != nil {
		return err
	}
	items, err := px.ScanNFS(c.Context(), node, p.String("server"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, items)
}

// ScanCIFS handles POST /clusters/:cluster_id/scan/cifs.
func (h *StorageHandler) ScanCIFS(c fiber.Ctx, p *apischema.Params) error {
	px, node, err := h.scanClient(c, p)
	if err != nil {
		return err
	}
	username, _ := p.OptString("username")
	password, _ := p.OptString("password")
	domain, _ := p.OptString("domain")
	items, err := px.ScanCIFS(c.Context(), node, proxmox.CIFSScan{
		Server: p.String("server"), Username: username, Password: password, Domain: domain,
	})
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, items)
}

// ScanLVM handles GET /clusters/:cluster_id/scan/lvm.
func (h *StorageHandler) ScanLVM(c fiber.Ctx, p *apischema.Params) error {
	px, node, err := h.scanClient(c, p)
	if err != nil {
		return err
	}
	items, err := px.ScanLVM(c.Context(), node)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, items)
}

// ScanLVMThin handles GET /clusters/:cluster_id/scan/lvmthin.
func (h *StorageHandler) ScanLVMThin(c fiber.Ctx, p *apischema.Params) error {
	px, node, err := h.scanClient(c, p)
	if err != nil {
		return err
	}
	items, err := px.ScanLVMThin(c.Context(), node, p.String("vg"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, items)
}

// ScanZFS handles GET /clusters/:cluster_id/scan/zfs.
func (h *StorageHandler) ScanZFS(c fiber.Ctx, p *apischema.Params) error {
	px, node, err := h.scanClient(c, p)
	if err != nil {
		return err
	}
	items, err := px.ScanZFS(c.Context(), node)
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, items)
}
