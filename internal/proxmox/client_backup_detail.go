package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// BackupJobVolumes reads a job's whole included_volumes tree, as Proxmox's Job
// Detail window shows it: each guest the job covers and, for each, every disk
// with whether the backup takes it and the reason (GET
// /cluster/backup/{id}/included_volumes, Sys.Audit on /). Proxmox leaves out a
// guest the token may not audit. BackupJobGuests reads the guests alone.
func (c *Client) BackupJobVolumes(ctx context.Context, id string) (*BackupJobVolumeTree, error) {
	if id == "" {
		return nil, fmt.Errorf("backup job ID is required")
	}
	var tree BackupJobVolumeTree
	if err := c.do(ctx, "/cluster/backup/"+url.PathEscape(id)+"/included_volumes", &tree); err != nil {
		return nil, fmt.Errorf("read the volumes of backup job %s: %w", id, err)
	}
	if tree.Children == nil {
		tree.Children = []BackupJobVolumeGuest{}
	}
	// Proxmox sends guests in hash order, which its own tree re-sorts by id, and
	// each disk's id as "<vmid>:<key>", of which its window shows the key only.
	slices.SortStableFunc(tree.Children, func(a, b BackupJobVolumeGuest) int { return int(a.VMID) - int(b.VMID) })
	for i := range tree.Children {
		g := &tree.Children[i]
		for j := range g.Children {
			g.Children[j].ID = strings.TrimPrefix(g.Children[j].ID, strconv.Itoa(int(g.VMID))+":")
		}
	}
	return &tree, nil
}
