package handlers

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/api/apischema"
	"github.com/bigjakk/nexara/internal/proxmox"
)

// CephMetadataScopes are the values of the metadata read's scope, Proxmox's.
var CephMetadataScopes = []string{"all", "versions"}

type cephMetaDaemonResponse struct {
	ID               string `json:"id"` // "<name>@<host>", Proxmox's key
	Name             string `json:"name"`
	Host             string `json:"host"`
	Addr             string `json:"addr,omitempty"`
	CephVersion      string `json:"ceph_version,omitempty"`
	CephVersionShort string `json:"ceph_version_short,omitempty"`
	Service          bool   `json:"service"`
}

type cephMetaOSDResponse struct {
	ID               int    `json:"id"`
	Host             string `json:"host,omitempty"`
	CephVersion      string `json:"ceph_version,omitempty"`
	CephVersionShort string `json:"ceph_version_short,omitempty"`
	ObjectStore      string `json:"objectstore,omitempty"`
}

type cephMetaNodeResponse struct {
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	Parts       []string `json:"parts"`
	BuildCommit string   `json:"buildcommit,omitempty"`
}

type cephMetadataResponse struct {
	Mon   []cephMetaDaemonResponse `json:"mon"`
	Mgr   []cephMetaDaemonResponse `json:"mgr"`
	MDS   []cephMetaDaemonResponse `json:"mds"`
	OSD   []cephMetaOSDResponse    `json:"osd"`
	Nodes []cephMetaNodeResponse   `json:"nodes"`
}

// GetMetadata handles GET /api/v1/clusters/:cluster_id/ceph/metadata. It asks
// the cluster route, which the node behind the API address answers; scope
// "versions" works on a node without Ceph, the full read does not.
func (h *CephHandler) GetMetadata(c fiber.Ctx, p *apischema.Params) error {
	clusterID, err := parseParamUUID(p.String("cluster_id"))
	if err != nil {
		return err
	}
	scope, _ := p.OptString("scope")
	px, err := h.createProxmoxClient(c, clusterID)
	if err != nil {
		return err
	}
	md, err := px.GetCephMetadata(c.Context(), scope)
	if err != nil {
		return cephClusterError(err)
	}
	known := map[string]bool{}
	for name := range md.Node {
		known[name] = true
	}
	if nodes, err := h.queries.ListNodesByCluster(c.Context(), clusterID); err == nil {
		for _, n := range nodes {
			known[n.Name] = true
		}
	}
	return c.JSON(cephMetadataOf(md, known))
}

// cephMetadataHostNode is Proxmox's metadata_host_node: Ceph may report an FQDN
// where the node is named by its first label, so a host that is not a node but
// whose first label is one is that node.
func cephMetadataHostNode(host string, nodes map[string]bool) string {
	if host == "" || nodes[host] {
		return host
	}
	if short, _, ok := strings.Cut(host, "."); ok && nodes[short] {
		return short
	}
	return host
}

func cephMetadataOf(md *proxmox.CephMetadata, nodes map[string]bool) cephMetadataResponse {
	out := cephMetadataResponse{
		Mon:   cephMetaDaemons(md.Mon),
		Mgr:   cephMetaDaemons(md.Mgr),
		MDS:   cephMetaDaemons(md.MDS),
		OSD:   make([]cephMetaOSDResponse, 0, len(md.OSD)),
		Nodes: make([]cephMetaNodeResponse, 0, len(md.Node)),
	}
	for _, o := range md.OSD {
		out.OSD = append(out.OSD, cephMetaOSDResponse{ID: int(o.ID), Host: cephMetadataHostNode(o.Hostname, nodes),
			CephVersion: o.CephVersion, CephVersionShort: o.CephVersionShort, ObjectStore: o.ObjectStore})
	}
	slices.SortFunc(out.OSD, func(a, b cephMetaOSDResponse) int { return a.ID - b.ID })
	for name, n := range md.Node {
		parts := make([]string, len(n.Version.Parts))
		for i, part := range n.Version.Parts {
			parts[i] = fmt.Sprint(part)
		}
		out.Nodes = append(out.Nodes, cephMetaNodeResponse{Name: name, Version: n.Version.Str,
			Parts: parts, BuildCommit: n.BuildCommit})
	}
	slices.SortFunc(out.Nodes, func(a, b cephMetaNodeResponse) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// cephMetaDaemons lists one type's daemons, from Proxmox's "<name>@<host>" map.
// The host is the key's, which Proxmox has already matched to a node name.
func cephMetaDaemons(m map[string]proxmox.CephDaemonMetadata) []cephMetaDaemonResponse {
	out := make([]cephMetaDaemonResponse, 0, len(m))
	for id, d := range m {
		name, host, _ := strings.Cut(id, "@")
		if host == "" {
			host = d.Hostname
		}
		addr := d.Addr
		if addr == "" {
			addr = d.Addrs
		}
		out = append(out, cephMetaDaemonResponse{ID: id, Name: name, Host: host, Addr: addr,
			CephVersion: d.CephVersion, CephVersionShort: d.CephVersionShort, Service: bool(d.Service)})
	}
	slices.SortFunc(out, func(a, b cephMetaDaemonResponse) int { return strings.Compare(a.ID, b.ID) })
	return out
}

type cephMgrMapResponse struct {
	ActiveName string   `json:"active_name"`
	Standbys   []string `json:"standbys"`
}

type cephFSRankResponse struct {
	Name   string `json:"name"`
	Rank   int    `json:"rank"`
	Status string `json:"status"`
}

type cephFSMapResponse struct {
	ByRank []cephFSRankResponse `json:"by_rank"`
}

// cephQuorumNames is the monitors in quorum, never null.
func cephQuorumNames(s *proxmox.CephStatus) []string {
	if s.QuorumNames == nil {
		return []string{}
	}
	return s.QuorumNames
}

func cephMgrMapOf(m *proxmox.CephMgrMap) *cephMgrMapResponse {
	if m == nil {
		return nil
	}
	out := &cephMgrMapResponse{ActiveName: m.ActiveName, Standbys: make([]string, 0, len(m.Standbys))}
	for _, s := range m.Standbys {
		out.Standbys = append(out.Standbys, s.Name)
	}
	return out
}

func cephFSMapOf(m *proxmox.CephFSMap) *cephFSMapResponse {
	if m == nil {
		return nil
	}
	out := &cephFSMapResponse{ByRank: make([]cephFSRankResponse, 0, len(m.ByRank))}
	for _, r := range m.ByRank {
		out.ByRank = append(out.ByRank, cephFSRankResponse{Name: r.Name, Rank: int(r.Rank), Status: r.Status})
	}
	return out
}
