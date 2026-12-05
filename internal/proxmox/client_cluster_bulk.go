package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

// ClusterBulkActions are the four calls of the datacenter's bulk-action API
// (/cluster/bulk-action/guest/…), in the spelling of their path.
var ClusterBulkActions = []string{"start", "shutdown", "suspend", "migrate"}

// ClusterBulkParams is what a cluster bulk call takes. It is a node's
// (NodeBulkParams) plus the two keys only the cluster's suspend and migrate
// have; a pointer or a zero value is "not sent".
type ClusterBulkParams struct {
	NodeBulkParams
	// Online (migrate) migrates a running VM live and a container in restart mode.
	Online *bool
	// ToDisk and StateStorage (suspend) hibernate the VMs; the storage needs ToDisk.
	ToDisk       *bool
	StateStorage string
}

// ClusterBulkAction starts, shuts down, suspends or migrates the cluster's
// guests in one Proxmox worker (API2/Cluster/BulkAction/Guest.pm), and returns
// its UPID. The worker ends in error when a guest failed; its log says which.
// vms is sent once per guest (the array's own form); none means every guest.
//
// NodeVersion is the OLDEST node's: max-workers is sent from pve-manager 9.1.2,
// and below it (or when the version is not known) the alias maxworkers, which
// every release that has the API takes.
func (c *Client) ClusterBulkAction(ctx context.Context, action string, p ClusterBulkParams) (string, error) {
	if !slices.Contains(ClusterBulkActions, action) {
		return "", fmt.Errorf("%w: %q is not a cluster bulk action", ErrInvalidInput, action)
	}
	if action == "migrate" {
		if err := validateNodeName(p.Target); err != nil {
			return "", err
		}
	}
	form := url.Values{}
	for _, id := range p.VMs {
		form.Add("vms", strconv.Itoa(id))
	}
	if p.MaxWorkers > 0 {
		key := "maxworkers"
		if NodeVersionAtLeast(p.NodeVersion, CapNodeBulkMaxWorkers) {
			key = "max-workers"
		}
		form.Set(key, strconv.Itoa(p.MaxWorkers))
	}
	setBool := func(key string, v *bool) {
		if v != nil {
			form.Set(key, boolToPVE(*v))
		}
	}
	switch action {
	case "start":
		if p.Timeout != nil {
			form.Set("timeout", strconv.Itoa(*p.Timeout))
		}
	case "shutdown":
		setBool("force-stop", p.ForceStop)
		if p.Timeout != nil {
			form.Set("timeout", strconv.Itoa(*p.Timeout))
		}
	case "suspend":
		setBool("to-disk", p.ToDisk)
		if p.StateStorage != "" {
			form.Set("statestorage", p.StateStorage)
		}
	case "migrate":
		form.Set("target", p.Target)
		setBool("online", p.Online)
		setBool("with-local-disks", p.WithLocalDisks)
	}
	var upid string
	if err := c.doPost(ctx, "/cluster/bulk-action/guest/"+action, form, &upid); err != nil {
		return "", fmt.Errorf("bulk %s: %w", action, err)
	}
	return upid, nil
}
