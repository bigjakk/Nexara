package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// OSD lifecycle actions. Two different Proxmox mechanisms sit behind these:
//
//   - in/out are mon commands (POST /nodes/{node}/ceph/osd/{id}/{in,out}) that
//     change CRUSH membership synchronously and return no task UPID. Any node in
//     the cluster can serve them.
//   - start/stop/restart are systemd operations on the daemon
//     (POST /nodes/{node}/ceph/{action}?service=osd.N) that DO return a UPID, so
//     they must be addressed to the OSD's own host and recorded via TrackTask.

// CephOSDActions are the OSD actions the API accepts, in the order the
// five routes are declared.
//
// It is exported so the pre-flight endpoint's declaration in
// internal/api/registry_ceph.go can use it as the ?action= enum: the list
// that validates the request and the list of routes that can act on an
// OSD are then the same list. It replaced a map whose only reader was the
// hand-rolled "Invalid action" check the schema now makes.
//
// A slice rather than a set because the docs render it in order, and
// because cephDisruptiveOSDActions below is the only membership question
// anything still asks.
var CephOSDActions = []string{"in", "out", "start", "stop", "restart"}

// cephDisruptiveOSDActions are the actions that can reduce data redundancy, and
// so get a pre-flight assessment in the UI before the operator confirms.
var cephDisruptiveOSDActions = map[string]bool{
	"out":     true,
	"stop":    true,
	"restart": true,
}

const (
	cephPreflightOK       = "ok"
	cephPreflightWarning  = "warning"
	cephPreflightCritical = "critical"
)

// osdActionResponse is returned by the OSD action endpoints. UPID is empty for
// in/out, which Ceph applies without spawning a Proxmox task.
type osdActionResponse struct {
	Status string `json:"status"`
	OSD    string `json:"osd"`
	Action string `json:"action"`
	Node   string `json:"node,omitempty"`
	UPID   string `json:"upid,omitempty"`
}

// cephPoolConstraint is the redundancy contract of a single pool.
type cephPoolConstraint struct {
	PoolName string `json:"pool_name"`
	Size     int    `json:"size"`
	MinSize  int    `json:"min_size"`
}

// cephOSDPreflight is the advisory redundancy assessment for a disruptive OSD
// action. Its own severity never refuses anything: operators of small or unusual
// clusters routinely need to do things it flags, so the contract is "show the
// cost, then let them confirm". Ceph's own answer (CephSafety) is different: the
// stop and restart endpoints ask it themselves and refuse on a "not safe" until
// the request carries override_ceph_safety.
type cephOSDPreflight struct {
	OSDID  int    `json:"osd_id"`
	Action string `json:"action"`
	// Disruptive is false for in/start, which only add capacity back.
	Disruptive bool   `json:"disruptive"`
	Severity   string `json:"severity"`

	OSDsTotal int `json:"osds_total"`
	// Serving counts OSDs that are both up and in — only those hold a copy of
	// live data, so they are what redundancy is actually measured against.
	OSDsServing       int `json:"osds_serving"`
	OSDsServingAfter  int `json:"osds_serving_after"`
	HostsServing      int `json:"hosts_serving"`
	HostsServingAfter int `json:"hosts_serving_after"`

	MaxPoolSize    int                  `json:"max_pool_size"`
	MaxPoolMinSize int                  `json:"max_pool_min_size"`
	Pools          []cephPoolConstraint `json:"pools"`
	Warnings       []string             `json:"warnings"`

	// CephSafety is Ceph's own verdict on a stop or restart, present for those
	// two actions only.
	CephSafety *cephSafetyReport `json:"ceph_safety,omitempty"`
}

// cephSafetyReport is what asking Ceph "is it safe to stop this OSD" came to.
type cephSafetyReport struct {
	// Asked is false when no question was put: the OSD is already down, so
	// stopping it costs nothing and restarting it is the remedy.
	Asked bool `json:"asked"`
	// Safe and Status are Ceph's answer, meaningful when Asked and Error is empty.
	Safe   bool   `json:"safe"`
	Status string `json:"status,omitempty"`
	// Error says Ceph could not be asked (no active manager, no Sys.Audit, the
	// host unreachable). Never Proxmox's own text.
	Error string `json:"error,omitempty"`
}

// cephSafetyTimeout bounds the question: cmd-safety waits on the active manager.
const cephSafetyTimeout = 10 * time.Second

const (
	// CephNotOKToStopCode and CephSafetyUnavailableCode are the error slugs the
	// stop and restart routes answer with, so the SPA can offer its override.
	CephNotOKToStopCode       = "ceph_not_ok_to_stop"
	CephSafetyUnavailableCode = "ceph_safety_unavailable"
)

// CephSafetyAPIHint ends both refusals; the SPA strips it (OSDActionDialog's
// API_HINT) and words the override itself.
const CephSafetyAPIHint = " Nothing was done; override_ceph_safety=true proceeds anyway."

// slugError is a fiber error that names its own envelope slug (errorHandler
// reads it through ErrorSlug).
type slugError struct {
	err  *fiber.Error
	slug string
}

func (e slugError) Error() string     { return e.err.Message }
func (e slugError) Unwrap() error     { return e.err }
func (e slugError) ErrorSlug() string { return e.slug }

// askCephSafety asks the OSD's host whether stopping it is safe. Only an OSD
// that is up and being stopped or restarted is asked: a down one costs nothing
// to stop, and restarting it is the remedy. The API's action enum is stop and
// destroy, so a restart is asked as the stop it begins with.
func askCephSafety(ctx context.Context, client *proxmox.Client, node string, osd cephOSDResponse, action string) cephSafetyReport {
	// Skipped only for an OSD KNOWN to be down or destroyed: a missing or
	// unrecognised status (it is omitempty) is asked, not read as down.
	return askDaemonSafety(ctx, client, node, "osd", strconv.Itoa(osd.ID),
		osd.Status == "down" || osd.Status == "destroyed", action)
}

// askDaemonSafety is askCephSafety for any daemon type cmd-safety knows (osd,
// mon, mds). known down skips the question: a daemon that is down costs nothing to stop.
func askDaemonSafety(ctx context.Context, client *proxmox.Client, node, daemonType, id string, down bool, action string) cephSafetyReport {
	if (action != "stop" && action != "restart") || down {
		return cephSafetyReport{}
	}
	return askCmdSafety(ctx, client, node, daemonType, id, "stop")
}

// askCmdSafety puts one cmd-safety question (action stop or destroy) and
// words a failure to get an answer as a report.
func askCmdSafety(ctx context.Context, client *proxmox.Client, node, daemonType, id, cmdAction string) cephSafetyReport {
	ctx, cancel := context.WithTimeout(ctx, cephSafetyTimeout)
	defer cancel()
	verdict, err := client.CephCmdSafety(ctx, node, daemonType, id, cmdAction)
	if err != nil {
		slog.Warn("ceph cmd-safety could not be asked", "node", node, "daemon", daemonType+"."+id, "error", err)
		return cephSafetyReport{Asked: true, Error: "Ceph could not be asked whether this is safe " +
			"(no active manager, the host unreachable, or the API token lacking Sys.Audit on /)."}
	}
	return cephSafetyReport{Asked: true, Safe: bool(verdict.Safe), Status: verdict.Status}
}

// GetOSDPreflight handles
// GET /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/preflight?action=out
func (h *CephHandler) GetOSDPreflight(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	osdID := int(p.Int("osd_id"))
	// The schema's enum is CephOSDActions and its default is "out", so the
	// hand-rolled membership check and the c.Query default are both gone.
	action := p.String("action")

	octx, err := h.loadOSDContext(c, clusterID, osdID)
	if err != nil {
		return err
	}

	// Pool constraints are what turn OSD counts into a redundancy verdict, but a
	// failure to read them must not block the pre-flight: report what we have
	// and let evaluateOSDPreflight flag the gap.
	pools, poolErr := octx.client.GetCephPools(c.Context(), octx.queryNode)
	if poolErr != nil {
		pools = nil
	}

	constraints := make([]cephPoolConstraint, 0, len(pools))
	for _, pool := range pools {
		constraints = append(constraints, cephPoolConstraint{
			PoolName: pool.PoolName,
			Size:     int(pool.Size),
			MinSize:  int(pool.MinSize),
		})
	}

	pf := evaluateOSDPreflight(osdID, action, octx.osds, constraints, poolErr != nil)
	if action == "stop" || action == "restart" {
		var report cephSafetyReport
		if node, nodeErr := h.daemonNode(c, clusterID, octx.target); nodeErr != nil {
			report = cephSafetyReport{Asked: true, Error: nodeErr.Error()}
			var fe *fiber.Error
			if errors.As(nodeErr, &fe) {
				report.Error = fe.Message
			}
		} else {
			report = askCephSafety(c.Context(), octx.client, node, octx.target, action)
		}
		pf.CephSafety = &report
	}
	return c.JSON(pf)
}

// evaluateOSDPreflight projects the cluster's redundancy state forward across
// the requested action. It is a pure function so the (fiddly) counting rules can
// be unit-tested without a Proxmox cluster.
//
// The host-level reasoning assumes Ceph's default host failure domain: with
// size=3 across 3 hosts, a pool keeps one replica per host, so the number of
// hosts still serving data — not the raw OSD count — is what bounds redundancy.
// Clusters using an osd or rack failure domain will see a conservative estimate.
func evaluateOSDPreflight(osdID int, action string, osds []cephOSDResponse, pools []cephPoolConstraint, poolsUnavailable bool) cephOSDPreflight {
	pf := cephOSDPreflight{
		OSDID:      osdID,
		Action:     action,
		Disruptive: cephDisruptiveOSDActions[action],
		Severity:   cephPreflightOK,
		OSDsTotal:  len(osds),
		Pools:      pools,
		Warnings:   []string{},
	}

	servingHosts := make(map[string]struct{})
	hostsAfter := make(map[string]struct{})
	var alreadyDegraded []string

	for _, o := range osds {
		bucket := osdHostBucket(o)
		serving := o.Up == 1 && o.In == 1
		if serving {
			pf.OSDsServing++
			servingHosts[bucket] = struct{}{}
		} else if o.ID != osdID {
			alreadyDegraded = append(alreadyDegraded, fmt.Sprintf("osd.%d (%s)", o.ID, osdStateLabel(o)))
		}

		if o.ID == osdID {
			serving = osdServingAfter(o, action)
		}
		if serving {
			pf.OSDsServingAfter++
			hostsAfter[bucket] = struct{}{}
		}
	}
	pf.HostsServing = len(servingHosts)
	pf.HostsServingAfter = len(hostsAfter)

	for _, p := range pools {
		if p.Size > pf.MaxPoolSize {
			pf.MaxPoolSize = p.Size
		}
		if p.MinSize > pf.MaxPoolMinSize {
			pf.MaxPoolMinSize = p.MinSize
		}
	}

	// Grade the action's delta, not the cluster's current state. Stopping a
	// daemon that is already out — the second step of the ordinary
	// drain-then-swap-the-disk path — costs no redundancy, and must not inherit
	// the alarm for degradation it did not cause. An advisory check that cries
	// wolf on the safe steps gets clicked through on the dangerous one. Only an
	// action that removes no serving OSD is exempt: one that removes a serving
	// OSD from a host that has others still costs redundancy the host count hides.
	if !pf.Disruptive || pf.OSDsServingAfter >= pf.OSDsServing {
		return pf
	}

	// A successful read that yields no usable size/min_size is as uninformative
	// as a failed one; only a cluster with genuinely no pools is safely "ok".
	if len(pools) > 0 && pf.MaxPoolSize == 0 {
		poolsUnavailable = true
	}

	// The absolute host-count grading applies only when the host count drops:
	// an OSD-domain cluster on one host would otherwise grade every stop critical.
	hostsDrop := pf.HostsServingAfter < pf.HostsServing
	switch {
	case !hostsDrop:
	case pf.MaxPoolMinSize > 0 && pf.HostsServingAfter < pf.MaxPoolMinSize:
		pf.Severity = cephPreflightCritical
		pf.Warnings = append(pf.Warnings, fmt.Sprintf(
			"Only %s would still be serving data, below the highest pool min_size (%d). "+
				"PGs can drop under min_size and guest I/O on affected pools will stall until an OSD returns.",
			pluralHosts(pf.HostsServingAfter), pf.MaxPoolMinSize))
	case pf.MaxPoolSize > 0 && pf.HostsServingAfter < pf.MaxPoolSize:
		pf.Severity = cephPreflightWarning
		pf.Warnings = append(pf.Warnings, fmt.Sprintf(
			"%s would still be serving data, below the highest pool size (%d). "+
				"Pools will run degraded and Ceph cannot restore full redundancy until another host has an OSD in.",
			pluralHosts(pf.HostsServingAfter), pf.MaxPoolSize))
	}

	if poolsUnavailable {
		pf.Severity = maxSeverity(pf.Severity, cephPreflightWarning)
		pf.Warnings = append(pf.Warnings,
			"Pool size/min_size could not be read, so the redundancy impact of this action is unknown.")
	}

	if len(alreadyDegraded) > 0 {
		sort.Strings(alreadyDegraded)
		pf.Severity = maxSeverity(pf.Severity, cephPreflightWarning)
		pf.Warnings = append(pf.Warnings, fmt.Sprintf(
			"The cluster is already degraded: %s. Recovery is likely still in progress.",
			joinList(alreadyDegraded)))
	}

	if action == "restart" && pf.Severity != cephPreflightOK {
		pf.Warnings = append(pf.Warnings,
			"A restart takes the OSD down only briefly, but the impact above applies for its duration.")
	}

	return pf
}

// osdServingAfter reports whether the target OSD would still be holding live
// data once the action completes. restart counts as not serving: the daemon does
// go down, just briefly.
func osdServingAfter(o cephOSDResponse, action string) bool {
	switch action {
	case "out", "stop", "restart":
		return false
	case "in":
		return o.Up == 1
	case "start":
		return o.In == 1
	}
	return o.Up == 1 && o.In == 1
}

// addRedundancySnapshot records how much of the cluster was serving data when
// the action was dispatched. The feature deliberately lets operators proceed
// past a critical pre-flight, so the audit row is the only place that can later
// answer whether osd.4 was stopped on a healthy cluster or on the last host
// still holding a replica. The counts come from the OSD tree already fetched —
// no extra Proxmox round-trip, and no pool data, so they are exact either way.
func addRedundancySnapshot(dst map[string]any, osdID int, action string, osds []cephOSDResponse) {
	snapshot := evaluateOSDPreflight(osdID, action, osds, nil, false)
	dst["osds_serving"] = snapshot.OSDsServing
	dst["osds_serving_after"] = snapshot.OSDsServingAfter
	dst["hosts_serving"] = snapshot.HostsServing
	dst["hosts_serving_after"] = snapshot.HostsServingAfter
}

// osdHostBucket keys an OSD by its failure domain. An OSD whose host Ceph did
// not report cannot be shown to share a host with any other, so it counts as its
// own bucket — collapsing every unreported OSD into a single empty-string host
// would fabricate a redundancy cliff on a healthy cluster.
func osdHostBucket(o cephOSDResponse) string {
	if o.Host == "" {
		return "\x00unknown-host/osd." + strconv.Itoa(o.ID)
	}
	return o.Host
}

func osdStateLabel(o cephOSDResponse) string {
	switch {
	case o.Up != 1 && o.In != 1:
		return "down and out"
	case o.Up != 1:
		return "down"
	default:
		return "out"
	}
}

func pluralHosts(n int) string {
	if n == 1 {
		return "1 host"
	}
	return fmt.Sprintf("%d hosts", n)
}

// joinList renders "a", "a and b", or "a, b and c".
func joinList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	head := items[:len(items)-1]
	out := ""
	for i, s := range head {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out + " and " + items[len(items)-1]
}

var cephSeverityRank = map[string]int{
	cephPreflightOK:       0,
	cephPreflightWarning:  1,
	cephPreflightCritical: 2,
}

func maxSeverity(a, b string) string {
	if cephSeverityRank[b] > cephSeverityRank[a] {
		return b
	}
	return a
}

// --- Action endpoints ---

// SetOSDIn handles POST /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/in
func (h *CephHandler) SetOSDIn(c fiber.Ctx, p *apischema.Params) error {
	return h.osdMembershipAction(c, p, "in")
}

// SetOSDOut handles POST /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/out
func (h *CephHandler) SetOSDOut(c fiber.Ctx, p *apischema.Params) error {
	return h.osdMembershipAction(c, p, "out")
}

// osdMembershipAction marks an OSD in or out. Ceph applies these immediately and
// returns no UPID, so they are recorded with AuditLog rather than TrackTask.
func (h *CephHandler) osdMembershipAction(c fiber.Ctx, p *apischema.Params, action string) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	osdID := int(p.Int("osd_id"))

	octx, err := h.loadOSDContext(c, clusterID, osdID)
	if err != nil {
		return err
	}

	switch action {
	case "in":
		err = octx.client.SetCephOSDIn(c.Context(), octx.queryNode, osdID)
	case "out":
		err = octx.client.SetCephOSDOut(c.Context(), octx.queryNode, osdID)
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Invalid action")
	}
	if err != nil {
		return mapProxmoxError(err)
	}

	osdName := osdDisplayName(octx.target)
	detail := map[string]any{
		"osd_id": osdID,
		"osd":    osdName,
		"host":   octx.target.Host,
		"node":   octx.queryNode,
	}
	addRedundancySnapshot(detail, osdID, action, octx.osds)
	details, _ := json.Marshal(detail)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ceph_osd", strconv.Itoa(osdID), "osd_"+action, details)

	return c.JSON(osdActionResponse{
		Status: "applied",
		OSD:    osdName,
		Action: action,
		Node:   octx.queryNode,
	})
}

// StartOSD handles POST /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/start
func (h *CephHandler) StartOSD(c fiber.Ctx, p *apischema.Params) error {
	return h.osdDaemonAction(c, p, "start", false)
}

// StopOSD handles POST /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/stop
func (h *CephHandler) StopOSD(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.osdDaemonAction(c, p, "stop", override)
}

// RestartOSD handles POST /api/v1/clusters/:cluster_id/ceph/osds/:osd_id/restart
func (h *CephHandler) RestartOSD(c fiber.Ctx, p *apischema.Params) error {
	override, _ := p.OptBool("override_ceph_safety")
	return h.osdDaemonAction(c, p, "restart", override)
}

// osdDaemonAction starts, stops or restarts an OSD daemon. Proxmox returns a
// UPID for these, so the result is recorded via TrackTask. overrideCephSafety is
// the caller's override_ceph_safety, read by the stop and restart handlers (the
// start route does not declare it).
func (h *CephHandler) osdDaemonAction(c fiber.Ctx, p *apischema.Params, action string, overrideCephSafety bool) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	osdID := int(p.Int("osd_id"))

	octx, err := h.loadOSDContext(c, clusterID, osdID)
	if err != nil {
		return err
	}

	// systemd runs on the OSD's own host, so unlike in/out this cannot be sent
	// to whichever node answered the read.
	node, err := h.daemonNode(c, clusterID, octx.target)
	if err != nil {
		return err
	}

	// Ask Ceph before a stop or restart of an OSD that is up, as Proxmox's own
	// console does before a stop. A "not safe" or a question that could not be
	// put needs the caller's explicit override_ceph_safety, which is recorded.
	extra := map[string]any{"osd_id": osdID}
	if action == "stop" || action == "restart" {
		report := askCephSafety(c.Context(), octx.client, node, octx.target, action)
		if report.Asked && (report.Error != "" || !report.Safe) {
			if !overrideCephSafety {
				return cephSafetyRefusal(octx.target, action, report)
			}
			extra["ceph_safety_override"] = true
			extra["ceph_safe"] = report.Safe && report.Error == ""
			extra["ceph_status"] = auditSafe(report.Status)
			if report.Error != "" {
				extra["ceph_status"] = "Ceph could not be asked"
			}
		}
	}

	osdName := osdDisplayName(octx.target)
	upid, err := octx.client.CephServiceAction(c.Context(), node, "osd."+strconv.Itoa(osdID), action)
	if err != nil {
		// A used override is never unrecorded, even when the dispatch failed.
		if extra["ceph_safety_override"] == true {
			extra["failed"] = true
			details, _ := json.Marshal(extra)
			// Its own action: "osd_stop" would read as a stop that happened and
			// let the change classifier credit it with an unrelated OSD going down.
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "ceph_osd", strconv.Itoa(osdID), "osd_"+action+"_failed", details)
		}
		return mapProxmoxError(err)
	}

	addRedundancySnapshot(extra, osdID, action, octx.osds)

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         node,
		ResourceType: "ceph_osd",
		ResourceID:   strconv.Itoa(osdID),
		ResourceName: osdName,
		Action:       "osd_" + action,
		UPID:         upid,
		Description:  fmt.Sprintf("%s Ceph %s on %s", actionVerb(action), osdName, node),
		Extra:        extra,
	})

	return c.JSON(osdActionResponse{
		Status: "dispatched",
		OSD:    osdName,
		Action: action,
		Node:   node,
		UPID:   upid,
	})
}

// cephSafetyRefusal is the 409 (Ceph says no) or 503 (Ceph could not be asked)
// of a stop or restart sent without override_ceph_safety.
func cephSafetyRefusal(osd cephOSDResponse, action string, report cephSafetyReport) error {
	return cephDaemonSafetyRefusal(osdDisplayName(osd), action, report)
}

// cephDaemonSafetyRefusal is cephSafetyRefusal for a daemon named name ("osd.3", "mon.pve-01").
func cephDaemonSafetyRefusal(name, action string, report cephSafetyReport) error {
	if report.Error != "" {
		return slugError{slug: CephSafetyUnavailableCode, err: fiber.NewError(fiber.StatusServiceUnavailable,
			report.Error+CephSafetyAPIHint)}
	}
	text := strings.TrimSpace(report.Status)
	if text == "" {
		text = "Ceph reports that it is not safe."
	}
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	return slugError{slug: CephNotOKToStopCode, err: fiber.NewError(fiber.StatusConflict,
		"Ceph says it is not safe to "+action+" "+name+": "+text+
			CephSafetyAPIHint)}
}

// --- Helpers ---

// osdContext bundles what the OSD lifecycle handlers need: a client for the
// cluster, the OSD tree as of this request, and the targeted OSD.
type osdContext struct {
	client *proxmox.Client
	// queryNode is the node that answered the tree read, so it runs Ceph: it
	// addresses the cluster-wide (mon) commands.
	queryNode string
	osds      []cephOSDResponse
	target    cephOSDResponse
}

// loadOSDContext resolves the cluster's OSD tree and locates the target OSD.
// Reading the tree first is what lets the handlers route daemon actions to the
// right host and reject IDs that do not exist, instead of forwarding them to
// Proxmox and surfacing its error.
func (h *CephHandler) loadOSDContext(c fiber.Ctx, clusterID uuid.UUID, osdID int) (*osdContext, error) {
	// A read: the walk moves on from a node without Ceph, and the client and
	// node that answered serve the pool read and in/out after it.
	osdResp, pxClient, nodeName, err := cephWalk(h, c, clusterID, false, (*proxmox.Client).GetCephOSDs)
	if err != nil {
		return nil, err
	}

	osds := flattenOSDTree(&osdResp.Root)
	for _, o := range osds {
		if o.ID == osdID {
			return &osdContext{client: pxClient, queryNode: nodeName, osds: osds, target: o}, nil
		}
	}
	return nil, fiber.NewError(fiber.StatusNotFound, fmt.Sprintf("OSD %d not found in this cluster", osdID))
}

// daemonNode resolves the cluster node running the target OSD's daemon.
func (h *CephHandler) daemonNode(c fiber.Ctx, clusterID uuid.UUID, osd cephOSDResponse) (string, error) {
	return h.cephDaemonHost(c, clusterID, osdDisplayName(osd), osd.Host)
}

// cephDaemonHost resolves the cluster node running the daemon called label
// ("osd.3", "mon.pve-01"). The host comes from Ceph's own data, operator-controlled
// text that would land in the request path, so it is matched against the
// cluster's known nodes rather than forwarded on trust.
func (h *CephHandler) cephDaemonHost(c fiber.Ctx, clusterID uuid.UUID, label, host string) (string, error) {
	if host == "" {
		return "", fiber.NewError(fiber.StatusUnprocessableEntity, fmt.Sprintf(
			"Cannot determine which node runs %s — Ceph reported no host for it", label))
	}

	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to list cluster nodes")
	}
	for _, n := range nodes {
		if n.Name == host {
			return n.Name, nil
		}
	}
	return "", fiber.NewError(fiber.StatusUnprocessableEntity, fmt.Sprintf(
		"Ceph reports %s on host %q, which is not a known node in this cluster", label, host))
}

// osdDisplayName prefers the CRUSH name ("osd.3") and falls back to composing
// one, since the tree occasionally omits it for down OSDs.
func osdDisplayName(o cephOSDResponse) string {
	if o.Name != "" {
		return o.Name
	}
	return "osd." + strconv.Itoa(o.ID)
}

func actionVerb(action string) string {
	switch action {
	case "start":
		return "Start"
	case "stop":
		return "Stop"
	case "restart":
		return "Restart"
	}
	return action
}
