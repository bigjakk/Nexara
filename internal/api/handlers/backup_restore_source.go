package handlers

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v3"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// How restoreStorage tied the storage it chose to the PBS server.
const (
	matchedByFingerprint   = pbstie.MatchedByFingerprint
	matchedByAddress       = pbstie.MatchedByAddress
	matchedByOnlyCandidate = pbstie.MatchedByOnlyCandidate
)

// restoreStorage names the Proxmox storage a restore reads its archive through, and says how it is
// tied to the PBS server the snapshot lives on (pbstie.ChooseStorage decides). It used to be the
// first pbs storage of the cluster, whatever server and datastore were asked for, which with
// datastores synced between servers restored from a PBS nobody chose. A restore must not choose
// between two readings of the request, so what pbstie leaves open is refused with what to change.
func restoreStorage(cfgs []proxmox.StorageConfig, server db.PbsServer, others []db.PbsServer, datastore, ns, node string) (storage, matchedBy string, err error) {
	ch := pbstie.ChooseStorage(cfgs, server, others, datastore, ns, node)
	place := " (its root namespace)"
	if ns != "" {
		place = " (namespace " + quoted(ns) + ")"
	}
	what := "datastore " + quoted(datastore) + place + " of PBS server " + quoted(server.Name)
	switch ch.Verdict {
	case pbstie.NoPBSStorage:
		return "", "", fiber.NewError(fiber.StatusBadRequest, "No PBS storage configured on this PVE cluster. Add the PBS server as storage first: on the cluster's Storage tab, Add storage, Proxmox Backup Server, then pick the server or enter its details.")
	case pbstie.Ambiguous:
		return "", "", fiber.NewError(fiber.StatusConflict, "More than one Proxmox storage on this cluster reads "+what+": "+
			strings.Join(ch.Matches, ", ")+". A restore cannot tell which to read through; remove the duplicate, or restrict one of them to other nodes.")
	case pbstie.Untied:
		return "", "", fiber.NewError(fiber.StatusBadRequest, "No enabled Proxmox storage on node "+node+" reads "+what+
			" and can be tied to that server. The PBS storages on this cluster are "+strings.Join(ch.PBS, ", ")+
			". Add one on the cluster's Storage tab (Add storage, Proxmox Backup Server, then pick the server or enter its details); picking it uses the address, port and fingerprint Nexara knows it by.")
	case pbstie.Chosen:
	}
	return ch.Storage, ch.MatchedBy, nil
}

func quoted(s string) string { return `"` + s + `"` }

// snapshotStorage is restoreStorage over the storage list Proxmox answers
// within the read timeout; late is the 502's message when it does not.
func (h *BackupHandler) snapshotStorage(c fiber.Ctx, client *proxmox.Client, server db.PbsServer, datastore, ns, node, late string) (storage, matchedBy string, err error) {
	ctx, cancel := h.readContext(c)
	cfgs, err := client.ListStorageConfigs(ctx)
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	cancel()
	if err != nil {
		if timedOut {
			return "", "", fiber.NewError(fiber.StatusBadGateway, late)
		}
		return "", "", mapProxmoxError(err)
	}
	servers, err := h.queries.ListPBSServers(c.Context())
	if err != nil {
		return "", "", fiber.NewError(fiber.StatusInternalServerError, "Failed to list PBS servers")
	}
	return restoreStorage(cfgs, server, servers, datastore, ns, node)
}

// snapshotVolume is a PBS snapshot as Proxmox addresses it through a storage.
func snapshotVolume(storage, backupType, backupID string, backupTime int64) string {
	return pbstie.SnapshotVolume(storage, backupType, backupID, backupTime)
}
