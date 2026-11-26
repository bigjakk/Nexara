package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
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

// CephPoolSetParams is the body of PUT /nodes/{node}/ceph/pool/{name} (Pool.pm
// setpool), every key optional: a nil pointer or an empty string is not sent.
// Proxmox sets size first, as Ceph resets min_size on a size change, skips a
// key the pool already has (Ceph/Tools.pm set_pool), and ignores size and
// crush_rule on an erasure-coded pool.
type CephPoolSetParams struct {
	Size            *int
	MinSize         *int
	PGNum           *int
	PGNumMin        *int
	PGAutoScale     string
	CrushRule       string
	Application     string
	TargetSize      string
	TargetSizeRatio *float64
}

func (p CephPoolSetParams) form() url.Values {
	form := url.Values{}
	for key, v := range map[string]*int{
		"size": p.Size, "min_size": p.MinSize, "pg_num": p.PGNum, "pg_num_min": p.PGNumMin,
	} {
		if v != nil {
			form.Set(key, strconv.Itoa(*v))
		}
	}
	for key, v := range map[string]string{
		"pg_autoscale_mode": p.PGAutoScale, "crush_rule": p.CrushRule,
		"application": p.Application, "target_size": p.TargetSize,
	} {
		if v != "" {
			form.Set(key, v)
		}
	}
	if p.TargetSizeRatio != nil {
		form.Set("target_size_ratio", strconv.FormatFloat(*p.TargetSizeRatio, 'f', -1, 64))
	}
	return form
}

// SetCephPool changes a pool's settings and returns the UPID of the cephsetpool
// worker Proxmox runs them in.
func (c *Client) SetCephPool(ctx context.Context, node, pool string, params CephPoolSetParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validatePathSegment("ceph pool name", pool); err != nil {
		return "", err
	}
	var upid string
	path := "/nodes/" + url.PathEscape(node) + "/ceph/pool/" + url.PathEscape(pool)
	if err := c.doPut(ctx, path, params.form(), &upid); err != nil {
		return "", fmt.Errorf("set ceph pool %s on %s: %w", pool, node, err)
	}
	return upid, nil
}
