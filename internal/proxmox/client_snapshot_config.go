package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// snapshotConfigPath is …/{qemu|lxc}/{vmid}/snapshot/{snapname}/config on a node.
// The name is addressed, not minted, so it takes the path-segment rule like Delete
// and Rollback (see "Addressing an existing snapshot"), not the create-time one: a
// leftover "vzdump" snapshot must stay editable. "current" is no snapshot.
func snapshotConfigPath(node string, kind SnapshotGuestKind, vmid int, snapname string) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	if err := validateVMID(vmid); err != nil {
		return "", err
	}
	if err := validatePathSegment("snapshot name", snapname); err != nil {
		return "", err
	}
	if snapname == "current" {
		return "", fmt.Errorf("%w: snap_name %q is no snapshot", ErrInvalidInput, snapname)
	}
	return "/nodes/" + url.PathEscape(node) + "/" + string(kind) + "/" + strconv.Itoa(vmid) +
		"/snapshot/" + url.PathEscape(snapname) + "/config", nil
}

// GetGuestSnapshotConfig reads one snapshot's section of a guest's configuration
// (the configuration as it was when the snapshot was taken, with its description,
// snaptime and parent), as Proxmox's Snapshots → Edit window does. qemu-server masks
// a cloud-init password only from 9.2.11 and pve-container returns env, so a route
// serving it must mask cipassword and env itself.
func (c *Client) GetGuestSnapshotConfig(ctx context.Context, node string, kind SnapshotGuestKind, vmid int, snapname string) (VMConfig, error) {
	path, err := snapshotConfigPath(node, kind, vmid, snapname)
	if err != nil {
		return nil, err
	}
	var config VMConfig
	if err := c.do(ctx, path, &config); err != nil {
		return nil, fmt.Errorf("get snapshot %s config of %s %d on %s: %w", snapname, kind, vmid, node, err)
	}
	return config, nil
}

// SetGuestSnapshotDescription sets a snapshot's description, the only thing
// Proxmox lets its snapshot config route change (an empty one clears it).
func (c *Client) SetGuestSnapshotDescription(ctx context.Context, node string, kind SnapshotGuestKind, vmid int, snapname, description string) error {
	path, err := snapshotConfigPath(node, kind, vmid, snapname)
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("description", description)
	if err := c.doPut(ctx, path, form, nil); err != nil {
		return fmt.Errorf("set snapshot %s description of %s %d on %s: %w", snapname, kind, vmid, node, err)
	}
	return nil
}
