package collector

import (
	"context"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/portal"
)

// fillBlankPortalMachineNames gives a machine handed over while its guest had Proxmox's default
// name the guest's first real name (FillBlankPortalMachineNames). SyncCluster runs it after the
// task passes, so a restore those found finished has put its machine in review first. A failure
// is logged, and the next pass tries again.
func (s *Syncer) fillBlankPortalMachineNames(ctx context.Context, clusterID uuid.UUID) {
	n, err := s.queries.FillBlankPortalMachineNames(ctx, db.FillBlankPortalMachineNamesParams{
		ClusterID: clusterID, DefaultName: portal.DefaultNamePattern,
	})
	if err != nil {
		s.logger.Warn("filling the portal's blank machine names failed", "cluster_id", clusterID, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("portal machines took their guests' names", "cluster_id", clusterID, "machines", n)
	}
}
