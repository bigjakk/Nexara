package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// fileRestoreStarting is the answer while Proxmox boots the restore VM a VM
// backup's files are read through; pve-storage answers 503 for it and the
// browser asks again, as Proxmox's own window does.
const fileRestoreStarting = "Proxmox is starting the file restore. Trying again."

// fileRestoreSource is the backup a file restore reads, resolved to what
// Proxmox is asked: the node, the PBS storage and the volume. pbsID is the PBS
// server of a snapshot, the zero UUID for an archive.
type fileRestoreSource struct {
	clusterID uuid.UUID
	node      string
	storage   string
	volume    string
	pbsID     uuid.UUID
	snapshot  bool
}

// archiveFileSource resolves the archive the request names, as
// GetBackupArchiveConfig does: view on the archive's kind (both when it is of
// no known kind), then the node it is read through.
func (h *BackupHandler) archiveFileSource(c fiber.Ctx, p *apischema.Params) (fileRestoreSource, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return fileRestoreSource{}, err
	}
	ref, err := archiveRefOf(p)
	if err != nil {
		return fileRestoreSource{}, err
	}
	archive, err := h.archiveFor(c, clusterID, ref)
	if err != nil {
		return fileRestoreSource{}, err
	}
	kinds := []bool{false, true}
	if archive.GuestType != "" {
		kinds = []bool{archive.GuestType == "lxc"}
	}
	for _, container := range kinds {
		if err := requireGuestActionPerm(c, "view", guestResource(container), clusterID, "Restoring files from a backup"); err != nil {
			return fileRestoreSource{}, err
		}
	}
	node, err := h.archiveNode(c, clusterID, archive)
	if err != nil {
		return fileRestoreSource{}, err
	}
	return fileRestoreSource{clusterID: clusterID, node: node, storage: archive.Storage, volume: archive.Volid}, nil
}

// snapshotFileSource resolves the PBS snapshot the request names, as
// GetClusterSnapshotIdentity does: view on its kind, the PBS server visible,
// and the storage target_node reads it through.
func (h *BackupHandler) snapshotFileSource(c fiber.Ctx, p *apischema.Params) (fileRestoreSource, error) {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return fileRestoreSource{}, err
	}
	if err := requireGuestActionPerm(c, "view", guestResource(p.String("backup_type") == "ct"), clusterID,
		"Restoring files from a backup"); err != nil {
		return fileRestoreSource{}, err
	}
	pbsID, err := parseParamUUID(p.String("pbs_server_id"))
	if err != nil {
		return fileRestoreSource{}, err
	}
	if err := h.requirePBSServerVisible(c, pbsID); err != nil {
		return fileRestoreSource{}, err
	}
	server, err := h.queries.GetPBSServer(c.Context(), pbsID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fileRestoreSource{}, fiber.NewError(fiber.StatusNotFound, "PBS server not found")
		}
		return fileRestoreSource{}, fiber.NewError(fiber.StatusInternalServerError, "Failed to get PBS server")
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, clusterID)
	if err != nil {
		return fileRestoreSource{}, err
	}
	node := p.String("target_node")
	storage, _, err := h.snapshotStorage(c, client, server, p.String("datastore"), p.String("ns"), node,
		"Proxmox did not list its storages in time.")
	if err != nil {
		return fileRestoreSource{}, err
	}
	return fileRestoreSource{
		clusterID: clusterID, node: node, storage: storage, pbsID: pbsID, snapshot: true,
		volume: snapshotVolume(storage, p.String("backup_type"), p.String("backup_id"), p.Int("backup_time")),
	}, nil
}

// mapFileRestoreError answers a failed file restore read. Proxmox's 503 is the
// restore VM starting. A snapshot's other failures are logged and answered
// without Proxmox's text, which can name PBS's host or auth-id; an archive's go
// through mapArchiveVolumeError.
func mapFileRestoreError(src fileRestoreSource, err error) error {
	var apiErr *proxmox.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusServiceUnavailable {
		return fiber.NewError(fiber.StatusServiceUnavailable, fileRestoreStarting)
	}
	if src.snapshot {
		slog.Warn("file restore: Proxmox could not read the snapshot",
			"cluster_id", src.clusterID, "node", src.node, "volume", src.volume, "error", err)
		return fiber.NewError(fiber.StatusBadGateway, "Proxmox could not list this snapshot's files.")
	}
	return mapArchiveVolumeError(src.storage, err)
}

// listFiles lists one directory of the source's backup, answered as {items, total}.
func (h *BackupHandler) listFiles(c fiber.Ctx, p *apischema.Params, src fileRestoreSource) error {
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, src.clusterID)
	if err != nil {
		return err
	}
	entries, err := client.FileRestoreList(c.Context(), src.node, src.storage, src.volume, p.String("filepath"))
	if err != nil {
		return mapFileRestoreError(src, err)
	}
	return RespondItems(c, entries)
}

// ListArchiveFiles handles GET /api/v1/clusters/:cluster_id/backup-archives/file-restore:
// the files of a PBS backup Proxmox VE lists, read live (pve-storage's
// file-restore list). manage:backup is declared; the archive's kind takes view.
func (h *BackupHandler) ListArchiveFiles(c fiber.Ctx, p *apischema.Params) error {
	src, err := h.archiveFileSource(c, p)
	if err != nil {
		return err
	}
	return h.listFiles(c, p, src)
}

// ListSnapshotFiles handles GET /api/v1/clusters/:cluster_id/pbs-snapshots/file-restore:
// the files of a PBS snapshot, read through target_node's PBS storage.
// manage:backup is declared; the snapshot's kind takes view, and its PBS server
// must be visible to the caller.
func (h *BackupHandler) ListSnapshotFiles(c fiber.Ctx, p *apischema.Params) error {
	src, err := h.snapshotFileSource(c, p)
	if err != nil {
		return err
	}
	return h.listFiles(c, p, src)
}
