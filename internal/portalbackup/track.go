package portalbackup

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/audit"
	"github.com/bigjakk/nexara/internal/auth"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/portal"
)

// TaskKind says which task a Task is.
type TaskKind string

const (
	TaskCreate TaskKind = "create" // a vzdump
	TaskDelete TaskKind = "delete" // a storage content delete (imgdel)
)

// Task is a Proxmox task the engine dispatched, for the caller to record. The caller of a person's
// request records it through handlers.TrackTask; the engine's own (a scheduled run, rotation) go
// through SystemTracker. Audit rows carry the guest's resource type, resource id VMRowID and
// details.vmid and details.via = "portal", so the portal's Activity finds them by vmid.
type Task struct {
	Kind       TaskKind
	ClusterID  uuid.UUID
	Node       string
	GuestType  string
	VMID       int32
	VMRowID    uuid.UUID // vms.id; uuid.Nil when the guest's row is not known
	MachineID  uuid.UUID
	BackupID   uuid.UUID // the portal_backups row
	UPID       string
	Actor      Actor
	Scheduled  bool // a create: made by the schedule
	Rotation   bool // a delete: made by rotation
	Storage    string
	Volid      string    // a delete
	BackupTime time.Time // a delete
}

// Tracker records a dispatched task.
type Tracker func(ctx context.Context, t Task)

// Action is the audit action the task is recorded under.
func (t Task) Action() string {
	if t.Kind == TaskDelete {
		return "backup_deleted"
	}
	return "backup_created"
}

// TaskType is Proxmox's worker type for the task.
func (t Task) TaskType() string {
	if t.Kind == TaskDelete {
		return "imgdel"
	}
	return "vzdump"
}

// Description is the task list's line for the task.
func (t Task) Description() string {
	guest := "VM " + strconv.Itoa(int(t.VMID))
	if t.GuestType == portal.GuestLXC {
		guest = "CT " + strconv.Itoa(int(t.VMID))
	}
	if t.Kind == TaskDelete {
		return "Delete a portal backup of " + guest
	}
	return "Portal backup of " + guest
}

// Extra are the audit row's details for the task (also what a caller's TrackTask passes as Extra).
func (t Task) Extra() map[string]any {
	d := map[string]any{"vmid": t.VMID, "via": "portal", "machine_id": t.MachineID.String(), "storage": t.Storage}
	if t.Kind == TaskDelete {
		d["backup_time"] = t.BackupTime.UTC().Format(time.RFC3339)
		d["volid"] = t.Volid
		d["rotation"] = t.Rotation
	} else {
		d["scheduled"] = t.Scheduled
	}
	return d
}

// SystemTracker records the task as the system actor, the way the scheduler records its own: a
// task_history row (the collector's reconciler finishes it), the audit row, then the event that
// shows it live. A failed task_history insert skips the rest, so the collector ingests the task as
// Proxmox's own on its next pass (a degraded but visible fallback).
func (e *Engine) SystemTracker(ctx context.Context, t Task) {
	if t.UPID == "" {
		return
	}
	if _, err := e.q.InsertTaskHistory(ctx, db.InsertTaskHistoryParams{
		ClusterID: t.ClusterID, UserID: auth.SystemUserID, Upid: t.UPID, Description: t.Description(),
		Status: "running", Node: t.Node, TaskType: t.TaskType(),
	}); err != nil {
		e.logger.Warn("portal backups: recording a task failed", "action", t.Action(), "backup_id", t.BackupID, "error", err)
		return
	}
	d := t.Extra()
	d["node"], d["upid"] = t.Node, t.UPID
	e.writeAudit(ctx, auth.SystemUserID, t.ClusterID, t.GuestType, t.VMRowID, t.VMID, t.Action(), d)
	if e.pub != nil {
		e.pub.ClusterEvent(ctx, t.ClusterID.String(), events.KindTaskCreated, "task", t.UPID, t.Action())
	}
}

// audit files a row for the guest under actor.
func (e *Engine) audit(ctx context.Context, actor Actor, clusterID uuid.UUID, guestType string, vmRow uuid.UUID, vmid int32, action string, extra map[string]any) {
	user := actor.UserID
	if actor.System {
		user = auth.SystemUserID
	}
	d := map[string]any{"vmid": vmid, "via": "portal"}
	for k, v := range extra {
		d[k] = v
	}
	e.writeAudit(ctx, user, clusterID, guestType, vmRow, vmid, action, d)
}

func (e *Engine) writeAudit(ctx context.Context, user, clusterID uuid.UUID, guestType string, vmRow uuid.UUID, vmid int32, action string, details map[string]any) {
	raw, err := json.Marshal(details)
	if err != nil {
		e.logger.Error("portal backups: encoding an audit row failed", "action", action, "error", err)
		return
	}
	id := vmRow.String()
	if vmRow == uuid.Nil {
		id = strconv.Itoa(int(vmid))
	}
	resourceType := "vm"
	if guestType == portal.GuestLXC {
		resourceType = "container"
	}
	if err := audit.Write(ctx, e.q, e.pub, db.InsertAuditLogParams{
		ClusterID: pgtype.UUID{Bytes: clusterID, Valid: true}, UserID: pgtype.UUID{Bytes: user, Valid: true},
		ResourceType: resourceType, ResourceID: id, Action: action, Details: raw,
	}); err != nil {
		e.logger.Error("portal backups: writing an audit row failed", "action", action, "error", err)
	}
}

// vmRowID is the guest's vms.id, or uuid.Nil when the sync has no row for it.
func (e *Engine) vmRowID(ctx context.Context, clusterID uuid.UUID, vmid int32) uuid.UUID {
	vm, err := e.q.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: clusterID, Vmid: vmid})
	if err != nil {
		return uuid.Nil
	}
	return vm.ID
}
