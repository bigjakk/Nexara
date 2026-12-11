package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// A one-off sync: PBS's POST /pull and POST /push run a sync job's options
// without a job (proxmox-backup src/api2/pull.rs and push.rs), as a task. PBS's
// GUI has none; the proxmox-backup-manager CLI does. form holds PBS's own names
// (store, remote-store, ns, remove-vanished, ...), a list as repeated keys.

// PullDatastore pulls into form's store, from the remote's datastore (none:
// another datastore of this server), and answers the task's UPID.
func (c *PBSClient) PullDatastore(ctx context.Context, form url.Values) (string, error) {
	var upid string
	if err := c.doPost(ctx, "/pull", form, &upid); err != nil {
		return "", fmt.Errorf("pull into %s: %w", form.Get("store"), err)
	}
	return upid, nil
}

// PushDatastore pushes form's store to the remote's datastore, PBS 3.3 and
// later, and answers the task's UPID.
func (c *PBSClient) PushDatastore(ctx context.Context, form url.Values) (string, error) {
	var upid string
	if err := c.doPost(ctx, "/push", form, &upid); err != nil {
		return "", fmt.Errorf("push from %s: %w", form.Get("store"), err)
	}
	return upid, nil
}

// CapPBSOneOffPush is the first PBS release with push (see pbsSyncDirectionMinVersion).
const CapPBSOneOffPush = pbsSyncDirectionMinVersion
