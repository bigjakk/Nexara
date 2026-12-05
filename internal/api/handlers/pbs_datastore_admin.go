package handlers

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// pbsDatastoreCreateTexts, pbsDatastoreCreateFlags and pbsDatastoreCreateCounts
// are what a create sets beyond the datastore's options, under PBS's names.
var (
	pbsDatastoreCreateTexts = []string{"name", "path", "backing-device", "backend", "prune-schedule"}
	pbsDatastoreCreateFlags = []string{"reuse-datastore", "overwrite-in-use"}
	pbsDatastoreCreateKeeps = []string{
		"keep-last", "keep-hourly", "keep-daily", "keep-weekly", "keep-monthly", "keep-yearly",
	}
)

// pbsDatastoreCreateForm is the form a create sends PBS: the options the caller
// named and what only a create has.
func pbsDatastoreCreateForm(p *apischema.Params) url.Values {
	form := datastoreSettingsForm(p)
	for _, key := range pbsDatastoreCreateTexts {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range pbsDatastoreCreateFlags {
		if on, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(on))
		}
	}
	for _, key := range pbsDatastoreCreateKeeps {
		if n, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(n, 10))
		}
	}
	return form
}

// CreatePBSDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores.
func (h *BackupHandler) CreatePBSDatastore(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	form := pbsDatastoreCreateForm(p)
	name := form.Get("name")
	if err := validatePBSDatastorePath(form.Get("path"), form.Get("backing-device"), form.Get("backend") != ""); err != nil {
		return err
	}
	// Reusing runs remove_dir_all on the datastore's .chunks, and overwriting the
	// in-use marker takes a bucket over from the host that uses it: both destroy
	// what another datastore holds, as removing with destroy-data does.
	if form.Get("reuse-datastore") == "true" || form.Get("overwrite-in-use") == "true" {
		if err := requirePBSScopePerm(c, scope, "delete", "backup"); err != nil {
			return err
		}
	}
	upid, err := client.CreatePBSDatastore(c.Context(), form)
	if err != nil {
		return mapPBSHostError(err, "datastore-allocate")
	}
	extra := map[string]any{"resource_name": name, "s3": form.Has("backend"), "removable": form.Has("backing-device"),
		"reuse": form.Get("reuse-datastore") == "true"}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Store: name, Action: "pbs_datastore_created",
		UPID: upid, Description: "Create datastore " + name, Extra: extra})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_datastore_created")
	return c.JSON(fiber.Map{"upid": upid})
}

// pbsStoreCleanup counts what PBS removes with a datastore unless the jobs are
// kept: the verify, sync and prune jobs of the store and the ACL entries at or
// below /datastore/<store>. ok is false when a read failed, so the count is not
// a count.
type pbsStoreCleanup struct {
	jobs, acl int
	ok        bool
}

func readPBSStoreCleanup(ctx context.Context, client *proxmox.PBSClient, store string) pbsStoreCleanup {
	var out pbsStoreCleanup
	syncJobs, err := client.GetSyncJobs(ctx)
	if err != nil {
		return out
	}
	verifyJobs, err := client.GetVerifyJobs(ctx)
	if err != nil {
		return out
	}
	pruneJobs, err := client.GetPruneJobs(ctx)
	if err != nil {
		return out
	}
	tapeJobs, err := client.GetTapeBackupJobs(ctx)
	if err != nil {
		return out
	}
	entries, _, err := client.ListACL(ctx, "", false)
	if err != nil {
		return out
	}
	for _, j := range tapeJobs {
		if j.Store == store {
			out.jobs++
		}
	}
	for _, j := range syncJobs {
		if j.Store == store {
			out.jobs++
		}
	}
	for _, j := range verifyJobs {
		if j.Store == store {
			out.jobs++
		}
	}
	for _, j := range pruneJobs {
		if j.Store == store {
			out.jobs++
		}
	}
	root := "/datastore/" + store
	for _, e := range entries {
		if e.Path == root || strings.HasPrefix(e.Path, root+"/") {
			out.acl++
		}
	}
	out.ok = true
	return out
}

// DeletePBSDatastore handles DELETE /api/v1/pbs-servers/:pbs_id/datastores/:store.
//
// PBS removes the store's jobs and ACL entries BEFORE its delete task starts and
// before it answers, so a failure can leave them gone: Nexara counts them before
// and, on a failure, after, and audits what was lost either way (the
// partial-delete class). destroy-data takes delete:backup beyond delete:pbs.
func (h *BackupHandler) DeletePBSDatastore(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSHostPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	destroy := p.Bool("destroy-data")
	if destroy {
		if err := requirePBSScopePerm(c, scope, "delete", "backup"); err != nil {
			return err
		}
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	store := p.String("store")
	keep := p.Bool("keep-job-configs")
	req := proxmox.PBSDatastoreRemoval{DestroyData: destroy, KeepJobConfigs: keep, Digest: optStr(p, "digest")}

	var before pbsStoreCleanup
	if !keep {
		ctx, cancel := h.readContext(c)
		before = readPBSStoreCleanup(ctx, client, store)
		cancel()
		if !before.ok {
			slog.Warn("PBS jobs and ACL could not be read before a datastore removal; the audit cannot count them",
				"pbs_id", pbsID, "store", store)
		}
		// PBS deletes the store's jobs and its whole /datastore/<store> ACL subtree
		// with it, and lists only what the token may audit: a count of none proves
		// nothing. So the removal always takes the permissions to delete backup jobs
		// and to change access, whatever the counts say; the audit keeps them as
		// information.
		if err := requirePBSScopePerm(c, scope, "delete", "backup"); err != nil {
			return err
		}
		if err := requirePBSScopePerm(c, scope, "manage", "access"); err != nil {
			return err
		}
	}
	extra := map[string]any{"resource_name": store, "destroy_data": destroy, "keep_job_configs": keep}

	upid, err := client.DeletePBSDatastore(c.Context(), store, req)
	if err != nil {
		// PBS may have removed jobs and permissions before it failed.
		if !keep && before.ok {
			ctx, cancel := h.readContext(c)
			after := readPBSStoreCleanup(ctx, client, store)
			cancel()
			if after.ok && (after.jobs < before.jobs || after.acl < before.acl) {
				extra["partial"] = true
				extra["jobs_removed"] = before.jobs - after.jobs
				extra["acl_removed"] = before.acl - after.acl
				h.auditPBS(c, scope, pbsID, store, "pbs_datastore_removed", extra)
				h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_datastore_removed")
			}
		}
		return mapPBSConfigWriteError(err, "datastore-allocate")
	}
	if !keep {
		if before.ok {
			extra["jobs_removed"], extra["acl_removed"] = before.jobs, before.acl
		} else {
			extra["removed_unknown"] = true
		}
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: scope, PBSID: pbsID, Store: store, Action: "pbs_datastore_removed",
		UPID: upid, Description: "Remove datastore " + store, Extra: extra})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "pbs_datastore_removed")
	return c.JSON(fiber.Map{"upid": upid})
}

// RefreshPBSS3Datastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/s3-refresh.
func (h *BackupHandler) RefreshPBSS3Datastore(c fiber.Ctx, p *apischema.Params) error {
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
	upid, err := client.RefreshPBSS3Datastore(c.Context(), store)
	if err != nil {
		return mapProxmoxError(err)
	}
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "datastore_s3_refresh_started",
		UPID: upid, Description: "Refresh datastore " + store + " from its S3 bucket"})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_s3_refresh_started")
	return c.JSON(fiber.Map{"upid": upid})
}

// GetPBSS3Statistics handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/s3-statistics.
func (h *BackupHandler) GetPBSS3Statistics(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	ctx, cancel := h.readContext(c)
	defer cancel()
	status, err := client.GetDatastoreS3Status(ctx, p.String("store"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(status)
}
