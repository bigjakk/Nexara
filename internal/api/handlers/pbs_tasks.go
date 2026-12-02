package handlers

import (
	"log/slog"
	"maps"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/redact"
)

// pbsTaskParams is a PBS task Nexara started; trackPBSTask records it as TrackTask
// records a PVE one. Every PBS client call that returns a UPID goes through it
// (TestGuard_EveryUPIDCallIsTracked).
type pbsTaskParams struct {
	Cluster     pgtype.UUID    // the server's cluster; invalid for a standalone server
	PBSID       uuid.UUID      // the server
	Store       string         // the datastore, "" when none (auditPBS's store)
	Action      string         // the audit action
	UPID        string         // PBS's task id
	Description string         // the Tasks page's text, e.g. "Garbage collection on datastore01"
	Extra       map[string]any // further audit details (job_id, resource_name, ...)
}

// trackPBSTask records a PBS task its caller just started: a task_history row,
// running, which the collector settles (reconcilePBSTasks); the audit row under
// the server (auditPBS), whose details name the task as pbs_upid, not upid,
// which is how the feed finds a PVE task; and a task_created event, so an open
// feed or Tasks page refetches. A failed insert is logged and the action goes
// on, as TrackTask does.
func (h *BackupHandler) trackPBSTask(c fiber.Ctx, p pbsTaskParams) {
	taskType := pbsTaskTypeFromUPID(p.UPID)
	uid, hasUser := c.Locals("user_id").(uuid.UUID)
	if p.UPID != "" && hasUser {
		if err := h.queries.InsertPBSTaskHistory(c.Context(), db.InsertPBSTaskHistoryParams{
			PbsServerID: pgtype.UUID{Bytes: p.PBSID, Valid: true},
			UserID:      uid,
			Upid:        p.UPID,
			Description: redact.URLs(p.Description),
			Node:        extractNodeFromUPID(p.UPID),
			TaskType:    taskType,
		}); err != nil {
			slog.Warn("PBS task history insert failed; the task is not tracked",
				"pbs_id", p.PBSID, "upid", p.UPID, "error", err)
		}
	}

	extra := make(map[string]any, len(p.Extra)+1)
	maps.Copy(extra, p.Extra)
	// pbs_upid, not upid: details.upid is how the activity feed finds a PVE task
	// to open, and this one is PBS's.
	extra["pbs_upid"] = p.UPID
	h.auditPBS(c, p.Cluster, p.PBSID, p.Store, p.Action, extra)

	if p.UPID == "" || !hasUser {
		return
	}
	// A server in a cluster announces on that cluster's room, a standalone one on the
	// system room, which every session may join. Neither names the UPID (its worker id
	// names datastores, jobs and remotes, and cluster:<id> needs only view:cluster):
	// the SPA refetches on the resource type.
	cluster := ""
	if p.Cluster.Valid {
		cluster = uuid.UUID(p.Cluster.Bytes).String()
	}
	h.eventPub.Publish(c.Context(), events.Event{Kind: events.KindTaskCreated, ClusterID: cluster, ResourceType: "pbs_task", Action: taskType})
}
