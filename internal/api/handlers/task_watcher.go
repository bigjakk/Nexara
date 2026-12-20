package handlers

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/redact"
)

// Public error codes published in the WS event stream when a Proxmox
// task watcher detects a failure path. These are sanitized — the raw
// Proxmox `ExitStatus` text, internal hostnames, filesystem paths, and
// pgx error messages stay server-side via `slog.Warn` only.
//
// Per security review H2: publishing the raw text leaks internal
// state (paths, hosts, fencing agent stack traces, schema names) to
// any WS subscriber that can correlate to a tracked task. The mobile
// task bar and desktop task list both consume the `error` field; both
// can render whatever code we ship as a friendly label without ever
// seeing the verbose original.
const (
	ErrTaskQueryFailed = "task_query_failed"
	ErrTaskFailed      = "task_failed"
	ErrTaskTimeout     = "task_timeout"
	ErrDBUpdateFailed  = "db_update_failed"
)

// expectedStatusAfterAction maps a lifecycle action to the VM/CT status
// that Proxmox will report after the task completes successfully.
func expectedStatusAfterAction(action string) string {
	switch action {
	case "start", "reboot", "resume":
		return "running"
	case "stop", "shutdown", "hibernate":
		return "stopped"
	case "suspend":
		return "suspended"
	default:
		return ""
	}
}

// watchTaskAndUpdateStatus polls a Proxmox task until it completes, then
// updates the VM/CT status in the database and publishes an event so the
// frontend refetches with correct data. Runs in a background goroutine.
func watchTaskAndUpdateStatus(
	queries *db.Queries,
	eventPub *events.Publisher,
	pxClient *proxmox.Client,
	node string,
	upid string,
	vmID uuid.UUID,
	clusterID uuid.UUID,
	action string,
	resourceType string,
	haManaged bool,
) {
	newStatus := expectedStatusAfterAction(action)
	if newStatus == "" {
		return // unknown action, nothing to update
	}

	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("task watcher panicked", "upid", upid, "panic", r)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		// Poll until the task completes.
		for {
			status, err := pxClient.GetTaskStatus(ctx, node, upid)
			if err != nil {
				// Verbose Proxmox/transport error stays server-side.
				// Clients receive a sanitized public code only —
				// security review H2 found that earlier versions of
				// this handler leaked Proxmox URLs, internal hostnames,
				// and PVE stack traces verbatim into the WS stream.
				slog.Warn("task watcher: failed to get task status",
					"upid", upid, "error", err)
				eventPub.ClusterEventWithError(context.Background(), clusterID.String(),
					events.KindVMStateChange, resourceType, vmID.String(), action,
					ErrTaskQueryFailed)
				return
			}

			if status.Status == "stopped" {
				if status.ExitStatus != "OK" {
					// Log the verbose Proxmox exit status server-side
					// for debugging. Clients only see the sanitized
					// `task_failed` code; mapping back to a friendly
					// message is the client's responsibility.
					slog.Info("task watcher: task failed, publishing failure event",
						"upid", upid, "exit_status", redact.Text(status.ExitStatus))
					eventPub.ClusterEventWithError(context.Background(), clusterID.String(),
						events.KindVMStateChange, resourceType, vmID.String(), action,
						ErrTaskFailed)
					return
				}
				break
			}

			select {
			case <-ctx.Done():
				slog.Warn("task watcher: timed out waiting for task", "upid", upid)
				eventPub.ClusterEventWithError(context.Background(), clusterID.String(),
					events.KindVMStateChange, resourceType, vmID.String(), action,
					ErrTaskTimeout)
				return
			case <-time.After(2 * time.Second):
			}
		}

		// Task completed successfully — update the DB.
		if err := recordWatchedOutcome(ctx, queries, vmID, upid, action, newStatus, haManaged); err != nil {
			slog.Warn("task watcher: failed to update VM status",
				"vm_id", vmID, "status", newStatus, "error", err)
			eventPub.ClusterEventWithError(context.Background(), clusterID.String(),
				events.KindVMStateChange, resourceType, vmID.String(), action,
				ErrDBUpdateFailed)
			return
		}

		// Publish event so the frontend refetches with the correct data.
		eventPub.ClusterEvent(ctx, clusterID.String(),
			events.KindVMStateChange, resourceType, vmID.String(), action)
	}()
}

// vmStatusWriter is the one query the watcher writes the guest's status with.
type vmStatusWriter interface {
	UpdateVMStatus(ctx context.Context, arg db.UpdateVMStatusParams) error
}

// expectsLaterState reports whether the task that just ended did not itself move
// the guest. An HA-managed guest's power task (hastart, hastop) only asks the HA
// stack to act, which it does 10 to 20 seconds later, so the status the action
// expects is not yet the guest's: the collector reports the real state.
func expectsLaterState(upid string, haManaged bool) bool {
	t := taskTypeFromUPID(upid)
	return haManaged || t == "hastart" || t == "hastop"
}

// recordWatchedOutcome writes the status the finished action expects, unless the
// guest is HA-managed (expectsLaterState).
func recordWatchedOutcome(ctx context.Context, w vmStatusWriter, vmID uuid.UUID, upid, action, newStatus string, haManaged bool) error {
	if expectsLaterState(upid, haManaged) {
		slog.Info("task watcher: HA-managed guest, leaving its status to the collector",
			"vm_id", vmID, "action", action)
		return nil
	}
	slog.Info("task watcher: task completed, updating DB status",
		"vm_id", vmID, "action", action, "new_status", newStatus)
	return w.UpdateVMStatus(ctx, db.UpdateVMStatusParams{ID: vmID, Status: newStatus})
}
