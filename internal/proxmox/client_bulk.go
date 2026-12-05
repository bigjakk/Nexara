package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// NodeBulkActions are the four calls of Nodes.pm that act on a node's guests
// in one task, in the spelling of their path.
var NodeBulkActions = []string{"startall", "stopall", "suspendall", "migrateall"}

// NodeBulkAction starts, shuts down, suspends or migrates away the guests of a
// node in one Proxmox task (Nodes.pm: startall, stopall, suspendall,
// migrateall), and returns its UPID. The task ends OK although a guest fails;
// its log says which.
//
// The workers key is max-workers from pve-manager 9.1.2. Before it only
// migrateall had one, spelled maxworkers, and the other three have none, so a
// count for them on an older node is refused rather than sent.
func (c *Client) NodeBulkAction(ctx context.Context, node, action string, p NodeBulkParams) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if !slices.Contains(NodeBulkActions, action) {
		return "", fmt.Errorf("%w: %q is not a node bulk action", ErrInvalidInput, action)
	}
	form := url.Values{}
	if len(p.VMs) > 0 {
		ids := make([]string, len(p.VMs))
		for i, id := range p.VMs {
			ids[i] = strconv.Itoa(id)
		}
		form.Set("vms", strings.Join(ids, ","))
	}
	if p.MaxWorkers > 0 {
		switch {
		case NodeVersionAtLeast(p.NodeVersion, CapNodeBulkMaxWorkers):
			form.Set("max-workers", strconv.Itoa(p.MaxWorkers))
		case action == "migrateall":
			form.Set("maxworkers", strconv.Itoa(p.MaxWorkers))
		default:
			return "", fmt.Errorf("%w: max_workers needs Proxmox VE %s or newer on node %s",
				ErrInvalidInput, CapNodeBulkMaxWorkers, node)
		}
	}
	setBool := func(key string, v *bool) {
		if v != nil {
			form.Set(key, boolToPVE(*v))
		}
	}
	switch action {
	case "startall":
		setBool("force", p.Force)
	case "stopall":
		setBool("force-stop", p.ForceStop)
		if p.Timeout != nil {
			form.Set("timeout", strconv.Itoa(*p.Timeout))
		}
	case "migrateall":
		form.Set("target", p.Target)
		setBool("with-local-disks", p.WithLocalDisks)
	}
	var upid string
	if err := c.doPost(ctx, "/nodes/"+url.PathEscape(node)+"/"+action, form, &upid); err != nil {
		return "", fmt.Errorf("%s on node %s: %w", action, node, err)
	}
	return upid, nil
}
