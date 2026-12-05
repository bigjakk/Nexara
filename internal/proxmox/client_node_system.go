package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetZFSPoolDetail reads GET /nodes/{node}/disks/zfs/{name}: the pool's state,
// scan, errors and vdev tree, the data behind the ZFS Detail window.
func (c *Client) GetZFSPoolDetail(ctx context.Context, node, pool string) (*ZFSPoolDetail, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validatePathSegment("zfs pool name", pool); err != nil {
		return nil, err
	}
	var detail ZFSPoolDetail
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/disks/zfs/"+url.PathEscape(pool), &detail); err != nil {
		return nil, fmt.Errorf("get node %s zfs pool %s: %w", node, pool, err)
	}
	return &detail, nil
}
