package proxmox

import (
	"context"
	"fmt"
	"net/url"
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
