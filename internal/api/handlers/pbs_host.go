package handlers

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
)

// requirePBSHostPerm gates an operation on a PBS server's own host (resource
// pbs, not the backup data on it): (action, "pbs") on the server's cluster, or
// instance-wide when the server is standalone, the same split requirePBSPerm
// makes for resource backup. It returns the server's cluster, invalid for a
// standalone server, so the caller can audit against the scope it was
// authorized on and check a second permission on it (requirePBSScopePerm).
//
// A PBS server's host routes are new in Phase 5; the routes that were there
// before (node status, tasks, the datastores) keep requirePBSPerm, so a Viewer
// who holds view:backup is not locked out of them.
func (h *BackupHandler) requirePBSHostPerm(c fiber.Ctx, pbsID uuid.UUID, action string) (pgtype.UUID, error) {
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return pgtype.UUID{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}
	if server.ClusterID.Valid {
		return server.ClusterID, requireClusterPerm(c, action, "pbs", uuid.UUID(server.ClusterID.Bytes))
	}
	return pgtype.UUID{}, requirePerm(c, action, "pbs")
}

// GetPBSPermissions handles GET /api/v1/pbs-servers/:pbs_id/permissions.
//
// Without path it is the probe: whether the server answers and takes the
// token, its version, and which of the privileges Nexara's token needs
// (pbsTokenNeeds) it holds. With path it answers PBS's own map for that one
// ACL path, privilege to propagate bit.
func (h *BackupHandler) GetPBSPermissions(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if path := p.String("path"); p.Has("path") && path != "" {
		ctx, cancel := h.readContext(c)
		defer cancel()
		perms, err := client.ListPermissions(ctx, "", path)
		if err != nil {
			return mapPBSHostError(err, "")
		}
		return c.JSON(perms)
	}
	// The probe is many reads (the version, then one per distinct path of pbsTokenNeeds): bounded
	// as a whole, as the registration check is, not by one read's budget.
	ctx, cancel := context.WithTimeout(c.Context(), pbsCheckTimeout)
	defer cancel()
	return c.JSON(probePBS(ctx, client))
}

// pbsPVEStorage is one Proxmox VE storage that reads a PBS server.
type pbsPVEStorage struct {
	ClusterID string `json:"cluster_id"`
	Cluster   string `json:"cluster"`
	Storage   string `json:"storage"`
}

// ListPBSPVEStorages handles GET /api/v1/pbs-servers/:pbs_id/pve-storages: the Proxmox VE storages
// that read the server, as the last archive pass tied them, on the clusters whose storage the
// caller may view. The power confirm names them: they fail while the server is down.
func (h *BackupHandler) ListPBSPVEStorages(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSHostPerm(c, pbsID, "view"); err != nil {
		return err
	}
	rows, err := h.queries.ListPVEStoragesOfPBSServer(c.Context(), pbsID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list the storages")
	}
	items := []pbsPVEStorage{}
	mayView := map[uuid.UUID]bool{}
	for _, r := range rows {
		ok, asked := mayView[r.ClusterID]
		if !asked {
			if ok, err = hasClusterPerm(c, "view", "storage", r.ClusterID); err != nil {
				return err
			}
			mayView[r.ClusterID] = ok
		}
		if ok {
			items = append(items, pbsPVEStorage{ClusterID: r.ClusterID.String(), Cluster: r.ClusterName, Storage: r.Storage})
		}
	}
	return RespondItems(c, items)
}
