package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/auditkey"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// decodeParamValue returns a path parameter URL-decoded, falling back to the
// raw text if the input is malformed. Audit logs and Proxmox SID paths both
// want the literal value (e.g. "vm:109"), not "vm%3A109" — Fiber (v3.6)
// decodes only unreserved escapes in a path, so the colon stays encoded, and
// Proxmox rejects a percent-encoded colon in an HA SID path.
//
// It takes the value the handler has already read with p.String rather than
// the context and a key: registry_paramkey_guard_test.go walks each handler
// for accessor calls whose key is a string literal, and a key passed through
// a helper is a key that guard cannot see.
func decodeParamValue(raw string) string {
	if decoded, err := url.PathUnescape(raw); err == nil {
		return decoded
	}
	return raw
}

// resolveSIDName looks up the friendly VM/CT name for a SID like "vm:109".
// Returns "" if the SID can't be parsed or the VM isn't in the inventory.
func resolveSIDName(ctx context.Context, queries *db.Queries, clusterID uuid.UUID, sid string) string {
	parts := strings.SplitN(sid, ":", 2)
	if len(parts) != 2 {
		return ""
	}
	vmid, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 32)
	if err != nil {
		return ""
	}
	vm, err := queries.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{
		ClusterID: clusterID,
		Vmid:      int32(vmid),
	})
	if err != nil {
		return ""
	}
	return vm.Name
}

// resolveResourceNames parses a comma-separated SID list (e.g. "vm:100,ct:101")
// and returns a map of sid → friendly name for those that resolve. Returns nil
// when nothing resolves so callers can omit the field from audit details.
func resolveResourceNames(ctx context.Context, queries *db.Queries, clusterID uuid.UUID, resources string) map[string]string {
	if resources == "" {
		return nil
	}
	out := make(map[string]string)
	for _, sid := range strings.Split(resources, ",") {
		sid = strings.TrimSpace(sid)
		if sid == "" {
			continue
		}
		if name := resolveSIDName(ctx, queries, clusterID, sid); name != "" {
			out[sid] = name
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// haSIDLookupTimeout bounds the work of finding out which sid a bare VMID is:
// the audit row is owed whether or not that work gets an answer.
const haSIDLookupTimeout = 5 * time.Second

// haSIDKey is the sid an HA resource is known by, for the audit row.
//
// The API takes a bare VMID as a shortcut ("109"): Proxmox resolves it to vm:109
// or ct:109 by the guest's type (PVE::HA::Config::parse_sid), and the listing, the
// other routes and the guest's History all know the resource by that spelling.
// Audited as sent, a create and a later update of one resource would file under
// two keys. A sid with a type is already the canonical one. A bare VMID is a VM
// or a container by the type of the guest in the inventory (guestType); failing
// that, by what Proxmox reports (reported), taken only if it is this VMID under
// vm: or ct: — anything else it says is not a spelling of this resource.
//
// Both are bounded by timeout. When neither answers, the sid comes back as sent
// beside the reason, so the caller can still write the row and log the miss.
func haSIDKey(ctx context.Context, timeout time.Duration, sid string,
	guestType func(context.Context, int32) (string, error), reported func(context.Context) (string, error)) (string, error) {
	if strings.Contains(sid, ":") {
		return sid, nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if vmid, ok := auditkey.BareVMID(sid); ok {
		if kind, err := guestType(ctx, vmid); err == nil {
			if typed, ok := auditkey.HASID(sid, kind); ok {
				return typed, nil
			}
		}
	}
	got, err := reported(ctx)
	if err != nil {
		return sid, err
	}
	if typed, ok := auditkey.ReportedHASID(sid, got); ok {
		return typed, nil
	}
	return sid, errors.New("the sid Proxmox reported is not this VMID's")
}

// haReportedSID is the sid Proxmox gives the HA resource asked for as sid.
func haReportedSID(pxClient *proxmox.Client, sid string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		res, err := pxClient.GetHAResource(ctx, sid)
		if err != nil {
			return "", err
		}
		return res.SID, nil
	}
}

// haListed picks, from an HA list (/cluster/ha/resources, groups or rules), the
// item whose key is id: for a resource's sid, a bare VMID matching the vm: or
// ct: sid Proxmox gives it, as the API takes one.
func haListed(key, id string) func(map[string]json.RawMessage) bool {
	_, numErr := strconv.ParseUint(id, 10, 32)
	return func(item map[string]json.RawMessage) bool {
		var got string
		_ = json.Unmarshal(item[key], &got)
		return got == id || key == "sid" && numErr == nil && (got == "vm:"+id || got == "ct:"+id)
	}
}

// findHARule looks up the rule matching name in the cluster's rule list. Used
// by the delete handler to snapshot a rule before removing it.
//
// Three outcomes, and callers must keep them apart:
//
//	(rule, nil) — present, with its content
//	(nil, nil)  — confirmed absent
//	(nil, err)  — the list read failed, so the prior state is unknown
//
// It used to return a bare *HARuleEntry, which collapsed the last two into one
// nil. That is how DeleteRule came to record a rule as deleted on the strength
// of a failed list read: a snapshot helper that cannot say "I did not check"
// makes its callers' absent-branch silently unconditional, so it never gets
// exercised and never gets doubted.
//
// This lists and filters because the client has no single-rule getter. PVE does
// expose GET /cluster/ha/rules/{rule} (Rules.pm read_rule, present for as long
// as the rules API has been) if one is ever added — and it would be the better
// source, because "confirmed absent" here is only ever as trustworthy as the
// list read is complete. The index takes optional `type` and `resource`
// filters; GetHARules sends neither, so what comes back is every rule and
// absence from it is absence. That is the invariant, and it lives in the
// client, not in PVE: repointing this at a filtered read — a GetHARulesByType,
// say — would report a rule of another type as confirmed absent and audit its
// real deletion as a no-op, inverting the very bug this exists to fix. Keep it
// on the unfiltered index.
func findHARule(ctx context.Context, pxClient *proxmox.Client, name string) (*proxmox.HARuleEntry, error) {
	rules, err := pxClient.GetHARules(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].Rule == name {
			return &rules[i], nil
		}
	}
	return nil, nil
}

// HAHandler handles HA resources, groups, and status endpoints.
type HAHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewHAHandler creates a new HAHandler.
func NewHAHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *HAHandler {
	return &HAHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

func (h *HAHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// sidKey is haSIDKey for this cluster, logging the times it had to leave the
// sid as sent.
func (h *HAHandler) sidKey(ctx context.Context, clusterID uuid.UUID, sid string, reported func(context.Context) (string, error)) string {
	key, err := haSIDKey(ctx, haSIDLookupTimeout, sid,
		func(ctx context.Context, vmid int32) (string, error) {
			vm, err := h.queries.GetVMByClusterAndVmid(ctx, db.GetVMByClusterAndVmidParams{ClusterID: clusterID, Vmid: vmid})
			return vm.Type, err
		}, reported)
	if err != nil {
		slog.Warn("HA resource audit: could not tell whether a bare VMID is a VM or a container; filing it as sent",
			"cluster_id", clusterID, "sid", sid, "error", err)
	}
	return key
}

// requireArmDisarmSupport rejects Arm/Disarm HA on clusters older than PVE 9.2.
// Best-effort: if the cached version can't be read, defer to Proxmox to reject.
func (h *HAHandler) requireArmDisarmSupport(c fiber.Ctx, clusterID uuid.UUID) error {
	cluster, err := h.queries.GetCluster(c.Context(), clusterID)
	if err != nil {
		return nil
	}
	if !proxmox.VersionAtLeast(cluster.PveVersion, proxmox.CapHAArmDisarm) {
		return fiber.NewError(fiber.StatusBadRequest, "Arm/Disarm HA requires Proxmox VE 9.2 or newer")
	}
	return nil
}

// ArmHA handles POST /clusters/:cluster_id/ha/arm — re-arms the HA stack
// cluster-wide after a disarm window.
func (h *HAHandler) ArmHA(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if err := h.requireArmDisarmSupport(c, clusterID); err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.ArmHA(c.Context()); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"action": "arm-ha"})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha", clusterID.String(), "arm_ha", details)
	h.publishHA(c, clusterID, clusterID.String(), "arm_ha")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DisarmHA handles POST /clusters/:cluster_id/ha/disarm — disarms the HA stack
// cluster-wide for planned maintenance. Body: {"resource_mode": "freeze"|"ignore"}.
func (h *HAHandler) DisarmHA(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if err := h.requireArmDisarmSupport(c, clusterID); err != nil {
		return err
	}
	// The schema's enum is the same two values the hand-rolled check
	// named, so there is nothing left to re-test here.
	resourceMode := p.String("resource_mode")

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DisarmHA(c.Context(), resourceMode); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]any{"action": "disarm-ha", "resource_mode": resourceMode})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha", clusterID.String(), "disarm_ha", details)
	h.publishHA(c, clusterID, clusterID.String(), "disarm_ha")
	return c.JSON(fiber.Map{"status": "ok"})
}

func (h *HAHandler) publishHA(c fiber.Ctx, clusterID uuid.UUID, resourceID, action string) {
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindHAChange, "ha", resourceID, action)
}

// --- HA Resources ---

// ListResources handles GET /clusters/:cluster_id/ha/resources.
func (h *HAHandler) ListResources(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	resources, err := pxClient.GetHAResources(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, resources)
}

// CreateResource handles POST /clusters/:cluster_id/ha/resources.
func (h *HAHandler) CreateResource(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	sid := p.String("sid")
	// The two retry counts and failback are *int, so that omitting a key
	// means "do not send this property" — Proxmox then applies its own
	// default, 1 for all three — rather than "send 0". p.OptInt is what tells
	// the two apart: apischema marks only a key the caller sent as supplied,
	// never one filled from a declared default. The counts used to be read
	// with p.Int, which returns 0 for both, and the client dropped every 0 —
	// so an explicit 0 became Proxmox's 1.
	req := proxmox.CreateHAResourceParams{
		SID:           sid,
		State:         p.String("state"),
		Group:         p.String("group"),
		MaxRestart:    optIntPtr(p.OptInt("max_restart")),
		MaxRelocate:   optIntPtr(p.OptInt("max_relocate")),
		Comment:       p.String("comment"),
		Failback:      optIntPtr(p.OptInt("failback")),
		AutoRebalance: optIntPtr(p.OptInt("auto-rebalance")),
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// An omitted state is started (Proxmox's default), which starts the guest.
	if req.State != "ignored" {
		typed, err := h.requireHAStatePower(c, clusterID, sid, func(context.Context) (string, error) {
			return "", errors.New("the resource does not exist yet")
		})
		if err != nil {
			return err
		}
		req.SID = typed // exactly what the check decided on
	}
	if err := pxClient.CreateHAResource(c.Context(), req); err != nil {
		return mapProxmoxError(err)
	}
	sid = h.sidKey(c.Context(), clusterID, sid, haReportedSID(pxClient, sid))
	detailMap := map[string]any{"sid": sid}
	if name := resolveSIDName(c.Context(), h.queries, clusterID, sid); name != "" {
		detailMap["name"] = name
	}
	if req.State != "" {
		detailMap["state"] = req.State
	}
	if req.Group != "" {
		detailMap["group"] = req.Group
	}
	// An explicit 0 is recorded, because it is what was sent; an omitted count
	// is not, because Proxmox chose that value and this request never stated it.
	if req.MaxRestart != nil {
		detailMap["max_restart"] = *req.MaxRestart
	}
	if req.MaxRelocate != nil {
		detailMap["max_relocate"] = *req.MaxRelocate
	}
	// That a comment was given, never its text: a Viewer reads this row.
	detailMap["comment_set"] = req.Comment != ""
	if req.Failback != nil {
		detailMap["failback"] = *req.Failback
	}
	// Only a 0 is sent (CreateHAResource), so only a 0 is recorded.
	if req.AutoRebalance != nil && *req.AutoRebalance == 0 {
		detailMap["auto-rebalance"] = 0
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_resource", sid, "created", details)
	h.publishHA(c, clusterID, sid, "resource_created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// GetResource handles GET /clusters/:cluster_id/ha/resources/:sid.
func (h *HAHandler) GetResource(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	sid := decodeParamValue(p.String("sid"))
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	resource, err := pxClient.GetHAResource(c.Context(), sid)
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(resource)
}

// UpdateResource handles PUT /clusters/:cluster_id/ha/resources/:sid.
func (h *HAHandler) UpdateResource(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	sid := decodeParamValue(p.String("sid"))
	// Every field is a pointer, so "the caller omitted it" and "the caller
	// sent the zero value" have to stay apart all the way to the form the
	// client builds. p.OptX reports the difference; a Go zero value could
	// not, which is the whole reason these are pointers.
	req := proxmox.UpdateHAResourceParams{
		State:         optStringPtr(p.OptString("state")),
		Group:         optStringPtr(p.OptString("group")),
		MaxRestart:    optIntPtr(p.OptInt("max_restart")),
		MaxRelocate:   optIntPtr(p.OptInt("max_relocate")),
		Comment:       optStringPtr(p.OptString("comment")),
		Failback:      optIntPtr(p.OptInt("failback")),
		AutoRebalance: optIntPtr(p.OptInt("auto-rebalance")),
		Digest:        p.String("digest"),
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if req.State != nil && *req.State != "ignored" {
		typed, err := h.requireHAStatePower(c, clusterID, sid, haReportedSID(pxClient, sid))
		if err != nil {
			return err
		}
		sid = typed // exactly what the check decided on
	}
	read := func() map[string]json.RawMessage {
		return readListed(c.Context(), pxClient, proxmox.ObserveHAResources(), haListed("sid", sid))
	}
	before := read()
	if err := pxClient.UpdateHAResource(c.Context(), sid, req); err != nil {
		return mapHAConfigError(err)
	}
	moved, ok := movedFields(before, read(), pvefield.HAResource)
	sid = h.sidKey(c.Context(), clusterID, sid, haReportedSID(pxClient, sid))
	detailMap := map[string]any{"sid": sid}
	if name := resolveSIDName(c.Context(), h.queries, clusterID, sid); name != "" {
		detailMap["name"] = name
	}
	set := map[string]any{}
	if req.State != nil {
		set["state"] = *req.State
	}
	if req.Group != nil {
		set["group"] = *req.Group
	}
	if req.MaxRestart != nil {
		set["max_restart"] = *req.MaxRestart
	}
	if req.MaxRelocate != nil {
		set["max_relocate"] = *req.MaxRelocate
	}
	if req.Comment != nil {
		set["comment"] = *req.Comment
	}
	if req.Failback != nil {
		set["failback"] = *req.Failback
	}
	if req.AutoRebalance != nil {
		set["auto-rebalance"] = *req.AutoRebalance
	}
	details, _ := json.Marshal(keepMoved(detailMap, set, moved, ok))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_resource", sid, "updated", details)
	h.publishHA(c, clusterID, sid, "resource_updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteResource handles DELETE /clusters/:cluster_id/ha/resources/:sid.
func (h *HAHandler) DeleteResource(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	sid := decodeParamValue(p.String("sid"))
	// purge=0 alone is sent: Proxmox's default is 1 (see DeleteHAResource).
	purge, purgeSet := p.OptInt("purge")
	keepInRules := purgeSet && purge == 0
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// Snapshot the resource before deletion so the audit entry has context.
	// Best-effort: a fetch failure should not block the delete itself.
	snapCtx, cancelSnap := context.WithTimeout(c.Context(), haSIDLookupTimeout)
	snapshot, snapErr := pxClient.GetHAResource(snapCtx, sid)
	cancelSnap()
	if err := pxClient.DeleteHAResource(c.Context(), sid, keepInRules); err != nil {
		return mapHAResourceDeleteError(err)
	}
	// The snapshot is the only chance to ask Proxmox which resource a bare VMID
	// was (see haSIDKey): once deleted there is nothing left to ask.
	sid = h.sidKey(c.Context(), clusterID, sid, func(context.Context) (string, error) {
		if snapErr != nil || snapshot == nil {
			return "", snapErr
		}
		return snapshot.SID, nil
	})
	detailMap := map[string]any{"sid": sid}
	if name := resolveSIDName(c.Context(), h.queries, clusterID, sid); name != "" {
		detailMap["name"] = name
	}
	if keepInRules {
		detailMap["purge"] = 0
	}
	if snapErr != nil {
		// A retry count or failback missing from the row means "Proxmox's
		// default" (see below), so a row whose snapshot was never read has to
		// say so, or its absences would claim a resource on every default. The
		// error goes to the log, not the row, as haRuleDeleteDetails does it:
		// view:audit is a default Viewer grant, and a connection error names
		// the PVE host and port.
		detailMap["prior_state_unknown"] = true
		slog.Warn("HA resource delete: could not read the resource to snapshot it; auditing without its settings",
			"cluster_id", clusterID, "sid", sid, "error", snapErr)
	}
	if snapshot != nil {
		if snapshot.Type != "" {
			detailMap["resource_type"] = snapshot.Type
		}
		if snapshot.State != "" {
			detailMap["state"] = snapshot.State
		}
		if snapshot.Group != "" {
			detailMap["group"] = snapshot.Group
		}
		if snapshot.Comment != "" {
			detailMap["comment_set"] = true // never its text: a Viewer reads this row
		}
		// Recorded exactly when the resource stored a value, 0 included: an
		// explicit 0 is a policy (no restarts, no relocation, no failback),
		// and an absent key is Proxmox's default of 1 — the convention
		// CreateResource's row already follows for what it sent. These were
		// ints tested `!= 0`, which dropped every explicit 0 and never
		// recorded failback at all, so an operator rebuilding the resource
		// from this row would have brought it back with the defaults.
		if snapshot.MaxRestart != nil {
			detailMap["max_restart"] = *snapshot.MaxRestart
		}
		if snapshot.MaxRelocate != nil {
			detailMap["max_relocate"] = *snapshot.MaxRelocate
		}
		if snapshot.Failback != nil {
			detailMap["failback"] = *snapshot.Failback
		}
		if snapshot.AutoRebalance != nil {
			detailMap["auto-rebalance"] = *snapshot.AutoRebalance
		}
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_resource", sid, "deleted", details)
	h.publishHA(c, clusterID, sid, "resource_deleted")
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- HA Groups ---

// haGroupsMigratedMsg is returned for HA group write attempts on PVE 9.x
// clusters, where the groups API is soft-disabled in favor of HA rules.
const haGroupsMigratedMsg = "HA Groups were migrated to HA Rules in Proxmox VE 9 — use the HA Rules tab instead."

// ListGroups handles GET /clusters/:cluster_id/ha/groups.
// On PVE 9.x where groups have been migrated to rules, returns an empty array.
func (h *HAHandler) ListGroups(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	groups, err := pxClient.GetHAGroups(c.Context())
	if err != nil {
		// PVE 9.x soft-disables the groups API once migrated to rules — there
		// are simply no groups to list anymore, so return an empty array.
		if proxmox.IsGroupsMigratedError(err) {
			return RespondItems(c, []proxmox.HAGroup{})
		}
		return mapProxmoxError(err)
	}
	return RespondItems(c, groups)
}

// CreateGroup handles POST /clusters/:cluster_id/ha/groups.
func (h *HAHandler) CreateGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.CreateHAGroupParams{
		Group:      p.String("group"),
		Nodes:      p.String("nodes"),
		Restricted: int(p.Int("restricted")),
		NoFailback: int(p.Int("nofailback")),
		Comment:    p.String("comment"),
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateHAGroup(c.Context(), req); err != nil {
		if proxmox.IsGroupsMigratedError(err) {
			return fiber.NewError(fiber.StatusConflict, haGroupsMigratedMsg)
		}
		return mapProxmoxError(err)
	}
	detailMap := map[string]any{"group": req.Group, "nodes": req.Nodes}
	if req.Restricted != 0 {
		detailMap["restricted"] = req.Restricted
	}
	if req.NoFailback != 0 {
		detailMap["nofailback"] = req.NoFailback
	}
	// That a comment was given, never its text: a Viewer reads this row.
	detailMap["comment_set"] = req.Comment != ""
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_group", req.Group, "created", details)
	h.publishHA(c, clusterID, req.Group, "group_created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateGroup handles PUT /clusters/:cluster_id/ha/groups/:group.
func (h *HAHandler) UpdateGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := decodeParamValue(p.String("group"))
	req := proxmox.UpdateHAGroupParams{
		Nodes:      optStringPtr(p.OptString("nodes")),
		Restricted: optIntPtr(p.OptInt("restricted")),
		NoFailback: optIntPtr(p.OptInt("nofailback")),
		Comment:    optStringPtr(p.OptString("comment")),
		Digest:     p.String("digest"),
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	read := func() map[string]json.RawMessage {
		return readListed(c.Context(), pxClient, proxmox.ObserveHAGroups(), haListed("group", group))
	}
	before := read()
	if err := pxClient.UpdateHAGroup(c.Context(), group, req); err != nil {
		if proxmox.IsGroupsMigratedError(err) {
			return fiber.NewError(fiber.StatusConflict, haGroupsMigratedMsg)
		}
		return mapHAConfigError(err)
	}
	moved, ok := movedFields(before, read(), pvefield.HAGroup)
	set := map[string]any{}
	if req.Nodes != nil {
		set["nodes"] = *req.Nodes
	}
	if req.Restricted != nil {
		set["restricted"] = *req.Restricted
	}
	if req.NoFailback != nil {
		set["nofailback"] = *req.NoFailback
	}
	if req.Comment != nil {
		set["comment"] = *req.Comment
	}
	details, _ := json.Marshal(keepMoved(map[string]any{"group": group}, set, moved, ok))
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_group", group, "updated", details)
	h.publishHA(c, clusterID, group, "group_updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// DeleteGroup handles DELETE /clusters/:cluster_id/ha/groups/:group.
func (h *HAHandler) DeleteGroup(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	group := decodeParamValue(p.String("group"))
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// Snapshot the group before deletion so the audit entry has context.
	snapshot, _ := pxClient.GetHAGroup(c.Context(), group)
	if err := pxClient.DeleteHAGroup(c.Context(), group); err != nil {
		if proxmox.IsGroupsMigratedError(err) {
			return fiber.NewError(fiber.StatusConflict, haGroupsMigratedMsg)
		}
		return mapProxmoxError(err)
	}
	detailMap := map[string]any{"group": group}
	if snapshot != nil {
		if snapshot.Nodes != "" {
			detailMap["nodes"] = snapshot.Nodes
		}
		if snapshot.Restricted != 0 {
			detailMap["restricted"] = snapshot.Restricted
		}
		if snapshot.NoFailback != 0 {
			detailMap["nofailback"] = snapshot.NoFailback
		}
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_group", group, "deleted", details)
	h.publishHA(c, clusterID, group, "group_deleted")
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- HA Rules (PVE 9.0+, pve-ha-manager 5.0.2) ---

// haRuleMissingPhrases are the die() strings PVE uses for an HA rule that is no
// longer there, from pve-ha-manager src/PVE/API2/HA/Rules.pm: update_rule says
// "HA rule '<id>' does not exist", and read_rule — GET {rule}, which Nexara
// does not call, since ListRules lists and DeleteRule filters that list — says
// "no such ha rule '<id>'" via $get_api_ha_rule.
//
// delete_rule is deliberately absent. It runs an unconditional
// `delete $rules->{ids}->{$ruleid}`, and deleting a key that is not there is a
// no-op in Perl, so PVE answers 200 for an already-deleted rule and DeleteRule
// has no error to map. Adding one here would be unreachable code.
//
// Two near-misses to keep in view if PVE ever rewords, because both would be
// actively wrong as a 404 — they describe a rule that is present:
// "cannot use non-existent node(s) …" and "cannot use unmanaged resource(s) …"
// (a typo'd node or guest on this same PUT) escape only because neither is
// spelled "does not exist"; and update_rule's
// delete_from_config can die "no such option '<k>'" (pve-common
// SectionConfig.pm), which is why this set names "no such ha rule" in full
// rather than "no such". That path is now reachable — UpdateHARule sends
// `delete=disable` to re-enable a rule, and `delete=affinity` to put a node
// affinity rule back to positive — but none of its four dies can fire for
// either, for four separate reasons: each is declared (affinity on a node
// rule from pve-ha-manager 5.2.5, which the editor offers it from), each is
// optional, neither is fixed, and UpdateHARule never sets and deletes a key
// in one request. See the comment on that translation in
// internal/proxmox/client_ha.go; a third delete key has to clear all four
// again.
var haRuleMissingPhrases = []string{"does not exist", "no such ha rule"}

// mapHARuleError is the HA-rule half of mapMissingObjectError, in the same
// wrapper shape as mapFirewallRuleError so the sentence, the phrase set and the
// handlers that use them are wired together in one testable place. A stale
// digest is 409 first: update_rule runs assert_if_modified before it looks the
// rule up.
func mapHARuleError(err error) error {
	stale := mapHAConfigError(err)
	var fe *fiber.Error
	if errors.As(stale, &fe) && fe.Code == fiber.StatusConflict {
		return stale
	}
	return mapMissingObjectError("No HA rule by that name — the list may be out of date",
		haRuleMissingPhrases, err)
}

// haRuleRefusal is Proxmox's words for a rule it refuses as the caller's to fix
// (pve-ha-manager Rules.pm): an invalid rule, a resource HA does not manage, a
// node it lacks. lock_ha_domain re-raises each as a plain 500 ("create ha rule
// failed: 400 Rule 'x' is invalid. …"), so the words decide, not the status.
var haRuleRefusal = regexp.MustCompile(`Rule '[^']*' is invalid\.|cannot use unmanaged resource|cannot use non-existent node`)

// mapHARuleRefusal answers Proxmox's own refusal of the rule (haRuleRefusal) as
// 400 in its words, where mapped, the route's own mapping, answers 502.
func mapHARuleRefusal(err, mapped error) error {
	var apiErr *proxmox.APIError
	var fe *fiber.Error
	if errors.As(err, &apiErr) && errors.As(mapped, &fe) && fe.Code == fiber.StatusBadGateway &&
		haRuleRefusal.MatchString(fe.Message) {
		return fiber.NewError(fiber.StatusBadRequest, fe.Message)
	}
	return mapped
}

// haResourceMissingPhrases are Proxmox's words for an HA resource that is not
// there: DELETE /cluster/ha/resources/{sid} dies "cannot delete service '<sid>',
// not HA managed!" (API2/HA/Resources.pm), and the other routes "no such
// resource '<sid>'".
var haResourceMissingPhrases = []string{"not ha managed", "no such resource"}

// mapHAResourceDeleteError answers a delete of a resource that is already gone
// with 404, as the rule delete does, instead of 502.
func mapHAResourceDeleteError(err error) error {
	return mapMissingObjectError("No HA resource by that name — the list may be out of date",
		haResourceMissingPhrases, err)
}

// haConfigStaleMessage answers an HA resource, group or rule update whose
// digest no longer matches resources.cfg, groups.cfg or rules.cfg: each update
// runs assert_if_modified (pve-ha-manager HA/Config.pm update_resources_config,
// API2/HA/Groups.pm update, API2/HA/Rules.pm update_rule), whose die is a
// plain 500 that mapProxmoxError alone calls a gateway failure.
const haConfigStaleMessage = "This HA configuration changed since it was read. Reload and save again."

// mapHAConfigError answers a stale HA digest (staleDigestPhrases) with 409.
func mapHAConfigError(err error) error {
	return mapProxmoxDieError(fiber.StatusConflict, haConfigStaleMessage, staleDigestPhrases, err)
}

// ListRules handles GET /clusters/:cluster_id/ha/rules.
func (h *HAHandler) ListRules(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	rules, err := pxClient.GetHARules(c.Context())
	if err != nil {
		// Older PVE without rules support — return empty list. The predicate
		// is shared with the rolling orchestrator, which has to draw the same
		// line and must not draw it differently.
		if proxmox.IsHARulesUnsupportedError(err) {
			return RespondItems(c, []proxmox.HARuleEntry{})
		}
		return mapProxmoxError(err)
	}
	return RespondItems(c, rules)
}

// CreateRule handles POST /clusters/:cluster_id/ha/rules.
func (h *HAHandler) CreateRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// "node-affinity" or "resource-affinity"; Proxmox owns the vocabulary,
	// so the schema requires a value without claiming to know the set.
	ruleType := p.String("type")
	req := proxmox.CreateHARuleParams{
		Rule:      p.String("rule"),
		Resources: p.String("resources"),
		Nodes:     p.String("nodes"),
		Strict:    int(p.Int("strict")),
		Affinity:  p.String("affinity"),
		Comment:   p.String("comment"),
		Disable:   int(p.Int("disable")),
	}
	if err := requireHARules(c, h.queries, clusterID); err != nil {
		return err
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateHARule(c.Context(), ruleType, req); err != nil {
		if proxmox.IsHARulesUnsupportedError(err) {
			return fiber.NewError(fiber.StatusBadRequest, haRulesUnsupportedMessage)
		}
		return mapHARuleRefusal(err, mapProxmoxError(err))
	}
	detailMap := map[string]any{"rule": req.Rule, "type": ruleType}
	if req.Resources != "" {
		detailMap["resources"] = req.Resources
		if names := resolveResourceNames(c.Context(), h.queries, clusterID, req.Resources); names != nil {
			detailMap["resource_names"] = names
		}
	}
	if req.Nodes != "" {
		detailMap["nodes"] = req.Nodes
	}
	if req.Strict != 0 {
		detailMap["strict"] = req.Strict
	}
	if req.Affinity != "" {
		detailMap["affinity"] = req.Affinity
	}
	if req.Disable != 0 {
		detailMap["disable"] = req.Disable
	}
	// That a comment was given, never its text: a Viewer reads this row.
	detailMap["comment_set"] = req.Comment != ""
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_rule", req.Rule, "created", details)
	h.publishHA(c, clusterID, req.Rule, "rule_created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// UpdateRule handles PUT /clusters/:cluster_id/ha/rules/:rule.
func (h *HAHandler) UpdateRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	rule := decodeParamValue(p.String("rule"))
	ruleType := p.String("type")
	req := proxmox.UpdateHARuleParams{
		Resources: optStringPtr(p.OptString("resources")),
		Nodes:     optStringPtr(p.OptString("nodes")),
		Strict:    optIntPtr(p.OptInt("strict")),
		Affinity:  optStringPtr(p.OptString("affinity")),
		Comment:   optStringPtr(p.OptString("comment")),
		Disable:   optIntPtr(p.OptInt("disable")),
		Digest:    p.String("digest"),
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	read := func() map[string]json.RawMessage {
		return readListed(c.Context(), pxClient, proxmox.ObserveHARules(), haListed("rule", rule))
	}
	before := read()
	if err := pxClient.UpdateHARule(c.Context(), rule, ruleType, req); err != nil {
		return mapHARuleRefusal(err, mapHARuleError(err))
	}
	moved, ok := movedFields(before, read(), pvefield.HARule)
	set := map[string]any{}
	if req.Resources != nil {
		set["resources"] = *req.Resources
	}
	if req.Nodes != nil {
		set["nodes"] = *req.Nodes
	}
	if req.Strict != nil {
		set["strict"] = *req.Strict
	}
	if req.Affinity != nil {
		set["affinity"] = *req.Affinity
	}
	if req.Comment != nil {
		set["comment"] = *req.Comment
	}
	if req.Disable != nil {
		set["disable"] = *req.Disable
	}
	detailMap := keepMoved(map[string]any{"rule": rule, "type": ruleType}, set, moved, ok)
	if resources, kept := detailMap["resources"].(string); kept {
		if names := resolveResourceNames(c.Context(), h.queries, clusterID, resources); names != nil {
			detailMap["resource_names"] = names
		}
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_rule", rule, "updated", details)
	h.publishHA(c, clusterID, rule, "rule_updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// classifyHARuleDelete decides what a completed DELETE of an HA rule is
// entitled to claim, from the pre-delete snapshot attempt.
//
// It exists because a 200 from that endpoint is not evidence of a deletion.
// PVE's delete_rule (pve-ha-manager src/PVE/API2/HA/Rules.pm) is an
// unconditional `delete $rules->{ids}->{$ruleid}` with no die, and deleting an
// absent key is a no-op in Perl — so the 200 says the rule is gone now, never
// that this request is what removed it. The snapshot is the only evidence of
// the prior state, and it has three answers rather than two.
//
// Split out from DeleteRule so the decision is unit-testable without a cluster,
// a database or a request: the branch that was wrong is the one that used to be
// unreachable in every test.
//
// What it narrows, and what it cannot close. The snapshot and the delete are
// two round trips, so this is check-then-act and the window between them is
// real. Inside it, a second operator deleting the same rule leaves both
// requests saying "deleted", and a second operator *creating* that rule leaves
// a real deletion recorded as "already_deleted". PVE's rules delete takes no
// digest — unlike update — so there is no compare-and-swap to close it with.
// The window shrinks from "every stale-list delete" to "a collision inside one
// round trip"; it does not vanish, and `already_deleted` is evidence of a
// no-op rather than proof of one.
func classifyHARuleDelete(snapshot *proxmox.HARuleEntry, snapErr error) (action string, priorStateUnknown bool) {
	switch {
	case snapshot != nil:
		// Seen immediately before the call, and PVE's delete is unconditional,
		// so the rule is gone and this request is the best available account of
		// why. A concurrent delete inside the round trip is indistinguishable.
		return "deleted", false
	case snapErr != nil:
		// Could not read the list, so whether the rule was there is unknowable
		// after the fact. The verb stays "deleted" deliberately: the delete was
		// issued and accepted, and a SIEM rule or audit filter keyed on
		// "deleted" must not miss a deletion that really happened. Over-
		// claiming here is the safer direction — but the caller has to set
		// prior_state_unknown, both to carry the doubt and so the row's thin
		// detail does not read as a rule that carried no fields.
		//
		// So: action "deleted" alone is not proof of a state change. Anything
		// auditing these rows has to consult details.prior_state_unknown.
		return "deleted", true
	default:
		// Confirmed absent a moment before the call: nothing was removed. Two
		// operators racing on a stale rules list both get a 200 here, and only
		// one of them changed anything.
		return "already_deleted", false
	}
}

// haRuleDeleteDetails builds the audit detail for a completed HA-rule delete.
//
// Shared by both delete endpoints — HAHandler.DeleteRule behind the HA tab and
// DRSHandler.DeleteHARule behind the DRS page. They file rows under the same
// resource_type against the same PVE objects, so a reader who has to know which
// page the operator used before they can read the row is being told two stories
// about one system. One builder is what stops them drifting apart again.
//
// Only the detail is shared: each handler still calls AuditLog itself, because
// there is exactly one audit path in this package and it should be visible at
// the call site. A helper that wrapped the audit call would read as a
// per-handler audit wrapper, which TestGuard_NoHandlerAuditLogWrappers exists
// to prevent.
//
// The map holds only strings, ints and bools, so the marshal cannot fail.
func haRuleDeleteDetails(ctx context.Context, queries *db.Queries, clusterID uuid.UUID, rule string, snapshot *proxmox.HARuleEntry, priorStateUnknown bool) json.RawMessage {
	detailMap := map[string]any{"rule": rule}
	if priorStateUnknown {
		// Mark the row, so its thin detail reads as "nobody looked" rather than
		// "the rule held nothing". The error itself stays out of the row and
		// goes to the caller's log instead: view:audit is granted to every
		// Viewer by default, and a connection failure names the PVE host and
		// port.
		detailMap["prior_state_unknown"] = true
	}
	if snapshot != nil {
		if snapshot.Type != "" {
			detailMap["type"] = snapshot.Type
		}
		if snapshot.Resources != "" {
			detailMap["resources"] = snapshot.Resources
			if names := resolveResourceNames(ctx, queries, clusterID, snapshot.Resources); names != nil {
				detailMap["resource_names"] = names
			}
		}
		if snapshot.Nodes != "" {
			detailMap["nodes"] = snapshot.Nodes
		}
		if snapshot.Strict != 0 {
			detailMap["strict"] = snapshot.Strict
		}
		if snapshot.Affinity != "" {
			detailMap["affinity"] = snapshot.Affinity
		}
		if snapshot.Comment != "" {
			detailMap["comment_set"] = true // never its text: a Viewer reads this row
		}
		if snapshot.Disable != 0 {
			// UpdateRule records this, so a delete that omitted it made a
			// disabled rule's row byte-identical to an active one's — and an
			// operator rebuilding the rule from the audit log would bring it
			// back enabled.
			detailMap["disable"] = snapshot.Disable
		}
	}
	details, _ := json.Marshal(detailMap)
	return details
}

// DeleteRule handles DELETE /clusters/:cluster_id/ha/rules/:rule.
//
// Deliberately idempotent, matching the PVE endpoint underneath: deleting a
// rule that is already gone succeeds, which is the kinder answer for two
// operators racing on one rules table. UpdateRule answers 404 for the same
// stale-list situation because PVE's update_rule genuinely dies there; the
// difference is Proxmox's, not ours. What the two must not do is disagree in
// the audit log, so the no-op case is recorded as the no-op it was.
func (h *HAHandler) DeleteRule(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	rule := decodeParamValue(p.String("rule"))
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	// Snapshot the rule before deleting it, both for the audit detail and so
	// the audit action can tell a real deletion from a no-op.
	snapshot, snapErr := findHARule(c.Context(), pxClient, rule)
	if err := pxClient.DeleteHARule(c.Context(), rule); err != nil {
		return mapProxmoxError(err)
	}
	action, priorStateUnknown := classifyHARuleDelete(snapshot, snapErr)
	if priorStateUnknown {
		slog.Warn("HA rule delete: could not read the rules list to snapshot the rule; auditing without its detail",
			"cluster_id", clusterID, "rule", rule, "error", snapErr)
	}
	details := haRuleDeleteDetails(c.Context(), h.queries, clusterID, rule, snapshot, priorStateUnknown)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ha_rule", rule, action, details)
	// Published for all three outcomes. ha_change is a cache-invalidation
	// signal, not a claim about what changed, and the already-absent case is
	// precisely the one where some client is holding a stale rules list.
	h.publishHA(c, clusterID, rule, "rule_deleted")
	return c.JSON(fiber.Map{"status": "ok"})
}

// --- HA Status ---

// GetStatus handles GET /clusters/:cluster_id/ha/status.
func (h *HAHandler) GetStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	status, err := pxClient.GetHAStatus(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return RespondItems(c, status)
}

// GetManagerStatus handles GET /clusters/:cluster_id/ha/manager-status.
func (h *HAHandler) GetManagerStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	status, err := pxClient.GetHAManagerStatus(c.Context())
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(status)
}
