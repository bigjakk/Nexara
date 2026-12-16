package proxmox

import "context"

// GetVMCurrentConfig is a VM's configuration as it is now (current=1): without it Proxmox merges
// the changes still pending on a running guest into the answer.
func (c *Client) GetVMCurrentConfig(ctx context.Context, node string, vmid int) (VMConfig, error) {
	return c.currentGuestConfig(ctx, "qemu", node, vmid)
}

// GetCTCurrentConfig is GetVMCurrentConfig for a container.
func (c *Client) GetCTCurrentConfig(ctx context.Context, node string, vmid int) (VMConfig, error) {
	return c.currentGuestConfig(ctx, "lxc", node, vmid)
}
