package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// CephHandler handles Ceph monitoring endpoints.
type CephHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
	noCeph        *noCephMemo
}

// NewCephHandler creates a new Ceph handler.
func NewCephHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *CephHandler {
	return &CephHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub, noCeph: newNoCephMemo(time.Now)}
}

// --- Response types ---

type cephStatusResponse struct {
	Health cephHealthResponse `json:"health"`
	PGMap  cephPGMapResponse  `json:"pgmap"`
	OSDMap cephOSDMapResponse `json:"osdmap"`
	MonMap cephMonMapResponse `json:"monmap"`
	// The daemons' maps, as the Services panel reads them (12.24).
	QuorumNames []string            `json:"quorum_names"`
	MgrMap      *cephMgrMapResponse `json:"mgrmap,omitempty"`
	FSMap       *cephFSMapResponse  `json:"fsmap,omitempty"`
}

type cephHealthResponse struct {
	Status string                        `json:"status"`
	Checks []proxmox.CephHealthCheckItem `json:"checks"`
	// Mutes are Ceph's health mutes, never null.
	Mutes []proxmox.CephHealthMute `json:"mutes"`
}

type cephPGMapResponse struct {
	BytesUsed    int64 `json:"bytes_used"`
	BytesAvail   int64 `json:"bytes_avail"`
	BytesTotal   int64 `json:"bytes_total"`
	ReadBytesSec int64 `json:"read_bytes_sec"`
	WritBytesSec int64 `json:"write_bytes_sec"`
	ReadOpPerSec int64 `json:"read_op_per_sec"`
	WritOpPerSec int64 `json:"write_op_per_sec"`
	NumPGs       int   `json:"num_pgs"`
	// PGsByState is Ceph's own pgs_by_state, as Proxmox relays it: each state
	// string ("active+clean", "active+undersized+degraded") with its PG count.
	// Never null, so "no states" and "not reported" read the same.
	PGsByState []proxmox.PGStateCount `json:"pgs_by_state"`
	// The objects to recover and the recovery rates, each left out while Ceph
	// reports none, as Proxmox's Status panel reads them.
	DegradedObjects         *int `json:"degraded_objects,omitempty"`
	DegradedTotal           *int `json:"degraded_total,omitempty"`
	MisplacedObjects        *int `json:"misplaced_objects,omitempty"`
	MisplacedTotal          *int `json:"misplaced_total,omitempty"`
	UnfoundObjects          *int `json:"unfound_objects,omitempty"`
	UnfoundTotal            *int `json:"unfound_total,omitempty"`
	RecoveringBytesPerSec   *int `json:"recovering_bytes_per_sec,omitempty"`
	RecoveringObjectsPerSec *int `json:"recovering_objects_per_sec,omitempty"`
}

type cephOSDMapResponse struct {
	NumOSDs   int  `json:"num_osds"`
	NumUpOSDs int  `json:"num_up_osds"`
	NumInOSDs int  `json:"num_in_osds"`
	Full      bool `json:"full"`
	NearFull  bool `json:"nearfull"`
}

type cephMonMapResponse struct {
	NumMons int `json:"num_mons"`
}

type cephOSDResponse struct {
	ID          int     `json:"id"`
	Name        string  `json:"name"`
	Host        string  `json:"host"`
	Up          int     `json:"up"`
	In          int     `json:"in"`
	Status      string  `json:"status"`
	CrushWeight float64 `json:"crush_weight"`
	// The rest of what Proxmox's OSD tree shows, in its spelling and each left
	// out when Proxmox sends none. HostVersion is the version installed on the
	// OSD's host, which Proxmox gives on the host bucket as version.
	DeviceClass      string   `json:"device_class,omitempty"`
	OSDType          string   `json:"osdtype,omitempty"`
	BlfsDev          string   `json:"blfsdev,omitempty"`
	DBDev            string   `json:"dbdev,omitempty"`
	WALDev           string   `json:"waldev,omitempty"`
	Reweight         *float64 `json:"reweight,omitempty"`
	PGs              *int     `json:"pgs,omitempty"`
	TotalSpace       *int     `json:"total_space,omitempty"`
	BytesUsed        *int     `json:"bytes_used,omitempty"`
	PercentUsed      *float64 `json:"percent_used,omitempty"`
	ApplyLatencyMS   *float64 `json:"apply_latency_ms,omitempty"`
	CommitLatencyMS  *float64 `json:"commit_latency_ms,omitempty"`
	CephVersion      string   `json:"ceph_version,omitempty"`
	CephVersionShort string   `json:"ceph_version_short,omitempty"`
	HostVersion      string   `json:"host_version,omitempty"`
}

type cephPoolResponse struct {
	PoolName    string  `json:"pool_name"`
	Pool        int     `json:"pool"`
	Size        int     `json:"size"`
	MinSize     int     `json:"min_size"`
	PGNum       int     `json:"pg_num"`
	PGAutoScale string  `json:"pg_autoscale_mode"`
	CrushRule   int     `json:"crush_rule"`
	BytesUsed   int64   `json:"bytes_used"`
	PercentUsed float64 `json:"percent_used"`
	// The rest of what Proxmox's Pools grid shows (pve-manager Pool.pm lspools),
	// each left out when Proxmox sends none: the type (replicated, erasure or
	// unknown), the rule's name, the autoscaler's optimal PG count, the targets
	// and Ceph's application map ({"rbd":{}}), kept as Ceph has it.
	Type                string          `json:"type,omitempty"`
	PGNumMin            int             `json:"pg_num_min,omitempty"`
	PGNumFinal          *int            `json:"pg_num_final,omitempty"`
	CrushRuleName       string          `json:"crush_rule_name,omitempty"`
	TargetSize          *int            `json:"target_size,omitempty"`
	TargetSizeRatio     *float64        `json:"target_size_ratio,omitempty"`
	ApplicationMetadata json.RawMessage `json:"application_metadata,omitempty"`
}

// cephPoolStatusResponse is one pool's settings as its status read has them,
// for the pool Edit dialog. The rule is named crush_rule_name, the spelling
// the create and update bodies take, where Proxmox's status says crush_rule.
type cephPoolStatusResponse struct {
	Name            string   `json:"name"`
	ID              int      `json:"id"`
	Size            int      `json:"size"`
	MinSize         int      `json:"min_size"`
	PGNum           int      `json:"pg_num"`
	PGNumMin        *int     `json:"pg_num_min,omitempty"`
	PGPNum          int      `json:"pgp_num"`
	CrushRuleName   string   `json:"crush_rule_name,omitempty"`
	PGAutoScale     string   `json:"pg_autoscale_mode,omitempty"`
	TargetSize      *int     `json:"target_size,omitempty"`
	TargetSizeRatio *float64 `json:"target_size_ratio,omitempty"`
}

type cephMonResponse struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
	Host string `json:"host"`
	Rank int    `json:"rank"`
	// The rest of Proxmox's monitor list: whether it is in the quorum, its
	// state (running, stopped, unknown) and version, and whether its unit is
	// enabled and its data directory exists on the host.
	Quorum           bool   `json:"quorum"`
	State            string `json:"state,omitempty"`
	CephVersion      string `json:"ceph_version,omitempty"`
	CephVersionShort string `json:"ceph_version_short,omitempty"`
	Service          bool   `json:"service"`
	DirExists        bool   `json:"direxists"`
}

type cephFSResponse struct {
	Name     string `json:"name"`
	MetaPool string `json:"metadata_pool"`
	DataPool string `json:"data_pool"`
	// Every data pool and the pools' ids, left out by Proxmox before 9.1.18.
	MetaPoolID  *int     `json:"metadata_pool_id,omitempty"`
	DataPools   []string `json:"data_pools,omitempty"`
	DataPoolIDs []int    `json:"data_pool_ids,omitempty"`
}

type cephCrushRuleResponse struct {
	Name string `json:"name"`
}

// cephPoolActionResponse is returned by pool create and delete. Both are
// dispatched as Proxmox tasks, so the UPID is the caller's handle on the
// outcome; neither operation has finished when the response is written.
type cephPoolActionResponse struct {
	Status string `json:"status"`
	Name   string `json:"name"`
	Node   string `json:"node"`
	UPID   string `json:"upid"`
}

// --- Live Proxmox proxy endpoints ---

// GetStatus handles GET /api/v1/clusters/:cluster_id/ceph/status
func (h *CephHandler) GetStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	status, err := h.readCephStatus(c, clusterID)
	if err != nil {
		return err
	}

	mutes := status.Health.Mutes
	if mutes == nil {
		mutes = []proxmox.CephHealthMute{}
	}
	pg := status.PGMap
	return c.JSON(cephStatusResponse{
		Health: cephHealthResponse{
			Status: status.Health.Status,
			Checks: status.Health.NormalizedChecks(),
			Mutes:  mutes,
		},
		PGMap: cephPGMapResponse{
			BytesUsed:               pg.BytesUsed,
			BytesAvail:              pg.BytesAvail,
			BytesTotal:              pg.BytesTotal,
			ReadBytesSec:            pg.ReadBytesSec,
			WritBytesSec:            pg.WritBytesSec,
			ReadOpPerSec:            pg.ReadOpPerSec,
			WritOpPerSec:            pg.WritOpPerSec,
			NumPGs:                  pg.NumPGs,
			PGsByState:              pgStates(pg.PGsPerState),
			DegradedObjects:         flexIntPtr(pg.DegradedObjects),
			DegradedTotal:           flexIntPtr(pg.DegradedTotal),
			MisplacedObjects:        flexIntPtr(pg.MisplacedObjects),
			MisplacedTotal:          flexIntPtr(pg.MisplacedTotal),
			UnfoundObjects:          flexIntPtr(pg.UnfoundObjects),
			UnfoundTotal:            flexIntPtr(pg.UnfoundTotal),
			RecoveringBytesPerSec:   flexIntPtr(pg.RecoveringBytesPerSec),
			RecoveringObjectsPerSec: flexIntPtr(pg.RecoveringObjectsPerSec),
		},
		OSDMap: cephOSDMapResponse{
			NumOSDs:   status.OSDMap.NumOSDs,
			NumUpOSDs: status.OSDMap.NumUpOSDs,
			NumInOSDs: status.OSDMap.NumInOSDs,
			// Current Ceph says full and near full only as health checks: its
			// osdmap summary no longer has the two keys.
			Full:     status.OSDMap.Full || cephCheckRaised(status.Health, "OSD_FULL"),
			NearFull: status.OSDMap.NearFull || cephCheckRaised(status.Health, "OSD_NEARFULL"),
		},
		MonMap:      cephMonMapResponse{NumMons: status.MonMap.MonCount()},
		QuorumNames: cephQuorumNames(status),
		MgrMap:      cephMgrMapOf(status.MgrMap),
		FSMap:       cephFSMapOf(status.FSMap),
	})
}

// cephCheckRaised reports whether Ceph raises the health check code, unmuted.
func cephCheckRaised(health proxmox.CephHealth, code string) bool {
	check, ok := health.Checks[code]
	return ok && !bool(check.Muted)
}

// ListOSDs handles GET /api/v1/clusters/:cluster_id/ceph/osds
func (h *CephHandler) ListOSDs(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	osdResp, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephOSDs)
	if err != nil {
		return err
	}

	osds := flattenOSDTree(&osdResp.Root)
	return RespondItems(c, osds)
}

// flattenOSDTree walks the OSD tree and returns flat OSD entries.
func flattenOSDTree(node *proxmox.CephOSDTreeNode) []cephOSDResponse {
	return appendTreeOSDs(nil, node, "", "")
}

// appendTreeOSDs walks the CRUSH tree carrying the enclosing host bucket's name
// and installed version down, so OSDs that don't repeat the name inline still
// resolve to a node — the OSD lifecycle handlers address daemon actions by
// host, so this must be populated.
func appendTreeOSDs(dst []cephOSDResponse, node *proxmox.CephOSDTreeNode, host, hostVersion string) []cephOSDResponse {
	if node.Type == "host" && node.Name != "" {
		host, hostVersion = node.Name, node.Version
	}
	if node.Type == "osd" {
		osdHost := node.Host
		if osdHost == "" {
			osdHost = host
		}
		dst = append(dst, cephOSDResponse{
			ID:               int(node.ID),
			Name:             node.Name,
			Host:             osdHost,
			Up:               boolToInt(node.Status == "up"),
			In:               boolToInt(node.IsIn()),
			Status:           node.Status,
			CrushWeight:      node.CrushWeight,
			DeviceClass:      node.DeviceClass,
			OSDType:          node.OSDType,
			BlfsDev:          node.BlfsDev,
			DBDev:            node.DBDev,
			WALDev:           node.WALDev,
			Reweight:         node.Reweight.Ptr(),
			PGs:              flexIntPtr(node.PGs),
			TotalSpace:       flexIntPtr(node.TotalSpace),
			BytesUsed:        flexIntPtr(node.BytesUsed),
			PercentUsed:      node.PercentUsed.Ptr(),
			ApplyLatencyMS:   node.ApplyLatencyMS.Ptr(),
			CommitLatencyMS:  node.CommitLatencyMS.Ptr(),
			CephVersion:      node.CephVersion,
			CephVersionShort: node.CephVersionShort,
			HostVersion:      hostVersion,
		})
	}
	for i := range node.Children {
		dst = appendTreeOSDs(dst, &node.Children[i], host, hostVersion)
	}
	return dst
}

// pgStates is states as given, or an empty list in place of a missing one.
func pgStates(states []proxmox.PGStateCount) []proxmox.PGStateCount {
	if states == nil {
		return []proxmox.PGStateCount{}
	}
	return states
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ListPools handles GET /api/v1/clusters/:cluster_id/ceph/pools
func (h *CephHandler) ListPools(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	pools, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephPools)
	if err != nil {
		return err
	}

	resp := make([]cephPoolResponse, len(pools))
	for i, pool := range pools {
		resp[i] = cephPoolResponse{
			PoolName:            pool.PoolName,
			Pool:                int(pool.Pool),
			Size:                int(pool.Size),
			MinSize:             int(pool.MinSize),
			PGNum:               int(pool.PGNum),
			PGAutoScale:         pool.PGAutoScale,
			CrushRule:           int(pool.CrushRule),
			BytesUsed:           pool.BytesUsed,
			PercentUsed:         pool.PercentUsed,
			Type:                pool.Type,
			PGNumMin:            int(pool.PGNumMin),
			PGNumFinal:          flexIntPtr(pool.PGNumFinal),
			CrushRuleName:       pool.CrushRuleName,
			TargetSize:          flexIntPtr(pool.TargetSize),
			TargetSizeRatio:     pool.TargetSizeRatio.Ptr(),
			ApplicationMetadata: pool.ApplicationMetadata,
		}
	}
	return RespondItems(c, resp)
}

// flexIntPtr is the number, or nil when Proxmox sent none.
func flexIntPtr(v *proxmox.FlexInt) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// GetPoolStatus handles GET /api/v1/clusters/:cluster_id/ceph/pools/:pool_name/status
func (h *CephHandler) GetPoolStatus(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// Decoded as DeletePool decodes it; see there.
	poolName, err := accessParam(p.String("pool_name"), "pool name")
	if err != nil {
		return err
	}

	status, err := cephRead(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, node string) (*proxmox.CephPoolStatus, error) {
		return px.GetCephPoolStatus(ctx, node, poolName)
	})
	if err != nil {
		return err
	}
	return c.JSON(cephPoolStatusResponse{
		Name:            status.Name,
		ID:              int(status.ID),
		Size:            int(status.Size),
		MinSize:         int(status.MinSize),
		PGNum:           int(status.PGNum),
		PGNumMin:        flexIntPtr(status.PGNumMin),
		PGPNum:          int(status.PGPNum),
		CrushRuleName:   status.CrushRule.String(),
		PGAutoScale:     status.PGAutoScale,
		TargetSize:      flexIntPtr(status.TargetSize),
		TargetSizeRatio: status.TargetSizeRatio.Ptr(),
	})
}

// ListMonitors handles GET /api/v1/clusters/:cluster_id/ceph/monitors
func (h *CephHandler) ListMonitors(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	mons, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephMonitors)
	if err != nil {
		return err
	}

	resp := make([]cephMonResponse, len(mons))
	for i, m := range mons {
		resp[i] = cephMonResponse{
			Name:             m.Name,
			Addr:             m.Addr,
			Host:             m.Host,
			Rank:             int(m.Rank),
			Quorum:           bool(m.Quorum),
			State:            m.State,
			CephVersion:      m.CephVersion,
			CephVersionShort: m.CephVersionShort,
			Service:          bool(m.Service),
			DirExists:        bool(m.DirExists),
		}
	}
	return RespondItems(c, resp)
}

// ListFS handles GET /api/v1/clusters/:cluster_id/ceph/fs
func (h *CephHandler) ListFS(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	fs, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephFS)
	if err != nil {
		return err
	}

	resp := make([]cephFSResponse, len(fs))
	for i, f := range fs {
		resp[i] = cephFSResponse{
			Name:       f.Name,
			MetaPool:   f.MetaPool,
			DataPool:   f.DataPool,
			MetaPoolID: flexIntPtr(f.MetaPoolID),
			DataPools:  f.DataPools,
		}
		for _, id := range f.DataPoolIDs {
			resp[i].DataPoolIDs = append(resp[i].DataPoolIDs, int(id))
		}
	}
	return RespondItems(c, resp)
}

// ListCrushRules handles GET /api/v1/clusters/:cluster_id/ceph/rules
func (h *CephHandler) ListCrushRules(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	rules, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephCrushRules)
	if err != nil {
		return err
	}

	resp := make([]cephCrushRuleResponse, len(rules))
	for i, r := range rules {
		resp[i] = cephCrushRuleResponse{Name: r.Name}
	}
	return RespondItems(c, resp)
}

// cephPoolDefaultsResponse is the cluster's default pool size and min_size,
// null where none is set.
type cephPoolDefaultsResponse struct {
	Size    *int `json:"size"`
	MinSize *int `json:"min_size"`
}

// GetPoolDefaults handles GET /api/v1/clusters/:cluster_id/ceph/pool-defaults
func (h *CephHandler) GetPoolDefaults(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	defaults, err := cephRead(h, c, clusterID, (*proxmox.Client).GetCephPoolDefaults)
	if err != nil {
		return err
	}
	return c.JSON(cephPoolDefaultsResponse{Size: defaults.Size, MinSize: defaults.MinSize})
}

// CreatePool handles POST /api/v1/clusters/:cluster_id/ceph/pools
func (h *CephHandler) CreatePool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	poolName := p.String("name")

	var targetRatio *float64
	if ratio, supplied := p.OptFloat("target_size_ratio"); supplied {
		targetRatio = &ratio
	}
	addStorages := optBoolPtr(p.OptBool("add_storages"))

	params := proxmox.CephPoolCreateParams{
		Name:    poolName,
		Size:    int(p.Int("size")),
		MinSize: int(p.Int("min_size")),
		PGNum:   int(p.Int("pg_num")),
		// crush_rule_name is Nexara's own wire name for this field and
		// differs from PVE's, which is crush_rule. Do not "align" it — the
		// client translates, and the comment on that translation in
		// client_storage.go explains why sending PVE's spelling was the bug.
		Application:     p.String("application"),
		CrushRule:       p.String("crush_rule_name"),
		PGAutoScale:     p.String("pg_autoscale_mode"),
		AddStorages:     addStorages,
		PGNumMin:        optIntPtr(p.OptInt("pg_num_min")),
		TargetSize:      p.String("target_size"),
		TargetSizeRatio: targetRatio,
		ErasureCoding:   p.String("erasure-coding"),
	}
	if params.ErasureCoding != "" {
		if err := proxmox.ValidateCephErasureCoding(params.ErasureCoding); err != nil {
			return mapProxmoxError(err)
		}
	}
	upid, nodeName, err := cephWrite(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, node string) (string, error) {
		return px.CreateCephPool(ctx, node, params)
	})
	if err != nil {
		return err
	}

	extra := map[string]any{
		"size":   p.Int("size"),
		"pg_num": p.Int("pg_num"),
	}
	// The pool's storage, which the dialog asks for by default, is a change to
	// the storage configuration too.
	if addStorages != nil {
		extra["add_storages"] = *addStorages
	}
	if params.ErasureCoding != "" {
		extra["erasure_coding"] = params.ErasureCoding
		if addStorages == nil {
			extra["add_storages"] = true // Proxmox turns it on for an erasure-coded pool
		}
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "ceph_pool",
		ResourceID:   poolName,
		ResourceName: poolName,
		Action:       "create",
		UPID:         upid,
		Description:  fmt.Sprintf("Create Ceph pool %s on %s", poolName, nodeName),
		Extra:        extra,
	})

	// 202, not 201: PVE creates the pool in a background worker, so nothing is
	// created yet at this point. Reporting 201 "created" meant a pool that
	// failed inside the worker was still reported to the operator as a success.
	// The UPID is the handle on the real outcome.
	return c.Status(fiber.StatusAccepted).JSON(cephPoolActionResponse{
		Status: "dispatched",
		Name:   poolName,
		Node:   nodeName,
		UPID:   upid,
	})
}

// DeletePool handles DELETE /api/v1/clusters/:cluster_id/ceph/pools/:pool_name
func (h *CephHandler) DeletePool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	// Fiber decodes only unreserved escapes in a path (v3.6), so what arrives
	// is the client's encodeURIComponent output: "a#b" reaches us as "a%23b".
	// Decode before DeleteCephPool escapes it again, or Proxmox is asked to
	// destroy a pool literally named "a%23b" — and DeleteCephPool's traversal
	// guard would be inspecting the encoded text rather than the name the
	// caller meant, so a "%2E%2E" would satisfy it. Same helper and same ordering
	// as the /access identifiers; accessParam's doc comment carries the
	// reasoning for why the validation stays on the client side of it.
	poolName, err := accessParam(p.String("pool_name"), "pool name")
	if err != nil {
		return err
	}

	removeStorages := optBoolPtr(p.OptBool("remove_storages"))
	upid, nodeName, err := cephWrite(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, node string) (string, error) {
		return px.DeleteCephPool(ctx, node, poolName, proxmox.CephPoolDestroyParams{RemoveStorages: removeStorages})
	})
	if err != nil {
		return err
	}

	var extra map[string]any
	if removeStorages != nil {
		extra = map[string]any{"remove_storages": *removeStorages}
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "ceph_pool",
		ResourceID:   poolName,
		ResourceName: poolName,
		Action:       "delete",
		UPID:         upid,
		Description:  fmt.Sprintf("Destroy Ceph pool %s on %s", poolName, nodeName),
		Extra:        extra,
	})

	// Accepted rather than "deleted" — see CreatePool. The pool and its data are
	// removed by a background worker.
	return c.Status(fiber.StatusAccepted).JSON(cephPoolActionResponse{
		Status: "dispatched",
		Name:   poolName,
		Node:   nodeName,
		UPID:   upid,
	})
}

// UpdatePool handles PUT /api/v1/clusters/:cluster_id/ceph/pools/:pool_name
func (h *CephHandler) UpdatePool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	// Decoded as DeletePool decodes it; see there.
	poolName, err := accessParam(p.String("pool_name"), "pool name")
	if err != nil {
		return err
	}

	params := proxmox.CephPoolSetParams{
		Size:        optIntPtr(p.OptInt("size")),
		MinSize:     optIntPtr(p.OptInt("min_size")),
		PGNum:       optIntPtr(p.OptInt("pg_num")),
		PGNumMin:    optIntPtr(p.OptInt("pg_num_min")),
		PGAutoScale: p.String("pg_autoscale_mode"),
		// Nexara's crush_rule_name, which the client sends as Proxmox's crush_rule.
		CrushRule:   p.String("crush_rule_name"),
		Application: p.String("application"),
		TargetSize:  p.String("target_size"),
	}
	if ratio, supplied := p.OptFloat("target_size_ratio"); supplied {
		params.TargetSizeRatio = &ratio
	}
	// What was asked, for the audit row: none of these keys holds a secret.
	raw, changed := p.Raw(), map[string]any{}
	for _, key := range []string{"size", "min_size", "pg_num", "pg_num_min", "pg_autoscale_mode",
		"crush_rule_name", "application", "target_size", "target_size_ratio"} {
		if p.Has(key) {
			changed[key] = raw[key]
		}
	}

	upid, nodeName, err := cephWrite(h, c, clusterID, func(px *proxmox.Client, ctx context.Context, node string) (string, error) {
		return px.SetCephPool(ctx, node, poolName, params)
	})
	if err != nil {
		return err
	}

	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         nodeName,
		ResourceType: "ceph_pool",
		ResourceID:   poolName,
		ResourceName: poolName,
		Action:       "update",
		UPID:         upid,
		Description:  fmt.Sprintf("Update Ceph pool %s on %s", poolName, nodeName),
		Extra:        map[string]any{"changes": changed},
	})

	// Accepted, as for create: Proxmox applies the settings in a worker.
	return c.Status(fiber.StatusAccepted).JSON(cephPoolActionResponse{
		Status: "dispatched",
		Name:   poolName,
		Node:   nodeName,
		UPID:   upid,
	})
}

// --- Database metric endpoints ---

// cephClusterMetricResponse mirrors a ceph_cluster_metrics sample for the
// history endpoint. It deliberately omits the per-sample health_checks JSONB:
// only the latest health needs reasons, so sending checks for every historical
// row (up to 7 days of samples) would bloat the response for no consumer.
type cephClusterMetricResponse struct {
	Time          time.Time `json:"time"`
	ClusterID     uuid.UUID `json:"cluster_id"`
	HealthStatus  string    `json:"health_status"`
	OSDsTotal     int32     `json:"osds_total"`
	OSDsUp        int32     `json:"osds_up"`
	OSDsIn        int32     `json:"osds_in"`
	PGsTotal      int32     `json:"pgs_total"`
	BytesUsed     int64     `json:"bytes_used"`
	BytesAvail    int64     `json:"bytes_avail"`
	BytesTotal    int64     `json:"bytes_total"`
	ReadOpsSec    int64     `json:"read_ops_sec"`
	WriteOpsSec   int64     `json:"write_ops_sec"`
	ReadBytesSec  int64     `json:"read_bytes_sec"`
	WriteBytesSec int64     `json:"write_bytes_sec"`
}

func toCephClusterMetricResponses(rows []db.GetCephClusterMetricsHistoryRow) []cephClusterMetricResponse {
	out := make([]cephClusterMetricResponse, len(rows))
	for i, m := range rows {
		out[i] = cephClusterMetricResponse{
			// The query aliases the time_bucket expression `bucket`; the DTO
			// is what keeps the JSON key "time".
			Time:          m.Bucket,
			ClusterID:     m.ClusterID,
			HealthStatus:  m.HealthStatus,
			OSDsTotal:     m.OsdsTotal,
			OSDsUp:        m.OsdsUp,
			OSDsIn:        m.OsdsIn,
			PGsTotal:      m.PgsTotal,
			BytesUsed:     m.BytesUsed,
			BytesAvail:    m.BytesAvail,
			BytesTotal:    m.BytesTotal,
			ReadOpsSec:    m.ReadOpsSec,
			WriteOpsSec:   m.WriteOpsSec,
			ReadBytesSec:  m.ReadBytesSec,
			WriteBytesSec: m.WriteBytesSec,
		}
	}
	return out
}

// cephMetricsTimeframes pairs each supported ?timeframe= with its history
// window and the bucket width GetCephClusterMetricsHistory downsamples to.
//
// The two are chosen together on purpose. Samples land once per
// METRICS_COLLECT_INTERVAL — 10s in docker-compose.yml and .env.example — so
// an un-bucketed 7-day window runs to tens of thousands of rows: megabytes of
// JSON, and a browser main thread that stops answering while it parses and
// lays them out. Every pairing here holds window/bucket to a couple of hundred
// points, already finer than the pixels available to draw them.
//
// Deliberately a separate table from datastoreMetricsTimeframes in backup.go
// rather than a shared one, even though the pairings currently agree: the two
// feed different collectors and different charts, and Ceph additionally has
// the ceph_cluster_metrics_5m/_1h rollups it could switch to. Unify them only
// if a third caller appears.
//
// This is a table rather than a switch so TestCephMetricsWindowBounded can
// range over it, and a timeframe added later is covered by that bound without
// anyone remembering to add a test row.
var cephMetricsTimeframes = map[string]struct {
	window        time.Duration
	bucketSeconds int32
}{
	"1h":  {time.Hour, 60},
	"6h":  {6 * time.Hour, 300},
	"24h": {24 * time.Hour, 600},
	"7d":  {7 * 24 * time.Hour, 3600},
}

// CephMetricsTimeframes is the ?timeframe= vocabulary
// GET .../ceph/metrics accepts, ordered shortest window first.
//
// It is exported so the endpoint's declaration in
// internal/api/registry_ceph.go can use it as the parameter's enum: the
// list that validates the request and the table that maps a timeframe to
// its window are then held together by
// TestCephMetricsTimeframesCoverTheTable rather than by whoever remembers
// to edit both.
//
// A slice rather than the map's keys because the docs render it in order,
// and a map gives a different order on every run.
var CephMetricsTimeframes = []string{"1h", "6h", "24h", "7d"}

// CephMetricsDefaultTimeframe is both the documented default for a missing
// ?timeframe= and the fallback cephMetricsWindow applies to an
// unrecognised one; it must be a key of cephMetricsTimeframes.
//
// The declaration states it as the parameter's Default, so the fallback
// below is no longer reachable from an HTTP request — the enum refuses
// anything that is not a key. It stays because cephMetricsWindow is
// called with a stored value elsewhere, and because a lookup that returns
// a zero window on a miss would ask the database for a window ending
// before it started.
const CephMetricsDefaultTimeframe = "1h"

// cephMetricsWindow maps a requested timeframe to its window and bucket width,
// falling back to the default for anything unrecognised.
func cephMetricsWindow(timeframe string) (window time.Duration, bucketSeconds int32) {
	tf, ok := cephMetricsTimeframes[timeframe]
	if !ok {
		tf = cephMetricsTimeframes[CephMetricsDefaultTimeframe]
	}
	return tf.window, tf.bucketSeconds
}

// GetHistorical handles GET /api/v1/clusters/:cluster_id/ceph/metrics
func (h *CephHandler) GetHistorical(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	now := time.Now()
	window, bucketSeconds := cephMetricsWindow(p.String("timeframe"))

	metrics, err := h.queries.GetCephClusterMetricsHistory(c.Context(), db.GetCephClusterMetricsHistoryParams{
		BucketSeconds: bucketSeconds,
		ClusterID:     clusterID,
		StartTime:     now.Add(-window),
		EndTime:       now,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get ceph metrics")
	}

	return RespondItems(c, toCephClusterMetricResponses(metrics))
}

// GetOSDMetrics handles GET /api/v1/clusters/:cluster_id/ceph/osds/metrics
func (h *CephHandler) GetOSDMetrics(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	metrics, err := h.queries.GetLatestCephOSDMetrics(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get OSD metrics")
	}

	return RespondItems(c, metrics)
}

// GetPoolMetrics handles GET /api/v1/clusters/:cluster_id/ceph/pools/metrics
func (h *CephHandler) GetPoolMetrics(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}

	metrics, err := h.queries.GetLatestCephPoolMetrics(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get pool metrics")
	}

	return RespondItems(c, metrics)
}

// --- Helpers ---

// createProxmoxClient creates a Proxmox client for the given cluster.
func (h *CephHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}
