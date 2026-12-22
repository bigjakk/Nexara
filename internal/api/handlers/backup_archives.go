package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/backuparchive"
	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/events"
	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/safeconv"
)

// The archive inventory of the backups Proxmox VE lists on each backup storage
// (pve_backup_archives, kept by internal/backuparchive): a guest's Backups tab,
// and the Backup page's Proxmox VE tab.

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

// SetBackupArchives attaches the process's archive inventory, which Refresh
// runs a pass of. Without one Refresh answers 503.
func (h *BackupHandler) SetBackupArchives(inv *backuparchive.Inventory) {
	h.archives = inv
}

// archiveRef is the archive an action names: its volume id, and its node, ""
// for a shared storage. Its storage is the volume id's prefix.
type archiveRef struct {
	Volid, Node, Storage string
}

func archiveRefOf(p *apischema.Params) (archiveRef, error) {
	volid := p.String("volid")
	storage, _, ok := strings.Cut(volid, ":")
	if !ok || storage == "" {
		return archiveRef{}, fiber.NewError(fiber.StatusBadRequest, "volid must be a volume id, storage:backup/<file>")
	}
	return archiveRef{Volid: volid, Node: p.String("node"), Storage: storage}, nil
}

// archiveFor reads the archive an action names from the inventory. Only an
// archive Nexara has listed can be acted on, and only while its storage was
// read at the last listing: an action does not rest on a list Nexara could
// not refresh.
func (h *BackupHandler) archiveFor(c fiber.Ctx, clusterID uuid.UUID, ref archiveRef) (db.GetPVEBackupArchiveRow, error) {
	a, err := h.queries.GetPVEBackupArchive(c.Context(), db.GetPVEBackupArchiveParams{
		ClusterID: clusterID, Storage: ref.Storage, Node: ref.Node, Volid: ref.Volid,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return a, fiber.NewError(fiber.StatusNotFound, "Nexara has not listed this backup archive. Refresh the list and try again.")
	}
	if err != nil {
		return a, fiber.NewError(fiber.StatusInternalServerError, "Failed to read the backup archive")
	}
	if a.ListingState != "listed" {
		return a, fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
			"Nexara could not read %s at its last listing, so it will not act on what it last saw there. Refresh once %s answers.",
			a.Storage, a.Storage))
	}
	return a, nil
}

// archiveNode is the node an action on the archive goes through
// (backuparchive.ReadNode).
func (h *BackupHandler) archiveNode(c fiber.Ctx, clusterID uuid.UUID, a db.GetPVEBackupArchiveRow) (string, error) {
	return h.listingNode(c, clusterID, a.Storage, a.Node, a.ListingReadNode)
}

// listingNode is the node an action on a listing's storage goes through: a
// local storage's own, or for a shared one an online node where it is active
// (backuparchive.ReadNode).
func (h *BackupHandler) listingNode(c fiber.Ctx, clusterID uuid.UUID, storage, node, listedThrough string) (string, error) {
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to list nodes")
	}
	var pools []db.StoragePool
	if node == "" {
		if pools, err = h.queries.ListStoragePoolsByCluster(c.Context(), clusterID); err != nil {
			return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to list storage pools")
		}
	}
	read := backuparchive.ReadNode(storage, node, listedThrough, nodes, pools)
	if read == "" {
		if node != "" {
			return "", fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
				"%s is not online, and %s on it is its local storage, which no other node can read.", node, storage))
		}
		return "", fiber.NewError(fiber.StatusConflict, fmt.Sprintf("No online node can reach %s now.", storage))
	}
	return read, nil
}

// storageReachableFrom refuses a node Proxmox last reported the storage not
// active on (backuparchive.ActiveOn).
func (h *BackupHandler) storageReachableFrom(c fiber.Ctx, clusterID uuid.UUID, storage, node string) error {
	nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list nodes")
	}
	pools, err := h.queries.ListStoragePoolsByCluster(c.Context(), clusterID)
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to list storage pools")
	}
	if !backuparchive.ActiveOn(storage, node, nodes, pools) {
		return fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
			"%s cannot reach %s now: Proxmox reports the storage not active there. Nothing was changed.", node, storage))
	}
	return nil
}

// archiveMissingPhrases are pve-storage's dies for a volume that is not there
// (API2/Storage/Content.pm info: "volume_size_info on '<volid>' failed - no
// format"; Storage.pm: "storage '<id>' does not exist", and extractconfig's
// abs_filesystem_path: "can't find file '<volid>'"), a plain 500 that
// mapProxmoxError would report as the cluster failing.
var archiveMissingPhrases = []string{"failed - no format", "failed - no size", "does not exist", "can't find file"}

// archiveProtectLimitPhrases is pve-storage's refusal to protect one more
// backup of a guest than the storage allows (Storage.pm
// update_volume_attribute: "The number of protected backups per guest is
// limited to <n> on storage '<id>'").
var archiveProtectLimitPhrases = []string{"number of protected backups per guest is limited"}

// mapArchiveVolumeError is the archive half of mapMissingObjectError, with the
// protection limit as the 409 it is.
func mapArchiveVolumeError(storage string, err error) error {
	mapped := mapProxmoxDieError(fiber.StatusConflict,
		"This guest already has as many protected backups on "+storage+" as Proxmox allows. Remove another one's protection first.",
		archiveProtectLimitPhrases, err)
	var fe *fiber.Error
	if errors.As(mapped, &fe) && fe.Code == fiber.StatusConflict {
		return mapped
	}
	return mapMissingObjectError("Proxmox no longer has this archive on "+storage+". Refresh the list.", archiveMissingPhrases, err)
}

// archiveAuditDetails is what an archive's audit row records. Never its notes:
// they are the operator's free text.
func archiveAuditDetails(a db.GetPVEBackupArchiveRow, node string) json.RawMessage {
	d := map[string]any{"storage": a.Storage, "volume": a.Volid, "node": node, "resource_name": a.Volid}
	if a.Vmid.Valid {
		d["vmid"] = a.Vmid.Int32
	}
	raw, _ := json.Marshal(d)
	return raw
}

// RestoreBackupArchive handles POST /api/v1/clusters/:cluster_id/backup-archives/restore:
// a guest restored from an archive Proxmox VE lists on one of the cluster's
// backup storages. manage:backup on the cluster is declared. From the request
// alone, before any row is read, force needs delete on the archive's kind and
// start_after_restore execute on it, as on the PBS restore. A local archive
// restores on its own node only.
func (h *BackupHandler) RestoreBackupArchive(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	container := p.String("backup_type") == "ct"
	if p.Bool("start_after_restore") {
		if err := requireGuestPowerPerm(c, guestResource(container), clusterID, "Starting the guest after the restore"); err != nil {
			return err
		}
	}
	if p.Bool("force") {
		if err := requireGuestActionPerm(c, "delete", guestResource(container), clusterID, "Restoring over an existing guest"); err != nil {
			return err
		}
	}
	if err := requireRestoreOptionPerms(c, p, clusterID, container); err != nil {
		return err
	}
	ref, err := archiveRefOf(p)
	if err != nil {
		return err
	}
	archive, err := h.archiveFor(c, clusterID, ref)
	if err != nil {
		return err
	}
	if want := map[bool]string{true: "lxc", false: "qemu"}[container]; archive.GuestType != want {
		if archive.GuestType == "" {
			return fiber.NewError(fiber.StatusBadRequest, "Nexara cannot tell whether this archive holds a VM or a container.")
		}
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf("This archive holds %s, not %s.",
			map[bool]string{true: "a container", false: "a VM"}[archive.GuestType == "lxc"],
			map[bool]string{true: "a container", false: "a VM"}[container]))
	}
	// pct restore with no storage puts the disks on "local", as on the PBS restore.
	targetStorage := p.String("target_storage")
	if container && targetStorage == "" {
		return fiber.NewError(fiber.StatusBadRequest,
			"A container restore needs a storage for its disks: Proxmox would otherwise put them on 'local'.")
	}
	if err := restoreOptionRefusal(p, container, archive.Format); err != nil {
		return err
	}
	vmid := int(p.Int("vmid"))
	targetNode := p.String("target_node")

	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID, 60*time.Second)
	if err != nil {
		return err
	}
	// Proxmox applies no limit to a restore from Proxmox Backup Server.
	if !strings.HasPrefix(archive.Format, "pbs-") {
		if err := requireBandwidthOverridePerm(c, client, clusterID, "restore", "storage", optIntPtr(p.OptInt("bwlimit"))); err != nil {
			return err
		}
	}
	var overwrite restoreOverwrite
	if p.Bool("force") {
		if overwrite, err = h.restoreOverwriteOf(c, clusterID, vmid, container); err != nil {
			return err
		}
		if overwrite.exists {
			targetNode = overwrite.node
		}
	}
	// A local archive is on its own node's disk, which no other node can read.
	if archive.Node != "" && targetNode != archive.Node {
		if overwrite.exists {
			return fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
				"VMID %d is on %s, and this archive is on %s's local storage, which only %s can read. Nothing was changed.",
				vmid, targetNode, archive.Node, archive.Node))
		}
		return fiber.NewError(fiber.StatusBadRequest, fmt.Sprintf(
			"This archive is on %s's local storage: only %s can restore it.", archive.Node, archive.Node))
	}
	// The node can reach the storage, and the archive is still there: both
	// checked before any guest is stopped. The volume read alone cannot tell
	// the two apart.
	if err := h.storageReachableFrom(c, clusterID, archive.Storage, targetNode); err != nil {
		return err
	}
	if _, err := client.GetStorageVolume(c.Context(), targetNode, archive.Storage, archive.Volid); err != nil {
		return mapArchiveVolumeError(archive.Storage, err)
	}
	allowMismatch, err := h.identityOverride(c, p, clusterID, targetNode)
	if err != nil {
		return err
	}
	if err := h.identityRefusal(c, p, client, clusterID, overwrite, archive.Volid); err != nil {
		return err
	}
	if !container {
		if err := refuseHeldVMID(c, h.queries, clusterID, vmid); err != nil {
			return err
		}
	}
	if err := h.stopForRestore(c, client, clusterID, overwrite); err != nil {
		return err
	}

	params := withRestoreOptions(p, proxmox.RestoreParams{
		VMID: vmid, Archive: archive.Volid, Storage: targetStorage,
		Force: p.Bool("force"), Unique: p.Bool("unique"), Start: p.Bool("start_after_restore"),
		AllowIdentityMismatch: allowMismatch,
	})
	var upid string
	if container {
		upid, err = client.RestoreCT(c.Context(), targetNode, params)
	} else {
		upid, err = client.RestoreVM(c.Context(), targetNode, params)
	}
	if err != nil {
		return mapProxmoxError(err)
	}
	extra := map[string]any{
		"backup_type":             p.String("backup_type"),
		"target_node":             targetNode,
		"vmid":                    vmid,
		"storage":                 targetStorage,
		"from_storage":            archive.Storage,
		"archive":                 archive.Volid,
		"force":                   p.Bool("force"),
		"unique":                  p.Bool("unique"),
		"start_after_restore":     p.Bool("start_after_restore"),
		"allow_identity_mismatch": allowMismatch,
	}
	maps.Copy(extra, restoreOptionDetails(params))
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         targetNode,
		ResourceType: "backup",
		ResourceID:   strconv.Itoa(vmid) + "/" + p.String("backup_type"),
		Action:       "backup_restored",
		UPID:         upid,
		Description:  "Restore " + archive.Volid + " → VMID " + strconv.Itoa(vmid) + " on " + targetNode,
		Extra:        extra,
	})
	return c.JSON(fiber.Map{"upid": upid, "status": "restoring"})
}

// DeleteBackupArchive handles DELETE /api/v1/clusters/:cluster_id/backup-archives:
// one archive Nexara has listed, deleted as a task. The inventory loses it
// when the collector re-lists the storage after the task.
func (h *BackupHandler) DeleteBackupArchive(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	ref, err := archiveRefOf(p)
	if err != nil {
		return err
	}
	archive, err := h.archiveFor(c, clusterID, ref)
	if err != nil {
		return err
	}
	node, err := h.archiveNode(c, clusterID, archive)
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	// Read live: Proxmox accepts the delete of a protected archive and fails
	// its task afterwards, so it is refused here instead.
	vol, err := client.GetStorageVolume(c.Context(), node, archive.Storage, archive.Volid)
	if err != nil {
		return mapArchiveVolumeError(archive.Storage, err)
	}
	if bool(vol.Protected) {
		return fiber.NewError(fiber.StatusConflict, "This archive is protected. Remove its protection first.")
	}
	upid, err := client.DeleteStorageContent(c.Context(), node, archive.Storage, archive.Volid)
	if err != nil {
		return mapProxmoxError(err)
	}
	extra := map[string]any{"storage": archive.Storage, "volume": archive.Volid}
	if archive.Vmid.Valid {
		extra["vmid"] = archive.Vmid.Int32
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         node,
		ResourceType: "storage",
		ResourceID:   archive.Storage,
		ResourceName: archive.Storage,
		Action:       "delete_content",
		UPID:         upid,
		Description:  "Delete " + archive.Volid,
		Extra:        extra,
	})
	return c.JSON(fiber.Map{"upid": upid, "status": "dispatched"})
}

// GetBackupArchiveNotes handles GET /api/v1/clusters/:cluster_id/backup-archives/notes:
// an archive's whole note, read live. The inventory keeps its first line.
func (h *BackupHandler) GetBackupArchiveNotes(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	ref, err := archiveRefOf(p)
	if err != nil {
		return err
	}
	archive, err := h.archiveFor(c, clusterID, ref)
	if err != nil {
		return err
	}
	node, err := h.archiveNode(c, clusterID, archive)
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	vol, err := client.GetStorageVolume(c.Context(), node, archive.Storage, archive.Volid)
	if err != nil {
		return mapArchiveVolumeError(archive.Storage, err)
	}
	return c.JSON(fiber.Map{"notes": vol.Notes})
}

// GetBackupArchiveConfig handles GET /api/v1/clusters/:cluster_id/backup-archives/config:
// the guest configuration the archive holds, read live (Proxmox's
// extractconfig). view:backup is declared; a guest's configuration also takes
// view on its kind, as the guest's own does, so the archive's kind is read
// first. One of no known kind takes view on both.
func (h *BackupHandler) GetBackupArchiveConfig(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	ref, err := archiveRefOf(p)
	if err != nil {
		return err
	}
	archive, err := h.archiveFor(c, clusterID, ref)
	if err != nil {
		return err
	}
	kinds := []bool{false, true}
	if archive.GuestType != "" {
		kinds = []bool{archive.GuestType == "lxc"}
	}
	for _, container := range kinds {
		if err := requireGuestActionPerm(c, "view", guestResource(container), clusterID, "Reading a backup's configuration"); err != nil {
			return err
		}
	}
	node, err := h.archiveNode(c, clusterID, archive)
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	config, err := client.ExtractBackupConfig(c.Context(), node, archive.Volid)
	if err != nil {
		return mapArchiveVolumeError(archive.Storage, err)
	}
	// Proxmox masks cipassword in every config read: a Windows guest keeps it
	// in plain text, any other as a hash that can be cracked offline. A backup
	// carries it as stored, and a container's env too (mayReadContainerEnv).
	masked := []string{"cipassword"}
	canEnv, err := mayReadContainerEnv(c, clusterID)
	if err != nil {
		return err
	}
	if !canEnv {
		masked = append(masked, containerEnvKeys...)
	}
	return c.JSON(fiber.Map{"config": maskArchiveConfig(config, masked)})
}

// GetClusterSnapshotIdentity handles GET /api/v1/clusters/:cluster_id/pbs-snapshots/identity:
// the uid of the guest a PBS snapshot is a backup of, from the meta of the
// configuration it holds, read live through the storage a restore on
// target_node reads it through (Proxmox's extractconfig). Only the uid: the
// configuration is the guest's, and a datastore can be another cluster's too.
// view:backup is declared; then view on the snapshot's kind, and view:backup on
// the PBS server, as the restore asks.
func (h *BackupHandler) GetClusterSnapshotIdentity(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if err := requireGuestActionPerm(c, "view", guestResource(p.String("backup_type") == "ct"), clusterID,
		"Reading a backup's configuration"); err != nil {
		return err
	}
	pbsID, err := parseParamUUID(p.String("pbs_server_id"))
	if err != nil {
		return err
	}
	if err := h.requirePBSServerVisible(c, pbsID); err != nil {
		return err
	}
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	node := p.String("target_node")
	storage, _, err := h.snapshotStorage(c, client, server, p.String("datastore"), p.String("ns"), node,
		"Proxmox did not list its storages in time.")
	if err != nil {
		return err
	}
	volume := snapshotVolume(storage, p.String("backup_type"), p.String("backup_id"), p.Int("backup_time"))
	config, err := client.ExtractBackupConfig(c.Context(), node, volume)
	if err != nil {
		// Logged, not answered: Proxmox's text can name PBS's host, a mount
		// path or an auth-id.
		slog.Warn("pbs snapshot identity: Proxmox could not read the snapshot's configuration",
			"cluster_id", clusterID, "node", node, "volume", volume, "error", err)
		return fiber.NewError(fiber.StatusBadGateway, "Proxmox could not read this snapshot's configuration.")
	}
	var uid *string
	if u := proxmox.BackupGuestUID(config); u != "" {
		uid = &u
	}
	return c.JSON(fiber.Map{"uid": uid})
}

// rawLXCKeyLine is how pve-container's config parser reads a raw LXC key:
// "lxc.<key>: value" or "lxc.<key> = value" (parse_pct_config). Perl's \s
// takes a vertical tab, which Go's does not.
var rawLXCKeyLine = regexp.MustCompile(`^(lxc\.[a-z0-9_.-]+)(?::|[\s\v]*=)`)

// maskArchiveConfig replaces the value of each line whose key is one of keys,
// reading a line's key as Proxmox's config parsers do: a raw LXC key before
// ":" or "=", any other before ":".
func maskArchiveConfig(config string, keys []string) string {
	lines := strings.Split(config, "\n")
	for i, line := range lines {
		key, _, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if m := rawLXCKeyLine.FindStringSubmatch(line); m != nil {
			key, ok = m[1], true
		}
		if ok && slices.Contains(keys, key) {
			lines[i] = key + ": " + maskedConfigValue
		}
	}
	return strings.Join(lines, "\n")
}

// UpdateBackupArchiveNotes handles PUT /api/v1/clusters/:cluster_id/backup-archives/notes.
func (h *BackupHandler) UpdateBackupArchiveNotes(c fiber.Ctx, p *apischema.Params) error {
	notes := p.String("notes")
	return h.setArchiveAttributes(c, p, &notes, nil)
}

// SetBackupArchiveProtected handles PUT /api/v1/clusters/:cluster_id/backup-archives/protected.
func (h *BackupHandler) SetBackupArchiveProtected(c fiber.Ctx, p *apischema.Params) error {
	protected := p.Bool("protected")
	return h.setArchiveAttributes(c, p, nil, &protected)
}

// setArchiveAttributes writes an archive's notes or protection to Proxmox, then
// to the inventory row as the next listing will read it, so every viewer sees
// the change at once. A row write that fails after Proxmox took the change is
// logged and the answer is still 200: the next listing writes it anyway. A
// pass that listed the storage just before the change can write the old value
// back; the pass after it corrects that.
func (h *BackupHandler) setArchiveAttributes(c fiber.Ctx, p *apischema.Params, notes *string, protected *bool) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	ref, err := archiveRefOf(p)
	if err != nil {
		return err
	}
	archive, err := h.archiveFor(c, clusterID, ref)
	if err != nil {
		return err
	}
	node, err := h.archiveNode(c, clusterID, archive)
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	// Proxmox writes a note or a protection mark beside a volume without asking
	// whether the volume is there: read it first, so that a change to an
	// archive gone since the listing is refused, not left on the storage.
	if _, err := client.GetStorageVolume(c.Context(), node, archive.Storage, archive.Volid); err != nil {
		return mapArchiveVolumeError(archive.Storage, err)
	}
	if err := client.UpdateStorageVolume(c.Context(), node, archive.Storage, archive.Volid, notes, protected); err != nil {
		return mapArchiveVolumeError(archive.Storage, err)
	}

	update := db.UpdatePVEBackupArchiveAttributesParams{
		ClusterID: clusterID, Storage: archive.Storage, Node: archive.Node, Volid: archive.Volid,
	}
	action := "backup_archive_notes_updated"
	if notes != nil {
		update.Notes = pgtype.Text{String: backuparchive.FirstLineCapped(*notes), Valid: true}
	}
	if protected != nil {
		update.Protected = pgtype.Bool{Bool: *protected, Valid: true}
		action = map[bool]string{true: "backup_archive_protected", false: "backup_archive_unprotected"}[*protected]
	}
	if _, err := h.queries.UpdatePVEBackupArchiveAttributes(c.Context(), update); err != nil {
		slog.Warn("backup archive: Proxmox took the change, the inventory row did not",
			"cluster_id", clusterID, "volid", archive.Volid, "error", err)
	} else {
		h.eventPub.ClusterEvent(c.Context(), clusterID.String(), events.KindBackupArchiveChange, "cluster", clusterID.String(), action)
	}
	AuditLog(c, h.queries, h.eventPub, pgtype.UUID{Bytes: clusterID, Valid: true}, "backup", archive.Volid, action,
		archiveAuditDetails(archive, node))
	return c.JSON(fiber.Map{"status": "ok"})
}

// refreshWaitDefault is how long Refresh waits for its pass before it answers
// 202: inside the 60 s that nginx, Traefik and AWS load balancers wait by
// default for an answer, which would otherwise turn the 202 into their 504.
const refreshWaitDefault = 45 * time.Second

// pruneRequestOf is the prune a request asks for: one guest's backups of its
// kind, keeping the counts it sends, or by the storage's own retention when
// it sends none. A count of 0 is Proxmox's "none of that kind"; every count 0
// keeps everything.
func pruneRequestOf(p *apischema.Params) proxmox.PruneBackupsRequest {
	var keep []string
	for _, k := range []string{"last", "hourly", "daily", "weekly", "monthly", "yearly"} {
		if v, ok := p.OptInt("keep_" + k); ok {
			keep = append(keep, fmt.Sprintf("keep-%s=%d", k, v))
		}
	}
	return proxmox.PruneBackupsRequest{
		Keep: strings.Join(keep, ","), Type: p.String("type"), VMID: int(p.Int("vmid")),
	}
}

// pruneNode is the node a prune of a storage goes through, refused as an
// archive's actions are: a storage Nexara lists no backups on, or could not
// read at its last listing.
func (h *BackupHandler) pruneNode(c fiber.Ctx, clusterID uuid.UUID, storage, node string) (string, error) {
	listings, err := h.queries.ListPVEBackupListingsByCluster(c.Context(), clusterID)
	if err != nil {
		return "", fiber.NewError(fiber.StatusInternalServerError, "Failed to read the backup listings")
	}
	i := slices.IndexFunc(listings, func(l db.PveBackupListing) bool { return l.Storage == storage && l.Node == node })
	if i < 0 {
		return "", fiber.NewError(fiber.StatusNotFound, "Nexara lists no backups on that storage.")
	}
	if listings[i].State != "listed" {
		return "", fiber.NewError(fiber.StatusConflict, fmt.Sprintf(
			"Nexara could not read %s at its last listing, so it will not act on what it last saw there. Refresh once %s answers.",
			storage, storage))
	}
	return h.listingNode(c, clusterID, storage, node, listings[i].ReadNode)
}

// pruneNoRetentionPhrases is pve-storage's refusal of a prune that sends no
// retention on a storage that has none of its own (Storage.pm prune_backups:
// "no prune-backups options configured for storage '<id>'").
var pruneNoRetentionPhrases = []string{"no prune-backups options configured"}

func mapPruneError(storage string, err error) error {
	return mapProxmoxDieError(fiber.StatusConflict,
		storage+" has no retention of its own: say how many backups to keep.", pruneNoRetentionPhrases, err)
}

// sameRemovals reports whether the marks remove exactly the volids expected.
func sameRemovals(marks []proxmox.PruneMark, expected []string) bool {
	removed := map[string]bool{}
	for _, m := range marks {
		if m.Mark == "remove" {
			removed[m.Volid] = true
		}
	}
	want := map[string]bool{}
	for _, v := range expected {
		want[v] = true
	}
	return maps.Equal(removed, want)
}

// PreviewPruneBackups handles GET /api/v1/clusters/:cluster_id/backup-archives/prune:
// which of one guest's backups on a storage a prune would keep or remove.
func (h *BackupHandler) PreviewPruneBackups(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	storage := p.String("storage")
	node, err := h.pruneNode(c, clusterID, storage, p.String("node"))
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	marks, err := client.PruneStorageBackupsPreview(c.Context(), node, storage, pruneRequestOf(p))
	if err != nil {
		return mapPruneError(storage, err)
	}
	return RespondItems(c, marks)
}

// PruneBackups handles DELETE /api/v1/clusters/:cluster_id/backup-archives/prune:
// the prune as a task. The archives it removes leave the inventory when the
// collector lists the storage again after the task, as it does after a delete.
func (h *BackupHandler) PruneBackups(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	storage := p.String("storage")
	node, err := h.pruneNode(c, clusterID, storage, p.String("node"))
	if err != nil {
		return err
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	req := pruneRequestOf(p)
	// Proxmox runs the prune again in its task, so what it removes is what a
	// run then marks: a backup written since the preview, or the storage's
	// retention changed, would change that. Checked again just before it
	// starts, against what the operator saw.
	marks, err := client.PruneStorageBackupsPreview(c.Context(), node, storage, req)
	if err != nil {
		return mapPruneError(storage, err)
	}
	if !sameRemovals(marks, p.Strings("expect_remove")) {
		return fiber.NewError(fiber.StatusConflict,
			"The prune would now remove other backups than its preview showed. Preview it again.")
	}
	upid, err := client.PruneStorageBackups(c.Context(), node, storage, req)
	if err != nil {
		return mapPruneError(storage, err)
	}
	keep := req.Keep
	if keep == "" {
		keep = "storage"
	}
	TrackTask(c, h.queries, h.eventPub, TrackTaskParams{
		ClusterID:    clusterID,
		Node:         node,
		ResourceType: "storage",
		ResourceID:   storage,
		ResourceName: storage,
		Action:       "prune_backups",
		UPID:         upid,
		Description:  fmt.Sprintf("Prune the backups of %d on %s", req.VMID, storage),
		Extra:        map[string]any{"storage": storage, "vmid": req.VMID, "backup_type": req.Type, "keep": keep},
	})
	return c.JSON(fiber.Map{"upid": upid, "status": "dispatched"})
}

// RefreshBackupArchives handles POST /api/v1/clusters/:cluster_id/backup-archives/refresh:
// the cluster's backup storages listed now, through the inventory the
// collector uses, so a listing made before the request never answers it. It
// waits up to refreshWaitDefault: 200 when the pass is done, 202 while it still runs
// (it ends on its own; a change it finds is announced to every open list, and
// a failure is logged).
func (h *BackupHandler) RefreshBackupArchives(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	if h.archives == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "The backup archive inventory is not running")
	}
	cluster, err := h.queries.GetCluster(c.Context(), clusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return fiber.NewError(fiber.StatusNotFound, "Cluster not found")
	}
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to get cluster")
	}
	if !cluster.IsActive {
		return fiber.NewError(fiber.StatusConflict, "This cluster is inactive, and Nexara lists nothing on it.")
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return err
	}
	type outcome struct {
		changed bool
		err     error
	}
	done := make(chan outcome, 1)
	// The wait outlives the request when it answers 202, so it is not the
	// request's to cut short; the pass itself runs on the process's context.
	waitCtx := context.WithoutCancel(c.Context())
	go func() {
		changed, err := h.archives.SyncCluster(waitCtx, client, clusterID)
		if err != nil {
			slog.Warn("backup archive refresh failed", "cluster_id", clusterID, "error", err)
		}
		done <- outcome{changed, err}
	}()
	wait := h.refreshWait
	if wait <= 0 {
		wait = refreshWaitDefault
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case o := <-done:
		if o.err != nil {
			return fiber.NewError(fiber.StatusBadGateway,
				"Nexara could not list this cluster's backup storages. The list is as the last listing left it.")
		}
		return c.JSON(fiber.Map{"status": "listed", "changed": o.changed})
	case <-timer.C:
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"status": "listing"})
	}
}
