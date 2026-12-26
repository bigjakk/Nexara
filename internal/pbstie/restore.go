package pbstie

import (
	"slices"
	"sort"
	"time"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// How ChooseStorage tied the storage it chose to the PBS server.
const (
	MatchedByFingerprint   = "fingerprint"
	MatchedByAddress       = "address"
	MatchedByOnlyCandidate = "only_candidate"
)

// Verdict is what ChooseStorage decided.
type Verdict int

const (
	// Chosen: one storage reads the snapshot.
	Chosen Verdict = iota
	// NoPBSStorage: the cluster has no pbs storage at all.
	NoPBSStorage
	// Ambiguous: several storages are tied to the server and read the datastore and namespace.
	Ambiguous
	// Untied: no storage could be tied to the server, or the only open one is another server's.
	Untied
)

// Choice is ChooseStorage's answer. PBS lists every pbs storage of the cluster and Matches the
// ones tied to the server, for a caller that words a refusal.
type Choice struct {
	Verdict   Verdict
	Storage   string
	MatchedBy string
	PBS       []string
	Matches   []string
}

// RestoreCandidate is whether a pbs storage could hold a snapshot at all: it is enabled, reads
// exactly the datastore and namespace, and is available on node.
func RestoreCandidate(cfg proxmox.StorageConfig, datastore, ns, node string) bool {
	if cfg.Disable != 0 || cfg.Namespace != ns || cfg.Datastore != datastore {
		return false
	}
	return cfg.Nodes == "" || slices.Contains(NodeList(cfg.Nodes), node)
}

// ChooseStorage names the Proxmox storage a restore reads a snapshot of server's datastore and
// namespace through, and how it is tied to the server. A restore addresses the snapshot as
// "<storage>:backup/<type>/<id>/<time>", so the storage decides which PBS and namespace it is read
// from (pve-storage PBSPlugin). StorageTie decides which candidates are the server's: one match is
// used, several are Ambiguous. With none, a single candidate that nothing contradicts is used
// when no other Nexara PBS server claims it, which is how a PBS that Nexara reaches by an address
// and Proxmox by a name keeps working; the caller records that. Anything else is Untied.
func ChooseStorage(cfgs []proxmox.StorageConfig, server db.PbsServer, others []db.PbsServer, datastore, ns, node string) Choice {
	var c Choice
	matchedWith := map[string]string{}
	var open []proxmox.StorageConfig
	for _, cfg := range cfgs {
		if cfg.Type != "pbs" {
			continue
		}
		c.PBS = append(c.PBS, cfg.Storage)
		if !RestoreCandidate(cfg, datastore, ns, node) {
			continue
		}
		switch tieAmong(StorageOf(cfg), server, others) {
		case TieFingerprint:
			c.Matches = append(c.Matches, cfg.Storage)
			matchedWith[cfg.Storage] = MatchedByFingerprint
		case TieAddress:
			c.Matches = append(c.Matches, cfg.Storage)
			matchedWith[cfg.Storage] = MatchedByAddress
		case TieNone:
			open = append(open, cfg)
		case TieContradicted:
		}
	}
	sort.Strings(c.PBS)
	sort.Strings(c.Matches)
	switch {
	case len(c.PBS) == 0:
		c.Verdict = NoPBSStorage
	case len(c.Matches) > 1:
		c.Verdict = Ambiguous
	case len(c.Matches) == 1:
		c.Storage, c.MatchedBy = c.Matches[0], matchedWith[c.Matches[0]]
	case len(open) == 1 && !ClaimedByAnother(StorageOf(open[0]), server, others):
		c.Storage, c.MatchedBy = open[0].Storage, MatchedByOnlyCandidate
	default:
		c.Verdict = Untied
	}
	return c
}

// SnapshotVolume is a PBS snapshot as Proxmox addresses it through storage:
// <storage>:backup/<type>/<id>/<ISO-timestamp>.
func SnapshotVolume(storage, backupType, backupID string, backupTime int64) string {
	return storage + ":backup/" + backupType + "/" + backupID + "/" + time.Unix(backupTime, 0).UTC().Format(time.RFC3339Nano)
}
