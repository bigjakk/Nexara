package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// sdnSetLockToken writes the token of a held SDN lock; with no token held,
// nothing is sent.
func sdnSetLockToken(form url.Values, token string) {
	if token != "" {
		form.Set("lock-token", token)
	}
}

// sdnLockForm is the lock-token and release-lock of an apply or a rollback, nil
// when neither is set (Proxmox then keeps its defaults).
func sdnLockForm(token string, releaseLock *bool) url.Values {
	if token == "" && releaseLock == nil {
		return nil
	}
	form := url.Values{}
	sdnSetLockToken(form, token)
	if releaseLock != nil {
		form.Set("release-lock", boolDigit(*releaseLock))
	}
	return form
}

func boolDigit(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// doDeleteSDN is an SDN delete: the lock token, when held, rides in the query.
func (c *Client) doDeleteSDN(ctx context.Context, path, lockToken string) error {
	sent := url.Values{}
	sdnSetLockToken(sent, lockToken)
	if len(sent) > 0 {
		path += "?" + sent.Encode()
	}
	return c.doDeleteSent(ctx, path, sent, nil)
}

// RollbackSDN reverts the pending SDN configuration to the running one
// (POST /cluster/sdn/rollback, PVE 9.0): zones, VNets, subnets, controllers,
// fabrics, route maps and prefix lists. IPAM entries made when an object was
// written stay. lockToken is the held lock's, and releaseLock, when set, says
// whether Proxmox frees that lock afterwards (its default is to).
func (c *Client) RollbackSDN(ctx context.Context, lockToken string, releaseLock *bool) error {
	if err := c.doPost(ctx, "/cluster/sdn/rollback", sdnLockForm(lockToken, releaseLock), nil); err != nil {
		return fmt.Errorf("roll back SDN config: %w", err)
	}
	return nil
}

// AcquireSDNLock takes the global SDN lock (POST /cluster/sdn/lock, PVE 9.0)
// and returns its token. Without allowPending Proxmox refuses while changes
// are pending.
func (c *Client) AcquireSDNLock(ctx context.Context, allowPending bool) (string, error) {
	var form url.Values
	if allowPending {
		form = url.Values{"allow-pending": {"1"}}
	}
	var token string
	if err := c.doPost(ctx, "/cluster/sdn/lock", form, &token); err != nil {
		return "", fmt.Errorf("acquire SDN lock: %w", err)
	}
	return token, nil
}

// ReleaseSDNLock frees the SDN lock (DELETE /cluster/sdn/lock). With force it
// is freed without the token, which breaks the hold of whoever took it.
func (c *Client) ReleaseSDNLock(ctx context.Context, lockToken string, force bool) error {
	sent := url.Values{}
	sdnSetLockToken(sent, lockToken)
	if force {
		sent.Set("force", "1")
	}
	path := "/cluster/sdn/lock"
	if len(sent) > 0 {
		path += "?" + sent.Encode()
	}
	if err := c.doDeleteSent(ctx, path, sent, nil); err != nil {
		return fmt.Errorf("release SDN lock: %w", err)
	}
	return nil
}
