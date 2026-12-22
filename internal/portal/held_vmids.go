package portal

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
)

// HeldVMIDs are the VMIDs of a cluster no new guest may take, with whether a restore runs on each now: a
// customer's container sat there, and its restore removed it or may have. Another guest on the VMID would
// end the customer's machine. A staff restore of a container is the way back and is never refused.
type HeldVMIDs map[int]bool

// HeldVMIDQuerier is what LoadHeldVMIDs reads. *db.Queries satisfies it.
type HeldVMIDQuerier interface {
	ListHeldPortalVMIDs(ctx context.Context, clusterID uuid.UUID) ([]db.ListHeldPortalVMIDsRow, error)
}

// LoadHeldVMIDs reads the cluster's held VMIDs. A caller that cannot read them creates nothing.
func LoadHeldVMIDs(ctx context.Context, q HeldVMIDQuerier, clusterID uuid.UUID) (HeldVMIDs, error) {
	rows, err := q.ListHeldPortalVMIDs(ctx, clusterID)
	if err != nil {
		return nil, fmt.Errorf("read the VMIDs kept for customers' containers: %w", err)
	}
	held := make(HeldVMIDs, len(rows))
	for _, r := range rows {
		held[int(r.Vmid)] = r.Restoring
	}
	return held, nil
}

// Refusal is what to answer for a guest that would take vmid, "" when it may. Only one who may see the portal's
// containers is told of the customer (full).
func (h HeldVMIDs) Refusal(vmid int, full bool) string {
	restoring, held := h[vmid]
	switch {
	case !held:
		return ""
	case !full:
		return fmt.Sprintf("VMID %d is reserved. Choose another.", vmid)
	case restoring:
		return fmt.Sprintf("VMID %d is a customer's container that is being restored now.", vmid)
	}
	return fmt.Sprintf("VMID %d is kept for a customer's container whose restore failed. "+
		"Restore its backup there, or detach it in Admin > Portal first.", vmid)
}
