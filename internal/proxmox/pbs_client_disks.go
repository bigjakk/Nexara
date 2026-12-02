package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// PBSDiskListOptions are the optional filters of ListDisks, sent only when set.
type PBSDiskListOptions struct {
	// IncludePartitions adds each disk's partitions.
	IncludePartitions bool
	// SkipSMART leaves out the S.M.A.R.T. read, which makes the list quicker.
	SkipSMART bool
	// UsageType keeps the disks used that way ("unused", "mounted", "lvm", "zfs",
	// "devicemapper", "partitions" or "filesystem"); "" keeps all.
	UsageType string
}

// ListDisks reads the server's local disks (src/api2/node/disks/mod.rs
// list_disks), sorted by name. PBS needs Sys.Audit on /system/disks.
func (c *PBSClient) ListDisks(ctx context.Context, opts PBSDiskListOptions) ([]PBSDisk, error) {
	q := url.Values{}
	if opts.IncludePartitions {
		q.Set("include-partitions", "true")
	}
	if opts.SkipSMART {
		q.Set("skipsmart", "true")
	}
	if opts.UsageType != "" {
		q.Set("usage-type", opts.UsageType)
	}
	target := "/nodes/localhost/disks/list"
	if enc := q.Encode(); enc != "" {
		target += "?" + enc
	}
	var disks []PBSDisk
	if err := c.do(ctx, target, &disks); err != nil {
		return nil, fmt.Errorf("list PBS disks: %w", err)
	}
	return disks, nil
}

// GetSMART reads one disk's S.M.A.R.T. attributes and health. healthOnly
// leaves the attributes out.
func (c *PBSClient) GetSMART(ctx context.Context, disk string, healthOnly bool) (*PBSSmartData, error) {
	if err := validatePathSegment("disk", disk); err != nil {
		return nil, err
	}
	q := url.Values{"disk": {disk}}
	if healthOnly {
		q.Set("healthonly", "true")
	}
	var smart PBSSmartData
	if err := c.do(ctx, "/nodes/localhost/disks/smart?"+q.Encode(), &smart); err != nil {
		return nil, fmt.Errorf("get PBS S.M.A.R.T. of %s: %w", disk, err)
	}
	return &smart, nil
}

// InitPBSDiskGPT writes a GPT onto an unused disk and returns the task's UPID. An
// empty uuid lets PBS make the table's own.
func (c *PBSClient) InitPBSDiskGPT(ctx context.Context, disk, uuid string) (string, error) {
	if err := validatePathSegment("disk", disk); err != nil {
		return "", err
	}
	form := url.Values{"disk": {disk}}
	if uuid != "" {
		form.Set("uuid", uuid)
	}
	var upid string
	if err := c.doPost(ctx, "/nodes/localhost/disks/initgpt", form, &upid); err != nil {
		return "", fmt.Errorf("initialize PBS disk %s: %w", disk, err)
	}
	return upid, nil
}

// WipePBSDisk wipes a disk or one of its partitions and returns the task's UPID
// (PBS 3.1.0). All data on it is lost.
func (c *PBSClient) WipePBSDisk(ctx context.Context, disk string) (string, error) {
	if err := validatePathSegment("disk", disk); err != nil {
		return "", err
	}
	var upid string
	if err := c.doPut(ctx, "/nodes/localhost/disks/wipedisk", url.Values{"disk": {disk}}, &upid); err != nil {
		return "", fmt.Errorf("wipe PBS disk %s: %w", disk, err)
	}
	return upid, nil
}

// ListDirectories reads the server's datastore mount units and removable
// datastores' devices (src/api2/node/disks/directory.rs).
func (c *PBSClient) ListDirectories(ctx context.Context) ([]PBSDirectoryMount, error) {
	var mounts []PBSDirectoryMount
	if err := c.do(ctx, "/nodes/localhost/disks/directory", &mounts); err != nil {
		return nil, fmt.Errorf("list PBS directories: %w", err)
	}
	return mounts, nil
}

// CreatePBSDirectory formats an unused disk and mounts it under
// /mnt/datastore/<name>, as a task whose UPID it returns.
func (c *PBSClient) CreatePBSDirectory(ctx context.Context, req PBSDirectoryCreate) (string, error) {
	if err := validatePathSegment("directory name", req.Name); err != nil {
		return "", err
	}
	if err := validatePathSegment("disk", req.Disk); err != nil {
		return "", err
	}
	form := url.Values{"name": {req.Name}, "disk": {req.Disk}}
	if req.Filesystem != "" {
		form.Set("filesystem", req.Filesystem)
	}
	if req.AddDatastore {
		form.Set("add-datastore", "true")
	}
	if req.RemovableDatastore {
		form.Set("removable-datastore", "true")
	}
	var upid string
	if err := c.doPost(ctx, "/nodes/localhost/disks/directory", form, &upid); err != nil {
		return "", fmt.Errorf("create PBS directory %s: %w", req.Name, err)
	}
	return upid, nil
}

// DeleteDirectory removes the mount unit of /mnt/datastore/<name> and unmounts
// it (PBS 3.0.5). PBS refuses while a datastore uses the path, and answers at
// once, with no task.
func (c *PBSClient) DeleteDirectory(ctx context.Context, name string) error {
	if err := validatePathSegment("directory name", name); err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/nodes/localhost/disks/directory/"+url.PathEscape(name), nil); err != nil {
		return fmt.Errorf("remove PBS directory %s: %w", name, err)
	}
	return nil
}

// ListZpools reads the server's ZFS pools (src/api2/node/disks/zfs.rs).
func (c *PBSClient) ListZpools(ctx context.Context) ([]PBSZpool, error) {
	var pools []PBSZpool
	if err := c.do(ctx, "/nodes/localhost/disks/zfs", &pools); err != nil {
		return nil, fmt.Errorf("list PBS ZFS pools: %w", err)
	}
	return pools, nil
}

// GetZpoolDetail reads one pool's `zpool status`: its health, scan, errors and
// device tree.
func (c *PBSClient) GetZpoolDetail(ctx context.Context, name string) (*PBSZpoolDetail, error) {
	if err := validatePathSegment("pool name", name); err != nil {
		return nil, err
	}
	var detail PBSZpoolDetail
	if err := c.do(ctx, "/nodes/localhost/disks/zfs/"+url.PathEscape(name), &detail); err != nil {
		return nil, fmt.Errorf("get PBS ZFS pool %s: %w", name, err)
	}
	return &detail, nil
}

// CreatePBSZpool creates a ZFS pool on unused disks, as a task whose UPID it
// returns. Devices go as one comma-separated list, which is what PBS's
// DISK_LIST_SCHEMA parses.
func (c *PBSClient) CreatePBSZpool(ctx context.Context, req PBSZpoolCreate) (string, error) {
	if err := validatePathSegment("pool name", req.Name); err != nil {
		return "", err
	}
	if len(req.Devices) == 0 {
		return "", fmt.Errorf("%w: at least one device is required", ErrInvalidInput)
	}
	form := url.Values{
		"name":      {req.Name},
		"devices":   {strings.Join(req.Devices, ",")},
		"raidlevel": {req.RaidLevel},
	}
	if req.Ashift != nil {
		form.Set("ashift", strconv.FormatInt(*req.Ashift, 10))
	}
	if req.Compression != "" {
		form.Set("compression", req.Compression)
	}
	if req.RecordSize != "" {
		form.Set("recordsize", req.RecordSize)
	}
	if req.AddDatastore {
		form.Set("add-datastore", "true")
	}
	var upid string
	if err := c.doPost(ctx, "/nodes/localhost/disks/zfs", form, &upid); err != nil {
		return "", fmt.Errorf("create PBS ZFS pool %s: %w", req.Name, err)
	}
	return upid, nil
}
