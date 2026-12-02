package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetSubscription reads the server's subscription (proxmox-backup
// src/api2/node/subscription.rs get_subscription). PBS answers anybody, but
// only a caller with Sys.Audit on / gets the key, server id and signature along
// with the status; Nexara returns none of the three to anyone.
func (c *PBSClient) GetSubscription(ctx context.Context) (*NodeSubscription, error) {
	var sub NodeSubscription
	if err := c.do(ctx, "/nodes/localhost/subscription", &sub); err != nil {
		return nil, fmt.Errorf("get PBS subscription: %w", err)
	}
	return &sub, nil
}

// SetSubscriptionKey stores a subscription key and has PBS check it with the
// shop (PUT). It needs Sys.Modify on /system. The key is a secret: it travels
// only in this body, and the client scrubs it from any error text ("key" is in
// extraSecretFormKeys).
func (c *PBSClient) SetSubscriptionKey(ctx context.Context, key string) error {
	form := url.Values{}
	form.Set("key", key)
	if err := c.doPut(ctx, "/nodes/localhost/subscription", form, nil); err != nil {
		return fmt.Errorf("set PBS subscription key: %w", err)
	}
	return nil
}

// CheckSubscription has PBS check its subscription again (POST). With force it
// does so even for one that was checked lately, as PBS's own Check button
// does. It needs Sys.Modify on /system.
func (c *PBSClient) CheckSubscription(ctx context.Context, force bool) error {
	var form url.Values
	if force {
		form = url.Values{}
		form.Set("force", "1")
	}
	if err := c.doPost(ctx, "/nodes/localhost/subscription", form, nil); err != nil {
		return fmt.Errorf("check PBS subscription: %w", err)
	}
	return nil
}

// DeleteSubscription removes the server's subscription key (DELETE). It needs
// Sys.Modify on /system.
func (c *PBSClient) DeleteSubscription(ctx context.Context) error {
	if err := c.doDelete(ctx, "/nodes/localhost/subscription", nil); err != nil {
		return fmt.Errorf("delete PBS subscription: %w", err)
	}
	return nil
}
