package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// MountPBSDatastore mounts a removable datastore as a task and returns its UPID
// (proxmox-backup src/api2/admin/datastore.rs mount: "mount-device"). PBS then
// runs the store's run-on-mount sync jobs as a second task, "mount-sync-jobs".
// A PBS before 3.2.12 has no such route.
func (c *PBSClient) MountPBSDatastore(ctx context.Context, store string) (string, error) {
	return c.postDatastoreDevice(ctx, store, "mount")
}

// UnmountPBSDatastore unmounts a removable datastore's device as a task and
// returns its UPID (datastore.rs unmount: "unmount-device"). PBS sets the
// maintenance mode unmount, waits for the store's running tasks and, with
// gc-on-unmount, collects garbage first.
func (c *PBSClient) UnmountPBSDatastore(ctx context.Context, store string) (string, error) {
	return c.postDatastoreDevice(ctx, store, "unmount")
}

func (c *PBSClient) postDatastoreDevice(ctx context.Context, store, verb string) (string, error) {
	if err := validatePathSegment("datastore name", store); err != nil {
		return "", err
	}
	var upid optionalUPID
	if err := c.doPost(ctx, "/admin/datastore/"+url.PathEscape(store)+"/"+verb, nil, &upid); err != nil {
		return "", fmt.Errorf("%s PBS datastore %s: %w", verb, store, err)
	}
	return string(upid), nil
}
