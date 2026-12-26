// Package pbstie decides whether a Proxmox VE storage of type pbs reads a PBS
// server registered in Nexara, from the storage's own settings: the server
// it names, its port, its certificate fingerprint, its datastore and namespace.
//
// A restore uses it to pick the storage it reads an archive through
// (handlers.restoreStorage, pbstie.ChooseStorage), the guest Backups tab to keep a snapshot to the
// clusters that read its datastore, and the collector to leave out of its
// archive inventory a storage whose snapshots it already reads from the PBS
// server itself.
package pbstie

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// DefaultPort is the port Proxmox connects to when a pbs storage names none,
// and the port a PBS listens on unless it is told otherwise.
const DefaultPort = 8007

// Storage is what the tie rules read of a storage: its type, the PBS server
// it names (host, port and certificate fingerprint), its datastore and
// namespace. Nothing else, and no credential, so a reading can be kept
// without keeping the storage's password or encryption key.
type Storage struct {
	Type, Namespace, Datastore string
	Server, Fingerprint        string
	Port                       int
}

// StorageOf reads a storage's configuration as the tie rules need it.
func StorageOf(cfg proxmox.StorageConfig) Storage {
	return Storage{
		Type: cfg.Type, Namespace: cfg.Namespace, Datastore: cfg.Datastore,
		Server: cfg.Server, Fingerprint: cfg.FingerprintPBS, Port: int(cfg.Port),
	}
}

// StoragesOf is StorageOf over a cluster's storages.
func StoragesOf(cfgs []proxmox.StorageConfig) []Storage {
	out := make([]Storage, 0, len(cfgs))
	for _, cfg := range cfgs {
		out = append(out, StorageOf(cfg))
	}
	return out
}

// ClusterReadsDatastore reports whether any of a cluster's pbs storages reads a
// PBS server's datastore in namespace ns ("" the root): a pbs storage reads
// exactly its own namespace, none below it (pve-storage PBSPlugin). It takes
// the ties a restore takes: a storage tied to the server, or one that nothing
// contradicts and no other Nexara PBS server claims, which is how a PBS
// reached by an address in Nexara and a name in Proxmox still counts — except
// for a server attached to another cluster, whose datastore a storage on an
// unregistered PBS may merely share the name of. A disabled storage or one
// limited to some nodes counts too: the backups it wrote are this cluster's all
// the same.
func ClusterReadsDatastore(cfgs []Storage, clusterID uuid.UUID, server db.PbsServer, others []db.PbsServer, datastore, ns string) bool {
	elsewhere := server.ClusterID.Valid && uuid.UUID(server.ClusterID.Bytes) != clusterID
	for _, cfg := range cfgs {
		if cfg.Type != "pbs" || cfg.Namespace != ns || cfg.Datastore != datastore {
			continue
		}
		switch tieAmong(cfg, server, others) {
		case TieFingerprint, TieAddress:
			return true
		case TieNone:
			if !elsewhere && !ClaimedByAnother(cfg, server, others) {
				return true
			}
		case TieContradicted:
		}
	}
	return false
}

// ClaimedByAnother reports whether any Nexara PBS server other than server is
// tied to the storage.
func ClaimedByAnother(cfg Storage, server db.PbsServer, others []db.PbsServer) bool {
	all := append([]db.PbsServer{server}, others...)
	return slices.ContainsFunc(others, func(o db.PbsServer) bool {
		if o.ID == server.ID {
			return false
		}
		t := tieAmong(cfg, o, all)
		return t == TieFingerprint || t == TieAddress
	})
}

// TiedServer is the server the storage's settings tie it to, by fingerprint or
// by address, and false when none is. Only a positive tie counts: a storage
// that nothing ties stays unclaimed, because leaving one out on a guess would
// hide its backups.
func TiedServer(cfg Storage, servers []db.PbsServer) (db.PbsServer, bool) {
	for _, s := range servers {
		if t := tieAmong(cfg, s, servers); t == TieFingerprint || t == TieAddress {
			return s, true
		}
	}
	return db.PbsServer{}, false
}

// NodeList splits a storage's "nodes" the way Proxmox reads one (split_list:
// commas, semicolons and white space all separate).
func NodeList(nodes string) []string {
	return strings.FieldsFunc(nodes, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) })
}

// Tie is what a pbs storage's own settings say about whether it is a Nexara PBS
// server.
type Tie int

const (
	// TieNone: nothing says it is, nothing says it is not. The same server can
	// be reached by an address in Nexara and a name in Proxmox.
	TieNone Tie = iota
	TieFingerprint
	TieAddress
	// TieContradicted: it is not the server. Both sides carry a certificate
	// fingerprint and they differ, or it is the same host on another port.
	TieContradicted
)

// StorageTie compares a pbs storage with a Nexara PBS server. Two fingerprints
// decide on their own: equal is the same server, different is not, whatever the
// addresses say. Otherwise the host (case-insensitive) and the port must both
// agree, the storage's port being 8007 when it names none. A URL that names a
// port must match it exactly. A URL that names none is dialed by Nexara on its
// scheme's port (443 for https), while a storage made from it carries no port
// and Proxmox connects to 8007 (pbsConnectionSettings), so either port ties it.
// Proxmox keeps an IPv6 server bare in its config and adds the brackets itself,
// while a URL has them.
//
// A server with no pin is compared by the certificate the collector last saw it serve. That may
// have been renewed since the storage was made, so there a different fingerprint rules the storage
// out only when the address does not name the server either.
func StorageTie(cfg Storage, server db.PbsServer) Tie {
	fs, pinned := normalizeFingerprint(cfg.Fingerprint), normalizeFingerprint(server.TlsFingerprint)
	fp := cmp.Or(pinned, normalizeFingerprint(server.ServedFingerprint))
	if fs == "" || fp == "" {
		return addressTie(cfg, server)
	}
	switch {
	case fs == fp:
		return TieFingerprint
	case pinned == "" && addressTie(cfg, server) == TieAddress:
		return TieAddress
	}
	return TieContradicted
}

// tieAmong is StorageTie for one of the servers Nexara knows. Several can serve the same
// certificate, a wildcard's, and the collector records it for each by itself. So a match on what an
// unpinned server last served gives way to another server the address names, and decides nothing
// when another matches as well. A pin stands: an operator set it.
func tieAmong(cfg Storage, server db.PbsServer, servers []db.PbsServer) Tie {
	t := StorageTie(cfg, server)
	if t != TieFingerprint || server.TlsFingerprint != "" || addressTie(cfg, server) == TieAddress {
		return t
	}
	for _, o := range servers {
		if o.ID == server.ID {
			continue
		}
		if addressTie(cfg, o) == TieAddress {
			return TieContradicted
		}
		if StorageTie(cfg, o) == TieFingerprint {
			t = TieNone
		}
	}
	return t
}

func addressTie(cfg Storage, server db.PbsServer) Tie {
	host, port, named, ok := dialAddress(server.ApiUrl)
	if !ok || !strings.EqualFold(cfg.Server, host) {
		return TieNone
	}
	storagePort := cfg.Port
	if storagePort == 0 {
		storagePort = DefaultPort
	}
	if storagePort == port || (!named && storagePort == DefaultPort) {
		return TieAddress
	}
	return TieContradicted
}

// dialAddress is the host and port Nexara's own PBS client connects to for a
// registered API URL, and whether the URL names that port: the client dials the
// URL as it stands, so one naming no port goes to its scheme's default, 443 for
// https (80 for http). Not ok for a URL with no host, another scheme, or a bad
// port.
func dialAddress(apiURL string) (host string, port int, named, ok bool) {
	u, err := url.Parse(apiURL)
	if err != nil || u.Hostname() == "" {
		return "", 0, false, false
	}
	if p := u.Port(); p != "" {
		port, err = strconv.Atoi(p)
		return u.Hostname(), port, true, err == nil && port > 0 && port <= 65535
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Hostname(), 443, false, true
	case "http":
		return u.Hostname(), 80, false, true
	}
	return "", 0, false, false
}

func normalizeFingerprint(fp string) string {
	return strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(fp))
}
