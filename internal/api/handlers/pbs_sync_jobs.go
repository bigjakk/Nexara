package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// A sync job's options a create or a change may set, under PBS's own names
// (registry_pbs_sync.go declares them; proxmox-backup src/api2/config/sync.rs):
// text, namespaces, whole numbers and flags, and the group filter, a list sent
// as repeated keys as PBS's GUI sends one; the encryption keys (PBS 4.1.9), an
// active one for a push and the associated ones, are a key id and a list of them.
var (
	pbsSyncJobTextOptions = []string{"store", "remote", "remote-store", "owner", "schedule", "comment",
		"rate-in", "burst-in", "rate-out", "burst-out", "active-encryption-key"}
	// pbsSyncJobListOptions are sent as repeated keys.
	pbsSyncJobListOptions      = []string{"group-filter", "associated-key"}
	pbsSyncJobNamespaceOptions = []string{"ns", "remote-ns"}
	pbsSyncJobCountOptions     = []string{"max-depth", "transfer-last", "worker-threads"}
	pbsSyncJobFlagOptions      = []string{"remove-vanished", "resync-corrupt", "encrypted-only", "verified-only",
		"run-on-mount", "unmount-on-done"}
)

// pbsSyncJobAuditValues are the options a sync job's audit row records by
// value, under these keys: where the job reads from and writes to, and when it
// runs. The others, a comment or a filter among them, are named in fields only.
var pbsSyncJobAuditValues = []struct{ option, detail string }{
	{"store", "store"}, {"remote", "remote"}, {"remote-store", "remote_store"}, {"ns", "ns"},
	{"remote-ns", "remote_ns"}, {"sync-direction", "sync_direction"}, {"schedule", "schedule"},
}

// pbsSyncJobKind is how a sync job's options compare with PBS's reading of
// them (auditFields): a count is stored as the number, and a flag sent as true
// or false as a JSON boolean, so an option sent as it already is names nothing.
var pbsSyncJobKind = func() pvefield.Kind {
	stored := map[string]pvefield.Store{}
	for _, key := range pbsSyncJobCountOptions {
		stored[key] = pvefield.Number
	}
	for _, key := range pbsSyncJobFlagOptions {
		stored[key] = pbsFlagStored
	}
	return pvefield.Kind{Stored: stored}
}()

// pbsFlagStored is how PBS stores a flag sent as true or false.
func pbsFlagStored(sent string, update map[string]string) (json.RawMessage, bool) {
	if on, err := strconv.ParseBool(sent); err == nil {
		return json.RawMessage(strconv.FormatBool(on)), true
	}
	return pvefield.Text(sent, update)
}

// requireVanishedPerm holds a write or a run that leaves PBS removing what the
// source no longer has (remove-vanished) to delete:backup too, as deleting a
// snapshot is: a pull then deletes every group of the job's owner that the
// source lacks (proxmox-backup src/server/pull.rs). The coordinator's decision,
// extending operator decision 4: whatever makes PBS delete backups needs it.
func (h *BackupHandler) requireVanishedPerm(c fiber.Ctx, pbsID uuid.UUID, removes bool) error {
	if !removes {
		return nil
	}
	_, err := h.requirePBSPerm(c, pbsID, "delete")
	return err
}

// syncJobRemovesVanished is whether a job has remove-vanished set: from job, as
// just read from PBS, or, when that read failed (nil), from the configuration
// the collector last stored. known is false when neither tells: a stored
// configuration a PBS pass never filled ('{}') says nothing.
func (h *BackupHandler) syncJobRemovesVanished(ctx context.Context, pbsID uuid.UUID, jobID string, job *proxmox.PBSSyncJob) (removes, known bool) {
	var config json.RawMessage
	if job != nil {
		config = job.Config
	} else if rows, err := h.queries.ListPBSSyncJobsByServer(ctx, pbsID); err == nil {
		for _, row := range rows {
			if row.JobID == jobID {
				config = row.Config
			}
		}
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(config, &keys) != nil || len(keys) == 0 {
		return false, false
	}
	var on bool
	if raw, ok := keys["remove-vanished"]; ok && json.Unmarshal(raw, &on) != nil {
		return false, false
	}
	return on, true
}

// syncJobForm is the form of the options a sync job's create or change sends
// PBS: each one the caller named, a flag as true or false, and a namespace only
// when it names one (the root is PBS's default, and a PBS before 2.2 knows no
// namespace), an emptied one on a change as delete. The create adds its
// direction, the change its delete list and digest.
func syncJobForm(p *apischema.Params, change bool) url.Values {
	form := url.Values{}
	for _, key := range pbsSyncJobTextOptions {
		if v, ok := p.OptString(key); ok {
			form.Set(key, v)
		}
	}
	for _, key := range pbsSyncJobNamespaceOptions {
		if ns, ok := p.OptString(key); ok && ns != "" {
			form.Set(key, ns)
		} else if ok && change {
			form.Add("delete", key)
		}
	}
	for _, key := range pbsSyncJobCountOptions {
		if n, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(n, 10))
		}
	}
	for _, key := range pbsSyncJobFlagOptions {
		if on, ok := p.OptBool(key); ok {
			form.Set(key, strconv.FormatBool(on))
		}
	}
	for _, key := range pbsSyncJobListOptions {
		for _, v := range p.Strings(key) {
			form.Add(key, v)
		}
	}
	return form
}

// requireKeyUsePerm: naming an encryption key on a job, or clearing one, decides
// what PBS decrypts into plaintext or sends unencrypted, and PBS asks only that
// Nexara's token holds the key, so the caller needs manage:pbs, as the keys' own routes do.
func (h *BackupHandler) requireKeyUsePerm(c fiber.Ctx, pbsID uuid.UUID, form url.Values) error {
	keys := []string{"active-encryption-key", "associated-key"}
	used := false
	for _, k := range keys {
		used = used || form.Has(k) || slices.Contains(form["delete"], k)
	}
	if !used {
		return nil
	}
	return h.requireKeyManage(c, pbsID, "Setting or clearing a sync job's encryption keys needs manage:pbs.")
}

// requireKeyManage is manage:pbs with a sentence for its refusal; any other
// failure (no such server, a database error) passes through as it is.
func (h *BackupHandler) requireKeyManage(c fiber.Ctx, pbsID uuid.UUID, refusal string) error {
	_, err := h.requirePBSHostPerm(c, pbsID, "manage")
	var fe *fiber.Error
	if errors.As(err, &fe) && fe.Code == fiber.StatusForbidden {
		return fiber.NewError(fiber.StatusForbidden, refusal)
	}
	return err
}

// pbsSyncJobKeyFreeOptions are the options an edit may change on a job that has
// encryption keys without manage:pbs: they decide when it runs and how fast, not
// what it reads or writes, or which keys apply to it.
var pbsSyncJobKeyFreeOptions = []string{"comment", "schedule", "rate-in", "burst-in", "rate-out", "burst-out"}

// requireKeyedJobPerm: a job that has keys, before or after the edit, reads and
// decrypts (or encrypts) by what its source, namespaces and filters say, so any
// edit beyond pbsSyncJobKeyFreeOptions needs manage:pbs. keyed is whether the
// job has a key; a job that could not be read counts as keyed.
func (h *BackupHandler) requireKeyedJobPerm(c fiber.Ctx, pbsID uuid.UUID, form url.Values, keyed bool) error {
	if !keyed {
		return nil
	}
	for key := range form {
		if key == "digest" || key == "delete" || slices.Contains(pbsSyncJobKeyFreeOptions, key) {
			continue
		}
		return h.requireKeyManage(c, pbsID, "Changing a sync job that has encryption keys needs manage:pbs.")
	}
	for _, key := range form["delete"] {
		if !slices.Contains(pbsSyncJobKeyFreeOptions, key) {
			return h.requireKeyManage(c, pbsID, "Changing a sync job that has encryption keys needs manage:pbs.")
		}
	}
	return nil
}

// syncJobHasKeys is whether a job's configuration names an active or associated key.
func syncJobHasKeys(config json.RawMessage) bool {
	var keys map[string]json.RawMessage
	if json.Unmarshal(config, &keys) != nil {
		return true
	}
	if _, ok := keys["active-encryption-key"]; ok {
		return true
	}
	raw, ok := keys["associated-key"]
	return ok && string(raw) != "[]" && string(raw) != "null"
}

// newSyncJobID is a new job's id as PBS's GUI makes one when none is given:
// "s-" and the first 13 characters of a UUID (www/window/SyncJobEdit.js).
func newSyncJobID() string {
	return "s-" + uuid.NewString()[:13]
}

// syncJobAudit is a sync job write's audit details: the job, by its id and its
// type (the change observer matches a job's own row by both), and the values of
// pbsSyncJobAuditValues the write set, "" for one it cleared.
func syncJobAudit(jobID string, form url.Values) map[string]any {
	details := map[string]any{"job_id": jobID, "job_type": "sync", "resource_name": jobID}
	for _, v := range pbsSyncJobAuditValues {
		auditOptionValue(details, form, v.option, v.detail, func(s string) string { return s })
	}
	return details
}

// readSyncJob reads a job around a write, bounded (readContext): the write is
// made or refused already, or does not depend on it.
func (h *BackupHandler) readSyncJob(c fiber.Ctx, client *proxmox.PBSClient, jobID string) (*proxmox.PBSSyncJob, error) {
	ctx, cancel := h.readContext(c)
	defer cancel()
	job, _, err := client.GetSyncJob(ctx, jobID)
	return job, err
}

// recordSyncJob writes a job as PBS answers it after a write into the sync jobs
// the collector stores (SetPBSSyncJobConfig), so the table shows it at once and
// the next pass reads it unchanged. A read or write that fails leaves that to
// the next pass.
func (h *BackupHandler) recordSyncJob(c fiber.Ctx, client *proxmox.PBSClient, pbsID uuid.UUID, jobID string) *proxmox.PBSSyncJob {
	job, err := h.readSyncJob(c, client, jobID)
	if err != nil || job.ID == "" {
		slog.Warn("failed to read back PBS sync job", "pbs_id", pbsID, "job_id", jobID, "error", err)
		return nil
	}
	if err := h.queries.SetPBSSyncJobConfig(c.Context(), db.SetPBSSyncJobConfigParams{
		PbsServerID: pbsID, JobID: job.ID, Store: job.Store, Remote: job.Remote, RemoteStore: job.RemoteStore,
		Schedule: job.Schedule, Comment: job.Comment, Config: job.Config,
	}); err != nil {
		slog.Warn("failed to record PBS sync job", "pbs_id", pbsID, "job_id", jobID, "error", err)
	}
	return job
}

// GetSyncJob handles GET /api/v1/pbs-servers/:pbs_id/sync-jobs/:job_id: the
// job's configuration read live, answered as {config, digest}, config in PBS's
// own names and digest the one a change sends back.
func (h *BackupHandler) GetSyncJob(c fiber.Ctx, p *apischema.Params) error {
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
	job, digest, err := client.GetSyncJob(c.Context(), p.String("job_id"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"config": job.Config, "digest": digest})
}

// CreateSyncJob handles POST /api/v1/pbs-servers/:pbs_id/sync-jobs. PBS is sent
// what the caller named, and an id made as PBS's GUI makes one when none was.
func (h *BackupHandler) CreateSyncJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	form := syncJobForm(p, false)
	if direction, ok := p.OptString("sync-direction"); ok {
		form.Set("sync-direction", direction)
	}
	jobID, ok := p.OptString("job_id")
	if !ok || jobID == "" {
		jobID = newSyncJobID()
	}
	form.Set("id", jobID)
	if err := h.requireKeyUsePerm(c, pbsID, form); err != nil {
		return err
	}
	if err := h.requireVanishedPerm(c, pbsID, form.Get("remove-vanished") == "true"); err != nil {
		return err
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.CreateSyncJob(c.Context(), form); err != nil {
		return mapProxmoxError(err)
	}
	h.recordSyncJob(c, client, pbsID, jobID)

	// Every option it set, by name, as a change's row names them.
	details := syncJobAudit(jobID, form)
	details["fields"] = slices.DeleteFunc(auditFieldNames(form), func(name string) bool { return name == "id" })
	h.auditPBS(c, cluster, pbsID, form.Get("store"), "sync_job_created", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "sync_job_created")
	return c.JSON(fiber.Map{"status": "created", "id": jobID})
}

// UpdateSyncJob handles PUT /api/v1/pbs-servers/:pbs_id/sync-jobs/:job_id. PBS
// is sent only what the caller named, so a change made from a stale read is
// refused for its digest (409, mapPBSConfigError). The job is read first, so
// the audit row names the fields the change moves (auditFields), or every one
// it sent, unverified, when that read fails.
func (h *BackupHandler) UpdateSyncJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	jobID := p.String("job_id")
	form := syncJobForm(p, true)
	// A key both set and cleared is refused (the encryption keys' hazard: PBS would silently take one).
	if err := pbsDeleteList(p, form); err != nil {
		return err
	}
	if err := h.requireKeyUsePerm(c, pbsID, form); err != nil {
		return err
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	// Whether the job ends up removing vanished backups: as the change sets it
	// (PBS sets after it deletes), clears it, or, below, as the job already is.
	on, set := p.OptBool("remove-vanished")
	cleared := !set && slices.Contains(form["delete"], "remove-vanished")
	if err := h.requireVanishedPerm(c, pbsID, set && on); err != nil {
		return err
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	var before map[string]json.RawMessage
	store := form.Get("store")
	var readDigest string
	job, err := func() (*proxmox.PBSSyncJob, error) {
		ctx, cancel := h.readContext(c)
		defer cancel()
		j, d, err := client.GetSyncJob(ctx, jobID)
		readDigest = d
		return j, err
	}()
	if err != nil {
		job = nil
	} else {
		if json.Unmarshal(job.Config, &before) != nil {
			before = nil
		}
		if store == "" {
			store = job.Store
		}
	}
	// A job that has keys, or whose state is unknown, is the key holders' to edit.
	if err := h.requireKeyedJobPerm(c, pbsID, form, job == nil || syncJobHasKeys(job.Config)); err != nil {
		return err
	}
	// Without the caller's digest the edit is pinned to what was just read, so a
	// key an admin adds meanwhile makes PBS refuse it.
	if !form.Has("digest") && job != nil && readDigest != "" {
		form.Set("digest", readDigest)
	}
	if !set && !cleared {
		removes, known := h.syncJobRemovesVanished(c.Context(), pbsID, jobID, job)
		if err := h.requireVanishedPerm(c, pbsID, removes || !known); err != nil {
			return err
		}
	}
	if err := client.UpdateSyncJob(c.Context(), jobID, form); err != nil {
		return mapPBSConfigError(err)
	}
	if job := h.recordSyncJob(c, client, pbsID, jobID); job != nil {
		store = job.Store
	}

	details := auditFields(syncJobAudit(jobID, form), auditSentOf(form), before, pbsSyncJobKind)
	h.auditPBS(c, cluster, pbsID, store, "sync_job_updated", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "sync_job_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeleteSyncJob handles DELETE /api/v1/pbs-servers/:pbs_id/sync-jobs/:job_id.
// What the job synced stays where it is.
func (h *BackupHandler) DeleteSyncJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}

	jobID := p.String("job_id")
	digest, _ := p.OptString("digest")
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	// Read before the row goes: it only labels the audit row.
	store := h.syncJobStore(c.Context(), pbsID, jobID)
	if err := client.DeleteSyncJob(c.Context(), jobID, digest); err != nil {
		return mapPBSConfigError(err)
	}
	if err := h.queries.DeletePBSSyncJob(c.Context(), db.DeletePBSSyncJobParams{PbsServerID: pbsID, JobID: jobID}); err != nil {
		slog.Warn("failed to drop PBS sync job", "pbs_id", pbsID, "job_id", jobID, "error", err)
	}

	h.auditPBS(c, cluster, pbsID, store, "sync_job_deleted", syncJobAudit(jobID, url.Values{}))
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "sync_job_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// ListRemotes handles GET /api/v1/pbs-servers/:pbs_id/remotes: the remotes the
// server's sync jobs pull from and push to, read live, never with a password.
func (h *BackupHandler) ListRemotes(c fiber.Ctx, p *apischema.Params) error {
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
	remotes, err := client.GetRemotes(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, remotes)
}

// ScanRemoteDatastores handles GET /api/v1/pbs-servers/:pbs_id/remotes/:remote/datastores.
func (h *BackupHandler) ScanRemoteDatastores(c fiber.Ctx, p *apischema.Params) error {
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
	stores, err := client.ScanRemoteDatastores(c.Context(), p.String("remote"))
	if err != nil {
		return pbsReachedHostError(err, "the remote", mapProxmoxError(err))
	}
	return RespondItems(c, stores)
}

// ScanRemoteNamespaces handles GET /api/v1/pbs-servers/:pbs_id/remotes/:remote/datastores/:store/namespaces.
func (h *BackupHandler) ScanRemoteNamespaces(c fiber.Ctx, p *apischema.Params) error {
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
	namespaces, err := client.ScanRemoteNamespaces(c.Context(), p.String("remote"), p.String("store"))
	if err != nil {
		return pbsReachedHostError(err, "the remote", mapProxmoxError(err))
	}
	return RespondItems(c, namespaces)
}

// ScanRemoteGroups handles GET /api/v1/pbs-servers/:pbs_id/remotes/:remote/datastores/:store/groups:
// the backup groups of one of its namespaces, ns ("" or omitted: the root).
func (h *BackupHandler) ScanRemoteGroups(c fiber.Ctx, p *apischema.Params) error {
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
	ns, _ := p.OptString("ns")
	groups, err := client.ScanRemoteGroups(c.Context(), p.String("remote"), p.String("store"), ns)
	if err != nil {
		return pbsReachedHostError(err, "the remote", mapProxmoxError(err))
	}
	return RespondItems(c, groups)
}
