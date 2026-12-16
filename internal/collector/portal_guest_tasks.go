package collector

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// portalClockSkew is the margin the hook gives for a Proxmox node's clock differing from Nexara's:
// it leans toward ending a handover after a destroy and toward review after a restore.
const portalClockSkew = 2 * time.Minute

// portalGuestTaskFinished keeps the portal's record of a guest true to what a finished task did
// to it, whoever started the task (Nexara's own destroy, an import's cancel with delete_vm, a
// force restore, or Proxmox's GUI): a completed destroy ends the handover of that VMID when it
// started after the handover, and a completed restore puts a record handed over before it ended
// in review until staff confirm it (an unknown end counts as now; a confirmation after the end
// stands). Both fail closed: PVE 9.3 keeps the target's uid on an in-place restore, so this hook
// is the only safeguard. A failure here is logged: the next pass cannot retry a task that is
// already final, but the identity check detaches a changed guest on its next use anyway.
func (s *Syncer) portalGuestTaskFinished(ctx context.Context, cluster db.Cluster, upid, status string, finishedAt time.Time, endKnown bool) {
	taskType, id, ok := upidTypeAndID(upid)
	if !ok || (taskType != "qmdestroy" && taskType != "vzdestroy" && taskType != "qmrestore" && taskType != "vzrestore") {
		return
	}
	if status != "completed" {
		s.logger.Debug("task: a portal-relevant task did not complete, the portal record is unchanged",
			"cluster_id", cluster.ID, "upid", upid, "status", status)
		return
	}
	vmid, err := strconv.ParseInt(id, 10, 32)
	if err != nil || vmid <= 0 {
		s.logger.Warn("task: a finished destroy or restore names no usable VMID, the portal record is unchanged",
			"cluster_id", cluster.ID, "upid", upid)
		return
	}
	if !endKnown {
		finishedAt = time.Now()
	}
	startedAt, ok := upidStartTime(upid)
	if !ok {
		startedAt = finishedAt // no start time: the latest it could be
		s.logger.Warn("task: a finished destroy or restore has no start time in its UPID, taking its end",
			"cluster_id", cluster.ID, "upid", upid)
	}
	var (
		machine uuid.UUID
		action  string
		reason  string
	)
	if taskType == "qmdestroy" || taskType == "vzdestroy" {
		machine, err = s.queries.DetachPortalMachineOfDestroyedGuest(ctx, db.DetachPortalMachineOfDestroyedGuestParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), StartedAt: startedAt.Add(portalClockSkew)}) //nolint:gosec // parsed as int32
		action, reason = "portal_machine_detached", "destroyed"
	} else {
		machine, err = s.queries.MarkPortalMachineRestored(ctx, db.MarkPortalMachineRestoredParams{
			ClusterID: cluster.ID, Vmid: int32(vmid), FinishedAt: finishedAt.Add(portalClockSkew)}) //nolint:gosec // parsed as int32
		action, reason = "portal_machine_review_needed", "restored"
	}
	if errors.Is(err, pgx.ErrNoRows) {
		s.logger.Debug("task: no portal record is affected by a finished destroy or restore",
			"cluster_id", cluster.ID, "vmid", vmid, "task_type", taskType)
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

// upidStartTime is the start time a UPID carries (field 5, hex seconds).
func upidStartTime(upid string) (time.Time, bool) {
	parts := strings.Split(upid, ":")
	if len(parts) < 8 || parts[0] != "UPID" {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(parts[4], 16, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}
