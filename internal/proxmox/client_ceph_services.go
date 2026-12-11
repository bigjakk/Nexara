package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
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

// cephServiceKinds are the daemon types POST and DELETE /nodes/{node}/ceph/{kind}/{id}
// create and destroy (MON.pm, MGR.pm, MDS.pm); the path segment is the type.
var cephServiceKinds = map[string]bool{"mon": true, "mgr": true, "mds": true}

// cephServiceIDPattern is PVE::Ceph::Services SERVICE_REGEX, capped as the
// create parameters cap it (200).
var cephServiceIDPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$`)

func cephServiceLifecyclePath(node, kind, id string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if !cephServiceKinds[kind] {
		return "", fmt.Errorf("%w: ceph service type %q", ErrInvalidInput, kind)
	}
	if len(id) > 200 || !cephServiceIDPattern.MatchString(id) {
		return "", fmt.Errorf("%w: ceph %s id %q", ErrInvalidInput, kind, id)
	}
	return "/nodes/" + url.PathEscape(node) + "/ceph/" + kind + "/" + url.PathEscape(id), nil
}

// CreateCephService creates a monitor, manager or metadata server on node via
// POST /nodes/{node}/ceph/{mon|mgr|mds}/{id} and returns the task's UPID. The
// daemon is created on node itself (the call is proxied there), so node must be
// the host the daemon is wanted on. monAddress is a monitor's `mon-address`
// and is sent only when set.
func (c *Client) CreateCephService(ctx context.Context, node, kind, id, monAddress string) (string, error) {
	path, err := cephServiceLifecyclePath(node, kind, id)
	if err != nil {
		return "", err
	}
	var form url.Values
	if monAddress != "" {
		if kind != "mon" {
			return "", fmt.Errorf("%w: mon-address is a monitor's parameter", ErrInvalidInput)
		}
		form = url.Values{"mon-address": {monAddress}}
	}
	var upid string
	if err := c.doPost(ctx, path, form, &upid); err != nil {
		return "", fmt.Errorf("create ceph %s %s on %s: %w", kind, id, node, err)
	}
	return upid, nil
}

// DestroyCephService destroys the monitor, manager or metadata server id on
// node via DELETE /nodes/{node}/ceph/{mon|mgr|mds}/{id}; node must be its host.
func (c *Client) DestroyCephService(ctx context.Context, node, kind, id string) (string, error) {
	path, err := cephServiceLifecyclePath(node, kind, id)
	if err != nil {
		return "", err
	}
	var upid string
	if err := c.doDelete(ctx, path, &upid); err != nil {
		return "", fmt.Errorf("destroy ceph %s %s on %s: %w", kind, id, node, err)
	}
	return upid, nil
}
