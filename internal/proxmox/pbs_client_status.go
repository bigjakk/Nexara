package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// GetNodeRRD reads the server's own RRD series (GET /nodes/localhost/rrd). It
// needs Sys.Audit on /system/status; PBS's refusal matches ErrForbidden. Both
// parameters are required by PBS: timeframe is hour, day, week, month, year or
// decade, and cf is MAX or AVERAGE.
func (c *PBSClient) GetNodeRRD(ctx context.Context, timeframe, cf string) ([]PBSNodeRRDEntry, error) {
	q := url.Values{}
	q.Set("timeframe", timeframe)
	q.Set("cf", cf)
	var entries []PBSNodeRRDEntry
	if err := c.do(ctx, "/nodes/localhost/rrd?"+q.Encode(), &entries); err != nil {
		return nil, fmt.Errorf("get PBS node RRD: %w", err)
	}
	return entries, nil
}
