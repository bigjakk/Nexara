package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetCephLog reads one page of GET /nodes/{node}/ceph/log, the cluster log
// /var/log/ceph/ceph.log of that node (Sys.Syslog on /nodes/{node}): lines of
// {n, t} with the file's line count beside them. A negative start asks for the
// newest page, as the syslog reader does; limit is always sent, because
// Proxmox's own default is 50.
func (c *Client) GetCephLog(ctx context.Context, node string, start, limit int) ([]SyslogEntry, int, error) {
	if err := validateNodeName(node); err != nil {
		return nil, 0, err
	}
	entries, total, err := c.readSyslog(ctx, "/nodes/"+url.PathEscape(node)+"/ceph/log", start, limit, "", "", "")
	if err != nil {
		return nil, 0, fmt.Errorf("get ceph log on %s: %w", node, err)
	}
	return entries, total, nil
}
