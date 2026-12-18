// Package backuparchive keeps the inventory of backup archives Proxmox VE
// lists on each backup storage (pve_backup_archives, migrations/000161), so a
// guest backed up to an NFS share, a directory or a CephFS has its backups
// shown and counted, not only one backed up to a registered PBS server or by
// Veeam.
//
// One Inventory per process (internal/app builds it): the collector's passes
// and an operator's Refresh go through the same instance. It imports neither
// the collector nor the API handlers, which both use it.
package backuparchive

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/proxmox"
)

const (
	// passTimeout bounds one cluster's pass. A storage left unlisted when it
	// runs out keeps the rows of its last listing.
	passTimeout = 4 * time.Minute
	// listingTimeout bounds one storage's listing, so one NFS server that
	// stopped answering costs a pass 30 s, not its whole budget.
	listingTimeout = 30 * time.Second
	// maxListingErrorLen caps the reason a listing failed, which is Proxmox's
	// text and shown to whoever may view the cluster's backups.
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

// Queries is what a pass reads and writes. *db.Queries satisfies it.
type Queries interface {
	ListNodesByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Node, error)
	ListStoragePoolsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.StoragePool, error)
	ListActivePBSServers(ctx context.Context) ([]db.PbsServer, error)
	ListPBSSnapshotDatastores(ctx context.Context) ([]db.ListPBSSnapshotDatastoresRow, error)
	ListPVEBackupListingsByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.PveBackupListing, error)
	UpsertPVEBackupListing(ctx context.Context, arg db.UpsertPVEBackupListingParams) error
	ListPVEBackupArchivesForListing(ctx context.Context, arg db.ListPVEBackupArchivesForListingParams) ([]db.PveBackupArchive, error)
	UpsertPVEBackupArchives(ctx context.Context, arg db.UpsertPVEBackupArchivesParams) error
	DeletePVEBackupArchivesNotInSet(ctx context.Context, arg db.DeletePVEBackupArchivesNotInSetParams) (int64, error)
	DeletePVEBackupArchivesOutsidePlan(ctx context.Context, arg db.DeletePVEBackupArchivesOutsidePlanParams) (int64, error)
	DeletePVEBackupListingsOutsidePlan(ctx context.Context, arg db.DeletePVEBackupListingsOutsidePlanParams) (int64, error)

	// The facts pass (facts.go).
	CandidateQueries
	ListChosenPortalBackupStorages(ctx context.Context, clusterID uuid.UUID) ([]string, error)
	ListPortalBackupRecords(ctx context.Context, clusterID uuid.UUID) ([]db.ListPortalBackupRecordsRow, error)
	DeleteBackupFactsOfChangedStorage(ctx context.Context, arg db.DeleteBackupFactsOfChangedStorageParams) (int64, error)
	UpsertBackupFacts(ctx context.Context, arg db.UpsertBackupFactsParams) error
	ListBackupFactsIDs(ctx context.Context, clusterID uuid.UUID) ([]uuid.UUID, error)
	ListBackupFactsInArchives(ctx context.Context, clusterID uuid.UUID) ([]uuid.UUID, error)
	ListBackupFactsCandidatesInPBS(ctx context.Context, clusterID uuid.UUID) ([]db.ListBackupFactsCandidatesInPBSRow, error)
	DeleteBackupFactsByIDs(ctx context.Context, arg db.DeleteBackupFactsByIDsParams) (int64, error)
}

// Client is the slice of the Proxmox client a pass uses.
type Client interface {
	ListStorageConfigs(ctx context.Context) ([]proxmox.StorageConfig, error)
	GetStorageContentByType(ctx context.Context, node, storage, content string) ([]proxmox.StorageContent, error)
	GetEffectivePermissions(ctx context.Context) (proxmox.AccessPermissions, error)
	ExtractBackupConfig(ctx context.Context, node, volume string) (string, error)
}

// Publisher is told when a pass changed a cluster's inventory.
// *events.Publisher satisfies it, nil receiver included.
type Publisher interface {
	ClusterEvent(ctx context.Context, clusterID, kind, resourceType, resourceID, action string)
}

// Inventory brings clusters' archive inventories up to date.
type Inventory struct {
	// base is the process's lifetime, which every pass runs on: a pass serves
	// every caller waiting for it, so no one caller's context may cut it short.
	base    context.Context
	queries Queries
	events  Publisher // nil publishes nothing
	logger  *slog.Logger

	mu     sync.Mutex
	passes map[uuid.UUID]*clusterPasses
	// onWait, when set, hears a caller start waiting on a running pass, so a
	// test can line callers up without sleeping.
	onWait func()

	// The facts pass's clock and bounds, which a test replaces.
	now                  func() time.Time
	factsRead, factsStep time.Duration
}

// clusterPasses is one cluster's pass bookkeeping.
type clusterPasses struct {
	running chan struct{} // closed when the running pass ends; nil while none runs
	started time.Time     // when the running pass started
	// The last pass to finish: when it started, and what it reported.
	lastStarted time.Time
	lastChanged bool
	lastErr     error
}

// NewInventory builds the process's one Inventory, whose passes run on base
// (the process's lifetime). Call it only from internal/app: a second instance
// would let two passes over a cluster overlap.
func NewInventory(base context.Context, queries Queries, pub Publisher, logger *slog.Logger) *Inventory {
	return &Inventory{base: base, queries: queries, events: pub, logger: logger, passes: map[uuid.UUID]*clusterPasses{},
		now: time.Now, factsRead: factsReadTimeout, factsStep: factsStepBudget}
}

// SyncCluster brings one cluster's archive inventory up to date and reports
// whether it changed. Passes over a cluster run one at a time, and a caller is
// answered only by a pass that started after it asked: one that finds a pass
// running waits for it, and the callers that waited share the pass after it.
// Otherwise a listing made before a volume delete finished could be written
// after the re-list the delete asked for, and bring the archive back.
//
// A caller whose ctx ends stops waiting; the pass goes on for the others.
//
// Process-local: a pass in another replica (an operator's Refresh served
// there) can still overlap the collector leader's, and the pass after it
// heals what the older listing wrote.
func (inv *Inventory) SyncCluster(ctx context.Context, client Client, clusterID uuid.UUID) (bool, error) {
	asked := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return false, fmt.Errorf("wait for the backup archive pass: %w", err)
		}
		inv.mu.Lock()
		p := inv.passes[clusterID]
		if p == nil {
			p = &clusterPasses{}
			inv.passes[clusterID] = p
		}
		wait := p.running
		joined := wait != nil
		if !joined {
			if !p.lastStarted.IsZero() && !p.lastStarted.Before(asked) {
				changed, err := p.lastChanged, p.lastErr
				inv.mu.Unlock()
				return changed, err
			}
			wait = make(chan struct{})
			p.running, p.started = wait, time.Now()
			go inv.run(client, clusterID, p, wait)
		}
		inv.mu.Unlock()
		if joined && inv.onWait != nil {
			inv.onWait()
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return false, fmt.Errorf("wait for the backup archive pass: %w", ctx.Err())
		}
	}
}

// run makes a pass and records it, a panic included, so a cluster's waiters
// are never left waiting on a pass that is gone.
func (inv *Inventory) run(client Client, clusterID uuid.UUID, p *clusterPasses, done chan struct{}) {
	var changed bool
	var err error
	defer func() {
		if r := recover(); r != nil {
			inv.logger.Error("backup archive pass panicked", "cluster_id", clusterID, "panic", r)
			changed, err = false, fmt.Errorf("backup archive pass panicked: %v", r)
		}
		inv.mu.Lock()
		p.lastStarted, p.lastChanged, p.lastErr = p.started, changed, err
		p.running = nil
		inv.mu.Unlock()
		close(done)
	}()
	changed, err = inv.pass(inv.base, client, clusterID)
}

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
	// Datastore and Namespace are a pbs storage's datastore on its server and
	// the one namespace of it the storage reads ("" the root), which backup
	// coverage matches a registered one's PBS snapshots by; empty otherwise.
	Datastore, Namespace string
	// ReadNode is the node the listing is read through.
	ReadNode string
	// RegisteredPBS marks a pbs storage whose snapshots come from the PBS
	// server itself (pbs_snapshots); it is not listed here.
	RegisteredPBS bool
	// PBSServerID is the registered server a RegisteredPBS listing is tied to.
	PBSServerID uuid.UUID
	// Unreadable is why the listing cannot be made this pass; empty when it
	// can. Its archives are kept as the last listing left them.
	Unreadable string
}

// listingInput is what planBackupListings decides from: the cluster's storage
// configuration, its nodes and storage pools as the collector last read them,
// the PBS servers registered in Nexara, and the datastores and namespaces each
// of those has snapshots in pbs_snapshots of.
type listingInput struct {
	Configs       []proxmox.StorageConfig
	Nodes         []db.Node
	Pools         []db.StoragePool
	PBSServers    []db.PbsServer
	PBSDatastores map[uuid.UUID]map[pbsPlace]bool
}

// pbsPlace is a PBS datastore and one namespace of it ("" the root): a pbs
// storage reads exactly one (pve-storage PBSPlugin).
type pbsPlace struct{ Datastore, NS string }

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

		datastore, namespace := "", ""
		if cfg.Type == "pbs" {
			datastore, namespace = cfg.Datastore, cfg.Namespace
		}
		// Left to pbs_snapshots only when Nexara holds that server's snapshots
		// of that datastore and namespace: its own sync is what fills it, and
		// one its token may not list would otherwise be counted nowhere.
		if cfg.Type == "pbs" {
			if srv, ok := pbstie.TiedServer(pbstie.StorageOf(cfg), in.PBSServers); ok &&
				in.PBSDatastores[srv.ID][pbsPlace{cfg.Datastore, cfg.Namespace}] {
				plan = append(plan, plannedListing{Storage: cfg.Storage, Type: cfg.Type, Datastore: datastore,
					Namespace: namespace, RegisteredPBS: true, PBSServerID: srv.ID})
				continue
			}
		}
		if shared {
			l := plannedListing{Storage: cfg.Storage, Type: cfg.Type, Datastore: datastore, Namespace: namespace,
				Unreadable: disabled}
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
			l := plannedListing{Storage: cfg.Storage, Node: n, Type: cfg.Type, Datastore: datastore, Namespace: namespace,
				ReadNode: n, Unreadable: disabled}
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

// activeNodes is the nodes where Proxmox last reported the storage active.
func activeNodes(storage string, nodes []db.Node, pools []db.StoragePool) map[string]bool {
	names := make(map[uuid.UUID]string, len(nodes))
	for _, n := range nodes {
		names[n.ID] = n.Name
	}
	active := map[string]bool{}
	for _, p := range pools {
		if name, ok := names[p.NodeID]; ok && p.Storage == storage && p.Active {
			active[name] = true
		}
	}
	return active
}

// ActiveOn says whether Proxmox last reported the storage active on the node.
// A node a shared storage is not configured for, or whose mount dropped,
// cannot read an archive there, and Proxmox's volume read then answers as it
// does for an archive that is gone.
func ActiveOn(storage, node string, nodes []db.Node, pools []db.StoragePool) bool {
	return activeNodes(storage, nodes, pools)[node]
}

// ReadNode is the node an action on an archive goes through. A local archive
// (archiveNode set) is on its own node's disk, which no other node can reach.
// A shared one goes through an online node where the storage is active: the
// one its listing was read through while it still is, else the first. ""
// when there is none.
func ReadNode(storage, archiveNode, listedThrough string, nodes []db.Node, pools []db.StoragePool) string {
	status := make(map[string]string, len(nodes))
	all := make([]string, 0, len(nodes))
	for _, n := range nodes {
		status[n.Name] = n.Status
		all = append(all, n.Name)
	}
	if archiveNode != "" {
		if status[archiveNode] == "online" {
			return archiveNode
		}
		return ""
	}
	active := activeNodes(storage, nodes, pools)
	if status[listedThrough] == "online" && active[listedThrough] {
		return listedThrough
	}
	slices.Sort(all)
	for _, n := range all {
		if status[n] == "online" && active[n] {
			return n
		}
	}
	return ""
}

// FirstLineCapped is an archive's notes as the storage listing gives them and
// the inventory keeps them: the first line, capped. Writing a note through
// Nexara stores it this way, so the next listing does not rewrite the row.
func FirstLineCapped(notes string) string {
	first, _, _ := strings.Cut(notes, "\n")
	return CappedText(first, maxArchiveNotesLen)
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
			Notes:     CappedText(it.Notes, maxArchiveNotesLen),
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

// pass brings one cluster's archive inventory up to date. Nothing is deleted
// on a read that failed: no storage configuration, or an empty one (every
// Proxmox has "local"; a token that may not audit storage is shown none) ends
// the pass before any write, and a storage whose listing fails keeps the
// archives of its last listing.
func (inv *Inventory) pass(ctx context.Context, client Client, clusterID uuid.UUID) (bool, error) {
	passCtx, cancel := context.WithTimeout(ctx, passTimeout)
	defer cancel()

	cfgs, err := client.ListStorageConfigs(passCtx)
	if err != nil {
		return false, fmt.Errorf("read storage configuration: %w", err)
	}
	if len(cfgs) == 0 {
		return false, errors.New("the storage configuration came back empty")
	}
	nodes, err := inv.queries.ListNodesByCluster(passCtx, clusterID)
	if err != nil {
		return false, fmt.Errorf("list nodes: %w", err)
	}
	pools, err := inv.queries.ListStoragePoolsByCluster(passCtx, clusterID)
	if err != nil {
		return false, fmt.Errorf("list storage pools: %w", err)
	}
	servers, err := inv.queries.ListActivePBSServers(passCtx)
	if err != nil {
		return false, fmt.Errorf("list PBS servers: %w", err)
	}
	held, err := inv.queries.ListPBSSnapshotDatastores(passCtx)
	if err != nil {
		return false, fmt.Errorf("list PBS snapshot datastores: %w", err)
	}
	pbsDatastores := make(map[uuid.UUID]map[pbsPlace]bool)
	for _, h := range held {
		if pbsDatastores[h.PbsServerID] == nil {
			pbsDatastores[h.PbsServerID] = map[pbsPlace]bool{}
		}
		pbsDatastores[h.PbsServerID][pbsPlace{h.Datastore, h.Ns}] = true
	}
	prev, err := inv.queries.ListPVEBackupListingsByCluster(passCtx, clusterID)
	if err != nil {
		return false, fmt.Errorf("list backup listings: %w", err)
	}
	perms, permErr := client.GetEffectivePermissions(passCtx)
	if permErr != nil {
		perms = nil
		inv.logger.Debug("backup archive sync: could not read the token's permissions; visibility left as it was",
			"cluster_id", clusterID, "error", permErr)
	}
	before := make(map[[2]string]db.PveBackupListing, len(prev))
	for _, l := range prev {
		before[[2]string{l.Storage, l.Node}] = l
	}

	plan := planBackupListings(listingInput{Configs: cfgs, Nodes: nodes, Pools: pools, PBSServers: servers, PBSDatastores: pbsDatastores})
	changed := false
	for _, pl := range plan {
		if passCtx.Err() != nil {
			inv.logger.Warn("backup archive sync: the pass ran out of time; the storages left keep their last listing",
				"cluster_id", clusterID)
			break
		}
		old, seen := before[[2]string{pl.Storage, pl.Node}]
		c, err := inv.applyBackupListing(passCtx, client, clusterID, pl, perms, permErr == nil, old, seen)
		changed = changed || c
		if err != nil {
			inv.logger.Warn("backup archive sync: could not record a listing",
				"cluster_id", clusterID, "storage", pl.Storage, "node", pl.Node, "error", err)
		}
	}

	// Ended early, out of time or with the process stopping: the storages it
	// did not reach, or whose listing it cut, keep their last listing, and a
	// caller waiting on this pass is told so rather than that it is current.
	var incomplete error
	if passCtx.Err() != nil {
		incomplete = errors.New("the pass ended before it had listed every storage; the rest keep their last listing")
	}

	// Storages that are gone take their archives with them. On a fresh
	// deadline from the outer context, as snapshot_sync's cleanup does, so a
	// pass that ran out of time still drops a removed storage.
	cleanupCtx, cancelCleanup := context.WithTimeout(ctx, 30*time.Second)
	defer cancelCleanup()
	if pruned, err := inv.pruneBackupArchives(cleanupCtx, clusterID, plan); err != nil {
		inv.logger.Warn("backup archive sync: could not drop the archives of removed storages",
			"cluster_id", clusterID, "error", err)
	} else if pruned {
		changed = true
	}

	if changed && inv.events != nil {
		inv.events.ClusterEvent(ctx, clusterID.String(), events.KindBackupArchiveChange, "cluster", clusterID.String(), "sync_complete")
	}
	return changed, incomplete
}

// applyBackupListing makes one listing and records it, reporting whether what
// the inventory says changed: archives added, changed or removed, or the
// listing's state or visibility.
func (inv *Inventory) applyBackupListing(ctx context.Context, client Client, clusterID uuid.UUID, pl plannedListing,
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
		n, err := inv.queries.DeletePVEBackupArchivesNotInSet(ctx, db.DeletePVEBackupArchivesNotInSetParams{
			ClusterID: clusterID, Storage: pl.Storage, Node: pl.Node, Volids: []string{},
		})
		if err != nil {
			return false, fmt.Errorf("drop a registered PBS storage's archives: %w", err)
		}
		changed = n > 0
	case reason != "":
		state = listingUnreadable
	default:
		listCtx, cancel := context.WithTimeout(ctx, listingTimeout)
		items, err := client.GetStorageContentByType(listCtx, pl.ReadNode, pl.Storage, "backup")
		// Read before cancel: the client wraps a transport failure without
		// its cause, so the deadline is known only from the context.
		timedOut := errors.Is(listCtx.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			state, reason = listingUnreadable, listingError(err, timedOut)
			break
		}
		c, err := inv.storeArchives(ctx, key, archiveRowsOf(items))
		if err != nil {
			return false, err
		}
		changed = c
	}

	visibility := visibilityUnknown
	if permsRead {
		visibility = backupVisibility(perms, pl.Storage)
	}
	if err := inv.queries.UpsertPVEBackupListing(ctx, db.UpsertPVEBackupListingParams{
		ClusterID: clusterID, Storage: pl.Storage, Node: pl.Node, StorageType: pl.Type, Datastore: pl.Datastore,
		Namespace: pl.Namespace, State: state, Visibility: visibility, ReadNode: pl.ReadNode, Error: reason,
		PbsServerID:    pgtype.UUID{Bytes: pl.PBSServerID, Valid: pl.PBSServerID != uuid.Nil},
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
func (inv *Inventory) storeArchives(ctx context.Context, key db.ListPVEBackupArchivesForListingParams, rows []archiveRow) (bool, error) {
	existing, err := inv.queries.ListPVEBackupArchivesForListing(ctx, key)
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
		if err := inv.queries.UpsertPVEBackupArchives(ctx, db.UpsertPVEBackupArchivesParams{
			ClusterID: key.ClusterID, Storage: key.Storage, Node: key.Node, Archives: batch,
		}); err != nil {
			return false, fmt.Errorf("write archives: %w", err)
		}
	}
	n, err := inv.queries.DeletePVEBackupArchivesNotInSet(ctx, db.DeletePVEBackupArchivesNotInSetParams{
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
func (inv *Inventory) pruneBackupArchives(ctx context.Context, clusterID uuid.UUID, plan []plannedListing) (bool, error) {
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
	archives, err := inv.queries.DeletePVEBackupArchivesOutsidePlan(ctx, db.DeletePVEBackupArchivesOutsidePlanParams{
		ClusterID: clusterID, Keys: batch,
	})
	if err != nil {
		return false, fmt.Errorf("drop archives: %w", err)
	}
	listings, err := inv.queries.DeletePVEBackupListingsOutsidePlan(ctx, db.DeletePVEBackupListingsOutsidePlanParams{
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
		return fmt.Sprintf("Proxmox did not answer within %d s", int(listingTimeout/time.Second))
	case errors.As(err, &apiErr):
		return CappedText(apiErr.Message, maxListingErrorLen)
	case errors.Is(err, proxmox.ErrForbidden):
		return "Proxmox refused Nexara's API token the listing"
	case errors.Is(err, proxmox.ErrNotFound):
		return "Proxmox does not know this storage on that node"
	case errors.Is(err, proxmox.ErrConnectionFailed):
		return "Nexara could not reach Proxmox to list it"
	}
	return "The listing failed"
}

// CappedText is text from a node kept for display: at most limit runes, and
// without control or bidirectional-override characters. A guest agent's or an
// operator's text can carry any: a NUL would fail a jsonb write on every pass,
// and the others would let the text be shown as something it does not say.
func CappedText(s string, limit int) string {
	// Cut first, at a length no capped text exceeds: a node can send a line
	// of any length, and a split rune at the cut is dropped below.
	byteLimit := 4*limit + 4
	cut := len(s) > byteLimit
	if cut {
		s = s[:byteLimit]
	}
	r := []rune(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, "")))
	switch {
	case len(r) > limit:
		return string(r[:limit]) + "…"
	case cut:
		return string(r) + "…"
	}
	return string(r)
}
