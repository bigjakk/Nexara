package handlers

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/redact"
	"github.com/bigjakk/nexara/internal/reports"
	"github.com/bigjakk/nexara/internal/safeconv"
	proxsyslog "github.com/bigjakk/nexara/internal/syslog"
)

// All nine routes are declared in internal/api/registry_audit.go, which states
// their permission and their parameters: Advisory on the three enumerating
// reads (nothing gates them — the SQL scope IS the authorization), a global
// Check on the two lookups and the three syslog routes, and a cluster-scoped
// Check on the per-cluster listing.
//
// reservedSettingVisibility below is NOT part of any of those shapes, and that
// is deliberate: it is a per-row REDACTION of the details blob, not a gate — the
// row is still returned, and who changed which setting is still visible. It
// exists because view:audit is a default Viewer grant and a syslog_forwarding
// entry names the collector the audit stream is sent to.

// AuditHandler handles audit log endpoints.
type AuditHandler struct {
	queries  *db.Queries
	eventPub *events.Publisher
}

// NewAuditHandler creates a new audit handler.
func NewAuditHandler(queries *db.Queries, eventPub *events.Publisher) *AuditHandler {
	return &AuditHandler{queries: queries, eventPub: eventPub}
}

type auditLogResponse struct {
	ID              uuid.UUID  `json:"id"`
	ClusterID       *string    `json:"cluster_id"`
	UserID          *uuid.UUID `json:"user_id"`
	ResourceType    string     `json:"resource_type"`
	ResourceID      string     `json:"resource_id"`
	Action          string     `json:"action"`
	Details         string     `json:"details"`
	CreatedAt       string     `json:"created_at"`
	Source          string     `json:"source"`
	UserEmail       string     `json:"user_email"`
	UserDisplayName string     `json:"user_display_name"`
	// UserRemoved is true when the account that made the entry has been deleted: user_email
	// and user_display_name are what they were then.
	UserRemoved bool `json:"user_removed"`
	targetUser
	// ClusterName is the cluster's name: the one it had when it was removed, once
	// the cluster is gone. Empty for an entry that has no cluster, or whose
	// cluster's name was not kept.
	ClusterName string `json:"cluster_name"`
	// ClusterRemoved is true when the entry names a cluster that no longer
	// exists. Its cluster_id is still the id the entry was written with, and
	// saying "removed" in words is the client's to write.
	ClusterRemoved bool   `json:"cluster_removed"`
	ResourceVMID   int32  `json:"resource_vmid"`
	ResourceName   string `json:"resource_name"`
	// Server-authoritative task status, populated only for entries backed by a
	// task_history row (Nexara-dispatched tasks). nil for non-task or external
	// entries — the client falls back to the entry's own details for those.
	TaskStatus     *string  `json:"task_status,omitempty"`
	TaskExitStatus *string  `json:"task_exit_status,omitempty"`
	TaskProgress   *float64 `json:"task_progress,omitempty"`
	// RecordedTaskSource, on the feed only, is a filing's (task_recorded) task's
	// source: "filed" until whoever ran the task takes the row over.
	RecordedTaskSource string `json:"recorded_task_source,omitempty"`
}

// reservedSettingVisibility resolves, once per request, which reserved setting
// keys this caller may see the details of: those whose owning endpoint they
// could have read the setting from directly.
//
// It is the read half of the reservation in settings.go. An entry about a
// reserved key carries that key's value — the syslog forwarding entries name
// the collector the audit stream is sent to, and whether its transport is
// verified — while view:audit belongs to the default Viewer role and every
// audit read here serves cluster-less rows to anyone holding it globally.
// Without this, recording the change would hand a Viewer the value that
// GET /api/v1/settings/<key> refuses them.
func reservedSettingVisibility(c fiber.Ctx) (map[string]bool, error) {
	visible := make(map[string]bool, len(reservedGlobalSettings))
	for key, owner := range reservedGlobalSettings {
		allowed, err := hasGlobalPerm(c, owner.Action, owner.Resource)
		if err != nil {
			return nil, err
		}
		visible[key] = allowed
	}
	// manage:backup per cluster, for the path of a file restore download. Only the
	// clusters that hold it are keyed, so hiddenSettingKeys never lists them.
	manage, err := accessibleClusters(c, "manage", "backup")
	if err != nil {
		return nil, err
	}
	if manage.HasGlobal {
		visible[backupManageKey(pgtype.UUID{})] = true
	}
	for id := range manage.Allowed {
		visible[backupManageKey(pgtype.UUID{Bytes: id, Valid: true})] = true
	}
	return visible, nil
}

// hiddenSettingKeys lists the reserved setting keys whose details visible
// withholds, for the severity filter in SQL: it must not read details the
// caller is shown only redacted, or the filter would tell what they hold.
// Sorted, so one caller's requests send the same argument.
func hiddenSettingKeys(visible map[string]bool) []string {
	hidden := make([]string, 0, len(visible))
	for key, ok := range visible {
		if !ok {
			hidden = append(hidden, key)
		}
	}
	slices.Sort(hidden)
	return hidden
}

// auditDetailsFor returns the details a caller may see for one audit row.
//
// Redacted rather than dropped: who changed which setting, and when, is the
// part of the record every view:audit holder is entitled to — it is the value
// alone that is owned. The replacement names the permission to ask for, so a
// reader can tell a redaction from an entry that carried nothing.
func auditDetailsFor(resourceType, resourceID, action string, cluster pgtype.UUID, details string, visible map[string]bool) string {
	if action == fileDownloadAuditAction && !visible[backupManageKey(cluster)] && !visible[backupManageKey(pgtype.UUID{})] {
		return redactFileDownloadPath(details)
	}
	if !auditDetailsRedacted(resourceType, resourceID, visible) {
		return details
	}
	owner := reservedGlobalSettings[resourceID]
	// The interpolated halves come from reservedGlobalSettings, a table of
	// literals, never from the request — so this needs no escaping.
	return `{"redacted":true,"requires":"` + owner.Action + `:` + owner.Resource + `"}`
}

// fileDownloadAuditAction is the audit action of a file restore download, whose
// details name a path inside a backup: what only a caller who may manage the
// cluster's backups reads (a backup can hold anything its guest held).
const fileDownloadAuditAction = "file_restore_download"

// backupManageKey is the key of visible that says the caller holds manage:backup
// on a row's cluster, or everywhere for the zero UUID. Only a true value is stored.
func backupManageKey(cluster pgtype.UUID) string {
	if !cluster.Valid {
		return "manage:backup@*"
	}
	return "manage:backup@" + uuid.UUID(cluster.Bytes).String()
}

// redactFileDownloadPath replaces the path of a file restore download's details
// with the permission that shows it; the rest of the row stays.
func redactFileDownloadPath(details string) string {
	var d map[string]any
	if json.Unmarshal([]byte(details), &d) != nil {
		return `{"redacted":true,"requires":"manage:backup"}`
	}
	if _, ok := d["path"]; ok {
		d["path"] = "redacted: requires manage:backup"
	}
	out, err := json.Marshal(d)
	if err != nil {
		return `{"redacted":true,"requires":"manage:backup"}`
	}
	return string(out)
}

// auditDetailsRedacted reports whether this row's details are withheld from the
// caller. Split out of auditDetailsFor because resource_vmid / resource_name are
// now DERIVED from details in SQL (queries/audit_log.sql), so they have to
// answer to the same rule — otherwise the redaction withholds the blob while a
// sibling column hands back a value lifted straight out of it, and
// TestGuard_AuditReadPathsRedact cannot see it because the extraction happens
// in SQL rather than through a Go .Details read.
func auditDetailsRedacted(resourceType, resourceID string, visible map[string]bool) bool {
	if resourceType != settingResourceType || visible[resourceID] {
		return false
	}
	_, reserved := reservedGlobalSettings[resourceID]
	return reserved
}

// auditGuestIdentity applies the details redaction to the two guest fields
// derived from details. Every path that emits them — the two response mappers,
// the CSV export and the syslog export — goes through it.
func auditGuestIdentity(resourceType, resourceID, name string, vmid int32, visible map[string]bool) (guestName string, guestVMID int32) {
	if auditDetailsRedacted(resourceType, resourceID, visible) {
		return "", 0
	}
	return name, vmid
}

func toAdvancedAuditResponse(a db.ListAuditLogAdvancedRow, visible map[string]bool) auditLogResponse {
	resp := auditLogResponse{
		ID:              a.ID,
		ResourceType:    a.ResourceType,
		ResourceID:      a.ResourceID,
		Action:          a.Action,
		Details:         auditDetailsFor(a.ResourceType, a.ResourceID, a.Action, a.ClusterID, string(a.Details), visible),
		CreatedAt:       a.CreatedAt.Format(time.RFC3339Nano),
		Source:          a.Source,
		UserEmail:       a.UserEmail,
		UserDisplayName: a.UserDisplayName,
		UserRemoved:     a.UserRemoved,
		ClusterName:     a.ClusterName,
		ClusterRemoved:  a.ClusterRemoved,
		ResourceVMID:    a.ResourceVmid,
		ResourceName:    a.ResourceName,
	}
	resp.ResourceName, resp.ResourceVMID = auditGuestIdentity(a.ResourceType, a.ResourceID, a.ResourceName, a.ResourceVmid, visible)
	if a.UserID.Valid {
		u := uuid.UUID(a.UserID.Bytes)
		resp.UserID = &u
	}
	resp.id = targetUserID(a.UserID, resp.Details)
	if a.ClusterID.Valid {
		s := uuid.UUID(a.ClusterID.Bytes).String()
		resp.ClusterID = &s
	}
	return resp
}

// auditClusterLabel is how the text exports (CSV, syslog) name an entry's cluster:
// the name, followed by "(removed)" once the cluster is gone, and "(removed cluster)"
// when its name was not kept. The JSON forms carry the bare name and the flag, and the
// client writes the words.
func auditClusterLabel(name string, removed bool) string {
	switch {
	case !removed:
		return name
	case name == "":
		return "(removed cluster)"
	}
	return name + " (removed)"
}

// auditUserLabel is how the text exports name the account that made an entry, as
// auditClusterLabel does its cluster. Entries of accounts deleted before Nexara kept their
// names (000194) have none.
func auditUserLabel(a db.ListAuditLogAdvancedRow) string {
	switch name := cmp.Or(a.UserDisplayName, a.UserEmail); {
	case name == "":
		return "(deleted user)"
	case a.UserRemoved:
		return name + " (deleted)"
	default:
		return name
	}
}

// parseAuditFilters extracts all filter params from the request query string
// and stamps the caller's view:audit cluster scope onto both param structs.
//
// The scope is applied here, in the one place both structs are built, rather
// than left to each caller: List and Export share this function, and params
// that left it unscoped are the bug being fixed — a Total counting every
// cluster's entries, and an export silently trimmed to whatever survived a
// global LIMIT. Stamped before any parse can fail, so no return path — error
// or not — hands back a struct that would read across clusters.
//
// query is false when the caller holds no view:audit grant anywhere. The
// params are correct regardless ('{}' matches nothing); the flag only lets the
// caller skip a round-trip that could not come back with a row.
// The CLUSTER filter is deliberately NOT read here, even though it is one of
// the filters: the per-cluster listing does not declare it — see
// auditFilterClusterParam in internal/api/registry_audit.go for why — and
// apischema's accessors panic on an undeclared key. The two instance-wide reads
// apply it themselves, right after the access check that makes it safe.
func (h *AuditHandler) parseAuditFilters(p *apischema.Params, access clusterAccess) (listP db.ListAuditLogAdvancedParams, countP db.CountAuditLogAdvancedParams, query bool, err error) {
	query = applyAuditListScope(access, &listP, &countP)
	// The declaration bounds limit to 1..200 and offset to >= 0, which is what
	// the hand-written clamps did — except that a value outside the range is
	// now refused by name rather than silently replaced.
	listP.Limit = safeconv.Int32(int(p.Int("limit")))
	listP.Offset = safeconv.Int32(int(p.Int("offset")))

	// Every filter below applies only when it is NON-EMPTY. An empty one is the
	// "no filter" it was before the registry, when each was read `if x != ""`
	// — not a value to match, which for the text filters would have been an
	// `= ''` that finds nothing, and not a time, a uuid or a VMID list to parse.
	if rt := p.String("resource_type"); rt != "" {
		v := pgtype.Text{String: rt, Valid: true}
		listP.ResourceType = v
		countP.ResourceType = v
	}

	if uid := p.String("user_id"); uid != "" {
		parsed, parseErr := parseParamUUID(uid)
		if parseErr != nil {
			return listP, countP, query, parseErr
		}
		v := pgtype.UUID{Bytes: parsed, Valid: true}
		listP.UserID = v
		countP.UserID = v
	}

	if a := p.String("action"); a != "" {
		v := pgtype.Text{String: a, Valid: true}
		listP.Action = v
		countP.Action = v
	}

	if src := p.String("source"); src != "" {
		v := pgtype.Text{String: src, Valid: true}
		listP.Source = v
		countP.Source = v
	}

	// The same three severities the SPA's rows are marked with; empty is no filter.
	if sev := p.String("severity"); sev != "" {
		v := pgtype.Text{String: sev, Valid: true}
		listP.Severity = v
		countP.Severity = v
	}

	if st := p.String("start_time"); st != "" {
		t, parseErr := time.Parse(time.RFC3339, st)
		if parseErr != nil {
			return listP, countP, query, fiber.NewError(fiber.StatusBadRequest, "Invalid start_time (use RFC3339)")
		}
		v := pgtype.Timestamptz{Time: t, Valid: true}
		listP.StartTime = v
		countP.StartTime = v
	}

	if et := p.String("end_time"); et != "" {
		t, parseErr := time.Parse(time.RFC3339, et)
		if parseErr != nil {
			return listP, countP, query, fiber.NewError(fiber.StatusBadRequest, "Invalid end_time (use RFC3339)")
		}
		v := pgtype.Timestamptz{Time: t, Valid: true}
		listP.EndTime = v
		countP.EndTime = v
	}

	// Per-guest filter over the denormalized audit_log.vmid (000084). Shares
	// parseVmidsParam — and therefore the bound on list length — with the
	// identically-named filter on /tasks.
	if raw := p.String("vmids"); raw != "" {
		vmids, vmidErr := parseVmidsParam(raw)
		if vmidErr != nil {
			return listP, countP, query, fiber.NewError(fiber.StatusBadRequest, "Invalid vmids filter")
		}
		listP.Vmids = vmids
		countP.Vmids = vmids
	}

	return listP, countP, query, nil
}

// auditClusterFilter resolves the optional ?cluster_id= on the two
// instance-wide reads and refuses one the caller may not see. An absent or
// EMPTY filter comes back as the invalid zero UUID, which reaches SQL as "no
// cluster filter": the empty value is the "no filter" it was before the
// registry, never a cluster to authorize, so the caller reads every cluster
// they can see exactly as when they send nothing.
//
// Refusing rather than silently emptying is the point: a filter on a cluster
// the caller has no view:audit on would otherwise come back as an empty page,
// which reads as "nothing happened there" rather than as "you cannot see that".
//
// It returns the value rather than stamping the two params structs, and that
// shape is deliberate: TestGuard_ScopedParamsCarryClusterScope requires any
// function handed a scoped params struct by pointer to set
// AccessibleClusterIds on it, and this one has no business doing that — the
// SCOPE is parseAuditFilters', and a second function that touches these structs
// without stamping it is exactly the shape the guard exists to refuse.
func auditClusterFilter(p *apischema.Params, access clusterAccess) (pgtype.UUID, error) {
	cid := p.String("filter_cluster_id")
	if cid == "" {
		return pgtype.UUID{}, nil
	}
	parsed, err := parseParamUUID(cid)
	if err != nil {
		return pgtype.UUID{}, err
	}
	if !access.PermitsCluster(parsed) {
		return pgtype.UUID{}, fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
	}
	return pgtype.UUID{Bytes: parsed, Valid: true}, nil
}

// applyAuditListScope stamps the caller's view:audit scope onto BOTH the list
// and the count params. Taking the two together is the whole point: a Total
// computed under a wider scope than the Items is precisely the leak this fixes
// — it counted every cluster's entries and paginated over them — and unlike a
// row, a number no per-row guard can repair.
//
// NULL-cluster rows are global entries (settings changes, logins); see the note
// on ListAuditLogAdvanced in queries/audit_log.sql for why the clause excludes
// them from a scoped caller without a predicate of its own.
func applyAuditListScope(access clusterAccess, listP *db.ListAuditLogAdvancedParams, countP *db.CountAuditLogAdvancedParams) bool {
	ids, query := clusterScopeFilter(access)
	listP.AccessibleClusterIds = ids
	countP.AccessibleClusterIds = ids
	return query
}

// List handles GET /api/v1/audit-log.
func (h *AuditHandler) List(c fiber.Ctx, p *apischema.Params) error {
	access, err := accessibleClusters(c, "view", "audit")
	if err != nil {
		return err
	}

	listP, countP, query, err := h.parseAuditFilters(p, access)
	if err != nil {
		return err
	}
	filter, err := auditClusterFilter(p, access)
	if err != nil {
		return err
	}
	listP.ClusterID, countP.ClusterID = filter, filter

	visible, err := reservedSettingVisibility(c)
	if err != nil {
		return err
	}
	hidden := hiddenSettingKeys(visible)
	listP.HiddenSettingKeys, countP.HiddenSettingKeys = hidden, hidden

	if !query {
		return RespondList(c, []auditLogResponse{}, 0)
	}

	items, err := h.queries.ListAuditLogAdvanced(c.Context(), listP)
	if err != nil {
		return InternalError(err, "Failed to list audit log")
	}

	total, err := h.queries.CountAuditLogAdvanced(c.Context(), countP)
	if err != nil {
		return InternalError(err, "Failed to count audit log")
	}

	resp := make([]auditLogResponse, 0, len(items))
	for _, a := range items {
		// Defense-in-depth: the SQL scope above already restricts rows to the
		// caller's clusters, and excludes the NULL-cluster global entries from
		// anyone without global view:audit. Kept so a future edit to the query
		// cannot silently reopen either leak.
		if a.ClusterID.Valid {
			if !access.PermitsCluster(uuid.UUID(a.ClusterID.Bytes)) {
				continue
			}
		} else if !access.HasGlobal {
			continue
		}
		resp = append(resp, toAdvancedAuditResponse(a, visible))
	}
	if err := h.addTaskOutcomes(c.Context(), resp); err != nil {
		return err
	}
	attachTargetUsers(c.Context(), c, h.queries, resp, auditTarget)

	return RespondList(c, resp, total)
}

// ListRecent handles GET /api/v1/audit-log/recent — returns the 50 most recent
// entries that are not routine, and the older task entries ListRecentAuditLogEnriched
// keeps with them.
func (h *AuditHandler) ListRecent(c fiber.Ctx, _ *apischema.Params) error {
	access, err := accessibleClusters(c, "view", "audit")
	if err != nil {
		return err
	}

	// Scoped in SQL rather than trimmed afterwards: LIMIT 50 over every
	// cluster's entries, trimmed after, hands a cluster-scoped user whatever
	// survives of the newest 50 global rows — usually a near-empty feed.
	scope, query := clusterScopeFilter(access)
	var items []db.ListRecentAuditLogEnrichedRow
	if query {
		items, err = h.queries.ListRecentAuditLogEnriched(c.Context(), scope)
		if err != nil {
			return InternalError(err, "Failed to list recent activity")
		}
	}

	visible, err := reservedSettingVisibility(c)
	if err != nil {
		return err
	}

	resp := make([]auditLogResponse, 0, len(items))
	for _, a := range items {
		// Defense-in-depth, as in List.
		if a.ClusterID.Valid {
			if !access.PermitsCluster(uuid.UUID(a.ClusterID.Bytes)) {
				continue
			}
		} else if !access.HasGlobal {
			continue
		}
		resp = append(resp, toRecentAuditResponse(a, visible))
	}
	attachTargetUsers(c.Context(), c, h.queries, resp, auditTarget)

	return RespondItems(c, resp)
}

func toRecentAuditResponse(a db.ListRecentAuditLogEnrichedRow, visible map[string]bool) auditLogResponse {
	resp := auditLogResponse{
		ID:              a.ID,
		ResourceType:    a.ResourceType,
		ResourceID:      a.ResourceID,
		Action:          a.Action,
		Details:         auditDetailsFor(a.ResourceType, a.ResourceID, a.Action, a.ClusterID, string(a.Details), visible),
		CreatedAt:       a.CreatedAt.Format(time.RFC3339Nano),
		Source:          a.Source,
		UserEmail:       a.UserEmail,
		UserDisplayName: a.UserDisplayName,
		UserRemoved:     a.UserRemoved,
		ClusterName:     a.ClusterName,
		ClusterRemoved:  a.ClusterRemoved,
		ResourceVMID:    a.ResourceVmid,
		ResourceName:    a.ResourceName,

		RecordedTaskSource: a.RecordedTaskSource,
	}
	resp.ResourceName, resp.ResourceVMID = auditGuestIdentity(a.ResourceType, a.ResourceID, a.ResourceName, a.ResourceVmid, visible)
	if a.UserID.Valid {
		u := uuid.UUID(a.UserID.Bytes)
		resp.UserID = &u
	}
	resp.id = targetUserID(a.UserID, resp.Details)
	if a.ClusterID.Valid {
		s := uuid.UUID(a.ClusterID.Bytes).String()
		resp.ClusterID = &s
	}
	// task_status is "" when no task_history row matched the entry's upid.
	if a.TaskStatus != "" {
		ts := a.TaskStatus
		es := redact.Text(a.TaskExitStatus)
		resp.TaskStatus = &ts
		resp.TaskExitStatus = &es
	}
	if a.TaskProgress.Valid {
		p := a.TaskProgress.Float64
		resp.TaskProgress = &p
	}
	return resp
}

// ListByCluster handles GET /api/v1/clusters/:cluster_id/audit-log.
func (h *AuditHandler) ListByCluster(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if err := requireCluster(c.Context(), h.queries, clusterID); err != nil {
		return err
	}

	// Scoped too, though the declared gate has already authorized this
	// exact cluster and the ClusterID filter pins the result set to it. The
	// stamp is a no-op against either of those — a global caller scopes to nil,
	// and a cluster-scoped one to a set containing the very cluster being
	// filtered on (rbac.go: a global grant satisfies a cluster check, so
	// passing requireClusterPerm implies one or the other). It is here so this
	// endpoint is not the one audit read whose safety rests on a single lock in
	// a query the other three now share.
	access, err := accessibleClusters(c, "view", "audit")
	if err != nil {
		return err
	}

	// The same parser the global route uses, so both audit routes accept the
	// same filters (?vmids=, ?action=, ?start_time=, …) and bound limit/offset
	// identically. The path's cluster is stamped after parsing; a ?cluster_id=
	// of its own is not accepted here at all — see auditFilterClusterParam in
	// internal/api/registry_audit.go — so there is nothing left to overwrite.
	listP, countP, query, err := h.parseAuditFilters(p, access)
	if err != nil {
		return err
	}
	cid := pgtype.UUID{Bytes: clusterID, Valid: true}
	listP.ClusterID, countP.ClusterID = cid, cid

	// A reserved setting key is global, so its entries carry no cluster_id and
	// this cluster-filtered query cannot return one. Applied anyway, so that
	// every path over these rows answers to one rule rather than to a property
	// of the current WHERE clause.
	visible, err := reservedSettingVisibility(c)
	if err != nil {
		return err
	}
	hidden := hiddenSettingKeys(visible)
	listP.HiddenSettingKeys, countP.HiddenSettingKeys = hidden, hidden

	var items []db.ListAuditLogAdvancedRow
	var total int64
	if query {
		items, err = h.queries.ListAuditLogAdvanced(c.Context(), listP)
		if err != nil {
			return InternalError(err, "Failed to list audit log")
		}
		// Counted under the same filters and the same scope as the page, so a
		// caller can tell a full page from a truncated one — which a bare array
		// with no total could not express at all.
		total, err = h.queries.CountAuditLogAdvanced(c.Context(), countP)
		if err != nil {
			return InternalError(err, "Failed to list audit log")
		}
	}

	resp := make([]auditLogResponse, 0, len(items))
	for _, a := range items {
		// Defense-in-depth, as in List. Cannot drop a row today — every row
		// carries the one authorized cluster_id — which is the point: the four
		// audit reads now answer to the same rule, so none of them is the one
		// that quietly stops checking.
		if a.ClusterID.Valid {
			if !access.PermitsCluster(uuid.UUID(a.ClusterID.Bytes)) {
				continue
			}
		} else if !access.HasGlobal {
			continue
		}
		resp = append(resp, toAdvancedAuditResponse(a, visible))
	}
	if err := h.addTaskOutcomes(c.Context(), resp); err != nil {
		return err
	}
	attachTargetUsers(c.Context(), c, h.queries, resp, auditTarget)

	return RespondList(c, resp, total)
}

// addTaskOutcomes sets the task status of each entry on the page that carries
// a UPID, read for the page's own ids (ListAuditTaskOutcomes), as the activity
// feed carries it. The exit status is Proxmox's text, its URLs cut as the task
// status route cuts them.
func (h *AuditHandler) addTaskOutcomes(ctx context.Context, resp []auditLogResponse) error {
	if len(resp) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(resp))
	for i := range resp {
		ids[i] = resp[i].ID
	}
	outcomes, err := h.queries.ListAuditTaskOutcomes(ctx, ids)
	if err != nil {
		return InternalError(err, "Failed to list audit log")
	}
	byID := make(map[uuid.UUID]db.ListAuditTaskOutcomesRow, len(outcomes))
	for _, o := range outcomes {
		byID[o.ID] = o
	}
	for i := range resp {
		if o, ok := byID[resp[i].ID]; ok {
			status, exit := o.TaskStatus, redact.Text(o.TaskExitStatus)
			resp[i].TaskStatus, resp[i].TaskExitStatus = &status, &exit
		}
	}
	return nil
}

// ListActions handles GET /api/v1/audit-log/actions — returns distinct action values.
func (h *AuditHandler) ListActions(c fiber.Ctx, _ *apischema.Params) error {
	actions, err := h.queries.ListDistinctAuditActions(c.Context())
	if err != nil {
		return InternalError(err, "Failed to list actions")
	}

	return RespondItems(c, actions)
}

// ListUsers handles GET /api/v1/audit-log/users — returns distinct users in audit log.
func (h *AuditHandler) ListUsers(c fiber.Ctx, _ *apischema.Params) error {
	users, err := h.queries.ListDistinctAuditUsers(c.Context())
	if err != nil {
		return InternalError(err, "Failed to list users")
	}

	type userRef struct {
		ID          uuid.UUID `json:"id"`
		Email       string    `json:"email"`
		DisplayName string    `json:"display_name"`
		Removed     bool      `json:"removed"` // the account has been deleted since
	}
	resp := make([]userRef, len(users))
	for i, u := range users {
		resp[i] = userRef(u)
	}

	return RespondItems(c, resp)
}

// Export handles GET /api/v1/audit-log/export — exports audit log in CSV, JSON, or syslog format.
func (h *AuditHandler) Export(c fiber.Ctx, p *apischema.Params) error {
	access, err := accessibleClusters(c, "view", "audit")
	if err != nil {
		return err
	}

	// Parse same filters but override limit for export (max 10000). The scope
	// rides along on listP, and it matters more here than on a page: the
	// 10000-row cap applied over every cluster's entries and trimmed after
	// would silently drop a scoped user's accessible rows that fall beyond the
	// newest 10000 global ones, producing a short export that nothing in the
	// file marks as incomplete.
	listP, countP, query, err := h.parseAuditFilters(p, access)
	if err != nil {
		return err
	}
	filter, err := auditClusterFilter(p, access)
	if err != nil {
		return err
	}
	listP.ClusterID, countP.ClusterID = filter, filter
	listP.Limit = exportRowCap
	listP.Offset = 0

	// An export is the same disclosure as a listing, in a file. Resolved here
	// so the severity filter and all three formats share one answer.
	visible, err := reservedSettingVisibility(c)
	if err != nil {
		return err
	}
	hidden := hiddenSettingKeys(visible)
	listP.HiddenSettingKeys, countP.HiddenSettingKeys = hidden, hidden

	var rawItems []db.ListAuditLogAdvancedRow
	var total int64
	if query {
		rawItems, err = h.queries.ListAuditLogAdvanced(c.Context(), listP)
		if err != nil {
			return InternalError(err, "Failed to list audit log for export")
		}
		// The count under the same filters and scope, so a JSON export that hit
		// exportRowCap says so in the file rather than looking complete. The
		// line-based formats have nowhere to put it; a caller who needs the
		// distinction should export JSON or narrow the time range.
		total, err = h.queries.CountAuditLogAdvanced(c.Context(), countP)
		if err != nil {
			return InternalError(err, "Failed to list audit log for export")
		}
	}

	// Defense-in-depth, as in List.
	items := make([]db.ListAuditLogAdvancedRow, 0, len(rawItems))
	for _, a := range rawItems {
		if a.ClusterID.Valid {
			if !access.PermitsCluster(uuid.UUID(a.ClusterID.Bytes)) {
				continue
			}
		} else if !access.HasGlobal {
			continue
		}
		items = append(items, a)
	}

	timestamp := time.Now().Format("20060102-150405")

	switch p.String("format") {
	case "csv":
		return h.exportCSV(c, items, timestamp, visible)
	case "syslog":
		return h.exportSyslog(c, items, timestamp, visible)
	default:
		return h.exportJSON(c, items, total, timestamp, visible)
	}
}

func (h *AuditHandler) exportJSON(c fiber.Ctx, items []db.ListAuditLogAdvancedRow, total int64, timestamp string, visible map[string]bool) error {
	resp := make([]auditLogResponse, len(items))
	for i, a := range items {
		resp[i] = toAdvancedAuditResponse(a, visible)
	}
	attachTargetUsers(c.Context(), c, h.queries, resp, auditTarget)

	c.Set("Content-Type", "application/json; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=audit-log-%s.json", timestamp))
	// Enveloped like every other collection the API returns, rather than the
	// bare array this used to be — and carrying the unclipped total, so
	// total > len(items) is the file saying it was truncated at exportRowCap.
	return RespondList(c, resp, total)
}

func (h *AuditHandler) exportCSV(c fiber.Ctx, items []db.ListAuditLogAdvancedRow, timestamp string, visible map[string]bool) error {
	c.Set("Content-Type", "text/csv; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=audit-log-%s.csv", timestamp))

	var buf strings.Builder
	w := csv.NewWriter(&buf)

	// Header row.
	_ = reports.WriteSafeCSVRow(w, []string{
		"Timestamp", "Cluster", "User", "User Email",
		"Resource Type", "Resource ID", "Resource Name", "Resource VMID",
		"Action", "Details",
	})

	for _, a := range items {
		clusterName := auditClusterLabel(a.ClusterName, a.ClusterRemoved)
		if clusterName == "" {
			clusterName = "System"
		}
		// Same rule as the details column beside them — these two are derived
		// from details in SQL, so a redacted row must not leak them here.
		resourceName, resourceVmid := auditGuestIdentity(a.ResourceType, a.ResourceID, a.ResourceName, a.ResourceVmid, visible)
		vmid := ""
		if resourceVmid > 0 {
			vmid = strconv.FormatInt(int64(resourceVmid), 10)
		}
		_ = reports.WriteSafeCSVRow(w, []string{
			a.CreatedAt.Format(time.RFC3339Nano),
			clusterName,
			auditUserLabel(a),
			a.UserEmail,
			a.ResourceType,
			a.ResourceID,
			resourceName,
			vmid,
			a.Action,
			auditDetailsFor(a.ResourceType, a.ResourceID, a.Action, a.ClusterID, string(a.Details), visible),
		})
	}

	w.Flush()
	return c.SendString(buf.String())
}

// exportRowCap bounds a single export. Rows beyond it are not returned; the
// JSON envelope's total still reports the full match count, so a truncated
// export is distinguishable from a complete one.
const exportRowCap = 10000

// exportSyslog outputs audit entries in RFC 5424 syslog format for SIEM integration.
func (h *AuditHandler) exportSyslog(c fiber.Ctx, items []db.ListAuditLogAdvancedRow, timestamp string, visible map[string]bool) error {
	c.Set("Content-Type", "text/plain; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=audit-log-%s.log", timestamp))

	var buf strings.Builder
	for _, a := range items {
		// RFC 5424: <PRI>VERSION TIMESTAMP HOSTNAME APP-NAME PROCID MSGID SD MSG
		// PRI: facility=local0 (16), severity derived from action
		severity := syslogSeverity(a.Action)
		pri := 16*8 + severity // facility local0 = 16

		clusterName := auditClusterLabel(a.ClusterName, a.ClusterRemoved)
		if clusterName == "" {
			clusterName = "system"
		}

		// Shared with the live forwarder so the two renderings cannot drift. It
		// bounds and escapes every value by the RFC 5424 SD-PARAM rules, which
		// is what stops a details blob or a resource id from opening a field,
		// closing the element or ending the record. See proxsyslog.FormatAuditSD.
		resourceName, resourceVmid := auditGuestIdentity(a.ResourceType, a.ResourceID, a.ResourceName, a.ResourceVmid, visible)
		vmid := ""
		if resourceVmid != 0 {
			vmid = strconv.FormatInt(int64(resourceVmid), 10)
		}
		sd := proxsyslog.FormatAuditSD(proxsyslog.AuditSD{
			User:         auditUserLabel(a),
			Cluster:      clusterName,
			ResourceType: a.ResourceType,
			ResourceID:   a.ResourceID,
			Action:       a.Action,
			VMID:         vmid,
			ResourceName: resourceName,
			Details:      auditDetailsFor(a.ResourceType, a.ResourceID, a.Action, a.ClusterID, string(a.Details), visible),
		})

		// One fewer "-" than before: the fields moved out of MSG into
		// STRUCTURED-DATA, which occupies that slot.
		line := fmt.Sprintf("<%d>1 %s nexara audit - - %s\n",
			pri,
			a.CreatedAt.Format(time.RFC3339Nano),
			sd,
		)
		buf.WriteString(line)
	}

	return c.SendString(buf.String())
}

// syslogSeverity maps action names to syslog severity levels.
// 6=informational, 4=warning, 3=error.
func syslogSeverity(action string) int {
	switch {
	case strings.Contains(action, "error") || strings.Contains(action, "failed") || strings.Contains(action, "fail"):
		return 3 // error
	case strings.Contains(action, "delete") || strings.Contains(action, "destroy") ||
		strings.Contains(action, "disable") || strings.Contains(action, "revoke") ||
		strings.Contains(action, "reset") || strings.Contains(action, "refused") || action == userEmailChangedAction:
		return 4 // warning
	default:
		return 6 // informational
	}
}

// --- Syslog forwarding config ---

const syslogSettingKey = "syslog_forwarding"

// The audit actions these endpoints record.
//
// Both are filed under the settings resource type with the setting key as the
// resource id: the config is a row in `settings`, and recording the probe
// against that same id means one filter over the audit log tells the whole
// story of a destination — every change, and every test that preceded it.
const (
	syslogUpdatedAction = "syslog_forwarding_updated"
	syslogTestedAction  = "syslog_forwarding_tested"
)

// Bounds on the caller-supplied strings a syslog audit detail carries: the host
// and protocol from the config itself, and the probe's error text, which wraps
// net's own message around that same host. Neither endpoint caps the host it
// accepts, so without these one request writes a body-limit-sized string into
// audit_log. They bound the size of a row, not the number of them — nothing
// rate-limits the probe.
const (
	maxSyslogAuditValueLen = 256
	maxSyslogAuditErrorLen = 512
)

// syslogAuditConfig is the part of a forwarding config that a change or a probe
// records: where the audit stream goes, over what, and whether it goes at all.
//
// It is a struct of its own rather than proxsyslog.Config, and that is the
// point. Marshalling the config itself would copy every field the forwarder
// ever grows — a TLS client key, a collector token — into a table with a wider
// read audience than the settings row, on the day the field landed and with
// nothing to catch it. Adding a field here is a deliberate act.
// TestGuard_SyslogAuditFieldsClassified fails when proxsyslog.Config gains one
// that is neither recorded here nor listed as deliberately omitted.
type syslogAuditConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Facility int    `json:"facility"`
	// Recorded because turning it on downgrades the transport carrying the
	// audit stream — the same class of change as pointing it somewhere else.
	TLSSkipVerify bool `json:"tls_skip_verify"`
}

// toSyslogAuditConfig is the single point where a forwarding config crosses
// into an audit detail, which makes it the one place the caps have to be
// applied. Every recorded config goes through here — the previous, the new, and
// a probe's target.
func toSyslogAuditConfig(cfg proxsyslog.Config) syslogAuditConfig {
	return syslogAuditConfig{
		Enabled:       cfg.Enabled,
		Host:          auditTruncate(cfg.Host, maxSyslogAuditValueLen),
		Port:          cfg.Port,
		Protocol:      auditTruncate(cfg.Protocol, maxSyslogAuditValueLen),
		Facility:      cfg.Facility,
		TLSSkipVerify: cfg.TLSSkipVerify,
	}
}

// syslogAuditDetails is what a change to the forwarding config records — enough
// to see where the audit stream used to go and where it goes now without
// reading the settings row back, which by then holds only the new value.
type syslogAuditDetails struct {
	// Previous is the config this write replaced, null when none was stored.
	// PreviousUnavailable separates that from a stored config that could not be
	// read back, so an absent "before" is never guesswork.
	Previous            *syslogAuditConfig `json:"previous"`
	PreviousUnavailable bool               `json:"previous_unavailable,omitempty"`
	New                 syslogAuditConfig  `json:"new"`
}

// syslogTestAuditDetails is what a forwarding probe records: the target as
// probed — the caller's values, with applySyslogDefaults' meaning for any it
// omitted — and what came back.
type syslogTestAuditDetails struct {
	Target  syslogAuditConfig `json:"target"`
	Success bool              `json:"success"`
	Error   string            `json:"error,omitempty"`
}

// syslogConfigFromParams reads a forwarding config out of the validated
// parameters, with applySyslogDefaults' meaning for every field left out.
//
// One reader for the store and the probe, so the two cannot drift on which
// fields they accept or on what an omitted one means — they are one config,
// declared once as syslogConfigParams (internal/api/registry_audit.go). The
// defaults are applied here, before either caller validates, because applying
// them after validation is how "0, or omitted, means the RFC 5424 default of
// 514" came to be both published and unreachable.
func syslogConfigFromParams(p *apischema.Params) proxsyslog.Config {
	cfg := proxsyslog.Config{
		Enabled:       p.Bool("enabled"),
		Host:          p.String("host"),
		Port:          int(p.Int("port")),
		Protocol:      p.String("protocol"),
		Facility:      int(p.Int("facility")),
		TLSSkipVerify: p.Bool("tls_skip_verify"),
	}
	applySyslogDefaults(&cfg)
	return cfg
}

// defaultSyslogConfig is what the endpoints report before anything has been
// saved: forwarding off, and what applySyslogDefaults makes of an empty
// config — udp, port 514, facility 16 (local0).
func defaultSyslogConfig() proxsyslog.Config {
	var cfg proxsyslog.Config
	applySyslogDefaults(&cfg)
	return cfg
}

// storedSyslogConfig reads the saved forwarding config. found is false when
// nothing has been saved yet, which is not an error — that is what
// defaultSyslogConfig is for. Anything else is an error, deliberately: a config
// that exists but cannot be read is not the same as none, and neither caller
// may treat it as such.
func (h *AuditHandler) storedSyslogConfig(c fiber.Ctx) (proxsyslog.Config, bool, error) {
	setting, err := h.queries.GetSetting(c.Context(), db.GetSettingParams{
		Key:   syslogSettingKey,
		Scope: "global",
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return proxsyslog.Config{}, false, nil
	}
	if err != nil {
		return proxsyslog.Config{}, false, fmt.Errorf("read syslog config: %w", err)
	}

	var cfg proxsyslog.Config
	if err := json.Unmarshal(setting.Value, &cfg); err != nil {
		return proxsyslog.Config{}, false, fmt.Errorf("decode syslog config: %w", err)
	}
	return cfg, true, nil
}

// previousSyslogAudit reads the config a write is about to replace, in the
// shape the audit detail records it. A nil config with unavailable false means
// nothing was ever stored; unavailable true means a stored config could not be
// read back, which the record says rather than passing off as "none".
//
// The read is its own statement, not part of the write's transaction. Two
// concurrent updates can therefore each record the value they read, and the one
// that lost the race names a "previous" that was already gone. The stored config
// is correct either way; only that field of the record is approximate, and both
// entries still show up.
func (h *AuditHandler) previousSyslogAudit(c fiber.Ctx) (prev *syslogAuditConfig, unavailable bool) {
	cfg, found, err := h.storedSyslogConfig(c)
	if err != nil {
		return nil, true
	}
	if !found {
		return nil, false
	}
	audited := toSyslogAuditConfig(cfg)
	return &audited, false
}

// syslogTestAuditError renders a failed probe for the audit detail. The message
// embeds the caller's own host and protocol, so it is bounded like any other
// caller-supplied string.
func syslogTestAuditError(err error) string {
	if err == nil {
		return ""
	}
	return auditTruncate(err.Error(), maxSyslogAuditErrorLen)
}

// GetSyslogConfig handles GET /api/v1/audit-log/syslog-config.
func (h *AuditHandler) GetSyslogConfig(c fiber.Ctx, _ *apischema.Params) error {
	cfg, found, err := h.storedSyslogConfig(c)
	if err != nil {
		// Not folded into the defaults below. Showing "disabled, udp, 514" for a
		// config that exists but could not be read invites the operator to save
		// that straight back over a live one.
		return InternalError(err, "Failed to read syslog config")
	}
	if !found {
		return c.JSON(defaultSyslogConfig())
	}

	return c.JSON(cfg)
}

// applySyslogDefaults fills in what an omitted or zero field means, as the
// declarations publish it (registry_audit.go's syslogConfigParams): an empty
// protocol is udp; port 0 is 6514 for tls, the port RFC 5425 §4.1 assigns,
// and otherwise 514 — UDP's well-known port (RFC 5426 §3.3), which TCP
// collectors conventionally reuse because RFC 6587 assigns TCP syslog none;
// and facility 0 is 16 (local0).
//
// syslogConfigFromParams applies it, so both handlers see the defaults before
// they validate. They used to apply them AFTER validating, and the checks
// refused what the defaults were about to replace: a probe, or an enabled
// config, with no port got "Port must be between 1 and 65535", and an enabled
// config with no protocol got "Protocol must be 'udp', 'tcp', or 'tls'" —
// against a published contract that made both optional. (A disabled config
// skipped those checks, so its fallbacks always ran.)
func applySyslogDefaults(cfg *proxsyslog.Config) {
	if cfg.Protocol == "" {
		cfg.Protocol = "udp"
	}
	if cfg.Port == 0 {
		cfg.Port = 514
		if strings.EqualFold(cfg.Protocol, "tls") {
			cfg.Port = 6514
		}
	}
	if cfg.Facility == 0 {
		cfg.Facility = 16
	}
}

// UpdateSyslogConfig handles PUT /api/v1/audit-log/syslog-config.
func (h *AuditHandler) UpdateSyslogConfig(c fiber.Ctx, p *apischema.Params) error {
	cfg := syslogConfigFromParams(p)

	// Validate.
	if cfg.Enabled {
		if cfg.Host == "" {
			return fiber.NewError(fiber.StatusBadRequest, "Host is required when enabled")
		}
		if cfg.Port < 1 || cfg.Port > 65535 {
			return fiber.NewError(fiber.StatusBadRequest, "Port must be between 1 and 65535")
		}
		proto := strings.ToLower(cfg.Protocol)
		if proto != "udp" && proto != "tcp" && proto != "tls" {
			return fiber.NewError(fiber.StatusBadRequest, "Protocol must be 'udp', 'tcp', or 'tls'")
		}
		cfg.Protocol = proto
	}
	if cfg.Facility < 0 || cfg.Facility > 23 {
		return fiber.NewError(fiber.StatusBadRequest, "Facility must be between 0 and 23")
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		return InternalError(err, "Failed to marshal config")
	}

	previous, previousUnavailable := h.previousSyslogAudit(c)

	_, err = h.queries.UpsertSetting(c.Context(), db.UpsertSettingParams{
		Key:   syslogSettingKey,
		Value: data,
		Scope: "global",
	})
	if err != nil {
		return InternalError(err, "Failed to save syslog config")
	}

	// Where the audit log itself is sent — and whether it is sent at all — is
	// exactly what an audit log exists to record. Redirecting the stream to
	// another collector, or setting enabled:false to stop it, is otherwise a
	// change that leaves no trace anywhere.
	//
	// Placed after the write and before the reconfigure, and both halves
	// matter. After the write, so a save the database rejected records nothing.
	// Before Configure, so the entry AuditLog forwards still travels over the
	// *outgoing* connection: the collector being redirected away from, or
	// switched off, is told so. Reconfigure first and that notice goes to the
	// new destination, or — on a disable — nowhere at all.
	details, _ := json.Marshal(syslogAuditDetails{ // strings, ints and bools — cannot fail
		Previous:            previous,
		PreviousUnavailable: previousUnavailable,
		New:                 toSyslogAuditConfig(cfg),
	})
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{},
		settingResourceType, syslogSettingKey, syslogUpdatedAction, details)

	// Reconfigure the live forwarder.
	if fwd := h.eventPub.SyslogForwarder(); fwd != nil {
		// Forward is asynchronous, so the audit entry above is only queued at
		// this point. Drain it before reconfiguring, or it races Configure and
		// usually loses — the notice would then reach the new destination, or
		// on a disable go nowhere, which is precisely what the ordering above
		// exists to prevent. Bounded so an unreachable collector delays this
		// request only, never the ones that merely wrote an audit row.
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		fwd.Flush(flushCtx)
		cancel()

		if err := fwd.Configure(cfg); err != nil {
			return c.Status(fiber.StatusOK).JSON(fiber.Map{
				"saved":   true,
				"warning": fmt.Sprintf("Config saved but forwarder failed to connect: %v", err),
			})
		}
	}

	return c.JSON(cfg)
}

// TestSyslog handles POST /api/v1/audit-log/syslog-test.
func (h *AuditHandler) TestSyslog(c fiber.Ctx, p *apischema.Params) error {
	cfg := syslogConfigFromParams(p)

	if cfg.Host == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Host is required")
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return fiber.NewError(fiber.StatusBadRequest, "Port must be between 1 and 65535")
	}

	// NewForwarder starts a sender goroutine with a 1024-slot queue that a probe
	// never uses; without the Close every probe leaked both.
	fwd := proxsyslog.NewForwarder(nil)
	defer fwd.Close()
	probeErr := fwd.Test(cfg)

	// Recorded whether or not the probe connected. This endpoint opens an
	// outbound connection to a host the caller names and writes to it, so the
	// attempt is the thing worth seeing — a refused one no less than a
	// successful one, since a run of them is how a host would be swept. The
	// outcome rides in the details rather than in the action so that both land
	// under one filter, alongside the config changes for the same key.
	details, _ := json.Marshal(syslogTestAuditDetails{ // strings, ints and bools — cannot fail
		Target:  toSyslogAuditConfig(cfg),
		Success: probeErr == nil,
		Error:   syslogTestAuditError(probeErr),
	})
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{},
		settingResourceType, syslogSettingKey, syslogTestedAction, details)

	if probeErr != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"success": false,
			"error":   probeErr.Error(),
		})
	}

	return c.JSON(fiber.Map{"success": true})
}
