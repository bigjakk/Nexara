package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// GuestPendingEntry is one row of a guest's GET …/pending, as pve-guest-common's
// config_with_pending_array builds it: a key of the configuration with its
// current value, the value queued until the guest next starts, and Delete 1
// (2 when forced) for a key queued for removal. Each part is there only when
// it applies: a key added while the guest runs has no current value, and one
// whose removal is queued may have no value either. Proxmox's GUI treats an
// empty pending value as none.
type GuestPendingEntry struct {
	Key     string      `json:"key"`
	Value   *FlexString `json:"value,omitempty"`
	Pending *FlexString `json:"pending,omitempty"`
	Delete  FlexInt     `json:"delete,omitempty"`
}

// GetGuestPending returns a guest's configuration with its pending changes, kind
// being "qemu" or "lxc". The digest row config_with_pending_array copies from
// the configuration is left out: it is not a configuration key, and the config
// read carries it. For "lxc" the rows carry the container's env, now and
// pending, unmasked: a route serving them (row 10.20) must mask env as
// GetContainerConfig does without manage:container.
func (c *Client) GetGuestPending(ctx context.Context, node, kind string, vmid int) ([]GuestPendingEntry, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validateVMID(vmid); err != nil {
		return nil, err
	}
	if kind != "qemu" && kind != "lxc" {
		return nil, fmt.Errorf("%w: guest kind %q", ErrInvalidInput, kind)
	}
	path := "/nodes/" + url.PathEscape(node) + "/" + kind + "/" + strconv.Itoa(vmid) + "/pending"
	var rows []GuestPendingEntry
	if err := c.do(ctx, path, &rows); err != nil {
		return nil, fmt.Errorf("get %s %d pending changes on %s: %w", kind, vmid, node, err)
	}
	out := make([]GuestPendingEntry, 0, len(rows))
	for _, row := range rows {
		if row.Key != "digest" {
			out = append(out, row)
		}
	}
	return out, nil
}
