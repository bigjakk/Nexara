package collector

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/veeam"
)

// Attribution of Veeam rows to Proxmox clusters.
//
// Veeam's platformId names its Proxmox plug-in, so every Proxmox cluster one
// VBR server protects shares it. The inventory browser is the one place the
// API tells them apart: each Proxmox root there carries its own clusterId. A
// pass records each root as a veeam_clusters row, stores its VMs, and places
// every backup object on a row from evidence; jobs, runs and worker appliances
// follow. Placeholder rows (migration 000168) carry the mapping the old
// platform rows had, so a server whose inventory cannot be read keeps working
// exactly as it did before.

// veeamInventoryListTimeout bounds the inventory listing, one request for the
// roots and one per root, so a slow plug-in cannot spend the pass's budget
// before the backup catalog is read.
const veeamInventoryListTimeout = time.Minute

// veeamInventory is what one pass learned from Veeam's inventory browser.
type veeamInventory struct {
	// read is true when the root listing itself succeeded.
	read bool
	// rows maps a root's Veeam ref to its veeam_clusters row id, for every
	// root this pass listed that has a row (new or existing).
	rows map[string]uuid.UUID
	// names maps a lower-cased root name to its row, for names only one
	// listed root carries.
	names map[string]uuid.UUID
	// rootCount is how many Proxmox roots the listing returned.
	rootCount int
	// realRows is how many real (not placeholder) rows the server has after
	// this pass, listed or not: rows are never pruned.
	realRows int
}

// singleRoot is the row of the only root, when the listing read exactly one,
// it is recorded, and the server has no other real row: every job and every
// new object can then only belong to it. A second row on record means the
// server has protected another cluster, whose jobs a listing that came back
// short must not hand to this one.
func (inv veeamInventory) singleRoot() (uuid.UUID, bool) {
	if !inv.read || inv.rootCount != 1 || len(inv.rows) != 1 || inv.realRows != 1 {
		return uuid.Nil, false
	}
	for _, id := range inv.rows {
		return id, true
	}
	return uuid.Nil, false
}

// inventoryVM is one VM as a root's inventory lists it.
type inventoryVM struct {
	VMID   int    `json:"vmid"`
	Name   string `json:"name"`
	Smbios string `json:"smbios_uuid"`
}

// mappingHistory is what a server's placeholder rows say about its past
// mapping, which decides how a newly discovered root is mapped.
type mappingHistory struct {
	// placeholders is true when the server has any placeholder row.
	placeholders bool
	// unmapped is true when one of them is not mapped: an operator unmapped
	// the old platform (revoking cluster-scoped access) or never mapped it.
	unmapped bool
	// mapped are the distinct clusters its placeholders are mapped to.
	mapped []uuid.UUID
}

func historyOf(rows []db.VeeamCluster) mappingHistory {
	var h mappingHistory
	seen := map[uuid.UUID]bool{}
	for _, r := range rows {
		if !r.IsPlaceholder {
			continue
		}
		h.placeholders = true
		if !r.ClusterID.Valid {
			h.unmapped = true
			continue
		}
		id := uuid.UUID(r.ClusterID.Bytes)
		if !seen[id] {
			seen[id] = true
			h.mapped = append(h.mapped, id)
		}
	}
	return h
}

// mappingEvidence is what a pass knows about a newly listed root when its
// first mapping is decided.
type mappingEvidence struct {
	// identity is every active cluster whose corosync name is the root's and
	// which holds every node the root lists (IdentifyVeeamCluster).
	identity []db.IdentifyVeeamClusterRow
	// suggested holds the most of the root's VMs by (vmid, name): matches of
	// the guests it lists.
	suggested pgtype.UUID
	matches   int32
	guests    int
	// rootCount is how many roots Veeam lists; active are Nexara's active
	// clusters. hadRealRow says the server already had a real row on record
	// before this pass, so "one root listed" no longer means "the only
	// cluster this server has protected".
	rootCount  int
	active     []uuid.UUID
	hadRealRow bool
}

// guestsAgree reports whether most of the root's guests are cluster's, by
// VMID and name.
func (e mappingEvidence) guestsAgree(cluster uuid.UUID) bool {
	return e.suggested.Valid && uuid.UUID(e.suggested.Bytes) == cluster &&
		e.matches > 0 && int(e.matches)*2 > e.guests
}

// initialVeeamClusterMapping decides the cluster a newly discovered root is
// mapped to. UpsertVeeamCluster applies it on INSERT only; after that the
// mapping is the operator's.
//   - A server whose old platform mapping was unmapped maps nothing: that unmap
//     revoked cluster-scoped access to everything the server holds (or nobody
//     made the mapping), and a new row must not hand it back.
//   - Identity, when it names one cluster and something beyond names confirms
//     it: a node matched by address, or most of the guests. Names alone are not
//     enough — Proxmox's defaults are "pve" and pve1..3, so two unrelated
//     clusters can carry the same ones.
//   - A server with a mapped history: the cluster the old mapping named, when
//     Veeam lists one root and no other was ever on record (it can only have
//     meant that one), or when most of this root's guests are that cluster's.
//   - A server with no history on an install with one active cluster: that
//     cluster when most of the root's guests are its own, as the release before
//     mapped it (a standalone node has no corosync name, so no identity).
//
// The (vmid, name) guests are never enough on their own: a standby cluster
// mirroring VMIDs and names would match them.
func initialVeeamClusterMapping(e mappingEvidence, h mappingHistory) pgtype.UUID {
	if h.unmapped {
		return pgtype.UUID{}
	}
	if len(e.identity) == 1 && (e.identity[0].ByAddress || e.guestsAgree(e.identity[0].ID)) {
		return pgtype.UUID{Bytes: e.identity[0].ID, Valid: true}
	}
	if h.placeholders && len(h.mapped) == 1 && ((e.rootCount == 1 && !e.hadRealRow) || e.guestsAgree(h.mapped[0])) {
		return pgtype.UUID{Bytes: h.mapped[0], Valid: true}
	}
	if !h.placeholders && e.rootCount == 1 && len(e.active) == 1 && e.guestsAgree(e.active[0]) {
		return pgtype.UUID{Bytes: e.active[0], Valid: true}
	}
	return pgtype.UUID{}
}

// bestSuggestion picks the cluster holding the most of a root's VMs by
// (vmid, name), when one holds strictly more than any other.
func bestSuggestion(rows []db.MatchVeeamInventoryGuestsRow) (cluster pgtype.UUID, matches int32) {
	if len(rows) == 0 || rows[0].Matches <= 0 {
		return pgtype.UUID{}, 0
	}
	if len(rows) > 1 && rows[1].Matches >= rows[0].Matches {
		return pgtype.UUID{}, 0
	}
	return pgtype.UUID{Bytes: rows[0].ClusterID, Valid: true}, rows[0].Matches
}

// syncVeeamInventory lists Veeam's Proxmox roots and each root's objects,
// records a row per root, and stores its VMs.
//
// Warn-only, like the infrastructure listing: the backup catalog is correct
// without it, and every row it would move stays where it is. A root whose own
// listing fails is not recorded for the first time (its mapping could not be
// decided on evidence), and an existing one keeps its stored VMs.
func (v *VeeamSyncer) syncVeeamInventory(ctx context.Context, server db.VeeamServer, client VeeamClient, res *passResult) veeamInventory {
	inv := veeamInventory{rows: map[string]uuid.UUID{}, names: map[string]uuid.UUID{}}

	ctx, cancel := context.WithTimeout(ctx, veeamInventoryListTimeout)
	defer cancel()

	roots, err := client.ProxmoxInventoryRoots(ctx)
	if err != nil {
		v.logger.Warn("veeam sync: Proxmox inventory unreadable",
			"veeam_server_id", server.ID, "error", err)
		res.warn("Veeam's Proxmox inventory could not be read, so backups Nexara has not seen before cannot be placed in a cluster yet.")
		return inv
	}
	existing, err := v.queries.ListVeeamClustersByServer(ctx, server.ID)
	if err != nil {
		v.logger.Warn("veeam sync: listing Veeam clusters failed",
			"veeam_server_id", server.ID, "error", err)
		return inv
	}
	history := historyOf(existing)
	known := make(map[string]uuid.UUID, len(existing))
	realRows := map[uuid.UUID]bool{}
	for _, r := range existing {
		known[r.VeeamRef] = r.ID
		if !r.IsPlaceholder {
			realRows[r.ID] = true
		}
	}
	evidence := mappingEvidence{hadRealRow: len(realRows) > 0}
	// The active clusters decide the one-cluster rule. Unreadable, a new root
	// is not recorded this pass (see syncVeeamRoot) rather than decided without.
	clusters, activeErr := v.queries.ListActiveClusters(ctx)
	if activeErr != nil {
		v.logger.Warn("veeam sync: listing active clusters failed; new Veeam clusters wait for the next pass",
			"veeam_server_id", server.ID, "error", activeErr)
	}
	for _, c := range clusters {
		evidence.active = append(evidence.active, c.ID)
	}

	roots = uniqueRoots(roots)
	inv.read = true
	inv.rootCount = len(roots)
	evidence.rootCount = len(roots)
	nameCount := map[string]int{}
	var unlisted int
	for _, root := range roots {
		nameCount[strings.ToLower(root.Name)]++
		rowID, hasRow, listed := v.syncVeeamRoot(ctx, server, client, root, history, evidence, activeErr == nil, known)
		if !listed {
			unlisted++
		}
		if !hasRow {
			continue
		}
		inv.rows[root.Ref()] = rowID
		realRows[rowID] = true
	}
	inv.realRows = len(realRows)
	v.forgetUnlistedInventories(ctx, server, inv)
	for _, root := range roots {
		name := strings.ToLower(root.Name)
		if rowID, ok := inv.rows[root.Ref()]; ok && name != "" && nameCount[name] == 1 {
			inv.names[name] = rowID
		}
	}
	if unlisted > 0 {
		res.warn("Veeam's inventory could not be read for %d of %d Proxmox clusters; their guests keep the clusters Nexara placed them in before.", unlisted, len(roots))
	}
	return inv
}

// uniqueRoots drops a root listed twice, keeping the first.
func uniqueRoots(roots []veeam.InventoryObject) []veeam.InventoryObject {
	seen := map[string]bool{}
	out := roots[:0:0]
	for _, r := range roots {
		if seen[r.Ref()] {
			continue
		}
		seen[r.Ref()] = true
		out = append(out, r)
	}
	return out
}

// syncVeeamRoot lists one root's objects, upserts its row and replaces its
// stored VMs. hasRow is false when the root has no row to report; listed is
// false when its own listing failed, or a cluster's came back without a node.
//
// A root seen for the first time is recorded only from a listing its mapping
// can be decided on, since that decision is made once: not from a failed
// listing, not from a cluster's listing without a single node (VBR answers
// that before its plug-in has enumerated the cluster; a real cluster always
// has nodes, while a standalone host, which the lab has not shown, may list
// none), not from one without a guest (nothing to attribute yet, and no guests
// to confirm a mapping by), and not when a read the decision needs failed. An
// existing root keeps its row and its stored VMs as they were through a
// listing with neither a guest nor a node, or a cluster's without a node.
func (v *VeeamSyncer) syncVeeamRoot(
	ctx context.Context,
	server db.VeeamServer,
	client VeeamClient,
	root veeam.InventoryObject,
	history mappingHistory,
	evidence mappingEvidence,
	evidenceReadable bool,
	known map[string]uuid.UUID,
) (rowID uuid.UUID, hasRow, listed bool) {
	id, existed := known[root.Ref()]
	objects, err := client.ProxmoxInventory(ctx, root.BrowseName())
	if err != nil {
		v.logger.Warn("veeam sync: a Proxmox cluster's inventory is unreadable",
			"veeam_server_id", server.ID, "veeam_cluster", root.Name, "error", err)
		return id, existed, false
	}
	vms, nodes := readRootObjects(root, objects)
	read := len(nodes) > 0 || root.Type != veeam.InventoryTypeCluster
	empty := len(vms) == 0 && len(nodes) == 0
	if !read || empty || (!existed && len(vms) == 0) {
		v.logger.Info("veeam sync: a Proxmox cluster's inventory is not usable yet; keeping what is stored",
			"veeam_server_id", server.ID, "veeam_cluster", root.Name, "nodes", len(nodes), "guests", len(vms))
		// A listing that was read and is only empty is not a failure.
		return id, existed, read
	}

	evidence.identity, err = v.queries.IdentifyVeeamCluster(ctx, db.IdentifyVeeamClusterParams{
		Name:      root.Name,
		NodeNames: nodes,
	})
	if err != nil {
		v.logger.Warn("veeam sync: identifying a Veeam cluster failed",
			"veeam_server_id", server.ID, "veeam_cluster", root.Name, "error", err)
		evidenceReadable = false
		evidence.identity = nil
	}
	var suggestErr error
	evidence.suggested, evidence.matches, suggestErr = v.suggestVeeamCluster(ctx, server, root, vms)
	if suggestErr != nil {
		evidenceReadable = false
	}
	if !existed && !evidenceReadable {
		return uuid.Nil, false, true
	}
	evidence.guests = len(vms)
	suggested, matches := evidence.suggested, evidence.matches

	row, err := v.queries.UpsertVeeamCluster(ctx, db.UpsertVeeamClusterParams{
		VeeamServerID:      server.ID,
		VeeamRef:           root.Ref(),
		Name:               veeam.BoundUpstreamField(root.Name),
		InitialClusterID:   initialVeeamClusterMapping(evidence, history),
		SuggestedClusterID: suggested,
		SuggestionMatches:  matches,
		InventoryGuests:    int32(min(len(vms), 1<<30)), //nolint:gosec // clamped on this line
		NodeNames:          nodes,
	})
	if err != nil {
		v.logger.Warn("veeam sync: recording a Veeam cluster failed",
			"veeam_server_id", server.ID, "veeam_cluster", root.Name, "error", err)
		return id, existed, true
	}
	v.storeInventoryVMs(ctx, server, row, vms)
	return row.ID, true, true
}

// forgetUnlistedInventories drops the stored VMs of real rows the listing no
// longer names, once the sweep grace has passed since they were last listed
// (DeleteVeeamInventoryOfUnlistedClusters).
func (v *VeeamSyncer) forgetUnlistedInventories(ctx context.Context, server db.VeeamServer, inv veeamInventory) {
	// A listing with no Proxmox root at all is not taken to mean every
	// cluster left, as no other catalog prune takes an empty listing that way.
	if inv.rootCount == 0 {
		return
	}
	listed := make([]uuid.UUID, 0, len(inv.rows))
	for _, id := range inv.rows {
		listed = append(listed, id)
	}
	if _, err := v.queries.DeleteVeeamInventoryOfUnlistedClusters(ctx, db.DeleteVeeamInventoryOfUnlistedClustersParams{
		VeeamServerID: server.ID,
		Listed:        listed,
		GraceSeconds:  v.sweepGraceSeconds(),
	}); err != nil {
		v.logger.Warn("veeam sync: forgetting unlisted Veeam clusters' guests failed",
			"veeam_server_id", server.ID, "error", err)
	}
}

// readRootObjects takes a root's VMs (each vmid once) and its lower-cased node
// names out of its inventory listing. A row naming another cluster is not
// trusted to belong here.
func readRootObjects(root veeam.InventoryObject, objects []veeam.InventoryObject) (vms []inventoryVM, nodes []string) {
	seenVM := map[int]bool{}
	seenNode := map[string]bool{}
	nodes = []string{}
	for _, o := range objects {
		if o.ClusterID != "" && o.ClusterID != root.Ref() {
			continue
		}
		switch o.Type {
		case veeam.InventoryTypeVM:
			smbios, vmid, ok := veeam.ParseInventoryVMID(o.ObjectID)
			if !ok || seenVM[vmid] {
				continue
			}
			seenVM[vmid] = true
			vms = append(vms, inventoryVM{VMID: vmid, Name: veeam.BoundUpstreamField(o.Name), Smbios: smbios})
		case veeam.InventoryTypeNode:
			name := strings.ToLower(strings.TrimSpace(o.Name))
			if name != "" && !seenNode[name] {
				seenNode[name] = true
				nodes = append(nodes, name)
			}
		}
	}
	sort.Strings(nodes)
	return vms, nodes
}

// suggestVeeamCluster asks which active cluster holds most of the root's VMs.
// err reports a failed read, which the first mapping must not be decided on.
func (v *VeeamSyncer) suggestVeeamCluster(ctx context.Context, server db.VeeamServer, root veeam.InventoryObject, vms []inventoryVM) (cluster pgtype.UUID, matches int32, err error) {
	if len(vms) == 0 {
		return pgtype.UUID{}, 0, nil
	}
	guests, err := json.Marshal(vms)
	if err != nil {
		return pgtype.UUID{}, 0, err
	}
	rows, err := v.queries.MatchVeeamInventoryGuests(ctx, guests)
	if err != nil {
		v.logger.Warn("veeam sync: matching a Veeam cluster's guests failed",
			"veeam_server_id", server.ID, "veeam_cluster", root.Name, "error", err)
		return pgtype.UUID{}, 0, err
	}
	cluster, matches = bestSuggestion(rows)
	return cluster, matches, nil
}

// storeInventoryVMs replaces a root's stored VMs with this listing, refusing
// an empty listing while rows are stored: VBR answers before its plug-in has
// enumerated a cluster, and acting on that would forget every guest at once.
func (v *VeeamSyncer) storeInventoryVMs(ctx context.Context, server db.VeeamServer, row db.VeeamCluster, vms []inventoryVM) {
	if len(vms) == 0 {
		if stored, err := v.queries.CountVeeamInventoryVMs(ctx, row.ID); err != nil || stored > 0 {
			return
		}
	}
	payload, err := json.Marshal(vms)
	if err != nil {
		return
	}
	if len(vms) > 0 {
		if err := v.queries.UpsertVeeamInventoryVMs(ctx, db.UpsertVeeamInventoryVMsParams{
			VeeamClusterRef: row.ID,
			Vms:             payload,
		}); err != nil {
			v.logger.Warn("veeam sync: storing a Veeam cluster's guests failed",
				"veeam_server_id", server.ID, "veeam_cluster", row.Name, "error", err)
			return
		}
	}
	vmids := make([]int32, len(vms))
	for i, vm := range vms {
		vmids[i] = int32(min(vm.VMID, 1<<30)) //nolint:gosec // clamped on this line
	}
	if err := v.queries.DeleteStaleVeeamInventoryVMs(ctx, db.DeleteStaleVeeamInventoryVMsParams{
		VeeamClusterRef: row.ID,
		Vmids:           vmids,
	}); err != nil {
		v.logger.Warn("veeam sync: pruning a Veeam cluster's guests failed",
			"veeam_server_id", server.ID, "veeam_cluster", row.Name, "error", err)
	}
}

// objectEvidence is what this pass knows about where one backup object belongs.
type objectEvidence struct {
	// licence is the row of the root the licence names for this object (its
	// instanceId is the object's id), or uuid.Nil.
	licence uuid.UUID
	// inventory is the row of the one root whose stored inventory holds the
	// object's smbios uuid, or uuid.Nil (none, or more than one).
	inventory uuid.UUID
}

// placementContext is what a pass knows about the server as a whole.
type placementContext struct {
	// singleRoot is the only root, when the listing read exactly one.
	singleRoot uuid.UUID
	// inventoryRead is true when the root listing succeeded.
	inventoryRead bool
	// placeholders are the server's placeholder rows by their old platform.
	placeholders map[uuid.UUID]uuid.UUID
	// isPlaceholder is every placeholder row id.
	isPlaceholder map[uuid.UUID]bool
}

// placeVeeamObject decides an object's Veeam cluster from this pass's
// evidence. moved is false when the stored placement stands.
//
//  1. The licence names the object's cluster: Veeam's own record, keyed by its
//     own id, so it may move the object anywhere.
//  2. Exactly one root's inventory holds its smbios uuid: it moves an object
//     that has no cluster or sits on a placeholder, never one between two real
//     clusters. smbios1 is operator-settable and a restore onto another cluster
//     copies it, so a copy must not pull a deleted guest's backups over.
//  3. Otherwise the stored placement stands.
//  4. An object with none: the only root when Veeam lists one; its platform's
//     placeholder when the inventory could not be read (as before this
//     release); else none, which is global-only.
func placeVeeamObject(current pgtype.UUID, platform pgtype.UUID, ev objectEvidence, pc placementContext) (uuid.UUID, bool) {
	at := uuid.UUID(current.Bytes)
	target := uuid.Nil
	switch {
	case ev.licence != uuid.Nil:
		target = ev.licence
	case ev.inventory != uuid.Nil && (!current.Valid || pc.isPlaceholder[at]):
		target = ev.inventory
	case current.Valid:
		return at, false
	case pc.singleRoot != uuid.Nil:
		target = pc.singleRoot
	case !pc.inventoryRead && platform.Valid:
		target = pc.placeholders[uuid.UUID(platform.Bytes)]
	}
	if target == uuid.Nil || (current.Valid && target == at) {
		return at, false
	}
	return target, true
}

// placeVeeamObjects places every stored backup object of the server on a
// Veeam cluster (placeVeeamObject) and writes the ones that moved.
func (v *VeeamSyncer) placeVeeamObjects(ctx context.Context, server db.VeeamServer, lic *veeam.License, inv veeamInventory) {
	objects, err := v.queries.ListVeeamBackupObjectsByServer(ctx, server.ID)
	if err != nil || len(objects) == 0 {
		if err != nil {
			v.logger.Warn("veeam sync: listing backup objects for placement failed",
				"veeam_server_id", server.ID, "error", err)
		}
		return
	}
	rows, err := v.queries.ListVeeamClustersByServer(ctx, server.ID)
	if err != nil {
		v.logger.Warn("veeam sync: listing Veeam clusters for placement failed",
			"veeam_server_id", server.ID, "error", err)
		return
	}
	pc := placementContext{
		inventoryRead: inv.read,
		placeholders:  map[uuid.UUID]uuid.UUID{},
		isPlaceholder: map[uuid.UUID]bool{},
	}
	if id, ok := inv.singleRoot(); ok {
		pc.singleRoot = id
	}
	for _, r := range rows {
		if !r.IsPlaceholder {
			continue
		}
		pc.isPlaceholder[r.ID] = true
		if platform, perr := uuid.Parse(strings.TrimPrefix(r.VeeamRef, "platform:")); perr == nil {
			pc.placeholders[platform] = r.ID
		}
	}

	licenced := licencePlacements(lic, inv)
	held := v.inventoryHolders(ctx, server, inv)

	type placement struct {
		ID  uuid.UUID `json:"id"`
		Ref uuid.UUID `json:"ref"`
	}
	var moves []placement
	for _, o := range objects {
		ev := objectEvidence{
			licence:   licenced[o.VeeamObjectID],
			inventory: held[strings.ToLower(o.SmbiosUuid)],
		}
		if target, moved := placeVeeamObject(o.VeeamClusterRef, o.PlatformID, ev, pc); moved {
			moves = append(moves, placement{ID: o.ID, Ref: target})
		}
	}
	if len(moves) == 0 {
		return
	}
	payload, err := json.Marshal(moves)
	if err != nil {
		return
	}
	if err := v.queries.SetVeeamBackupObjectClusters(ctx, db.SetVeeamBackupObjectClustersParams{
		VeeamServerID: server.ID,
		Placements:    payload,
	}); err != nil {
		v.logger.Warn("veeam sync: placing backup objects failed",
			"veeam_server_id", server.ID, "error", err)
		return
	}
	v.logger.Info("veeam sync: backup objects placed in Veeam clusters",
		"veeam_server_id", server.ID, "objects", len(moves))
}

// licencePlacements maps each Proxmox backup object the licence lists (its
// instanceId is the object's id) to the row of the root its hostName names.
// Only roots this pass listed count, and only names one root carries: a
// placeholder is never listed, so it is never named.
func licencePlacements(lic *veeam.License, inv veeamInventory) map[uuid.UUID]uuid.UUID {
	out := map[uuid.UUID]uuid.UUID{}
	if lic == nil || len(inv.names) == 0 {
		return out
	}
	for _, w := range lic.Summary.Workload {
		if w.PlatformType != veeam.ProxmoxPlatformName {
			continue
		}
		objectID, err := uuid.Parse(w.InstanceID)
		if err != nil {
			continue
		}
		if row, ok := inv.names[strings.ToLower(w.HostName)]; ok {
			out[objectID] = row
		}
	}
	return out
}

// inventoryHolders maps each smbios uuid to the one listed root whose stored
// inventory holds it. A uuid two roots hold is left out.
func (v *VeeamSyncer) inventoryHolders(ctx context.Context, server db.VeeamServer, inv veeamInventory) map[string]uuid.UUID {
	out := map[string]uuid.UUID{}
	if !inv.read {
		return out
	}
	listed := make(map[uuid.UUID]bool, len(inv.rows))
	for _, id := range inv.rows {
		listed[id] = true
	}
	rows, err := v.queries.ListVeeamInventorySmbios(ctx, server.ID)
	if err != nil {
		v.logger.Warn("veeam sync: reading stored inventories failed",
			"veeam_server_id", server.ID, "error", err)
		return out
	}
	ambiguous := map[string]bool{}
	for _, r := range rows {
		if !listed[r.VeeamClusterRef] || ambiguous[r.SmbiosUuid] {
			continue
		}
		if prev, ok := out[r.SmbiosUuid]; ok && prev != r.VeeamClusterRef {
			delete(out, r.SmbiosUuid)
			ambiguous[r.SmbiosUuid] = true
			continue
		}
		out[r.SmbiosUuid] = r.VeeamClusterRef
	}
	return out
}

// deriveJobClusters rebuilds each job's Veeam clusters (DeriveVeeamJobClusters)
// and retires placeholders nothing points at any more.
func (v *VeeamSyncer) deriveJobClusters(ctx context.Context, server db.VeeamServer, inv veeamInventory) {
	var single pgtype.UUID
	if id, ok := inv.singleRoot(); ok {
		single = pgtype.UUID{Bytes: id, Valid: true}
	}
	if err := v.queries.DeriveVeeamJobClusters(ctx, db.DeriveVeeamJobClustersParams{
		VeeamServerID: server.ID,
		SingleRoot:    single,
	}); err != nil {
		v.logger.Warn("veeam sync: deriving job clusters failed",
			"veeam_server_id", server.ID, "error", err)
		return
	}
	if n, err := v.queries.RetireVeeamPlaceholders(ctx, server.ID); err != nil {
		v.logger.Warn("veeam sync: retiring placeholder Veeam clusters failed",
			"veeam_server_id", server.ID, "error", err)
	} else if n > 0 {
		v.logger.Info("veeam sync: placeholder Veeam clusters retired",
			"veeam_server_id", server.ID, "rows", n)
	}
}
