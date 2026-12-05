package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// mountRemovesOnRun is whether mounting store makes PBS run a sync job that
// removes what its source lacks, or whether the configurations cannot tell.
// PBS runs, once the device is mounted, every job with run-on-mount whose store
// is this one, or, for a local job (no remote), whose remote-store is
// (proxmox-backup src/api2/admin/datastore.rs mount). An empty or unreadable
// configuration says nothing, and counts as removing: the mount then takes
// delete:backup as a run of the job would.
func mountRemovesOnRun(store string, configs []json.RawMessage) bool {
	for _, config := range configs {
		var job struct {
			Store          string          `json:"store"`
			Remote         string          `json:"remote"`
			RemoteStore    string          `json:"remote-store"`
			RunOnMount     json.RawMessage `json:"run-on-mount"`
			RemoveVanished json.RawMessage `json:"remove-vanished"`
		}
		var keys map[string]json.RawMessage
		if json.Unmarshal(config, &keys) != nil || len(keys) == 0 || json.Unmarshal(config, &job) != nil {
			return true
		}
		flag := func(raw json.RawMessage) (on, ok bool) {
			if raw == nil {
				return false, true
			}
			err := json.Unmarshal(raw, &on)
			return on, err == nil
		}
		runs, ok := flag(job.RunOnMount)
		if !ok {
			return true
		}
		if !runs || (job.Store != store && (job.Remote != "" || job.RemoteStore != store)) {
			continue
		}
		if removes, ok := flag(job.RemoveVanished); removes || !ok {
			return true
		}
	}
	return false
}

// mountSeesEveryJob is whether the token's own privileges let GET /admin/sync
// list every job: PBS drops a job the token cannot audit (Datastore.Audit on
// its store, Remote.Audit on its remote), and a mount runs them all as root@pam.
func mountSeesEveryJob(ctx context.Context, client *proxmox.PBSClient) bool {
	for _, need := range []struct{ path, privilege string }{
		{"/datastore", "Datastore.Audit"}, {"/remote", "Remote.Audit"},
	} {
		perms, err := client.ListPermissions(ctx, "", need.path)
		if err != nil {
			return false
		}
		// The value is propagate: a grant that does not propagate does not cover
		// /datastore/<store> or /remote/<remote>, where PBS checks each job.
		if !perms[need.path][need.privilege] {
			return false
		}
	}
	return true
}

// mountNeedsDeletePerm says whether mounting store would run a sync job that
// removes snapshots, or whether that cannot be told, which counts as yes: the
// the lists count only when the token sees every job; the live one when it is
// whole, else the jobs the collector stored, when there are any.
func (h *BackupHandler) mountNeedsDeletePerm(c fiber.Ctx, client *proxmox.PBSClient, pbsID uuid.UUID, store string) bool {
	ctx, cancel := h.readContext(c)
	defer cancel()
	// The collector's rows come from the same token, so they are as short.
	if !mountSeesEveryJob(ctx, client) {
		return true
	}
	var configs []json.RawMessage
	if jobs, err := client.GetEverySyncJob(ctx); err == nil {
		for _, job := range jobs {
			configs = append(configs, job.Config)
		}
	} else if rows, err := h.queries.ListPBSSyncJobsByServer(c.Context(), pbsID); err == nil && len(rows) > 0 {
		for _, row := range rows {
			configs = append(configs, row.Config)
		}
	} else {
		return true
	}
	return mountRemovesOnRun(store, configs)
}

// MountPBSDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/mount.
// The sync jobs a mount runs may remove snapshots: that takes delete:backup, as
// running such a job does.
func (h *BackupHandler) MountPBSDatastore(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	store := p.String("store")
	if err := h.requireVanishedPerm(c, pbsID, h.mountNeedsDeletePerm(c, client, pbsID, store)); err != nil {
		return err
	}
	upid, err := client.MountPBSDatastore(c.Context(), store)
	if err != nil {
		return mapPBSDeviceError(c, client, err)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "datastore_mount_started",
		UPID: upid, Description: "Mount datastore " + store})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_mount_started")
	return c.JSON(fiber.Map{"upid": upid})
}

// UnmountPBSDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/unmount.
func (h *BackupHandler) UnmountPBSDatastore(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	store := p.String("store")
	upid, err := client.UnmountPBSDatastore(c.Context(), store)
	if err != nil {
		return mapPBSDeviceError(c, client, err)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "datastore_unmount_started",
		UPID: upid, Description: "Unmount datastore " + store})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_unmount_started")
	return c.JSON(fiber.Map{"upid": upid})
}

// mapPBSDeviceError answers a refused mount or unmount. A 404 is the missing
// route only on a server known to be older than the floor: a server that has it
// answers 404 for a store it lacks.
func mapPBSDeviceError(c fiber.Ctx, client *proxmox.PBSClient, err error) error {
	if pbsCallNotOffered(err) && (!errors.Is(err, proxmox.ErrNotFound) || pbsKnownBelow(c.Context(), client, proxmox.CapPBSRemovableDatastore)) {
		return fiber.NewError(http.StatusNotImplemented, "Removable datastores need Proxmox Backup Server 3.2.12 or newer.")
	}
	return mapPBSHostError(err, "mount")
}
