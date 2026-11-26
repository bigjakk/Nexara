package handlers

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/pbstie"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// How restoreStorage tied the storage it chose to the PBS server.
const (
	matchedByFingerprint   = "fingerprint"
	matchedByAddress       = "address"
	matchedByOnlyCandidate = "only_candidate"
)

// restoreStorage names the Proxmox storage a restore reads its archive through,
// and says how it is tied to the PBS server the snapshot lives on.
//
// A restore addresses the snapshot as "<storage>:backup/<type>/<id>/<time>", so
// the storage decides which PBS it is read from. It used to be the first pbs
// storage of the cluster, whatever server and datastore were asked for, which
// with datastores synced between servers restored from a PBS nobody chose.
//
// A candidate is an enabled pbs storage that is available on the node and names
// the datastore and the snapshot's namespace: a pbs storage reads exactly its
// own namespace, and the volume does not name one (pve-storage PBSPlugin), so
// the storage decides which namespace's snapshot is restored. pbstie.StorageTie
// decides which candidates are the server's: one match
// is used, several are refused. With none, a single candidate that nothing
// contradicts is used when no other Nexara PBS server claims it, which is how a
// PBS that Nexara reaches by an address and Proxmox by a name keeps working; the
// caller records and logs that. Anything else is refused with what to change: a
// restore must not choose between two readings of the request.
func restoreStorage(cfgs []proxmox.StorageConfig, server db.PbsServer, others []db.PbsServer, datastore, ns, node string) (storage, matchedBy string, err error) {
	var pbs, matches []string
	matchedWith := map[string]string{}
	var open []proxmox.StorageConfig
	for _, cfg := range cfgs {
		if cfg.Type != "pbs" {
			continue
		}
		pbs = append(pbs, cfg.Storage)
		if !restoreCandidate(cfg, datastore, ns, node) {
			continue
		}
		switch pbstie.StorageTie(pbstie.StorageOf(cfg), server) {
		case pbstie.TieFingerprint:
			matches = append(matches, cfg.Storage)
			matchedWith[cfg.Storage] = matchedByFingerprint
		case pbstie.TieAddress:
			matches = append(matches, cfg.Storage)
			matchedWith[cfg.Storage] = matchedByAddress
		case pbstie.TieNone:
			open = append(open, cfg)
		case pbstie.TieContradicted:
		}
	}
	sort.Strings(pbs)
	sort.Strings(matches)

	place := " (its root namespace)"
	if ns != "" {
		place = " (namespace " + quoted(ns) + ")"
	}
	what := "datastore " + quoted(datastore) + place + " of PBS server " + quoted(server.Name)
	switch {
	case len(pbs) == 0:
		return "", "", fiber.NewError(fiber.StatusBadRequest, "No PBS storage configured on this PVE cluster. Add the PBS server as storage first: on the cluster's Storage tab, Add storage, Proxmox Backup Server, then pick the server or enter its details.")
	case len(matches) > 1:
		return "", "", fiber.NewError(fiber.StatusConflict, "More than one Proxmox storage on this cluster reads "+what+": "+
			strings.Join(matches, ", ")+". A restore cannot tell which to read through; remove the duplicate, or restrict one of them to other nodes.")
	case len(matches) == 1:
		return matches[0], matchedWith[matches[0]], nil
	case len(open) == 1 && !pbstie.ClaimedByAnother(pbstie.StorageOf(open[0]), server, others):
		return open[0].Storage, matchedByOnlyCandidate, nil
	}
	return "", "", fiber.NewError(fiber.StatusBadRequest, "No enabled Proxmox storage on node "+node+" reads "+what+
		" and can be tied to that server. The PBS storages on this cluster are "+strings.Join(pbs, ", ")+
		". Add one on the cluster's Storage tab (Add storage, Proxmox Backup Server, then pick the server or enter its details); picking it uses the address, port and fingerprint Nexara knows it by.")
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

// snapshotVolume is a PBS snapshot as Proxmox addresses it through storage:
// <storage>:backup/<type>/<id>/<ISO-timestamp>.
func snapshotVolume(storage, backupType, backupID string, backupTime int64) string {
	return storage + ":backup/" + backupType + "/" + backupID + "/" + time.Unix(backupTime, 0).UTC().Format(time.RFC3339Nano)
}

// restoreCandidate is whether a pbs storage could hold the snapshot at all.
func restoreCandidate(cfg proxmox.StorageConfig, datastore, ns, node string) bool {
	if cfg.Disable != 0 || cfg.Namespace != ns || cfg.Datastore != datastore {
		return false
	}
	return cfg.Nodes == "" || slices.Contains(pbstie.NodeList(cfg.Nodes), node)
}
