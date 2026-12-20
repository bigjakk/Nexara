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

// The configuration of a PBS server's verify and prune jobs, and a prune job's
// run. A change sends PBS only what the caller named, under PBS's own names,
// with the digest of the read it was made from, so one made from a stale read
// is refused (409, mapPBSConfigError) rather than overwriting what changed
// since. A verify job's row, which the collector's next PBS pass would write,
// is written at once from PBS's own read-back, and its audit row names the job
// (job_id, job_type) and the options the write changed (fields, in PBS's
// names), by which the change observer tells that change was Nexara's
// (observedGlobalRules). Prune jobs are read live and have no row.

// pbsJobOptions are one kind of job's options under PBS's own names, by how a
// form carries them; registry_pbs_jobs.go declares each.
type pbsJobOptions struct {
	text, numbers, flags []string
}

// pbsVerifyJobOptions are a verify job's (pbs-api-types VerificationJobConfig).
var pbsVerifyJobOptions = pbsJobOptions{
	text:    []string{"store", "ns", "schedule", "comment"},
	numbers: []string{"max-depth", "outdated-after", "read-threads", "verify-threads"},
	flags:   []string{"ignore-verified"},
}

// pbsPruneJobOptions are a prune job's (pbs-api-types PruneJobConfig).
var pbsPruneJobOptions = pbsJobOptions{
	text: []string{"store", "ns", "schedule", "comment"},
	numbers: []string{"max-depth", "keep-last", "keep-hourly", "keep-daily", "keep-weekly", "keep-monthly",
		"keep-yearly"},
	flags: []string{"disable"},
}

// pbsJobFields is how PBS stores a job's options, as a change's audit row
// compares them with the job read first (auditFields): serde writes a number
// as a number and a flag as true or false, which the form sends as 1 or 0.
var pbsJobFields = pvefield.Kind{Stored: func() map[string]pvefield.Store {
	stored := map[string]pvefield.Store{}
	for _, o := range []pbsJobOptions{pbsVerifyJobOptions, pbsPruneJobOptions} {
		for _, key := range slices.Concat(o.numbers, o.flags) {
			stored[key] = pvefield.Number
		}
	}
	return stored
}()}

// form is the options the caller named, as PBS's form takes them: a number in
// decimal, a flag as 1 or 0. An empty ns, the root, is not sent: a new job's
// default, and a change's delete (changeForm).
func (o pbsJobOptions) form(p *apischema.Params) url.Values {
	form := url.Values{}
	for _, key := range o.text {
		if v, ok := p.OptString(key); ok && (key != "ns" || v != "") {
			form.Set(key, v)
		}
	}
	for _, key := range o.numbers {
		if v, ok := p.OptInt(key); ok {
			form.Set(key, strconv.FormatInt(v, 10))
		}
	}
	for _, key := range o.flags {
		if on, ok := p.OptBool(key); ok {
			form.Set(key, "0")
			if on {
				form.Set(key, "1")
			}
		}
	}
	return form
}

// changeForm adds to a change's form what it clears, as repeated delete keys
// as PBS's GUI sends a list, and its digest. An empty ns is the root, and
// moves the job there as a delete: a verify job's update ignores a root ns
// (proxmox-backup src/api2/config/verify.rs update_verification_job).
func changeForm(p *apischema.Params, form url.Values) url.Values {
	cleared := p.Strings("delete")
	if ns, ok := p.OptString("ns"); ok && ns == "" {
		cleared = append(cleared, "ns")
	}
	for _, key := range cleared {
		if !slices.Contains(form["delete"], key) {
			form.Add("delete", key)
		}
	}
	if digest, ok := p.OptString("digest"); ok {
		form.Set("digest", digest)
	}
	return form
}

// newPBSJobID is the id the caller named (job_id), or one made as PBS's GUI
// makes a new job's: prefix and the first 13 characters of a UUID
// (www/window/VerifyJobEdit.js "v-", PruneJobEdit.js "s-").
func newPBSJobID(p *apischema.Params, prefix string) string {
	if id, ok := p.OptString("job_id"); ok {
		return id
	}
	return prefix + uuid.NewString()[:13]
}

// pbsJobDetails is a job write's audit details: the job (job_id, and job_type,
// by which the observer tells a sync job from a verify job of the same id), and
// its namespace and schedule by value ("" once cleared), which a History reader
// wants to see. A comment is free text: an option is otherwise named only.
func pbsJobDetails(id, jobType string, form url.Values) map[string]any {
	details := map[string]any{"job_id": id, "job_type": jobType, "resource_name": id}
	same := func(v string) string { return v }
	auditOptionValue(details, form, "ns", "ns", same)
	auditOptionValue(details, form, "schedule", "schedule", same)
	return details
}

// readPBSJob reads a job for the records of a write, bounded as such a read is
// (readContext): nil when it cannot.
func (h *BackupHandler) readPBSJob(c fiber.Ctx, read func(context.Context) (*proxmox.PBSJobConfig, error)) map[string]json.RawMessage {
	ctx, cancel := h.readContext(c)
	defer cancel()
	cfg, err := read(ctx)
	if err != nil {
		return nil
	}
	return cfg.Config
}

// pbsJobText is a job's text option, "" when it has none.
func pbsJobText(cfg map[string]json.RawMessage, key string) string {
	var text string
	if json.Unmarshal(cfg[key], &text) != nil {
		return ""
	}
	return text
}

// pbsJobStore is the datastore of the first reading of a job that names one.
func pbsJobStore(readings ...map[string]json.RawMessage) string {
	for _, cfg := range readings {
		if store := pbsJobText(cfg, "store"); store != "" {
			return store
		}
	}
	return ""
}

// putVerifyJobRow writes a verify job's row from cfg, the job as PBS answers it
// just after Nexara's write, so its table shows the change at once; the
// triggers record it as they record a pass's (migrations/000165). Without that
// reading, or should the write fail, the collector's next pass writes the row.
func (h *BackupHandler) putVerifyJobRow(ctx context.Context, pbsID uuid.UUID, id string, cfg map[string]json.RawMessage) {
	if cfg == nil {
		return
	}
	raw, err := json.Marshal(cfg)
	if err == nil {
		err = h.queries.SetPBSVerifyJobConfig(ctx, db.SetPBSVerifyJobConfigParams{
			PbsServerID: pbsID,
			JobID:       id,
			Store:       pbsJobText(cfg, "store"),
			Schedule:    pbsJobText(cfg, "schedule"),
			Comment:     pbsJobText(cfg, "comment"),
			Config:      raw,
		})
	}
	if err != nil {
		slog.Warn("PBS verify job row not written; the next PBS pass writes it",
			"pbs_id", pbsID, "job_id", id, "error", err)
	}
}

// pbsJobMissingPhrases are section-config's lookup failure ("no such verification
// 'id'", "no such prune 'id'"), a plain 400 that would read as a gateway failure.
var pbsJobMissingPhrases = []string{"no such verification '", "no such prune '"}

const pbsJobMissingMessage = "That job no longer exists on the PBS server."

// mapPBSJobError is mapProxmoxError for a job read, with a job PBS does not hold a 404.
func mapPBSJobError(err error) error {
	return mapProxmoxDieError(fiber.StatusNotFound, pbsJobMissingMessage, pbsJobMissingPhrases, err)
}

// mapPBSJobChangeError is mapPBSConfigError for a change or a removal, which also finds the job missing.
func mapPBSJobChangeError(err error) error {
	var fe *fiber.Error
	if mapped := mapPBSJobError(err); errors.As(mapped, &fe) && fe.Code == fiber.StatusNotFound {
		return mapped
	}
	return mapPBSConfigError(err)
}

// GetVerifyJob handles GET /api/v1/pbs-servers/:pbs_id/verify-jobs/:job_id: the
// job as PBS's config read answers it, and the digest a change sends back.
func (h *BackupHandler) GetVerifyJob(c fiber.Ctx, p *apischema.Params) error {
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
	cfg, err := client.GetVerifyJobConfig(c.Context(), p.String("job_id"))
	if err != nil {
		return mapPBSJobError(err)
	}
	return c.JSON(cfg)
}

// CreateVerifyJob handles POST /api/v1/pbs-servers/:pbs_id/verify-jobs.
func (h *BackupHandler) CreateVerifyJob(c fiber.Ctx, p *apischema.Params) error {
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

	id := newPBSJobID(p, "v-")
	form := pbsVerifyJobOptions.form(p)
	details := pbsJobDetails(id, "verify", form)
	details["fields"] = auditFieldNames(form)
	form.Set("id", id)
	if err := client.CreateVerifyJob(c.Context(), form); err != nil {
		return mapProxmoxError(err)
	}

	h.putVerifyJobRow(c.Context(), pbsID, id, h.readPBSJob(c, func(ctx context.Context) (*proxmox.PBSJobConfig, error) {
		return client.GetVerifyJobConfig(ctx, id)
	}))
	h.auditPBS(c, cluster, pbsID, form.Get("store"), "verify_job_created", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "verify_job_created")
	return c.JSON(fiber.Map{"status": "created", "id": id})
}

// UpdateVerifyJob handles PUT /api/v1/pbs-servers/:pbs_id/verify-jobs/:job_id.
// The job is read before the change and after it: its audit row names the
// options the change moved (every one it sent, and fields_unverified, when the
// first read fails), and its row is written from the second.
func (h *BackupHandler) UpdateVerifyJob(c fiber.Ctx, p *apischema.Params) error {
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

	id := p.String("job_id")
	read := func(ctx context.Context) (*proxmox.PBSJobConfig, error) { return client.GetVerifyJobConfig(ctx, id) }
	before := h.readPBSJob(c, read)
	form := changeForm(p, pbsVerifyJobOptions.form(p))
	if err := client.UpdateVerifyJob(c.Context(), id, form); err != nil {
		return mapPBSJobChangeError(err)
	}

	after := h.readPBSJob(c, read)
	h.putVerifyJobRow(c.Context(), pbsID, id, after)
	details := auditFields(pbsJobDetails(id, "verify", form), auditSentOf(form), before, pbsJobFields)
	h.auditPBS(c, cluster, pbsID, pbsJobStore(after, before), "verify_job_updated", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "verify_job_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeleteVerifyJob handles DELETE /api/v1/pbs-servers/:pbs_id/verify-jobs/:job_id.
func (h *BackupHandler) DeleteVerifyJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	id := p.String("job_id")
	digest, _ := p.OptString("digest")
	store := h.verifyJobStore(c.Context(), pbsID, id)
	if err := client.DeleteVerifyJob(c.Context(), id, digest); err != nil {
		mapped := mapPBSJobChangeError(err)
		if fe := (*fiber.Error)(nil); errors.As(mapped, &fe) && fe.Code == fiber.StatusNotFound {
			h.dropVerifyJobRow(c.Context(), pbsID, id) // PBS no longer has it: nor does the list, which the event refreshes
			h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "verify_job_deleted")
		}
		return mapped
	}

	h.dropVerifyJobRow(c.Context(), pbsID, id)
	h.auditPBS(c, cluster, pbsID, store, "verify_job_deleted",
		map[string]any{"job_id": id, "job_type": "verify", "resource_name": id})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "verify_job_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// dropVerifyJobRow removes a verify job's row; one left behind goes with the next PBS pass.
func (h *BackupHandler) dropVerifyJobRow(ctx context.Context, pbsID uuid.UUID, id string) {
	if err := h.queries.DeletePBSVerifyJob(ctx, db.DeletePBSVerifyJobParams{PbsServerID: pbsID, JobID: id}); err != nil {
		slog.Warn("PBS verify job row not removed; the next PBS pass removes it",
			"pbs_id", pbsID, "job_id", id, "error", err)
	}
}

// GetPruneJob handles GET /api/v1/pbs-servers/:pbs_id/prune-jobs/:job_id, as
// GetVerifyJob a verify job.
func (h *BackupHandler) GetPruneJob(c fiber.Ctx, p *apischema.Params) error {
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
	cfg, err := client.GetPruneJobConfig(c.Context(), p.String("job_id"))
	if err != nil {
		return mapPBSJobError(err)
	}
	return c.JSON(cfg)
}

// CreatePruneJob handles POST /api/v1/pbs-servers/:pbs_id/prune-jobs.
func (h *BackupHandler) CreatePruneJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	// A prune job deletes backups, on its schedule or when run: delete:backup (operator decision 4, extended).
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	id := newPBSJobID(p, "s-")
	form := pbsPruneJobOptions.form(p)
	details := pbsJobDetails(id, "prune", form)
	details["fields"] = auditFieldNames(form)
	form.Set("id", id)
	if err := client.CreatePruneJob(c.Context(), form); err != nil {
		return mapProxmoxError(err)
	}

	h.auditPBS(c, cluster, pbsID, form.Get("store"), "prune_job_created", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "prune_job_created")
	return c.JSON(fiber.Map{"status": "created", "id": id})
}

// UpdatePruneJob handles PUT /api/v1/pbs-servers/:pbs_id/prune-jobs/:job_id,
// read before the change for its audit row as UpdateVerifyJob is.
func (h *BackupHandler) UpdatePruneJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	// A prune job deletes backups, on its schedule or when run: delete:backup (operator decision 4, extended).
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	id := p.String("job_id")
	before := h.readPBSJob(c, func(ctx context.Context) (*proxmox.PBSJobConfig, error) {
		return client.GetPruneJobConfig(ctx, id)
	})
	form := changeForm(p, pbsPruneJobOptions.form(p))
	if err := client.UpdatePruneJob(c.Context(), id, form); err != nil {
		return mapPBSJobChangeError(err)
	}

	details := auditFields(pbsJobDetails(id, "prune", form), auditSentOf(form), before, pbsJobFields)
	h.auditPBS(c, cluster, pbsID, pbsJobStore(before), "prune_job_updated", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "prune_job_updated")
	return c.JSON(fiber.Map{"status": "updated"})
}

// DeletePruneJob handles DELETE /api/v1/pbs-servers/:pbs_id/prune-jobs/:job_id.
// PBS checks Datastore.Modify, whatever its description says (src/api2/config/
// prune.rs delete_prune_job).
func (h *BackupHandler) DeletePruneJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	id := p.String("job_id")
	digest, _ := p.OptString("digest")
	store := pbsJobStore(h.readPBSJob(c, func(ctx context.Context) (*proxmox.PBSJobConfig, error) {
		return client.GetPruneJobConfig(ctx, id)
	}))
	if err := client.DeletePruneJob(c.Context(), id, digest); err != nil {
		return mapPBSJobChangeError(err)
	}

	h.auditPBS(c, cluster, pbsID, store, "prune_job_deleted",
		map[string]any{"job_id": id, "job_type": "prune", "resource_name": id})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "prune_job_deleted")
	return c.JSON(fiber.Map{"status": "deleted"})
}

// RunPruneJob handles POST /api/v1/pbs-servers/:pbs_id/prune-jobs/:job_id/run:
// the job runs now, a disabled one too, as PBS's Run now runs it. The job's
// datastore, which only labels the audit row, is read after the run started.
func (h *BackupHandler) RunPruneJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	// A prune job deletes backups, on its schedule or when run: delete:backup (operator decision 4, extended).
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	id := p.String("job_id")
	upid, err := client.RunPruneJob(c.Context(), id)
	if err != nil {
		return mapProxmoxError(err)
	}

	store := pbsJobStore(h.readPBSJob(c, func(ctx context.Context) (*proxmox.PBSJobConfig, error) {
		return client.GetPruneJobConfig(ctx, id)
	}))
	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "prune_job_triggered",
		UPID: upid, Description: "Prune job " + id,
		Extra: map[string]any{"job_id": id, "job_type": "prune", "resource_name": id}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "prune_job_triggered")
	return c.JSON(fiber.Map{"upid": upid})
}
