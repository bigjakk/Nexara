package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// CephPoolStatus is GET /nodes/{node}/ceph/pool/{name}/status: one pool's
// settings as `ceph osd pool get <pool> all` reports them (pve-manager
// PVE/API2/Ceph/Pool.pm getpool), which is what Proxmox's pool Edit window
// loads. Unlike the pool list, crush_rule here is the rule's NAME. Ceph reports
// pg_num_min and the two targets only once they are set; Proxmox then sends
// null, which the pointers and OptFloat keep apart from a 0.
type CephPoolStatus struct {
	ID              FlexInt    `json:"id"`
	Name            string     `json:"name"`
	Size            FlexInt    `json:"size"`
	MinSize         FlexInt    `json:"min_size"`
	PGNum           FlexInt    `json:"pg_num"`
	PGNumMin        *FlexInt   `json:"pg_num_min"`
	PGPNum          FlexInt    `json:"pgp_num"`
	CrushRule       FlexString `json:"crush_rule"`
	PGAutoScale     string     `json:"pg_autoscale_mode"`
	TargetSize      *FlexInt   `json:"target_size"`
	TargetSizeRatio OptFloat   `json:"target_size_ratio"`
}

// GetCephPoolStatus reads one pool's settings; see CephPoolStatus.
func (c *Client) GetCephPoolStatus(ctx context.Context, node, pool string) (*CephPoolStatus, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validatePathSegment("ceph pool name", pool); err != nil {
		return nil, err
	}
	var status CephPoolStatus
	path := "/nodes/" + url.PathEscape(node) + "/ceph/pool/" + url.PathEscape(pool) + "/status"
	if err := c.do(ctx, path, &status); err != nil {
		return nil, fmt.Errorf("get ceph pool %s status on %s: %w", pool, node, err)
	}
	return &status, nil
}
