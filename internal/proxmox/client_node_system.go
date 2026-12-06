package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetZFSPoolDetail reads GET /nodes/{node}/disks/zfs/{name}: the pool's state,
// scan, errors and vdev tree, the data behind the ZFS Detail window.
func (c *Client) GetZFSPoolDetail(ctx context.Context, node, pool string) (*ZFSPoolDetail, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	if err := validatePathSegment("zfs pool name", pool); err != nil {
		return nil, err
	}
	var detail ZFSPoolDetail
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/disks/zfs/"+url.PathEscape(pool), &detail); err != nil {
		return nil, fmt.Errorf("get node %s zfs pool %s: %w", node, pool, err)
	}
	return &detail, nil
}

// GetNodeHosts reads GET /nodes/{node}/hosts: the whole /etc/hosts and its digest.
func (c *Client) GetNodeHosts(ctx context.Context, node string) (*NodeHosts, error) {
	if err := validateNodeName(node); err != nil {
		return nil, err
	}
	var hosts NodeHosts
	if err := c.do(ctx, "/nodes/"+url.PathEscape(node)+"/hosts", &hosts); err != nil {
		return nil, fmt.Errorf("get node %s hosts: %w", node, err)
	}
	return &hosts, nil
}

// SetNodeHosts writes POST /nodes/{node}/hosts: the whole file, which Proxmox
// refuses when digest no longer matches the file (the GUI always sends it). The
// text goes under `data`, which a refusal's error text never repeats
// (requestSecrets).
func (c *Client) SetNodeHosts(ctx context.Context, node, data, digest string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("data", data)
	form.Set("digest", digest)
	if err := c.doPost(ctx, "/nodes/"+url.PathEscape(node)+"/hosts", form, nil); err != nil {
		return fmt.Errorf("set node %s hosts: %w", node, err)
	}
	return nil
}

// SetNodeSubscriptionKey stores a subscription key on the node and has it
// checked online (PUT /nodes/{node}/subscription, API2/Subscription.pm). The key
// is a secret: it travels only in this body, and requestSecrets scrubs it from
// any error text ("key" is a secret parameter).
func (c *Client) SetNodeSubscriptionKey(ctx context.Context, node, key string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("key", key)
	if err := c.doPut(ctx, "/nodes/"+url.PathEscape(node)+"/subscription", form, nil); err != nil {
		return fmt.Errorf("set node %s subscription key: %w", node, err)
	}
	return nil
}

// CheckNodeSubscription has the node check its subscription again, even one
// checked lately (POST force=1, as the GUI's Check). A node without a key
// answers at once.
func (c *Client) CheckNodeSubscription(ctx context.Context, node string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("force", "1")
	if err := c.doPost(ctx, "/nodes/"+url.PathEscape(node)+"/subscription", form, nil); err != nil {
		return fmt.Errorf("check node %s subscription: %w", node, err)
	}
	return nil
}

// DeleteNodeSubscription removes the node's subscription key (DELETE).
func (c *Client) DeleteNodeSubscription(ctx context.Context, node string) error {
	if err := validateNodeName(node); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/nodes/"+url.PathEscape(node)+"/subscription", nil); err != nil {
		return fmt.Errorf("delete node %s subscription: %w", node, err)
	}
	return nil
}
