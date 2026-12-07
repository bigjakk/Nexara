package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// CephBulkRestartTypes are the daemon types the cluster form restarts
// (PVE/API2/Cluster/Ceph.pm restart_bulk); the node form takes osd alone.
var CephBulkRestartTypes = []string{"mon", "mgr", "mds", "osd"}

// CephBulkRestart is the body of a bulk restart. Every flag is sent only when
// it is set: Proxmox's defaults are 0, and a parameter a node does not know
// (the route is pve-manager 9.2.5) is a 400 that fails the request.
type CephBulkRestart struct {
	ServiceType  string
	Timeout      int  // seconds, 30-1800; 0 leaves Proxmox's 600
	DryRun       bool // log the plan, restart nothing
	Force        bool // proceed past a HEALTH_WARN; a HEALTH_ERR still refuses
	OnlyOutdated bool // osd only
	// Node form only.
	SetNoout *bool // nil leaves Proxmox's default (1)
	Resume   bool
}

func (p CephBulkRestart) form() url.Values {
	form := url.Values{"service-type": {p.ServiceType}}
	if p.Timeout != 0 {
		form.Set("timeout", strconv.Itoa(p.Timeout))
	}
	for key, on := range map[string]bool{"dry-run": p.DryRun, "force": p.Force, "only-outdated": p.OnlyOutdated} {
		if on {
			form.Set(key, "1")
		}
	}
	return form
}

func (p CephBulkRestart) validate(osdOnly bool) error {
	switch {
	case !containsString(CephBulkRestartTypes, p.ServiceType) || (osdOnly && p.ServiceType != "osd"):
		return fmt.Errorf("%w: unsupported ceph service type %q", ErrInvalidInput, p.ServiceType)
	case p.Timeout != 0 && (p.Timeout < 30 || p.Timeout > 1800):
		return fmt.Errorf("%w: timeout must be 30 to 1800 seconds", ErrInvalidInput)
	case p.OnlyOutdated && p.ServiceType != "osd":
		return fmt.Errorf("%w: only-outdated is supported with osd only", ErrInvalidInput)
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// CephRestartBulkCluster starts the cluster-wide rolling restart of one daemon
// type through POST /cluster/ceph/restart-bulk (pve-manager 9.2.5; Sys.Modify on
// /). Proxmox hands the caller's credentials to the sub-requests it makes to the
// other members. The task is srvrestart "cluster-<type>".
func (c *Client) CephRestartBulkCluster(ctx context.Context, p CephBulkRestart) (string, error) {
	if err := p.validate(false); err != nil {
		return "", err
	}
	var upid string
	if err := c.doPost(ctx, "/cluster/ceph/restart-bulk", p.form(), &upid); err != nil {
		return "", fmt.Errorf("ceph bulk restart of %s: %w", p.ServiceType, err)
	}
	return upid, nil
}

// CephRestartBulkNode starts the rolling restart of one node's OSDs through
// POST /nodes/{node}/ceph/restart-bulk (pve-manager 9.2.5; Sys.Modify on /).
// The task is srvrestart "<node>-osd".
func (c *Client) CephRestartBulkNode(ctx context.Context, node string, p CephBulkRestart) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := p.validate(true); err != nil {
		return "", err
	}
	form := p.form()
	if p.SetNoout != nil {
		form.Set("set-noout", map[bool]string{true: "1", false: "0"}[*p.SetNoout])
	}
	if p.Resume {
		form.Set("resume", "1")
	}
	var upid string
	if err := c.doPost(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/restart-bulk", form, &upid); err != nil {
		return "", fmt.Errorf("ceph bulk restart of the OSDs on %s: %w", node, err)
	}
	return upid, nil
}
