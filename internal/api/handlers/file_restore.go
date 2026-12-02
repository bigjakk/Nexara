package handlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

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
	// checks are the permissions the resolution held, which a download ticket
	// checks again when it is redeemed.
	checks []DownloadCheck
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
	checks := []DownloadCheck{clusterCheck("manage", "backup", clusterID)}
	for _, container := range kinds {
		if err := requireGuestActionPerm(c, "view", guestResource(container), clusterID, "Restoring files from a backup"); err != nil {
			return fileRestoreSource{}, err
		}
		checks = append(checks, clusterCheck("view", guestResource(container), clusterID))
	}
	node, err := h.archiveNode(c, clusterID, archive)
	if err != nil {
		return fileRestoreSource{}, err
	}
	return fileRestoreSource{clusterID: clusterID, node: node, storage: archive.Storage, volume: archive.Volid, checks: checks}, nil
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
	// view:backup on the server is held where the server lives: its cluster, or the install.
	pbsView := DownloadCheck{Action: "view", Resource: "backup"}
	if server.ClusterID.Valid {
		pbsView = clusterCheck("view", "backup", uuid.UUID(server.ClusterID.Bytes))
	}
	return fileRestoreSource{
		clusterID: clusterID, node: node, storage: storage, pbsID: pbsID, snapshot: true,
		checks: []DownloadCheck{
			clusterCheck("manage", "backup", clusterID),
			clusterCheck("view", guestResource(p.String("backup_type") == "ct"), clusterID),
			pbsView,
		},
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

func clusterCheck(action, resource string, clusterID uuid.UUID) DownloadCheck {
	return DownloadCheck{Action: action, Resource: resource, ScopeType: "cluster", ScopeID: clusterID}
}

// fileDownloadKind is the download kind of a file restore.
const fileDownloadKind = "file-restore"

// fileDownload is a file restore ticket's payload: what the redeem asks Proxmox
// for, and what its audit row names.
type fileDownload struct {
	ClusterID uuid.UUID `json:"cluster_id"`
	Node      string    `json:"node"`
	Storage   string    `json:"storage"`
	Volume    string    `json:"volume"`
	Filepath  string    `json:"filepath"`
	Tar       bool      `json:"tar"`
	Snapshot  bool      `json:"snapshot"`
	Name      string    `json:"name"`
}

// UseDownloads gives the handler the ticket service its file downloads are
// minted on, and registers the file restore kind with it.
func (h *BackupHandler) UseDownloads(t *DownloadTickets) {
	h.downloads = t
	t.RegisterKind(fileDownloadKind, h.openFileDownload)
}

// downloadName is the file's name as Proxmox's window gives it: the last
// element of the path, plus .zip or .tar.zst for a directory.
func downloadName(filepath string, directory, tar bool) string {
	name := "download"
	if raw, err := base64.StdEncoding.DecodeString(filepath); err == nil {
		if last := path.Base(strings.TrimRight(strings.ToValidUTF8(string(raw), "_"), "/")); last != "." && last != "/" {
			name = last
		}
	}
	ext := ""
	switch {
	case directory && tar:
		ext = ".tar.zst"
	case directory:
		ext = ".zip"
	}
	// 255 bytes is a file name's limit, and bounds the ticket.
	for len(name)+len(ext) > maxDownloadNameLen {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name + ext
}

const maxDownloadNameLen = 255

func (h *BackupHandler) mintFileDownload(c fiber.Ctx, p *apischema.Params, src fileRestoreSource) error {
	if h.downloads == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "Downloads need Redis.")
	}
	filepath := p.String("filepath")
	tar := p.Bool("tar")
	return h.downloads.Mint(c, fileDownloadKind, src.checks, fileDownload{
		ClusterID: src.clusterID, Node: src.node, Storage: src.storage, Volume: src.volume,
		Filepath: filepath, Tar: tar, Snapshot: src.snapshot,
		Name: downloadName(filepath, p.Bool("directory"), tar),
	})
}

// MintArchiveFileDownload handles POST /api/v1/clusters/:cluster_id/backup-archives/file-restore/download:
// a ticket for one file or directory of a PBS backup Proxmox VE lists
// (DownloadTickets), with the checks of the listing.
func (h *BackupHandler) MintArchiveFileDownload(c fiber.Ctx, p *apischema.Params) error {
	src, err := h.archiveFileSource(c, p)
	if err != nil {
		return err
	}
	return h.mintFileDownload(c, p, src)
}

// MintSnapshotFileDownload handles POST /api/v1/clusters/:cluster_id/pbs-snapshots/file-restore/download.
func (h *BackupHandler) MintSnapshotFileDownload(c fiber.Ctx, p *apischema.Params) error {
	src, err := h.snapshotFileSource(c, p)
	if err != nil {
		return err
	}
	return h.mintFileDownload(c, p, src)
}

// maxAuditPathLen bounds the path an audit row records.
const maxAuditPathLen = 512

// openFileDownload is the file restore kind's opener: it asks Proxmox for the
// stream the ticket names and, once Proxmox answers, audits the download under
// the user the ticket was minted for. The files can hold anything the guest held,
// hence the row naming the path.
func (h *BackupHandler) openFileDownload(c fiber.Ctx, g DownloadGrant) (*DownloadStream, error) {
	var d fileDownload
	if err := json.Unmarshal(g.Payload, &d); err != nil {
		return nil, fiber.NewError(fiber.StatusNotFound, downloadGoneMessage)
	}
	client, err := CreateProxmoxClient(c, h.queries, h.encryptionKey, d.ClusterID)
	if err != nil {
		return nil, err
	}
	stream, err := client.FileRestoreDownload(c.Context(), d.Node, d.Storage, d.Volume, d.Filepath, d.Tar)
	if err != nil {
		return nil, mapFileRestoreError(fileRestoreSource{clusterID: d.ClusterID, node: d.Node, storage: d.Storage,
			volume: d.Volume, snapshot: d.Snapshot}, err)
	}
	shown := d.Filepath
	if raw, err := base64.StdEncoding.DecodeString(d.Filepath); err == nil {
		shown = strings.ToValidUTF8(string(raw), "_")
	}
	details, _ := json.Marshal(map[string]any{
		"storage": d.Storage, "node": d.Node, "volume": d.Volume, "path": auditTruncate(shown, maxAuditPathLen),
		"tar": d.Tar, "resource_name": auditTruncate(d.Volume, maxAuditResourceNameLen),
	})
	AuditLogAs(c, h.queries, h.eventPub, g.UserID, pgtype.UUID{Bytes: d.ClusterID, Valid: true}, "backup", d.Volume,
		"file_restore_download", details)
	return &DownloadStream{Body: stream.Body, Size: stream.Size, Filename: d.Name}, nil
}
