package handlers

import (
	"errors"
	"log/slog"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Cluster mapping — the operator-confirmed link between a Veeam cluster (one
// Proxmox root of Veeam's inventory, or a placeholder carrying an old platform
// mapping) and a Nexara cluster.
//
// This mapping is load-bearing for authorization, not just for display. Every
// cluster-scoped Veeam permission resolves through it: until a Veeam cluster is
// mapped, its rows are unattributable and only a holder of GLOBAL view:veeam
// sees them at all. Getting it wrong in the other direction would show one
// cluster's backups to a viewer scoped to another, which is why the collector
// maps a newly discovered one only on identity (its corosync name and every
// node it lists are the cluster's), or from the old platform mapping, and only
// when the row is first inserted — never again afterwards.

type veeamClusterResponse struct {
	ID uuid.UUID `json:"id"`
	// VeeamRef is Veeam's id for the cluster, or "platform:<id>" for a
	// placeholder.
	VeeamRef string `json:"veeam_ref"`
	// IsPlaceholder marks the row carrying the mapping from before Nexara
	// could tell Veeam's clusters apart. It holds the backups no evidence has
	// placed yet, and disappears once it holds nothing.
	IsPlaceholder bool       `json:"is_placeholder"`
	Name          string     `json:"name"`
	ClusterID     *uuid.UUID `json:"cluster_id"`
	ClusterName   string     `json:"cluster_name"`
	// SuggestedClusterID is the cluster holding the most of this cluster's
	// guests by VMID and name, out of SuggestionMatches of InventoryGuests. A
	// hint for the operator; it is never applied on its own.
	SuggestedClusterID   *uuid.UUID `json:"suggested_cluster_id"`
	SuggestedClusterName string     `json:"suggested_cluster_name"`
	SuggestionMatches    int32      `json:"suggestion_matches"`
	InventoryGuests      int32      `json:"inventory_guests"`
	// NotManaged says an operator marked this unmapped Veeam cluster as one
	// this install does not manage, so nobody is asked to map it.
	NotManaged bool `json:"not_managed"`
	// ObjectCount is how many guests' backups are placed on it.
	ObjectCount int64     `json:"object_count"`
	LastSeenAt  time.Time `json:"last_seen_at"`
}

func uuidPtr(id pgtype.UUID) *uuid.UUID {
	if !id.Valid {
		return nil
	}
	v := uuid.UUID(id.Bytes)
	return &v
}

// ListVeeamClusters handles GET /api/v1/veeam-servers/:id/clusters.
//
// Global view:veeam, like the repository listing: the answer spans clusters by
// construction — it is the list of clusters this server protects, including
// ones the caller may hold no grant on — so there is no cluster to scope it
// to, and a partial answer would make the mapping UI silently incomplete.
func (h *VeeamHandler) ListVeeamClusters(c fiber.Ctx, p *apischema.Params) error {
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	rows, err := h.queries.ListVeeamClustersWithCluster(c.Context(), server.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam clusters")
	}

	resp := make([]veeamClusterResponse, len(rows))
	for i, r := range rows {
		resp[i] = veeamClusterResponse{
			ID:                   r.ID,
			VeeamRef:             r.VeeamRef,
			IsPlaceholder:        r.IsPlaceholder,
			Name:                 r.Name,
			ClusterID:            uuidPtr(r.ClusterID),
			ClusterName:          r.ClusterName.String,
			SuggestedClusterID:   uuidPtr(r.SuggestedClusterID),
			SuggestedClusterName: r.SuggestedClusterName.String,
			SuggestionMatches:    r.SuggestionMatches,
			InventoryGuests:      r.InventoryGuests,
			NotManaged:           r.NotManaged,
			ObjectCount:          r.ObjectCount,
			LastSeenAt:           r.LastSeenAt,
		}
	}
	return RespondItems(c, resp)
}

// MapVeeamCluster handles PUT /api/v1/veeam-servers/:id/clusters/:veeam_cluster_id.
//
// Gated on GLOBAL manage:veeam. Deliberately not on manage:veeam for the
// target cluster: this call decides which cluster a body of backup data is
// attributed to, so a holder scoped to cluster A could otherwise point a
// Veeam cluster holding cluster B's guests at A and read it.
func (h *VeeamHandler) MapVeeamCluster(c fiber.Ctx, p *apischema.Params) error {
	rowID, err := parseParamUUID(p.String("veeam_cluster_id"))
	if err != nil {
		return err
	}

	// An omitted key and an explicit null both read as "not supplied" — see
	// present() in apischema/validate.go — which is what the UI's "not
	// mapped" option sends: detach.
	requested, mapping := p.OptString("mapped_cluster_id")
	var requestedCluster *uuid.UUID
	if mapping {
		id, parseErr := parseParamUUID(requested)
		if parseErr != nil {
			return parseErr
		}
		requestedCluster = &id
	}
	// "Not managed here" is a way of being unmapped, so it names no cluster.
	notManaged, _ := p.OptBool("not_managed")
	if notManaged && requestedCluster != nil {
		return fiber.NewError(fiber.StatusBadRequest,
			"A Veeam cluster mapped to a cluster is managed here: send a cluster or not_managed, not both")
	}

	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}
	if notManaged {
		// An earlier mapping holds backups of any cluster the server had, so
		// it is mapped or left unmapped; marking it would also stop newly
		// found clusters being mapped automatically (historyOf, collector).
		row, gErr := h.queries.GetVeeamCluster(c.Context(), db.GetVeeamClusterParams{VeeamServerID: server.ID, ID: rowID})
		if gErr != nil {
			if errors.Is(gErr, pgx.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, "Veeam cluster not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to read the Veeam cluster")
		}
		if row.IsPlaceholder {
			return fiber.NewError(fiber.StatusBadRequest,
				"An earlier mapping is not a Veeam cluster: map it or leave it unmapped")
		}
	}

	clusterName := ""
	target := pgtype.UUID{}
	if requestedCluster != nil {
		// Resolved before the write so an unknown cluster is a 404 rather
		// than a foreign-key 500, and so the audit row can name the cluster
		// an operator actually chose.
		cluster, cErr := h.queries.GetCluster(c.Context(), *requestedCluster)
		if cErr != nil {
			if errors.Is(cErr, pgx.ErrNoRows) {
				return fiber.NewError(fiber.StatusNotFound, "Cluster not found")
			}
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to resolve the cluster")
		}
		clusterName = cluster.Name
		target = pgtype.UUID{Bytes: cluster.ID, Valid: true}
	}

	updated, err := h.queries.SetVeeamClusterCluster(c.Context(), db.SetVeeamClusterClusterParams{
		VeeamServerID: server.ID,
		ID:            rowID,
		ClusterID:     target,
		NotManaged:    notManaged,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Veeam clusters are discovered by the sync, not created here, so
			// an id nobody has observed is genuinely absent.
			return fiber.NewError(fiber.StatusNotFound, "Veeam cluster not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to map the Veeam cluster")
	}

	// Re-correlate immediately rather than waiting for the next sync tick:
	// local UPDATEs only, no Veeam call, so the mapping shows on the
	// operator's very next page load. Safe before the SMBIOS pass has visited
	// the newly attached cluster — the name tier needs an affirmative "this
	// guest has no SMBIOS uuid" record, so guests nobody has scanned stay
	// unattributed rather than being name-matched. Failures are logged: the
	// sync redoes all of it, and the mapping is already written.
	h.afterVeeamMapping(c, server.ID, updated)

	action := "veeam_cluster_unmapped"
	switch {
	case requestedCluster != nil:
		action = "veeam_cluster_mapped"
	case updated.NotManaged:
		action = "veeam_cluster_not_managed"
	}
	h.audit(c, server, action, map[string]any{
		"veeam_cluster_id": updated.ID.String(),
		"veeam_cluster":    auditSafe(updated.Name),
		"cluster_id":       clusterIDForAudit(requestedCluster),
		"cluster_name":     clusterName,
	})

	return c.JSON(veeamClusterResponse{
		ID:            updated.ID,
		VeeamRef:      updated.VeeamRef,
		IsPlaceholder: updated.IsPlaceholder,
		Name:          updated.Name,
		ClusterID:     uuidPtr(updated.ClusterID),
		ClusterName:   clusterName,
		NotManaged:    updated.NotManaged,
		LastSeenAt:    updated.LastSeenAt,
	})
}

// afterVeeamMapping brings everything that reads a mapping up to date with a
// change to one.
func (h *VeeamHandler) afterVeeamMapping(c fiber.Ctx, serverID uuid.UUID, row db.VeeamCluster) {
	// A placeholder IS an old veeam_platforms row; mirroring keeps a rollback
	// from resurrecting the mapping it had at the upgrade.
	if row.IsPlaceholder {
		if err := h.queries.MirrorVeeamPlaceholderMapping(c.Context(), row.ID); err != nil {
			slog.Warn("veeam: mirroring a placeholder mapping failed",
				"veeam_server_id", serverID, "veeam_cluster_id", row.ID, "error", err)
		}
	}
	if _, err := h.queries.CorrelateVeeamBackupObjects(c.Context(), serverID); err != nil {
		slog.Warn("veeam: re-correlating after a cluster mapping failed",
			"veeam_server_id", serverID, "veeam_cluster_id", row.ID, "error", err)
	}
	if _, err := h.queries.ResolveVeeamInfrastructureGuests(c.Context(), serverID); err != nil {
		slog.Warn("veeam: re-resolving Veeam's own guests after a cluster mapping failed",
			"veeam_server_id", serverID, "veeam_cluster_id", row.ID, "error", err)
	}
}

// clusterIDForAudit renders an optional cluster id for an audit detail blob,
// so an unmap records an explicit null rather than omitting the key and
// reading as "the mapping was not part of this change".
func clusterIDForAudit(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

type veeamInfrastructureResponse struct {
	ID          uuid.UUID  `json:"id"`
	VeeamRef    uuid.UUID  `json:"veeam_ref"`
	Role        string     `json:"role"`
	Name        string     `json:"name"`
	HostName    string     `json:"host_name"`
	IsDisabled  bool       `json:"is_disabled"`
	IsOnline    bool       `json:"is_online"`
	ClusterID   *uuid.UUID `json:"cluster_id"`
	ClusterName string     `json:"cluster_name"`
	VMID        *int32     `json:"vmid"`
	GuestName   string     `json:"guest_name"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
}

// ListInfrastructure handles GET /api/v1/veeam-servers/:id/infrastructure.
//
// The guests that belong to the Veeam deployment rather than to the workload
// it protects: worker appliances, and the VBR server when it runs on the
// cluster it protects. Coverage excludes them, and this is where an operator
// checks what Nexara decided to exclude and why — an exclusion nobody can
// inspect is indistinguishable from a coverage bug.
//
// Global view:veeam, like the repository and cluster listings: the answer
// spans every cluster the server protects.
func (h *VeeamHandler) ListInfrastructure(c fiber.Ctx, p *apischema.Params) error {
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	rows, err := h.queries.ListVeeamInfrastructureByServer(c.Context(), server.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam infrastructure")
	}

	resp := make([]veeamInfrastructureResponse, len(rows))
	for i, r := range rows {
		resp[i] = veeamInfrastructureResponse{
			ID:          r.ID,
			VeeamRef:    r.VeeamRef,
			Role:        r.Role,
			Name:        r.Name,
			HostName:    r.HostName,
			IsDisabled:  r.IsDisabled,
			IsOnline:    r.IsOnline,
			ClusterName: r.ClusterName.String,
			GuestName:   r.GuestName.String,
			LastSeenAt:  r.LastSeenAt,
		}
		if r.ClusterID.Valid {
			id := uuid.UUID(r.ClusterID.Bytes)
			resp[i].ClusterID = &id
		}
		if r.Vmid.Valid {
			vmid := r.Vmid.Int32
			resp[i].VMID = &vmid
		}
	}
	return RespondItems(c, resp)
}
