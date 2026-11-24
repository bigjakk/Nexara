package collector

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// The backup archive inventory (pve_backup_archives, migrations/000161): what
// Proxmox VE itself lists on each backup storage, so a guest backed up to an
// NFS share, a directory or a CephFS has its backups shown and counted, not
// only one backed up to a registered PBS server or by Veeam.

const (
	// backupArchiveSyncTimeout bounds one cluster's pass. A storage left
	// unlisted when it runs out keeps the rows of its last listing.
	backupArchiveSyncTimeout = 4 * time.Minute
	// backupListingTimeout bounds one storage's listing, so one NFS server
	// that stopped answering costs a pass 30 s, not its whole budget.
	backupListingTimeout = 30 * time.Second
	// maxListingErrorLen caps the reason a listing failed, which is
	// Proxmox's text and shown to whoever may view the cluster's backups.
	maxListingErrorLen = 300
	// maxArchiveNotesLen caps an archive's notes, the operator's own text.
	maxArchiveNotesLen = 1000
)

// A listing's state (pve_backup_listings.state).
const (
	listingListed        = "listed"
	listingUnreadable    = "unreadable"
	listingRegisteredPBS = "registered_pbs"
)

// What Nexara's API token may see on a storage (pve_backup_listings.visibility).
const (
	visibilityAll     = "all"
	visibilityPartial = "partial"
	visibilityNone    = "none"
	visibilityUnknown = "unknown"
)

// sharedBackupStorageTypes are the storage types that hold backups and that
// Proxmox treats as shared whatever their configuration says: storage.cfg
// carries no "shared" for them. Without this a share whose pool rows the
// collector pruned (a node offline for a while) would be listed once per node.
var sharedBackupStorageTypes = map[string]bool{
	"nfs": true, "cifs": true, "cephfs": true, "glusterfs": true, "pbs": true,
}

// plannedListing is one listing a pass makes: a shared storage once per
// cluster (Node ""), a local one once per node.
type plannedListing struct {
	Storage, Node, Type string
	// Datastore is a pbs storage's datastore on its server, which backup
	// coverage matches a registered one's PBS snapshots by; empty otherwise.
	Datastore string
	// ReadNode is the node the listing is read through.
	ReadNode string
	// RegisteredPBS marks a pbs storage whose snapshots come from the PBS
	// server itself (pbs_snapshots); it is not listed here.
	RegisteredPBS bool
	// Unreadable is why the listing cannot be made this pass; empty when it
	// can. Its archives are kept as the last listing left them.
	Unreadable string
}

// listingInput is what planBackupListings decides from: the cluster's storage
// configuration, its nodes and storage pools as the collector last read them,
// the PBS servers registered in Nexara, and the datastores each of those has
// snapshots in pbs_snapshots of.
type listingInput struct {
	Configs       []proxmox.StorageConfig
	Nodes         []db.Node
	Pools         []db.StoragePool
	PBSServers    []db.PbsServer
	PBSDatastores map[uuid.UUID]map[string]bool
}

// planBackupListings decides which listings a pass makes and through which
// node. Every storage whose content includes backups is in the plan, whether
// or not it can be read now, because the plan is also what decides which
// stored archives belong to a storage that is gone (pruneBackupArchives): a
// storage that is disabled, or on a node that is down, keeps its archives.
func planBackupListings(in listingInput) []plannedListing {
	nodeNames := make(map[uuid.UUID]string, len(in.Nodes))
	status := make(map[string]string, len(in.Nodes))
	all := make([]string, 0, len(in.Nodes))
	for _, n := range in.Nodes {
		nodeNames[n.ID] = n.Name
		status[n.Name] = n.Status
		all = append(all, n.Name)
	}
	slices.Sort(all)

	type poolFacts struct {
		shared bool
		active map[string]bool
	}
	pools := map[string]*poolFacts{}
	for _, p := range in.Pools {
		f := pools[p.Storage]
		if f == nil {
			f = &poolFacts{active: map[string]bool{}}
			pools[p.Storage] = f
		}
		f.shared = f.shared || p.Shared
		if p.Active {
			f.active[nodeNames[p.NodeID]] = true
		}
	}

	var plan []plannedListing
	for _, cfg := range in.Configs {
		if !slices.Contains(strings.Split(cfg.Content, ","), "backup") {
			continue
		}
		facts := pools[cfg.Storage]
		if facts == nil {
			facts = &poolFacts{active: map[string]bool{}}
		}
		// Where it may be read: the nodes its configuration names, else all.
		allowed := all
		if cfg.Nodes != "" {
			allowed = nil
			for _, n := range pbstie.NodeList(cfg.Nodes) {
				if _, member := status[n]; member {
					allowed = append(allowed, n)
				}
			}
			slices.Sort(allowed)
		}
		shared := facts.shared || cfg.Shared != 0 || sharedBackupStorageTypes[cfg.Type]
		disabled := ""
		if cfg.Disable != 0 {
			disabled = "The storage is disabled in Proxmox"
		}

		datastore := ""
		if cfg.Type == "pbs" {
			datastore = cfg.Datastore
		}
		// Left to pbs_snapshots only when Nexara holds that server's snapshots
		// of that datastore: its own root-namespace sync is what fills it, and
		// a datastore its token may not list would otherwise be counted nowhere.
		if cfg.Type == "pbs" && cfg.Namespace == "" {
			if srv, ok := pbstie.TiedServer(pbstie.StorageOf(cfg), in.PBSServers); ok && in.PBSDatastores[srv.ID][cfg.Datastore] {
				plan = append(plan, plannedListing{Storage: cfg.Storage, Type: cfg.Type, Datastore: datastore, RegisteredPBS: true})
				continue
			}
		}
		if shared {
			l := plannedListing{Storage: cfg.Storage, Type: cfg.Type, Datastore: datastore, Unreadable: disabled}
			if l.Unreadable == "" {
				l.ReadNode = pickReadNode(allowed, status, facts.active)
				if l.ReadNode == "" {
					l.Unreadable = "No online node can read it"
				}
			}
			plan = append(plan, l)
			continue
		}
		for _, n := range allowed {
			l := plannedListing{Storage: cfg.Storage, Node: n, Type: cfg.Type, Datastore: datastore, ReadNode: n, Unreadable: disabled}
			if l.Unreadable == "" && status[n] != "online" {
				l.ReadNode, l.Unreadable = "", n+" is "+cmp.Or(status[n], "unknown")
			}
			plan = append(plan, l)
		}
	}
	slices.SortFunc(plan, func(a, b plannedListing) int {
		return cmp.Or(cmp.Compare(a.Storage, b.Storage), cmp.Compare(a.Node, b.Node))
	})
	return plan
}

// pickReadNode is the node a shared storage is listed through: the first
// online node where its pool is active, else the first online one at all (the
// pool rows may be pruned while the storage is fine).
func pickReadNode(allowed []string, status map[string]string, active map[string]bool) string {
	fallback := ""
	for _, n := range allowed {
		if status[n] != "online" {
			continue
		}
		if active[n] {
			return n
		}
		if fallback == "" {
			fallback = n
		}
	}
	return fallback
}

// backupVisibility is what Nexara's API token may see of the backups on a
// storage. Proxmox lists a backup only to a caller holding Datastore.Allocate
// on the storage, or Datastore.AllocateSpace there and VM.Backup on the guest
// (PVE::Storage::check_volume_access), and leaves out the rest without an
// error, so a token with PVEAuditor alone is shown an empty storage. nil perms
// (the read failed) is unknown.
func backupVisibility(perms proxmox.AccessPermissions, storage string) string {
	if perms == nil {
		return visibilityUnknown
	}
	onStorage := privilegesAt(perms, "/storage/"+storage)
	if onStorage["Datastore.Allocate"] {
		return visibilityAll
	}
	if !onStorage["Datastore.AllocateSpace"] {
		return visibilityNone
	}
	// A guest with no entry of its own inherits what /vms propagates.
	if propagatedFrom(perms, "/vms")["VM.Backup"] {
		return visibilityAll
	}
	for path, privs := range perms {
		if _, ok := privs["VM.Backup"]; ok && strings.HasPrefix(path, "/vms/") {
			return visibilityPartial
		}
	}
	return visibilityNone
}

// privilegesAt is what the token holds on a path: the path's own entry when
// the map has one (Proxmox lists every path an ACL or a pool names), else what
// its nearest listed ancestor propagates to it.
func privilegesAt(perms proxmox.AccessPermissions, path string) map[string]bool {
	if own, ok := perms[path]; ok {
		out := make(map[string]bool, len(own))
		for priv := range own {
			out[priv] = true
		}
		return out
	}
	return propagatedFrom(perms, parentPath(path))
}

// propagatedFrom is what the nearest listed path at or above path passes down
// to its children: the privileges it holds with propagate set.
func propagatedFrom(perms proxmox.AccessPermissions, path string) map[string]bool {
	for {
		if entry, ok := perms[path]; ok {
			out := map[string]bool{}
			for priv, propagate := range entry {
				if propagate {
					out[priv] = true
				}
			}
			return out
		}
		if path == "/" {
			return map[string]bool{}
		}
		path = parentPath(path)
	}
}

func parentPath(path string) string {
	i := strings.LastIndex(path, "/")
	if i <= 0 {
		return "/"
	}
	return path[:i]
}

// archiveRow is one archive as pve_backup_archives keeps it, and as the jsonb
// batch of UpsertPVEBackupArchives carries it.
type archiveRow struct {
	Volid       string `json:"volid"`
	Vmid        *int32 `json:"vmid"`
	GuestType   string `json:"guest_type"`
	Format      string `json:"format"`
	Size        int64  `json:"size"`
	Ctime       int64  `json:"ctime"`
	Notes       string `json:"notes"`
	Protected   bool   `json:"protected"`
	VerifyState string `json:"verify_state"`
	Encrypted   bool   `json:"encrypted"`
}

// archiveRowsOf reads a storage's backup listing into rows.
func archiveRowsOf(items []proxmox.StorageContent) []archiveRow {
	rows := make([]archiveRow, 0, len(items))
	for _, it := range items {
		if it.Content != "backup" || it.Volid == "" {
			continue
		}
		r := archiveRow{
			Volid:     it.Volid,
			GuestType: archiveGuestType(it),
			Format:    it.Format,
			Size:      max(int64(it.Size), 0),
			Ctime:     max(int64(it.CTime), 0),
			Notes:     cappedText(it.Notes, maxArchiveNotesLen),
			Protected: bool(it.Protected),
			Encrypted: it.Encrypted != "" && it.Encrypted != "0",
		}
		if vmid := int64(it.VMID); vmid > 0 && vmid <= 1<<31-1 {
			v := int32(vmid)
			r.Vmid = &v
		}
		if it.Verification != nil && (it.Verification.State == "ok" || it.Verification.State == "failed") {
			r.VerifyState = it.Verification.State
		}
		rows = append(rows, r)
	}
	return rows
}

// archiveGuestType is the kind of guest an archive was made from: Proxmox's
// subtype, else what the format says (a vma is a VM's, a tar a container's).
func archiveGuestType(it proxmox.StorageContent) string {
	switch it.Subtype {
	case "qemu", "lxc":
		return it.Subtype
	}
	switch {
	case it.Format == "pbs-vm" || strings.HasPrefix(it.Format, "vma"):
		return "qemu"
	case it.Format == "pbs-ct" || strings.HasPrefix(it.Format, "tar") || it.Format == "tgz":
		return "lxc"
	}
	return ""
}

func sameArchive(old db.PveBackupArchive, r archiveRow) bool {
	vmidSame := old.Vmid.Valid == (r.Vmid != nil) && (r.Vmid == nil || old.Vmid.Int32 == *r.Vmid)
	return vmidSame && old.GuestType == r.GuestType && old.Format == r.Format && old.Size == r.Size &&
		old.Ctime == r.Ctime && old.Notes == r.Notes && old.Protected == r.Protected &&
		old.VerifyState == r.VerifyState && old.Encrypted == r.Encrypted
}

// backupStorageTask reports whether a finished task of this worker type can
// have changed what a backup storage holds: a backup, a prune, or a volume
// delete. The collector then re-lists rather than wait out the interval.
func backupStorageTask(workerType string) bool {
	switch workerType {
	case "vzdump", "prunebackups", "imgdel":
		return true
	}
	return false
}

// noteFinishedTask asks for an early archive pass when a task that can change
// a backup storage has finished. The type is read from the UPID: task_type
// can hold a Nexara label instead (the scheduler's).
func (s *Syncer) noteFinishedTask(upid string) {
	if workerType, _, ok := upidTypeAndID(upid); ok && backupStorageTask(workerType) {
		s.backupArchiveTrigger.TriggerInventory()
	}
}

// SetBackupArchiveTrigger attaches the trigger the archive loop selects on.
// Call it before the collector's loops start.
func (s *Syncer) SetBackupArchiveTrigger(t *InventoryTrigger) {
	s.backupArchiveTrigger = t
}

// SyncAllBackupArchives runs one archive inventory pass over every active
// cluster. Re-entrancy-guarded like SyncAllGuestSnapshots: a call while a pass
// runs is dropped, and the loop serializes ticks and triggers.
func (s *Syncer) SyncAllBackupArchives(ctx context.Context) {
	if !s.backupArchiveSyncInFlight.CompareAndSwap(false, true) {
		return
	}
	defer s.backupArchiveSyncInFlight.Store(false)

	clusters, err := s.queries.ListActiveClusters(ctx)
	if err != nil {
		s.logger.Warn("backup archive sync: failed to list active clusters", "error", err)
		return
	}
	var wg sync.WaitGroup
	for _, cluster := range clusters {
		wg.Add(1)
		go func(cluster db.Cluster) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					s.logger.Error("backup archive sync panicked", "cluster_id", cluster.ID, "panic", r)
				}
			}()
			if err := s.syncClusterBackupArchives(ctx, cluster); err != nil {
				// Debug, not Warn: the slow loop reports reachability loudly.
				s.logger.Debug("backup archive sync failed", "cluster_id", cluster.ID, "error", err)
			}
		}(cluster)
	}
	wg.Wait()
}

// syncClusterBackupArchives brings one cluster's archive inventory up to date.
// Nothing is deleted on a read that failed: no client, no storage
// configuration, or an empty one (every Proxmox has "local"; a token that may
// not audit storage is shown none) ends the pass before any write, and a
// storage whose listing fails keeps the archives of its last listing.
func (s *Syncer) syncClusterBackupArchives(ctx context.Context, cluster db.Cluster) error {
	passCtx, cancel := context.WithTimeout(ctx, backupArchiveSyncTimeout)
	defer cancel()

	client, err := s.proxmoxClient(passCtx, cluster)
	if err != nil {
		return err
	}
	cfgs, err := client.ListStorageConfigs(passCtx)
	if err != nil {
		return fmt.Errorf("read storage configuration: %w", err)
	}
	if len(cfgs) == 0 {
		return errors.New("the storage configuration came back empty")
	}
	nodes, err := s.queries.ListNodesByCluster(passCtx, cluster.ID)
	if err != nil {
		return fmt.Errorf("list nodes: %w", err)
	}
	pools, err := s.queries.ListStoragePoolsByCluster(passCtx, cluster.ID)
	if err != nil {
		return fmt.Errorf("list storage pools: %w", err)
	}
	servers, err := s.queries.ListActivePBSServers(passCtx)
	if err != nil {
		return fmt.Errorf("list PBS servers: %w", err)
	}
	held, err := s.queries.ListPBSSnapshotDatastores(passCtx)
	if err != nil {
		return fmt.Errorf("list PBS snapshot datastores: %w", err)
	}
	pbsDatastores := make(map[uuid.UUID]map[string]bool)
	for _, h := range held {
		if pbsDatastores[h.PbsServerID] == nil {
			pbsDatastores[h.PbsServerID] = map[string]bool{}
		}
		pbsDatastores[h.PbsServerID][h.Datastore] = true
	}
	prev, err := s.queries.ListPVEBackupListingsByCluster(passCtx, cluster.ID)
	if err != nil {
		return fmt.Errorf("list backup listings: %w", err)
	}
	perms, permErr := client.GetEffectivePermissions(passCtx)
	if permErr != nil {
		perms = nil
		s.logger.Debug("backup archive sync: could not read the token's permissions; visibility left as it was",
			"cluster_id", cluster.ID, "error", permErr)
	}
	before := make(map[[2]string]db.PveBackupListing, len(prev))
	for _, l := range prev {
		before[[2]string{l.Storage, l.Node}] = l
	}

	plan := planBackupListings(listingInput{Configs: cfgs, Nodes: nodes, Pools: pools, PBSServers: servers, PBSDatastores: pbsDatastores})
	changed := false
	for _, pl := range plan {
		if passCtx.Err() != nil {
			s.logger.Warn("backup archive sync: the pass ran out of time; the storages left keep their last listing",
				"cluster_id", cluster.ID)
			break
		}
		old, seen := before[[2]string{pl.Storage, pl.Node}]
		c, err := s.applyBackupListing(passCtx, client, cluster.ID, pl, perms, permErr == nil, old, seen)
		changed = changed || c
		if err != nil {
			s.logger.Warn("backup archive sync: could not record a listing",
				"cluster_id", cluster.ID, "storage", pl.Storage, "node", pl.Node, "error", err)
		}
	}

	// Storages that are gone take their archives with them. On a fresh
	// deadline from the outer context, as snapshot_sync's cleanup does, so a
	// pass that ran out of time still drops a removed storage.
	cleanupCtx, cancelCleanup := context.WithTimeout(ctx, 30*time.Second)
	defer cancelCleanup()
	if pruned, err := s.pruneBackupArchives(cleanupCtx, cluster.ID, plan); err != nil {
		s.logger.Warn("backup archive sync: could not drop the archives of removed storages",
			"cluster_id", cluster.ID, "error", err)
	} else if pruned {
		changed = true
	}

	if changed && s.eventPub != nil {
		s.eventPub.ClusterEvent(ctx, cluster.ID.String(), events.KindBackupArchiveChange, "cluster", cluster.ID.String(), "sync_complete")
	}
	return nil
}

// applyBackupListing makes one listing and records it, reporting whether what
// the inventory says changed: archives added, changed or removed, or the
// listing's state or visibility.
func (s *Syncer) applyBackupListing(ctx context.Context, client ProxmoxClient, clusterID uuid.UUID, pl plannedListing,
	perms proxmox.AccessPermissions, permsRead bool, old db.PveBackupListing, seen bool,
) (bool, error) {
	key := db.ListPVEBackupArchivesForListingParams{ClusterID: clusterID, Storage: pl.Storage, Node: pl.Node}
	changed := false
	state, reason := listingListed, pl.Unreadable
	switch {
	case pl.RegisteredPBS:
		state = listingRegisteredPBS
		// Its snapshots are pbs_snapshots'; drop any listed before the
		// server was registered, or they would be counted twice.
		n, err := s.queries.DeletePVEBackupArchivesNotInSet(ctx, db.DeletePVEBackupArchivesNotInSetParams{
			ClusterID: clusterID, Storage: pl.Storage, Node: pl.Node, Volids: []string{},
		})
		if err != nil {
			return false, fmt.Errorf("drop a registered PBS storage's archives: %w", err)
		}
		changed = n > 0
	case reason != "":
		state = listingUnreadable
	default:
		listCtx, cancel := context.WithTimeout(ctx, backupListingTimeout)
		items, err := client.GetStorageContentByType(listCtx, pl.ReadNode, pl.Storage, "backup")
		// Read before cancel: the client wraps a transport failure without
		// its cause, so the deadline is known only from the context.
		timedOut := errors.Is(listCtx.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			state, reason = listingUnreadable, listingError(err, timedOut)
			break
		}
		c, err := s.storeArchives(ctx, key, archiveRowsOf(items))
		if err != nil {
			return false, err
		}
		changed = c
	}

	visibility := visibilityUnknown
	if permsRead {
		visibility = backupVisibility(perms, pl.Storage)
	}
	if err := s.queries.UpsertPVEBackupListing(ctx, db.UpsertPVEBackupListingParams{
		ClusterID: clusterID, Storage: pl.Storage, Node: pl.Node, StorageType: pl.Type, Datastore: pl.Datastore,
		State: state, Visibility: visibility, ReadNode: pl.ReadNode, Error: reason,
		KeepVisibility: !permsRead,
	}); err != nil {
		return changed, fmt.Errorf("record the listing: %w", err)
	}
	if !seen || old.State != state || (permsRead && old.Visibility != visibility) {
		changed = true
	}
	return changed, nil
}

// storeArchives makes one listing's stored archives what the listing says:
// the new and changed ones written in one batch, the ones it no longer names
// deleted. Only for a listing that succeeded.
func (s *Syncer) storeArchives(ctx context.Context, key db.ListPVEBackupArchivesForListingParams, rows []archiveRow) (bool, error) {
	existing, err := s.queries.ListPVEBackupArchivesForListing(ctx, key)
	if err != nil {
		return false, fmt.Errorf("read stored archives: %w", err)
	}
	have := make(map[string]db.PveBackupArchive, len(existing))
	for _, a := range existing {
		have[a.Volid] = a
	}
	// Never nil: pgx sends a nil slice as NULL, which deletes nothing.
	volids := make([]string, 0, len(rows))
	var write []archiveRow
	for _, r := range rows {
		volids = append(volids, r.Volid)
		if old, ok := have[r.Volid]; !ok || !sameArchive(old, r) {
			write = append(write, r)
		}
	}
	if len(write) > 0 {
		batch, err := json.Marshal(write)
		if err != nil {
			return false, fmt.Errorf("encode archives: %w", err)
		}
		if err := s.queries.UpsertPVEBackupArchives(ctx, db.UpsertPVEBackupArchivesParams{
			ClusterID: key.ClusterID, Storage: key.Storage, Node: key.Node, Archives: batch,
		}); err != nil {
			return false, fmt.Errorf("write archives: %w", err)
		}
	}
	n, err := s.queries.DeletePVEBackupArchivesNotInSet(ctx, db.DeletePVEBackupArchivesNotInSetParams{
		ClusterID: key.ClusterID, Storage: key.Storage, Node: key.Node, Volids: volids,
	})
	if err != nil {
		return len(write) > 0, fmt.Errorf("delete removed archives: %w", err)
	}
	return len(write) > 0 || n > 0, nil
}

// pruneBackupArchives drops the archives and listings of every listing the
// plan no longer has: the storage was removed, holds no backups any more, or
// its node left the cluster. Only ever called with a plan made from a storage
// configuration that was read.
func (s *Syncer) pruneBackupArchives(ctx context.Context, clusterID uuid.UUID, plan []plannedListing) (bool, error) {
	type listingKey struct {
		Storage string `json:"storage"`
		Node    string `json:"node"`
	}
	keys := make([]listingKey, 0, len(plan))
	for _, pl := range plan {
		keys = append(keys, listingKey{Storage: pl.Storage, Node: pl.Node})
	}
	batch, err := json.Marshal(keys)
	if err != nil {
		return false, fmt.Errorf("encode listing keys: %w", err)
	}
	archives, err := s.queries.DeletePVEBackupArchivesOutsidePlan(ctx, db.DeletePVEBackupArchivesOutsidePlanParams{
		ClusterID: clusterID, Keys: batch,
	})
	if err != nil {
		return false, fmt.Errorf("drop archives: %w", err)
	}
	listings, err := s.queries.DeletePVEBackupListingsOutsidePlan(ctx, db.DeletePVEBackupListingsOutsidePlanParams{
		ClusterID: clusterID, Keys: batch,
	})
	if err != nil {
		return archives > 0, fmt.Errorf("drop listings: %w", err)
	}
	return archives > 0 || listings > 0, nil
}

// listingError is the reason a listing failed, as the inventory keeps it and
// whoever may view the cluster's backups reads it. Proxmox's own refusal is
// kept, which names the storage ("storage 'store01' is not online"); a failure
// to reach Proxmox at all is a fixed sentence, because the transport's text
// carries the cluster's API address (handlers say "Failed to connect to
// Proxmox" for the same reason).
func listingError(err error, timedOut bool) string {
	var apiErr *proxmox.APIError
	switch {
	case timedOut:
		return fmt.Sprintf("Proxmox did not answer within %d s", int(backupListingTimeout/time.Second))
	case errors.As(err, &apiErr):
		return cappedText(apiErr.Message, maxListingErrorLen)
	case errors.Is(err, proxmox.ErrForbidden):
		return "Proxmox refused Nexara's API token the listing"
	case errors.Is(err, proxmox.ErrNotFound):
		return "Proxmox does not know this storage on that node"
	case errors.Is(err, proxmox.ErrConnectionFailed):
		return "Nexara could not reach Proxmox to list it"
	}
	return "The listing failed"
}
