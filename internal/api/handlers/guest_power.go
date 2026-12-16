package handlers

import (
	"github.com/gofiber/fiber/v3"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// guestPowerCall is one power action on a resolved guest: everything the admin VM
// and container routes and the portal's power routes have in common once each has
// decided the caller may send it.
type guestPowerCall struct {
	Client  *proxmox.Client
	Guest   db.Vm
	Node    db.Node
	Cluster db.Cluster
	// Container selects the container route; the admin handlers say which they are.
	Container bool
	// Action is the name the audit row and task carry; "hibernate" is a VM's
	// suspend to disk (Power.ToDisk set by the caller).
	Action string
	Power  proxmox.VMPowerParams
	// Via marks the audit row's origin ("portal"); empty for the admin routes.
	Via string
}

// performGuestPower sends the action to Proxmox, records the task through
// TrackTask (the request's user is the actor) and starts the status watcher. An
// error is the Proxmox client's own, unmapped: the caller decides what its
// audience sees.
func performGuestPower(c fiber.Ctx, queries *db.Queries, eventPub *events.Publisher, call guestPowerCall) (string, error) {
	guest, resourceType := call.Guest, "vm"
	var (
		upid string
		err  error
	)
	if call.Container {
		resourceType = "container"
		upid, err = call.Client.CTPowerAction(c.Context(), call.Node.Name, int(guest.Vmid), call.Action, call.Power)
	} else {
		route := call.Action
		if route == "hibernate" {
			route = "suspend" // with todisk
		}
		upid, err = call.Client.VMPowerAction(c.Context(), call.Node.Name, int(guest.Vmid), route, call.Power)
	}
	if err != nil {
		return "", err
	}

	extra := map[string]any{"vmid": guest.Vmid}
	if call.Via != "" {
		extra["via"] = call.Via
	}
	TrackTask(c, queries, eventPub, TrackTaskParams{
		ClusterID:    call.Cluster.ID,
		Node:         call.Node.Name,
		ResourceType: resourceType,
		ResourceID:   guest.ID.String(),
		ResourceName: guest.Name,
		Action:       call.Action,
		UPID:         upid,
		Description:  guestActionDesc(call.Action, guest),
		Extra:        extra,
	})

	// Watch the task in the background and update the DB when it completes.
	// The watcher publishes a vm_state_change event only after the DB is updated
	// with the real status, avoiding premature refetches of stale data.
	watchTaskAndUpdateStatus(queries, eventPub, call.Client, call.Node.Name, upid, guest.ID, call.Cluster.ID,
		call.Action, resourceType, guest.HaState != "")
	return upid, nil
}
