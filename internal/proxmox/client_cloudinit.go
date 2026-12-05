package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// cloudInitMask is what qemu-server shows for cipassword in a cloud-init read
// (Qemu.pm cloudinit_pending); the client repeats it so a password never
// leaves here whatever a node sends.
const cloudInitMask = "**********"

// GetVMCloudInit returns a VM's cloud-init options as the generated image has
// them (Value) next to what the configuration holds now (Pending), and Delete
// for an option removed since the image was made. It is GET …/cloudinit, not
// the guest pending read: that one is about the running guest, this one about
// the config drive. cipassword is masked in both parts.
func (c *Client) GetVMCloudInit(ctx context.Context, node string, vmid int) ([]GuestPendingEntry, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validateVMID(vmid); err != nil {
		return nil, err
	}
	path := "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid) + "/cloudinit"
	var rows []GuestPendingEntry
	if err := c.do(ctx, path, &rows); err != nil {
		return nil, fmt.Errorf("get VM %d cloud-init on %s: %w", vmid, node, err)
	}
	out := make([]GuestPendingEntry, 0, len(rows))
	for _, row := range rows {
		if row.Key == "cipassword" {
			mask := FlexString(cloudInitMask)
			if row.Value != nil {
				row.Value = &mask
			}
			if row.Pending != nil {
				row.Pending = &mask
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// RegenerateVMCloudInit rebuilds the VM's cloud-init drive from its
// configuration (PUT …/cloudinit). Proxmox answers null: it runs inline.
func (c *Client) RegenerateVMCloudInit(ctx context.Context, node string, vmid int) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	if err := validateVMID(vmid); err != nil {
		return err
	}
	path := "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid) + "/cloudinit"
	if err := c.doPut(ctx, path, url.Values{}, nil); err != nil {
		return fmt.Errorf("regenerate VM %d cloud-init on %s: %w", vmid, node, err)
	}
	return nil
}
