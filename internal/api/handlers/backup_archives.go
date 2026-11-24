package handlers

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// The archive inventory the collector keeps of the backups Proxmox VE lists
// on each backup storage (pve_backup_archives, internal/collector/
// backup_archive_sync.go): a guest's Backups tab, and the Backup page's
// Proxmox VE tab.

// pveArchive is one archive as the API answers it.
type pveArchive struct {
	ClusterID   uuid.UUID `json:"cluster_id"`
	Storage     string    `json:"storage"`
	Node        string    `json:"node"` // "" for a shared storage
	StorageType string    `json:"storage_type"`
	Volid       string    `json:"volid"`
	Vmid        *int32    `json:"vmid"`
	GuestType   string    `json:"guest_type"`
	Format      string    `json:"format"`
	Size        int64     `json:"size"`
	Ctime       int64     `json:"ctime"`
	Notes       string    `json:"notes"`
	Protected   bool      `json:"protected"`
	VerifyState string    `json:"verify_state"`
	Encrypted   bool      `json:"encrypted"`
}

// pveArchiveListed is an archive on the Backup page's list: with the name of
// its cluster, and of the guest holding its VMID, null when none does.
type pveArchiveListed struct {
	pveArchive
	ClusterName string  `json:"cluster_name"`
	GuestName   *string `json:"guest_name"`
}

// pveListing is one listing the collector makes, and how the last one went.
type pveListing struct {
	ClusterID   uuid.UUID  `json:"cluster_id"`
	Storage     string     `json:"storage"`
	Node        string     `json:"node"`
	StorageType string     `json:"storage_type"`
	State       string     `json:"state"`
	Visibility  string     `json:"visibility"`
	ReadNode    string     `json:"read_node"`
	Error       string     `json:"error"`
	ListedAt    *time.Time `json:"listed_at"`
	CheckedAt   time.Time  `json:"checked_at"`
}

// pveStorage is a listing with what it holds, for the Backup page.
type pveStorage struct {
	pveListing
	ClusterName  string `json:"cluster_name"`
	ArchiveCount int64  `json:"archive_count"`
	GuestCount   int64  `json:"guest_count"`
	TotalSize    int64  `json:"total_size"`
	NewestCtime  int64  `json:"newest_ctime"`
}

// guestArchiveList is the list envelope with one more field: every listing of
// the cluster, so the tab can say which storages were checked, which could
// not be read and what the token may not see.
type guestArchiveList struct {
	Items    []pveArchive `json:"items"`
	Total    int64        `json:"total"`
	Listings []pveListing `json:"listings"`
}

func int4Ptr(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	return &v.Int32
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func listingOf(l db.PveBackupListing) pveListing {
	return pveListing{
		ClusterID: l.ClusterID, Storage: l.Storage, Node: l.Node, StorageType: l.StorageType,
		State: l.State, Visibility: l.Visibility, ReadNode: l.ReadNode, Error: l.Error,
		ListedAt: timePtr(l.ListedAt), CheckedAt: l.CheckedAt,
	}
}

// ListClusterBackupArchives handles GET /api/v1/clusters/:cluster_id/backup-archives:
// one guest's archives on the cluster's backup storages, newest first, and
// the cluster's listings.
func (h *BackupHandler) ListClusterBackupArchives(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	rows, err := h.queries.ListPVEBackupArchivesByGuest(c.Context(), db.ListPVEBackupArchivesByGuestParams{
		ClusterID: clusterID, Vmid: safeconv.Int32(int(p.Int("vmid"))),
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list backup archives")
	}
	listings, err := h.queries.ListPVEBackupListingsByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list backup storages")
	}

	out := guestArchiveList{Items: make([]pveArchive, 0, len(rows)), Listings: make([]pveListing, 0, len(listings))}
	for _, r := range rows {
		out.Items = append(out.Items, pveArchive{
			ClusterID: r.ClusterID, Storage: r.Storage, Node: r.Node, StorageType: r.StorageType, Volid: r.Volid,
			Vmid: int4Ptr(r.Vmid), GuestType: r.GuestType, Format: r.Format, Size: r.Size, Ctime: r.Ctime,
			Notes: r.Notes, Protected: r.Protected, VerifyState: r.VerifyState, Encrypted: r.Encrypted,
		})
	}
	for _, l := range listings {
		out.Listings = append(out.Listings, listingOf(l))
	}
	out.Total = int64(len(out.Items))
	return c.JSON(out)
}

// archiveScope resolves the caller's view:backup scope for a listing that
// spans every cluster, and the optional filter_cluster_id, which must name a
// cluster the caller may see (403 otherwise, as on /guest-snapshots). query is
// false when the caller can see no cluster at all.
func archiveScope(c fiber.Ctx, p *apischema.Params) (access clusterAccess, ids []uuid.UUID, filter pgtype.UUID, query bool, err error) {
	access, err = accessibleClusters(c, "view", "backup")
	if err != nil {
		return access, nil, filter, false, err
	}
	if cid := p.String("filter_cluster_id"); cid != "" {
		id, err := parseParamUUID(cid)
		if err != nil {
			return access, nil, filter, false, err
		}
		if !access.PermitsCluster(id) {
			return access, nil, filter, false, fiber.NewError(fiber.StatusForbidden, "Insufficient permissions")
		}
		filter = pgtype.UUID{Bytes: id, Valid: true}
	}
	ids, query = clusterScopeFilter(access)
	return access, ids, filter, query, nil
}

// ListBackupArchives handles GET /api/v1/backup-archives: every archive on the
// backup storages of the clusters the caller holds view:backup on.
func (h *BackupHandler) ListBackupArchives(c fiber.Ctx, p *apischema.Params) error {
	access, ids, filter, query, err := archiveScope(c, p)
	if err != nil {
		return err
	}
	if !query {
		return RespondList(c, []pveArchiveListed{}, 0)
	}
	rows, err := h.queries.ListAllPVEBackupArchives(c.Context(), db.ListAllPVEBackupArchivesParams{
		AccessibleClusterIds: ids, ClusterID: filter,
	})
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list backup archives")
	}
	items := make([]pveArchiveListed, 0, len(rows))
	for _, r := range rows {
		// The SQL scope already applied; the row check keeps the answer to
		// the same set PermitsCluster decides, as the tasks list does.
		if !access.PermitsCluster(r.ClusterID) {
			continue
		}
		var guest *string
		if r.GuestName.Valid {
			guest = &r.GuestName.String
		}
		items = append(items, pveArchiveListed{
			pveArchive: pveArchive{
				ClusterID: r.ClusterID, Storage: r.Storage, Node: r.Node, StorageType: r.StorageType, Volid: r.Volid,
				Vmid: int4Ptr(r.Vmid), GuestType: r.GuestType, Format: r.Format, Size: r.Size, Ctime: r.Ctime,
				Notes: r.Notes, Protected: r.Protected, VerifyState: r.VerifyState, Encrypted: r.Encrypted,
			},
			ClusterName: r.ClusterName,
			GuestName:   guest,
		})
	}
	return RespondItems(c, items)
}

// ListBackupStorages handles GET /api/v1/backup-storages: every listing on the
// clusters the caller holds view:backup on, with what each holds.
func (h *BackupHandler) ListBackupStorages(c fiber.Ctx, p *apischema.Params) error {
	access, ids, filter, query, err := archiveScope(c, p)
	if err != nil {
		return err
	}
	if !query {
		return RespondList(c, []pveStorage{}, 0)
	}
	rows, err := h.queries.ListPVEBackupStorages(c.Context(), ids)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list backup storages")
	}
	items := make([]pveStorage, 0, len(rows))
	for _, r := range rows {
		if !access.PermitsCluster(r.ClusterID) || (filter.Valid && uuid.UUID(filter.Bytes) != r.ClusterID) {
			continue
		}
		items = append(items, pveStorage{
			pveListing: listingOf(db.PveBackupListing{
				ClusterID: r.ClusterID, Storage: r.Storage, Node: r.Node, StorageType: r.StorageType,
				State: r.State, Visibility: r.Visibility, ReadNode: r.ReadNode, Error: r.Error,
				ListedAt: r.ListedAt, CheckedAt: r.CheckedAt,
			}),
			ClusterName:  r.ClusterName,
			ArchiveCount: r.ArchiveCount,
			GuestCount:   r.GuestCount,
			TotalSize:    r.TotalSize,
			NewestCtime:  r.NewestCtime,
		})
	}
	return RespondItems(c, items)
}
