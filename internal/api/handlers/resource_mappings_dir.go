package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// Directory mappings, /cluster/mapping/dir: the host directories a VM's
// virtiofs device can share. They ride on the flows of resource_mappings.go
// (the check fan-out, the merge, the delete) through dirMappingView; what is
// their own is the path: a mapping hands a guest a whole host directory, so
// every path a request adds or changes is held to validateHostPath, and the
// client refuses what would add a key to the entry's property string.

var dirMappingView = mappingView[proxmox.DirMapping]{
	kind:        "directory",
	id:          func(m proxmox.DirMapping) string { return m.ID },
	digest:      func(m proxmox.DirMapping) string { return m.Digest },
	description: func(m proxmox.DirMapping) string { return m.Description },
	entries:     func(m proxmox.DirMapping) []string { return m.Map },
	checks:      func(m proxmox.DirMapping) []proxmox.MappingCheck { return m.Checks },
}

type dirMappingLister interface {
	ListDirMappings(ctx context.Context, checkNode string) ([]proxmox.DirMapping, error)
}

// dirMappingReader is what the cluster-wide listing reads through.
type dirMappingReader interface {
	dirMappingLister
	nodeLister
}

type dirMappingDeleter interface {
	dirMappingLister
	DeleteDirMapping(ctx context.Context, id string) error
}

type dirMappingUpdater interface {
	dirMappingLister
	UpdateDirMapping(ctx context.Context, id string, params proxmox.UpdateDirMappingParams) error
}

// ListNodeDirMappings handles GET /api/v1/clusters/:cluster_id/nodes/:node_name/dir-mappings.
func (h *VMHandler) ListNodeDirMappings(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	mappings, err := listNodeMappings(c.Context(), p.String("node_name"), pxClient.ListDirMappings)
	if err != nil {
		return err
	}
	return RespondItems(c, mappings)
}

// ListClusterDirMappings handles GET /api/v1/clusters/:cluster_id/dir-mappings.
func (h *VMHandler) ListClusterDirMappings(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	out, err := listClusterDirMappings(c.Context(), pxClient)
	if err != nil {
		return err
	}
	return RespondItems(c, out)
}

// listClusterDirMappings is the plain listing, which the page and the digest
// an edit pins come from, with every node its entries name checked on top.
func listClusterDirMappings(ctx context.Context, px dirMappingReader) ([]clusterMapping, error) {
	plain, err := px.ListDirMappings(ctx, "")
	if err != nil {
		return nil, mapProxmoxError(err)
	}
	checks := checkMappingNodes(ctx, px, dirMappingReader.ListDirMappings, dirMappingView,
		mappingEntryNodes(dirMappingView, plain))
	return mergeMappingChecks(dirMappingView, plain, checks), nil
}

// dirPathPhrases are how Proxmox's own assert_valid refuses a path, on the
// node the API answers from (pve-guest-common src/PVE/Mapping/Dir.pm):
// "Path <p> does not exist" and "Path <p> exists, but is not a directory".
var dirPathPhrases = []string{"path /", "is not a directory"}

// dirMappingMissingPhrases is "dir ID '<id>' does not exist", an update of an
// id nobody has. It is matched on its opening so that a missing path, which
// also "does not exist", is not taken for it.
var dirMappingMissingPhrases = []string{"dir id '"}

const dirMappingStaleMessage = "The cluster's directory mappings changed since they were loaded, so nothing was " +
	"changed — reload and try again. A change to any directory mapping counts, not only to this one."

// mapDirMappingWriteError maps Proxmox's refusals of a create (update false)
// or an update: a stale digest 409, a missing mapping 404, a taken id 409, and
// a path that is not a directory on the answering node 400.
func mapDirMappingWriteError(update bool, err error) error {
	var out error
	if update {
		out = mapProxmoxDieError(fiber.StatusConflict, dirMappingStaleMessage, staleDigestPhrases, err)
		if isStatus(out, fiber.StatusConflict) {
			return out
		}
		out = mapMissingObjectError("No directory mapping with that ID — it may have been deleted", dirMappingMissingPhrases, err)
	} else {
		out = mapMappingCreateError("directory", err)
	}
	if isStatus(out, fiber.StatusBadGateway) {
		return mapProxmoxDieError(fiber.StatusBadRequest,
			"Proxmox refused a path: it must be an existing directory on the node Proxmox answers from.", dirPathPhrases, err)
	}
	return out
}

func isStatus(err error, code int) bool {
	var fe *fiber.Error
	return errors.As(err, &fe) && fe.Code == code
}

// CreateDirMapping handles POST /api/v1/clusters/:cluster_id/dir-mappings.
func (h *VMHandler) CreateDirMapping(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.CreateDirMappingParams{
		ID:          p.String("mapping_id"),
		Description: p.String("description"),
		Node:        p.String("node"),
		Path:        p.String("path"),
	}
	if err := validateHostPath(req.Path); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateDirMapping(c.Context(), req); err != nil {
		return mapDirMappingWriteError(false, err)
	}
	details, _ := json.Marshal(map[string]string{"mapping_id": req.ID, "node": req.Node, "path": req.Path})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "dir_mapping", req.ID, "created", details)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateDirMapping handles PUT /api/v1/clusters/:cluster_id/dir-mappings/:mapping_id.
func (h *VMHandler) UpdateDirMapping(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	id := p.String("mapping_id")
	params := proxmox.UpdateDirMappingParams{Map: p.Strings("map"), Digest: p.String("digest")}
	if description, set := p.OptString("description"); set {
		params.Description = &description
	}
	written, err := updateDirMappingRequest(c.Context(), pxClient, h.nodeInCluster(clusterID), id, params)
	if err != nil {
		return err
	}
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "dir_mapping", id, "updated",
		usbMappingUpdateDetails(written, params.Description))
	return c.JSON(fiber.Map{"status": "ok"})
}

// updateDirMappingRequest checks every entry of the new map and writes it,
// returning the entries as written. A node must be one of the cluster's. A
// path is held to validateHostPath unless the mapping already holds that very
// entry, so a mapping made in Proxmox's own editor can still have its comment
// or another node's entry edited; when the mapping cannot be read, every path
// is checked.
func updateDirMappingRequest(ctx context.Context, px dirMappingUpdater,
	isMember func(context.Context, string) (bool, error), id string, params proxmox.UpdateDirMappingParams) ([]string, error) {
	written, err := proxmox.CanonicalDirMap(params.Map)
	if err != nil {
		return nil, mapProxmoxError(err)
	}
	var kept []string
	if current, _, readErr := findMapping(ctx, px, dirMappingUpdater.ListDirMappings, dirMappingView, id); readErr != nil {
		slog.Warn("directory mapping update: could not read the mapping; checking every path", "mapping_id", id, "error", readErr)
	} else if current != nil {
		// Entry by entry: one stored entry that does not parse must not
		// cancel the exemption of the others.
		for _, raw := range current.Map {
			if e, perr := proxmox.ParseDirMapEntry(raw); perr == nil {
				kept = append(kept, e.String())
			}
		}
	}
	checked := map[string]bool{}
	for _, raw := range written {
		entry, _ := proxmox.ParseDirMapEntry(raw)
		if !checked[entry.Node] {
			member, err := isMember(ctx, entry.Node)
			if err != nil {
				return nil, err
			}
			if !member {
				return nil, errNodeNotMember
			}
			checked[entry.Node] = true
		}
		if slices.Contains(kept, raw) {
			continue
		}
		if err := validateHostPath(entry.Path); err != nil {
			return nil, err
		}
	}
	if err := px.UpdateDirMapping(ctx, id, params); err != nil {
		return nil, mapDirMappingWriteError(true, err)
	}
	return written, nil
}

// DeleteDirMapping handles DELETE /api/v1/clusters/:cluster_id/dir-mappings/:mapping_id.
// Idempotent, like the Proxmox endpoint underneath (see DeleteUSBMapping).
func (h *VMHandler) DeleteDirMapping(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	id := p.String("mapping_id")
	digest, _ := p.OptString("digest")
	outcome, err := deleteDirMapping(c.Context(), pxClient, id, digest)
	if err != nil {
		return err
	}
	if outcome.priorStateUnknown {
		slog.Warn("directory mapping delete: could not read the mappings to snapshot this one; auditing without its entries",
			"cluster_id", clusterID, "mapping_id", id, "error", outcome.snapErr)
	}
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "dir_mapping", id, outcome.action,
		dirMappingDeleteDetails(outcome.snapshot, outcome.priorStateUnknown))
	return c.JSON(fiber.Map{"status": "ok"})
}

func deleteDirMapping(ctx context.Context, px dirMappingDeleter, id, digest string) (mappingDeleteOutcome[proxmox.DirMapping], error) {
	return deleteMapping(ctx, px, dirMappingDeleter.ListDirMappings, dirMappingDeleter.DeleteDirMapping,
		dirMappingView, id, digest)
}

// dirMappingDeleteDetails is the audit detail of a completed delete: the
// mapping as it was, enough to create it again.
func dirMappingDeleteDetails(snapshot *proxmox.DirMapping, priorStateUnknown bool) json.RawMessage {
	detail := map[string]any{}
	if priorStateUnknown {
		detail["prior_state_unknown"] = true
	}
	if snapshot != nil {
		usbMappingAuditMap(detail, snapshot.Map)
		if snapshot.Description != "" {
			detail["description"] = auditTruncate(snapshot.Description, usbMappingAuditTextMax)
		}
	}
	details, _ := json.Marshal(detail)
	return details
}
