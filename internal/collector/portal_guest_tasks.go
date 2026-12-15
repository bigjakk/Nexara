package collector

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// portalGuestTaskFinished keeps the portal's record of a guest true to what a finished task did
// to it, whoever started the task (Nexara's own destroy, an import's cancel with delete_vm, a
// force restore, or Proxmox's GUI): a completed destroy ends the handover of that VMID, and a
// completed restore over it puts the machine in review until staff confirm it. The dispatch-time
// hooks stay; they fail closed and this is the net under them. A record handed over after the
// task finished is left alone. Only a completed task counts, and a failure here is logged: the
// next pass cannot retry a task that is already final, but the identity check detaches a
// changed guest on its next use anyway.
func (s *Syncer) portalGuestTaskFinished(ctx context.Context, cluster db.Cluster, upid, status string, finishedAt time.Time) {
	if status != "completed" {
		return
	}
	taskType, id, ok := upidTypeAndID(upid)
	if !ok || (taskType != "qmdestroy" && taskType != "vzdestroy" && taskType != "qmrestore" && taskType != "vzrestore") {
		return
	}
	vmid, err := strconv.ParseInt(id, 10, 32)
	if err != nil || vmid <= 0 {
		return
	}
	var (
		machine uuid.UUID
		action  string
		reason  string
	)
	if taskType == "qmdestroy" || taskType == "vzdestroy" {
		machine, err = s.queries.DetachPortalMachineOfDestroyedGuest(ctx, db.DetachPortalMachineOfDestroyedGuestParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), FinishedAt: finishedAt}) //nolint:gosec // parsed as int32
		action, reason = "portal_machine_detached", "destroyed"
	} else {
		machine, err = s.queries.MarkPortalMachineRestored(ctx, db.MarkPortalMachineRestoredParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), FinishedAt: finishedAt}) //nolint:gosec // parsed as int32
		action, reason = "portal_machine_review_needed", "restored"
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		s.logger.Error("task: updating the portal record of a guest a finished task changed failed",
			"cluster_id", cluster.ID, "vmid", vmid, "task_type", taskType, "error", err)
		return
	}
	details, _ := json.Marshal(map[string]any{"vmid": vmid, "reason": reason, "task_type": taskType})
	if err := audit.Write(ctx, s.queries, s.eventPub, db.InsertAuditLogParams{
		ClusterID: pgtype.UUID{Bytes: cluster.ID, Valid: true}, UserID: pgtype.UUID{Bytes: auth.SystemUserID, Valid: true},
		ResourceType: "portal_machine", ResourceID: machine.String(), Action: action, Details: details,
	}); err != nil {
		s.logger.Error("task: auditing the portal record change failed", "cluster_id", cluster.ID, "vmid", vmid, "error", err)
	}
}
