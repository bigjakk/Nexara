package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PBSClient communicates with a single Proxmox Backup Server.
type PBSClient struct {
	*apiClient
}

// NewPBSClient creates a PBSClient from the given config.
func NewPBSClient(cfg ClientConfig) (*PBSClient, error) {
	return newPBSClient(cfg, 0)
}

// newPBSClient is NewPBSClient with buildHTTPClient's dialTimeout, which only
// ClientCache sets.
func newPBSClient(cfg ClientConfig, dialTimeout time.Duration) (*PBSClient, error) {
	ac, err := newAPIClient(cfg, "PBSAPIToken", dialTimeout)
	if err != nil {
		return nil, err
	}
	return &PBSClient{apiClient: ac}, nil
}

// GetDatastores returns all configured datastores.
func (c *PBSClient) GetDatastores(ctx context.Context) ([]PBSDatastore, error) {
	var stores []PBSDatastore
	if err := c.do(ctx, "/admin/datastore", &stores); err != nil {
		return nil, fmt.Errorf("get PBS datastores: %w", err)
	}
	return stores, nil
}

// GetDatastoreStatus returns usage status for all datastores.
func (c *PBSClient) GetDatastoreStatus(ctx context.Context) ([]PBSDatastoreStatus, error) {
	var status []PBSDatastoreStatus
	if err := c.do(ctx, "/status/datastore-usage", &status); err != nil {
		return nil, fmt.Errorf("get PBS datastore status: %w", err)
	}
	return status, nil
}

// TriggerGC triggers garbage collection on a datastore and returns the task UPID.
func (c *PBSClient) TriggerGC(ctx context.Context, store string) (string, error) {
	if store == "" {
		return "", fmt.Errorf("store name is required")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/gc"
	var upid string
	if err := c.doPost(ctx, path, nil, &upid); err != nil {
		return "", fmt.Errorf("trigger GC on %s: %w", store, err)
	}
	return upid, nil
}

// GetBackupGroups returns backup groups for a datastore.
func (c *PBSClient) GetBackupGroups(ctx context.Context, store string) ([]PBSBackupGroup, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/groups"
	var groups []PBSBackupGroup
	if err := c.do(ctx, path, &groups); err != nil {
		return nil, fmt.Errorf("get backup groups on %s: %w", store, err)
	}
	return groups, nil
}

// GetSnapshots returns the snapshots of one namespace of a datastore, ns ""
// being the root. PBS lists one namespace per call, none below it
// (proxmox-backup src/api2/admin/datastore.rs list_snapshots).
func (c *PBSClient) GetSnapshots(ctx context.Context, store, ns string) ([]PBSSnapshot, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	q := url.Values{}
	setNS(q, ns)
	path := "/admin/datastore/" + url.PathEscape(store) + "/snapshots"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var snaps []PBSSnapshot
	if err := c.do(ctx, path, &snaps); err != nil {
		return nil, fmt.Errorf("get snapshots on %s: %w", store, err)
	}
	return snaps, nil
}

// GetGroupSnapshots returns one backup group's snapshots, of namespace ns (""
// the root), with each one's files, their sizes, and its key's fingerprint, as
// PBS's snapshot list filters by backup-type and backup-id (list_snapshots).
func (c *PBSClient) GetGroupSnapshots(ctx context.Context, store, ns, backupType, backupID string) ([]PBSSnapshot, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/snapshots?" + groupQuery(ns, backupType, backupID).Encode()
	var snaps []PBSSnapshot
	if err := c.do(ctx, path, &snaps); err != nil {
		return nil, fmt.Errorf("get the snapshots of %s/%s on %s: %w", backupType, backupID, store, err)
	}
	return snaps, nil
}

// DeleteSnapshot deletes a specific snapshot of namespace ns ("" the root).
func (c *PBSClient) DeleteSnapshot(ctx context.Context, store, ns, backupType, backupID string, backupTime int64) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	params := url.Values{}
	setNS(params, ns)
	params.Set("backup-type", backupType)
	params.Set("backup-id", backupID)
	params.Set("backup-time", strconv.FormatInt(backupTime, 10))
	path := "/admin/datastore/" + url.PathEscape(store) + "/snapshots?" + params.Encode()
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete snapshot on %s: %w", store, err)
	}
	return nil
}

// pbsSyncDirectionMinVersion is the first PBS release taken to know the
// sync-direction=all filter on GET /admin/sync. Push jobs came in test builds
// 3.2.11 to 3.2.14, and "all" most likely arrived with 3.2.13's merged list, so
// the floor is the 3.3.0 release. An older PBS rejects the parameter with a 400.
const pbsSyncDirectionMinVersion = "3.3.0"

// GetSyncJobs returns all configured sync jobs, push jobs included where the
// PBS knows them: without sync-direction=all the list holds pull jobs only.
func (c *PBSClient) GetSyncJobs(ctx context.Context) ([]PBSSyncJob, error) {
	return c.getSyncJobs(ctx, false)
}

// GetEverySyncJob is GetSyncJobs for a caller that must know the list is whole:
// a failed version read, which would leave it pull jobs only, is an error.
func (c *PBSClient) GetEverySyncJob(ctx context.Context) ([]PBSSyncJob, error) {
	return c.getSyncJobs(ctx, true)
}

func (c *PBSClient) getSyncJobs(ctx context.Context, whole bool) ([]PBSSyncJob, error) {
	path := "/admin/sync"
	// A failed read keeps the plain request, which every PBS accepts.
	ver, err := c.GetVersion(ctx)
	if err != nil && whole {
		return nil, fmt.Errorf("get PBS sync jobs: read the version: %w", err)
	}
	if err == nil && VersionAtLeast(ver.Full(), pbsSyncDirectionMinVersion) {
		path += "?sync-direction=all"
	}
	var jobs []PBSSyncJob
	if err := c.do(ctx, path, &jobs); err != nil {
		return nil, fmt.Errorf("get PBS sync jobs: %w", err)
	}
	return jobs, nil
}

// RunSyncJob triggers a sync job by ID and returns the task UPID.
func (c *PBSClient) RunSyncJob(ctx context.Context, jobID string) (string, error) {
	if jobID == "" {
		return "", fmt.Errorf("job ID is required")
	}
	path := "/admin/sync/" + url.PathEscape(jobID) + "/run"
	var upid string
	if err := c.doPost(ctx, path, nil, &upid); err != nil {
		return "", fmt.Errorf("run sync job %s: %w", jobID, err)
	}
	return upid, nil
}

// GetPruneJobs returns every prune job configured on the server, with its
// last/next run.
//
// Returns every job and lets callers narrow it. /admin/prune does accept an
// optional `store`, but /config/prune rejects it outright ("schema does not
// allow additional properties"), so filtering locally keeps this independent
// of which of the two a future PBS serves — and the one consumer needs the
// full list anyway, to avoid a round-trip per datastore.
func (c *PBSClient) GetPruneJobs(ctx context.Context) ([]PBSPruneJob, error) {
	var jobs []PBSPruneJob
	if err := c.do(ctx, "/admin/prune", &jobs); err != nil {
		return nil, fmt.Errorf("get PBS prune jobs: %w", err)
	}
	return jobs, nil
}

// GetVerifyJobs returns all configured verify jobs.
func (c *PBSClient) GetVerifyJobs(ctx context.Context) ([]PBSVerifyJob, error) {
	var jobs []PBSVerifyJob
	if err := c.do(ctx, "/admin/verify", &jobs); err != nil {
		return nil, fmt.Errorf("get PBS verify jobs: %w", err)
	}
	return jobs, nil
}

// RunVerifyJob triggers a verify job by ID and returns the task UPID.
func (c *PBSClient) RunVerifyJob(ctx context.Context, jobID string) (string, error) {
	if jobID == "" {
		return "", fmt.Errorf("job ID is required")
	}
	path := "/admin/verify/" + url.PathEscape(jobID) + "/run"
	var upid string
	if err := c.doPost(ctx, path, nil, &upid); err != nil {
		return "", fmt.Errorf("run verify job %s: %w", jobID, err)
	}
	return upid, nil
}

// ProtectSnapshot sets or clears the protected flag on a snapshot of namespace
// ns ("" the root).
func (c *PBSClient) ProtectSnapshot(ctx context.Context, store, ns, backupType, backupID string, backupTime int64, protect bool) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	qp := url.Values{}
	setNS(qp, ns)
	qp.Set("backup-type", backupType)
	qp.Set("backup-id", backupID)
	qp.Set("backup-time", strconv.FormatInt(backupTime, 10))
	if protect {
		qp.Set("protected", "true")
	} else {
		qp.Set("protected", "false")
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/protected?" + qp.Encode()
	if err := c.doPut(ctx, path, nil, nil); err != nil {
		return fmt.Errorf("protect snapshot on %s: %w", store, err)
	}
	return nil
}

// ChangeBackupOwner gives a backup group of namespace ns ("" the root), every
// snapshot of one guest there, to another user or API token. PBS adds a
// snapshot to a group only for its owner, or for the owner's user when the
// owner is a token, so a storage that signs in as anyone else fails with
// "backup owner check failed".
func (c *PBSClient) ChangeBackupOwner(ctx context.Context, store, ns, backupType, backupID, newOwner string) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	params := url.Values{}
	setNS(params, ns)
	params.Set("backup-type", backupType)
	params.Set("backup-id", backupID)
	params.Set("new-owner", newOwner)
	path := "/admin/datastore/" + url.PathEscape(store) + "/change-owner"
	if err := c.doPost(ctx, path, params, nil); err != nil {
		return fmt.Errorf("change backup owner on %s: %w", store, err)
	}
	return nil
}

// GetSnapshotNotes returns a snapshot's whole note, of namespace ns ("" the
// root). The snapshot list's comment field is only the note's first line, so
// anything that edits a note must start from this.
func (c *PBSClient) GetSnapshotNotes(ctx context.Context, store, ns, backupType, backupID string, backupTime int64) (string, error) {
	if store == "" {
		return "", fmt.Errorf("store name is required")
	}
	qp := url.Values{}
	setNS(qp, ns)
	qp.Set("backup-type", backupType)
	qp.Set("backup-id", backupID)
	qp.Set("backup-time", strconv.FormatInt(backupTime, 10))
	path := "/admin/datastore/" + url.PathEscape(store) + "/notes?" + qp.Encode()
	var notes string
	if err := c.do(ctx, path, &notes); err != nil {
		return "", fmt.Errorf("get snapshot notes on %s: %w", store, err)
	}
	return notes, nil
}

// UpdateSnapshotNotes replaces a snapshot's whole note, of namespace ns (""
// the root). The snapshot id and the note travel in the form body, as PBS's
// own notes editor sends them.
func (c *PBSClient) UpdateSnapshotNotes(ctx context.Context, store, ns, backupType, backupID string, backupTime int64, comment string) error {
	if store == "" {
		return fmt.Errorf("store name is required")
	}
	form := url.Values{}
	setNS(form, ns)
	form.Set("backup-type", backupType)
	form.Set("backup-id", backupID)
	form.Set("backup-time", strconv.FormatInt(backupTime, 10))
	form.Set("notes", comment)
	path := "/admin/datastore/" + url.PathEscape(store) + "/notes"
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("update snapshot notes on %s: %w", store, err)
	}
	return nil
}

// validatePBSTaskUPID guards a caller-supplied UPID that becomes exactly one
// segment of /nodes/localhost/tasks/{upid}/…
//
// The API layer percent-DECODES this path parameter (pbsTaskUPIDFromParams in
// internal/api/handlers/backup.go), so what arrives here is the value the
// caller meant rather than the escaped text the route declaration matched. The
// check belongs HERE rather than at the handler, and rather than in the route
// declaration, for two reasons. The declaration matches the value as it
// ARRIVES, where "A%2F.." carries no slash, so it cannot see through an escape;
// and this client is the choke point every caller goes through, so a second
// route added later inherits the guard instead of having to remember it.
//
// It refuses the empty string, a "/", a control character, and a "." or ".."
// segment — bare, or standing between backslashes — and it is deliberately NOT
// validatePathSegment, which refuses every backslash. PBS writes the worker id through escape_id
// (proxmox-schema src/upid.rs): "/" becomes "-", and every other byte outside
// [A-Za-z0-9_.], plus a LEADING ".", becomes "\xNN". A backup task's worker id
// is "<store>:<type>/<id>" (proxmox-backup src/api2/backup/mod.rs), so it goes
// out as "datastore01\x3avm-100"; a verification job's is "<store>:<job id>",
// so "datastore01\x3av\x2d0001"; a GC on a datastore with a dash in its name is
// "datastore\x2d01". A backslash is in most real PBS UPIDs, and the user field
// can carry a raw one too — PBS allows any of [^\s:/[:cntrl:]] in a user name —
// so do not tighten this to "\x" followed by two hex digits. The first version
// of this guard delegated to validatePathSegment and answered 400 for every
// one of them, which left the task log and status routes working only for
// tasks whose worker id needed no escaping. Passing it is safe: url.PathEscape
// sends it as "%5C", and PBS decodes that back into the literal UPID it minted.
//
// None of this is the pveproxy exposure validatePathSegment exists for — there
// an escaped separator is decoded before the path is split, and a dot segment
// is taken literally rather than refused — because PBS does not decode before
// it splits the path and checks it for dots. proxmox-rest-server's
// normalize_path (proxmox repo, proxmox-rest-server/src/lib.rs) splits the RAW
// path on "/" and refuses any component that starts with ".", and only then
// does proxmox-router (Router::find_route) percent-decode each component on
// its own — so on PBS an escaped "%2F" stays inside the segment it arrived in,
// and a bare ".." is an error rather than a step upward. That is read from
// upstream source, not observed on a live server. It is why the refusals here
// are defence in depth rather than the only thing between a view:backup
// caller and another PBS endpoint: they give a value no PBS minted a clear
// local 400 instead of a PBS error, and they keep holding behind a reverse
// proxy that normalises the path before PBS sees it — including one that
// reads "\" as a separator, which is what the dot pieces between backslashes
// are refused for.
//
// That last refusal has a known cost, accepted on purpose. escape_id never
// writes such a piece — every backslash it writes is followed by an "x" — but
// PBS writes the USER field raw, and a PBS user name may be any run of
// [^\s:/[:cntrl:]]: a user called "a\..\b@pbs" is legal, and every task that
// user starts carries the piece. Exempting the user field would not narrow the
// defence, it would remove it, since a caller-supplied value puts its
// traversal wherever the exemption lies. So such a user's task logs cannot be
// read through Nexara; TestPBSClientTaskReadsRefuseAPathThatIsNotOneSegment
// pins the choice.
func validatePBSTaskUPID(upid string) error {
	if upid == "" {
		return fmt.Errorf("%w: UPID is required", ErrInvalidInput)
	}
	if strings.Contains(upid, "/") {
		return fmt.Errorf("%w: UPID %q must not contain a path separator", ErrInvalidInput, upid)
	}
	if hasControlChar(upid) {
		return fmt.Errorf("%w: UPID %q contains a control character", ErrInvalidInput, upid)
	}
	// A value with no backslash splits into one piece, itself, so this is
	// also the refusal of a bare "." or "..".
	for _, piece := range strings.Split(upid, `\`) {
		if piece == "." || piece == ".." {
			return fmt.Errorf("%w: UPID %q has a \".\" or \"..\" segment", ErrInvalidInput, upid)
		}
	}
	return nil
}

// pbsTaskLogPageLines is how many lines of a task log one read takes.
const pbsTaskLogPageLines = 5000

// GetTaskLog returns a PBS task's log lines and the log's exact line count. A
// log longer than one page is returned from its tail, because the line that
// says how the task ended is the last one: PBS counts start from 1 and answers
// total as the whole count (proxmox-backup src/api2/node/tasks.rs read_task_log),
// so the first read tells how far to skip. The entries keep their own line
// numbers (n).
//
// testStatus asks PBS for test-status, and active is then whether the worker
// still runs, as read with the last page; nil when it was not asked.
func (c *PBSClient) GetTaskLog(ctx context.Context, upid string, testStatus bool) (entries []PBSTaskLogEntry, total int, active *bool, err error) {
	if err := validatePBSTaskUPID(upid); err != nil {
		return nil, 0, nil, err
	}
	page := func(start int) string {
		path := "/nodes/localhost/tasks/" + url.PathEscape(upid) + "/log?start=" + strconv.Itoa(start) +
			"&limit=" + strconv.Itoa(pbsTaskLogPageLines)
		if testStatus {
			path += "&test-status=1"
		}
		return path
	}
	total, active, err = c.doWithMeta(ctx, page(0), &entries)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("get PBS task log: %w", err)
	}
	if total > pbsTaskLogPageLines {
		entries = nil
		if _, active, err = c.doWithMeta(ctx, page(total-pbsTaskLogPageLines+1), &entries); err != nil {
			return nil, 0, nil, fmt.Errorf("get PBS task log tail: %w", err)
		}
	}
	return entries, total, active, nil
}

// GetTaskLogPage reads one page of a PBS task's log as read_task_log takes it:
// start counts lines from 1 and limit is how many, 0 reading to the end. Each is
// sent only when set, so PBS's own default (0, and 50 lines) stands in for one
// left out. total is the log's whole line count. testStatus is sent as
// test-status=1, only when true, and active then says whether the worker still
// runs; nil when it was not asked.
func (c *PBSClient) GetTaskLogPage(ctx context.Context, upid string, start, limit *int, testStatus bool) (entries []PBSTaskLogEntry, total int, active *bool, err error) {
	if err := validatePBSTaskUPID(upid); err != nil {
		return nil, 0, nil, err
	}
	q := url.Values{}
	setOptInt(q, "start", start)
	setOptInt(q, "limit", limit)
	if testStatus {
		q.Set("test-status", "1")
	}
	path := "/nodes/localhost/tasks/" + url.PathEscape(upid) + "/log"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	total, active, err = c.doWithMeta(ctx, path, &entries)
	if err != nil {
		return nil, 0, nil, fmt.Errorf("get PBS task log: %w", err)
	}
	return entries, total, active, nil
}

// PruneDatastore runs or dry-runs a prune of ONE backup group in a datastore,
// in namespace params.NS ("" the root).
func (c *PBSClient) PruneDatastore(ctx context.Context, store string, params PBSPruneParams) ([]PBSPruneResult, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	// PBS's per-group prune requires both; without them it answers with a
	// parameter error that names neither.
	if params.BackupType == "" || params.BackupID == "" {
		return nil, fmt.Errorf("backup type and id are required")
	}
	form := url.Values{}
	setNS(form, params.NS)
	form.Set("backup-type", params.BackupType)
	form.Set("backup-id", params.BackupID)
	if params.DryRun {
		form.Set("dry-run", "true")
	}
	if params.KeepLast > 0 {
		form.Set("keep-last", strconv.Itoa(params.KeepLast))
	}
	if params.KeepHourly > 0 {
		form.Set("keep-hourly", strconv.Itoa(params.KeepHourly))
	}
	if params.KeepDaily > 0 {
		form.Set("keep-daily", strconv.Itoa(params.KeepDaily))
	}
	if params.KeepWeekly > 0 {
		form.Set("keep-weekly", strconv.Itoa(params.KeepWeekly))
	}
	if params.KeepMonthly > 0 {
		form.Set("keep-monthly", strconv.Itoa(params.KeepMonthly))
	}
	if params.KeepYearly > 0 {
		form.Set("keep-yearly", strconv.Itoa(params.KeepYearly))
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/prune"
	var results []PBSPruneResult
	if err := c.doPost(ctx, path, form, &results); err != nil {
		return nil, fmt.Errorf("prune datastore %s: %w", store, err)
	}
	return results, nil
}

// GetDatastoreRRD returns RRD performance data for a datastore.
// timeframe: "hour", "day", "week", "month"
// cf: "AVERAGE" or "MAX"
func (c *PBSClient) GetDatastoreRRD(ctx context.Context, store, timeframe, cf string) ([]PBSDatastoreRRDEntry, error) {
	if store == "" {
		return nil, fmt.Errorf("store name is required")
	}
	if timeframe == "" {
		timeframe = "hour"
	}
	if cf == "" {
		cf = "AVERAGE"
	}
	path := "/admin/datastore/" + url.PathEscape(store) + "/rrd?timeframe=" + url.QueryEscape(timeframe) + "&cf=" + url.QueryEscape(cf)
	var entries []PBSDatastoreRRDEntry
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("get datastore RRD for %s: %w", store, err)
	}
	return entries, nil
}

// PBSTaskQuery is what GET /nodes/localhost/tasks filters and pages by. Each
// field is sent only when it is set; the zero value asks for PBS's own defaults
// (the newest 50).
type PBSTaskQuery struct {
	Start int
	Limit int
	// Since and Until are Unix epoch seconds.
	Since, Until *int64
	// TypeFilter and UserFilter are substring matches on PBS's side.
	TypeFilter, UserFilter string
	// StatusFilter lists ok, warning, error and unknown; a task matches any one.
	StatusFilter []string
	Store        string
	Running      bool
	Errors       bool
}

// values spells the query in PBS's vocabulary. statusfilter is an array, which
// PBS reads from a repeated key.
func (q PBSTaskQuery) values() url.Values {
	v := url.Values{}
	if q.Start > 0 {
		v.Set("start", strconv.Itoa(q.Start))
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Since != nil {
		v.Set("since", strconv.FormatInt(*q.Since, 10))
	}
	if q.Until != nil {
		v.Set("until", strconv.FormatInt(*q.Until, 10))
	}
	if q.TypeFilter != "" {
		v.Set("typefilter", q.TypeFilter)
	}
	if q.UserFilter != "" {
		v.Set("userfilter", q.UserFilter)
	}
	for _, s := range q.StatusFilter {
		v.Add("statusfilter", s)
	}
	if q.Store != "" {
		v.Set("store", q.Store)
	}
	if q.Running {
		v.Set("running", "1")
	}
	if q.Errors {
		v.Set("errors", "1")
	}
	return v
}

// GetTasks returns one page of the PBS node's tasks and PBS's total. The total
// is the paging contract, not a count: it is start plus the rows returned, and
// one more while the page was full, so that "more exist" reads total > start +
// rows (proxmox-backup src/api2/node/tasks.rs, list_tasks).
func (c *PBSClient) GetTasks(ctx context.Context, q PBSTaskQuery) ([]PBSTask, int, error) {
	path := "/nodes/localhost/tasks"
	if enc := q.values().Encode(); enc != "" {
		path += "?" + enc
	}
	var tasks []PBSTask
	total, err := c.doWithTotal(ctx, path, &tasks)
	if err != nil {
		return nil, 0, fmt.Errorf("get PBS tasks: %w", err)
	}
	return tasks, total, nil
}

// GetVersion reads GET /version, which PBS answers to any authenticated caller.
func (c *PBSClient) GetVersion(ctx context.Context) (*PBSVersion, error) {
	var ver PBSVersion
	if err := c.do(ctx, "/version", &ver); err != nil {
		return nil, fmt.Errorf("get PBS version: %w", err)
	}
	return &ver, nil
}

// GetNodeStatus reads the server's CPU, memory, root disk, load and uptime. PBS
// answers 403 unless the token holds Sys.Audit on /system/status; the error
// then matches ErrForbidden.
func (c *PBSClient) GetNodeStatus(ctx context.Context) (*PBSNodeStatus, error) {
	var status PBSNodeStatus
	if err := c.do(ctx, "/nodes/localhost/status", &status); err != nil {
		return nil, fmt.Errorf("get PBS node status: %w", err)
	}
	return &status, nil
}

// StopTask asks PBS to abort a task (DELETE /nodes/localhost/tasks/{upid}). PBS
// aborts without waiting, so the task ends a moment later. A token may stop its
// own tasks; any other needs Sys.Modify on /system/tasks, and PBS refuses it
// (proxmox-backup src/api2/node/tasks.rs stop_task).
func (c *PBSClient) StopTask(ctx context.Context, upid string) error {
	if err := validatePBSTaskUPID(upid); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/nodes/localhost/tasks/"+url.PathEscape(upid), nil); err != nil {
		return fmt.Errorf("stop PBS task: %w", err)
	}
	return nil
}

// GetTaskStatus returns the status of a specific task.
func (c *PBSClient) GetTaskStatus(ctx context.Context, upid string) (*PBSTaskStatus, error) {
	if err := validatePBSTaskUPID(upid); err != nil {
		return nil, err
	}
	path := "/nodes/localhost/tasks/" + url.PathEscape(upid) + "/status"
	var status PBSTaskStatus
	if err := c.do(ctx, path, &status); err != nil {
		return nil, fmt.Errorf("get PBS task status: %w", err)
	}
	return &status, nil
}
