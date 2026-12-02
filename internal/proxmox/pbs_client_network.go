package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// The server's network interfaces (proxmox-backup src/api2/node/network.rs).
// A write is staged in /etc/network/interfaces.new and takes effect only when
// ReloadNetwork applies it (ifupdown2) or the server reboots; RevertNetwork
// drops what is staged.

// ListInterfaces reads the interfaces (the loopback left out by PBS), the diff
// of what is staged, which PBS answers beside the data and leaves out when
// nothing is staged, and the digest of the file.
func (c *PBSClient) ListInterfaces(ctx context.Context) (list []PBSInterface, changes, digest string, err error) {
	env, err := c.doEnvelope(ctx, "/nodes/localhost/network", &list)
	if err != nil {
		return nil, "", "", fmt.Errorf("list PBS network interfaces: %w", err)
	}
	for i := range list {
		if list[i].Name == "" {
			list[i].Name = list[i].Iface
		}
		if digest == "" {
			digest = list[i].Digest
		}
	}
	return list, env.Changes, digest, nil
}

// GetInterface reads one interface as it stands in the staged configuration.
func (c *PBSClient) GetInterface(ctx context.Context, iface string) (*PBSInterface, error) {
	if err := validatePathSegment("interface", iface); err != nil {
		return nil, err
	}
	var out PBSInterface
	if err := c.do(ctx, "/nodes/localhost/network/"+url.PathEscape(iface), &out); err != nil {
		return nil, fmt.Errorf("get PBS network interface %s: %w", iface, err)
	}
	if out.Name == "" {
		out.Name = iface
	}
	return &out, nil
}

// CreateInterface stages a new interface: form holds iface, type and its options.
func (c *PBSClient) CreateInterface(ctx context.Context, form url.Values) error {
	if form.Get("iface") == "" {
		return fmt.Errorf("interface name is required")
	}
	if err := c.doPost(ctx, "/nodes/localhost/network", form, nil); err != nil {
		return fmt.Errorf("create PBS network interface %s: %w", form.Get("iface"), err)
	}
	return nil
}

// UpdateInterface stages a change: form holds the options to set, those to
// clear as delete, and the digest of the read it was made from.
func (c *PBSClient) UpdateInterface(ctx context.Context, iface string, form url.Values) error {
	if err := validatePathSegment("interface", iface); err != nil {
		return err
	}
	if err := c.doPut(ctx, "/nodes/localhost/network/"+url.PathEscape(iface), form, nil); err != nil {
		return fmt.Errorf("update PBS network interface %s: %w", iface, err)
	}
	return nil
}

// DeleteInterface stages an interface's removal, refused by PBS when digest is
// set and the file has changed since the read it came from.
func (c *PBSClient) DeleteInterface(ctx context.Context, iface, digest string) error {
	if err := validatePathSegment("interface", iface); err != nil {
		return err
	}
	path := "/nodes/localhost/network/" + url.PathEscape(iface)
	if digest != "" {
		path += "?" + url.Values{"digest": {digest}}.Encode()
	}
	if err := c.doDelete(ctx, path, nil); err != nil {
		return fmt.Errorf("delete PBS network interface %s: %w", iface, err)
	}
	return nil
}

// ReloadNetwork applies the staged configuration and answers the task that
// does it (it needs ifupdown2). It can cut the connection Nexara reaches the
// server on, so the task may never be seen to finish.
func (c *PBSClient) ReloadNetwork(ctx context.Context) (string, error) {
	var upid string
	if err := c.doPut(ctx, "/nodes/localhost/network", nil, &upid); err != nil {
		return "", fmt.Errorf("apply PBS network configuration: %w", err)
	}
	return upid, nil
}

// RevertNetwork drops the staged configuration.
func (c *PBSClient) RevertNetwork(ctx context.Context) error {
	if err := c.doDelete(ctx, "/nodes/localhost/network", nil); err != nil {
		return fmt.Errorf("revert PBS network configuration: %w", err)
	}
	return nil
}
