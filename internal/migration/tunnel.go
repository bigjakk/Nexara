package migration

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	db "github.com/bigjakk/nexara/internal/db/generated"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// TunnelReader is what CheckRemoteTunnel reads: the nodes Nexara keeps, and the
// target cluster's api_url, none of it a credential.
type TunnelReader interface {
	ListNodesByCluster(ctx context.Context, clusterID uuid.UUID) ([]db.Node, error)
	GetClusterAPIURL(ctx context.Context, id uuid.UUID) (string, error)
}

// RemoteTunnel is what the versions Nexara keeps say of a remote migration from
// a source node into a target cluster, before anything is sent to either.
type RemoteTunnel struct {
	// Refusal is why Proxmox would refuse the tunnel (proxmox.RemoteTunnelRefuses);
	// "" when it would not, or that cannot be told.
	Refusal string
	// SourceHasNewUID: the source runs a release with allow-new-uid
	// (proxmox.CapNodeGuestIdentity).
	SourceHasNewUID bool
}

// CheckRemoteTunnel compares the source node with the node the migration lands
// on. remote_migrate names no target node: it lands on the node that
// /cluster/status marks local on the target endpoint (qemu-server Qemu.pm,
// pve-container LXC.pm), which is the host of the target cluster's api_url, so
// the node whose stored address that is. When no node has the address, or its
// version is unknown, it is refused only if every target node of known version
// is older.
func CheckRemoteTunnel(ctx context.Context, q TunnelReader, sourceCluster uuid.UUID, sourceNode string,
	targetCluster uuid.UUID) RemoteTunnel {
	srcNodes, err := q.ListNodesByCluster(ctx, sourceCluster)
	if err != nil {
		return RemoteTunnel{}
	}
	src := nodeNamed(srcNodes, sourceNode)
	// An older source speaks the old tunnel, and has no allow-new-uid.
	if !proxmox.NodeVersionAtLeast(src.PveVersion, proxmox.CapNodeGuestIdentity) {
		return RemoteTunnel{}
	}
	tunnel := RemoteTunnel{SourceHasNewUID: true}
	tgtNodes, err := q.ListNodesByCluster(ctx, targetCluster)
	if err != nil {
		return tunnel
	}
	apiURL, err := q.GetClusterAPIURL(ctx, targetCluster)
	if err != nil {
		apiURL = ""
	}
	tgt, endpoint := landingNode(tgtNodes, proxmox.APIURLHost(apiURL))
	if !proxmox.RemoteTunnelRefuses(src.PveVersion, tgt.PveVersion) {
		return tunnel
	}
	which, where := "the newest node of the target cluster", "on the node it lands on"
	if endpoint {
		which, where = "the target cluster's node at its API address, where the migration lands", "there"
	}
	tunnel.Refusal = fmt.Sprintf("%s, %s, runs Proxmox VE %s, and a remote migration from %s, on %s, needs %s "+
		"or later %s: Proxmox refuses it as a remote tunnel endpoint too old. Upgrade the target cluster first.",
		tgt.Name, which, proxmox.NodeVersion(tgt.PveVersion), src.Name, proxmox.NodeVersion(src.PveVersion),
		proxmox.CapNodeGuestIdentity, where)
	return tunnel
}

// nodeNamed is the node of that name; the zero Node, whose version is unknown,
// when there is none.
func nodeNamed(nodes []db.Node, name string) db.Node {
	for _, n := range nodes {
		if n.Name == name {
			return n
		}
	}
	return db.Node{}
}

// landingNode is the node at host when its version is known (endpoint true),
// else the node with the highest known version, which is older than a release
// only when every known node is; the zero Node when no version is known.
func landingNode(nodes []db.Node, host string) (node db.Node, endpoint bool) {
	var newest db.Node
	for _, n := range nodes {
		v := proxmox.NodeVersion(n.PveVersion)
		if _, _, _, ok := proxmox.ParseVersion(v); !ok {
			continue
		}
		if host != "" && strings.EqualFold(n.Address, host) {
			return n, true
		}
		if newest.Name == "" || proxmox.VersionAtLeast(v, proxmox.NodeVersion(newest.PveVersion)) {
			newest = n
		}
	}
	return newest, false
}
