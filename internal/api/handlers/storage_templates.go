package handlers

import (
	"net/url"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// deriveURLFilename extracts a safe basename from a download URL's path, or "" if none can
// be derived. Query string and fragment are ignored; path separators and parent references
// are rejected (the Proxmox client re-validates the final filename before use).
func deriveURLFilename(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	p := u.Path
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if decoded, derr := url.PathUnescape(p); derr == nil {
		p = decoded
	}
	p = strings.TrimSpace(p)
	if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "/\\") || strings.Contains(p, "..") {
		return ""
	}
	return p
}

// --- Request/response types ---

type templateTaskResponse struct {
	UPID   string `json:"upid"`
	Status string `json:"status"`
}

// applianceResponse is the JSON shape returned by ListAppliances. It mirrors
// Proxmox's /aplinfo entries but uses snake_case for frontend consumers.
type applianceResponse struct {
	Template     string `json:"template"`
	OS           string `json:"os"`
	Type         string `json:"type"`
	Version      string `json:"version"`
	Section      string `json:"section"`
	Package      string `json:"package"`
	Description  string `json:"description"`
	Headline     string `json:"headline"`
	InfoPage     string `json:"info_page,omitempty"`
	Source       string `json:"source,omitempty"`
	Location     string `json:"location,omitempty"`
	ManageURL    string `json:"manage_url,omitempty"`
	SHA512Sum    string `json:"sha512sum,omitempty"`
	Architecture string `json:"architecture,omitempty"`
}

// --- Handlers ---

// PullOCI handles POST /api/v1/clusters/:cluster_id/storage/:storage_id/oci-pull.
// Triggers an async skopeo-backed pull on Proxmox. Requires PVE 9.1+ on the node.
func (h *StorageHandler) PullOCI(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}

	if !storageHasContent(pool.Content, "vztmpl") {
		return fiber.NewError(fiber.StatusBadRequest, "Storage does not support vztmpl content; enable it in storage configuration")
	}

	reference, fileName := p.String("reference"), p.String("file_name")

	upid, err := pxClient.PullOCIImage(c.Context(), node.Name, pool.Storage, proxmox.OCIPullParams{
		Reference: reference,
		FileName:  fileName,
	})
	if err != nil {
		return mapTemplateError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    pool.ClusterID,
		Node:         node.Name,
		ResourceType: "storage",
		ResourceID:   pool.Storage,
		ResourceName: pool.Storage,
		Action:       "pull_oci",
		UPID:         upid,
		Description:  "Pull OCI image " + reference,
		Extra:        map[string]any{"reference": reference, "filename": fileName, "storage": pool.Storage},
	})

	return c.JSON(templateTaskResponse{UPID: upid, Status: "dispatched"})
}

// DownloadURL handles POST /api/v1/clusters/:cluster_id/storage/:storage_id/download-url.
// Triggers an async download of an arbitrary URL into the storage as iso, vztmpl, or import.
func (h *StorageHandler) DownloadURL(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}

	// The schema's enum is StorageDownloadContents, so the hand-rolled
	// membership check is gone. What stays is the cross-field rule no
	// per-parameter schema can express: whether THIS storage has that
	// content kind enabled.
	rawURL, content := p.String("url"), p.String("content")
	if !storageHasContent(pool.Content, content) {
		return fiber.NewError(fiber.StatusBadRequest, "Storage does not support "+content+" content")
	}
	// For OVA imports the filename is optional in the wizard — derive it from the URL path
	// so a bare URL is enough. Proxmox still validates the extension (.ova for import).
	filename := p.String("filename")
	if filename == "" {
		filename = deriveURLFilename(rawURL)
		if filename == "" {
			return fiber.NewError(fiber.StatusBadRequest, "could not derive a filename from the URL; provide one explicitly")
		}
	}

	upid, err := pxClient.DownloadURLToStorage(c.Context(), node.Name, pool.Storage, proxmox.URLDownloadParams{
		URL:      rawURL,
		Content:  content,
		Filename: filename,
		// The checksum/algorithm pairing stays in DownloadURLToStorage rather
		// than moving into the schema: its rule is `if params.Checksum != ""`,
		// and apischema's Requires would fire on an empty checksum too — which
		// this endpoint has always accepted and ignored.
		Checksum:               p.String("checksum"),
		ChecksumAlgorithm:      p.String("checksum_algorithm"),
		DecompressionAlgorithm: p.String("decompression_algorithm"),
		// A *bool: omitting the key means "do not send it", which leaves
		// Proxmox's own default (verify). p.OptBool keeps that distinguishable
		// from an explicit false, with or without a declared default
		// (apischema.Property.Default).
		VerifyCertificates: optBoolPtr(p.OptBool("verify_certificates")),
	})
	if err != nil {
		return mapTemplateError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    pool.ClusterID,
		Node:         node.Name,
		ResourceType: "storage",
		ResourceID:   pool.Storage,
		ResourceName: pool.Storage,
		Action:       "download_url",
		UPID:         upid,
		Description:  "Download " + rawURL,
		Extra:        map[string]any{"url": rawURL, "content": content, "filename": filename, "storage": pool.Storage},
	})

	return c.JSON(templateTaskResponse{UPID: upid, Status: "dispatched"})
}

// ListAppliances handles GET /api/v1/clusters/:cluster_id/appliances: the
// official Proxmox appliance catalogue of the first online node. Each node
// keeps its own (pveam update runs per node), so a download should read the
// catalogue of the node it downloads on, ListStorageAppliances.
func (h *StorageHandler) ListAppliances(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pxClient, nodeName, err := h.resolveOnlineNode(c, clusterID)
	if err != nil {
		return err
	}
	return respondAppliances(c, pxClient, nodeName)
}

// ListStorageAppliances handles GET
// /api/v1/clusters/:cluster_id/storage/:storage_id/appliances: the catalogue
// of the node DownloadAppliance downloads on, the storage row's, as Proxmox's
// Templates window reads it (pve-manager www/manager6/storage/TemplateView.js).
// An entry missing from that node's catalogue is "no such template" there.
func (h *StorageHandler) ListStorageAppliances(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}
	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}
	return respondAppliances(c, pxClient, node.Name)
}

// respondAppliances answers with one node's appliance catalogue.
func respondAppliances(c fiber.Ctx, pxClient *proxmox.Client, nodeName string) error {
	apps, err := pxClient.GetAppliances(c.Context(), nodeName)
	if err != nil {
		return mapProxmoxError(err)
	}

	resp := make([]applianceResponse, len(apps))
	for i, a := range apps {
		resp[i] = applianceResponse{
			Template:     a.Template,
			OS:           a.OS,
			Type:         a.Type,
			Version:      a.Version,
			Section:      a.Section,
			Package:      a.Package,
			Description:  a.Description,
			Headline:     a.Headline,
			InfoPage:     a.InfoPage,
			Source:       a.Source,
			Location:     a.Location,
			ManageURL:    a.ManageURL,
			SHA512Sum:    a.SHA512Sum,
			Architecture: a.Architecture,
		}
	}
	return RespondItems(c, resp)
}

// DownloadAppliance handles POST /api/v1/clusters/:cluster_id/storage/:storage_id/appliances.
// Downloads a Proxmox-catalog appliance template into the named storage.
func (h *StorageHandler) DownloadAppliance(c fiber.Ctx, p *apischema.Params) error {
	pool, pxClient, err := h.resolveStorage(c, p)
	if err != nil {
		return err
	}

	node, err := h.queries.GetNode(c.Context(), pool.NodeID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get node for storage pool")
	}

	if !storageHasContent(pool.Content, "vztmpl") {
		return fiber.NewError(fiber.StatusBadRequest, "Storage does not support vztmpl content")
	}

	template := p.String("template")

	upid, err := pxClient.DownloadAppliance(c.Context(), node.Name, pool.Storage, template)
	if err != nil {
		return mapProxmoxError(err)
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    pool.ClusterID,
		Node:         node.Name,
		ResourceType: "storage",
		ResourceID:   pool.Storage,
		ResourceName: pool.Storage,
		Action:       "download_appliance",
		UPID:         upid,
		Description:  "Download appliance " + template,
		Extra:        map[string]any{"template": template, "storage": pool.Storage},
	})

	return c.JSON(templateTaskResponse{UPID: upid, Status: "dispatched"})
}

// --- helpers ---

// resolveOnlineNode picks the first online node in a cluster for endpoints that
// need a node but the data isn't node-specific (e.g. /aplinfo, /version).
func (h *StorageHandler) resolveOnlineNode(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, string, error) {
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return nil, "", err
	}
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil || len(nodes) == 0 {
		return nil, "", fiber.NewError(fiber.StatusNotFound, "No nodes found in cluster")
	}
	nodeName := nodes[0].Name
	for _, n := range nodes {
		if n.Status == "online" {
			nodeName = n.Name
			break
		}
	}
	return pxClient, nodeName, nil
}

// storageHasContent returns true if the comma-separated `content` field includes
// the given content type. Proxmox stores this as e.g. "iso,vztmpl,backup".
func storageHasContent(content, want string) bool {
	for _, part := range strings.Split(content, ",") {
		if strings.TrimSpace(part) == want {
			return true
		}
	}
	return false
}

// mapTemplateError adds template-specific error-message massaging on top of
// mapProxmoxError. Surfaces skopeo-missing and feature-not-supported cases with
// clearer guidance than the raw Proxmox bubble-up.
func mapTemplateError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "skopeo") && (strings.Contains(low, "not found") || strings.Contains(low, "no such") || strings.Contains(low, "command not")):
		return fiber.NewError(fiber.StatusBadRequest, "skopeo is not installed on the node. Install it with: apt install skopeo")
	case strings.Contains(low, "oci-registry-pull") && strings.Contains(low, "404"):
		return fiber.NewError(fiber.StatusBadRequest, "OCI image support requires Proxmox VE 9.1 or newer")
	case strings.Contains(low, "no such method") || strings.Contains(low, "not implemented"):
		return fiber.NewError(fiber.StatusBadRequest, "This operation is not supported by the Proxmox version on this node")
	}
	return mapProxmoxError(err)
}
