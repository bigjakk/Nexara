package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// HAMotionBlocker is an HA resource that stands in the way of a requested
// motion; Cause is "node-affinity" or "resource-affinity" (pve-ha-manager
// API2/HA/Resources.pm).
type HAMotionBlocker struct {
	SID   string `json:"sid"`
	Cause string `json:"cause"`
}

// HAMotionAnswer is what the HA migrate and relocate routes answer. Neither
// starts a task: each queues a command for the CRM, which acts on its next
// round, so the answer says what was ASKED, not what happened.
type HAMotionAnswer struct {
	SID                string            `json:"sid"`
	RequestedNode      string            `json:"requested-node"`
	ComigratedResource []string          `json:"comigrated-resources,omitempty"`
	BlockingResources  []HAMotionBlocker `json:"blocking-resources,omitempty"`
}

// HAMigrateParams are the options HA migrate forwards to the guest migration.
// SkipConfigCheck is for both kinds, WithConntrackState for a VM only (qemu-server
// and pve-container ha_migrate_props); both need CapNodeHAMigrateOptions, which
// the caller checks, as Proxmox ignores them with a log line below it.
type HAMigrateParams struct {
	Node               string
	SkipConfigCheck    bool
	WithConntrackState bool
}

// MigrateHAResource asks the HA manager to migrate the resource to a node.
// POST /cluster/ha/resources/{sid}/migrate. The sid goes into the path raw, as
// Proxmox refuses an encoded colon there, after validateHAResourceID.
func (c *Client) MigrateHAResource(ctx context.Context, sid string, params HAMigrateParams) (*HAMotionAnswer, error) {
	if err := validateHAResourceID(sid); err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("node", params.Node)
	if params.SkipConfigCheck {
		form.Set("skip-config-check", "1")
	}
	if params.WithConntrackState {
		form.Set("with-conntrack-state", "1")
	}
	var ans HAMotionAnswer
	if err := c.doPost(ctx, "/cluster/ha/resources/"+sid+"/migrate", form, &ans); err != nil {
		return nil, fmt.Errorf("migrate HA resource %s: %w", sid, err)
	}
	return &ans, nil
}

// RelocateHAResource asks the HA manager to relocate the resource: stop it,
// move it and start it on the node. POST /cluster/ha/resources/{sid}/relocate.
func (c *Client) RelocateHAResource(ctx context.Context, sid, node string) (*HAMotionAnswer, error) {
	if err := validateHAResourceID(sid); err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("node", node)
	var ans HAMotionAnswer
	if err := c.doPost(ctx, "/cluster/ha/resources/"+sid+"/relocate", form, &ans); err != nil {
		return nil, fmt.Errorf("relocate HA resource %s: %w", sid, err)
	}
	return &ans, nil
}
