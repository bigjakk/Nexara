package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// The node's access log and apt history, pve-manager 9.3. An older node
// answers each call with a 501, which the handler words.

func nodeLogPath(node, sub string, q url.Values) (string, error) {
	if err := validateNodeName(node); err != nil {
		return "", err
	}
	path := "/nodes/" + url.PathEscape(node) + sub
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path, nil
}

// GetNodeAccessLog reads one page of GET /nodes/{node}/access-log.
func (c *Client) GetNodeAccessLog(ctx context.Context, node string, q AccessLogQuery) (*AccessLogPage, error) {
	path, err := nodeLogPath(node, "/access-log", q.Values())
	if err != nil {
		return nil, err
	}
	page := &AccessLogPage{}
	if err := c.do(ctx, path, page); err != nil {
		return nil, fmt.Errorf("get the access log of %s: %w", node, err)
	}
	return page, nil
}

// GetNodeAccessLogStats reads GET /nodes/{node}/access-log/stats.
func (c *Client) GetNodeAccessLogStats(ctx context.Context, node string, q AccessLogQuery) (*AccessLogStats, error) {
	path, err := nodeLogPath(node, "/access-log/stats", q.Values())
	if err != nil {
		return nil, err
	}
	stats := &AccessLogStats{}
	if err := c.do(ctx, path, stats); err != nil {
		return nil, fmt.Errorf("get the access log statistics of %s: %w", node, err)
	}
	return stats, nil
}

// GetNodeAptHistory reads GET /nodes/{node}/apt/history.
func (c *Client) GetNodeAptHistory(ctx context.Context, node string, q AptHistoryQuery) ([]AptHistoryEntry, error) {
	path, err := nodeLogPath(node, "/apt/history", q.Values())
	if err != nil {
		return nil, err
	}
	var entries []AptHistoryEntry
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("get the apt history of %s: %w", node, err)
	}
	return entries, nil
}
