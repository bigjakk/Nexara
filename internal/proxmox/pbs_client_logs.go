package proxmox

import (
	"context"
	"fmt"
	"net/url"
)

// The Proxmox Backup Server's access log and apt history (proxmox-backup
// 4.2.15, provisional). They answer in the shape of Proxmox VE 9.3's, plus the
// user agent. A server before them answers 404, which the handler words.

func pbsLogPath(sub string, q url.Values) string {
	path := pbsNode + sub
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path
}

// accessLogValues is q's query with PBS's own user-agent filter, sent only
// when set. It needs Sys.Audit on /system/log.
func accessLogValues(q AccessLogQuery, userAgent string) url.Values {
	v := q.Values()
	if userAgent != "" {
		v.Set("user-agent", userAgent)
	}
	return v
}

// GetAccessLog reads one page of GET /nodes/localhost/access-log.
func (c *PBSClient) GetAccessLog(ctx context.Context, q AccessLogQuery, userAgent string) (*AccessLogPage, error) {
	page := &AccessLogPage{}
	if err := c.do(ctx, pbsLogPath("/access-log", accessLogValues(q, userAgent)), page); err != nil {
		return nil, fmt.Errorf("get the PBS access log: %w", err)
	}
	return page, nil
}

// GetAccessLogStats reads GET /nodes/localhost/access-log/stats.
func (c *PBSClient) GetAccessLogStats(ctx context.Context, q AccessLogQuery, userAgent string) (*AccessLogStats, error) {
	stats := &AccessLogStats{}
	if err := c.do(ctx, pbsLogPath("/access-log/stats", accessLogValues(q, userAgent)), stats); err != nil {
		return nil, fmt.Errorf("get the PBS access log statistics: %w", err)
	}
	return stats, nil
}

// GetAptHistory reads GET /nodes/localhost/apt/history (Sys.Audit on /).
func (c *PBSClient) GetAptHistory(ctx context.Context, q AptHistoryQuery) ([]AptHistoryEntry, error) {
	var entries []AptHistoryEntry
	if err := c.do(ctx, pbsLogPath("/apt/history", q.Values()), &entries); err != nil {
		return nil, fmt.Errorf("get the PBS apt history: %w", err)
	}
	return entries, nil
}

// GetAptTransactionChangelogs reads GET /nodes/localhost/apt/transaction-changelogs
// for the transaction start-time and start-index name (Sys.Audit on /).
func (c *PBSClient) GetAptTransactionChangelogs(ctx context.Context, startTime int64, startIndex int) ([]AptChangelogGroup, error) {
	var groups []AptChangelogGroup
	if err := c.do(ctx, pbsLogPath("/apt/transaction-changelogs", transactionValues(startTime, startIndex)), &groups); err != nil {
		return nil, fmt.Errorf("get the changelogs of a PBS transaction: %w", err)
	}
	return groups, nil
}

// GetAptTermlog reads GET /nodes/localhost/apt/termlog, a transaction's
// terminal output; styled keeps bold, dim and the basic colours as SGR
// escapes. It needs Sys.Audit on /system/log, not on /.
func (c *PBSClient) GetAptTermlog(ctx context.Context, startTime int64, startIndex int, styled bool) (string, error) {
	v := transactionValues(startTime, startIndex)
	if styled {
		v.Set("format", "styled")
	}
	var text string
	if err := c.do(ctx, pbsLogPath("/apt/termlog", v), &text); err != nil {
		return "", fmt.Errorf("get the terminal log of a PBS transaction: %w", err)
	}
	return text, nil
}

// GetAptInstalledChangelog reads GET /nodes/localhost/apt/installed-changelog:
// the entries of an installed package's changelog, between sinceVersion
// (exclusive) and toVersion when given (Sys.Audit on /).
func (c *PBSClient) GetAptInstalledChangelog(ctx context.Context, name, sinceVersion, toVersion string) ([]AptChangelogEntry, error) {
	v := url.Values{"name": {name}}
	if sinceVersion != "" {
		v.Set("since-version", sinceVersion)
	}
	if toVersion != "" {
		v.Set("to-version", toVersion)
	}
	var entries []AptChangelogEntry
	if err := c.do(ctx, pbsLogPath("/apt/installed-changelog", v), &entries); err != nil {
		return nil, fmt.Errorf("get the changelog of %s on PBS: %w", name, err)
	}
	return entries, nil
}
