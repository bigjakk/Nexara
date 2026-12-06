package handlers

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Custom CPU models, /cluster/qemu/custom-cpu-models. The routes forward to
// Proxmox, which answers for a version without them (501) and for its own
// rules; what is checked here is only what the client can know.

const (
	customCPUMissingMessage = "No custom CPU model with that name — it may have been deleted"
	customCPUTakenMessage   = "A custom CPU model with that name already exists"
	customCPUStaleMessage   = "The custom CPU models changed since they were loaded, so nothing was changed — reload and try again."
	customCPUNeedsMessage   = "Custom CPU models need Proxmox VE " + proxmox.CapCustomCPUModels + " or newer."
)

var (
	customCPUMissingPhrases = []string{"does not exist"}
	customCPUTakenPhrases   = []string{"already exists"}
)

// mapCustomCPUError is mapProxmoxError for these routes: a 501 is a node
// without them, and the die() sentences of a taken name (409), a missing
// model (404) and a stale digest (409) get their statuses.
func mapCustomCPUError(err error) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == fiber.StatusNotImplemented && !isProxmoxBodyTooLarge(err) {
		return fiber.NewError(fiber.StatusNotImplemented, customCPUNeedsMessage)
	}
	if mapped := mapProxmoxDieError(fiber.StatusConflict, customCPUStaleMessage, staleDigestPhrases, err); isStatus(mapped, fiber.StatusConflict) {
		return mapped
	}
	if mapped := mapProxmoxDieError(fiber.StatusConflict, customCPUTakenMessage, customCPUTakenPhrases, err); isStatus(mapped, fiber.StatusConflict) {
		return mapped
	}
	return mapMissingObjectError(customCPUMissingMessage, customCPUMissingPhrases, err)
}

// customCPUModelResponse is a model as the API returns it: the keys Proxmox
// names, hidden as a boolean, and a property the model does not set absent.
type customCPUModelResponse struct {
	CPUType       string  `json:"cputype"`
	ReportedModel string  `json:"reported-model"`
	Hidden        *bool   `json:"hidden,omitempty"`
	HVVendorID    string  `json:"hv-vendor-id,omitempty"`
	Flags         string  `json:"flags,omitempty"`
	GuestPhysBits *int    `json:"guest-phys-bits,omitempty"`
	PhysBits      *string `json:"phys-bits,omitempty"`
	Level         *int    `json:"level,omitempty"`
	Digest        string  `json:"digest"`
}

func customCPUModelItem(m proxmox.CustomCPUModel) customCPUModelResponse {
	out := customCPUModelResponse{CPUType: m.CPUType, ReportedModel: m.ReportedModel, HVVendorID: m.HVVendorID,
		Flags: m.Flags, Digest: m.Digest}
	if m.Hidden != nil {
		v := bool(*m.Hidden)
		out.Hidden = &v
	}
	if m.GuestPhysBits != nil {
		v := int(*m.GuestPhysBits)
		out.GuestPhysBits = &v
	}
	if m.PhysBits != nil {
		v := string(*m.PhysBits)
		out.PhysBits = &v
	}
	if m.Level != nil {
		v := int(*m.Level)
		out.Level = &v
	}
	return out
}

// customCPUParams reads the properties the request sent; an omitted one is nil.
func customCPUParams(p *apischema.Params) proxmox.CustomCPUModelParams {
	out := proxmox.CustomCPUModelParams{
		ReportedModel: optStringPtr(p.OptString("reported-model")),
		Hidden:        optBoolPtr(p.OptBool("hidden")),
		HVVendorID:    optStringPtr(p.OptString("hv-vendor-id")),
		Flags:         optStringPtr(p.OptString("flags")),
		GuestPhysBits: optIntPtr(p.OptInt("guest-phys-bits")),
		PhysBits:      optStringPtr(p.OptString("phys-bits")),
	}
	out.Level = optInt64Ptr(p.OptInt("level"))
	return out
}

// customCPUChanged names the properties a request set, for the audit row.
func customCPUChanged(params proxmox.CustomCPUModelParams) []string {
	var keys []string
	for _, k := range []struct {
		name string
		set  bool
	}{
		{"reported-model", params.ReportedModel != nil}, {"hidden", params.Hidden != nil},
		{"hv-vendor-id", params.HVVendorID != nil}, {"flags", params.Flags != nil},
		{"guest-phys-bits", params.GuestPhysBits != nil}, {"phys-bits", params.PhysBits != nil},
		{"level", params.Level != nil},
	} {
		if k.set {
			keys = append(keys, k.name)
		}
	}
	return keys
}

// ListCustomCPUModels handles GET /api/v1/clusters/:cluster_id/qemu/custom-cpu-models.
func (h *VMHandler) ListCustomCPUModels(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	models, err := pxClient.ListCustomCPUModels(c.Context())
	if err != nil {
		return mapCustomCPUError(err)
	}
	out := make([]customCPUModelResponse, 0, len(models))
	for _, m := range models {
		out = append(out, customCPUModelItem(m))
	}
	return RespondItems(c, out)
}

// ListClusterCPUFlags handles GET /api/v1/clusters/:cluster_id/qemu/cpu-flags.
func (h *VMHandler) ListClusterCPUFlags(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	arch, _ := p.OptString("arch")
	accel, _ := p.OptString("accel")
	flags, err := pxClient.GetClusterCPUFlags(c.Context(), arch, accel)
	if err != nil {
		return mapCustomCPUError(err)
	}
	out := make([]cpuFlagResponse, 0, len(flags))
	for _, f := range flags {
		out = append(out, cpuFlagResponse{Name: f.Name, Description: f.Description, SupportedOn: f.SupportedOn})
	}
	return RespondItems(c, out)
}

// CreateCustomCPUModel handles POST /api/v1/clusters/:cluster_id/qemu/custom-cpu-models.
func (h *VMHandler) CreateCustomCPUModel(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	cputype := p.String("cputype")
	params := customCPUParams(p)
	if err := pxClient.CreateCustomCPUModel(c.Context(), cputype, params); err != nil {
		return mapCustomCPUError(err)
	}
	name, _ := proxmox.CustomCPUModelName(cputype)
	details, _ := json.Marshal(map[string]any{"cputype": name, "set": customCPUChanged(params)})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "cpu_model", name, "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateCustomCPUModel handles PUT /api/v1/clusters/:cluster_id/qemu/custom-cpu-models/:cputype.
func (h *VMHandler) UpdateCustomCPUModel(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	cputype := p.String("cputype")
	req := proxmox.UpdateCustomCPUModelParams{
		CustomCPUModelParams: customCPUParams(p),
		Delete:               slices.Clone(p.Strings("delete")),
		Digest:               p.String("digest"),
	}
	if err := pxClient.UpdateCustomCPUModel(c.Context(), cputype, req); err != nil {
		return mapCustomCPUError(err)
	}
	name, _ := proxmox.CustomCPUModelName(cputype)
	details, _ := json.Marshal(map[string]any{"cputype": name, "set": customCPUChanged(req.CustomCPUModelParams), "deleted": req.Delete})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "cpu_model", name, "updated", details)
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteCustomCPUModel handles DELETE /api/v1/clusters/:cluster_id/qemu/custom-cpu-models/:cputype.
func (h *VMHandler) DeleteCustomCPUModel(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	cputype := p.String("cputype")
	if err := pxClient.DeleteCustomCPUModel(c.Context(), cputype); err != nil {
		return mapCustomCPUError(err)
	}
	name, _ := proxmox.CustomCPUModelName(cputype)
	details, _ := json.Marshal(map[string]string{"cputype": name})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "cpu_model", name, "deleted", details)
	return c.JSON(fiber.Map{"status": "ok"})
}
