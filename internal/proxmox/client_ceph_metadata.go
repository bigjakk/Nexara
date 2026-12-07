package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// CephDaemonMetadata is one monitor, manager or metadata server of
// GET /cluster/ceph/metadata (pve-manager PVE/API2/Cluster/Ceph.pm): Ceph's own
// metadata with Proxmox's service state merged over it. Only the properties the
// schema lists are read.
type CephDaemonMetadata struct {
	Hostname         string   `json:"hostname,omitempty"`
	Addr             string   `json:"addr,omitempty"`
	Addrs            string   `json:"addrs,omitempty"`
	CephVersion      string   `json:"ceph_version,omitempty"`
	CephVersionShort string   `json:"ceph_version_short,omitempty"`
	Service          FlexBool `json:"service,omitempty"`
}

// CephOSDMetadata is one OSD of the metadata's osd list.
type CephOSDMetadata struct {
	ID               FlexInt `json:"id"`
	Hostname         string  `json:"hostname,omitempty"`
	CephVersion      string  `json:"ceph_version,omitempty"`
	CephVersionShort string  `json:"ceph_version_short,omitempty"`
	ObjectStore      string  `json:"osd_objectstore,omitempty"`
}

// CephNodeVersion is the Ceph version installed on one node. Parts are the
// major, minor and patch numbers: integers on a real cluster, strings in the
// schema, so both are taken as they come.
type CephNodeVersion struct {
	Version struct {
		Str   string `json:"str,omitempty"`
		Parts []any  `json:"parts,omitempty"`
	} `json:"version"`
	BuildCommit string `json:"buildcommit,omitempty"`
}

// CephMetadata is GET /cluster/ceph/metadata. The daemon maps are keyed by
// "<name>@<host>"; Node by node name. A version-only read (scope=versions) has
// Node alone.
type CephMetadata struct {
	Mon  map[string]CephDaemonMetadata `json:"mon,omitempty"`
	Mgr  map[string]CephDaemonMetadata `json:"mgr,omitempty"`
	MDS  map[string]CephDaemonMetadata `json:"mds,omitempty"`
	OSD  []CephOSDMetadata             `json:"osd,omitempty"`
	Node map[string]CephNodeVersion    `json:"node,omitempty"`
}

// GetCephMetadata reads GET /cluster/ceph/metadata (Sys.Audit or Datastore.Audit
// on /). scope is "all" or "versions"; empty leaves it to Proxmox (all). Only
// the full read needs Ceph on the answering node; the version-only one does not.
func (c *Client) GetCephMetadata(ctx context.Context, scope string) (*CephMetadata, error) {
	path := "/cluster/ceph/metadata"
	switch scope {
	case "":
	case "all", "versions":
		path += "?" + url.Values{"scope": {scope}}.Encode()
	default:
		return nil, fmt.Errorf("%w: unknown ceph metadata scope %q", ErrInvalidInput, scope)
	}
	var md CephMetadata
	if err := c.do(ctx, path, &md); err != nil {
		return nil, fmt.Errorf("get ceph metadata: %w", err)
	}
	return &md, nil
}
