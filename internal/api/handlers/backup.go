package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/redis/go-redis/v9"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auth"
	"github.com/bigjakk/nexara/internal/backuparchive"
	"github.com/bigjakk/nexara/internal/backupcoverage"
	"github.com/bigjakk/nexara/internal/backupjobs"
	"github.com/bigjakk/nexara/internal/crypto"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
	"github.com/bigjakk/nexara/internal/redact"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// BackupHandler handles PBS backup management endpoints.
type BackupHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
	// downloads mints the tickets of a file restore's downloads (UseDownloads); nil without Redis.
	downloads *DownloadTickets
	// readTimeout bounds each read an action makes only to label or route
	// itself; zero means backupReadTimeout.
	readTimeout time.Duration
	// stopPoll is how long a force restore waits between looks at the guest's
	// stop task; zero means a second.
	stopPoll time.Duration
	// lastStorages is each cluster's last storage list read; see storageMemory.
	lastStorages storageMemory
	// archives is the process's archive inventory, which Refresh runs a pass
	// of; refreshWait how long Refresh waits for it, zero meaning refreshWaitDefault.
	archives    *backuparchive.Inventory
	refreshWait time.Duration
	// jobs is each cluster's backup jobs and the guests each covers, read
	// live and kept briefly: Coverage and a guest's Backups tab both ask.
	jobs *backupjobs.Cache
	// pool begins the transaction a token rotation holds the server's row in
	// (SetTxPool); nil in a test that rotates nothing.
	pool txOptionsBeginner
	// consoleJWT signs the PBS shell tokens (UseConsoleTokens); nil answers 503.
	// consoleRDB is the process's Redis, set with it: the shell refusals' counts and
	// the certificates PBS attested (pbs_certificates.go); nil keeps neither.
	consoleJWT *auth.JWTService
	consoleRDB *redis.Client
}

// NewBackupHandler creates a new backup handler.
func NewBackupHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *BackupHandler {
	return &BackupHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub,
		jobs: backupjobs.NewCache(backupjobs.DefaultTTL)}
}

// backupReadTimeout bounds the reads a backup action makes only to label or
// route itself. The two job-list reads CreateBackupJob makes to learn the id of
// the job it created only decorate an audit row, so neither may hold the create
// up: a client that times out on a slow create and retries makes a duplicate
// job. The storage list a restore chooses its storage from is read before
// anything is stopped or dispatched, so a node slow to answer costs the restore
// a refusal, not a guest left half done.
const backupReadTimeout = 5 * time.Second

// SetReadTimeout narrows the bound on those reads, so that a test can make one
// time out without waiting for the production bound.
func (h *BackupHandler) SetReadTimeout(d time.Duration) { h.readTimeout = d }

// SetStopPollInterval shortens the wait between looks at a force restore's stop
// task, so that a test does not wait a second for each.
func (h *BackupHandler) SetStopPollInterval(d time.Duration) { h.stopPoll = d }

// SetRefreshWait sets how long the archive Refresh waits for its pass before
// it answers 202. Tests shorten it.
func (h *BackupHandler) SetRefreshWait(d time.Duration) { h.refreshWait = d }

// readContext is the request's context with the read bound on it.
func (h *BackupHandler) readContext(c fiber.Ctx) (context.Context, context.CancelFunc) {
	d := h.readTimeout
	if d <= 0 {
		d = backupReadTimeout
	}
	return context.WithTimeout(c.Context(), d)
}

// createPBSClient creates a PBS client for the given server ID. Routes
// through the per-server Proxmox client cache when one is available
// (set on the request via api/middleware), falling back to per-call
// construction otherwise.
func (h *BackupHandler) createPBSClient(c fiber.Ctx, pbsServerID uuid.UUID) (*proxmox.PBSClient, error) {
	return h.createPBSClientWithTimeout(c, pbsServerID, 30*time.Second)
}

// createPBSClientWithTimeout is createPBSClient with the timeout of the client
// it builds when there is no cache, for a call PBS takes long to answer (the
// system report). A cached client keeps the cache's own timeout.
func (h *BackupHandler) createPBSClientWithTimeout(c fiber.Ctx, pbsServerID uuid.UUID, timeout time.Duration) (*proxmox.PBSClient, error) {
	if cache := proxmoxCacheFromCtx(c); cache != nil {
		client, err := cache.GetPBS(c.Context(), pbsServerID)
		if err == nil {
			return client, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to create PBS client")
	}

	server, err := h.queries.GetPBSServer(c.Context(), pbsServerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}

	tokenSecret, err := crypto.Decrypt(server.TokenSecretEncrypted, h.encryptionKey)
	if err != nil {
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to decrypt PBS credentials")
	}

	client, err := proxmox.NewPBSClient(proxmox.ClientConfig{
		BaseURL:        server.ApiUrl,
		TokenID:        server.TokenID,
		TokenSecret:    tokenSecret,
		TLSFingerprint: server.TlsFingerprint,
		Timeout:        timeout,
	})
	if err != nil {
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to create PBS client")
	}

	return client, nil
}

// pbsIDFromParams reads the :pbs_id path parameter. The uuid format on the
// declaration has already refused anything that is not one, so a parse
// failure here is a defect in the schema rather than a caller mistake —
// which is exactly the split parseParamUUID encodes (500, not 400).
func pbsIDFromParams(p *apischema.Params) (uuid.UUID, error) {
	return parseParamUUID(p.String("pbs_id"))
}

// pbsTaskUPIDFromParams reads the :upid path parameter of the two PBS task
// routes and percent-decodes it.
//
// The decode is not optional here, the way it is for an id whose vocabulary
// happens to survive encodeURIComponent untouched. A UPID is colon-separated by
// construction — "UPID:<node>:<pid>:…:<user>@<realm>:" — and neither a colon nor
// an "@" is something a correct client may leave raw in a path segment, so the
// SPA always sends "UPID%3A…". Fiber runs with UnescapePath at its default of
// false and decodes only unreserved escapes (v3.6), so the "%3A" arrives as
// sent, and PBSClient.GetTaskLog then
// url.PathEscape-s it into the outbound path, escaping the "%" a second time.
// PBS was being asked for a task named "UPID%3A…" and answering that no such
// task exists — on every task, on every server, for as long as the routes have
// existed.
//
// This is NOT the decode taskUPID (vms.go) does for the PVE task routes, and the
// difference is where each falls back. taskUPID keeps the raw text when the
// unescape fails and leans on extractNodeFromUPID to reject what comes out;
// accessParam fails closed with a 400, which is the right shape here because
// there is no second check downstream to catch a value that was never a valid
// escape. The PBS routes address a fixed node ("localhost"), which is exactly
// why they never reached for taskUPID and never inherited its decode.
//
// What the decode makes expressible — a real "/" or a control byte, as in
// "A%2F..%2F..%2Fstatus" or "A%0Ab" — is refused at the choke point, in
// PBSClient.GetTaskLog/GetTaskStatus, not here; see the note on
// validatePBSTaskUPID. (A bare ".." and "%2E%2E" never reach the decode: the
// route's pattern wants a leading alphanumeric.) That guard has to pass the
// backslash this decode produces from "%5C", because PBS escapes a task's
// worker id to "\xNN" and most real PBS UPIDs carry one. The route's declared
// pattern cannot stand in for it: it matches the value AS IT ARRIVES, where
// "A%2F.." carries no slash at all.
func pbsTaskUPIDFromParams(p *apischema.Params) (string, error) {
	return accessParam(p.String("upid"), "UPID")
}

// requirePBSPerm gates an operation on a PBS server. If the PBS server is
// linked to a cluster, the caller must have (action, "backup") on that cluster
// — so a user with cluster-scoped backup rights cannot drive a PBS bound to a
// different cluster. Standalone PBS servers (no cluster_id) fall back to the
// global requirePerm.
//
// It returns the server's cluster so the caller can attribute its audit row to
// the same cluster it was just authorized against. That value is why this
// returns anything at all: the authorization here is the one place that already
// holds the binding, and every PBS datastore mutation below used to audit with
// a NULL cluster instead. A NULL cluster_id marks a GLOBAL audit entry, which
// the scoped audit reads hand only to holders of global view:audit — so a
// cluster-scoped operator could trigger a GC or delete a snapshot and then not
// find their own action in the audit log. Invalid is correct only for a
// standalone PBS, which genuinely belongs to no cluster.
func (h *BackupHandler) requirePBSPerm(c fiber.Ctx, pbsID uuid.UUID, action string) (pgtype.UUID, error) {
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgtype.UUID{}, fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return pgtype.UUID{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}
	if server.ClusterID.Valid {
		return server.ClusterID, requireClusterPerm(c, action, "backup", uuid.UUID(server.ClusterID.Bytes))
	}
	return pgtype.UUID{}, requirePerm(c, action, "backup")
}

// auditPBS records an action on one of a PBS server's datastores.
//
// The row is filed under the SERVER — resource_type pbs_server and the server's
// id, the same as its own create, update and delete rows — and names the
// datastore in details.datastore. A datastore has no id of its own and its name
// is unique only within one server (two servers can each have a "datastore01"),
// so the pair is its identity, and the server's id alone selects the server's
// whole History, configuration changes and datastore actions together. These
// rows used to be filed as "backup" under the datastore's name (or a job's),
// which named no server at all, and a standalone server has no cluster to tell
// them apart by either.
//
// resource_name is what the activity feed and the audit page label the row by,
// now that its resource_id is a server's UUID: the datastore, unless extra
// names something more specific — a snapshot, a job. extra is merged over both
// keys. Every handler that resolves a :pbs_id audits through here:
// TestGuard_PBSHandlersAuditThroughAuditPBS.
func (h *BackupHandler) auditPBS(c fiber.Ctx, cluster pgtype.UUID, pbsID uuid.UUID, store, action string, extra map[string]any) {
	details := make(map[string]any, len(extra)+2)
	if store != "" {
		details["datastore"] = store
		details["resource_name"] = store
	}
	maps.Copy(details, extra)
	if name, ok := details["resource_name"].(string); ok {
		details["resource_name"] = auditTruncate(name, maxAuditResourceNameLen)
	}
	// Marshalling strings, numbers and booleans cannot fail; the fallback keeps
	// the row rather than dropping it, as pbsAuditName does.
	raw, err := json.Marshal(details)
	if err != nil {
		raw = json.RawMessage(`{}`)
	}
	AuditLog(c, h.queries, h.eventPub, cluster, "pbs_server", pbsID.String(), action, raw)
}

// syncJobStore and verifyJobStore are the datastore a job works on, which the
// request that triggers it does not name: read from the jobs the collector last
// synced, "" for one it has not seen yet or when the read fails. The trigger has
// already been made, so this only labels its audit row.
func (h *BackupHandler) syncJobStore(ctx context.Context, pbsID uuid.UUID, jobID string) string {
	jobs, err := h.queries.ListPBSSyncJobsByServer(ctx, pbsID)
	if err != nil {
		return ""
	}
	for _, j := range jobs {
		if j.JobID == jobID {
			return j.Store
		}
	}
	return ""
}

func (h *BackupHandler) verifyJobStore(ctx context.Context, pbsID uuid.UUID, jobID string) string {
	jobs, err := h.queries.ListPBSVerifyJobsByServer(ctx, pbsID)
	if err != nil {
		return ""
	}
	for _, j := range jobs {
		if j.JobID == jobID {
			return j.Store
		}
	}
	return ""
}

// --- Live proxy endpoints ---

// ListDatastores handles GET /api/v1/pbs-servers/:pbs_id/datastores
func (h *BackupHandler) ListDatastores(c fiber.Ctx, p *apischema.Params) error {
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

	stores, err := client.GetDatastores(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, stores)
}

// GetDatastoreStatus handles GET /api/v1/pbs-servers/:pbs_id/datastores/status
func (h *BackupHandler) GetDatastoreStatus(c fiber.Ctx, p *apischema.Params) error {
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

	status, err := client.GetDatastoreStatus(c.Context())
	if err != nil {
		slog.Warn("PBS GetDatastoreStatus failed", "pbs_id", pbsID, "error", err)
		return mapProxmoxError(err)
	}

	return RespondItems(c, status)
}

// TriggerGC handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/gc
func (h *BackupHandler) TriggerGC(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	store := p.String("store")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	upid, err := client.TriggerGC(c.Context(), store)
	if err != nil {
		return mapProxmoxError(err)
	}

	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: store, Action: "gc_triggered",
		UPID: upid, Description: "Garbage collection on datastore " + store})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "gc_triggered")

	return c.JSON(fiber.Map{"upid": upid})
}

// snapshotRef is the (type, id, time) triple that names one PBS snapshot,
// in its namespace NS ("" the root). All three snapshot routes take it, and
// all three refused an empty type, an empty id or a zero time with one
// combined message. The declarations state the same rule a field at a time —
// MinLength on the two strings, a Minimum of 1 on the timestamp — so the
// rejection now names which of the three is wrong.
type snapshotRef struct {
	NS         string
	BackupType string
	BackupID   string
	BackupTime int64
}

// auditDetails is what a snapshot's audit rows record about it, labelled the
// way the Backup page names a snapshot's group.
func (r snapshotRef) auditDetails(store string) map[string]any {
	details := pbsGroupAuditDetails(store, r.NS, r.BackupType, r.BackupID)
	details["backup_time"] = r.BackupTime
	return details
}

// pbsGroupAuditDetails labels a backup group's audit row <store>/<ns>/<type>/<id>,
// or <store>/<type>/<id> in the root namespace, which a row records no ns for.
func pbsGroupAuditDetails(store, ns, backupType, backupID string) map[string]any {
	details := map[string]any{
		"resource_name": store + "/" + backupType + "/" + backupID,
		"backup_type":   backupType,
		"backup_id":     backupID,
	}
	if ns != "" {
		details["resource_name"] = store + "/" + ns + "/" + backupType + "/" + backupID
		details["ns"] = ns
	}
	return details
}

func snapshotRefFromParams(p *apischema.Params) snapshotRef {
	return snapshotRef{
		NS:         p.String("ns"),
		BackupType: p.String("backup_type"),
		BackupID:   p.String("backup_id"),
		BackupTime: p.Int("backup_time"),
	}
}

// DeleteSnapshot handles DELETE /api/v1/pbs-servers/:pbs_id/datastores/:store/snapshots
func (h *BackupHandler) DeleteSnapshot(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "delete")
	if err != nil {
		return err
	}

	store := p.String("store")
	req := snapshotRefFromParams(p)

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	if err := client.DeleteSnapshot(c.Context(), store, req.NS, req.BackupType, req.BackupID, req.BackupTime); err != nil {
		return mapProxmoxError(err)
	}

	// The lists read what the last sync stored; drop the snapshot from it now,
	// or it stays offered for minutes and a second delete fails on the PBS.
	// A failure here is only that delay: the next sync prunes it anyway.
	if err := h.queries.DeletePBSSnapshot(c.Context(), db.DeletePBSSnapshotParams{
		PbsServerID: pbsID,
		Datastore:   store,
		Ns:          req.NS,
		BackupType:  req.BackupType,
		BackupID:    req.BackupID,
		BackupTime:  req.BackupTime,
	}); err != nil {
		slog.Warn("drop a deleted snapshot from the cache", "pbs_id", pbsID, "error", err)
	}

	h.auditPBS(c, cluster, pbsID, store, "snapshot_deleted", req.auditDetails(store))
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "snapshot_deleted")

	return c.JSON(fiber.Map{"status": "deleted"})
}

type protectSnapshotRequest struct {
	snapshotRef
	Protected bool
}

// ProtectSnapshot handles PUT /api/v1/pbs-servers/:pbs_id/datastores/:store/snapshots/protect
func (h *BackupHandler) ProtectSnapshot(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	store := p.String("store")
	req := protectSnapshotRequest{snapshotRef: snapshotRefFromParams(p), Protected: p.Bool("protected")}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	if err := client.ProtectSnapshot(c.Context(), store, req.NS, req.BackupType, req.BackupID, req.BackupTime, req.Protected); err != nil {
		return mapProxmoxError(err)
	}

	action := "snapshot_protected"
	if !req.Protected {
		action = "snapshot_unprotected"
	}
	details := req.auditDetails(store)
	details["protected"] = req.Protected
	h.auditPBS(c, cluster, pbsID, store, action, details)

	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, action)

	return c.JSON(fiber.Map{"status": "ok"})
}

type updateSnapshotNotesRequest struct {
	snapshotRef
	Comment string
}

// GetSnapshotNotes handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/snapshots/notes
func (h *BackupHandler) GetSnapshotNotes(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	ref := snapshotRefFromParams(p)
	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	notes, err := client.GetSnapshotNotes(c.Context(), p.String("store"), ref.NS, ref.BackupType, ref.BackupID, ref.BackupTime)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(fiber.Map{"comment": notes})
}

// UpdateSnapshotNotes handles PUT /api/v1/pbs-servers/:pbs_id/datastores/:store/snapshots/notes
func (h *BackupHandler) UpdateSnapshotNotes(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	store := p.String("store")
	req := updateSnapshotNotesRequest{snapshotRef: snapshotRefFromParams(p), Comment: p.String("comment")}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	if err := client.UpdateSnapshotNotes(c.Context(), store, req.NS, req.BackupType, req.BackupID, req.BackupTime, req.Comment); err != nil {
		return mapProxmoxError(err)
	}

	// The comment itself is not recorded: a note is free text.
	h.auditPBS(c, cluster, pbsID, store, "snapshot_notes_updated", req.auditDetails(store))

	return c.JSON(fiber.Map{"status": "ok"})
}

// ChangeBackupGroupOwner handles PUT /api/v1/pbs-servers/:pbs_id/datastores/:store/groups/owner.
//
// It gives a backup group, every snapshot of one guest, to another user or API
// token: what a storage needs before it can add to a group someone else owns.
func (h *BackupHandler) ChangeBackupGroupOwner(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	store, ns := p.String("store"), p.String("ns")
	backupType, backupID, owner := p.String("backup_type"), p.String("backup_id"), p.String("owner")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.ChangeBackupOwner(c.Context(), store, ns, backupType, backupID, owner); err != nil {
		return mapProxmoxError(err)
	}

	// The snapshot list reads what the last sync stored; show the new owner
	// now. A failure here is only that delay: the next sync writes it anyway.
	if err := h.queries.SetPBSGroupOwner(c.Context(), db.SetPBSGroupOwnerParams{
		Owner:       owner,
		PbsServerID: pbsID,
		Datastore:   store,
		Ns:          ns,
		BackupType:  backupType,
		BackupID:    backupID,
	}); err != nil {
		slog.Warn("record a backup group's new owner", "pbs_id", pbsID, "error", err)
	}

	details := pbsGroupAuditDetails(store, ns, backupType, backupID)
	details["owner"] = owner
	h.auditPBS(c, cluster, pbsID, store, "backup_group_owner_changed", details)
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "backup_group_owner_changed")

	return c.JSON(fiber.Map{"status": "ok"})
}

const pbsStopRefusedMessage = "PBS refused to stop this task: Nexara's API token can stop only the tasks it " +
	"started, and any other needs Sys.Modify on /system/tasks."

var pbsStopRefusedPhrases = []string{"missing permissions 'sys.modify' on '/system/tasks'"}

// pbsTaskTypeFromUPID is the worker type of a PBS UPID,
// UPID:node:pid:pstart:taskid:starttime:type:id:user:. It sits one field later
// than a PVE UPID's, which has no task id, so taskTypeFromUPID cannot read it.
func pbsTaskTypeFromUPID(upid string) string {
	parts := strings.Split(upid, ":")
	if len(parts) >= 7 {
		return parts[6]
	}
	return ""
}

// pbsStoreFirstTasks are the worker types whose id starts with the datastore
// (proxmox-backup's WorkerTask::new_thread/spawn calls), so a stop of one is
// the datastore's History row.
var pbsStoreFirstTasks = map[string]bool{
	"garbage_collection": true, "verify": true, "verificationjob": true, "prune": true, "prunejob": true,
	"backup": true, "reader": true, "move-group": true, "move-namespace": true, "mount-device": true,
	"unmount-device": true, "create-datastore": true, "delete-datastore": true,
	"verify_group": true, "verify_snapshot": true, "s3-refresh": true, "sync": true,
}

// pbsStoreName is DATASTORE_SCHEMA's id: PROXMOX_SAFE_ID, 3 to 32 characters.
var pbsStoreName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{2,31}$`)

// pbsUnescapeID undoes proxmox-schema's escape_id for one segment: every byte
// outside [A-Za-z0-9_.] came out as \xNN, a dash in a datastore name too.
func pbsUnescapeID(seg string) string {
	var b strings.Builder
	for i := 0; i < len(seg); i++ {
		if seg[i] == '\\' && i+4 <= len(seg) && seg[i+1] == 'x' {
			if n, err := strconv.ParseUint(seg[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(seg[i])
	}
	return b.String()
}

// pbsTaskStoreFromUPID is the datastore a PBS UPID's worker id starts with, "" for
// a type whose id does not. PBS escapes the id (colons as \x3a, a dash in the name as \x2d).
func pbsTaskStoreFromUPID(upid string) string {
	parts := strings.Split(upid, ":")
	if len(parts) < 8 || !pbsStoreFirstTasks[parts[6]] {
		return ""
	}
	store, _, _ := strings.Cut(parts[7], `\x3a`)
	if store = pbsUnescapeID(store); pbsStoreName.MatchString(store) {
		return store
	}
	return ""
}

// StopTask handles POST /api/v1/pbs-servers/:pbs_id/tasks/:upid/stop, the Stop
// of PBS's task viewer. PBS lets a token stop its own tasks and any other only
// with Sys.Modify on /system/tasks, and refuses the rest with a 403. A PBS UPID
// is not a PVE task, so the row is audited under the server, as its other
// actions are.
func (h *BackupHandler) StopTask(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}
	upid, err := pbsTaskUPIDFromParams(p)
	if err != nil {
		return err
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	if err := client.StopTask(c.Context(), upid); err != nil {
		// PBS refuses another token's task with a plain bail!, which it answers
		// as a 400 that would read as a gateway failure (cached_user_info.rs
		// check_privs); its own words tell it from one.
		return mapProxmoxDieError(fiber.StatusForbidden, pbsStopRefusedMessage, pbsStopRefusedPhrases, err)
	}

	taskType := pbsTaskTypeFromUPID(upid)
	h.auditPBS(c, cluster, pbsID, pbsTaskStoreFromUPID(upid), "task_stopped",
		// stopped_upid, not pbs_upid: pbs_upid marks the task an entry STARTED,
		// and the History folds that entry into the task's live row.
		map[string]any{"stopped_upid": upid, "task_type": taskType, "resource_name": taskType})
	return c.JSON(fiber.Map{"upid": upid, "status": "stopped"})
}

// GetTaskLog handles GET /api/v1/pbs-servers/:pbs_id/tasks/:upid/log
func (h *BackupHandler) GetTaskLog(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	scope, err := h.requirePBSPerm(c, pbsID, "view")
	if err != nil {
		return err
	}

	upid, err := pbsTaskUPIDFromParams(p)
	if err != nil {
		return err
	}
	// A realm sync's log lists the directory's users, and PBS gives a preview,
	// which writes them nowhere else, the same worker type as a sync, so every
	// one needs manage:access, as the sync does (the operator's decision).
	if pbsTaskTypeFromUPID(upid) == "realm-sync" {
		if err := requirePBSScopePerm(c, scope, "manage", AccessResource); err != nil {
			return err
		}
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	// A caller that pages names start or limit, each sent as given; naming
	// neither reads the log's tail, so the line saying how the task ended is
	// never cut off.
	var entries []proxmox.PBSTaskLogEntry
	var total int
	var active *bool
	testStatus := p.Bool("test_status")
	if p.Has("start") || p.Has("limit") {
		entries, total, active, err = client.GetTaskLogPage(c.Context(), upid,
			optIntPtr(p.OptInt("start")), optIntPtr(p.OptInt("limit")), testStatus)
	} else {
		entries, total, active, err = client.GetTaskLog(c.Context(), upid, testStatus)
	}
	if err != nil {
		return mapProxmoxError(err)
	}

	// Each line is the worker's text, read at view:backup: a credential in it
	// (a notification target's or an S3 store's error) is kept as "(set)".
	for i := range entries {
		entries[i].T = redact.Text(entries[i].T)
	}

	// total is the log's whole line count, which is more than the entries when
	// the log was cut to its last page. active is answered only when asked for
	// (test_status): whether the worker still runs, read as the log was.
	if active == nil {
		return RespondList(c, entries, int64(total))
	}
	if entries == nil {
		entries = []proxmox.PBSTaskLogEntry{}
	}
	return c.JSON(pbsTaskLogResponse{Items: entries, Total: int64(total), Active: active})
}

// pbsTaskLogResponse is ListResponse with the attribute PBS answers beside a log
// read with test-status.
type pbsTaskLogResponse struct {
	Items  []proxmox.PBSTaskLogEntry `json:"items"`
	Total  int64                     `json:"total"`
	Active *bool                     `json:"active"`
}

type pruneDatastoreRequest struct {
	NS          string
	BackupType  string
	BackupID    string
	DryRun      bool
	KeepLast    int
	KeepHourly  int
	KeepDaily   int
	KeepWeekly  int
	KeepMonthly int
	KeepYearly  int
}

// PruneDatastore handles POST /api/v1/pbs-servers/:pbs_id/datastores/:store/prune
func (h *BackupHandler) PruneDatastore(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	// A real prune removes snapshots, so it takes delete:backup, as deleting
	// one does; a dry run only reports, and takes manage:backup (operator
	// decision 4, 2026-11-26).
	var cluster pgtype.UUID
	if p.Bool("dry_run") {
		cluster, err = h.requirePBSPerm(c, pbsID, "manage")
	} else {
		cluster, err = h.requirePBSPerm(c, pbsID, "delete")
	}
	if err != nil {
		return err
	}

	store := p.String("store")
	req := pruneDatastoreRequest{
		NS:          p.String("ns"),
		BackupType:  p.String("backup_type"),
		BackupID:    p.String("backup_id"),
		DryRun:      p.Bool("dry_run"),
		KeepLast:    int(p.Int("keep_last")),
		KeepHourly:  int(p.Int("keep_hourly")),
		KeepDaily:   int(p.Int("keep_daily")),
		KeepWeekly:  int(p.Int("keep_weekly")),
		KeepMonthly: int(p.Int("keep_monthly")),
		KeepYearly:  int(p.Int("keep_yearly")),
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	results, err := client.PruneDatastore(c.Context(), store, proxmox.PBSPruneParams{
		NS:          req.NS,
		BackupType:  req.BackupType,
		BackupID:    req.BackupID,
		DryRun:      req.DryRun,
		KeepLast:    req.KeepLast,
		KeepHourly:  req.KeepHourly,
		KeepDaily:   req.KeepDaily,
		KeepWeekly:  req.KeepWeekly,
		KeepMonthly: req.KeepMonthly,
		KeepYearly:  req.KeepYearly,
	})
	if err != nil {
		return mapProxmoxError(err)
	}

	if !req.DryRun {
		details := map[string]any{
			"keep_last":    req.KeepLast,
			"keep_hourly":  req.KeepHourly,
			"keep_daily":   req.KeepDaily,
			"keep_weekly":  req.KeepWeekly,
			"keep_monthly": req.KeepMonthly,
			"keep_yearly":  req.KeepYearly,
		}
		// One group's prune, labelled <store>[/<ns>]/<type>/<id> as the group's other rows are.
		maps.Copy(details, pbsGroupAuditDetails(store, req.NS, req.BackupType, req.BackupID))
		h.auditPBS(c, cluster, pbsID, store, "datastore_pruned", details)
		h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "datastore_pruned")
	}

	return RespondItems(c, results)
}

// RunSyncJob handles POST /api/v1/pbs-servers/:pbs_id/sync-jobs/:job_id/run
func (h *BackupHandler) RunSyncJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	jobID := p.String("job_id")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}
	// A run of a job with remove-vanished deletes backups, so it needs
	// delete:backup too: read from PBS, else from the collected configuration,
	// and one neither tells of is held to it.
	job, _ := h.readSyncJob(c, client, jobID)
	removes, known := h.syncJobRemovesVanished(c.Context(), pbsID, jobID, job)
	if err := h.requireVanishedPerm(c, pbsID, removes || !known); err != nil {
		return err
	}

	upid, err := client.RunSyncJob(c.Context(), jobID)
	if err != nil {
		return mapProxmoxError(err)
	}

	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: h.syncJobStore(c.Context(), pbsID, jobID),
		Action: "sync_job_triggered", UPID: upid, Description: "Sync job " + jobID,
		Extra: map[string]any{"job_id": jobID, "resource_name": jobID}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "sync_job_triggered")

	return c.JSON(fiber.Map{"upid": upid})
}

// RunVerifyJob handles POST /api/v1/pbs-servers/:pbs_id/verify-jobs/:job_id/run
func (h *BackupHandler) RunVerifyJob(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	cluster, err := h.requirePBSPerm(c, pbsID, "manage")
	if err != nil {
		return err
	}

	jobID := p.String("job_id")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	upid, err := client.RunVerifyJob(c.Context(), jobID)
	if err != nil {
		return mapProxmoxError(err)
	}

	h.trackPBSTask(c, pbsTaskParams{Cluster: cluster, PBSID: pbsID, Store: h.verifyJobStore(c.Context(), pbsID, jobID),
		Action: "verify_job_triggered", UPID: upid, Description: "Verify job " + jobID,
		Extra: map[string]any{"job_id": jobID, "resource_name": jobID}})
	h.eventPub.SystemEvent(c.Context(), events.KindPBSChange, "verify_job_triggered")

	return c.JSON(fiber.Map{"upid": upid})
}

// ListTasks handles GET /api/v1/pbs-servers/:pbs_id/tasks
func (h *BackupHandler) ListTasks(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	start, _ := p.OptInt("start")
	query := proxmox.PBSTaskQuery{
		Start:        int(start),
		Limit:        int(p.Int("limit")),
		TypeFilter:   p.String("typefilter"),
		UserFilter:   p.String("userfilter"),
		StatusFilter: p.Strings("statusfilter"),
		Store:        p.String("store"),
		Running:      p.Bool("running"),
		Errors:       p.Bool("errors"),
	}
	if v, ok := p.OptInt("since"); ok {
		query.Since = &v
	}
	if v, ok := p.OptInt("until"); ok {
		query.Until = &v
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	tasks, total, err := client.GetTasks(c.Context(), query)
	if err != nil {
		slog.Warn("PBS GetTasks failed", "pbs_id", pbsID, "error", err)
		return mapProxmoxError(err)
	}

	for i := range tasks {
		tasks[i].Status = redact.Text(tasks[i].Status)
	}
	return RespondList(c, tasks, int64(total))
}

// pbsNodeStatusResponse is what GET /pbs-servers/:pbs_id/node-status answers.
// The version is open to any authenticated caller; the node status needs
// Sys.Audit on /system/status, so a token without it gets the version, a null
// status and StatusRefused.
type pbsNodeStatusResponse struct {
	proxmox.PBSVersion
	Status        *proxmox.PBSNodeStatus `json:"status"`
	StatusRefused bool                   `json:"status_refused"`
}

// GetNodeStatus handles GET /api/v1/pbs-servers/:pbs_id/node-status
func (h *BackupHandler) GetNodeStatus(c fiber.Ctx, p *apischema.Params) error {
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

	version, err := client.GetVersion(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	out := pbsNodeStatusResponse{PBSVersion: *version}
	status, err := client.GetNodeStatus(c.Context())
	switch {
	case errors.Is(err, proxmox.ErrForbidden):
		out.StatusRefused = true
	case err != nil:
		return mapProxmoxError(err)
	default:
		out.Status = status
	}
	return c.JSON(out)
}

// GetTaskStatus handles GET /api/v1/pbs-servers/:pbs_id/tasks/:upid
func (h *BackupHandler) GetTaskStatus(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	upid, err := pbsTaskUPIDFromParams(p)
	if err != nil {
		return err
	}

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	status, err := client.GetTaskStatus(c.Context(), upid)
	if err != nil {
		return mapProxmoxError(err)
	}

	// PBS's exit status is the worker's text, read at view:backup like its log.
	status.ExitStatus = redact.Text(status.ExitStatus)
	return c.JSON(status)
}

// --- DB-backed endpoints ---

// ListSnapshots handles GET /api/v1/pbs-servers/:pbs_id/snapshots
func (h *BackupHandler) ListSnapshots(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	datastore := p.String("datastore")
	if datastore != "" {
		snaps, err := h.queries.ListPBSSnapshotsByDatastore(c.Context(), db.ListPBSSnapshotsByDatastoreParams{
			PbsServerID: pbsID,
			Datastore:   datastore,
		})
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to list snapshots")
		}
		return RespondItems(c, snaps)
	}

	snaps, err := h.queries.ListPBSSnapshotsByServer(c.Context(), pbsID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list snapshots")
	}

	return RespondItems(c, snaps)
}

// ListSyncJobs handles GET /api/v1/pbs-servers/:pbs_id/sync-jobs
func (h *BackupHandler) ListSyncJobs(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	jobs, err := h.queries.ListPBSSyncJobsByServer(c.Context(), pbsID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list sync jobs")
	}

	return RespondItems(c, jobs)
}

// ListPruneJobs handles GET /api/v1/pbs-servers/:pbs_id/prune-jobs
//
// Read live from PBS rather than from a collected table, like the datastore
// config beside it: prune jobs have no local mirror the way sync and verify
// jobs do, and the one consumer is a per-datastore panel.
//
// ?store= narrows to one datastore, applied here rather than passed upstream
// (see proxmox.GetPruneJobs for why). It is a convenience for API callers, not
// a boundary: anyone past the permission gate can omit it and get every job,
// exactly as ListSyncJobs already returns.
func (h *BackupHandler) ListPruneJobs(c fiber.Ctx, p *apischema.Params) error {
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

	jobs, err := client.GetPruneJobs(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, filterPruneJobsByStore(jobs, p.String("store")))
}

// filterPruneJobsByStore narrows a job list to one datastore. An empty store
// means "no filter", so a caller that omits the parameter gets everything.
// Always returns a non-nil slice: RespondItems renders nil as [], but an
// explicit empty slice keeps that from depending on the envelope helper.
func filterPruneJobsByStore(jobs []proxmox.PBSPruneJob, store string) []proxmox.PBSPruneJob {
	if store == "" {
		return jobs
	}
	filtered := make([]proxmox.PBSPruneJob, 0, len(jobs))
	for _, j := range jobs {
		if j.Store == store {
			filtered = append(filtered, j)
		}
	}
	return filtered
}

// ListVerifyJobs handles GET /api/v1/pbs-servers/:pbs_id/verify-jobs
func (h *BackupHandler) ListVerifyJobs(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	jobs, err := h.queries.ListPBSVerifyJobsByServer(c.Context(), pbsID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list verify jobs")
	}

	return RespondItems(c, jobs)
}

// datastoreMetricsTimeframes pairs each supported timeframe with its history
// window and the bucket width the query downsamples to.
//
// The two are chosen together on purpose. Samples land once per PBS sync —
// every METRICS_COLLECT_INTERVAL, but no more often than every 30s — so an
// un-bucketed 7-day window runs to some twenty thousand rows per datastore:
// megabytes of JSON, and a browser main thread that stops answering while it
// parses and lays them out. Every pairing here holds window/bucket to a couple
// of hundred points, already finer than the pixels available to draw them.
//
// This is a table rather than a switch so TestDatastoreMetricsWindowBounded
// can range over it, and a timeframe added later is covered by that bound
// without anyone remembering to add a test row.
var datastoreMetricsTimeframes = map[string]struct {
	window        time.Duration
	bucketSeconds int32
}{
	"1h":  {time.Hour, 60},
	"6h":  {6 * time.Hour, 300},
	"24h": {24 * time.Hour, 600},
	"7d":  {7 * 24 * time.Hour, 3600},
}

// datastoreMetricsDefaultTimeframe is what an unrecognised ?timeframe= falls
// back to; it must be a key of datastoreMetricsTimeframes.
//
// It is NOT the endpoint's default: a request that names no timeframe asks
// for the LATEST sample per datastore rather than for a window, which is a
// different query entirely. See PBSMetricsLatestTimeframe.
const datastoreMetricsDefaultTimeframe = "1h"

// PBSMetricsLatestTimeframe is the ?timeframe= value that selects the most
// recent sample per datastore instead of a history window, and is what the
// endpoint answers when the caller names none.
const PBSMetricsLatestTimeframe = "latest"

// PBSMetricsTimeframes is the ?timeframe= vocabulary
// GET /api/v1/pbs-servers/{pbs_id}/metrics accepts: the latest-sample mode
// first, then each history window shortest first.
//
// Exported so the endpoint's declaration in internal/api/registry_backup.go
// can use it as the parameter's enum, the way registry_ceph.go uses
// CephMetricsTimeframes — the list that validates a request and the table
// that maps a timeframe to its window are then held together by
// TestPBSMetricsTimeframesCoverTheTable rather than by whoever remembers to
// edit both.
//
// A slice rather than the map's keys because the docs render it in order,
// and a map gives a different order on every run.
var PBSMetricsTimeframes = []string{PBSMetricsLatestTimeframe, "1h", "6h", "24h", "7d"}

// datastoreMetricsWindow maps a requested timeframe to its window and bucket
// width, falling back to the default for anything unrecognised.
func datastoreMetricsWindow(timeframe string) (window time.Duration, bucketSeconds int32) {
	tf, ok := datastoreMetricsTimeframes[timeframe]
	if !ok {
		tf = datastoreMetricsTimeframes[datastoreMetricsDefaultTimeframe]
	}
	return tf.window, tf.bucketSeconds
}

// GetDatastoreMetrics handles GET /api/v1/pbs-servers/:pbs_id/metrics
func (h *BackupHandler) GetDatastoreMetrics(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	timeframe := p.String("timeframe")

	if timeframe == PBSMetricsLatestTimeframe {
		metrics, err := h.queries.GetLatestPBSDatastoreMetrics(c.Context(), pbsID)
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to get datastore metrics")
		}
		return RespondItems(c, metrics)
	}

	now := time.Now()
	window, bucketSeconds := datastoreMetricsWindow(timeframe)

	metrics, err := h.queries.GetPBSDatastoreMetricsHistory(c.Context(), db.GetPBSDatastoreMetricsHistoryParams{
		BucketSeconds: bucketSeconds,
		PbsServerID:   pbsID,
		StartTime:     now.Add(-window),
		EndTime:       now,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get datastore metrics history")
	}

	return RespondItems(c, metrics)
}

// GetDatastoreRRD handles GET /api/v1/pbs-servers/:pbs_id/datastores/:store/rrd
// Live proxy to PBS RRD — returns IO performance metrics (transfer rate, IOPS).
func (h *BackupHandler) GetDatastoreRRD(c fiber.Ctx, p *apischema.Params) error {
	pbsID, err := pbsIDFromParams(p)
	if err != nil {
		return err
	}
	if _, err := h.requirePBSPerm(c, pbsID, "view"); err != nil {
		return err
	}

	store := p.String("store")
	timeframe := p.String("timeframe")
	cf := p.String("cf")

	client, err := h.createPBSClient(c, pbsID)
	if err != nil {
		return err
	}

	entries, err := client.GetDatastoreRRD(c.Context(), store, timeframe, cf)
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, entries)
}

// ListSnapshotsByBackupID handles GET /api/v1/pbs-snapshots?backup_id=XXX
// Returns all PBS snapshots across all servers matching a given backup_id (VMID),
// filtered to PBS servers whose cluster the caller has view:backup on.
// Standalone PBS servers (no cluster_id) are visible only to callers with the
// global view:backup grant.
func (h *BackupHandler) ListSnapshotsByBackupID(c fiber.Ctx, p *apischema.Params) error {
	access, err := accessibleClusters(c, "view", "backup")
	if err != nil {
		return err
	}

	servers, err := h.queries.ListPBSServers(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list PBS servers")
	}
	allowedPBS := visiblePBSServers(access, servers)

	snaps, err := h.queries.ListPBSSnapshotsByBackupID(c.Context(), p.String("backup_id"))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list snapshots")
	}

	filtered := snaps[:0]
	for _, sn := range snaps {
		if _, ok := allowedPBS[sn.PbsServerID]; ok {
			filtered = append(filtered, sn)
		}
	}

	return RespondItems(c, filtered)
}

// visiblePBSServers is the PBS servers the caller may see backups on: a
// cluster-bound one on its cluster, a standalone one instance-wide.
func visiblePBSServers(access clusterAccess, servers []db.PbsServer) map[uuid.UUID]db.PbsServer {
	allowed := make(map[uuid.UUID]db.PbsServer, len(servers))
	for _, s := range servers {
		if s.ClusterID.Valid {
			if access.PermitsCluster(uuid.UUID(s.ClusterID.Bytes)) {
				allowed[s.ID] = s
			}
		} else if access.HasGlobal {
			allowed[s.ID] = s
		}
	}
	return allowed
}

// ListClusterSnapshotsByBackupID handles GET /api/v1/clusters/:cluster_id/pbs-snapshots
//
// A guest's backups, which PBS groups by VMID alone: a snapshot is this
// cluster's only when it lies in a datastore and namespace one of the cluster's
// pbs storages reads (pbstie.ClusterReadsDatastore), so another cluster's guest
// with the same VMID elsewhere is not offered here. Two clusters writing to one
// datastore and namespace cannot be told apart, and both are listed.
func (h *BackupHandler) ListClusterSnapshotsByBackupID(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	access, err := accessibleClusters(c, "view", "backup")
	if err != nil {
		return err
	}
	servers, err := h.queries.ListPBSServers(c.Context())
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list PBS servers")
	}
	allowedPBS := visiblePBSServers(access, servers)

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}
	// Unread, the storages are taken from the last reading that succeeded, and
	// the same rule is applied to them: never a snapshot the live read would
	// have refused, and nothing at all with no reading yet. Those rows rest on
	// remembered data, so the response says so and the panel offers no delete
	// or restore on them.
	ctx, cancel := h.readContext(c)
	live, err := client.ListStorageConfigs(ctx)
	cancel()
	storageUnread := err != nil
	var cfgs []pbstie.Storage
	if storageUnread {
		slog.Warn("guest backups: could not read the cluster's storages; filtering by the last reading",
			"cluster_id", clusterID, "error", err)
		cfgs = h.lastStorages.get(clusterID)
	} else {
		cfgs = pbstie.StoragesOf(live)
		h.lastStorages.put(clusterID, cfgs)
	}

	snaps, err := h.queries.ListPBSSnapshotsByBackupID(c.Context(), p.String("backup_id"))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list snapshots")
	}
	filtered := make([]db.PbsSnapshot, 0, len(snaps))
	for _, sn := range snaps {
		server, ok := allowedPBS[sn.PbsServerID]
		if ok && pbstie.ClusterReadsDatastore(cfgs, clusterID, server, servers, sn.Datastore, sn.Ns) {
			filtered = append(filtered, sn)
		}
	}
	return c.JSON(guestSnapshotList{Items: filtered, Total: int64(len(filtered)), StorageUnread: storageUnread})
}

// guestSnapshotList is the list envelope with one more field: StorageUnread
// says the cluster's storages could not be read, so the list was filtered by
// the last reading that succeeded (empty when there is none) and is read-only.
type guestSnapshotList struct {
	Items         []db.PbsSnapshot `json:"items"`
	Total         int64            `json:"total"`
	StorageUnread bool             `json:"storage_unread,omitempty"`
}

// maxRememberedStorages bounds storageMemory: one entry per cluster, and an
// install has far fewer clusters than this.
const maxRememberedStorages = 256

// storageMemory is the last storage list read from each cluster, as the tie
// rules read it (pbstie.Storage: no credential), for the guest Backups tab to
// filter by when a live read fails. In memory only: a restart forgets it, and
// the tab then lists nothing until a read succeeds.
type storageMemory struct {
	mu   sync.Mutex
	byID map[uuid.UUID][]pbstie.Storage
}

func (m *storageMemory) get(clusterID uuid.UUID) []pbstie.Storage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.byID[clusterID]
}

func (m *storageMemory) put(clusterID uuid.UUID, cfgs []pbstie.Storage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID == nil {
		m.byID = map[uuid.UUID][]pbstie.Storage{}
	}
	if _, known := m.byID[clusterID]; !known && len(m.byID) >= maxRememberedStorages {
		for id := range m.byID { // drop any one: a cluster past the bound is rare
			delete(m.byID, id)
			break
		}
	}
	m.byID[clusterID] = cfgs
}

// --- Backup Job endpoints (PVE vzdump) ---

// createPVEClient creates a PVE client for the given cluster ID. Routes
// through the per-server Proxmox client cache when one is available.
func (h *BackupHandler) createPVEClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID, 60*time.Second)
}

type triggerBackupRequest struct {
	VMID     string
	All      *bool
	Exclude  string
	Pool     string
	Stop     *bool
	Node     string
	Storage  string
	Mode     string
	Compress string
	Remove   *bool

	Protected              *bool
	NotesTemplate          string
	NotificationMode       string
	MailTo                 string
	PBSChangeDetectionMode string
	// Options are vzdump's options Proxmox's Back up now window does not offer.
	Options proxmox.BackupOptions
}

// backupOptionsFromParams reads the one-off backup's Options: those it shares
// with a job (vzdumpOptionsFromParams) and its own, each only when given.
func backupOptionsFromParams(p *apischema.Params) proxmox.BackupOptions {
	shared := vzdumpOptionsFromParams(p)
	return proxmox.BackupOptions{
		ExcludePath: shared.ExcludePath, IONice: shared.IONice, Pigz: shared.Pigz,
		LockWait: shared.LockWait, StopWait: shared.StopWait, StdExcludes: shared.StdExcludes,
		BWLimit: optIntPtr(p.OptInt("bwlimit")), Zstd: optIntPtr(p.OptInt("zstd")),
		Fleecing: p.String("fleecing"), Performance: p.String("performance"),
		PruneBackups: p.String("prune-backups"), MailNotification: p.String("mailnotification"),
	}
}

// selectsGuests is whether the request names guests to back up: anything but
// stop alone.
func (r triggerBackupRequest) selectsGuests() bool {
	return r.VMID != "" || r.Pool != "" || r.Exclude != "" || (r.All != nil && *r.All)
}

// selectionRefusal is the 400 for a request that names nothing to do, or a pool
// with exclude, which vzdump ignores (PVE/VZDump.pm).
func (r triggerBackupRequest) selectionRefusal() error {
	switch {
	case r.Pool != "" && r.Exclude != "":
		return fiber.NewError(fiber.StatusBadRequest, "exclude does not narrow a pool: Proxmox ignores it. Name pool or exclude, not both.")
	case !r.selectsGuests() && (r.Stop == nil || !*r.Stop):
		return fiber.NewError(fiber.StatusBadRequest, "Name what to back up: vmid, all, pool, or stop alone.")
	}
	return nil
}

// requireBackupStopPerm is what stop needs: it kills every backup running on
// the node, which Proxmox gates on Sys.Modify on the node.
func requireBackupStopPerm(c fiber.Ctx, clusterID uuid.UUID) error {
	return requireGuestActionPerm(c, "manage", "node", clusterID, "Stopping the node's running backups")
}

// requireBackupTuningPerm holds a backup's bandwidth limit, I/O priority or
// performance options to manage:cluster: Proxmox asks Sys.Modify on / for any of
// them, set or cleared, on a job and on a backup run now (pve-manager API2/Backup.pm,
// assert_param_permission_common), and Nexara's token holds it.
func requireBackupTuningPerm(c fiber.Ctx, clusterID uuid.UUID) error {
	return requireGuestActionPerm(c, "manage", "cluster", clusterID,
		"Setting a backup's bandwidth limit, I/O priority or performance options, which Proxmox lets only Sys.Modify on / do,")
}

// tunesBackup is whether a backup sets or clears one of the options
// requireBackupTuningPerm holds.
func tunesBackup(bwlimit, ionice bool, performance bool, cleared []string) bool {
	return bwlimit || ionice || performance || slices.ContainsFunc(cleared, func(k string) bool {
		return k == "bwlimit" || k == "ionice" || k == "performance"
	})
}

// requireBackupModePerms holds a backup in stop or suspend mode, which power-cycles
// each guest it backs up, to execute on the kinds it reaches: the listed
// guests' own, and both for a pool or all guests. A guest this cluster has no
// row for counts as both. An omitted mode is vzdump.conf's, which may be stop
// or suspend, so it is held the same.
func (h *BackupHandler) requireBackupModePerms(c fiber.Ctx, clusterID uuid.UUID, req triggerBackupRequest) error {
	return h.requireModePerms(c, clusterID, req.Mode, req.VMID)
}

// requireModePerms is requireBackupModePerms for a mode and a VMID list, empty
// when the backup reaches a pool or every guest.
func (h *BackupHandler) requireModePerms(c fiber.Ctx, clusterID uuid.UUID, mode, vmids string) error {
	what := "A backup in " + mode + " mode, which stops or suspends the guests it backs up,"
	switch mode {
	case "stop", "suspend":
	case "":
		what = "A backup that names no mode takes vzdump.conf's, which may stop or suspend the guests it backs up, and"
	default:
		return nil
	}
	kinds := map[string]bool{}
	ids := strings.FieldsFunc(vmids, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) })
	if len(ids) == 0 {
		kinds["vm"], kinds["container"] = true, true
	}
	for _, id := range ids {
		vmid, err := strconv.Atoi(id)
		var vm db.Vm
		if err == nil {
			vm, err = h.queries.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{ClusterID: clusterID, Vmid: int32(vmid)}) //nolint:gosec // a VMID, bounded by Proxmox's 999999999
		}
		switch {
		case err != nil:
			kinds["vm"], kinds["container"] = true, true
		default:
			kinds[guestResource(vm.Type == "lxc")] = true
		}
	}
	for _, kind := range []string{"vm", "container"} {
		if kinds[kind] {
			if err := requireGuestPowerPerm(c, kind, clusterID, what); err != nil {
				return err
			}
		}
	}
	return nil
}

// target names what the backup selects, for its audit row and task: the VMIDs,
// else the pool, else every guest of the node.
func (r triggerBackupRequest) target() string {
	switch {
	case r.VMID != "":
		return "VMID " + r.VMID
	case r.Pool != "":
		return "pool " + r.Pool
	case !r.selectsGuests():
		return "the node's running backups"
	}
	return "all guests"
}

// resourceID is the audit and task resource: the VMIDs, else the pool, else "all".
func (r triggerBackupRequest) resourceID() string {
	switch {
	case r.VMID != "":
		return r.VMID
	case r.Pool != "":
		return r.Pool
	case !r.selectsGuests():
		return "stop"
	}
	return "all"
}

// auditExtra is what the backup's audit row records of the request. The notes
// and the recipients are the operator's own text: only that they were set. Of
// the Options, which hold paths and other free text, only the names.
func (r triggerBackupRequest) auditExtra() map[string]any {
	extra := map[string]any{"vmid": r.VMID, "storage": r.Storage, "mode": r.Mode}
	if r.All != nil {
		extra["all"] = *r.All
	}
	if r.Stop != nil {
		extra["stop"] = *r.Stop
	}
	if r.Exclude != "" {
		extra["exclude"] = r.Exclude
	}
	if r.Pool != "" {
		extra["pool"] = r.Pool
	}
	if r.Remove != nil {
		extra["remove"] = *r.Remove
	}
	if r.Protected != nil {
		extra["protected"] = *r.Protected
	}
	if r.NotificationMode != "" {
		extra["notification_mode"] = r.NotificationMode
	}
	if r.PBSChangeDetectionMode != "" {
		extra["pbs_change_detection_mode"] = r.PBSChangeDetectionMode
	}
	if r.NotesTemplate != "" {
		extra["notes_template_set"] = true
	}
	if r.MailTo != "" {
		extra["mailto_set"] = true
	}
	if names := auditFieldNames(r.Options); len(names) > 0 {
		extra["options"] = names
	}
	return extra
}

// vzdumpVersionRefusal refuses, before Proxmox is asked, an option the backup's
// node is known to be too old for: a node refuses a parameter it does not know.
// A node of no known version is asked, and judges for itself.
func (h *BackupHandler) vzdumpVersionRefusal(c fiber.Ctx, clusterID uuid.UUID, req triggerBackupRequest) error {
	type floor struct{ option, version string }
	var floors []floor
	if req.NotificationMode == "none" {
		floors = append(floors, floor{"notification-mode none", proxmox.CapNodeBackupNotifyNone})
	}
	if req.NotificationMode != "" {
		floors = append(floors, floor{"notification-mode", proxmox.CapNodeBackupNotificationMode})
	}
	if req.PBSChangeDetectionMode != "" {
		floors = append(floors, floor{"pbs-change-detection-mode", proxmox.CapNodeBackupChangeDetection})
	}
	if req.Options.Fleecing != "" {
		floors = append(floors, floor{"fleecing", proxmox.CapNodeBackupFleecing})
	}
	if len(floors) == 0 {
		return nil
	}
	node, err := h.queries.GetNodeByClusterAndName(c.Context(), db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: req.Node})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to look up the node")
	}
	version := proxmox.NodeVersion(node.PveVersion)
	if _, _, _, known := proxmox.ParseVersion(version); !known {
		return nil
	}
	for _, f := range floors {
		if !proxmox.VersionAtLeast(version, f.version) {
			return fiber.NewError(fiber.StatusBadRequest,
				f.option+" requires Proxmox VE "+f.version+" or newer on "+req.Node)
		}
	}
	return nil
}

// TriggerBackup handles POST /api/v1/clusters/:cluster_id/backup
func (h *BackupHandler) TriggerBackup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	req := triggerBackupRequest{
		VMID:     p.String("vmid"),
		All:      optBoolPtr(p.OptBool("all")),
		Exclude:  p.String("exclude"),
		Pool:     p.String("pool"),
		Stop:     optBoolPtr(p.OptBool("stop")),
		Node:     p.String("node"),
		Storage:  p.String("storage"),
		Mode:     p.String("mode"),
		Compress: p.String("compress"),
		Remove:   optBoolPtr(p.OptBool("remove")),

		Protected:              optBoolPtr(p.OptBool("protected")),
		NotesTemplate:          p.String("notes-template"),
		NotificationMode:       p.String("notification-mode"),
		MailTo:                 p.String("mailto"),
		PBSChangeDetectionMode: p.String("pbs-change-detection-mode"),
		Options:                backupOptionsFromParams(p),
	}
	if err := req.selectionRefusal(); err != nil {
		return err
	}
	// A stop-only request backs nothing up, so nothing is pruned.
	if req.selectsGuests() {
		if err := requireBackupPrunePerm(c, clusterID, backupPruneNeeds(req.Remove, req.Options.PruneBackups, nil, true)); err != nil {
			return err
		}
		if err := h.requireBackupModePerms(c, clusterID, req); err != nil {
			return err
		}
	}
	if req.Stop != nil && *req.Stop {
		if err := requireBackupStopPerm(c, clusterID); err != nil {
			return err
		}
	}
	if o := req.Options; tunesBackup(o.BWLimit != nil, o.IONice != nil, o.Performance != "", nil) {
		if err := requireBackupTuningPerm(c, clusterID); err != nil {
			return err
		}
	}
	if err := h.vzdumpVersionRefusal(c, clusterID, req); err != nil {
		return err
	}

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}

	upid, err := client.TriggerBackup(c.Context(), req.Node, proxmox.BackupParams{
		VMID:     req.VMID,
		All:      req.All,
		Exclude:  req.Exclude,
		Pool:     req.Pool,
		Stop:     req.Stop,
		Storage:  req.Storage,
		Mode:     req.Mode,
		Compress: req.Compress,
		Remove:   req.Remove,

		Protected:              req.Protected,
		NotesTemplate:          req.NotesTemplate,
		NotificationMode:       req.NotificationMode,
		MailTo:                 req.MailTo,
		PBSChangeDetectionMode: req.PBSChangeDetectionMode,
		BackupOptions:          req.Options,
	})
	if err != nil {
		return mapProxmoxError(err)
	}

	// vzdump answers "OK", not a task id, when it starts nothing — for a single
	// guest, one that is not on the node (PVE/API2/VZDump.pm). Only a reply
	// carrying the "UPID:" prefix is a task, as RunBackupJob reads one; anything
	// else is audited as the request it was and never recorded as a task.
	if !strings.HasPrefix(upid, "UPID:") {
		stopped := req.Stop != nil && *req.Stop && upid == "OK"
		outcome := "unconfirmed"
		switch {
		case stopped:
			// vzdump stopped the node's running backups and had no guest of its own.
			outcome = "stop_requested"
		case upid == "OK":
			outcome = "nothing_to_back_up"
		}
		fields := req.auditExtra()
		fields["node"], fields["outcome"] = req.Node, outcome
		// Marshalling a map of strings and booleans cannot fail.
		details, _ := json.Marshal(fields)
		AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "backup", req.resourceID(), "backup_triggered", details)
		if stopped {
			return c.JSON(fiber.Map{"upid": "", "outcome": outcome})
		}
		if upid == "OK" {
			return fiber.NewError(fiber.StatusConflict,
				"No backup started: vzdump found no guest of "+req.target()+" on node "+req.Node+". The guest may have moved; reload and try again.")
		}
		return fiber.NewError(fiber.StatusBadGateway,
			"Proxmox answered the backup of "+req.target()+" on "+req.Node+" without a task id, so whether it started cannot be told. Check the node's task list before backing up again.")
	}

	description := "Backup " + req.target() + " on " + req.Node
	if req.Storage != "" {
		description += " → " + req.Storage
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         req.Node,
		ResourceType: "backup",
		ResourceID:   req.resourceID(),
		Action:       "backup_triggered",
		UPID:         upid,
		TaskType:     "vzdump",
		Description:  description,
		Extra:        req.auditExtra(),
	})

	return c.JSON(fiber.Map{"upid": upid})
}

// GetBackupDefaults handles GET /api/v1/clusters/:cluster_id/backup/defaults:
// the node's vzdump settings for a backup to the storage, read live, as
// Proxmox's Back up now window reads them.
func (h *BackupHandler) GetBackupDefaults(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	defaults, err := client.GetBackupDefaults(c.Context(), p.String("node"), p.String("storage"))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(defaults)
}

// AnalyzeSchedule handles GET /api/v1/clusters/:cluster_id/jobs/schedule-analyze:
// when a schedule fires next, from Proxmox, as its Schedule Simulator asks.
func (h *BackupHandler) AnalyzeSchedule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}
	runs, err := client.AnalyzeSchedule(c.Context(), p.String("schedule"),
		optInt64Ptr(p.OptInt("starttime")), optIntPtr(p.OptInt("iterations")))
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, runs)
}

// ListBackupJobs handles GET /api/v1/clusters/:cluster_id/backup-jobs
func (h *BackupHandler) ListBackupJobs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}

	// With a VMID, the jobs that cover that guest, by Proxmox's own rule.
	if vmid, ok := p.OptInt("vmid"); ok {
		m, err := h.jobs.Get(c.Context(), clusterID, client)
		if err != nil {
			return mapProxmoxError(err)
		}
		return RespondItems(c, m.JobsOf(int(vmid)))
	}

	jobs, err := client.ListBackupJobs(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}

	return RespondItems(c, jobs)
}

type backupJobRequest struct {
	Enabled  *int
	Schedule string
	Storage  string
	// Node and Comment are pointers because "" is a meaningful value for them
	// — "run on any node", "no comment" — and PVE only unsets a property that
	// is named in the delete list. A client that omits the field entirely
	// leaves the job's current value alone.
	Node             *string
	VMID             string
	All              *int
	Exclude          string
	Pool             string
	Mode             string
	Compress         string
	MailNotification string
	MailTo           string
	Comment          *string

	// The options of Proxmox VE's Notifications, Retention, Note Template and
	// Advanced tabs. The three numbers are pointers because 0 is a value of
	// its own (no bandwidth limit, half the cores, do not repeat): omitted, a
	// job's own value, or vzdump.conf's, stays.
	NotificationMode       string
	NotesTemplate          string
	PruneBackups           string
	Fleecing               string
	Performance            string
	BWLimit                *int
	Zstd                   *int
	RepeatMissed           *int
	PBSChangeDetectionMode string
	// The options no Proxmox editor offers, each nil when the caller sent none.
	vzdumpOptions
	Protected *bool
	Remove    *bool
	Stop      *bool
	// Delete is the options an update clears, from the allow-list its route
	// declares (proxmox.DeletableBackupJobKeys); the update handler reads it.
	Delete []string
}

// vzdumpOptions are the values of vzdumpOptionParams (registry_backup.go),
// which a job and a one-off backup share: each nil, or empty, when the caller
// sent none, so only what was given reaches Proxmox.
type vzdumpOptions struct {
	ExcludePath                      []string
	IONice, LockWait, StopWait, Pigz *int
	StdExcludes                      *bool
}

func vzdumpOptionsFromParams(p *apischema.Params) vzdumpOptions {
	o := vzdumpOptions{StdExcludes: optBoolPtr(p.OptBool("stdexcludes"))}
	if p.Has("exclude-path") {
		o.ExcludePath = p.Strings("exclude-path")
	}
	for key, dst := range map[string]**int{
		"ionice": &o.IONice, "lockwait": &o.LockWait, "stopwait": &o.StopWait, "pigz": &o.Pigz,
	} {
		*dst = optIntPtr(p.OptInt(key))
	}
	return o
}

// retentionString is a stored job's prune-backups as the property string
// backupPruneNeeds reads.
func retentionString(o proxmox.PropertyObject) string {
	parts := make([]string, 0, len(o))
	for k, v := range o {
		parts = append(parts, k+"="+v)
	}
	slices.Sort(parts)
	return strings.Join(parts, ",")
}

// storedJobPrunes is whether a job as Proxmox stores it can make vzdump delete
// backups: an unset remove is vzdump's 1, and an unset retention the storage's.
func storedJobPrunes(job *proxmox.BackupJob) bool {
	var remove *bool
	if job.Remove != nil {
		remove = new(bool(*job.Remove))
	}
	return backupPruneNeeds(remove, retentionString(job.PruneBackups), nil, true)
}

// BackupPrunePermission is what a request needs, on its cluster, when it can
// make vzdump delete backups (backupPruneNeeds): delete:backup, as whatever
// makes PBS delete backups does (HANDOFF.md §14 decision 1, the operator's,
// 2026-12-11), beside the route's own manage:backup.
const BackupPrunePermission = "delete:backup"

// backupPruneNeeds reports whether a request can make vzdump delete backups,
// the one place that decides it: remove set, which prunes the guest's older
// backups once its backup is done; a prune-backups keeping fewer than all of
// them (pruneKeepsAll); or, on a job, either named in cleared, which leaves
// vzdump's own remove=1 and the storage's retention. remove set to false
// prunes nothing, and neither does a retention keeping all, which vzdump reads
// as remove=0 (PVE/VZDump.pm). defaults is whether vzdump's defaults fill what
// the request leaves out, as for a backup run now or a job created: an omitted
// remove is then vzdump's 1. On a job update an omitted one stays as it was.
func backupPruneNeeds(remove *bool, retention string, cleared []string, defaults bool) bool {
	if remove == nil && defaults {
		remove = new(true)
	}
	if remove != nil && !*remove {
		return false
	}
	if retention != "" {
		return !pruneKeepsAll(retention)
	}
	return remove != nil || slices.Contains(cleared, "remove") || slices.Contains(cleared, "prune-backups")
}

// pruneKeepsAll is whether a prune-backups property string keeps every backup:
// no keep count above 0, as pve-storage's validate_prune_backups reads it
// (keep-all=1, or nothing but zeros). One it cannot read is not.
func pruneKeepsAll(retention string) bool {
	opts, ok := pvefield.ParsePropertyString(retention, "")
	if !ok {
		return false
	}
	for key, value := range opts {
		if n, err := strconv.Atoi(value); key != "keep-all" && (err != nil || n > 0) {
			return false
		}
	}
	return true
}

// requireBackupPrunePerm holds a request that can make vzdump delete backups
// to BackupPrunePermission on the cluster; any other passes.
func requireBackupPrunePerm(c fiber.Ctx, clusterID uuid.UUID, prunes bool) error {
	if !prunes {
		return nil
	}
	action, resource, _ := strings.Cut(BackupPrunePermission, ":")
	return requireGuestActionPerm(c, action, resource, clusterID, "Pruning older backups")
}

// backupJobRequestFromParams reads the create/update body.
//
// The pointer fields keep the distinction the declaration exists to
// preserve: `enabled`, `all`, `node`, `comment`, `bwlimit`, `zstd` and
// `repeat-missed` are optional, and OptInt/OptString report whether the caller
// named them at all — with or without a declared default, which is never
// reported as supplied (apischema.Property.Default). Collapsing any of them
// into a plain value would turn "leave this alone" into "set it to zero" —
// which for `enabled` means disabling a job on every partial save, for `node`
// and `comment` clearing them, and for `bwlimit` lifting the node's limit.
func backupJobRequestFromParams(p *apischema.Params) backupJobRequest {
	req := backupJobRequest{
		Schedule:               p.String("schedule"),
		Storage:                p.String("storage"),
		VMID:                   p.String("vmid"),
		Exclude:                p.String("exclude"),
		Pool:                   p.String("pool"),
		Mode:                   p.String("mode"),
		Compress:               p.String("compress"),
		MailNotification:       p.String("mailnotification"),
		MailTo:                 p.String("mailto"),
		NotificationMode:       p.String("notification-mode"),
		NotesTemplate:          p.String("notes-template"),
		PruneBackups:           p.String("prune-backups"),
		Fleecing:               p.String("fleecing"),
		Performance:            p.String("performance"),
		PBSChangeDetectionMode: p.String("pbs-change-detection-mode"),
		vzdumpOptions:          vzdumpOptionsFromParams(p),
		Protected:              optBoolPtr(p.OptBool("protected")),
		Remove:                 optBoolPtr(p.OptBool("remove")),
		Stop:                   optBoolPtr(p.OptBool("stop")),
	}
	for key, dst := range map[string]**int{
		"enabled": &req.Enabled, "all": &req.All, "bwlimit": &req.BWLimit,
		"zstd": &req.Zstd, "repeat-missed": &req.RepeatMissed,
	} {
		if v, supplied := p.OptInt(key); supplied {
			*dst = intPtr(int(v))
		}
	}
	if v, supplied := p.OptString("node"); supplied {
		req.Node = strPtr(v)
	}
	if v, supplied := p.OptString("comment"); supplied {
		req.Comment = strPtr(v)
	}
	return req
}

// intPtr and strPtr build the optional-field pointers above. They are
// package-level rather than inline because backupJobRequest's own tests
// construct the same shapes.
func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// backupSelectionKeys are the vzdump properties that decide which guests a job
// backs up. A job carries one selection, so switching between them has to clear
// the ones the job no longer uses.
var backupSelectionKeys = []string{"all", "vmid", "exclude", "pool"}

// selectionKeys reports which selection properties this request sets. "exclude"
// is the one combination PVE allows: an exclusion list names guests to skip
// from an all-guests job, so it travels with all=1. A nil result means the
// request names no selection at all — an update then leaves the job's current
// selection untouched.
//
// The precedence matches how vzdump itself resolves a config that carries more
// than one (all, then pool, then the vmid list), so what Nexara displays for a
// hand-edited job is what PVE will actually back up.
func (r backupJobRequest) selectionKeys() map[string]bool {
	switch {
	case r.Exclude != "":
		return map[string]bool{"all": true, "exclude": true}
	case r.All != nil && *r.All != 0:
		return map[string]bool{"all": true}
	case r.Pool != "":
		return map[string]bool{"pool": true}
	case r.VMID != "":
		return map[string]bool{"vmid": true}
	}
	return nil
}

// jobVMIDs is the VMID list a job's backup reaches once this request is applied
// over stored (nil on a create), or "" when it reaches a pool or every guest.
func (r backupJobRequest) jobVMIDs(stored *proxmox.BackupJob) string {
	if keys := r.selectionKeys(); keys != nil {
		if keys["vmid"] {
			return r.VMID
		}
		return ""
	}
	if stored == nil || stored.All != 0 || stored.Pool != "" || stored.Exclude != "" {
		return ""
	}
	return stored.VMID
}

// clearedProperties lists the job properties to unset (PVE's "delete"
// parameter) so the job ends up matching this request rather than a mix of it
// and whatever the job carried before.
func (r backupJobRequest) clearedProperties() []string {
	var cleared []string
	if active := r.selectionKeys(); active != nil {
		for _, k := range backupSelectionKeys {
			if !active[k] {
				cleared = append(cleared, k)
			}
		}
	}
	if r.Node != nil && *r.Node == "" {
		cleared = append(cleared, "node")
	}
	if r.Comment != nil && *r.Comment == "" {
		cleared = append(cleared, "comment")
	}
	return append(cleared, r.Delete...)
}

func (r backupJobRequest) toParams() proxmox.BackupJobParams {
	params := proxmox.BackupJobParams{
		Enabled:                r.Enabled,
		Schedule:               r.Schedule,
		Storage:                r.Storage,
		Mode:                   r.Mode,
		Compress:               r.Compress,
		MailNotification:       r.MailNotification,
		MailTo:                 r.MailTo,
		NotificationMode:       r.NotificationMode,
		NotesTemplate:          r.NotesTemplate,
		PruneBackups:           r.PruneBackups,
		Fleecing:               r.Fleecing,
		Performance:            r.Performance,
		BWLimit:                r.BWLimit,
		Zstd:                   r.Zstd,
		RepeatMissed:           r.RepeatMissed,
		PBSChangeDetectionMode: r.PBSChangeDetectionMode,
		ExcludePath:            r.ExcludePath,
		IONice:                 r.IONice,
		LockWait:               r.LockWait,
		StopWait:               r.StopWait,
		Pigz:                   r.Pigz,
		StdExcludes:            r.StdExcludes,
		Protected:              r.Protected,
		Remove:                 r.Remove,
		Stop:                   r.Stop,
	}
	if r.Node != nil {
		params.Node = *r.Node
	}
	if r.Comment != nil {
		params.Comment = *r.Comment
	}
	// Send only the selection the request actually asked for. Copying every
	// field through would let a request naming two selections set and delete
	// the same property in one call.
	active := r.selectionKeys()
	if active["all"] {
		all := 1
		params.All = &all
	}
	if active["exclude"] {
		params.Exclude = r.Exclude
	}
	if active["pool"] {
		params.Pool = r.Pool
	}
	if active["vmid"] {
		params.VMID = r.VMID
	}
	return params
}

// selectionSummary renders the guest selection for the audit row, or "" when
// the request names none — an update then leaves the job's selection alone, and
// claiming otherwise would put a change in the audit trail that never happened.
func (r backupJobRequest) selectionSummary() string {
	active := r.selectionKeys()
	switch {
	case active == nil:
		return ""
	case active["exclude"]:
		return "all guests except " + r.Exclude
	case active["pool"]:
		return "pool " + r.Pool
	case active["vmid"]:
		return "vmids " + r.VMID
	default:
		return "all guests"
	}
}

// auditDetails summarises a backup job for the audit row. PVE assigns the job
// ID on create, so without this the audit trail records only that "a job" was
// created. Fields the request left unspecified are omitted rather than
// defaulted, so a partial update is not recorded as having set them.
//
// The job is named in details as its run rows name it (job_id): the row's
// resource id is the same kind of string as a guest's VMID and a node's name,
// which are filed under resource type backup too. A create that could not tell
// which job it made (backupJobIDUnknown) names none.
func (r backupJobRequest) auditDetails(jobID string, before map[string]json.RawMessage) json.RawMessage {
	fields := map[string]any{}
	if jobID != backupJobIDUnknown {
		fields["job_id"] = jobID
	}
	if r.Schedule != "" {
		fields["schedule"] = r.Schedule
	}
	if r.Storage != "" {
		fields["storage"] = r.Storage
	}
	if r.Node != nil && *r.Node != "" {
		fields["node"] = *r.Node
	}
	if r.Mode != "" {
		fields["mode"] = r.Mode
	}
	if r.Enabled != nil {
		fields["enabled"] = *r.Enabled != 0
	}
	if selection := r.selectionSummary(); selection != "" {
		fields["selection"] = selection
	}
	sent := auditSentOf(r.toParams())
	sent.cleared = append(sent.cleared, r.clearedProperties()...)
	details, _ := json.Marshal(auditFields(fields, sent, before, pvefield.Backup))
	return details
}

// CreateBackupJob handles POST /api/v1/clusters/:cluster_id/backup-jobs
func (h *BackupHandler) CreateBackupJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	req := backupJobRequestFromParams(p)
	if err := requireBackupPrunePerm(c, clusterID, backupPruneNeeds(req.Remove, req.PruneBackups, nil, true)); err != nil {
		return err
	}
	if req.Stop != nil && *req.Stop {
		if err := requireBackupStopPerm(c, clusterID); err != nil {
			return err
		}
	}
	if tunesBackup(req.BWLimit != nil, req.IONice != nil, req.Performance != "", nil) {
		if err := requireBackupTuningPerm(c, clusterID); err != nil {
			return err
		}
	}
	if err := h.requireModePerms(c, clusterID, req.Mode, req.jobVMIDs(nil)); err != nil {
		return err
	}

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}

	// POST /cluster/backup answers null, not the id it gave the job, so the job
	// is named here, as Proxmox's own GUI names every job it creates
	// (pve-manager BackupAdvancedOptions.js onGetValues), and the row names it.
	jobID := p.String("job_id")
	if jobID == "" {
		jobID = newBackupJobID()
	}
	params := req.toParams()
	params.ID = jobID
	if err := client.CreateBackupJob(c.Context(), params); err != nil {
		return mapProxmoxError(err)
	}

	h.jobs.Forget(clusterID)
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{Valid: true, Bytes: clusterID}, "backup", jobID, "backup_job_created", req.auditDetails(jobID, nil))

	return c.JSON(fiber.Map{"status": "created", "id": jobID})
}

// newBackupJobID is the id Proxmox's GUI gives a job it creates: "backup-"
// and the first 13 characters of a fresh UUID.
func newBackupJobID() string {
	return "backup-" + uuid.NewString()[:13]
}

// backupJobIDUnknown is the resource id a backup_job_created row carried when
// the id Proxmox gave the job could not be found, before creates named their
// jobs themselves. Those rows still carry it, so "no id" stays one marker.
const backupJobIDUnknown = "backup-job"

// UpdateBackupJob handles PUT /api/v1/clusters/:cluster_id/backup-jobs/:job_id
func (h *BackupHandler) UpdateBackupJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	jobID := p.String("job_id")
	req := backupJobRequestFromParams(p)
	req.Delete = p.Strings("delete") // declared on the update alone

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}
	// The job is judged as it will be after the update: the stored config, the
	// body over it, the cleared options gone. So re-pointing a pruning job's
	// storage, or widening its selection, needs delete:backup too.
	stored, err := client.GetBackupJob(c.Context(), jobID)
	if err != nil {
		return mapProxmoxError(err)
	}
	var remove *bool
	if stored.Remove != nil {
		remove = new(bool(*stored.Remove))
	}
	retention := retentionString(stored.PruneBackups)
	if slices.Contains(req.Delete, "remove") {
		remove = nil
	}
	if slices.Contains(req.Delete, "prune-backups") {
		retention = ""
	}
	if req.Remove != nil {
		remove = req.Remove
	}
	if req.PruneBackups != "" {
		retention = req.PruneBackups
	}
	// The body is judged on its own too: two requests racing each read the
	// same stored job, and each alone can pass the merged check.
	if err := requireBackupPrunePerm(c, clusterID, backupPruneNeeds(req.Remove, req.PruneBackups, req.Delete, false)); err != nil {
		return err
	}
	if err := requireBackupPrunePerm(c, clusterID, backupPruneNeeds(remove, retention, nil, true)); err != nil {
		return err
	}
	mode := stored.Mode
	if req.Mode != "" {
		mode = req.Mode
	}
	if err := h.requireModePerms(c, clusterID, mode, req.jobVMIDs(stored)); err != nil {
		return err
	}
	if (req.Stop != nil && *req.Stop) || (req.Stop == nil && stored.Stop != nil && bool(*stored.Stop) && !slices.Contains(req.Delete, "stop")) {
		if err := requireBackupStopPerm(c, clusterID); err != nil {
			return err
		}
	}
	if tunesBackup(req.BWLimit != nil, req.IONice != nil, req.Performance != "", req.Delete) {
		if err := requireBackupTuningPerm(c, clusterID); err != nil {
			return err
		}
	}

	params := req.toParams()
	params.Delete = req.clearedProperties()
	before := readBefore(c.Context(), client)(proxmox.ObjectBackupJob(jobID))
	if err := client.UpdateBackupJob(c.Context(), jobID, params); err != nil {
		return mapProxmoxError(err)
	}

	h.jobs.Forget(clusterID)
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{Valid: true, Bytes: clusterID}, "backup", jobID, "backup_job_updated", req.auditDetails(jobID, before))

	return c.JSON(fiber.Map{"status": "updated"})
}

// DeleteBackupJob handles DELETE /api/v1/clusters/:cluster_id/backup-jobs/:job_id
func (h *BackupHandler) DeleteBackupJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	jobID := p.String("job_id")

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}

	// Read before the delete, so the row says what the job was: its id alone
	// (backup-<hex>) names nothing a reader recognises.
	job, readErr := client.GetBackupJob(c.Context(), jobID)
	if err := client.DeleteBackupJob(c.Context(), jobID); err != nil {
		return mapProxmoxError(err)
	}
	h.jobs.Forget(clusterID)

	if readErr != nil || job.ID == "" {
		job = nil
	}
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{Valid: true, Bytes: clusterID}, "backup", jobID, "backup_job_deleted",
		backupJobDeleteDetails(jobID, job))

	return c.JSON(fiber.Map{"status": "deleted"})
}

// backupJobDeleteDetails is a backup job delete's row: the job's id and what it
// was, as a create's row records it (schedule, storage, node, mode, enabled,
// the guests it backed up), or prior_state_unknown when it could not be read
// first. Never its comment, which is free text a Viewer may not read.
func backupJobDeleteDetails(jobID string, job *proxmox.BackupJob) json.RawMessage {
	fields := map[string]any{"job_id": jobID}
	if job == nil {
		fields["prior_state_unknown"] = true
	} else {
		all := job.All
		was := backupJobRequest{Schedule: job.Schedule, Storage: job.Storage, Mode: job.Mode,
			VMID: job.VMID, All: &all, Exclude: job.Exclude, Pool: job.Pool}
		for key, value := range map[string]string{"schedule": was.Schedule, "storage": was.Storage,
			"node": job.Node, "mode": was.Mode, "selection": was.selectionSummary()} {
			if value != "" {
				fields[key] = value
			}
		}
		// vzdump runs a job that never set enabled.
		fields["enabled"] = job.Enabled == nil || *job.Enabled != 0
	}
	details, _ := json.Marshal(fields)
	return details
}

// backupJobRunResponse is what a backup job run answers when it confirmed at
// least one task, or when no node failed. Every list is present, empty or not:
// a caller reading "skipped" off an all-guests run must get [] rather than
// null.
type backupJobRunResponse struct {
	Tasks []backupJobRunTask `json:"tasks"`
	// Skipped names the nodes where vzdump found none of the job's guests and
	// started no backup (it answered "OK").
	Skipped []string `json:"skipped"`
	// Errors are the nodes where no backup started, for certain: not online,
	// a name Nexara would not send, or a refusal from Proxmox.
	Errors []backupJobRunError `json:"errors"`
	// Unconfirmed are the nodes the request reached, or may have reached,
	// whose answer did not say whether a backup started — one may be running.
	Unconfirmed []backupJobRunError `json:"unconfirmed"`
	// StopsRunningBackups is the job's stop flag: vzdump then stops any
	// backup already running on each node that answered with a task or with
	// nothing to back up, and possibly on one it refused afterwards — so a
	// skipped node is not one where nothing happened.
	StopsRunningBackups bool `json:"stops_running_backups"`
}

type backupJobRunTask struct {
	Node string `json:"node"`
	UPID string `json:"upid"`
}

type backupJobRunError struct {
	Node    string `json:"node"`
	Message string `json:"message"`
}

// RunBackupJob handles POST /api/v1/clusters/:cluster_id/backup-jobs/:job_id/run
//
// The run is one vzdump request per node (proxmox.RunBackupJob), so it can
// half-succeed, and the answer is shaped around the question a caller has to
// act on — is a backup running?
//
//   - 200 whenever a task was confirmed, with every other node's outcome
//     listed beside it. A running task is not undone by a sibling node's
//     failure, and an error status would tell a script that nothing is
//     running while backups are.
//   - 200 as well when every node answered that it holds none of the job's
//     guests. That is Proxmox's answer, not an error, and the SPA says so.
//   - 502 when no task was confirmed and some node failed or went
//     unconfirmed. The message says which of the two: "started no backup"
//     only when every failure is certain, and "check the task list before
//     running it again" when a backup may be running unconfirmed.
//   - 409 when the job is pinned to a node that is not online. Nothing is
//     sent anywhere, as the Proxmox GUI refuses the whole run in that case.
//
// Two kinds of audit row. Each task that started goes through TrackTask with
// its own node — the audit row, the task_history row the collector reconciles
// and the task event — exactly as a single dispatched task does. And every run
// that sent vzdump anything gets one summary row, backup_job_run_requested,
// recording each node's outcome, 502 included: a node answering "OK" may still
// have had a running backup stopped (stops_running_backups), an unconfirmed
// node may be backing up, and a refused one is part of what was asked of
// Proxmox. A run that sent nothing — the 409, or one where every node was
// offline, had a name Nexara would not send, or could not be connected to —
// writes neither, because there is no action against Proxmox to record.
func (h *BackupHandler) RunBackupJob(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	jobID := p.String("job_id")

	client, err := h.createPVEClient(c, clusterID)
	if err != nil {
		return err
	}

	// A stored job that prunes (remove defaults to on) is held to what saving
	// one needs, and one that stops running backups to manage:node.
	stored, err := client.GetBackupJob(c.Context(), jobID)
	if err != nil {
		return mapProxmoxError(err)
	}
	if err := requireBackupPrunePerm(c, clusterID, storedJobPrunes(stored)); err != nil {
		return err
	}
	if stored.Stop != nil && bool(*stored.Stop) {
		if err := requireBackupStopPerm(c, clusterID); err != nil {
			return err
		}
	}
	if tunesBackup(stored.BWLimit != nil, stored.IONice != nil, len(stored.Performance) > 0, nil) {
		if err := requireBackupTuningPerm(c, clusterID); err != nil {
			return err
		}
	}
	if err := h.requireModePerms(c, clusterID, stored.Mode, backupJobRequest{}.jobVMIDs(stored)); err != nil {
		return err
	}

	run, err := client.RunBackupJob(c.Context(), jobID)
	if err != nil {
		var offline *proxmox.NodeNotOnlineError
		if errors.As(err, &offline) {
			where := "which is not online (Proxmox reports it as " + offline.Status + ")"
			if offline.Status == "" {
				where = "which Proxmox does not list"
			}
			return fiber.NewError(fiber.StatusConflict,
				"Backup job "+jobID+" runs only on node "+offline.Node+", "+where+". No backup was started.")
		}
		return mapProxmoxError(err)
	}

	resp := backupJobRunResponse{
		Tasks:               make([]backupJobRunTask, 0, len(run.Tasks)),
		Skipped:             append(make([]string, 0, len(run.Skipped)), run.Skipped...),
		Errors:              backupJobRunErrors(run.Failed),
		Unconfirmed:         backupJobRunErrors(run.Unconfirmed),
		StopsRunningBackups: run.StopsRunningBackups,
	}
	for _, task := range run.Tasks {
		TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
			ClusterID:    clusterID,
			Node:         task.Node,
			ResourceType: "backup",
			ResourceID:   jobID,
			Action:       "backup_job_run",
			UPID:         task.UPID,
			TaskType:     "vzdump",
			Description:  "Run backup job " + jobID + " on " + task.Node,
			Extra:        map[string]any{"job_id": jobID},
		})
		resp.Tasks = append(resp.Tasks, backupJobRunTask{Node: task.Node, UPID: task.UPID})
	}
	if run.Sent > 0 {
		AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "backup", jobID,
			"backup_job_run_requested", backupJobRunAuditDetails(jobID, resp))
	}

	if len(resp.Tasks) == 0 && (len(resp.Errors) > 0 || len(resp.Unconfirmed) > 0) {
		return fiber.NewError(fiber.StatusBadGateway, backupJobRunNoTaskMessage(jobID, resp))
	}
	return c.JSON(resp)
}

// backupJobRunErrors renders failed or unconfirmed nodes for the answer,
// never as nil.
func backupJobRunErrors(failures []proxmox.BackupJobRunFailure) []backupJobRunError {
	out := make([]backupJobRunError, 0, len(failures))
	for _, f := range failures {
		out = append(out, backupJobRunError{Node: f.Node, Message: backupJobRunFailureMessage(f.Err)})
	}
	return out
}

// backupJobRunUnreadable is the sentence for a failure of a kind
// backupJobRunFailureMessage does not recognise.
const backupJobRunUnreadable = "the answer from Proxmox could not be read"

// backupJobRunFailureMessage is the sentence one node gets in the answer and in
// the summary audit row, which already name the node. A node that was never
// asked says why not. A failure of a kind this recognises — a refused node
// name, a failed connection, a 403 or 404, an answer Proxmox gave (APIError),
// an answer that did not parse — reads as it would from any single Proxmox
// call, through mapProxmoxError, which turns a failed connection into a fixed
// sentence. Anything else gets a fixed sentence of its own, never its text:
// what is left is the transport's own errors, and those name both ends of the
// socket — a body cut off mid-read comes back as "read response body: read tcp
// 127.0.0.1:56428->192.0.2.10:8006: read: connection reset by peer", which the
// 502 and the Viewer-readable audit row must not carry.
//
// What Proxmox itself answered is kept as mapProxmoxError renders it for every
// handler: PVE's own words — or, where a reverse proxy stands in front of
// pveproxy, that proxy's error page, which can name the proxy's host. That is
// upstream text, not this process's socket, and it is recorded as it came.
func backupJobRunFailureMessage(err error) string {
	var offline *proxmox.NodeNotOnlineError
	if errors.As(err, &offline) {
		if offline.Status == "" {
			return "Proxmox does not list this node"
		}
		return "node is not online (Proxmox reports it as " + offline.Status + ")"
	}
	var apiErr *proxmox.APIError
	recognised := errors.As(err, &apiErr) || errors.Is(err, proxmox.ErrInvalidInput) ||
		errors.Is(err, proxmox.ErrConnectionFailed) || errors.Is(err, proxmox.ErrForbidden) ||
		errors.Is(err, proxmox.ErrNotFound) || errors.Is(err, proxmox.ErrInvalidResponse)
	if !recognised {
		return backupJobRunUnreadable
	}
	var fe *fiber.Error
	if errors.As(mapProxmoxError(err), &fe) && strings.TrimSpace(fe.Message) != "" {
		return fe.Message
	}
	// A status with an empty body maps to an empty sentence — the 59x statuses
	// pveproxy relays for a node it could not reach carry their reason in the
	// status line, which the client does not keep — so say what is known.
	if apiErr != nil {
		return "Proxmox answered with status " + strconv.Itoa(apiErr.StatusCode) + " and no message"
	}
	return backupJobRunUnreadable
}

// backupJobRunAuditDetails is the summary row's details. view:audit is held by
// every Viewer, so every string Proxmox supplied goes through auditSafe — node
// names included, since an offline node's was never checked, and messages,
// since a PVE rejection can end in a newline — and the messages are the
// answer's, which keep this process's socket addresses out
// (backupJobRunFailureMessage).
func backupJobRunAuditDetails(jobID string, resp backupJobRunResponse) json.RawMessage {
	auditErrors := func(in []backupJobRunError) []map[string]string {
		out := make([]map[string]string, 0, len(in))
		for _, e := range in {
			out = append(out, map[string]string{"node": auditSafe(e.Node), "message": auditSafe(e.Message)})
		}
		return out
	}
	tasks := make([]map[string]string, 0, len(resp.Tasks))
	for _, t := range resp.Tasks {
		tasks = append(tasks, map[string]string{"node": auditSafe(t.Node), "upid": auditSafe(t.UPID)})
	}
	skipped := make([]string, 0, len(resp.Skipped))
	for _, n := range resp.Skipped {
		skipped = append(skipped, auditSafe(n))
	}
	details, _ := json.Marshal(map[string]any{
		"job_id":                jobID,
		"tasks":                 tasks,
		"skipped":               skipped,
		"errors":                auditErrors(resp.Errors),
		"unconfirmed":           auditErrors(resp.Unconfirmed),
		"stops_running_backups": resp.StopsRunningBackups,
	})
	return details
}

// backupJobRunNoTaskMessage is the 502's message: no task was confirmed. It
// says "started no backup" only when that is certain — every node that failed
// failed for a reason that means nothing started — and otherwise asks for the
// task list to be checked first, because a backup may be running unconfirmed
// and a second run would start another on top of it.
func backupJobRunNoTaskMessage(jobID string, resp backupJobRunResponse) string {
	nodeMessages := func(in []backupJobRunError) string {
		parts := make([]string, 0, len(in))
		for _, e := range in {
			parts = append(parts, e.Node+": "+e.Message)
		}
		return strings.Join(parts, "; ")
	}
	var b strings.Builder
	if len(resp.Unconfirmed) > 0 {
		b.WriteString("Backup job " + jobID + " did not confirm that any backup started — check the task " +
			"list before running it again. Unconfirmed on " + nodeMessages(resp.Unconfirmed) + ".")
	} else {
		b.WriteString("Backup job " + jobID + " started no backup.")
	}
	if len(resp.Errors) > 0 {
		b.WriteString(" Could not start on " + nodeMessages(resp.Errors) + ".")
	}
	if resp.StopsRunningBackups && len(resp.Skipped) > 0 {
		b.WriteString(" The job has stop set, so vzdump stopped any backup already running on " +
			strings.Join(resp.Skipped, ", ") + ", where none of its guests is.")
	}
	if resp.StopsRunningBackups && len(resp.Errors) > 0 {
		b.WriteString(" With stop set, vzdump may also have stopped a backup already running on a node " +
			"it refused afterwards.")
	}
	return b.String()
}

// --- Restore endpoint ---

type restoreBackupRequest struct {
	PBSServerID       string
	NS                string
	BackupType        string
	BackupID          string
	BackupTime        int64
	Datastore         string
	TargetNode        string
	VMID              int
	Storage           string
	Force             bool
	Unique            bool
	StartAfterRestore bool
}

// requirePBSServerVisible is requirePBSPerm for "view", with the refusal a
// caller who may not see the server gets worded as a missing server: a server
// the caller cannot view is no different, to them, from one that does not exist.
func (h *BackupHandler) requirePBSServerVisible(c fiber.Ctx, pbsID uuid.UUID) error {
	_, err := h.requirePBSPerm(c, pbsID, "view")
	var fe *fiber.Error
	if errors.As(err, &fe) && fe.Code == fiber.StatusForbidden {
		return fiber.NewError(fiber.StatusNotFound, "PBS server not found")
	}
	return err
}

// RestoreBackup handles POST /api/v1/clusters/:cluster_id/restore
//
// Its permission is Deferred (restoreDeferredReason): manage:backup on the
// cluster in the path (and, from the body alone, delete on the guest's kind
// for force, execute for start_after_restore), then view:backup on the PBS
// server the body names, then the target node. In that order, so a caller refused at one step learns nothing
// about the next: not that a server exists, nor which nodes a cluster holds.
func (h *BackupHandler) RestoreBackup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if err := requireClusterPerm(c, "manage", "backup", clusterID); err != nil {
		return err
	}
	// Proxmox starts the guest itself when asked to, so the start is held to
	// what the power route asks of the same guest: execute on its kind here.
	if p.Bool("start_after_restore") {
		if err := requireGuestPowerPerm(c, guestResource(p.String("backup_type") == "ct"), clusterID,
			"Starting the guest after the restore"); err != nil {
			return err
		}
	}
	// force overwrites whatever guest holds the VMID, which is deleting it: the
	// guest's own DELETE route asks delete on its kind. Decided from the request,
	// not the vms row, which may not know the guest yet and would tell a caller
	// whether one exists here. The archive's kind is the only one at stake:
	// qemu-server and pve-container overwrite only a same-kind config on the node
	// and refuse a VMID the other kind holds (check_vmid_unused).
	if p.Bool("force") {
		if err := requireGuestActionPerm(c, "delete", guestResource(p.String("backup_type") == "ct"), clusterID,
			"Restoring over an existing guest"); err != nil {
			return err
		}
	}
	if err := requireRestoreOptionPerms(c, p, clusterID, p.String("backup_type") == "ct"); err != nil {
		return err
	}
	// The uuid format on the declaration has already refused anything unparseable.
	pbsID, err := parseParamUUID(p.String("pbs_server_id"))
	if err != nil {
		return err
	}
	if err := h.requirePBSServerVisible(c, pbsID); err != nil {
		return err
	}
	if err := requireNodeInCluster(c, lookupOf(h.queries), clusterID, p.String("target_node")); err != nil {
		return err
	}

	// pct restore with no storage falls back to "local" and rewrites the
	// container's rootfs there (pve-container API2/LXC.pm); only a VM restore may
	// leave the storage to the archive. Refused before anything is read or stopped.
	if p.String("backup_type") == "ct" && p.String("storage") == "" {
		return fiber.NewError(fiber.StatusBadRequest,
			"A container restore needs a storage for its disks: Proxmox would otherwise put them on 'local'.")
	}
	// A PBS snapshot of a VM is a pbs-vm archive, of a container a pbs-ct one.
	if err := restoreOptionRefusal(p, p.String("backup_type") == "ct", "pbs-"+p.String("backup_type")); err != nil {
		return err
	}

	req := restoreBackupRequest{
		PBSServerID:       p.String("pbs_server_id"),
		NS:                p.String("ns"),
		BackupType:        p.String("backup_type"),
		BackupID:          p.String("backup_id"),
		BackupTime:        p.Int("backup_time"),
		Datastore:         p.String("datastore"),
		TargetNode:        p.String("target_node"),
		VMID:              int(p.Int("vmid")),
		Storage:           p.String("storage"),
		Force:             p.Bool("force"),
		Unique:            p.Bool("unique"),
		StartAfterRestore: p.Bool("start_after_restore"),
	}

	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}

	// Verify the target cluster exists. The actual *Client is fetched
	// from the cache below via CreateProxmoxClient.
	if _, err := h.queries.GetCluster(c.Context(), clusterID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "Cluster not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get cluster")
	}

	pveClient, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID, 60*time.Second)
	if err != nil {
		return err
	}

	// When overwriting an existing guest, Proxmox requires the restore to run on
	// the node it lives on: find it now, before anything below is decided on the
	// node or changed on the cluster.
	var overwrite restoreOverwrite
	if req.Force {
		overwrite, err = h.restoreOverwriteOf(c, clusterID, req.VMID, req.BackupType == "ct")
		if err != nil {
			return err
		}
		if overwrite.exists {
			req.TargetNode = overwrite.node
		}
	}

	// The PVE storage entry the archive is read through. Chosen before the guest
	// is stopped, so that a request no storage can serve changes nothing.
	pveStorageName, matchedBy, err := h.snapshotStorage(c, pveClient, server, req.Datastore, req.NS, req.TargetNode,
		"Proxmox did not list its storages in time. Nothing was changed; try the restore again.")
	if err != nil {
		return err
	}
	if matchedBy == matchedByOnlyCandidate {
		slog.Warn("restore: nothing but elimination ties the storage to the PBS server; used it as the only candidate",
			"cluster_id", clusterID, "pbs_server_id", req.PBSServerID, "storage", pveStorageName, "datastore", req.Datastore)
	}
	archive := snapshotVolume(pveStorageName, req.BackupType, req.BackupID, req.BackupTime)
	allowMismatch, err := h.identityOverride(c, p, clusterID, req.TargetNode)
	if err != nil {
		return err
	}
	if err := h.identityRefusal(c, p, pveClient, clusterID, overwrite, archive); err != nil {
		return err
	}
	if req.BackupType == "vm" {
		if err := refuseHeldVMID(c, h.queries, clusterID, req.VMID); err != nil {
			return err
		}
	}

	if err := h.stopForRestore(c, pveClient, clusterID, overwrite); err != nil {
		return err
	}

	params := withRestoreOptions(p, proxmox.RestoreParams{
		VMID:    req.VMID,
		Archive: archive,
		Storage: req.Storage,
		Force:   req.Force,
		Unique:  req.Unique,
		// Proxmox starts the guest itself at the end of the restore task
		// (qemu-server and pve-container create_vm, "start"), so the start is
		// part of the task recorded below and needs no watcher of Nexara's.
		Start:                 req.StartAfterRestore,
		AllowIdentityMismatch: allowMismatch,
	})

	var upid string
	switch req.BackupType {
	case "vm":
		upid, err = pveClient.RestoreVM(c.Context(), req.TargetNode, params)
	case "ct":
		upid, err = pveClient.RestoreCT(c.Context(), req.TargetNode, params)
	default:
		return fiber.NewError(fiber.StatusBadRequest, "backup_type must be 'vm' or 'ct'")
	}

	if err != nil {
		return mapProxmoxError(err)
	}

	// storage is where the restored disks went and from_storage the PVE storage
	// the archive was read from, so each storage's History can show the restore.
	extra := map[string]any{
		"pbs_server_id":           req.PBSServerID,
		"backup_type":             req.BackupType,
		"backup_id":               req.BackupID,
		"datastore":               req.Datastore,
		"target_node":             req.TargetNode,
		"vmid":                    req.VMID,
		"storage":                 req.Storage,
		"from_storage":            pveStorageName,
		"matched_by":              matchedBy,
		"force":                   req.Force,
		"unique":                  req.Unique,
		"start_after_restore":     req.StartAfterRestore,
		"allow_identity_mismatch": allowMismatch,
		"archive":                 archive,
	}
	if req.NS != "" {
		extra["ns"] = req.NS
	}
	maps.Copy(extra, restoreOptionDetails(params))
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         req.TargetNode,
		ResourceType: "backup",
		ResourceID:   strconv.Itoa(req.VMID) + "/" + req.BackupType,
		Action:       "backup_restored",
		UPID:         upid,
		Description:  "Restore " + req.BackupType + "/" + req.BackupID + " → VMID " + strconv.Itoa(req.VMID) + " on " + req.TargetNode,
		Extra:        extra,
	})

	return c.JSON(fiber.Map{
		"upid":   upid,
		"status": "restoring",
	})
}

// identityOverride is allow_identity_mismatch as Proxmox may be sent it: only
// on an overwrite (force) whose caller set it, and only for a node at
// CapNodeGuestIdentity or later. An older node has no identity check to
// override and refuses the key.
func (h *BackupHandler) identityOverride(c fiber.Ctx, p *apischema.Params, clusterID uuid.UUID, node string) (bool, error) {
	if !p.Bool("force") || !p.Bool("allow_identity_mismatch") {
		return false, nil
	}
	return h.nodeKeepsIdentity(c, clusterID, node)
}

// nodeKeepsIdentity is whether the node's pve-manager checks a restore's guest
// identity (CapNodeGuestIdentity). A node Nexara has no row of is not one.
func (h *BackupHandler) nodeKeepsIdentity(c fiber.Ctx, clusterID uuid.UUID, node string) (bool, error) {
	n, err := h.queries.GetNodeByClusterAndName(c.Context(), db.GetNodeByClusterAndNameParams{ClusterID: clusterID, Name: node})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fiber.NewError(fiber.StatusInternalServerError, "Failed to look up the target node")
	}
	return proxmox.NodeVersionAtLeast(n.PveVersion, proxmox.CapNodeGuestIdentity), nil
}

// identityRefusal refuses, before the guest is stopped, a force restore that
// would stop a running guest only for Proxmox to refuse the restore in its task
// (GuestIdentity.pm prepare_restore): the guest's uid and the backup's are both
// valid and differ, and the caller did not allow it. A read that fails decides
// nothing, and the restore goes on as before. A guest already stopped is not
// looked at, which keeps out the retry over one an unfinished restore of this
// backup left with its uid pending, which Proxmox allows.
func (h *BackupHandler) identityRefusal(c fiber.Ctx, p *apischema.Params, client *proxmox.Client, clusterID uuid.UUID, o restoreOverwrite, volume string) error {
	if !o.stopFirst || p.Bool("allow_identity_mismatch") {
		return nil
	}
	if checks, err := h.nodeKeepsIdentity(c, clusterID, o.node); err != nil || !checks {
		return nil
	}
	readConfig := client.GetVMConfig
	if o.vm.Type == "lxc" {
		readConfig = client.GetCTConfig
	}
	conf, err := readConfig(c.Context(), o.node, int(o.vm.Vmid))
	if err != nil {
		return nil
	}
	meta, _ := conf["meta"].(string)
	guestUID := proxmox.GuestUID(meta)
	if guestUID == "" {
		return nil
	}
	backup, err := client.ExtractBackupConfig(c.Context(), o.node, volume)
	if err != nil {
		return nil
	}
	backupUID := proxmox.BackupGuestUID(backup)
	if backupUID == "" || backupUID == guestUID {
		return nil
	}
	return fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
		"The backup is of another guest: its uid %s is not %s's, %s. Nothing was changed; allow_identity_mismatch overwrites it anyway.",
		backupUID, o.vm.Name, guestUID))
}

// restoreOverwrite is the guest a force restore would overwrite, as its vms
// row has it. exists is false when no guest holds the VMID.
type restoreOverwrite struct {
	exists bool
	vm     db.Vm
	// node is where the guest lives, which is where the restore must run.
	node string
	// stopFirst is set only once the caller was checked for execute on the
	// guest: a row that says stopped sends no stop (Proxmox itself refuses a
	// restore over a guest that is running after all).
	stopFirst bool
}

// restoreOverwriteOf finds the guest a force restore of this kind would
// overwrite. A guest of the other kind is refused before anything else:
// qemu-server and pve-container refuse a VMID the other kind holds
// (check_vmid_unused), so stopping it first would stop it for nothing. Over a
// guest that is not stopped the restore stops it, as the power route would, so
// it needs what that route needs on the guest's kind.
func (h *BackupHandler) restoreOverwriteOf(c fiber.Ctx, clusterID uuid.UUID, vmid int, container bool) (restoreOverwrite, error) {
	vm, err := h.queries.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{
		ClusterID: clusterID,
		Vmid:      safeconv.Int32(vmid),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return restoreOverwrite{}, nil
	}
	if err != nil {
		return restoreOverwrite{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to check existing VM")
	}
	if (vm.Type == "lxc") != container {
		held, backup := "a VM", "a container"
		if vm.Type == "lxc" {
			held, backup = "a container", "a VM"
		}
		return restoreOverwrite{}, fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
			"VMID %d is %s and the backup is of %s: Proxmox cannot restore over a guest of the other kind. Nothing was changed.",
			vmid, held, backup))
	}
	node, err := h.queries.GetNode(c.Context(), vm.NodeID)
	if err != nil {
		return restoreOverwrite{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to look up VM node")
	}
	o := restoreOverwrite{exists: true, vm: vm, node: node.Name}
	if vm.Status != "stopped" {
		if err := requireGuestPowerPerm(c, guestResource(container), clusterID,
			"Restoring over a running guest stops it, which"); err != nil {
			return restoreOverwrite{}, err
		}
		o.stopFirst = true
	}
	return o, nil
}

// stopForRestore stops the guest a force restore overwrites, when the overwrite
// says it must, as a task of its own beside the restore, and returns only once
// the guest is stopped: a stop that failed, or that Nexara could not confirm,
// leaves the guest as it is and nothing restored. The stop task's success is
// not enough: an HA-managed guest's stop (hastop) only queues the request, and
// HA stops the guest 10-20 s later.
func (h *BackupHandler) stopForRestore(c fiber.Ctx, client *proxmox.Client, clusterID uuid.UUID, o restoreOverwrite) error {
	if !o.stopFirst {
		return nil
	}
	container := o.vm.Type == "lxc"
	vmid := int(o.vm.Vmid)
	resourceType := "vm"
	var upid string
	var err error
	if container {
		resourceType = "container"
		upid, err = client.StopCT(c.Context(), o.node, vmid)
	} else {
		upid, err = client.StopVM(c.Context(), o.node, vmid)
	}
	if err != nil {
		// pve-container refuses to stop a container that is not running, which
		// a row lagging a stop made elsewhere can still say it is, and a suspended
		// one's always does: the restore voids its checkpoint, so it is stopped.
		if status, found, sErr := guestStatusOn(c.Context(), client, o.node, vmid, container); sErr == nil && (!found || status == "stopped") {
			if container && o.vm.Status == "suspended" {
				if err := h.queries.UpdateVMStatus(c.Context(), db.UpdateVMStatusParams{ID: o.vm.ID, Status: "stopped"}); err != nil {
					slog.Warn("restore: could not mark the suspended container it overwrites stopped", "vmid", vmid, "error", err)
				}
			}
			return nil
		}
		return fiber.NewError(fiber.StatusBadGateway,
			fmt.Sprintf("Proxmox did not stop %s (%s), so nothing was restored.", o.vm.Name, backupJobRunFailureMessage(err)))
	}
	if upid == "" {
		return fiber.NewError(fiber.StatusBadGateway,
			fmt.Sprintf("Nexara could not confirm that %s stopped, so nothing was restored.", o.vm.Name))
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         o.node,
		ResourceType: resourceType,
		ResourceID:   o.vm.ID.String(),
		ResourceName: o.vm.Name,
		Action:       "stop",
		UPID:         upid,
		Description:  guestActionDesc("stop", o.vm),
		Extra:        map[string]any{"vmid": o.vm.Vmid, "reason": "force restore"},
	})
	interval := h.stopPoll
	if interval <= 0 {
		interval = time.Second
	}
	unconfirmed := fiber.NewError(fiber.StatusBadGateway,
		fmt.Sprintf("Nexara could not confirm that %s stopped, so nothing was restored. Try again once it has.", o.vm.Name))
	const polls = 60
	taskDone := false
	for range polls {
		time.Sleep(interval)
		if !taskDone {
			ts, err := client.GetTaskStatus(c.Context(), o.node, upid)
			if err != nil {
				return unconfirmed
			}
			if ts.Status != "stopped" {
				continue
			}
			if !proxmox.TaskSucceeded(ts.ExitStatus) {
				return fiber.NewError(fiber.StatusConflict,
					fmt.Sprintf("Stopping %s failed (%s), so nothing was restored.", o.vm.Name, ts.ExitStatus))
			}
			taskDone = true
		}
		status, found, err := guestStatusOn(c.Context(), client, o.node, vmid, container)
		if err != nil {
			return unconfirmed
		}
		if !found || status == "stopped" {
			return nil
		}
	}
	return fiber.NewError(fiber.StatusConflict,
		fmt.Sprintf("%s did not stop within %d s, so nothing was restored.", o.vm.Name, int(polls*interval/time.Second)))
}

// guestStatusOn is a guest's status as its node lists it now; found is false
// when the node no longer lists it.
func guestStatusOn(ctx context.Context, client *proxmox.Client, node string, vmid int, container bool) (status string, found bool, err error) {
	if container {
		cts, err := client.GetContainers(ctx, node)
		if err != nil {
			return "", false, err
		}
		for _, ct := range cts {
			if ct.VMID == vmid {
				return ct.Status, true, nil
			}
		}
		return "", false, nil
	}
	vms, err := client.GetVMs(ctx, node)
	if err != nil {
		return "", false, err
	}
	for _, vm := range vms {
		if vm.VMID == vmid {
			return vm.Status, true, nil
		}
	}
	return "", false, nil
}

// guestResource is the RBAC resource of a guest's kind.
func guestResource(container bool) string {
	if container {
		return "container"
	}
	return "vm"
}

// requireGuestPowerPerm refuses what powers a guest on or off to a caller who
// could not do so through its power route: execute:<resource> on the cluster.
// The 403 says what needed it ("Starting the guest after the restore") and names
// the permission.
func requireGuestPowerPerm(c fiber.Ctx, resource string, clusterID uuid.UUID, what string) error {
	return requireGuestActionPerm(c, "execute", resource, clusterID, what)
}

// requireRestoreOptionPerms holds a restore's options to what their own routes
// ask, from the request alone, before anything is read: a live restore starts
// the VM (execute:vm), and replacing the backup's name, memory, cores, sockets
// or privilege level edits the guest (manage on its kind, the operator's
// decision; Proxmox asks VM.Config.* and, for a privileged container, Sys.Modify).
func requireRestoreOptionPerms(c fiber.Ctx, p *apischema.Params, clusterID uuid.UUID, container bool) error {
	if p.Bool("live_restore") {
		if err := requireGuestPowerPerm(c, "vm", clusterID, "A live restore starts the VM, which"); err != nil {
			return err
		}
	}
	if p.Has("name") || p.Has("memory") || p.Has("cores") || p.Has("sockets") || p.Has("unprivileged") {
		return requireGuestActionPerm(c, "manage", guestResource(container), clusterID, "Overriding the backup's settings")
	}
	return nil
}

// restoreOptionRefusal refuses, before any guest is read or stopped, an option
// the backup cannot take, which Proxmox refuses only in the restore task, once
// the guest was stopped, or drops: live_restore for anything but a VM backup on
// Proxmox Backup Server (qemu-server: "live-restore is only compatible with
// backup images from a Proxmox Backup Server"), sockets for a container, which
// has none, and unprivileged for a VM. format is the archive's.
func restoreOptionRefusal(p *apischema.Params, container bool, format string) error {
	switch {
	case p.Bool("live_restore") && (container || format != "pbs-vm"):
		return fiber.NewError(fiber.StatusBadRequest,
			"live_restore is only for a VM backup on Proxmox Backup Server, as Proxmox allows. Nothing was changed.")
	case p.Has("sockets") && container:
		return fiber.NewError(fiber.StatusBadRequest, "sockets is only for a VM: a container has none.")
	case p.Has("unprivileged") && !container:
		return fiber.NewError(fiber.StatusBadRequest, "unprivileged is only for a container.")
	}
	return nil
}

// withRestoreOptions is params with the options both restore routes take beyond
// what they restore, each set only when given.
func withRestoreOptions(p *apischema.Params, params proxmox.RestoreParams) proxmox.RestoreParams {
	params.BWLimit = optIntPtr(p.OptInt("bwlimit"))
	params.LiveRestore = p.Bool("live_restore")
	params.Unprivileged = optBoolPtr(p.OptBool("unprivileged"))
	params.Name = p.String("name")
	params.Memory = int(p.Int("memory"))
	params.Cores = int(p.Int("cores"))
	params.Sockets = int(p.Int("sockets"))
	return params
}

// restoreOptionDetails is what a restore's audit row records of those options:
// each one that was sent.
func restoreOptionDetails(params proxmox.RestoreParams) map[string]any {
	d := map[string]any{}
	if params.BWLimit != nil {
		d["bwlimit"] = *params.BWLimit
	}
	if params.LiveRestore {
		d["live_restore"] = true
	}
	if params.Unprivileged != nil {
		d["unprivileged"] = *params.Unprivileged
	}
	for key, value := range map[string]int{"memory": params.Memory, "cores": params.Cores, "sockets": params.Sockets} {
		if value > 0 {
			d[key] = value
		}
	}
	if params.Name != "" {
		d["name"] = params.Name
	}
	return d
}

// vmCreateRestoreKeys and ctCreateRestoreKeys are the create-call options
// that restore a backup, overwrite a guest or live-import one. A create does
// none of these: a restore goes through the restore route, which checks what it
// reads and what it overwrites, and a live import through the import route.
var (
	vmCreateRestoreKeys = []string{"archive", "force", "unique", "live-restore"}
	ctCreateRestoreKeys = []string{"restore", "force", "unique"}
)

// refuseExtraRestoreKeys refuses a create whose extra names one of them,
// whatever its value. The import path sets live-restore on proxmox.CreateVM
// directly, not through this route.
func refuseExtraRestoreKeys(extra map[string]string, container bool) error {
	keys := vmCreateRestoreKeys
	if container {
		keys = ctCreateRestoreKeys
	}
	for _, k := range keys {
		if _, ok := extra[k]; !ok {
			continue
		}
		where := "a restore goes through POST /api/v1/clusters/:cluster_id/restore"
		if k == "live-restore" {
			where = "a live import goes through POST /api/v1/clusters/:cluster_id/vm-imports"
		}
		return fiber.NewError(fiber.StatusBadRequest, "extra."+k+" is not accepted on a create: "+where)
	}
	return nil
}

// createExtraOtherRouteKeys are the create-call options that do another route's
// work: ha-managed adds the new guest to HA, which the HA routes gate on
// manage:ha, and import-working-storage only serves a disk import, which goes
// through the import route.
var createExtraOtherRouteKeys = map[string]string{
	"ha-managed":             "add the guest to HA through POST /api/v1/clusters/:cluster_id/ha/resources",
	"import-working-storage": "an import goes through POST /api/v1/clusters/:cluster_id/vm-imports",
}

// refuseExtraOtherRouteKeys refuses a create whose extra names one of them,
// whatever its value.
func refuseExtraOtherRouteKeys(extra map[string]string) error {
	keys := make([]string, 0, 1)
	for k := range extra {
		if _, ok := createExtraOtherRouteKeys[k]; ok {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	return fiber.NewError(fiber.StatusBadRequest,
		"extra."+keys[0]+" is not accepted on a create: "+createExtraOtherRouteKeys[keys[0]])
}

// qemuDriveKey is a VM config key whose value is a drive (cdrom is ide2's
// alias). qemuVolumeKey and lxcVolumeKey are the keys that name a volume, a
// VM's and a container's, unusedN included: Proxmox takes an unusedN a caller
// writes, and a volume it names would count as the guest's own on the next.
var (
	qemuDriveKey  = regexp.MustCompile(`^((ide|sata|scsi|virtio)\d+|efidisk0|tpmstate0|cdrom)$`)
	qemuVolumeKey = regexp.MustCompile(`^((ide|sata|scsi|virtio)\d+|efidisk0|tpmstate0|cdrom|unused\d+)$`)
	lxcVolumeKey  = regexp.MustCompile(`^(rootfs|mp\d+|unused\d+)$`)
)

// refuseImportFrom refuses a drive value that imports a disk (import-from=). A
// disk import goes through the import route, which takes manage:vm_import and
// reads only an import source; a config write or a create would copy any volume
// Proxmox can read, an ESXi source's disks included, on manage:vm alone. The test
// is a substring, as no volume name holds it and Proxmox's own parsing of a
// drive string decides nothing here. prefix names where the value came from.
func refuseImportFrom(prefix string, drives map[string]string) error {
	keys := make([]string, 0, 1)
	for k, v := range drives {
		if qemuDriveKey.MatchString(k) && strings.Contains(strings.ToLower(v), "import-from") {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	return fiber.NewError(fiber.StatusBadRequest, prefix+keys[0]+
		" imports a disk (import-from), which is not accepted here: a new guest goes through POST /api/v1/clusters/:cluster_id/vm-imports, a disk of this one through POST /api/v1/clusters/:cluster_id/vms/:vm_id/disks/import")
}

// isoVolume is an ISO on a file-based store, the one shape Proxmox gives one.
// ISOVolumePattern is also the media route's volid (registry_vms.go).
const ISOVolumePattern = `[A-Za-z][A-Za-z0-9._-]*:iso/[^/,]+`

var isoVolume = regexp.MustCompile(`^` + ISOVolumePattern + `$`)

// newVolume is a new allocation: <storage>:<GiB>, or cloud-init's <storage>:cloudinit.
var newVolume = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*:(\d+(\.\d+)?|cloudinit)$`)

// newOrSharedVolume is a volume a guest may name without owning it: no medium,
// the host's drive, an ISO, or a new allocation.
func newOrSharedVolume(vol string) bool {
	return vol == "none" || vol == "cdrom" || isoVolume.MatchString(vol) || newVolume.MatchString(vol)
}

// driveVolumes returns every volume a drive value names, as Proxmox reads one:
// a part with no "=" (the default key, file), file= and its alias volume=.
func driveVolumes(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		k, v, keyed := strings.Cut(part, "=")
		switch {
		case !keyed && strings.TrimSpace(part) != "":
			out = append(out, part)
		case keyed && (k == "file" || k == "volume"):
			out = append(out, v)
		}
	}
	return out
}

// refuseForeignVolumes refuses a value under one of keyRe's keys naming an
// existing volume that the guest's config does not name already under one of
// them. The API token may attach any volume it can read: another guest's disk, a
// container's, or an import source's (an ESXi host's VMs among them), which
// Proxmox would hand a guest as a disk or a CD, read-only or not. config is the
// guest's configuration as read before the write, nil on a create, which names
// no existing volume; free text such as a description names none.
func refuseForeignVolumes(prefix string, drives map[string]string, keyRe *regexp.Regexp,
	config map[string]json.RawMessage, readFailed bool) error {
	named := map[string]bool{}
	for key, raw := range config {
		var v string
		if keyRe.MatchString(key) && json.Unmarshal(raw, &v) == nil {
			for _, vol := range driveVolumes(v) {
				named[vol] = true
			}
		}
	}
	keys := slices.Sorted(maps.Keys(drives))
	for _, k := range keys {
		if !keyRe.MatchString(k) {
			continue
		}
		for _, vol := range driveVolumes(drives[k]) {
			// Without a storage, Proxmox reads no volume: an invalid name, or a
			// host path, which only root@pam may set.
			if !strings.Contains(vol, ":") || newOrSharedVolume(vol) || named[vol] {
				continue
			}
			if readFailed {
				return fiber.NewError(fiber.StatusBadGateway,
					"Could not read the guest's configuration to check the volume "+prefix+k+" names")
			}
			return fiber.NewError(fiber.StatusBadRequest, prefix+k+" names a volume this guest does not have: "+
				"a write may attach a new volume, an ISO or one of the guest's own, not another guest's or an import source's")
		}
	}
	return nil
}

// requireGuestActionPerm refuses what the object's own route would refuse (a
// guest's, or a store's edit): action:<resource> on the cluster, with a 403
// naming what needed it and the permission. A lookup that could not answer is
// returned as it is, not as "no".
func requireGuestActionPerm(c fiber.Ctx, action, resource string, clusterID uuid.UUID, what string) error {
	allowed, err := hasClusterPerm(c, action, resource, clusterID)
	if err != nil {
		return err
	}
	if !allowed {
		return fiber.NewError(fiber.StatusForbidden,
			what+" requires "+action+":"+resource+" on this cluster")
	}
	return nil
}

// GetBackupCoverage handles GET /api/v1/backup-coverage
//
// The computation lives in internal/backupcoverage so the backup compliance
// report shares it. Two grants feed the scope: view:backup decides which
// clusters' guests appear, and view:veeam — resolved separately — decides
// where Veeam data may be consulted. A caller holding the first but not the
// second gets exactly the report they got before Veeam existed. filter_cluster_id
// and vmid narrow it to one guest, which is how a guest's Backups tab asks.
func (h *BackupHandler) GetBackupCoverage(c fiber.Ctx, p *apischema.Params) error {
	access, err := accessibleClusters(c, "view", "backup")
	if err != nil {
		return err
	}
	veeamAccess, err := accessibleClusters(c, "view", "veeam")
	if err != nil {
		return err
	}

	scope := backupcoverage.Scope{Cluster: access.PermitsCluster, Veeam: veeamAccess.PermitsCluster}
	// One cluster, as a guest's Backups tab asks: one the caller may see.
	if cid := p.String("filter_cluster_id"); cid != "" {
		id, err := parseParamUUID(cid)
		if err != nil {
			return err
		}
		if !access.PermitsCluster(id) {
			return fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
		}
		scope.Cluster = backupcoverage.OneCluster(id)
	}
	var opts backupcoverage.Options
	if vmid, ok := p.OptInt("vmid"); ok {
		opts.VMID = safeconv.Int32(int(vmid))
	}

	entries, err := backupcoverage.Compute(c.Context(), h.queries, scope, opts)
	if err != nil {
		slog.Error("backup coverage: computation failed", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to compute backup coverage")
	}
	if err := h.addRunsAndJobs(c, entries, opts.VMID); err != nil {
		return err
	}

	return RespondItems(c, entries)
}

// ownRuns drops the runs of an earlier guest that held the same VMID: Proxmox
// gives a new guest the lowest free one. A guest's runs start where its History
// does (guestHistoryCutoff): at its newest create or restore, or after a newer
// destroy.
func (h *BackupHandler) ownRuns(ctx context.Context, runs []db.ListGuestBackupRunsRow) ([]db.ListGuestBackupRunsRow, error) {
	type guest struct {
		cluster uuid.UUID
		vmid    int32
	}
	type cutoff struct {
		after     pgtype.Timestamptz
		inclusive bool
	}
	vmids := map[uuid.UUID][]int32{}
	for _, r := range runs {
		if !slices.Contains(vmids[r.ClusterID], r.Vmid) {
			vmids[r.ClusterID] = append(vmids[r.ClusterID], r.Vmid)
		}
	}
	cutoffs := map[guest]cutoff{}
	for cluster, ids := range vmids {
		lifecycle, err := h.queries.ListGuestLifecycleEvents(ctx, db.ListGuestLifecycleEventsParams{
			ClusterID: pgtype.UUID{Bytes: cluster, Valid: true}, Vmids: ids})
		if err != nil {
			return nil, fmt.Errorf("guest lifecycle events: %w", err)
		}
		byVMID := map[int32][]db.ListGuestLifecycleEventsRow{}
		for _, e := range lifecycle {
			byVMID[e.Vmid] = append(byVMID[e.Vmid], e)
		}
		for vmid, evs := range byVMID {
			after, inclusive := guestHistoryCutoff(evs)
			cutoffs[guest{cluster, vmid}] = cutoff{after, inclusive}
		}
	}
	kept := make([]db.ListGuestBackupRunsRow, 0, len(runs))
	for _, r := range runs {
		if c, ok := cutoffs[guest{r.ClusterID, r.Vmid}]; ok && c.after.Valid {
			if r.FinishedAt.Before(c.after.Time) || (!c.inclusive && r.FinishedAt.Equal(c.after.Time)) {
				continue
			}
		}
		kept = append(kept, r)
	}
	return kept, nil
}

// coverageJobsWait bounds how long Coverage waits for the clusters' backup
// jobs: a cluster that has not answered by then leaves its guests'
// in_backup_job null, and its read goes on for the next load.
const coverageJobsWait = 4 * time.Second

// addRunsAndJobs adds to the coverage what it does not compute: each guest's
// backup runs, from the database, and whether an enabled backup job covers
// it, which only the cluster can say (backupjobs).
func (h *BackupHandler) addRunsAndJobs(c fiber.Ctx, entries []backupcoverage.Entry, vmid int32) error {
	var clusters []uuid.UUID
	for _, e := range entries {
		id, err := uuid.Parse(e.ClusterID)
		if err == nil && !slices.Contains(clusters, id) {
			clusters = append(clusters, id)
		}
	}
	if len(clusters) == 0 {
		return nil
	}

	params := db.ListGuestBackupRunsParams{ClusterIds: clusters, Since: time.Now().Add(-backupcoverage.RunHistoryWindow)}
	if vmid != 0 {
		params.Vmid = pgtype.Int4{Int32: vmid, Valid: true}
	}
	runs, err := h.queries.ListGuestBackupRuns(c.Context(), params)
	if err == nil {
		runs, err = h.ownRuns(c.Context(), runs)
	}
	if err != nil {
		slog.Error("backup coverage: reading the backup runs failed", "error", err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to compute backup coverage")
	}
	backupcoverage.ApplyRuns(entries, runs)

	// Each cluster's client is built here, where the request may be used; the
	// reads then run side by side, each bounded by the one wait.
	wait, cancel := context.WithTimeout(c.Context(), coverageJobsWait)
	defer cancel()
	answers := make([]*backupjobs.Membership, len(clusters))
	var reads sync.WaitGroup
	for i, id := range clusters {
		client, err := h.createPVEClient(c, id)
		if err != nil {
			continue
		}
		reads.Go(func() {
			m, err := h.jobs.Get(wait, id, client)
			if err != nil {
				slog.Debug("backup coverage: backup jobs unread", "cluster_id", id, "error", err)
				return
			}
			answers[i] = &m
		})
	}
	reads.Wait()
	byCluster := make(map[string]*backupjobs.Membership, len(clusters))
	for i, id := range clusters {
		if answers[i] != nil {
			byCluster[id.String()] = answers[i]
		}
	}
	for i := range entries {
		if m := byCluster[entries[i].ClusterID]; m != nil {
			in := m.InEnabledJob(int(entries[i].VMID))
			entries[i].InBackupJob = &in
		}
	}
	return nil
}
