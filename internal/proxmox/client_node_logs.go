package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
)

// The node's access log and apt history, pve-manager 9.2.31. An older node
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

func transactionValues(startTime int64, startIndex int) url.Values {
	v := url.Values{"start-time": {strconv.FormatInt(startTime, 10)}}
	if startIndex != 0 {
		v.Set("start-index", strconv.Itoa(startIndex))
	}
	return v
}

// GetNodeAptTransactionChangelogs reads GET /nodes/{node}/apt/transaction-changelogs
// for the transaction start-time and start-index name.
func (c *Client) GetNodeAptTransactionChangelogs(ctx context.Context, node string, startTime int64, startIndex int) ([]AptChangelogGroup, error) {
	path, err := nodeLogPath(node, "/apt/transaction-changelogs", transactionValues(startTime, startIndex))
	if err != nil {
		return nil, err
	}
	var groups []AptChangelogGroup
	if err := c.do(ctx, path, &groups); err != nil {
		return nil, fmt.Errorf("get the changelogs of a transaction on %s: %w", node, err)
	}
	return groups, nil
}

// GetNodeAptTermlog reads GET /nodes/{node}/apt/termlog, a transaction's
// terminal output; styled keeps bold, dim and the basic colours as SGR
// escapes.
func (c *Client) GetNodeAptTermlog(ctx context.Context, node string, startTime int64, startIndex int, styled bool) (string, error) {
	v := transactionValues(startTime, startIndex)
	if styled {
		v.Set("format", "styled")
	}
	path, err := nodeLogPath(node, "/apt/termlog", v)
	if err != nil {
		return "", err
	}
	var text string
	if err := c.do(ctx, path, &text); err != nil {
		return "", fmt.Errorf("get the terminal log of a transaction on %s: %w", node, err)
	}
	return text, nil
}

// GetNodeAptInstalledChangelog reads GET /nodes/{node}/apt/installed-changelog:
// the entries of an installed package's changelog, between sinceVersion
// (exclusive) and toVersion when given.
func (c *Client) GetNodeAptInstalledChangelog(ctx context.Context, node, name, sinceVersion, toVersion string) ([]AptChangelogEntry, error) {
	v := url.Values{"name": {name}}
	if sinceVersion != "" {
		v.Set("since-version", sinceVersion)
	}
	if toVersion != "" {
		v.Set("to-version", toVersion)
	}
	path, err := nodeLogPath(node, "/apt/installed-changelog", v)
	if err != nil {
		return nil, err
	}
	var entries []AptChangelogEntry
	if err := c.do(ctx, path, &entries); err != nil {
		return nil, fmt.Errorf("get the changelog of %s on %s: %w", name, node, err)
	}
	return entries, nil
}
