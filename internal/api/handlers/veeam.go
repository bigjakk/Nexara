package handlers

import (
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
)

// Read endpoints for the inventory the collector fills in.
//
// SCOPING. Repositories are GLOBAL: one repository holds every cluster's
// backups, so there is no cluster to attribute it to. Everything else is
// per-cluster, resolved through veeam_clusters: a backup object (and its
// restore points) belongs to the Veeam cluster the collector placed it on, and
// a job, with its runs, to every Veeam cluster it reached. Veeam's platformId
// cannot do this — it names the Proxmox plug-in, which every cluster shares.
//
// A Veeam cluster that is not mapped to a Nexara cluster, and a row placed on
// none, is UNATTRIBUTABLE. Unattributable means global-only, not
// visible-to-all: a caller scoped to one cluster must not see rows that might
// belong to another. That is the same posture a standalone PBS server takes.

// veeamScope decides which Veeam rows a caller may see on one server.
type veeamScope struct {
	access clusterAccess
	// clusterOf maps a veeam_clusters row id to the Nexara cluster it is mapped
	// to. A row absent from the map is unmapped: unattributable.
	clusterOf map[uuid.UUID]uuid.UUID
}

// permitsVeeamCluster reports whether the caller may see rows placed on this
// Veeam cluster: a backup object, its restore points, an orphan.
//
// A NULL placement is not "harmless metadata" — it could belong to any cluster
// this server protects. Global-only is the honest answer.
func (s veeamScope) permitsVeeamCluster(ref pgtype.UUID) bool {
	if !ref.Valid {
		return s.access.HasGlobal
	}
	clusterID, mapped := s.clusterOf[uuid.UUID(ref.Bytes)]
	if !mapped {
		return s.access.HasGlobal
	}
	return s.access.PermitsCluster(clusterID)
}

// clusterForRef is the Nexara cluster a Veeam cluster maps to, or nil.
func (s veeamScope) clusterForRef(ref pgtype.UUID) *uuid.UUID {
	if !ref.Valid {
		return nil
	}
	clusterID, mapped := s.clusterOf[uuid.UUID(ref.Bytes)]
	if !mapped {
		return nil
	}
	return &clusterID
}

// jobClusters resolves the Veeam clusters a job reached to the distinct Nexara
// clusters they map to, in a stable order. unattributable is true when the set
// is empty or one of them is unmapped: the job may then reach a cluster nobody
// can name, which only a global holder may see.
func (s veeamScope) jobClusters(refs []uuid.UUID) (clusters []uuid.UUID, unattributable bool) {
	if len(refs) == 0 {
		return nil, true
	}
	seen := map[uuid.UUID]bool{}
	for _, ref := range refs {
		clusterID, mapped := s.clusterOf[ref]
		if !mapped {
			unattributable = true
			continue
		}
		if !seen[clusterID] {
			seen[clusterID] = true
			clusters = append(clusters, clusterID)
		}
	}
	slices.SortFunc(clusters, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return clusters, unattributable
}

// permitsAnyOf reports whether the caller may see a job or run that reached
// these Veeam clusters: a global holder always, anyone else when they may see
// one of the Nexara clusters it reached. The job row and run summaries follow
// this rule — hiding a shared job from one of its clusters would hide that
// cluster's own protection status.
func (s veeamScope) permitsAnyOf(refs []uuid.UUID) bool {
	if s.access.HasGlobal {
		return true
	}
	clusters, _ := s.jobClusters(refs)
	for _, clusterID := range clusters {
		if s.access.PermitsCluster(clusterID) {
			return true
		}
	}
	return false
}

// permitsAllOf reports whether the caller may see — or, in an execute scope,
// act on — everything a job reached: every Nexara cluster it maps to, with
// nothing unattributable and, when unresolved is set, no guest the collector
// could not place. A run's log and result message follow this rule, since
// they can name any of its guests, and so does job control, since it acts on
// all of them. "All of an empty set" is never enough: that is global-only.
func (s veeamScope) permitsAllOf(refs []uuid.UUID, unresolved bool) bool {
	if s.access.HasGlobal {
		return true
	}
	clusters, unattributable := s.jobClusters(refs)
	if unattributable || unresolved || len(clusters) == 0 {
		return false
	}
	for _, clusterID := range clusters {
		if !s.access.PermitsCluster(clusterID) {
			return false
		}
	}
	return true
}

// soleCluster is the one Nexara cluster a job reached, or nil when it reached
// several, or an unattributable one. The API's cluster_id: the UI offers job
// control on that cluster's grant, and to global holders when it is nil.
func (s veeamScope) soleCluster(refs []uuid.UUID) *uuid.UUID {
	clusters, unattributable := s.jobClusters(refs)
	if unattributable || len(clusters) != 1 {
		return nil
	}
	return &clusters[0]
}

// veeamServerID reads :id without touching the database, so the permission
// check can run before the lookup.
//
// The schema declares the parameter with apischema's "uuid" format
// (internal/api/registry_veeam.go), so a malformed id is refused before the
// handler runs and a failure here means the declaration and this call
// disagree — which parseParamUUID reports as the 500 it is.
func veeamServerID(p *apischema.Params) (uuid.UUID, error) {
	return parseParamUUID(p.String("id"))
}

// scopedRefs returns the Veeam clusters a caller may see, for a query that
// filters in SQL.
//
// nil means unrestricted (a global holder). A non-nil slice — including an
// empty one — restricts to exactly those. The nil/non-nil split matters: pgx
// sends a nil slice as SQL NULL, which the query reads as "no restriction",
// while an empty non-nil slice becomes '{}' and matches nothing. Returning nil
// for a caller with no grants would lift the filter for exactly the caller who
// should see least.
func (s veeamScope) scopedRefs() []uuid.UUID {
	if s.access.HasGlobal {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(s.clusterOf))
	for ref, clusterID := range s.clusterOf {
		if s.access.PermitsCluster(clusterID) {
			ids = append(ids, ref)
		}
	}
	return ids
}

// veeamScopeFor builds the scope for one server.
//
// accessibleClusters IS the permission gate here — there is deliberately no
// requirePerm in front of it. requirePerm resolves a GLOBAL grant only, so
// putting it first would 403 every cluster-scoped Veeam viewer before the
// scoping below ever ran, and would leave permitsVeeamCluster as dead code
// that could only ever answer "yes". PBSHandler.List and TaskHandler.List take
// the same shape for the same reason.
func (h *VeeamHandler) veeamScopeFor(c fiber.Ctx, serverID uuid.UUID) (veeamScope, error) {
	return h.veeamScopeForAction(c, "view", serverID)
}

// veeamScopeForAction is veeamScopeFor for a verb other than view. Job control
// resolves "execute" through exactly the same mapping, so the two share one
// implementation rather than growing a second copy of the
// unattributable-is-global rule that could drift from it.
func (h *VeeamHandler) veeamScopeForAction(c fiber.Ctx, action string, serverID uuid.UUID) (veeamScope, error) {
	access, err := accessibleClusters(c, action, "veeam")
	if err != nil {
		return veeamScope{}, err
	}
	// No grant at all is a refusal, not an empty list: without this the
	// server lookup that follows would let an unauthorized caller probe which
	// server ids exist by telling 404 from 200.
	if !access.HasGlobal && len(access.Allowed) == 0 {
		return veeamScope{}, fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
	}
	clusterOf, err := h.veeamClusterMap(c, serverID)
	if err != nil {
		return veeamScope{}, err
	}
	return veeamScope{access: access, clusterOf: clusterOf}, nil
}

// veeamClusterMap reads which Nexara cluster each of the server's Veeam
// clusters is mapped to.
func (h *VeeamHandler) veeamClusterMap(c fiber.Ctx, serverID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	rows, err := h.queries.ListVeeamClustersByServer(c.Context(), serverID)
	if err != nil {
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to resolve Veeam clusters")
	}
	clusterOf := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, r := range rows {
		if r.ClusterID.Valid {
			clusterOf[r.ID] = uuid.UUID(r.ClusterID.Bytes)
		}
	}
	return clusterOf, nil
}

type veeamRepositoryResponse struct {
	ID            uuid.UUID `json:"id"`
	VeeamID       uuid.UUID `json:"veeam_id"`
	Name          string    `json:"name"`
	Type          string    `json:"type"`
	HostName      string    `json:"host_name"`
	Path          string    `json:"path"`
	CapacityBytes int64     `json:"capacity_bytes"`
	FreeBytes     int64     `json:"free_bytes"`
	UsedBytes     int64     `json:"used_bytes"`
	IsOnline      bool      `json:"is_online"`
	IsOutOfDate   bool      `json:"is_out_of_date"`
	LastSeenAt    time.Time `json:"last_seen_at"`
}

// ListRepositories handles GET /api/v1/veeam-servers/:id/repositories.
//
// Global scope: a repository is genuinely shared — one holds the backups of
// every cluster the server protects — so there is no cluster to scope it to.
func (h *VeeamHandler) ListRepositories(c fiber.Ctx, p *apischema.Params) error {
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	repos, err := h.queries.ListVeeamRepositoriesByServer(c.Context(), server.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam repositories")
	}

	resp := make([]veeamRepositoryResponse, len(repos))
	for i, r := range repos {
		resp[i] = veeamRepositoryResponse{
			ID:            r.ID,
			VeeamID:       r.VeeamID,
			Name:          r.Name,
			Type:          r.RepoType,
			HostName:      r.HostName,
			Path:          r.Path,
			CapacityBytes: r.CapacityBytes,
			FreeBytes:     r.FreeBytes,
			UsedBytes:     r.UsedBytes,
			IsOnline:      r.IsOnline,
			IsOutOfDate:   r.IsOutOfDate,
			LastSeenAt:    r.LastSeenAt,
		}
	}
	return RespondItems(c, resp)
}

type veeamRepositoryMetricResponse struct {
	Time          time.Time `json:"time"`
	CapacityBytes int64     `json:"capacity_bytes"`
	FreeBytes     int64     `json:"free_bytes"`
	UsedBytes     int64     `json:"used_bytes"`
}

// GetRepositoryMetrics handles
// GET /api/v1/veeam-servers/:id/repositories/:repository_id/metrics.
func (h *VeeamHandler) GetRepositoryMetrics(c fiber.Ctx, p *apischema.Params) error {
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	repositoryID, err := parseParamUUID(p.String("repository_id"))
	if err != nil {
		return err
	}

	since := time.Now().Add(-parseVeeamRange(p.String("range")))
	rows, err := h.queries.GetVeeamRepositoryMetrics(c.Context(), db.GetVeeamRepositoryMetricsParams{
		VeeamServerID:     server.ID,
		RepositoryVeeamID: repositoryID,
		Bucket:            since,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to load repository metrics")
	}

	resp := make([]veeamRepositoryMetricResponse, len(rows))
	for i, r := range rows {
		resp[i] = veeamRepositoryMetricResponse{
			Time:          r.Time,
			CapacityBytes: r.CapacityBytes,
			FreeBytes:     r.FreeBytes,
			UsedBytes:     r.UsedBytes,
		}
	}
	return RespondItems(c, resp)
}

// parseVeeamRange maps the ?range= shorthand to a lookback window, defaulting
// to 7 days. Anything unrecognised gets the default rather than an error: a
// chart with a sensible window beats a 400.
func parseVeeamRange(raw string) time.Duration {
	switch raw {
	case "24h":
		return 24 * time.Hour
	case "30d":
		return 30 * 24 * time.Hour
	case "90d":
		return 90 * 24 * time.Hour
	default:
		return 7 * 24 * time.Hour
	}
}

type veeamJobResponse struct {
	ID              uuid.UUID  `json:"id"`
	VeeamID         uuid.UUID  `json:"veeam_id"`
	Name            string     `json:"name"`
	JobType         string     `json:"job_type"`
	Workload        string     `json:"workload"`
	Description     string     `json:"description"`
	Status          string     `json:"status"`
	LastResult      string     `json:"last_result"`
	LastRun         *time.Time `json:"last_run"`
	NextRun         *time.Time `json:"next_run"`
	NextRunPolicy   string     `json:"next_run_policy"`
	RepositoryName  string     `json:"repository_name"`
	ObjectsCount    int32      `json:"objects_count"`
	ProgressPercent int32      `json:"progress_percent"`
	Bottleneck      string     `json:"bottleneck"`
	Duration        string     `json:"duration"`
	ProcessingRate  string     `json:"processing_rate"`
	ProcessedSize   int64      `json:"processed_size"`
	ReadSize        int64      `json:"read_size"`
	TransferredSize int64      `json:"transferred_size"`
	ClusterID       *uuid.UUID `json:"cluster_id"`
	LastSeenAt      time.Time  `json:"last_seen_at"`
	// RunningSessionID is the job's live run, derived from its sessions rather
	// than from Status. Status is only as fresh as the last inventory pass —
	// minutes — while a run started from Nexara exists immediately, so
	// deciding "is a run in flight" from Status alone hid the Stop button for
	// a whole interval after the operator pressed Run. Empty when no run is in
	// flight.
	RunningSessionID    string `json:"running_session_id"`
	RunningSessionState string `json:"running_session_state"`
	// LastSessionID is the job's most recent run as VEEAM reports it, refreshed
	// by the inventory pass. Stale for a job started since that pass, which is
	// why RunningSessionID exists and takes precedence — but it is the only
	// handle on the latest run of a job that is not currently running, and so
	// the one the per-guest breakdown opens for a finished job.
	LastSessionID string `json:"last_session_id"`
	// GuestsCount is how many guests the job's last finished run processed,
	// null until Nexara has counted one. ObjectsCount is Veeam's count of what
	// the job includes, where a resource pool is one.
	GuestsCount *int32 `json:"guests_count"`
}

// ListJobs handles GET /api/v1/veeam-servers/:id/jobs.
func (h *VeeamHandler) ListJobs(c fiber.Ctx, p *apischema.Params) error {
	// Authorize FIRST. Looking the server up before the permission check let
	// an unauthorized caller tell 404 from 403 and so probe which server ids
	// exist, which is the oracle veeamScopeFor's own refusal exists to close.
	serverID, err := veeamServerID(p)
	if err != nil {
		return err
	}
	scope, err := h.veeamScopeFor(c, serverID)
	if err != nil {
		return err
	}
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	jobs, err := h.queries.ListVeeamJobsByServer(c.Context(), server.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam jobs")
	}

	resp := make([]veeamJobResponse, 0, len(jobs))
	for _, j := range jobs {
		if !scope.permitsAnyOf(j.VeeamClusterRefs) {
			continue
		}
		row := veeamJobResponse{
			ID:              j.ID,
			VeeamID:         j.VeeamID,
			Name:            j.Name,
			JobType:         j.JobType,
			Workload:        j.Workload,
			Description:     j.Description,
			Status:          j.Status,
			LastResult:      j.LastResult,
			LastRun:         optionalTime(j.LastRun),
			NextRun:         optionalTime(j.NextRun),
			NextRunPolicy:   j.NextRunPolicy,
			RepositoryName:  j.RepositoryName,
			ObjectsCount:    j.ObjectsCount,
			ProgressPercent: j.ProgressPercent,
			Bottleneck:      j.Bottleneck,
			Duration:        j.Duration,
			ProcessingRate:  j.ProcessingRate,
			ProcessedSize:   j.ProcessedSize,
			ReadSize:        j.ReadSize,
			TransferredSize: j.TransferredSize,
			LastSeenAt:      j.LastSeenAt,
			// Bounded like every other upstream string: the state comes off
			// the wire from a server the operator chose.
			RunningSessionID:    j.RunningSessionID,
			RunningSessionState: auditSafe(j.RunningSessionState),
		}
		if j.GuestsCount.Valid {
			row.GuestsCount = &j.GuestsCount.Int32
		}
		if j.LastSessionID.Valid {
			row.LastSessionID = uuid.UUID(j.LastSessionID.Bytes).String()
		}
		// A job with a guest Nexara could not place has no single cluster: its
		// control is global-only, and the UI offers it on cluster_id.
		if !j.ClustersUnresolved {
			row.ClusterID = scope.soleCluster(j.VeeamClusterRefs)
		}
		resp = append(resp, row)
	}
	return RespondItems(c, resp)
}

type veeamSessionResponse struct {
	ID              uuid.UUID  `json:"id"`
	VeeamID         uuid.UUID  `json:"veeam_id"`
	Name            string     `json:"name"`
	State           string     `json:"state"`
	Result          string     `json:"result"`
	ResultMessage   string     `json:"result_message"`
	Algorithm       string     `json:"algorithm"`
	Bottleneck      string     `json:"bottleneck"`
	Duration        string     `json:"duration"`
	ProcessingRate  string     `json:"processing_rate"`
	ProcessedSize   int64      `json:"processed_size"`
	ReadSize        int64      `json:"read_size"`
	TransferredSize int64      `json:"transferred_size"`
	ProgressPercent int32      `json:"progress_percent"`
	CreationTime    time.Time  `json:"creation_time"`
	EndTime         *time.Time `json:"end_time"`
	InitiatedBy     string     `json:"initiated_by"`
	NexaraInitiated bool       `json:"nexara_initiated"`
	// NexaraStopped is true when Nexara asked the run to stop. Veeam records
	// such a run as "Failed", so this is the only thing that tells it from a
	// failure (and only for a stop made from Nexara).
	NexaraStopped bool       `json:"nexara_stopped"`
	ClusterID     *uuid.UUID `json:"cluster_id"`
	// JobVeeamID is Veeam's id of the job the run belongs to, null for a run
	// that names none: the job's History lists its runs by it.
	JobVeeamID *uuid.UUID `json:"job_veeam_id"`
}

// toVeeamSessionResponse is a stored run as the listing sends it, without the
// cluster its job maps to, which only the caller's scope knows.
func toVeeamSessionResponse(s db.ListVeeamSessionsByServerRow) veeamSessionResponse {
	row := veeamSessionResponse{
		ID:              s.ID,
		VeeamID:         s.VeeamID,
		Name:            s.Name,
		State:           s.State,
		Result:          s.Result,
		ResultMessage:   s.ResultMessage,
		Algorithm:       s.Algorithm,
		Bottleneck:      s.Bottleneck,
		Duration:        s.Duration,
		ProcessingRate:  s.ProcessingRate,
		ProcessedSize:   s.ProcessedSize,
		ReadSize:        s.ReadSize,
		TransferredSize: s.TransferredSize,
		ProgressPercent: s.ProgressPercent,
		CreationTime:    s.CreationTime,
		EndTime:         optionalTime(s.EndTime),
		InitiatedBy:     s.InitiatedBy,
		NexaraInitiated: s.NexaraInitiated,
		NexaraStopped:   s.NexaraStopped,
	}
	if s.JobVeeamID.Valid {
		jobID := uuid.UUID(s.JobVeeamID.Bytes)
		row.JobVeeamID = &jobID
	}
	return row
}

// maxVeeamSessionRows bounds one listing. Sessions accumulate at roughly one
// row per job run, so a few hundred covers weeks of history for a real
// install without handing the browser an unbounded response.
const maxVeeamSessionRows = 500

// ListSessions handles GET /api/v1/veeam-servers/:id/sessions.
func (h *VeeamHandler) ListSessions(c fiber.Ctx, p *apischema.Params) error {
	// Authorize FIRST. Looking the server up before the permission check let
	// an unauthorized caller tell 404 from 403 and so probe which server ids
	// exist, which is the oracle veeamScopeFor's own refusal exists to close.
	serverID, err := veeamServerID(p)
	if err != nil {
		return err
	}
	scope, err := h.veeamScopeFor(c, serverID)
	if err != nil {
		return err
	}
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	// One job's runs, when the caller names it (the format has made it a uuid).
	var jobID pgtype.UUID
	if raw, named := p.OptString("job_id"); named {
		parsed, parseErr := uuid.Parse(raw)
		if parseErr != nil {
			return fiber.NewError(fiber.StatusBadRequest, "job_id must be a uuid")
		}
		jobID = pgtype.UUID{Bytes: parsed, Valid: true}
	}
	sessions, err := h.queries.ListVeeamSessionsByServer(c.Context(), db.ListVeeamSessionsByServerParams{
		VeeamServerID:    server.ID,
		VeeamClusterRefs: scope.scopedRefs(),
		JobVeeamID:       jobID,
		RowLimit:         maxVeeamSessionRows,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam sessions")
	}

	resp := make([]veeamSessionResponse, 0, len(sessions))
	for _, s := range sessions {
		// The same rule the SQL filtered by, on the refs it returned: a
		// stricter check here would drop rows after the LIMIT and let a busy
		// cluster's runs crowd out a quiet one's.
		if !scope.permitsAnyOf(s.VeeamClusterRefs) {
			continue
		}
		row := toVeeamSessionResponse(s)
		if !s.JobClustersUnresolved {
			row.ClusterID = scope.soleCluster(s.VeeamClusterRefs)
		}
		// Veeam's message can name the guests that failed. A caller who
		// cannot see every cluster the run's job reached gets the run, not
		// the names in it.
		if !scope.permitsAllOf(s.VeeamClusterRefs, s.JobClustersUnresolved) {
			row.ResultMessage = ""
		}
		resp = append(resp, row)
	}
	return RespondItems(c, resp)
}

type veeamBackupObjectResponse struct {
	ID                 uuid.UUID  `json:"id"`
	VeeamObjectID      uuid.UUID  `json:"veeam_object_id"`
	SmbiosUUID         string     `json:"smbios_uuid"`
	Name               string     `json:"name"`
	ObjectType         string     `json:"object_type"`
	RestorePointsCount int32      `json:"restore_points_count"`
	SizeBytes          int64      `json:"size_bytes"`
	LastRunFailed      bool       `json:"last_run_failed"`
	ClusterID          *uuid.UUID `json:"cluster_id"`
	LastSeenAt         time.Time  `json:"last_seen_at"`
}

// ListBackupObjects handles GET /api/v1/veeam-servers/:id/backup-objects.
//
// One row per guest — the collector folds Veeam's (guest × backup) listing.
// Two rows can still share a NAME without being the same guest: that is a
// rebuilt guest whose replacement reused its name, and telling them apart is
// exactly what the SMBIOS uuid is for.
func (h *VeeamHandler) ListBackupObjects(c fiber.Ctx, p *apischema.Params) error {
	// Authorize FIRST. Looking the server up before the permission check let
	// an unauthorized caller tell 404 from 403 and so probe which server ids
	// exist, which is the oracle veeamScopeFor's own refusal exists to close.
	serverID, err := veeamServerID(p)
	if err != nil {
		return err
	}
	scope, err := h.veeamScopeFor(c, serverID)
	if err != nil {
		return err
	}
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	objects, err := h.queries.ListVeeamBackupObjectsByServer(c.Context(), server.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list Veeam backup objects")
	}

	resp := make([]veeamBackupObjectResponse, 0, len(objects))
	for _, o := range objects {
		if !scope.permitsVeeamCluster(o.VeeamClusterRef) {
			continue
		}
		row := veeamBackupObjectResponse{
			ID:                 o.ID,
			VeeamObjectID:      o.VeeamObjectID,
			SmbiosUUID:         o.SmbiosUuid,
			Name:               o.Name,
			ObjectType:         o.ObjectType,
			RestorePointsCount: o.RestorePointsCount,
			SizeBytes:          o.SizeBytes,
			LastRunFailed:      o.LastRunFailed,
			LastSeenAt:         o.LastSeenAt,
			ClusterID:          scope.clusterForRef(o.VeeamClusterRef),
		}
		resp = append(resp, row)
	}
	return RespondItems(c, resp)
}

type veeamRestorePointResponse struct {
	ID            uuid.UUID `json:"id"`
	VeeamID       uuid.UUID `json:"veeam_id"`
	Name          string    `json:"name"`
	PointType     string    `json:"point_type"`
	MalwareStatus string    `json:"malware_status"`
	GuestOSFamily string    `json:"guest_os_family"`
	CreationTime  time.Time `json:"creation_time"`
	SizeBytes     int64     `json:"size_bytes"`
	SupportsFLR   bool      `json:"supports_flr"`
}

// ListRestorePoints handles
// GET /api/v1/veeam-servers/:id/backup-objects/:object_id/restore-points.
//
// Scoped through the parent object, so a caller who cannot see the guest
// cannot enumerate its recovery history either.
func (h *VeeamHandler) ListRestorePoints(c fiber.Ctx, p *apischema.Params) error {
	// Authorize FIRST. Looking the server up before the permission check let
	// an unauthorized caller tell 404 from 403 and so probe which server ids
	// exist, which is the oracle veeamScopeFor's own refusal exists to close.
	serverID, err := veeamServerID(p)
	if err != nil {
		return err
	}
	scope, err := h.veeamScopeFor(c, serverID)
	if err != nil {
		return err
	}
	server, err := h.fetch(c, p)
	if err != nil {
		return err
	}

	objectID, err := parseParamUUID(p.String("object_id"))
	if err != nil {
		return err
	}

	objects, err := h.queries.ListVeeamBackupObjectsByServer(c.Context(), server.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to resolve the backup object")
	}

	var parent *db.VeeamBackupObject
	for i := range objects {
		if objects[i].ID == objectID {
			parent = &objects[i]
			break
		}
	}
	if parent == nil {
		return fiber.NewError(fiber.StatusNotFound, "Backup object not found")
	}
	// 404 rather than 403 for a caller who may not see it: distinguishing the
	// two would confirm the guest exists on a cluster they have no access to.
	if !scope.permitsVeeamCluster(parent.VeeamClusterRef) {
		return fiber.NewError(fiber.StatusNotFound, "Backup object not found")
	}

	points, err := h.queries.ListVeeamRestorePointsByObject(c.Context(), parent.ID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list restore points")
	}

	resp := make([]veeamRestorePointResponse, len(points))
	// `point` rather than the `p` this loop used to bind: p is the request's
	// parameters now, and shadowing it would give one letter two meanings.
	for i, point := range points {
		resp[i] = veeamRestorePointResponse{
			ID:            point.ID,
			VeeamID:       point.VeeamID,
			Name:          point.Name,
			PointType:     point.PointType,
			MalwareStatus: point.MalwareStatus,
			GuestOSFamily: point.GuestOsFamily,
			CreationTime:  point.CreationTime,
			SizeBytes:     point.SizeBytes,
			SupportsFLR:   point.SupportsFlr,
		}
	}
	return RespondItems(c, resp)
}

// optionalTime unwraps a nullable timestamp into a pointer, so an absent value
// serializes as JSON null rather than as the year 1 — "never ran" and "ran at
// 0001-01-01" read very differently in a UI.
func optionalTime(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	t := ts.Time
	return &t
}
