package handlers

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// All four routes are declared in internal/api/registry_pools.go, which states
// their cluster-scoped permission (manage:pool for the three writes, view:pool
// for the read) and their parameters; nothing below re-checks either. The
// LISTING of pools belongs to VMHandler and is declared in registry_vms.go.
//
// What stays here is the audit row and the cluster event each write emits, and
// the mapping of Proxmox's own refusals onto a status code.

// poolAuditTextMax bounds each list value a pool update records:
// the schema allows far more, and an audit row is never trimmed.
const poolAuditTextMax = 1024

// PoolHandler handles resource pool endpoints.
type PoolHandler struct {
	queries       *db.Queries
	encryptionKey string
	eventPub      *events.Publisher
}

// NewPoolHandler creates a new PoolHandler.
func NewPoolHandler(queries *db.Queries, encryptionKey string, eventPub *events.Publisher) *PoolHandler {
	return &PoolHandler{queries: queries, encryptionKey: encryptionKey, eventPub: eventPub}
}

func (h *PoolHandler) createProxmoxClient(c fiber.Ctx, clusterID uuid.UUID) (*proxmox.Client, error) {
	return CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
}

// pveVersion is the cluster's release, which picks the per-pool call form
// (query from 8.1, path before): as Nexara last saw it, or while it has none (a
// cluster just added) as Proxmox answers. Empty when neither can be read, and an
// unknown version takes the query form.
func (h *PoolHandler) pveVersion(c fiber.Ctx, clusterID uuid.UUID, pxClient *proxmox.Client) string {
	if cluster, err := h.queries.GetCluster(c.Context(), clusterID); err == nil {
		if _, _, _, known := proxmox.ParseVersion(cluster.PveVersion); known {
			return cluster.PveVersion
		}
	}
	if v, err := pxClient.GetVersion(c.Context()); err == nil {
		return v.Version
	}
	return ""
}

// CreatePool handles POST /clusters/:cluster_id/pools.
func (h *PoolHandler) CreatePool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	req := proxmox.CreatePoolParams{
		PoolID:  p.String("poolid"),
		Comment: p.String("comment"),
	}
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.CreateResourcePool(c.Context(), req); err != nil {
		return mapDuplicateNameError("A pool with that ID already exists", err)
	}
	details, _ := json.Marshal(map[string]string{"poolid": req.PoolID})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pool", req.PoolID, "created", details)
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindPoolChange, "pool", req.PoolID, "created")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"status": "ok"})
}

// GetPool handles GET /clusters/:cluster_id/pool?pool_id= and the older
// GET /clusters/:cluster_id/pools/:pool_id; pool_id is read the same from either.
func (h *PoolHandler) GetPool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	poolID := p.String("pool_id")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	pool, err := pxClient.GetResourcePool(c.Context(), poolID, h.pveVersion(c, clusterID, pxClient))
	if err != nil {
		return mapProxmoxError(err)
	}
	return c.JSON(pool)
}

// UpdatePool handles PUT /clusters/:cluster_id/pool (pool_id in the body) and the
// older PUT /clusters/:cluster_id/pools/:pool_id.
func (h *PoolHandler) UpdatePool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	poolID := p.String("pool_id")

	req := proxmox.UpdatePoolParams{
		VMs:     p.String("vms"),
		Storage: p.String("storage"),
		Network: p.String("network"),
		Delete:  p.String("delete"),
	}
	// Comment is a *string on purpose: omitting it leaves the stored comment
	// alone, while sending it empty clears it. A plain string would collapse
	// the two and overwrite every pool comment whose editor never touched the
	// field — the same absent-versus-zero distinction the disks/attach `index`
	// incident turned into a destroyed boot disk.
	req.Comment = optStringPtr(p.OptString("comment"))
	// allow-move (pve-manager 8.0.6) goes only to a cluster known to be on
	// CapPoolMove's release; on an older or unknown one Proxmox's own refusal
	// of a guest that is in another pool stands.
	if allow, ok := p.OptBool("allow-move"); ok {
		if cluster, cerr := h.queries.GetCluster(c.Context(), clusterID); cerr == nil &&
			proxmox.VersionAtLeast(cluster.PveVersion, proxmox.CapPoolMove) {
			req.AllowMove = &allow
		}
	}
	// The guests this update adds, as Nexara last saw them, read before the
	// write so the pool each leaves is known. A guest it cannot read is skipped.
	var joining []db.Vm
	if req.VMs != "" && !poolRemoves(req.Delete) {
		for _, id := range pvefield.SplitList(req.VMs) {
			vmid, perr := strconv.ParseInt(id, 10, 32)
			if perr != nil {
				continue
			}
			if vm, verr := h.queries.GetVMByClusterAndVmid(c.Context(), db.GetVMByClusterAndVmidParams{
				ClusterID: clusterID, Vmid: int32(vmid),
			}); verr == nil {
				joining = append(joining, vm)
			}
		}
	}

	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.UpdateResourcePool(c.Context(), poolID, req, h.pveVersion(c, clusterID, pxClient)); err != nil {
		return mapProxmoxError(err)
	}
	// Each guest added is recorded as SetVMPool records a move: its row's pool,
	// and for one that allow-move took out of another pool a set_pool row,
	// which that pool's History lists and which explains the guest leaving it
	// (observer_explain.go). They go before this pool's own row, which stays
	// the latest on its joins.
	moves := req.AllowMove != nil && *req.AllowMove
	for _, vm := range joining {
		if vm.Pool == poolID {
			continue
		}
		_ = h.queries.UpdateVMPool(c.Context(), db.UpdateVMPoolParams{ID: vm.ID, Pool: poolID}) // the collector syncs it otherwise
		if moves && vm.Pool != "" {
			moved, _ := json.Marshal(map[string]string{"old_pool": vm.Pool, "new_pool": poolID})
			AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "vm", vm.ID.String(), "set_pool", moved)
		}
		h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindVMStateChange, "vm", vm.ID.String(), "set_pool")
	}
	// What the update touched, as sent: the guests and storages named, and the
	// delete flag that turns them from additions into removals, as "1" where
	// Proxmox reads it so. A pool's History is mostly its membership, and a bare
	// "updated" says none of it; the observer takes the members a row lists to
	// have joined without the flag and left with it, and no other member.
	detailMap := map[string]any{"poolid": poolID}
	if req.VMs != "" {
		detailMap["vms"] = auditTruncate(req.VMs, poolAuditTextMax)
	}
	if req.Storage != "" {
		detailMap["storage"] = auditTruncate(req.Storage, poolAuditTextMax)
	}
	if req.Network != "" {
		detailMap["network"] = auditTruncate(req.Network, poolAuditTextMax)
	}
	if poolRemoves(req.Delete) {
		detailMap["delete"] = "1"
	}
	if req.Comment != nil {
		// Whether the request set the comment ("" clears it), never its text:
		// a Viewer reads this row.
		detailMap["comment_changed"] = true
	}
	details, _ := json.Marshal(detailMap)
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pool", poolID, "updated", details)
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindPoolChange, "pool", poolID, "updated")
	return c.JSON(fiber.Map{"status": "ok"})
}

// poolRemoves reports whether a pool update's delete takes the members it
// names out, as Proxmox parses the boolean (pve-common JSONSchema.pm
// parse_boolean: 1, on, yes or true, in any case).
func poolRemoves(flag string) bool {
	switch strings.ToLower(flag) {
	case "1", "on", "yes", "true":
		return true
	}
	return false
}

// DeletePool handles DELETE /clusters/:cluster_id/pool?pool_id= and the older
// DELETE /clusters/:cluster_id/pools/:pool_id. Proxmox refuses a pool with members.
func (h *PoolHandler) DeletePool(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	poolID := p.String("pool_id")
	pxClient, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	if err := pxClient.DeleteResourcePool(c.Context(), poolID, h.pveVersion(c, clusterID, pxClient)); err != nil {
		return mapProxmoxError(err)
	}
	details, _ := json.Marshal(map[string]string{"poolid": poolID})
	AuditLog(c, h.queries, h.eventPub, ClusterUUID(clusterID), "pool", poolID, "deleted", details)
	h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindPoolChange, "pool", poolID, "deleted")
	return c.JSON(fiber.Map{"status": "ok"})
}
