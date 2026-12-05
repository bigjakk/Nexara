package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// CephMgr is one row of GET /nodes/{node}/ceph/mgr (pve-manager
// PVE/API2/Ceph/MGR.pm index). State is active or standby for a daemon the
// manager cluster sees, stopped or unknown for a configured one it does not.
type CephMgr struct {
	Name             string   `json:"name"`
	Addr             string   `json:"addr,omitempty"`
	Host             string   `json:"host,omitempty"`
	State            string   `json:"state,omitempty"`
	CephVersion      string   `json:"ceph_version,omitempty"`
	CephVersionShort string   `json:"ceph_version_short,omitempty"`
	Service          FlexBool `json:"service,omitempty"`
	DirExists        FlexBool `json:"direxists,omitempty"`
}

// CephMDS is one row of GET /nodes/{node}/ceph/mds (MDS.pm index). State is
// Ceph's run state (up:active, up:standby, up:standby-replay) or stopped or
// unknown. Rank is -1 for a standby and absent for a configured daemon Ceph
// does not see; FSName is absent or null for a standby.
type CephMDS struct {
	Name             string   `json:"name"`
	Addr             string   `json:"addr,omitempty"`
	Host             string   `json:"host,omitempty"`
	State            string   `json:"state,omitempty"`
	StandbyReplay    FlexBool `json:"standby_replay,omitempty"`
	Rank             *FlexInt `json:"rank,omitempty"`
	FSName           string   `json:"fs_name,omitempty"`
	CephVersion      string   `json:"ceph_version,omitempty"`
	CephVersionShort string   `json:"ceph_version_short,omitempty"`
	Service          FlexBool `json:"service,omitempty"`
	DirExists        FlexBool `json:"direxists,omitempty"`
}

// GetCephManagers reads GET /nodes/{node}/ceph/mgr. Any member answers for the
// whole cluster (the list is built from ceph.conf and the manager map).
func (c *Client) GetCephManagers(ctx context.Context, node string) ([]CephMgr, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var mgrs []CephMgr
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/mgr", &mgrs); err != nil {
		return nil, fmt.Errorf("get ceph managers on %s: %w", node, err)
	}
	return mgrs, nil
}

// GetCephMDS reads GET /nodes/{node}/ceph/mds.
func (c *Client) GetCephMDS(ctx context.Context, node string) ([]CephMDS, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var mds []CephMDS
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/mds", &mds); err != nil {
		return nil, fmt.Errorf("get ceph metadata servers on %s: %w", node, err)
	}
	return mds, nil
}
